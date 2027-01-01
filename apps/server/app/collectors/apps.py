"""前台应用使用时长采集（Windows）。

思路：每 1 秒取一次前台窗口 -> PID -> 进程名，切窗口时结算上一段时长。
长时间无输入（GetLastInputInfo）时归到 idle，避免「人不在但应用在算使用时长」。
非 Windows 平台该采集器为空实现，不影响其余功能。
"""
from __future__ import annotations

import ctypes
import json
import os
import platform
import threading
import time
from ctypes import wintypes
from datetime import datetime

import psutil

from ..config import DATA_DIR

IS_WINDOWS = platform.system() == "Windows"

# 常见应用的可读名（未收录的直接用 exe 基名）
FRIENDLY_NAMES = {
    "chrome": "Google Chrome",
    "msedge": "Microsoft Edge",
    "explorer": "文件资源管理器",
    "code": "VS Code",
    "idea64": "IntelliJ IDEA",
    "wechat": "微信",
    "qq": "QQ",
    "dingtalk": "钉钉",
    "devenv": "Visual Studio",
    "pycharm64": "PyCharm",
    "cmd": "命令提示符",
    "powershell": "PowerShell",
    "windowsterminal": "Windows Terminal",
    "sogoucloud": "搜狗输入法",
    "msedgewebview2": "WebView2",
}

if IS_WINDOWS:
    _user32 = ctypes.windll.user32
    _kernel32 = ctypes.windll.kernel32
    _user32.GetForegroundWindow.restype = wintypes.HWND
    _user32.GetWindowTextLengthW.argtypes = [wintypes.HWND]
    _user32.GetWindowTextW.argtypes = [wintypes.HWND, wintypes.LPWSTR, ctypes.c_int]
    _user32.GetWindowThreadProcessId.argtypes = [wintypes.HWND, ctypes.POINTER(wintypes.DWORD)]


def _get_foreground() -> tuple[int, str] | None:
    """返回 (pid, window_title)。"""
    if not IS_WINDOWS:
        return None
    try:
        hwnd = _user32.GetForegroundWindow()
        if not hwnd:
            return None
        pid = wintypes.DWORD()
        _user32.GetWindowThreadProcessId(hwnd, ctypes.byref(pid))
        if not pid.value:
            return None
        length = _user32.GetWindowTextLengthW(hwnd)
        title = ""
        if length > 0:
            buf = ctypes.create_unicode_buffer(length + 1)
            _user32.GetWindowTextW(hwnd, buf, length + 1)
            title = buf.value
        return int(pid.value), title
    except Exception:
        return None


def _idle_seconds() -> float:
    """距上次键鼠输入的秒数。非 Windows 返回 0。"""
    if not IS_WINDOWS:
        return 0.0
    class LASTINPUTINFO(ctypes.Structure):
        _fields_ = [("cbSize", wintypes.UINT), ("dwTime", wintypes.DWORD)]

    info = LASTINPUTINFO()
    info.cbSize = ctypes.sizeof(LASTINPUTINFO)
    try:
        if not _user32.GetLastInputInfo(ctypes.byref(info)):
            return 0.0
        millis = _kernel32.GetTickCount() - info.dwTime
        return max(millis / 1000.0, 0.0)
    except Exception:
        return 0.0


def _proc_name(pid: int) -> str:
    try:
        return psutil.Process(pid).name()
    except Exception:
        return ""


def _session_id() -> int:
    """当前进程所在的 Windows 会话号（0 = 非交互服务会话）。"""
    if not IS_WINDOWS:
        return 0
    sid = wintypes.DWORD(0)
    try:
        _kernel32.ProcessIdToSessionId(os.getpid(), ctypes.byref(sid))
    except Exception:
        return 0
    return int(sid.value)


def _probe_snapshot() -> tuple[str, str, float] | None:
    """读取交互式会话探针写出的前台窗口快照（见 desktop/foreground_probe.py）。

    多个已登录会话同时有探针时，取空闲秒数最小（最近有键鼠输入）的那个；
    快照超过 6 秒未刷新视为过期（会话注销/探针退出），返回 None。
    """
    best: dict | None = None
    now = time.time()
    try:
        for fp in DATA_DIR.glob("fg_probe_*.json"):
            try:
                data = json.loads(fp.read_text(encoding="utf-8"))
            except Exception:
                continue
            try:
                ts = float(data.get("ts") or 0)
                idle = float(data.get("idle") or 0)
            except Exception:
                continue
            if now - ts > 6.0:
                continue
            if best is None or idle < best["idle"]:
                best = {"key": str(data.get("key") or ""), "title": str(data.get("title") or ""), "idle": idle}
    except Exception:
        return None
    if best is None:
        return None
    return best["key"], best["title"], best["idle"]


