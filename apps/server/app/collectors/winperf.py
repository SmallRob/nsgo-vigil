"""Windows 深度指标（ctypes 直调性能计数器）。

psutil 拿不到 / 不好拿的几项，这里用 ctypes 直调系统 API 补齐：
- GetPerformanceInfo : 提交内存(commit)、系统缓存(standby+modified)、句柄数、进程/线程数
- GetProcessHandleCount : 单进程句柄数（泄漏的经典信号）
- GetProcessIoCounters  : 单进程累计读写字节（换算成速率）
- GetTickCount64        : 开机时长

非 Windows 平台全部返回 None，调用方按「无该指标」处理。
"""
from __future__ import annotations

import ctypes
import ctypes.wintypes as wt
import platform
import time

IS_WINDOWS = platform.system() == "Windows"

if IS_WINDOWS:
    _kernel32 = ctypes.WinDLL("kernel32", use_last_error=True)
    _psapi = ctypes.WinDLL("psapi", use_last_error=True)

    class _PERFORMANCE_INFORMATION(ctypes.Structure):
        """旧版布局（Windows 7/2008，sizeof=88）。"""

        _fields_ = [
            ("cb", wt.DWORD),
            ("CommitTotal", wt.DWORD),
            ("CommitLimit", wt.DWORD),
            ("CommitPeak", wt.DWORD),
            ("PhysicalTotal", ctypes.c_size_t),
            ("PhysicalAvailable", ctypes.c_size_t),
            ("SystemCache", ctypes.c_size_t),
            ("KernelTotal", ctypes.c_size_t),
            ("KernelPaged", ctypes.c_size_t),
            ("KernelNonpaged", ctypes.c_size_t),
            ("PageSize", ctypes.c_size_t),
            ("HandleCount", wt.DWORD),
            ("ProcessCount", wt.DWORD),
            ("ThreadCount", wt.DWORD),
        ]

    class _PERFORMANCE_INFORMATION_NEW(ctypes.Structure):
        """新版布局（Windows 10+，sizeof=104）：多一个保留 DWORD，计数项升级为 64 位。"""

        _fields_ = [
            ("cb", wt.DWORD),
            ("Reserved", wt.DWORD),
            ("CommitTotal", ctypes.c_size_t),
            ("CommitLimit", ctypes.c_size_t),
            ("CommitPeak", ctypes.c_size_t),
            ("PhysicalTotal", ctypes.c_size_t),
            ("PhysicalAvailable", ctypes.c_size_t),
            ("SystemCache", ctypes.c_size_t),
            ("KernelTotal", ctypes.c_size_t),
            ("KernelPaged", ctypes.c_size_t),
            ("KernelNonpaged", ctypes.c_size_t),
            ("PageSize", ctypes.c_size_t),
            ("HandleCount", wt.DWORD),
            ("ProcessCount", wt.DWORD),
            ("ThreadCount", wt.DWORD),
        ]

    _psapi.GetPerformanceInfo.argtypes = [ctypes.c_void_p, wt.DWORD]
    _psapi.GetPerformanceInfo.restype = wt.BOOL

    _kernel32.GetProcessHandleCount.argtypes = [wt.HANDLE, ctypes.POINTER(wt.DWORD)]
    _kernel32.GetProcessHandleCount.restype = wt.BOOL

    class _IO_COUNTERS(ctypes.Structure):
        _fields_ = [
            ("ReadOperationCount", ctypes.c_ulonglong),
            ("WriteOperationCount", ctypes.c_ulonglong),
            ("OtherOperationCount", ctypes.c_ulonglong),
            ("ReadTransferCount", ctypes.c_ulonglong),
            ("WriteTransferCount", ctypes.c_ulonglong),
            ("OtherTransferCount", ctypes.c_ulonglong),
        ]

    _kernel32.GetProcessIoCounters.argtypes = [wt.HANDLE, ctypes.POINTER(_IO_COUNTERS)]
    _kernel32.GetProcessIoCounters.restype = wt.BOOL

    _kernel32.GetTickCount64.restype = ctypes.c_ulonglong

    PROCESS_QUERY_LIMITED_INFORMATION = 0x1000
    PROCESS_QUERY_INFORMATION = 0x0400


