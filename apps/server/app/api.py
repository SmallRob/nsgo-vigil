"""REST API + SSE 实时推送。"""
from __future__ import annotations

import asyncio
import csv
import io
import json
import time
from datetime import datetime, timedelta

from fastapi import APIRouter, HTTPException, Request
from fastapi.responses import JSONResponse, Response, StreamingResponse

from . import access, diagnostics
from .config import CONFIG
from .db import DB, now_ts
from .engine import ENGINE
from .remote_monitor import REMOTE
from .collectors.system import host_info

router = APIRouter()

WINDOWS = {
    "15m": 900,
    "30m": 1800,
    "1h": 3600,
    "3h": 10800,
    "6h": 21600,
    "12h": 43200,
    "24h": 86400,
    "7d": 604800,
}

SERIES_METRICS = {
    "mem_pct": "内存占用 %",
    "cpu_pct": "CPU 占用 %",
    "disk_pct": "磁盘占用 %",
    "swap_pct": "交换区占用 %",
    "net_recv_bps": "下行速率 B/s",
    "net_sent_bps": "上行速率 B/s",
    "disk_read_bps": "磁盘读 B/s",
    "disk_write_bps": "磁盘写 B/s",
    "commit_pct": "提交内存 %",
    "cache_bytes": "系统缓存字节",
    "handle_count": "系统句柄数",
}


def _cfg():
    return CONFIG.get()


def _host_id(host_id: str = "") -> str:
    return host_id or _cfg().host_id


def _parse_cores(val):
    if isinstance(val, list):
        return val
    if not val:
        return []
    try:
        out = json.loads(val)
        return out if isinstance(out, list) else []
    except Exception:
        return []


def _norm_system(sysd: dict | None) -> dict:
    """把 DB 行/实时快照统一成前端可消费的系统指标字典（cpu_cores 永远为数组）。"""
    if not sysd:
        return {}
    out = dict(sysd)
    out.pop("id", None)
    out["cpu_cores"] = _parse_cores(out.get("cpu_cores"))
    return out


def _proc_latest(host_id: str) -> list[dict]:
    """最新一批进程采样：本机优先用引擎实时全量（含 CPU/IO），远程用落库批次。"""
    cfg = _cfg()
    local = host_id == cfg.host_id
    if local:
        live = ENGINE.live()
        allp = live.get("procs_all") or []
        if allp:
            return [dict(p) for p in allp]
    rows = DB.query(
        """SELECT ts, pid, name, cpu_pct, mem_rss, threads, username, handles,
                  io_read_bps, io_write_bps, ppid, parent_name
           FROM proc_samples WHERE host_id=? ORDER BY ts DESC LIMIT 600""",
        (host_id,),
    )
    if not rows:
        return []
    latest_ts = rows[0]["ts"]
    seen, out = set(), []
    for r in rows:
        if r["ts"] != latest_ts:
            continue
        if r["pid"] in seen:
            continue
        seen.add(r["pid"])
        out.append(r)
    return out


def _sort_procs(out: list[dict], sort: str) -> list[dict]:
    key = {
        "cpu": lambda x: x.get("cpu_pct") or 0,
        "io_read": lambda x: x.get("io_read_bps") or 0,
        "io_write": lambda x: x.get("io_write_bps") or 0,
        "io": lambda x: (x.get("io_read_bps") or 0) + (x.get("io_write_bps") or 0),
    }.get(sort, lambda x: x.get("mem_rss") or 0)
    return sorted(out, key=key, reverse=True)


@router.get("/api/health")
def health():
    return {
        "ok": True,
        "ts": now_ts(),
        "host": _cfg().host_id,
        "engine_alive": bool(ENGINE.live().get("updated")),
    }


