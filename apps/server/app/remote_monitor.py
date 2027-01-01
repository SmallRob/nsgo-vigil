"""远程 Linux 主机监控（SSH 采集，自包含实现）。

设计
----
* **主机清单**：读取 ``$VIGIL_HOME/data/remote.env``（可用 ``VIGIL_REMOTE_ENV``
  或设置项 ``remote_env_file`` 覆盖），格式为 ``REMOTE_<ID>_<FIELD>=value``；
  口令只用于建连，不进入日志、快照或 API 响应。
* **SSH 传输**：由 ``app.ssh_hosts.run_on_host`` 用 paramiko 单次 exec 完成，
  UTF-8/GBK 兜底解码。
* **探针自持**：Vigil 自己的只读 POSIX 探针脚本一次往返取回
  CPU（整机 + 逐核）/ 内存 / 交换区 / 根分区 / 网络 / 磁盘 IO / 进程 / 监听端口，
  解析后写入 Vigil 自己的 SQLite（samples / proc_samples / ports / snapshots /
  events / hosts / agent_heartbeat），与本地采集同一套表结构与保留策略。
* **只读**：远端只执行 cat/grep/ps/ss/df 等只读命令，不做任何清理或写操作，
  因此远程主机不参与自动守护策略与手动清理动作。
* **容错**：单台不可达只影响自己（事件流记录「采集失败 / 恢复」，不拖垮其他主机）；
  调度线程按 ``remote_interval_sec`` 并发采集，每台主机独立 in-flight 与下次到期时间。
"""
from __future__ import annotations

import json
import os
import re
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from typing import Any, Optional

from . import ssh_hosts
from .config import CONFIG, default_remote_env_file, log
from .db import DB, now_ts

REMOTE_PREFIX = "ssh-"

# ---------------------------------------------------------------------------
# POSIX 探针（只读，单次 exec，标记分段）
# ---------------------------------------------------------------------------
PROBE_SCRIPT = r"""
export LC_ALL=C 2>/dev/null
echo "@@META@@"
hostname 2>/dev/null
uname -sr 2>/dev/null
( . /etc/os-release 2>/dev/null; echo "OS=${PRETTY_NAME:-${NAME:-Linux}}" )
echo "UPTIME $(cut -d. -f1 /proc/uptime 2>/dev/null)"
echo "NPROC $(nproc 2>/dev/null || grep -c '^processor' /proc/cpuinfo 2>/dev/null)"
echo "LOAD $(cut -d' ' -f1-3 /proc/loadavg 2>/dev/null)"
echo "CLK $(getconf CLK_TCK 2>/dev/null || echo 100)"
echo "RUNNING $(awk '/^procs_running/{print $2}' /proc/stat 2>/dev/null)"
echo "CONNS $(ss -H -tan state established 2>/dev/null | wc -l)"
echo "@@MEM@@"
cat /proc/meminfo 2>/dev/null
echo "@@DF@@"
df -Pk / 2>/dev/null | tail -n +2
echo "@@PS@@"
ps -eo pid,ppid,user,rss,nlwp,etimes,comm,args --no-headers 2>/dev/null
echo "@@DISKS@@"
ls /sys/block 2>/dev/null
echo "@@TS1@@"
date +%s%N 2>/dev/null
echo "@@STAT1@@"
grep '^cpu' /proc/stat 2>/dev/null
echo "@@NET1@@"
cat /proc/net/dev 2>/dev/null
echo "@@DSTAT1@@"
cat /proc/diskstats 2>/dev/null
echo "@@PSTAT1@@"
awk '{pid=$1; sub(/^[0-9]+ \(.*\) /, ""); split($0, a, " "); print pid, a[12], a[13]}' /proc/[0-9]*/stat 2>/dev/null
sleep 0.5
echo "@@TS2@@"
date +%s%N 2>/dev/null
echo "@@STAT2@@"
grep '^cpu' /proc/stat 2>/dev/null
echo "@@NET2@@"
cat /proc/net/dev 2>/dev/null
echo "@@DSTAT2@@"
cat /proc/diskstats 2>/dev/null
echo "@@PSTAT2@@"
awk '{pid=$1; sub(/^[0-9]+ \(.*\) /, ""); split($0, a, " "); print pid, a[12], a[13]}' /proc/[0-9]*/stat 2>/dev/null
echo "@@TEMP@@"
for z in /sys/class/thermal/thermal_zone*/temp; do [ -r "$z" ] && cat "$z" 2>/dev/null && break; done
echo "@@FREQ@@"
awk '/^cpu MHz/{s+=$4; n++} END{if(n>0) printf "%.1f\n", s/n}' /proc/cpuinfo 2>/dev/null
echo "@@FREQ2@@"
cat /sys/devices/system/cpu/cpu0/cpufreq/scaling_cur_freq 2>/dev/null
echo "@@PORTS@@"
ss -H -tulnp 2>/dev/null | head -120
if ! command -v ss >/dev/null 2>&1; then netstat -tulnp 2>/dev/null | tail -n +3 | head -120; fi
echo "@@END@@"
"""


