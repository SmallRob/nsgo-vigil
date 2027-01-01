"""Vigil 端到端自检（服务端在跑的前提下执行）。

用法：
    .\\.venv\\Scripts\\python.exe tests\\smoke.py
    .\\.venv\\Scripts\\python.exe tests\\smoke.py --base http://127.0.0.1:8752

只读为主；会触发一次轻量回收（可选 --action）验证动作链路。
退出码非 0 表示有检查项失败。
"""
from __future__ import annotations

import argparse
import json
import sys
import time
import urllib.error
import urllib.request
from pathlib import Path

BASE_DIR = Path(__file__).resolve().parents[1]
if str(BASE_DIR) not in sys.path:
    sys.path.insert(0, str(BASE_DIR))

PASS, FAIL = "PASS", "FAIL"
results: list[tuple[str, str, str]] = []


def check(name: str, ok: bool, detail: str = "") -> bool:
    results.append((PASS if ok else FAIL, name, detail))
    print(f"[{PASS if ok else FAIL}] {name}" + (f"  {detail}" if detail else ""))
    return ok


def get(base: str, path: str, timeout: float = 20.0):
    with urllib.request.urlopen(base + path, timeout=timeout) as r:
        return json.loads(r.read().decode("utf-8"))


def post(base: str, path: str, body: dict | None = None, timeout: float = 120.0):
    data = json.dumps(body or {}).encode("utf-8")
    req = urllib.request.Request(base + path, data=data, method="POST")
    req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read().decode("utf-8"))