@router.get("/api/hosts")
def hosts():
    cfg = _cfg()
    rows = DB.query("SELECT id, name, platform, last_seen FROM hosts ORDER BY last_seen DESC")
    now = now_ts()
    online_window = max(3 * int(cfg.remote_interval_sec or 20), 60)
    for r in rows:
        latest = DB.query_one(
            "SELECT ts, mem_pct, cpu_pct FROM samples WHERE host_id=? ORDER BY ts DESC LIMIT 1",
            (r["id"],),
        )
        r["latest"] = latest
        local = r["id"] == cfg.host_id
        r["kind"] = "local" if local else "remote"
        r["online"] = True if local else bool(r["last_seen"] and now - r["last_seen"] <= online_window)
        if local:
            r["addr"] = "127.0.0.1"
            r["group"] = "local"
            r["note"] = "本机"
        else:
            hb = DB.query_one("SELECT meta FROM agent_heartbeat WHERE host_id=?", (r["id"],))
            meta = {}
            try:
                meta = json.loads(hb["meta"]) if hb and hb.get("meta") else {}
            except Exception:
                meta = {}
            r["addr"] = meta.get("addr") or ""
            r["group"] = meta.get("group") or ""
            r["note"] = meta.get("note") or ""
    rows.sort(key=lambda x: (0 if x.get("kind") == "local" else 1, x.get("group") or "", x.get("name") or ""))
    return {"hosts": rows, "current": cfg.host_id}


@router.get("/api/ports")
def ports(host_id: str = "", limit: int = 200):
    """监听端口快照。"""
    hid = _host_id(host_id)
    rows = DB.query(
        "SELECT ts, proto, ip, port, pid, name FROM ports WHERE host_id=? ORDER BY ts DESC, port ASC LIMIT ?",
        (hid, max(1, min(limit, 500))),
    )
    return {"ports": rows, "count": len(rows)}


@router.get("/api/overview")
def overview(host_id: str = ""):
    cfg = _cfg()
    hid = _host_id(host_id)
    live = ENGINE.live()
    system = live.get("system") or {}
    local = (hid == cfg.host_id)

    if not local:
        # 远程主机：只认落库数据，不能拿本机实时快照冒充
        system = {}
    if not system:
        row = DB.query_one(
            "SELECT * FROM samples WHERE host_id=? ORDER BY ts DESC LIMIT 1", (hid,)
        )
        system = dict(row) if row else {}
    system = _norm_system(system)

    mem_pct = float(system.get("mem_pct") or 0)
    mem_total = int(system.get("mem_total") or 0)
    mem_used = int(system.get("mem_used") or 0)

    if mem_total <= 0:
        level, advice = "idle", ("等待远程采集数据" if not local else "等待首次采样")
    elif mem_pct >= cfg.emergency_threshold_pct:
        level, advice = "danger", "内存压力极高，已触发紧急保护"
    elif mem_pct >= cfg.deep_threshold_pct:
        level, advice = "warn", "内存偏高，建议执行深度清理"
    elif mem_pct >= cfg.predict_threshold_pct:
        level, advice = "watch", "内存接近预警线，保持观察"
    else:
        level, advice = "good", "内存状态良好，无需清理"

    procs = live.get("processes") if local else []
    if not procs:
        rows = DB.query(
            """SELECT ts, pid, name, cpu_pct, mem_rss, threads, username, handles, ppid, parent_name
               FROM proc_samples WHERE host_id=? ORDER BY ts DESC, mem_rss DESC LIMIT 60""", (hid,)
        )
        latest_ts = rows[0]["ts"] if rows else 0
        seen, procs = set(), []
        for r in rows:
            if r["ts"] != latest_ts:
                continue
            key = r["pid"]
            if key in seen:
                continue
            seen.add(key)
            procs.append(r)

    apps_today = []
    current_app = {}
    recent_runtime = 0.0
    if ENGINE.usage and local:
        apps_today = ENGINE.usage.totals_today()
        current_app = ENGINE.usage.current()
        recent_runtime = ENGINE.usage.recent_seconds(600.0)

    if local:
        host_meta = {"id": hid, "name": cfg.host_name, "info": host_info()}
        policy_state = ENGINE.policy_state()
        last_action = ENGINE.last_action()
        last_manual = ENGINE.last_manual_clean()
    else:
        hrow = DB.query_one("SELECT id, name, platform, last_seen FROM hosts WHERE id=?", (hid,)) or {}
        cores = system.get("cpu_cores") or []
        uptime = float(system.get("uptime_sec") or 0)
        sys_ts = float(system.get("ts") or 0)
        host_meta = {
            "id": hid,
            "name": hrow.get("name") or hid,
            "info": {
                "hostname": hrow.get("name") or hid,
                "platform": hrow.get("platform") or "Linux",
                "cpu_cores": len(cores) if isinstance(cores, list) else 0,
                "total_memory": float(system.get("mem_total") or 0),
                "boot_time": max(sys_ts - uptime, 0) if uptime > 0 else 0,
            },
        }
        policy_state = {"state": "remote", "reason": "远程 Linux 主机 · SSH 只读采集，不支持清理动作", "next_in_sec": None}
        last_action = None
        last_manual = None

    return {
        "ts": now_ts(),
        "host": host_meta,
        "local": local,
        "system": system,
        "gauge": {
            "mem_pct": mem_pct,
            "level": level,
            "advice": advice,
            "mem_used": mem_used,
            "mem_total": mem_total,
            "mem_available": max(mem_total - mem_used, 0),
        },
        "processes": procs,
        "apps": {"current": current_app, "today": apps_today, "recent_runtime_sec": recent_runtime},
        "policy": {
            "settings": {
                "deep_threshold_pct": cfg.deep_threshold_pct,
                "predict_threshold_pct": cfg.predict_threshold_pct,
                "emergency_threshold_pct": cfg.emergency_threshold_pct,
                "deep_cooldown_min": cfg.deep_cooldown_min,
                "light_cooldown_min": cfg.light_cooldown_min,
                "emergency_cooldown_min": cfg.emergency_cooldown_min,
                "auto_guard": cfg.auto_guard,
                "predict_only_when_busy": cfg.predict_only_when_busy,
                "busy_runtime_min": cfg.busy_runtime_min,
                "standby_purge_enabled": cfg.standby_purge_enabled,
                "interval_sec": cfg.interval_sec,
            },
            "state": policy_state,
        },
        "last_action": last_action,
        "last_manual_clean": last_manual,
    }


