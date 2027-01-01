"""进程采集：内存 / CPU 占用排行。

坑（已踩）：psutil 的 cpu_percent 依赖同一个 Process 实例的前一次调用做分母，
每次 process_iter 重新 new 出来的 Process 永远返回 0.0。
所以这里维护一个 pid -> Process 的长期缓存，新进程先预热一次再取真值。
"""
from __future__ import annotations

import time
from dataclasses import dataclass, asdict

import psutil

from . import winperf


@dataclass
class ProcSample:
    ts: int
    pid: int
    name: str
    cpu_pct: float
    mem_rss: int
    threads: int
    username: str
    create_time: float
    # --- 深度指标 ---
    handles: int = 0
    io_read_bps: float = 0.0
    io_write_bps: float = 0.0
    ppid: int = 0
    parent_name: str = ""

    def to_dict(self) -> dict:
        return asdict(self)


class ProcessCollector:
    def __init__(self) -> None:
        self._cache: dict[int, psutil.Process] = {}
        self._io_prev: dict[int, tuple[int, int, float]] = {}
        self._io_last: dict[int, tuple[float, float]] = {}
        self._handles_last: dict[int, int] = {}
        self._static: dict[int, tuple] = {}
        self._threads_last: dict[int, tuple[int, float]] = {}
        self._io_refresh_at = 0.0
        self._names: dict[int, str] = {}

    def _alive_cache(self) -> None:
        if len(self._cache) > 600:
            for pid in list(self._cache.keys())[:200]:
                self._cache.pop(pid, None)

    def _io_rate(self, pid: int, now: float, refresh: bool = True) -> tuple[float, float]:
        """进程 IO 速率（B/s）：累计值差值除以间隔。

        OpenProcess + GetProcessIoCounters 对数百个进程逐个调用很吃 CPU，
        因此按 io_refresh 间隔（约 8~10 秒）刷新，中间采样复用上次速率。
        """
        if not refresh:
            cached = self._io_last.get(pid)
            if cached is not None:
                return cached
        counters = winperf.process_io_bytes(pid)
        if counters is None:
            return self._io_last.get(pid, (0.0, 0.0))
        read, write = counters
        prev = self._io_prev.get(pid)
        self._io_prev[pid] = (read, write, now)
        if prev is None:
            rate = (0.0, 0.0)
        else:
            dt = max(now - prev[2], 1e-6)
            rate = (max(read - prev[0], 0) / dt, max(write - prev[1], 0) / dt)
        self._io_last[pid] = rate
        return rate

    def collect(self, top_n: int = 10, sort_by: str = "mem") -> list[ProcSample]:
        samples = self.collect_all()
        sort_key = _sort_key(sort_by)
        samples.sort(key=sort_key, reverse=True)
        return samples[:top_n]

    def collect_all(self) -> list[ProcSample]:
        """采集全部进程（调用方自行排序/取 Top；实时监控与回溯快照共用）。"""
        ts = int(time.time())
        now = time.time()
        out: list[ProcSample] = []
        seen: set[int] = set()
        refresh_io = (now - self._io_refresh_at) >= 8.0 or self._io_refresh_at == 0.0
        threads_budget = 48  # 每轮最多刷新 48 个进程的线程数，避免启动/大进程表时卡住采样

        for pid in psutil.pids():
            if pid == 0:  # System Idle Process 的 CPU 是各核累计值，不参与排行
                continue
            seen.add(pid)
            proc = self._cache.get(pid)
            fresh = proc is None
            try:
                if proc is None:
                    proc = psutil.Process(pid)
                    self._cache[pid] = proc
                st = self._static.get(pid)
                if st is None:
                    st = self._read_static(proc)
                    self._static[pid] = st
                name, username, ctime, ppid = st
                with proc.oneshot():
                    mem = proc.memory_info()
                    cpu = proc.cpu_percent(interval=None)
                # num_threads 在 Windows 上走 psutil_windows.proc_info，单次约 9ms、
                # 数百进程每 2 秒调一次会吃满一个核；改为 30 秒刷新一次并缓存。
                th = self._threads_last.get(pid)
                if th is None or now - th[1] >= 30.0:
                    if threads_budget > 0:
                        threads_budget -= 1
                        try:
                            th = (int(proc.num_threads()), now)
                        except Exception:
                            th = (0, now)
                        self._threads_last[pid] = th
                threads = th[0] if th is not None else 0
            except (psutil.NoSuchProcess, psutil.AccessDenied, psutil.ZombieProcess):
                self._drop(pid)
                continue
            except Exception:
                continue

            if fresh:
                cpu = 0.0  # 首轮只预热，不计入排行

            self._names[pid] = name
            read_bps, write_bps = self._io_rate(pid, now, refresh_io)
            if refresh_io:
                handles = winperf.process_handle_count(pid) or 0
                self._handles_last[pid] = handles
            else:
                handles = self._handles_last.get(pid, 0)

            out.append(
                ProcSample(
                    ts=ts,
                    pid=pid,
                    name=name,
                    cpu_pct=round(float(cpu), 2),
                    mem_rss=int(mem.rss),
                    threads=int(threads),
                    username=username,
                    create_time=ctime,
                    handles=handles,
                    io_read_bps=round(read_bps, 2),
                    io_write_bps=round(write_bps, 2),
                    ppid=ppid,
                    parent_name=self._names.get(ppid, ""),
                )
            )

        if refresh_io:
            self._io_refresh_at = now
        for pid in list(self._cache.keys()):
            if pid not in seen:
                self._drop(pid)
        if len(self._names) > 2000:
            self._names = {k: v for k, v in self._names.items() if k in seen}
        self._alive_cache()
        return out

    @staticmethod
    def _read_static(proc: psutil.Process) -> tuple:
        name = ""
        try:
            name = proc.name()
        except Exception:
            pass
        try:
            username = proc.username()
        except Exception:
            username = ""
        try:
            ctime = proc.create_time()
        except Exception:
            ctime = 0.0
        try:
            ppid = proc.ppid()
        except Exception:
            ppid = 0
        return (name, username, ctime, ppid)

    def _drop(self, pid: int) -> None:
        self._cache.pop(pid, None)
        self._io_prev.pop(pid, None)
        self._io_last.pop(pid, None)
        self._handles_last.pop(pid, None)
        self._static.pop(pid, None)
        self._threads_last.pop(pid, None)

    def top_by(self, key: str = "mem", limit: int = 10) -> list[ProcSample]:
        """按单一维度取 Top N（mem / cpu / io_read / io_write / io）。"""
        samples = self.collect_all()
        samples.sort(key=_sort_key(key), reverse=True)
        return samples[:limit]


def _sort_key(key: str):
    if key == "cpu":
        return lambda p: p.cpu_pct or 0.0
    if key == "io_read":
        return lambda p: p.io_read_bps or 0.0
    if key == "io_write":
        return lambda p: p.io_write_bps or 0.0
    if key == "io":
        return lambda p: (p.io_read_bps or 0.0) + (p.io_write_bps or 0.0)
    return lambda p: p.mem_rss or 0