# ---------------------------------------------------------------------------
# 解析层（纯函数，便于单测）
# ---------------------------------------------------------------------------
def split_sections(text: str) -> dict[str, str]:
    """把 @@MARK@@ 分隔的输出切成 {marker: body}。"""
    sections: dict[str, list[str]] = {}
    current: Optional[str] = None
    for line in (text or "").splitlines():
        marker = line.strip()
        if marker.startswith("@@") and marker.endswith("@@") and len(marker) > 4:
            current = marker[2:-2]
            sections.setdefault(current, [])
            continue
        if current is not None:
            sections[current].append(line)
    return {k: "\n".join(v) for k, v in sections.items()}


def _to_float(v: Any, default: float = 0.0) -> float:
    try:
        return float(v)
    except (TypeError, ValueError):
        return default


def _to_int(v: Any, default: int = 0) -> int:
    try:
        return int(float(v))
    except (TypeError, ValueError):
        return default


def _parse_stat(text: str) -> dict[str, tuple[float, float]]:
    """解析 /proc/stat 的 cpu 行 → {cpuN: (idle+iowait, total)}。"""
    out: dict[str, tuple[float, float]] = {}
    for line in (text or "").splitlines():
        parts = line.split()
        if not parts or not parts[0].startswith("cpu"):
            continue
        vals = [_to_float(x) for x in parts[1:9]]
        if len(vals) < 4:
            continue
        while len(vals) < 8:
            vals.append(0.0)
        idle = vals[3] + vals[4]
        total = sum(vals[:8])
        out[parts[0]] = (idle, total)
    return out


def _cpu_pct(a: tuple[float, float], b: tuple[float, float]) -> Optional[float]:
    d_total = b[1] - a[1]
    d_idle = b[0] - a[0]
    if d_total <= 0:
        return None
    return round(max(0.0, min(100.0, (1.0 - d_idle / d_total) * 100.0)), 1)


def _parse_meminfo(text: str) -> dict[str, float]:
    out: dict[str, float] = {}
    for line in (text or "").splitlines():
        if ":" not in line:
            continue
        k, _, v = line.partition(":")
        parts = v.split()
        if not parts:
            continue
        out[k.strip()] = _to_float(parts[0])
    return out


def _parse_df(text: str) -> dict[str, float]:
    """df -Pk / → disk_pct / disk_free(bytes)。"""
    for line in (text or "").splitlines():
        parts = line.split()
        if len(parts) < 6:
            continue
        total_kb = _to_float(parts[1])
        used_kb = _to_float(parts[2])
        avail_kb = _to_float(parts[3])
        if total_kb <= 0:
            continue
        pct = 0.0
        cap = parts[4].rstrip("%")
        if cap.replace(".", "", 1).isdigit():
            pct = _to_float(cap)
        elif used_kb + avail_kb > 0:
            pct = used_kb * 100.0 / (used_kb + avail_kb)
        return {"disk_pct": round(pct, 1), "disk_free": int(avail_kb * 1024)}
    return {"disk_pct": 0.0, "disk_free": 0}


def _parse_net(text: str) -> tuple[float, float]:
    """累计接收/发送字节（跳过 lo）。"""
    rx = tx = 0.0
    for line in (text or "").splitlines():
        if ":" not in line:
            continue
        name, data = line.split(":", 1)
        if name.strip() == "lo":
            continue
        parts = data.split()
        if len(parts) >= 9:
            rx += _to_float(parts[0])
            tx += _to_float(parts[8])
    return rx, tx


_PART_RE = re.compile(r"^(sd[a-z]+\d+|hd[a-z]+\d+|vd[a-z]+\d+|xvd[a-z]+\d+|nvme\d+n\d+p\d+|mmcblk\d+p\d+|dm-\d+)$")


def _whole_disks(names_text: str) -> set[str]:
    names = {ln.strip() for ln in (names_text or "").splitlines() if ln.strip()}
    if names:
        return names
    return set()


def _parse_diskstats(text: str, whole: set[str]) -> tuple[float, float]:
    """累计读/写字节（只统计整盘，避免分区重复计数）。"""
    r = w = 0.0
    for line in (text or "").splitlines():
        parts = line.split()
        if len(parts) < 14:
            continue
        name = parts[2]
        if whole:
            if name not in whole:
                continue
        elif _PART_RE.match(name):
            continue
        elif name.startswith(("loop", "ram", "sr")):
            continue
        r += _to_float(parts[5]) * 512.0
        w += _to_float(parts[9]) * 512.0
    return r, w


def _parse_pstat(text: str) -> dict[int, tuple[float, float]]:
    """解析 PSTAT 段：pid utime stime。"""
    out: dict[int, tuple[float, float]] = {}
    for line in (text or "").splitlines():
        parts = line.split()
        if len(parts) < 3:
            continue
        try:
            pid = int(parts[0])
        except ValueError:
            continue
        out[pid] = (_to_float(parts[1]), _to_float(parts[2]))
    return out