@router.get("/api/series")
def series(metric: str = "mem_pct", window: str = "1h", host_id: str = "", max_points: int = 400):
    if metric not in SERIES_METRICS:
        raise HTTPException(status_code=400, detail=f"不支持的指标: {metric}")
    span = WINDOWS.get(window)
    if span is None:
        raise HTTPException(status_code=400, detail=f"不支持的时间窗: {window}")

    hid = _host_id(host_id)
    since = now_ts() - span
    rows = DB.query(
        f"SELECT ts, {metric} AS v FROM samples WHERE host_id=? AND ts>=? ORDER BY ts ASC",
        (hid, since),
    )
    points = [[int(r["ts"]), float(r["v"] or 0)] for r in rows if r["v"] is not None]

    # 超过 max_points 时按时间桶聚合（取桶内均值）
    if len(points) > max_points:
        bucket = (points[-1][0] - points[0][0]) / max_points or 1
        buckets: dict[int, list[float]] = {}
        for ts, v in points:
            key = int((ts - points[0][0]) / bucket)
            buckets.setdefault(key, []).append(v)
        points = [
            [points[0][0] + int(key * bucket), round(sum(vals) / len(vals), 2)]
            for key, vals in sorted(buckets.items())
        ]

    return {
        "metric": metric,
        "label": SERIES_METRICS[metric],
        "window": window,
        "points": points,
        "count": len(points),
    }


@router.get("/api/processes")
def processes(limit: int = 12, sort: str = "mem", host_id: str = ""):
    limit = max(1, min(limit, 100))
    hid = _host_id(host_id)
    out = _sort_procs(_proc_latest(hid), sort)
    ts = int((ENGINE.live().get("system") or {}).get("ts") or now_ts()) if hid == _cfg().host_id else now_ts()
    return {"processes": out[:limit], "ts": ts, "sort": sort}


