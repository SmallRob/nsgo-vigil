"""系统级指标采集：CPU / 内存 / 磁盘 / 网络 / 负载 / 进程数。

磁盘与网络用「前后两次计数器差值 ÷ 时间」算速率，避免绝对值口径误导。
v1.1 新增：多核 CPU 占用（参考 Xi 的实时监控展开多核）、CPU 频率、CPU 温度（尽力而为）。
"""
from __future__ import annotations

import os
import platform
import time
from dataclasses import dataclass, asdict, field

import psutil

from . import winperf
from .temperature import TemperatureProbe


@dataclass
class SystemSample:
    ts: int
    cpu_pct: float
    mem_pct: float
    mem_used: int
    mem_total: int
    swap_pct: float
    disk_pct: float
    disk_free: int
    disk_read_bps: float
    disk_write_bps: float
    net_recv_bps: float
    net_sent_bps: float
    load1: float
    procs_total: int
    procs_running: int
    # --- 深度指标（CPU/磁盘/网络/句柄等） ---
    commit_pct: float = 0.0
    commit_total: int = 0
    cache_bytes: int = 0
    handle_count: int = 0
    net_conns: int = 0
    uptime_sec: float = 0.0
    # --- 多核 / 温度 / 频率 ---
    cpu_cores: list = field(default_factory=list)
    temp_cpu: float | None = None
    cpu_freq: float = 0.0

    def to_dict(self) -> dict:
        return asdict(self)


def _root_path() -> str:
    return os.environ.get("SystemDrive", "C:") + "\\"


class SystemCollector:
    """带状态的有状态采集器（需要前一次计数器才能算速率）。"""

    def __init__(self) -> None:
        self._prev_io = None
        self._prev_net = None
        self._prev_ts: float | None = None
        self._tick = 0
        self.boot_time = psutil.boot_time()
        psutil.cpu_percent(interval=None)  # 预热
        try:
            psutil.cpu_percent(interval=None, percpu=True)  # 多核预热（psutil 独立状态）
        except Exception:
            pass
        self._temp = TemperatureProbe()
        self._temp.start()

    def stop(self) -> None:
        try:
            self._temp.stop()
        except Exception:
            pass

    def collect(self) -> SystemSample:
        self._tick += 1
        now = time.time()
        ts = int(now)

        cpu = float(psutil.cpu_percent(interval=None))
        try:
            cores = [round(float(v), 1) for v in psutil.cpu_percent(interval=None, percpu=True)]
        except Exception:
            cores = []
        try:
            freq = psutil.cpu_freq()
            cpu_freq = round(float(freq.current), 0) if freq else 0.0
        except Exception:
            cpu_freq = 0.0
        vm = psutil.virtual_memory()
        try:
            sw = psutil.swap_memory()
            swap_pct = float(sw.percent)
        except Exception:
            swap_pct = 0.0

        try:
            du = psutil.disk_usage(_root_path())
            disk_pct = float(du.percent)
            disk_free = int(du.free)
        except Exception:
            disk_pct, disk_free = 0.0, 0

        read_bps, write_bps = self._disk_rate()
        recv_bps, sent_bps = self._net_rate()

        try:
            load1 = float(psutil.getloadavg()[0])
        except (OSError, AttributeError):
            load1 = 0.0

        pids = psutil.pids()
        total = len(pids)
        running = self._count_running() if self._tick % 5 == 0 else -1
        if running < 0:
            running = self._running_cache

        self._running_cache = running
        self._prev_ts = now

        # 深度指标：提交内存 / 系统缓存 / 句柄数 / 监听连接数
        perf = winperf.performance_info() or {}
        try:
            conns = psutil.net_connections(kind="tcp")
            net_conns = sum(1 for c in conns if c.status == "LISTEN")
        except Exception:
            net_conns = 0

        return SystemSample(
            ts=ts,
            cpu_pct=round(cpu, 2),
            mem_pct=round(float(vm.percent), 2),
            mem_used=int(vm.total - getattr(vm, "available", vm.free)),
            mem_total=int(vm.total),
            swap_pct=round(swap_pct, 2),
            disk_pct=round(disk_pct, 2),
            disk_free=disk_free,
            disk_read_bps=round(read_bps, 2),
            disk_write_bps=round(write_bps, 2),
            net_recv_bps=round(recv_bps, 2),
            net_sent_bps=round(sent_bps, 2),
            load1=round(load1, 2),
            procs_total=total,
            procs_running=running,
            commit_pct=float(perf.get("commit_pct") or 0.0),
            commit_total=int(perf.get("commit_total") or 0),
            cache_bytes=int(perf.get("cache_bytes") or 0),
            handle_count=int(perf.get("handle_count") or 0),
            net_conns=int(net_conns),
            uptime_sec=round(winperf.uptime_seconds(), 1),
            cpu_cores=cores,
            temp_cpu=self._temp.value(),
            cpu_freq=cpu_freq,
        )

    _running_cache = 0

    def _count_running(self) -> int:
        count = 0
        try:
            for proc in psutil.process_iter(["status"]):
                if (proc.info.get("status") or "") == "running":
                    count += 1
        except Exception:
            pass
        return count

    def _disk_rate(self) -> tuple[float, float]:
        try:
            io = psutil.disk_io_counters()
        except Exception:
            return 0.0, 0.0
        if io is None:
            return 0.0, 0.0
        prev, self._prev_io = self._prev_io, io
        if prev is None or self._prev_ts is None:
            return 0.0, 0.0
        dt = max(time.time() - self._prev_ts, 1e-6)
        read = max(io.read_bytes - prev.read_bytes, 0) / dt
        write = max(io.write_bytes - prev.write_bytes, 0) / dt
        return read, write

    def _net_rate(self) -> tuple[float, float]:
        try:
            net = psutil.net_io_counters()
        except Exception:
            return 0.0, 0.0
        if net is None:
            return 0.0, 0.0
        prev, self._prev_net = self._prev_net, net
        if prev is None or self._prev_ts is None:
            return 0.0, 0.0
        dt = max(time.time() - self._prev_ts, 1e-6)
        recv = max(net.bytes_recv - prev.bytes_recv, 0) / dt
        sent = max(net.bytes_sent - prev.bytes_sent, 0) / dt
        return recv, sent


def host_info() -> dict:
    try:
        vm = psutil.virtual_memory()
        total_mem = int(vm.total)
    except Exception:
        total_mem = 0
    return {
        "hostname": platform.node(),
        "platform": platform.platform(),
        "system": platform.system(),
        "release": platform.release(),
        "cpu_cores": psutil.cpu_count(logical=True),
        "cpu_physical": psutil.cpu_count(logical=False),
        "total_memory": total_mem,
        "boot_time": int(psutil.boot_time()),
        "python": platform.python_version(),
    }