def performance_info() -> dict | None:
    """提交内存 / 系统缓存 / 句柄数等系统级深度指标。

    实测坑：GetPerformanceInfo 的结构布局在 Windows 10+ 变了
    （新增保留 DWORD、计数项变 64 位，sizeof 88 -> 104），
    用错布局会直接返回 FALSE + ERROR_INSUFFICIENT_BUFFER(24)。
    这里两种布局都试，并用 PageSize/CommitLimit 做有效性校验。
    """
    if not IS_WINDOWS:
        return None

    for struct_cls in (_PERFORMANCE_INFORMATION_NEW, _PERFORMANCE_INFORMATION):
        size = ctypes.sizeof(struct_cls)
        info = struct_cls()
        info.cb = size
        try:
            if not _psapi.GetPerformanceInfo(ctypes.byref(info), size):
                continue
        except Exception:
            continue

        page = int(info.PageSize or 0)
        commit_total = int(info.CommitTotal) * page
        commit_limit = int(info.CommitLimit) * page
        # 校验：页大小必须是 4K/16K/64K，且提交上限不小于已提交
        if page not in (4096, 16384, 65536) or commit_limit < commit_total:
            continue

        return {
            "commit_total": commit_total,
            "commit_limit": commit_limit,
            "commit_pct": round(commit_total / commit_limit * 100, 2) if commit_limit else 0.0,
            "commit_peak": int(info.CommitPeak) * page,
            "cache_bytes": int(info.SystemCache) * page,
            "physical_total": int(info.PhysicalTotal) * page,
            "physical_available": int(info.PhysicalAvailable) * page,
            "kernel_total": int(info.KernelTotal) * page,
            "kernel_paged": int(info.KernelPaged) * page,
            "kernel_nonpaged": int(info.KernelNonpaged) * page,
            "handle_count": int(info.HandleCount),
            "process_count": int(info.ProcessCount),
            "thread_count": int(info.ThreadCount),
            "page_size": page,
        }
    return None


def process_handle_count(pid: int) -> int | None:
    """进程句柄数。句柄泄漏时该值会单调上升。"""
    if not IS_WINDOWS:
        return None
    handle = _kernel32.OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION, False, pid)
    if not handle:
        return None
    try:
        count = wt.DWORD()
        if not _kernel32.GetProcessHandleCount(handle, ctypes.byref(count)):
            return None
        return int(count.value)
    except Exception:
        return None
    finally:
        _kernel32.CloseHandle(handle)


def process_io_bytes(pid: int) -> tuple[int, int] | None:
    """进程累计 (读字节, 写字节)。"""
    if not IS_WINDOWS:
        return None
    handle = _kernel32.OpenProcess(PROCESS_QUERY_INFORMATION, False, pid)
    if not handle:
        return None
    try:
        counters = _IO_COUNTERS()
        if not _kernel32.GetProcessIoCounters(handle, ctypes.byref(counters)):
            return None
        return int(counters.ReadTransferCount), int(counters.WriteTransferCount)
    except Exception:
        return None
    finally:
        _kernel32.CloseHandle(handle)


def uptime_seconds() -> float:
    if IS_WINDOWS:
        try:
            return float(_kernel32.GetTickCount64()) / 1000.0
        except Exception:
            pass
    try:
        import psutil
        return float(time.time() - psutil.boot_time())
    except Exception:
        return 0.0


def listening_ports(limit: int = 200) -> list[dict]:
    """本机 TCP 监听端口快照。"""
    try:
        import psutil
    except Exception:
        return []
    out: list[dict] = []
    try:
        conns = psutil.net_connections(kind="tcp")
    except Exception:
        try:
            conns = psutil.net_connections(kind="inet")
        except Exception:
            return []
    for c in conns:
        if c.status != "LISTEN" or not c.laddr:
            continue
        name = ""
        if c.pid:
            try:
                import psutil as _p
                name = _p.Process(c.pid).name()
            except Exception:
                name = ""
        out.append({
            "proto": "tcp",
            "ip": c.laddr.ip,
            "port": c.laddr.port,
            "pid": c.pid or 0,
            "name": name,
        })
        if len(out) >= limit:
            break
    out.sort(key=lambda x: x["port"])
    return out