@router.get("/api/realtime")
def realtime(seconds: int = 60, host_id: str = ""):
    """实时监控：最近 N 秒曲线（原生采样分辨率）+ 当前多核 + 进程全量排行数据。"""
    seconds = max(10, min(seconds, 600))
    hid = _host_id(host_id)
    now = now_ts()
    since = now - seconds
    rows = DB.query(
        """SELECT ts, cpu_pct, mem_pct, disk_read_bps, disk_write_bps, net_recv_bps, net_sent_bps,
                  commit_pct, handle_count, net_conns, procs_total, cpu_cores, temp_cpu, cpu_freq
           FROM samples WHERE host_id=? AND ts>=? ORDER BY ts ASC""",
        (hid, since),
    )
    points = []
    for r in rows:
        item = dict(r)
        item["cpu_cores"] = _parse_cores(item.get("cpu_cores"))
        points.append(item)
    procs = _sort_procs(_proc_latest(hid), "cpu")
    latest_sys = {}
    if hid == _cfg().host_id:
        latest_sys = _norm_system(ENGINE.live().get("system") or {})
    if not latest_sys:
        row = DB.query_one("SELECT * FROM samples WHERE host_id=? ORDER BY ts DESC LIMIT 1", (hid,))
        if row:
            latest_sys = _norm_system(dict(row))
    if not latest_sys and points:
        latest_sys = dict(points[-1])
    return {
        "ts": now,
        "seconds": seconds,
        "points": points,
        "system": latest_sys,
        "processes": procs[:60],
    }


@router.get("/api/peak-minutes")
def peak_minutes(day: str = "", host_id: str = ""):
    """某天按分钟聚合的 CPU/内存均值与峰值 + 该分钟是否有回溯快照。"""
    hid = _host_id(host_id)
    day = day or datetime.now().strftime("%Y-%m-%d")
    try:
        start_dt = datetime.strptime(day, "%Y-%m-%d")
    except ValueError:
        raise HTTPException(status_code=400, detail="day 格式应为 YYYY-MM-DD")
    start = int(start_dt.timestamp())
    end = int((start_dt + timedelta(days=1)).timestamp())
    rows = DB.query(
        """SELECT ts, cpu_pct, mem_pct, disk_read_bps, disk_write_bps FROM samples
           WHERE host_id=? AND ts>=? AND ts<? ORDER BY ts ASC""",
        (hid, start, end),
    )
    snap_rows = DB.query(
        "SELECT ts FROM snapshots WHERE host_id=? AND ts>=? AND ts<? ORDER BY ts ASC",
        (hid, start, end),
    )
    snap_by_min: dict[int, int] = {}
    for r in snap_rows:
        m = int(r["ts"]) // 60 * 60
        snap_by_min[m] = snap_by_min.get(m, 0) + 1

    buckets: dict[int, dict] = {}
    for r in rows:
        m = int(r["ts"]) // 60 * 60
        b = buckets.setdefault(m, {"ts": m, "n": 0, "cpu_sum": 0.0, "cpu_max": 0.0,
                                   "mem_sum": 0.0, "mem_max": 0.0})
        cpu = float(r["cpu_pct"] or 0)
        mem = float(r["mem_pct"] or 0)
        b["n"] += 1
        b["cpu_sum"] += cpu
        b["cpu_max"] = max(b["cpu_max"], cpu)
        b["mem_sum"] += mem
        b["mem_max"] = max(b["mem_max"], mem)
    minutes = []
    for m in sorted(buckets):
        b = buckets[m]
        minutes.append({
            "ts": m,
            "cpu_avg": round(b["cpu_sum"] / b["n"], 2),
            "cpu_max": round(b["cpu_max"], 2),
            "mem_avg": round(b["mem_sum"] / b["n"], 2),
            "mem_max": round(b["mem_max"], 2),
            "snapshots": snap_by_min.get(m, 0),
            "count": b["n"],
        })
    peaks_cpu = sorted(minutes, key=lambda x: x["cpu_max"], reverse=True)[:8]
    peaks_mem = sorted(minutes, key=lambda x: x["mem_max"], reverse=True)[:8]
    return {
        "day": day,
        "minutes": minutes,
        "peaks": {"cpu": peaks_cpu, "mem": peaks_mem},
        "count": len(minutes),
        "snapshot_total": sum(snap_by_min.values()),
    }