def _parse_ps(text: str) -> list[dict]:
    rows: list[dict] = []
    for line in (text or "").splitlines():
        line = line.strip()
        if not line:
            continue
        parts = line.split(None, 7)
        if len(parts) < 7:
            continue
        try:
            pid = int(parts[0])
            ppid = int(parts[1])
        except ValueError:
            continue
        rows.append({
            "pid": pid,
            "ppid": ppid,
            "user": parts[2],
            "rss_kb": _to_float(parts[3]),
            "threads": _to_int(parts[4]),
            "etimes": _to_int(parts[5]),
            "comm": parts[6],
            "args": parts[7] if len(parts) > 7 else "",
        })
    return rows


_PORT_PROC_RE = re.compile(r'\("([^"]+)",pid=(\d+)')


def _split_hostport(addr: str) -> tuple[str, int]:
    """'0.0.0.0:22' / '[::]:22' / '127.0.0.53%lo:53' / '*:22' → (ip, port)。"""
    addr = (addr or "").strip()
    if not addr:
        return "", 0
    if addr.startswith("["):
        end = addr.rfind("]")
        if end < 0:
            return "", 0
        ip = addr[1:end]
        rest = addr[end + 1:]
        port = _to_int(rest.lstrip(":"))
        return ip, port
    if ":" in addr:
        ip, _, port_s = addr.rpartition(":")
        ip = ip.split("%", 1)[0]
        return ip, _to_int(port_s)
    return addr, 0


def _parse_ports(text: str) -> list[dict]:
    """解析 ss -H -tulnp（或 netstat -tulnp）监听端口。"""
    out: list[dict] = []
    seen: set[tuple] = set()
    for line in (text or "").splitlines():
        line = line.strip()
        if not line:
            continue
        parts = line.split()
        if not parts:
            continue
        proto_raw = parts[0].lower()
        if proto_raw not in ("tcp", "udp", "tcp6", "udp6"):
            continue
        proto = "tcp" if proto_raw.startswith("tcp") else "udp"
        ip, port, pid, name = "", 0, 0, ""
        if len(parts) >= 6 and parts[1] in ("LISTEN", "UNCONN", "ESTAB", "CLOSE-WAIT", "TIME-WAIT", "SYN-SENT", "FIN-WAIT-1", "FIN-WAIT-2"):
            # ss 格式：Netid State Recv-Q Send-Q Local Peer [Process]
            ip, port = _split_hostport(parts[4])
            m = _PORT_PROC_RE.search(line)
            if m:
                name, pid = m.group(1), _to_int(m.group(2))
        else:
            # netstat 格式：tcp 0 0 0.0.0.0:22 0.0.0.0:* LISTEN 123/sshd
            if len(parts) < 6:
                continue
            ip, port = _split_hostport(parts[3])
            if len(parts) >= 7:
                proc = parts[6]
                if "/" in proc:
                    pid_s, _, name = proc.partition("/")
                    pid = _to_int(pid_s)
                else:
                    name = proc
        if port <= 0 or port > 65535:
            continue
        key = (proto, ip, port, pid)
        if key in seen:
            continue
        seen.add(key)
        out.append({"proto": proto, "ip": ip, "port": port, "pid": pid, "name": name[:60]})
        if len(out) >= 120:
            break
    return out


def _temp_from_raw(raw: str) -> Optional[float]:
    for line in (raw or "").splitlines():
        s = line.strip()
        if not s:
            continue
        v = _to_float(s, -1.0)
        if v <= 0:
            continue
        if v > 1000:
            v /= 1000.0
        if 0 < v < 150:
            return round(v, 1)
    return None


def _freq_from_raw(mhz_raw: str, khz_raw: str) -> float:
    mhz = _to_float((mhz_raw or "").strip().splitlines()[0] if (mhz_raw or "").strip() else "", 0.0)
    if mhz > 0:
        return round(mhz, 0)
    khz = _to_float((khz_raw or "").strip().splitlines()[0] if (khz_raw or "").strip() else "", 0.0)
    if khz > 0:
        return round(khz / 1000.0, 0)
    return 0.0