def put(base: str, path: str, body: dict, timeout: float = 20.0):
    data = json.dumps(body).encode("utf-8")
    req = urllib.request.Request(base + path, data=data, method="PUT")
    req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return json.loads(r.read().decode("utf-8"))


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--base", default="http://127.0.0.1:8752")
    ap.add_argument("--action", action="store_true", help="额外执行一次轻量回收验证动作链路")
    args = ap.parse_args()
    base = args.base.rstrip("/")

    print(f"=== Vigil 自检 @ {base} ===\n")

    # 1. 服务可用
    try:
        h = get(base, "/api/health")
        check("服务健康", h.get("ok") is True, f"host={h.get('host')}")
    except Exception as exc:
        check("服务健康", False, repr(exc))
        return 1

    # 2. 总览
    o = get(base, "/api/overview")
    sysd = o.get("system") or {}
    check("总览含系统指标", bool(sysd), f"mem={sysd.get('mem_pct')} cpu={sysd.get('cpu_pct')}")
    check("内存占用在合理区间", 0 <= float(sysd.get("mem_pct") or -1) <= 100, str(sysd.get("mem_pct")))
    check("深度指标：提交内存", sysd.get("commit_pct") is not None, f"commit={sysd.get('commit_pct')}%")
    check("深度指标：系统缓存", sysd.get("cache_bytes") is not None, f"cache={sysd.get('cache_bytes')}")
    check("深度指标：句柄数", sysd.get("handle_count") is not None, f"handles={sysd.get('handle_count')}")
    check("监听端口统计", sysd.get("net_conns") is not None, f"conns={sysd.get('net_conns')}")
    check("进程榜非空", len(o.get("processes") or []) > 0, f"{len(o.get('processes') or [])} 个")
    check("策略状态有效", (o.get("policy") or {}).get("state") is not None,
          str((o.get("policy") or {}).get("state")))

    # 3. 趋势序列
    for metric in ("mem_pct", "cpu_pct", "commit_pct"):
        s = get(base, f"/api/series?metric={metric}&window=1h")
        check(f"趋势序列 {metric}", s.get("count", 0) > 0, f"{s.get('count')} 点")

    # 4. 端口 / 主机 / 应用 / 事件
    p = get(base, "/api/ports")
    check("端口快照接口", isinstance(p.get("ports"), list), f"{p.get('count')} 个")
    hosts = get(base, "/api/hosts")
    check("主机列表", len(hosts.get("hosts") or []) >= 1, f"{[x['id'] for x in hosts.get('hosts') or []]}")
    apps = get(base, "/api/apps")
    check("应用使用时长接口", isinstance(apps.get("apps"), list),
          f"今日 {len(apps.get('apps') or [])} 个应用")
    ev = get(base, "/api/events?limit=5")
    check("事件流接口", isinstance(ev.get("events"), list), f"{len(ev.get('events') or [])} 条")

    # 4.1 增强版监控接口：实时 / 进程排序 / 分钟回溯 / 快照 / 应用时长 / 系统诊断
    rt = get(base, "/api/realtime?seconds=60")
    check("实时监控接口", isinstance(rt.get("points"), list) and isinstance(rt.get("system"), dict),
          f"{len(rt.get('points') or [])} 点 · {len(rt.get('processes') or [])} 进程")
    check("实时系统含多核字段", isinstance((rt.get("system") or {}).get("cpu_cores"), list),
          f"{len((rt.get('system') or {}).get('cpu_cores') or [])} 核")
    for sort_key in ("cpu", "mem", "io"):
        pr = get(base, f"/api/processes?sort={sort_key}&limit=10")
        check(f"进程排行 sort={sort_key}", isinstance(pr.get("processes"), list) and len(pr["processes"]) > 0,
              f"{len(pr['processes'])} 个")
    pm = get(base, "/api/peak-minutes")
    check("分钟聚合回溯接口", isinstance(pm.get("minutes"), list),
          f"{pm.get('count')} 分钟 · 快照 {pm.get('snapshot_total')} 份")
    snaps = get(base, "/api/snapshots?limit=5")
    check("回溯快照接口", isinstance(snaps.get("snapshots"), list), f"{snaps.get('count')} 份")
    if snaps.get("snapshots"):
        one = get(base, f"/api/snapshots/{snaps['snapshots'][0]['id']}")
        check("快照详情接口", isinstance(one.get("processes"), list) and isinstance(one.get("system"), dict),
              f"{len(one.get('processes') or [])} 个进程")
        near = get(base, f"/api/snapshots/near?ts={int(snaps['snapshots'][0]['ts'])}&window=600")
        check("附近快照接口", isinstance(near.get("snapshots"), list), f"{near.get('count')} 份")
    today = time.strftime("%Y-%m-%d")
    ar = get(base, f"/api/apps/range?start={today}&end={today}")
    check("应用时长区间接口", isinstance(ar.get("apps"), list), f"{ar.get('total_seconds')} 秒")
    hr = get(base, f"/api/apps/hourly?day={today}")
    check("应用时长小时分布", isinstance(hr.get("hours"), list) and len(hr["hours"]) == 24,
          f"{len(hr.get('hours') or [])} 小时")
    cal = get(base, "/api/apps/calendar?days=371")
    check("应用时长日历接口", isinstance(cal.get("days"), list), f"{len(cal.get('days') or [])} 天有数据")
    with urllib.request.urlopen(base + "/api/apps/export.csv?days=7", timeout=20) as r:
        csv_body = r.read().decode("utf-8-sig", errors="replace")
    check("应用时长 CSV 导出", csv_body.startswith("日期,"), f"{len(csv_body.splitlines())} 行")
    dg = get(base, "/api/diagnostics?days=7", timeout=40)
    check("系统诊断接口", isinstance(dg.get("app_errors"), list) and isinstance(dg.get("timeline"), list),
          f"异常应用 {len(dg.get('app_errors') or [])} · 时间线 {len(dg.get('timeline') or [])}")

    # 5. 配置读写（改完改回）
    cur = get(base, "/api/settings")["settings"]
    patched = dict(cur)
    patched["deep_cooldown_min"] = cur.get("deep_cooldown_min", 15)
    saved = put(base, "/api/settings", patched)
    check("策略保存生效", saved.get("settings", {}).get("deep_cooldown_min") == patched["deep_cooldown_min"],
          f"deep_cooldown_min={saved.get('settings', {}).get('deep_cooldown_min')}")
    put(base, "/api/settings", cur)

    # 6. 动作链路（可选）
    if args.action:
        r = post(base, "/api/actions/light_recycle")
        check("轻量回收动作", r.get("ok") is True, f"命中 {r.get('result', {}).get('count')} 个进程")

    # 7. 数据库自洽
    from app.db import DB
    n = DB.scalar("SELECT COUNT(*) FROM samples")
    check("SQLite 有采样落库", (n or 0) > 0, f"{n} 行")
    last = DB.query_one("SELECT ts, mem_pct FROM samples ORDER BY ts DESC LIMIT 1")
    check("最新采样新鲜度", last and (time.time() - last["ts"]) < 60,
          f"滞后 {int(time.time() - last['ts']) if last else -1}s")

    failed = [r for r in results if r[0] == FAIL]
    print(f"\n=== 结论: {len(results) - len(failed)}/{len(results)} 项通过 ===")
    if failed:
        for _, name, detail in failed:
            print(f"  失败: {name} {detail}")
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