@router.get("/api/snapshots")
def snapshots(day: str = "", limit: int = 200, host_id: str = ""):
    """性能回溯快照列表（不含进程明细，列表轻量）。"""
    hid = _host_id(host_id)
    limit = max(1, min(limit, 500))
    if day:
        try:
            start_dt = datetime.strptime(day, "%Y-%m-%d")
        except ValueError:
            raise HTTPException(status_code=400, detail="day 格式应为 YYYY-MM-DD")
        start = int(start_dt.timestamp())
        end = int((start_dt + timedelta(days=1)).timestamp())
        rows = DB.query(
            """SELECT id, ts, trigger, cpu_pct, mem_pct, disk_read_bps, disk_write_bps,
                      net_recv_bps, net_sent_bps, procs_json
               FROM snapshots WHERE host_id=? AND ts>=? AND ts<? ORDER BY ts DESC LIMIT ?""",
            (hid, start, end, limit),
        )
    else:
        rows = DB.query(
            """SELECT id, ts, trigger, cpu_pct, mem_pct, disk_read_bps, disk_write_bps,
                      net_recv_bps, net_sent_bps, procs_json
               FROM snapshots WHERE host_id=? ORDER BY ts DESC LIMIT ?""",
            (hid, limit),
        )
    out = []
    for r in rows:
        procs = []
        try:
            procs = json.loads(r.pop("procs_json") or "[]")
        except Exception:
            procs = []
        top = max(procs, key=lambda p: p.get("cpu_pct") or 0) if procs else None
        r["proc_count"] = len(procs)
        r["top_proc"] = top.get("name") if top else ""
        out.append(r)
    return {"snapshots": out, "count": len(out)}


@router.get("/api/snapshots/near")
def snapshots_near(ts: float = 0, window: int = 480, host_id: str = "", limit: int = 12):
    """事件附近（±window 秒）的回溯快照。"""
    hid = _host_id(host_id)
    t = int(ts or now_ts())
    rows = DB.query(
        """SELECT id, ts, trigger, cpu_pct, mem_pct, procs_json FROM snapshots
           WHERE host_id=? AND ts>=? AND ts<=? ORDER BY ts DESC LIMIT ?""",
        (hid, t - window, t + window, max(1, min(limit, 30))),
    )
    out = []
    for r in rows:
        procs = []
        try:
            procs = json.loads(r.pop("procs_json") or "[]")
        except Exception:
            procs = []
        r["proc_count"] = len(procs)
        top = max(procs, key=lambda p: p.get("cpu_pct") or 0) if procs else None
        r["top_proc"] = top.get("name") if top else ""
        out.append(r)
    return {"ts": t, "window": window, "snapshots": out, "count": len(out)}


@router.get("/api/snapshots/{snap_id}")
def snapshot_detail(snap_id: int):
    row = DB.query_one("SELECT * FROM snapshots WHERE id=?", (snap_id,))
    if not row:
        raise HTTPException(status_code=404, detail="快照不存在")
    try:
        row["system"] = json.loads(row.pop("system_json") or "{}")
    except Exception:
        row["system"] = {}
    row["system"] = _norm_system(row["system"])
    try:
        row["processes"] = json.loads(row.pop("procs_json") or "[]")
    except Exception:
        row["processes"] = []
    return row


@router.get("/api/apps")
def apps(host_id: str = ""):
    hid = _host_id(host_id)
    day = datetime.now().strftime("%Y-%m-%d")
    rows = DB.query(
        "SELECT app_key, app_name, seconds FROM app_usage WHERE host_id=? AND day=? ORDER BY seconds DESC",
        (hid, day),
    )
    local = hid == _cfg().host_id
    current = ENGINE.usage.current() if (ENGINE.usage and local) else {}
    recent = ENGINE.usage.recent_seconds(600.0) if (ENGINE.usage and local) else 0.0
    return {"day": day, "apps": rows, "current": current, "recent_runtime_sec": recent}


@router.get("/api/apps/range")
def apps_range(start: str = "", end: str = "", host_id: str = ""):
    """应用使用时长区间汇总（日/周/月/自定义），应用时长统计仪表用。"""
    hid = _host_id(host_id)
    today = datetime.now().strftime("%Y-%m-%d")
    end = end or today
    if not start:
        start = (datetime.strptime(end, "%Y-%m-%d") - timedelta(days=6)).strftime("%Y-%m-%d")
    try:
        s_dt = datetime.strptime(start, "%Y-%m-%d")
        e_dt = datetime.strptime(end, "%Y-%m-%d")
    except ValueError:
        raise HTTPException(status_code=400, detail="日期格式应为 YYYY-MM-DD")
    if e_dt < s_dt:
        s_dt, e_dt = e_dt, s_dt
        start, end = s_dt.strftime("%Y-%m-%d"), e_dt.strftime("%Y-%m-%d")
    if (e_dt - s_dt).days > 366:
        raise HTTPException(status_code=400, detail="区间最多 366 天")
    rows = DB.query(
        """SELECT app_key, app_name, SUM(seconds) AS seconds, COUNT(DISTINCT day) AS days,
                  MAX(last_ts) AS last_ts
           FROM app_usage WHERE host_id=? AND day>=? AND day<=?
           GROUP BY app_key ORDER BY seconds DESC""",
        (hid, start, end),
    )
    daily = DB.query(
        """SELECT day, SUM(seconds) AS seconds FROM app_usage
           WHERE host_id=? AND day>=? AND day<=? GROUP BY day ORDER BY day ASC""",
        (hid, start, end),
    )
    total = sum(float(r["seconds"] or 0) for r in rows)
    return {
        "start": start,
        "end": end,
        "total_seconds": round(total, 1),
        "apps": rows,
        "days": daily,
        "current": ENGINE.usage.current() if (ENGINE.usage and hid == _cfg().host_id) else {},
    }


