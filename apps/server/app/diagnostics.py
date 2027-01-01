"""系统诊断（参考 Xi 的系统诊断）：应用崩溃/无响应聚合 + 开关机/睡眠/更新时间线。

按需读取 Windows 事件日志（PowerShell Get-WinEvent），结果内存缓存 120 秒；
权限不足或日志被清理时返回 available=false，不抛异常。同时把 Vigil 自己的
策略/自愈事件并入同一条时间线。
"""
from __future__ import annotations

import json
import re
import subprocess
import threading
import time
from datetime import datetime

from .config import CONFIG
from .db import DB, now_ts

IS_WINDOWS = __import__("platform").system() == "Windows"

_cache: dict[tuple, tuple[float, dict]] = {}
_lock = threading.Lock()
TTL = 120.0

APP_ERROR_PROVIDERS = {
    "Application Error", "Application Hang", "Windows Error Reporting",
    ".NET Runtime", "Application Crash", "SideBySide",
}

# Windows 中文/英文消息里提取出错程序名
_APP_PATTERNS = [
    re.compile(r"(?:错误应用程序名称|错误模块名称|Faulting application name)[:：]\s*([^,，\s]+?\.(?:exe|dll))", re.I),
    re.compile(r"错误模块名称[:：]\s*([^,，\s]+)", re.I),
    re.compile(r"(?:程序|应用程序|Process)\s*[:：]?\s*([^\s,，]+?\.exe)", re.I),
    re.compile(r"Faulting module name[:：]\s*([^,，\s]+)", re.I),
]