def parse_probe(raw: str, ts: Optional[int] = None) -> Optional[dict]:
    """解析探针输出 → {meta, sample, processes, ports}；无法解析返回 None。"""
    sections = split_sections(raw)
    if "META" not in sections:
        return None
    meta_lines = [ln.strip() for ln in sections.get("META", "").splitlines()]
    hostname = meta_lines[0] if meta_lines else ""
    kernel = meta_lines[1] if len(meta_lines) > 1 else ""
    meta: dict[str, Any] = {"hostname": hostname, "kernel": kernel, "os": "Linux",
                            "uptime_sec": 0, "cpu_count": 0, "load1": 0.0, "load5": 0.0, "load15": 0.0,
                            "clk_tck": 100.0, "procs_running": 0, "net_conns": 0}
    for line in meta_lines:
        if line.startswith("OS="):
            meta["os"] = line[3:].strip().strip('"') or "Linux"
        elif line.startswith("UPTIME "):
            meta["uptime_sec"] = _to_int(line.split(" ", 1)[1])
        elif line.startswith("NPROC "):
            meta["cpu_count"] = _to_int(line.split(" ", 1)[1])
        elif line.startswith("LOAD "):
            p = line.split()[1:4]
            if len(p) >= 1:
                meta["load1"] = _to_float(p[0])
            if len(p) >= 2:
                meta["load5"] = _to_float(p[1])
            if len(p) >= 3:
                meta["load15"] = _to_float(p[2])
        elif line.startswith("CLK "):
            meta["clk_tck"] = _to_float(line.split(" ", 1)[1], 100.0) or 100.0
        elif line.startswith("RUNNING "):
            meta["procs_running"] = _to_int(line.split(" ", 1)[1])
        elif line.startswith("CONNS "):
            meta["net_conns"] = _to_int(line.split(" ", 1)[1])

    ts = int(ts or now_ts())

    # --- CPU ---
    s1 = _parse_stat(sections.get("STAT1", ""))
    s2 = _parse_stat(sections.get("STAT2", ""))
    cpu_pct = None
    if "cpu" in s1 and "cpu" in s2:
        cpu_pct = _cpu_pct(s1["cpu"], s2["cpu"])
    cores: list[float] = []
    for key in sorted(s1.keys(), key=lambda k: (len(k), k)):
        if key == "cpu" or not key[3:].isdigit():
            continue
        if key in s2:
            v = _cpu_pct(s1[key], s2[key])
            cores.append(0.0 if v is None else v)
    if cpu_pct is None:
        cpu_pct = round(sum(cores) / len(cores), 1) if cores else 0.0

    # --- 采样间隔 dt ---
    t1_raw = (sections.get("TS1", "") or "").strip().splitlines()
    t2_raw = (sections.get("TS2", "") or "").strip().splitlines()
    dt = 0.5
    try:
        t1 = int(t1_raw[0]) if t1_raw else 0
        t2 = int(t2_raw[0]) if t2_raw else 0
        if t1 > 10**17 and t2 > t1:
            dt = max(0.05, min(5.0, (t2 - t1) / 1e9))
    except Exception:
        pass

    # --- 内存 ---
    mi = _parse_meminfo(sections.get("MEM", ""))
    mem_total_kb = mi.get("MemTotal", 0.0)
    mem_avail_kb = mi.get("MemAvailable", -1.0)
    if mem_avail_kb < 0:
        mem_avail_kb = mi.get("MemFree", 0.0) + mi.get("Buffers", 0.0) + mi.get("Cached", 0.0)
    mem_total = int(mem_total_kb * 1024)
    mem_avail = int(mem_avail_kb * 1024)
    mem_used = max(mem_total - mem_avail, 0)
    mem_pct = round(mem_used * 100.0 / mem_total, 1) if mem_total > 0 else 0.0
    swap_total = mi.get("SwapTotal", 0.0)
    swap_free = mi.get("SwapFree", 0.0)
    swap_pct = round((swap_total - swap_free) * 100.0 / swap_total, 1) if swap_total > 0 else 0.0
    cache_bytes = int((mi.get("Buffers", 0.0) + mi.get("Cached", 0.0) + mi.get("SReclaimable", 0.0)) * 1024)
    # Linux 的 Committed_AS/CommitLimit 受 overcommit 策略影响，常见 >100%，
    # 与 Windows 提交内存口径不可比，这里不再上报（客户端对远程主机改看系统缓存）。
    commit_pct = 0.0
    commit_limit = 0.0

    # --- 磁盘 / 网络 / 磁盘 IO ---
    df = _parse_df(sections.get("DF", ""))
    rx1, tx1 = _parse_net(sections.get("NET1", ""))
    rx2, tx2 = _parse_net(sections.get("NET2", ""))
    net_recv = max(rx2 - rx1, 0.0) / dt
    net_sent = max(tx2 - tx1, 0.0) / dt
    whole = _whole_disks(sections.get("DISKS", ""))
    dr1, dw1 = _parse_diskstats(sections.get("DSTAT1", ""), whole)
    dr2, dw2 = _parse_diskstats(sections.get("DSTAT2", ""), whole)
    disk_read = max(dr2 - dr1, 0.0) / dt
    disk_write = max(dw2 - dw1, 0.0) / dt

    # --- 进程 ---
    ps_rows = _parse_ps(sections.get("PS", ""))
    pst1 = _parse_pstat(sections.get("PSTAT1", ""))
    pst2 = _parse_pstat(sections.get("PSTAT2", ""))
    name_by_pid = {r["pid"]: r["comm"] for r in ps_rows}
    clk = meta["clk_tck"] or 100.0
    procs: list[dict] = []
    for r in ps_rows:
        pid = r["pid"]
        pct = 0.0
        a = pst1.get(pid)
        b = pst2.get(pid)
        if a and b:
            d_ticks = (b[0] + b[1]) - (a[0] + a[1])
            if d_ticks >= 0:
                pct = round(d_ticks / clk / dt * 100.0, 1)
        name = (r["comm"] or "").strip()
        if not name and r["args"]:
            name = os.path.basename(r["args"].split()[0])
        procs.append({
            "ts": ts,
            "pid": pid,
            "name": name[:80] or "?",
            "cpu_pct": pct,
            "mem_rss": int(r["rss_kb"] * 1024),
            "threads": r["threads"],
            "username": r["user"],
            "create_time": ts - r["etimes"],
            "handles": 0,
            "io_read_bps": 0.0,
            "io_write_bps": 0.0,
            "ppid": r["ppid"],
            "parent_name": name_by_pid.get(r["ppid"], ""),
        })

    # 落库取内存 Top30 + CPU Top15，去重后按内存倒序
    picked: dict[int, dict] = {}
    for p in sorted(procs, key=lambda x: x["mem_rss"], reverse=True)[:30]:
        picked[p["pid"]] = p
    for p in sorted(procs, key=lambda x: x["cpu_pct"], reverse=True)[:15]:
        picked.setdefault(p["pid"], p)
    top_procs = sorted(picked.values(), key=lambda x: x["mem_rss"], reverse=True)

    # --- 温度 / 频率 ---
    temp = _temp_from_raw(sections.get("TEMP", ""))
    freq = _freq_from_raw(sections.get("FREQ", ""), sections.get("FREQ2", ""))

    sample = {
        "ts": ts,
        "cpu_pct": cpu_pct if cpu_pct is not None else 0.0,
        "mem_pct": mem_pct,
        "mem_used": mem_used,
        "mem_total": mem_total,
        "swap_pct": swap_pct,
        "disk_pct": df["disk_pct"],
        "disk_free": df["disk_free"],
        "disk_read_bps": round(disk_read, 1),
        "disk_write_bps": round(disk_write, 1),
        "net_recv_bps": round(net_recv, 1),
        "net_sent_bps": round(net_sent, 1),
        "load1": meta["load1"],
        "procs_total": len(ps_rows),
        "procs_running": meta.get("procs_running", 0),
        "commit_pct": commit_pct,
        "commit_total": int(commit_limit * 1024),
        "cache_bytes": cache_bytes,
        "handle_count": 0,
        "net_conns": meta.get("net_conns", 0),
        "uptime_sec": meta["uptime_sec"],
        "cpu_cores": cores,
        "temp_cpu": temp,
        "cpu_freq": freq,
    }
    ports = _parse_ports(sections.get("PORTS", ""))
    return {"meta": meta, "sample": sample, "processes": top_procs, "all_processes": procs, "ports": ports}


