"""内存回收动作（Windows）。

三种力度，从温和到激进：
1. light_recycle  轻量回收：只对目标进程调用 EmptyWorkingSet，压低工作集，不动系统。
2. deep_clean     深度清理：全量非关键进程 EmptyWorkingSet + 修剪 Standby List。
3. purge_standby  仅修剪 Standby List（需要 SeProfileSingleProcessPrivilege）。

需要 SeProfileSingleProcessPrivilege / SeIncreaseQuotaPrivilege，
普通管理员进程用 AdjustTokenPrivileges 打开即可。
"""
from __future__ import annotations

import ctypes
import os
import platform
import time
from ctypes import wintypes

IS_WINDOWS = platform.system() == "Windows"

# 永不触碰的系统/关键进程
PROTECTED_NAMES = {
    "system", "system idle process", "registry", "memory compression", "smss.exe",
    "csrss.exe", "wininit.exe", "winlogon.exe", "services.exe", "lsass.exe",
    "svchost.exe", "fontdrvhost.exe", "dwm.exe", "spoolsv.exe",
    "taskhostw.exe", "vigil.exe", "python.exe", "pythonw.exe",
    # 数据库 / 中间件：裁剪工作集会直接把缓冲池打回磁盘，代价远大于收益
    "sqlservr.exe", "sqlagent.exe", "sqlbrowser.exe", "postgres.exe", "postmaster.exe",
    "mysqld.exe", "mariadbd.exe", "oracle.exe", "mongod.exe", "redis-server.exe",
    "elasticsearch.exe", "kafka-server-start.bat", "java.exe",
    # 安全软件：裁剪会触发其重新加载，徒增负载
    "msmpeng.exe", "avp.exe", "aavrp.exe", "usysdiag.exe",
    # 应用宿主：IIS 工作进程裁剪会导致请求抖动
    "w3wp.exe",
}

# 允许被 trim 的系统外壳（可回收但优先级低）
SAFE_TO_TRIM = {"explorer.exe", "msedge.exe", "chrome.exe"}

# 小于该内存的进程不值得裁剪（裁剪有成本，收益可忽略）
MIN_TRIM_RSS = 128 * 1024 * 1024


def _enable_privileges(names: list[str]) -> list[str]:
    """给当前进程令牌打开指定特权。返回成功启用的特权名列表。

    坑：ctypes 默认 restype 是 c_int，GetCurrentProcess() 返回的伪句柄
    在 64 位上会被截断，OpenProcessToken 必然失败（表现为特权列表为空，
    NtSetSystemInformation 随后返回 STATUS_PRIVILEGE_NOT_HELD 0xC0000061）。
    所以必须显式声明 HANDLE / argtypes，并检查 AdjustTokenPrivileges 之后的
    GetLastError（该 API 失败时也返回 TRUE）。
    """
    if not IS_WINDOWS:
        return []
    advapi = ctypes.WinDLL("advapi32", use_last_error=True)
    kernel = ctypes.WinDLL("kernel32", use_last_error=True)

    TOKEN_ADJUST_PRIVILEGES = 0x0020
    TOKEN_QUERY = 0x0008
    SE_PRIVILEGE_ENABLED = 0x0002
    ERROR_SUCCESS = 0

    class LUID(ctypes.Structure):
        _fields_ = [("LowPart", wintypes.DWORD), ("HighPart", wintypes.LONG)]

    class LUID_AND_ATTRIBUTES(ctypes.Structure):
        _fields_ = [("Luid", LUID), ("Attributes", wintypes.DWORD)]

    class TOKEN_PRIVILEGES(ctypes.Structure):
        _fields_ = [("PrivilegeCount", wintypes.DWORD), ("Privileges", LUID_AND_ATTRIBUTES * 8)]

    kernel.GetCurrentProcess.argtypes = []
    kernel.GetCurrentProcess.restype = wintypes.HANDLE
    kernel.CloseHandle.argtypes = [wintypes.HANDLE]
    kernel.CloseHandle.restype = wintypes.BOOL
    advapi.LookupPrivilegeValueW.argtypes = [wintypes.LPCWSTR, wintypes.LPCWSTR, ctypes.POINTER(LUID)]
    advapi.LookupPrivilegeValueW.restype = wintypes.BOOL
    advapi.OpenProcessToken.argtypes = [wintypes.HANDLE, wintypes.DWORD, ctypes.POINTER(wintypes.HANDLE)]
    advapi.OpenProcessToken.restype = wintypes.BOOL
    advapi.AdjustTokenPrivileges.argtypes = [
        wintypes.HANDLE, wintypes.BOOL, ctypes.POINTER(TOKEN_PRIVILEGES),
        wintypes.DWORD, ctypes.c_void_p, ctypes.c_void_p,
    ]
    advapi.AdjustTokenPrivileges.restype = wintypes.BOOL

    ok: list[str] = []
    for name in names:
        try:
            luid = LUID()
            if not advapi.LookupPrivilegeValueW(None, name, ctypes.byref(luid)):
                continue
            token = wintypes.HANDLE()
            if not advapi.OpenProcessToken(kernel.GetCurrentProcess(),
                                          TOKEN_ADJUST_PRIVILEGES | TOKEN_QUERY,
                                          ctypes.byref(token)):
                continue
            try:
                tp = TOKEN_PRIVILEGES()
                tp.PrivilegeCount = 1
                tp.Privileges[0].Luid = luid
                tp.Privileges[0].Attributes = SE_PRIVILEGE_ENABLED
                ctypes.set_last_error(0)
                if not advapi.AdjustTokenPrivileges(token, False, ctypes.byref(tp), 0, None, None):
                    continue
                if ctypes.get_last_error() != ERROR_SUCCESS:
                    continue
                ok.append(name)
            finally:
                kernel.CloseHandle(token)
        except Exception:
            continue
    return ok