@router.get("/api/apps/hourly")
def apps_hourly(day: str = "", host_id: str = ""):
    """某天 24 小时应用时长分布（含每小时 Top 应用）。"""
    hid = _host_id(host_id)
    day = day or datetime.now().strftime("%Y-%m-%d")
    rows = DB.query(
        """SELECT hour, app_key, app_name, seconds FROM app_hourly
           WHERE host_id=? AND day=? ORDER BY hour ASC, seconds DESC""",
        (hid, day),
    )
    hours = {h: {"hour": h, "seconds": 0.0, "top": []} for h in range(24)}
    for r in rows:
        h = int(r["hour"] or 0)
        if h not in hours:
            continue
        sec = float(r["seconds"] or 0)
        hours[h]["seconds"] += sec
        if len(hours[h]["top"]) < 3 and sec > 0:
            hours[h]["top"].append({"app_key": r["app_key"], "app_name": r["app_name"], "seconds": round(sec, 1)})
    out_hours = []
    for h in range(24):
        item = hours[h]
        item["seconds"] = round(item["seconds"], 1)
        out_hours.append(item)
    return {"day": day, "hours": out_hours, "total_seconds": round(sum(x["seconds"] for x in out_hours), 1)}


@router.get("/api/apps/calendar")
def apps_calendar(days: int = 364, end: str = "", host_id: str = ""):
    """每日总时长（52 周活跃日历用）。"""
    hid = _host_id(host_id)
    days = max(7, min(days, 730))
    end = end or datetime.now().strftime("%Y-%m-%d")
    try:
        e_dt = datetime.strptime(end, "%Y-%m-%d")
    except ValueError:
        raise HTTPException(status_code=400, detail="end 格式应为 YYYY-MM-DD")
    start = (e_dt - timedelta(days=days - 1)).strftime("%Y-%m-%d")
    rows = DB.query(
        """SELECT day, SUM(seconds) AS seconds FROM app_usage
           WHERE host_id=? AND day>=? AND day<=? GROUP BY day ORDER BY day ASC""",
        (hid, start, end),
    )
    return {"start": start, "end": end, "days": rows}


@router.get("/api/apps/export.csv")
def apps_export_csv(days: int = 30, host_id: str = ""):
    """按自然日导出应用使用时长 CSV（UTF-8 BOM，便于 Excel 直接打开）。"""
    hid = _host_id(host_id)
    days = max(1, min(days, 366))
    end = datetime.now().strftime("%Y-%m-%d")
    start = (datetime.now() - timedelta(days=days - 1)).strftime("%Y-%m-%d")
    rows = DB.query(
        """SELECT day, app_key, app_name, seconds FROM app_usage
           WHERE host_id=? AND day>=? AND day<=? ORDER BY day ASC, seconds DESC""",
        (hid, start, end),
    )
    buf = io.StringIO()
    buf.write("\ufeff")
    w = csv.writer(buf)
    w.writerow(["日期", "应用标识", "应用名称", "使用秒数", "使用分钟"])
    for r in rows:
        sec = float(r["seconds"] or 0)
        w.writerow([r["day"], r["app_key"], r["app_name"], round(sec, 1), round(sec / 60.0, 1)])
    fname = f"vigil-apps-{end}.csv"
    return Response(
        content=buf.getvalue().encode("utf-8"),
        media_type="text/csv; charset=utf-8",
        headers={"Content-Disposition": f'attachment; filename="{fname}"'},
    )