# ---------------------------------------------------------------------------
# 调度与落库
# ---------------------------------------------------------------------------
SAMPLE_COLS = [
    "ts", "cpu_pct", "mem_pct", "mem_used", "mem_total", "swap_pct",
    "disk_pct", "disk_free", "disk_read_bps", "disk_write_bps",
    "net_recv_bps", "net_sent_bps", "load1", "procs_total", "procs_running",
    "commit_pct", "commit_total", "cache_bytes", "handle_count", "net_conns", "uptime_sec",
    "cpu_cores", "temp_cpu", "cpu_freq",
]
PROC_COLS = ["ts", "pid", "name", "cpu_pct", "mem_rss", "threads", "username", "create_time",
             "handles", "io_read_bps", "io_write_bps", "ppid", "parent_name"]


def _env_file(cfg=None) -> Path:
    """Resolve the SSH hosts env file (setting > env > data/remote.env)."""
    cfg = cfg or CONFIG.get()
    raw = (getattr(cfg, "remote_env_file", "") or "").strip() or os.environ.get("VIGIL_REMOTE_ENV", "")
    if raw:
        return Path(raw).expanduser()
    return Path(default_remote_env_file())


class RemoteMonitor:
    """SSH 远程 Linux 主机采集调度器。"""

    def __init__(self, workers: int = 6):
        self._stop = threading.Event()
        self._thread: Optional[threading.Thread] = None
        self._pool: Optional[ThreadPoolExecutor] = None
        self._workers = workers
        self._lock = threading.RLock()
        self._hosts: list[dict] = []
        self._hosts_at = 0.0
        self._problems: list[str] = []
        self._state: dict[str, dict] = {}
        self._last_error = ""

    # ---------------- SSH hosts ----------------
    def _load_hosts(self, force: bool = False) -> list[dict]:
        now = time.time()
        if not force and self._hosts_at and now - self._hosts_at < 10:
            return self._hosts
        try:
            hosts, problems = ssh_hosts.load_hosts(_env_file())
            if not ssh_hosts.paramiko_available():
                problems = list(problems) + ["paramiko 未安装，无法采集远程主机（pip install paramiko）"]
            with self._lock:
                self._hosts = list(hosts or [])
                self._problems = list(problems or [])
                self._hosts_at = now
        except Exception as exc:
            with self._lock:
                self._problems = [f"读取 remote.env 失败: {exc}"]
        return self._hosts

    # ---------------- 生命周期 ----------------
    def start(self) -> None:
        if self._thread and self._thread.is_alive():
            return
        self._stop.clear()
        self._pool = ThreadPoolExecutor(max_workers=self._workers, thread_name_prefix="vigil-remote")
        self._thread = threading.Thread(target=self._loop, name="vigil-remote-scheduler", daemon=True)
        self._thread.start()
        log("远程主机监控已启动（SSH 采集）")

    def stop(self) -> None:
        self._stop.set()
        if self._pool:
            try:
                self._pool.shutdown(wait=False, cancel_futures=True)
            except Exception:
                pass
            self._pool = None

    # ---------------- 调度 ----------------
    def _new_state(self) -> dict:
        return {
            "in_flight": False,
            "next_due": 0.0,
            "ok": None,
            "latency_ms": None,
            "last_error": "",
            "last_attempt_ts": 0,
            "last_ok_ts": 0,
            "last_snapshot": 0.0,
            "last_high_snapshot": 0.0,
            "high_active": False,
        }

    @staticmethod
    def _disabled_ids(cfg) -> set[str]:
        return {x.strip().lower() for x in (cfg.remote_hosts_disabled or "").split(",") if x.strip()}

    def _effective(self, cfg) -> list[dict]:
        disabled = self._disabled_ids(cfg)
        return [h for h in self._hosts if str(h.get("id", "")).lower() not in disabled]

    def _loop(self) -> None:
        while not self._stop.is_set():
            try:
                cfg = CONFIG.get()
                if cfg.remote_monitor_enabled and ssh_hosts.paramiko_available():
                    self._load_hosts()
                    hosts = self._effective(cfg)
                    now = time.time()
                    ids = {str(h["id"]) for h in hosts}
                    with self._lock:
                        for sid in list(self._state.keys()):
                            if sid not in ids:
                                self._state.pop(sid, None)
                        for h in hosts:
                            sid = str(h["id"])
                            st = self._state.setdefault(sid, self._new_state())
                            if st["in_flight"] or now < st["next_due"]:
                                continue
                            st["in_flight"] = True
                            try:
                                if self._pool is not None:
                                    self._pool.submit(self._job, h, cfg)
                                else:
                                    st["in_flight"] = False
                            except Exception:
                                st["in_flight"] = False
            except Exception as exc:
                log(f"远程采集调度异常: {exc!r}")
            self._stop.wait(0.5)

    def _job(self, host: dict, cfg) -> None:
        sid = str(host.get("id"))
        try:
            self.collect_host(host, cfg)
        except Exception as exc:
            log(f"远程采集任务异常 {sid}: {exc!r}")
        finally:
            with self._lock:
                st = self._state.setdefault(sid, self._new_state())
                st["in_flight"] = False
                st["next_due"] = time.time() + max(int(cfg.remote_interval_sec or 20), 5)

    # ---------------- 单台采集 ----------------
    def collect_host(self, host: dict, cfg=None) -> dict:
        """采集一台远程主机并落库。永不抛异常；返回 {ok, error, latency_ms, host_id}。"""
        cfg = cfg or CONFIG.get()
        short_id = str(host.get("id"))
        host_id = REMOTE_PREFIX + short_id
        started = time.time()
        ts = now_ts()
        timeout = max(3, min(int(cfg.remote_timeout_sec or 20), 120))
        try:
            rc, out, err = ssh_hosts.run_on_host(host, PROBE_SCRIPT, timeout=timeout)
        except Exception as exc:
            return self._record_failure(host, host_id, ts, f"{type(exc).__name__}: {exc}", started)
        latency_ms = int((time.time() - started) * 1000)
        if "@@META@@" not in (out or ""):
            msg = (err or out or "远程主机无输出").strip().replace("\r", " ")[:240]
            return self._record_failure(host, host_id, ts, msg, started)
        try:
            parsed = parse_probe(out, ts=ts)
        except Exception as exc:
            return self._record_failure(host, host_id, ts, f"解析探针输出失败: {exc!r}", started)
        if not parsed or parsed["sample"].get("mem_total", 0) <= 0:
            return self._record_failure(host, host_id, ts, "探针输出缺少内存信息", started)
        first_seen = DB.query_one("SELECT id FROM hosts WHERE id=?", (host_id,)) is None
        try:
            self._store_success(host, host_id, parsed, latency_ms, cfg)
        except Exception as exc:
            log(f"远程数据落库失败 {host_id}: {exc!r}")
            return {"ok": False, "error": f"落库失败: {exc!r}", "latency_ms": latency_ms, "host_id": host_id}
        with self._lock:
            st = self._state.setdefault(short_id, self._new_state())
            prev = st.get("ok")
            st["ok"] = True
            st["latency_ms"] = latency_ms
            st["last_error"] = ""
            st["last_attempt_ts"] = ts
            st["last_ok_ts"] = ts
        if prev is False:
            self._event(host_id, "success", "remote", f"远程主机恢复采集：{host.get('name') or short_id}",
                        f"SSH 采集恢复，延迟 {latency_ms} ms")
        elif prev is None and first_seen:
            self._event(host_id, "info", "remote", f"远程主机已接入监控：{host.get('name') or short_id}",
                        f"SSH 采集成功，延迟 {latency_ms} ms · {parsed['meta'].get('os', 'Linux')}")
        return {"ok": True, "error": "", "latency_ms": latency_ms, "host_id": host_id}

    def _record_failure(self, host: dict, host_id: str, ts: int, error: str, started: float) -> dict:
        latency_ms = int((time.time() - started) * 1000)
        short_id = str(host.get("id"))
        try:
            meta = {
                "kind": "ssh", "addr": host.get("host"), "port": int(host.get("port") or 22),
                "user": host.get("user"), "group": host.get("group") or "", "note": host.get("note") or "",
                "latency_ms": latency_ms, "ok": False, "last_error": error,
            }
            DB.execute(
                """INSERT INTO agent_heartbeat(host_id, ts, meta) VALUES(?,?,?)
                   ON CONFLICT(host_id) DO UPDATE SET ts=excluded.ts, meta=excluded.meta""",
                (host_id, ts, json.dumps(meta, ensure_ascii=False)),
            )
        except Exception:
            pass
        with self._lock:
            st = self._state.setdefault(short_id, self._new_state())
            prev = st.get("ok")
            st["ok"] = False
            st["latency_ms"] = latency_ms
            st["last_error"] = error
            st["last_attempt_ts"] = ts
        if prev is not False:
            self._event(host_id, "danger", "remote", f"远程主机采集失败：{host.get('name') or short_id}", error[:240])
        return {"ok": False, "error": error, "latency_ms": latency_ms, "host_id": host_id}

    def _store_success(self, host: dict, host_id: str, parsed: dict, latency_ms: int, cfg) -> None:
        ts = int(parsed["sample"]["ts"])
        meta = parsed["meta"]
        name = str(host.get("name") or host.get("id") or host_id)
        platform = "Linux"
        if meta.get("os"):
            platform = f"Linux · {meta['os']}"
        platform = platform[:120]
        DB.execute(
            """INSERT INTO hosts(id, name, platform, first_seen, last_seen) VALUES(?,?,?,?,?)
               ON CONFLICT(id) DO UPDATE SET name=excluded.name, platform=excluded.platform,
               last_seen=excluded.last_seen""",
            (host_id, name, platform, ts, ts),
        )
        hb_meta = {
            "kind": "ssh", "addr": host.get("host"), "port": int(host.get("port") or 22),
            "user": host.get("user"), "group": host.get("group") or "", "note": host.get("note") or "",
            "latency_ms": latency_ms, "ok": True, "last_error": "", "last_ok_ts": ts,
        }
        DB.execute(
            """INSERT INTO agent_heartbeat(host_id, ts, meta) VALUES(?,?,?)
               ON CONFLICT(host_id) DO UPDATE SET ts=excluded.ts, meta=excluded.meta""",
            (host_id, ts, json.dumps(hb_meta, ensure_ascii=False)),
        )

        s = parsed["sample"]
        vals = []
        for c in SAMPLE_COLS:
            v = s.get(c)
            if c == "cpu_cores":
                v = json.dumps(v or [], separators=(",", ":"))
            vals.append(v)
        sql = f"INSERT INTO samples(host_id,{','.join(SAMPLE_COLS)}) VALUES(?{',?' * len(SAMPLE_COLS)})"
        DB.execute(sql, [host_id] + vals)

        procs = parsed.get("processes") or []
        if procs:
            rows = [[host_id] + [p.get(c) for c in PROC_COLS] for p in procs]
            sql = f"INSERT INTO proc_samples(host_id,{','.join(PROC_COLS)}) VALUES(?{',?' * len(PROC_COLS)})"
            DB.executemany(sql, rows)

        ports = parsed.get("ports") or []
        if ports:
            DB.executemany(
                "INSERT INTO ports(host_id, ts, proto, ip, port, pid, name) VALUES(?,?,?,?,?,?,?)",
                [(host_id, ts, p["proto"], p["ip"], p["port"], p["pid"], p["name"]) for p in ports],
            )
            DB.execute("DELETE FROM ports WHERE host_id=? AND ts < ?", (host_id, ts - 600))

        self._maybe_snapshot(host_id, s, procs, cfg)

    def _maybe_snapshot(self, host_id: str, sample: dict, procs: list[dict], cfg) -> None:
        if not getattr(cfg, "snapshot_enabled", True):
            return
        short_id = host_id[len(REMOTE_PREFIX):] if host_id.startswith(REMOTE_PREFIX) else host_id
        now = float(sample.get("ts") or now_ts())
        with self._lock:
            st = self._state.setdefault(short_id, self._new_state())
            periodic_due = (now - st["last_snapshot"]) >= max(int(cfg.snapshot_interval_sec or 300), 30)
            high = (float(sample.get("cpu_pct") or 0) >= cfg.snapshot_high_cpu_pct) or \
                   (float(sample.get("mem_pct") or 0) >= cfg.snapshot_high_mem_pct)
            rising = high and not st["high_active"]
            st["high_active"] = high
            high_due = rising and (now - st["last_high_snapshot"]) >= 60
            if not periodic_due and not high_due:
                return
            if periodic_due:
                st["last_snapshot"] = now
            if high_due:
                st["last_high_snapshot"] = now
        trigger = "high" if high else "periodic"
        try:
            sys_json = json.dumps(sample, ensure_ascii=False, separators=(",", ":"))
            procs_json = json.dumps(procs[:25], ensure_ascii=False, separators=(",", ":"))
            DB.execute(
                """INSERT INTO snapshots(host_id, ts, trigger, cpu_pct, mem_pct, disk_read_bps, disk_write_bps,
                                         net_recv_bps, net_sent_bps, system_json, procs_json)
                   VALUES(?,?,?,?,?,?,?,?,?,?,?)""",
                (host_id, int(sample["ts"]), trigger, sample.get("cpu_pct"), sample.get("mem_pct"),
                 sample.get("disk_read_bps"), sample.get("disk_write_bps"),
                 sample.get("net_recv_bps"), sample.get("net_sent_bps"), sys_json, procs_json),
            )
        except Exception as exc:
            log(f"远程快照保存失败 {host_id}: {exc!r}")

    @staticmethod
    def _event(host_id: str, level: str, kind: str, title: str, detail: str, value: float = 0.0) -> None:
        try:
            DB.execute(
                "INSERT INTO events(host_id, ts, level, kind, title, detail, value) VALUES(?,?,?,?,?,?,?)",
                (host_id, now_ts(), level, kind, title, detail, value),
            )
        except Exception:
            pass

    # ---------------- 对外接口 ----------------
    def status(self) -> dict:
        cfg = CONFIG.get()
        available = ssh_hosts.paramiko_available()
        hosts = self._load_hosts(force=True)
        disabled = self._disabled_ids(cfg)
        now = time.time()
        interval = max(int(cfg.remote_interval_sec or 20), 5)
        out: list[dict] = []
        for h in hosts:
            sid = str(h.get("id"))
            hid = REMOTE_PREFIX + sid
            row = DB.query_one("SELECT id, name, platform, last_seen FROM hosts WHERE id=?", (hid,)) or {}
            hb = DB.query_one("SELECT ts, meta FROM agent_heartbeat WHERE host_id=?", (hid,))
            meta: dict = {}
            if hb and hb.get("meta"):
                try:
                    meta = json.loads(hb["meta"])
                except Exception:
                    meta = {}
            latest = DB.query_one(
                "SELECT ts, cpu_pct, mem_pct, load1 FROM samples WHERE host_id=? ORDER BY ts DESC LIMIT 1",
                (hid,),
            )
            last_seen = float(row.get("last_seen") or 0)
            with self._lock:
                st = self._state.get(sid, {})
                in_flight = bool(st.get("in_flight"))
            out.append({
                "id": hid,
                "short_id": sid,
                "name": h.get("name") or sid,
                "host": h.get("host") or "",
                "port": int(h.get("port") or 22),
                "user": h.get("user") or "",
                "group": h.get("group") or "",
                "note": h.get("note") or "",
                "enabled": sid.lower() not in disabled,
                "online": bool(last_seen and now - last_seen <= max(3 * interval, 60)),
                "in_flight": in_flight,
                "last_seen": int(last_seen),
                "last_ok_ts": int(meta.get("last_ok_ts") or last_seen or 0),
                "latency_ms": meta.get("latency_ms"),
                "last_error": meta.get("last_error") or "",
                "platform": row.get("platform") or "",
                "latest": latest,
            })
        out.sort(key=lambda x: (x.get("group") or "", x.get("name") or ""))
        err = ""
        if not available:
            err = "paramiko 未安装，无法采集远程主机（pip install paramiko）"
        return {
            "available": bool(available),
            "error": err,
            "env_file": str(_env_file(cfg)),
            "enabled": bool(cfg.remote_monitor_enabled),
            "interval_sec": interval,
            "timeout_sec": max(3, min(int(cfg.remote_timeout_sec or 20), 120)),
            "problems": list(self._problems),
            "hosts": out,
            "count": len(out),
            "online": sum(1 for x in out if x["online"]),
        }

    def collect_now(self, short_id: str) -> dict:
        """立即采集一台主机（不受调度周期限制）。"""
        cfg = CONFIG.get()
        if not ssh_hosts.paramiko_available():
            return {"ok": False, "error": "paramiko 未安装，无法采集远程主机（pip install paramiko）", "latency_ms": 0}
        hosts = self._load_hosts(force=True)
        host = next((h for h in hosts if str(h.get("id")) == short_id), None)
        if host is None:
            return {"ok": False, "error": f"未找到远程主机 {short_id}", "latency_ms": 0}
        with self._lock:
            st = self._state.setdefault(short_id, self._new_state())
            if st["in_flight"]:
                return {"ok": False, "error": "该主机正在采集中，请稍候", "latency_ms": 0}
            st["in_flight"] = True
        try:
            res = self.collect_host(host, cfg)
        finally:
            with self._lock:
                st = self._state.setdefault(short_id, self._new_state())
                st["in_flight"] = False
                st["next_due"] = time.time() + max(int(cfg.remote_interval_sec or 20), 5)
        return res

    def set_host_enabled(self, short_id: str, enabled: bool) -> bool:
        cfg = CONFIG.get()
        ids = self._disabled_ids(cfg)
        changed = False
        if enabled and short_id.lower() in ids:
            ids.discard(short_id.lower())
            changed = True
        elif not enabled and short_id.lower() not in ids:
            ids.add(short_id.lower())
            changed = True
        if changed:
            CONFIG.update({"remote_hosts_disabled": ",".join(sorted(ids))})
        if enabled:
            with self._lock:
                st = self._state.setdefault(short_id, self._new_state())
                st["next_due"] = 0.0
        return changed


REMOTE = RemoteMonitor()