class AppUsageTracker(threading.Thread):
    """后台线程：统计每个前台应用的累计使用时长（按天）。"""

    daemon = True

    def __init__(self, db, host_id: str, poll_sec: float = 1.0, flush_sec: float = 30.0,
                 idle_threshold_sec: float = 300.0):
        super().__init__(name="app-usage-tracker")
        self.db = db
        self.host_id = host_id
        self.poll_sec = max(float(poll_sec), 0.2)
        self.flush_sec = flush_sec
        self.idle_threshold = idle_threshold_sec
        self._pending: dict[str, float] = {}
        self._recent: list[tuple[float, float]] = []
        self._lock = threading.Lock()
        self._cur_key: str | None = None
        self._cur_since = time.monotonic()
        self._cur_title = ""
        self._stop = threading.Event()

    # ---------- 对外 ----------
    def current(self) -> dict:
        with self._lock:
            key = self._cur_key
            since = self._cur_since
            title = self._cur_title
        return {
            "app": FRIENDLY_NAMES.get(key or "", key or ""),
            "key": key or "",
            "since": since,
            "title": title,
        }

    def totals_today(self) -> list[dict]:
        day = datetime.now().strftime("%Y-%m-%d")
        rows = self.db.query(
            "SELECT app_key, app_name, seconds FROM app_usage WHERE host_id=? AND day=? ORDER BY seconds DESC",
            (self.host_id, day),
        )
        return rows

    def stop(self) -> None:
        self._stop.set()

    # ---------- 内部 ----------
    def _resolve(self) -> tuple[str, str]:
        if _session_id() != 0:
            fg = _get_foreground()
            if not fg:
                return ("", "")
            pid, title = fg
            if _idle_seconds() > self.idle_threshold:
                return ("idle", "屏幕空闲")
            name = _proc_name(pid)
            if not name:
                return ("", title)
            key = name.lower()
            if key.endswith(".exe"):
                key = key[:-4]
            return (key, title)
        # Session 0（SYSTEM 服务）看不到用户桌面前台窗口：改用交互式会话探针快照
        snap = _probe_snapshot()
        if snap is None:
            return ("", "")
        key, title, idle = snap
        if idle > self.idle_threshold or not key:
            return ("", "")
        return (key, title)

    def _settle(self, key: str, title: str) -> None:
        now = time.monotonic()
        with self._lock:
            prev_key = self._cur_key
            prev_since = self._cur_since
            self._cur_key = key
            self._cur_since = now
            self._cur_title = title
        if prev_key and now > prev_since:
            with self._lock:
                self._pending[prev_key] = self._pending.get(prev_key, 0.0) + (now - prev_since)

    def recent_seconds(self, window_sec: float = 600.0) -> float:
        """最近 window_sec 秒内的前台使用总时长（秒）。

        依据：每 flush_sec 记录一次增量快照，按时间窗求和。
        """
        now = time.time()
        total = 0.0
        with self._lock:
            for ts, delta in self._recent:
                if ts >= now - window_sec:
                    total += delta
            total += sum(self._pending.values())
        return total

    def _flush(self) -> None:
        with self._lock:
            pending = dict(self._pending)
            self._pending.clear()
        if not pending:
            return
        rows = []
        now_dt = datetime.now()
        day = now_dt.strftime("%Y-%m-%d")
        hour = int(now_dt.hour)
        ts = int(time.time())
        with self._lock:
            self._recent.append((float(ts), sum(pending.values())))
            if len(self._recent) > 600:
                del self._recent[:-600]
        rows = []
        for key, seconds in pending.items():
            rows.append((self.host_id, day, key, FRIENDLY_NAMES.get(key, key), seconds, ts, ts))
        for row in rows:
            self.db.execute(
                """INSERT INTO app_usage(host_id, day, app_key, app_name, seconds, first_ts, last_ts)
                   VALUES(?,?,?,?,?,?,?)
                   ON CONFLICT(host_id, day, app_key) DO UPDATE SET
                     seconds = seconds + excluded.seconds,
                     last_ts = excluded.last_ts""",
                row,
            )
            # 小时分布（应用时长统计仪表）：按当前小时归属本次增量
            self.db.execute(
                """INSERT INTO app_hourly(host_id, day, hour, app_key, app_name, seconds)
                   VALUES(?,?,?,?,?,?)
                   ON CONFLICT(host_id, day, hour, app_key) DO UPDATE SET
                     seconds = seconds + excluded.seconds""",
                (self.host_id, day, hour, row[2], row[3], row[4]),
            )

    def run(self) -> None:
        key, title = self._resolve()
        self._settle(key, title)
        last_flush = time.monotonic()
        while not self._stop.is_set():
            time.sleep(self.poll_sec)
            try:
                key, title = self._resolve()
                self._settle(key, title)
                if time.monotonic() - last_flush >= self.flush_sec:
                    self._flush()
                    last_flush = time.monotonic()
            except Exception:
                time.sleep(1.0)
        try:
            self._settle("", "")
            self._flush()
        except Exception:
            pass