@router.get("/api/diagnostics")
def diag(days: int = 7, host_id: str = ""):
    """系统诊断：应用崩溃/无响应排行 + 开关机/睡眠/更新时间线（含 Vigil 自身事件）。"""
    hid = _host_id(host_id)
    data = diagnostics.collect(days, hid)
    return data


@router.get("/api/events")
def events(limit: int = 50, host_id: str = ""):
    limit = max(1, min(limit, 200))
    hid = _host_id(host_id)
    rows = DB.query(
        "SELECT ts, level, kind, title, detail, value FROM events WHERE host_id=? ORDER BY ts DESC LIMIT ?",
        (hid, limit),
    )
    return {"events": rows}


def _public_settings(st) -> dict:
    """对外输出设置时隐去管理员密码，只回传是否已设置。"""
    d = st.to_dict()
    pwd = str(d.pop("admin_password", "") or "")
    d["admin_password_set"] = bool(pwd)
    return d


@router.get("/api/lock")
def lock_status():
    return {"locked": access.is_locked()}


@router.post("/api/lock")
def lock_now():
    """锁屏；需先配置管理员密码，锁定后必须输入该密码解锁。"""
    if not access.password_configured():
        raise HTTPException(status_code=503, detail="尚未设置管理员密码，请先在设置中配置")
    access.lock()
    return {"ok": True, "locked": True}


@router.post("/api/unlock")
async def unlock_now(request: Request):
    try:
        body = await request.json()
    except Exception:
        body = {}
    password = str((body or {}).get("password") or "")
    ok, payload = access.unlock(password)
    if not ok:
        raise HTTPException(status_code=payload.get("status", 401), detail=payload.get("error", "管理员密码错误"))
    resp = JSONResponse({"ok": True, "locked": False})
    resp.set_cookie(
        access.COOKIE_NAME, payload["token"], max_age=access.TOKEN_TTL,
        httponly=True, samesite="lax", path="/",
    )
    return resp


@router.get("/api/settings")
def get_settings():
    return {"settings": _public_settings(_cfg())}


@router.put("/api/settings")
async def put_settings(request: Request):
    body = await request.json()
    patch = dict(body or {})
    if "admin_password" in patch:
        pwd = str(patch.get("admin_password") or "").strip()
        if not pwd or pwd == "********":
            patch.pop("admin_password", None)   # 留空表示不修改
        elif len(pwd) < 4:
            raise HTTPException(status_code=400, detail="管理员密码至少需要 4 位")
        else:
            patch["admin_password"] = pwd
    new = CONFIG.update(patch)
    return {"ok": True, "settings": _public_settings(new)}


@router.post("/api/settings/reset")
def reset_settings():
    new = CONFIG.reset()
    return {"ok": True, "settings": _public_settings(new)}


@router.post("/api/actions/{action}")
def run_action(action: str, host_id: str = ""):
    if action not in ("light_recycle", "deep_clean", "standby_purge"):
        raise HTTPException(status_code=400, detail=f"未知动作: {action}")
    if host_id and host_id != _cfg().host_id:
        raise HTTPException(status_code=400, detail="远程主机为只读监控，不支持执行清理动作")
    result = ENGINE.run_manual(action)
    return {"ok": True, "result": result}