def _parse_ts(iso: str) -> float:
    """PowerShell /Date(...)/ 或 ISO 字符串 → unix 秒。"""
    if not iso:
        return 0.0
    s = str(iso).strip()
    m = re.search(r"/Date\((-?\d+)\)/", s)
    if m:
        return float(int(m.group(1)) // 1000)
    try:
        return float(int(float(s)))
    except Exception:
        pass
    try:
        return datetime.fromisoformat(s.replace("Z", "+00:00")).timestamp()
    except Exception:
        return 0.0


def _run_ps(script: str, timeout: float = 22.0):
    flags = getattr(subprocess, "CREATE_NO_WINDOW", 0)
    wrapped = (
        "[Console]::OutputEncoding=[System.Text.Encoding]::UTF8;"
        "$OutputEncoding=[System.Text.Encoding]::UTF8;" + script
    )
    proc = subprocess.run(
        ["powershell", "-NoProfile", "-NonInteractive", "-Command", wrapped],
        capture_output=True, text=True, encoding="utf-8", errors="replace",
        timeout=timeout, creationflags=flags,
    )
    out = (proc.stdout or "").strip()
    if not out:
        return []
    try:
        data = json.loads(out)
    except Exception:
        return []
    if isinstance(data, dict):
        data = [data]
    return data if isinstance(data, list) else []


def _app_from_message(msg: str) -> str:
    for pat in _APP_PATTERNS:
        m = pat.search(msg or "")
        if m:
            name = m.group(1).strip().strip('"\'')
            # 模块名可能不是 exe，保留基名
            return name[:80]
    return ""


_SYS_KIND = {
    ("Kernel-Power", 41): ("danger", "异常断电/重启", "内核意外关机（可能断电、蓝屏或死机）"),
    ("Kernel-Power", 42): ("info", "进入睡眠", "系统进入睡眠/待机"),
    ("Kernel-Power", 107): ("info", "从睡眠唤醒", "系统从睡眠状态恢复"),
    ("EventLog", 6005): ("info", "系统启动", "事件日志服务已启动"),
    ("EventLog", 6006): ("info", "系统关机", "事件日志服务已停止"),
    ("EventLog", 6008): ("danger", "异常关机", "上一次系统关闭是意外的"),
    ("EventLog", 6013): ("info", "运行时长报告", "系统已运行"),
    ("User32", 1074): ("warn", "计划关机/重启", "有程序请求重启或关机"),
    ("User32", 1076): ("warn", "关机原因", "记录关机/重启原因"),
    ("WindowsUpdateClient", 19): ("info", "Windows 更新", "已安装更新"),
    ("WindowsUpdateClient", 43): ("info", "Windows 更新", "更新已开始安装"),
    ("WindowsUpdateClient", 44): ("info", "Windows 更新", "更新开始下载"),
    ("Kernel-General", 12): ("info", "系统启动", "操作系统已启动"),
    ("Kernel-General", 13): ("info", "系统关机", "操作系统已关闭"),
}


def _ps_events(log_name: str, days: int, max_events: int = 240) -> list[dict]:
    if not IS_WINDOWS:
        return []
    if log_name == "Application":
        filt = "Level=1,2"
    else:
        filt = "Id=41,42,107,6005,6006,6008,6013,1074,1076,19,43,44,12,13"
    script = (
        f"$since=(Get-Date).AddDays(-{int(days)});"
        f"$ev=Get-WinEvent -FilterHashtable @{{LogName='{log_name}';{filt};StartTime=$since}} "
        f"-MaxEvents {int(max_events)} -ErrorAction SilentlyContinue | "
        "Select-Object @{n='ts';e={[int][double]::Parse((Get-Date $_.TimeCreated -UFormat %s))}},"
        "Id,ProviderName,LevelDisplayName,@{n='msg';e={($_.Message -split \"`n\")[0]}};"
        "if($null -eq $ev){'[]'}else{$ev|ConvertTo-Json -Compress -Depth 3}"
    )
    rows = _run_ps(script)
    out = []
    for r in rows:
        out.append({
            "ts": _parse_ts(r.get("ts")),
            "event_id": int(r.get("Id") or 0),
            "provider": str(r.get("ProviderName") or ""),
            "level": str(r.get("LevelDisplayName") or r.get("Level") or ""),
            "msg": str(r.get("msg") or "")[:300],
        })
    return out


def _collect_remote(days: int, host_id: str, now: int) -> dict:
    """远程 Linux 主机：不读取本机 Windows 事件日志，只汇总该主机的 Vigil 事件。"""
    since_ts = now - days * 86400
    result: dict = {
        "available": True,
        "remote": True,
        "generated_at": now,
        "days": days,
        "app_errors": [],
        "timeline": [],
        "boot": {},
        "error": "",
    }
    latest = DB.query_one(
        "SELECT ts, uptime_sec FROM samples WHERE host_id=? ORDER BY ts DESC LIMIT 1", (host_id,)
    )
    if latest:
        uptime = float(latest.get("uptime_sec") or 0)
        if uptime > 0:
            result["boot"] = {"boot_time": max(float(latest["ts"]) - uptime, 0), "uptime_sec": uptime}
    rows = DB.query(
        """SELECT ts, level, kind, title, detail FROM events
           WHERE host_id=? AND ts>=? ORDER BY ts DESC LIMIT 120""",
        (host_id, since_ts),
    )
    for e in rows:
        result["timeline"].append({
            "ts": e["ts"], "source": "vigil", "level": e["level"] or "info",
            "kind": "vigil", "title": e["title"] or "事件", "detail": e["detail"] or "",
            "message": "", "event_id": 0, "provider": "vigil",
        })
    result["timeline"].sort(key=lambda x: x["ts"], reverse=True)
    return result


def _collect(days: int, host_id: str) -> dict:
    now = now_ts()
    cfg = CONFIG.get()
    if host_id and host_id != cfg.host_id:
        return _collect_remote(days, host_id, now)
    since_ts = now - days * 86400
    result: dict = {
        "available": IS_WINDOWS,
        "generated_at": now,
        "days": days,
        "app_errors": [],
        "timeline": [],
        "boot": {},
        "error": "",
    }
    try:
        app_rows = _ps_events("Application", days)
    except Exception as exc:
        app_rows = []
        result["error"] = f"读取应用日志失败: {exc}"
        result["available"] = False
    try:
        sys_rows = _ps_events("System", days)
    except Exception as exc:
        sys_rows = []
        if not result["error"]:
            result["error"] = f"读取系统日志失败: {exc}"
        result["available"] = False

    # --- 应用崩溃/无响应聚合 ---
    groups: dict[str, dict] = {}
    for r in app_rows:
        prov = r["provider"]
        if prov not in APP_ERROR_PROVIDERS and r["event_id"] not in (1000, 1001, 1002, 1026):
            continue
        msg = r["msg"]
        app = _app_from_message(msg)
        if r["event_id"] == 1002 and not app:
            app = _app_from_message("程序 " + msg.split(" 版本")[0]) if "版本" in msg else ""
        key = (app or prov or "未知").lower()
        g = groups.setdefault(key, {"app": app or "未知程序", "count": 0, "last_ts": 0,
                                    "providers": set(), "events": []})
        g["count"] += 1
        g["last_ts"] = max(g["last_ts"], r["ts"])
        g["providers"].add(prov)
        if len(g["events"]) < 12:
            g["events"].append({
                "ts": r["ts"], "event_id": r["event_id"], "provider": prov, "message": msg,
            })
    app_errors = sorted(groups.values(), key=lambda g: (g["count"], g["last_ts"]), reverse=True)
    for g in app_errors:
        g["providers"] = sorted(g["providers"])
        g["events"].sort(key=lambda e: e["ts"], reverse=True)
    result["app_errors"] = app_errors[:20]

    # --- 系统事件时间线 ---
    timeline: list[dict] = []
    for r in sys_rows:
        info = _SYS_KIND.get((r["provider"], r["event_id"]))
        if not info:
            continue
        level, title, detail = info
        timeline.append({
            "ts": r["ts"], "source": "windows", "level": level, "kind": "system",
            "title": title, "detail": detail, "message": r["msg"],
            "event_id": r["event_id"], "provider": r["provider"],
        })
    boot_ts = 0.0
    for r in sys_rows:
        if r["provider"] in ("EventLog", "Kernel-General") and r["event_id"] in (6005, 12):
            boot_ts = max(boot_ts, r["ts"])
    # 用 psutil 的 boot_time 校正最近一次开机时间
    try:
        import psutil
        boot_from_os = float(psutil.boot_time())
        if boot_from_os > 0:
            boot_ts = boot_from_os
        result["boot"] = {"boot_time": boot_ts, "uptime_sec": max(now - boot_from_os, 0)}
    except Exception:
        result["boot"] = {"boot_time": boot_ts, "uptime_sec": 0}

    # --- Vigil 自己的事件并入时间线 ---
    try:
        rows = DB.query(
            """SELECT ts, level, kind, title, detail FROM events
               WHERE host_id=? AND ts>=? ORDER BY ts DESC LIMIT 80""",
            (host_id, since_ts),
        )
        for e in rows:
            timeline.append({
                "ts": e["ts"], "source": "vigil", "level": e["level"] or "info",
                "kind": "vigil", "title": e["title"] or "事件",
                "detail": e["detail"] or "", "message": "", "event_id": 0, "provider": "vigil",
            })
    except Exception:
        pass

    timeline.sort(key=lambda x: x["ts"], reverse=True)
    result["timeline"] = timeline[:160]
    return result


def collect(days: int = 7, host_id: str = "") -> dict:
    days = max(1, min(int(days or 7), 30))
    key = (days, host_id)
    now = time.time()
    with _lock:
        hit = _cache.get(key)
        if hit and now - hit[0] < TTL:
            return hit[1]
    data = _collect(days, host_id)
    with _lock:
        _cache[key] = (now, data)
        if len(_cache) > 8:
            for k in list(_cache.keys())[:-4]:
                _cache.pop(k, None)
    return data