def ensure_privileges() -> list[str]:
    return _enable_privileges([
        "SeProfileSingleProcessPrivilege",
        "SeIncreaseQuotaPrivilege",
        "SeDebugPrivilege",
    ])


def empty_working_set(pid: int) -> bool:
    """压缩指定进程工作集（物理内存归还给系统）。"""
    if not IS_WINDOWS:
        return False
    try:
        PROCESS_QUERY_INFORMATION = 0x0400
        PROCESS_SET_QUOTA = 0x0100
        handle = ctypes.windll.kernel32.OpenProcess(
            PROCESS_QUERY_INFORMATION | PROCESS_SET_QUOTA, False, pid
        )
        if not handle:
            return False
        try:
            return bool(ctypes.windll.psapi.EmptyWorkingSet(handle))
        finally:
            ctypes.windll.kernel32.CloseHandle(handle)
    except Exception:
        return False


def purge_standby_list() -> bool:
    """修剪 Standby List（未文档化 API，需 SeProfileSingleProcessPrivilege）。

    正确用法：NtSetSystemInformation(SystemMemoryListInformation=0x50, &cmd, sizeof(cmd), NULL)，
    其中 cmd 就是一个 4 字节的 SYSTEM_MEMORY_LIST_COMMAND{Command=4}。
    传 header 或传错长度都会返回 STATUS_INVALID_PARAMETER / STATUS_PRIVILEGE_NOT_HELD。
    """
    if not IS_WINDOWS:
        return False

    class SYSTEM_MEMORY_LIST_COMMAND(ctypes.Structure):
        _fields_ = [("Command", ctypes.c_ulong)]

    MemoryPurgeStandbyList = 4
    SystemMemoryListInformation = 0x50

    ensure_privileges()

    ntdll = ctypes.WinDLL("ntdll")
    ntdll.NtSetSystemInformation.argtypes = [
        ctypes.c_ulong, ctypes.c_void_p, ctypes.c_ulong, ctypes.c_void_p
    ]
    ntdll.NtSetSystemInformation.restype = ctypes.c_long

    cmd = SYSTEM_MEMORY_LIST_COMMAND(Command=MemoryPurgeStandbyList)
    try:
        status = ntdll.NtSetSystemInformation(
            SystemMemoryListInformation,
            ctypes.byref(cmd),
            ctypes.sizeof(cmd),
            None,
        )
        return (status & 0xFFFFFFFF) == 0
    except Exception:
        return False


def _target_processes(include_all: bool, extra_protected: str = "") -> list[tuple[int, str]]:
    import psutil
    protected = {p.lower() for p in PROTECTED_NAMES}
    if extra_protected:
        protected |= {p.strip().lower() for p in extra_protected.split(",") if p.strip()}
    out: list[tuple[int, str]] = []
    for proc in psutil.process_iter(["pid", "name", "memory_info"]):
        try:
            name = (proc.info.get("name") or "").lower()
            if not name or name in protected:
                continue
            rss = getattr(proc.info.get("memory_info"), "rss", 0) or 0
            if rss < MIN_TRIM_RSS:
                continue
            if proc.pid == os.getpid():
                continue
            out.append((proc.pid, proc.info.get("name") or ""))
        except Exception:
            continue
    return out


def light_recycle(extra_protected: str = "", top_n: int = 12) -> dict:
    """轻量回收：压缩占用最高的若干进程工作集。"""
    ensure_privileges()
    import psutil
    candidates = []
    for proc in psutil.process_iter(["pid", "name", "memory_info"]):
        try:
            name = (proc.info.get("name") or "").lower()
            if not name or name in {p.lower() for p in PROTECTED_NAMES}:
                continue
            rss = proc.info["memory_info"].rss
            if rss < MIN_TRIM_RSS:
                continue
            candidates.append((rss, proc.pid, proc.info.get("name") or ""))
        except Exception:
            continue
    candidates.sort(reverse=True)
    trimmed = []
    for rss, pid, name in candidates[:top_n]:
        if empty_working_set(pid):
            trimmed.append({"pid": pid, "name": name, "rss": rss})
    return {
        "action": "light_recycle",
        "trimmed": trimmed,
        "count": len(trimmed),
        "reclaimed_hint": sum(i["rss"] for i in trimmed),
        "ts": int(time.time()),
    }


def deep_clean(extra_protected: str = "", standby: bool = True) -> dict:
    """深度清理：全量工作集压缩 +（可选）Standby List 修剪。"""
    ensure_privileges()
    targets = _target_processes(True, extra_protected)
    trimmed = []
    for pid, name in targets:
        if empty_working_set(pid):
            trimmed.append({"pid": pid, "name": name})
    standby_ok = purge_standby_list() if standby else False
    return {
        "action": "deep_clean",
        "trimmed": trimmed,
        "count": len(trimmed),
        "standby_purged": standby_ok,
        "ts": int(time.time()),
    }