@router.post("/api/agent/ingest")
async def agent_ingest(request: Request):
    """远程 agent 上报采样（让 Vigil 能汇总多台服务器）。

    请求体：
        {"host_id": "...", "host_name": "...", "platform": "...",
         "samples": [ {ts, cpu_pct, mem_pct, ...}, ... ],
         "processes": [ {ts, pid, name, cpu_pct, mem_rss, ...}, ... ]}
    agent 端用 desktop/agent.py，无需安装 psutil 以外的依赖。
    """
    body = await request.json()
    host_id = str(body.get("host_id") or "").strip()
    if not host_id:
        raise HTTPException(status_code=400, detail="缺少 host_id")

    token = _cfg().agent_token
    if token and request.headers.get("X-Vigil-Token", "") != token:
        raise HTTPException(status_code=401, detail="agent 口令错误")
    host_name = str(body.get("host_name") or host_id)
    platform_info = str(body.get("platform") or "unknown")
    ts = now_ts()

    DB.execute(
        """INSERT INTO hosts(id, name, platform, first_seen, last_seen) VALUES(?,?,?,?,?)
           ON CONFLICT(id) DO UPDATE SET name=excluded.name, platform=excluded.platform,
           last_seen=excluded.last_seen""",
        (host_id, host_name, platform_info, ts, ts),
    )
    DB.execute(
        """INSERT INTO agent_heartbeat(host_id, ts, meta) VALUES(?,?,?)
           ON CONFLICT(host_id) DO UPDATE SET ts=excluded.ts, meta=excluded.meta""",
        (host_id, ts, json.dumps(body.get("meta") or {}, ensure_ascii=False)),
    )

    sample_cols = [
        "ts", "cpu_pct", "mem_pct", "mem_used", "mem_total", "swap_pct", "disk_pct", "disk_free",
        "disk_read_bps", "disk_write_bps", "net_recv_bps", "net_sent_bps", "load1",
        "procs_total", "procs_running", "commit_pct", "commit_total", "cache_bytes",
        "handle_count", "net_conns", "uptime_sec",
    ]
    sample_cols_sql = "host_id," + ",".join(sample_cols)
    sample_ph = ",".join(["?"] * (len(sample_cols) + 1))
    inserted = 0
    for s in (body.get("samples") or []):
        if not isinstance(s, dict):
            continue
        vals = [s.get(c) for c in sample_cols]
        vals[0] = int(vals[0] or ts)
        DB.execute(
            f"INSERT INTO samples({sample_cols_sql}) VALUES({sample_ph})",
            [host_id] + vals,
        )
        inserted += 1

    proc_cols = ["ts", "pid", "name", "cpu_pct", "mem_rss", "threads", "username", "create_time",
                 "handles", "io_read_bps", "io_write_bps", "ppid", "parent_name"]
    proc_cols_sql = "host_id," + ",".join(proc_cols)
    proc_ph = ",".join(["?"] * (len(proc_cols) + 1))
    proc_rows = []
    for p in (body.get("processes") or []):
        if not isinstance(p, dict):
            continue
        vals = [p.get(c) for c in proc_cols]
        vals[0] = int(vals[0] or ts)
        proc_rows.append([host_id] + vals)
    if proc_rows:
        DB.executemany(
            f"INSERT INTO proc_samples({proc_cols_sql}) VALUES({proc_ph})",
            proc_rows,
        )

    return {"ok": True, "host_id": host_id, "samples": inserted, "processes": len(proc_rows)}


@router.get("/api/remote-hosts")
def remote_hosts():
    """远程 Linux 主机清单与采集状态（读取 data/remote.env）。"""
    return REMOTE.status()


@router.post("/api/remote-hosts/{short_id}/collect")
def remote_collect(short_id: str):
    """立即对一台远程主机执行一次 SSH 采集（同步返回结果）。"""
    return REMOTE.collect_now(short_id)


@router.put("/api/remote-hosts/{short_id}")
async def remote_set_enabled(short_id: str, request: Request):
    """在 Vigil 侧启用/停用某台远程主机（不改 remote.env 文件）。"""
    try:
        body = await request.json()
    except Exception:
        body = {}
    enabled = bool((body or {}).get("enabled", True))
    REMOTE.set_host_enabled(short_id, enabled)
    st = REMOTE.status()
    entry = next((h for h in st.get("hosts") or [] if h.get("short_id") == short_id), None)
    return {"ok": True, "host": entry, "status": st}


@router.get("/api/stream")
async def stream(request: Request):
    """SSE：每 1 秒推一次实时快照。"""

    async def gen():
        while True:
            if await request.is_disconnected():
                break
            payload = {
                "ts": now_ts(),
                "system": _norm_system(ENGINE.live().get("system", {})),
                "processes": ENGINE.live().get("processes", [])[:12],
                "policy": ENGINE.policy_state(),
                "last_action": ENGINE.last_action(),
            }
            yield f"data: {json.dumps(payload, ensure_ascii=False)}\n\n"
            await asyncio.sleep(1.0)

    return StreamingResponse(gen(), media_type="text/event-stream",
                             headers={"Cache-Control": "no-cache", "X-Accel-Buffering": "no"})
