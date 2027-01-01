"""采集引擎 + 静默守护策略。

采集线程每 interval_sec 秒做一轮：系统指标 -> 落库 -> 进程 Top -> 落库 -> 策略评估。
策略评估（自动守护）：
    mem >= 紧急阈值(98%)  -> 深度清理（冷却 3 分钟）
    mem >= 深度阈值(95%)  -> 深度清理（冷却 15 分钟）
    mem >= 预测阈值(88%)  -> 轻量回收（冷却 5 分钟，且需处于「大运行时」）
所有动作都写 events 表，前端可直接展示「最近一次清理」。
"""
from __future__ import annotations

import json
import threading
import time
from datetime import datetime

from . import actions
from .collectors.apps import AppUsageTracker
from .collectors.processes import ProcessCollector
from .collectors.system import SystemCollector, host_info
from .collectors import winperf
from .config import CONFIG, Settings, log
from .db import DB, now_ts

SAMPLE_SQL = """
INSERT INTO samples(host_id, ts, cpu_pct, mem_pct, mem_used, mem_total, swap_pct,
                     disk_pct, disk_free, disk_read_bps, disk_write_bps,
                     net_recv_bps, net_sent_bps, load1, procs_total, procs_running,
                     commit_pct, commit_total, cache_bytes, handle_count, net_conns, uptime_sec,
                     cpu_cores, temp_cpu, cpu_freq)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
"""

PROC_SQL = """
INSERT INTO proc_samples(host_id, ts, pid, name, cpu_pct, mem_rss, threads, username, create_time,
                         handles, io_read_bps, io_write_bps, ppid, parent_name)
VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)
"""


class Engine:
    def __init__(self):
        self.db = DB
        self.cfg = CONFIG
        self.sys = SystemCollector()
        self.procs = ProcessCollector()
        self.usage: AppUsageTracker | None = None
        self._stop = threading.Event()
        self._collector_stop = threading.Event()
        self._thread: threading.Thread | None = None
        self._watchdog_thread: threading.Thread | None = None
        self._last_progress = 0.0
        self._housekeep_at = 0.0
        self._last_deep = 0.0
        self._last_light = 0.0
        self._last_emergency = 0.0
        self._last_snapshot = 0.0
        self._last_high_snapshot = 0.0
        self._high_active = False
        self._live: dict = {"system": {}, "processes": [], "procs_all": [], "updated": 0}
        self._last_action: dict | None = None
        self._policy_state: dict = {"state": "idle", "reason": "等待首次采样", "next_in_sec": None}

    # ---------------- 生命周期 ----------------
    def start(self) -> None:
        if self._thread and self._thread.is_alive():
            return
        cfg = self.cfg.get()
        self._ensure_host(cfg)
        self.usage = AppUsageTracker(
            self.db, cfg.host_id, poll_sec=cfg.app_poll_sec, flush_sec=30.0
        )
        self.usage.start()
        self._thread = threading.Thread(target=self._loop, name="vigil-engine", daemon=True)
        self._thread.start()
        self._last_progress = time.time()
        self._watchdog_thread = threading.Thread(target=self._watchdog, name="vigil-watchdog", daemon=True)
        self._watchdog_thread.start()
        log(f"引擎启动 host_id={cfg.host_id} interval={cfg.interval_sec}s")

    def stop(self) -> None:
        self._stop.set()
        self._collector_stop.set()
        if self.usage:
            self.usage.stop()
        try:
            self.sys.stop()
        except Exception:
            pass

    def _ensure_host(self, cfg: Settings) -> None:
        info = host_info()
        ts = now_ts()
        self.db.execute(
            """INSERT INTO hosts(id, name, platform, first_seen, last_seen) VALUES(?,?,?,?,?)
               ON CONFLICT(id) DO UPDATE SET name=excluded.name, platform=excluded.platform,
               last_seen=excluded.last_seen""",
            (cfg.host_id, cfg.host_name, info["platform"], ts, ts),
        )

    # ---------------- 主循环 ----------------
    def _loop(self) -> None:
        tick = 0
        while not self._stop.is_set() and not self._collector_stop.is_set():
            cfg = self.cfg.get()
            started = time.monotonic()
            try:
                sample = self.sys.collect()
                self._save_sample(cfg, sample)
                self._live["system"] = sample.to_dict()
                self._live["updated"] = sample.ts
                self._last_progress = time.time()

                all_procs = self.procs.collect_all()
                persist = self._merge_top_procs(all_procs, cfg)
                self._save_procs(cfg, persist)
                self._live["procs_all"] = [p.to_dict() for p in all_procs]
                self._live["processes"] = [p.to_dict() for p in persist[:max(cfg.proc_top_n, 12)]]

                self._maybe_snapshot(sample, all_procs, cfg)

                tick += 1
                if cfg.ports_snapshot and tick % 10 == 1:
                    try:
                        self._live["ports"] = self._save_ports(cfg)
                    except Exception:
                        pass

                self._evaluate(sample, cfg)
                self._housekeeping(cfg)
            except Exception as exc:
                log(f"采集轮次异常: {exc!r}")
            elapsed = time.monotonic() - started
            self._collector_stop.wait(max(cfg.interval_sec - elapsed, 0.2))

    # ---------------- 自看门狗 ----------------
    def _watchdog(self) -> None:
        """采集线程卡死自愈（以「无进展=卡死」判定）。

        卡死样本：超过 collect_watchdog_sec 没有任何一轮采样成功落库。
        此时重启采集线程并记录事件，避免守护进程静默失效。
        """
        while not self._stop.is_set():
            self._stop.wait(15.0)
            if self._stop.is_set():
                break
            cfg = self.cfg.get()
            last = self._last_progress
            if not last:
                continue
            gap = time.time() - last
            if gap > cfg.collect_watchdog_sec:
                log(f"采集线程无进展 {gap:.0f}s（阈值 {cfg.collect_watchdog_sec}s），重启采集线程")
                self._record_event("danger", "system", "采集线程卡死已自愈",
                                   f"无进展 {int(gap)}s，已重启采集线程")
                self._restart_collector()

    def _restart_collector(self) -> None:
        """只重启采集线程，不动应用时长采集与看门狗。"""
        self._collector_stop.set()
        old = self._thread
        if old and old.is_alive():
            old.join(timeout=5.0)
        self._collector_stop = threading.Event()
        self._thread = threading.Thread(target=self._loop, name="vigil-engine", daemon=True)
        self._thread.start()
        self._last_progress = time.time()

    def _save_sample(self, cfg: Settings, s) -> None:
        cores_json = json.dumps(getattr(s, "cpu_cores", None) or [], separators=(",", ":"))
        self.db.execute(SAMPLE_SQL, (
            cfg.host_id, s.ts, s.cpu_pct, s.mem_pct, s.mem_used, s.mem_total, s.swap_pct,
            s.disk_pct, s.disk_free, s.disk_read_bps, s.disk_write_bps,
            s.net_recv_bps, s.net_sent_bps, s.load1, s.procs_total, s.procs_running,
            s.commit_pct, s.commit_total, s.cache_bytes, s.handle_count, s.net_conns, s.uptime_sec,
            cores_json, getattr(s, "temp_cpu", None), getattr(s, "cpu_freq", 0.0),
        ))

    def _merge_top_procs(self, all_procs: list, cfg: Settings) -> list:
        """落库合并：内存 Top N + CPU / 读 / 写各 Top 若干，保证各维度排行都有据可查。"""
        picked: dict[int, object] = {}

        def take(keyfn, n: int) -> None:
            for p in sorted(all_procs, key=keyfn, reverse=True)[:n]:
                picked.setdefault(p.pid, p)

        top_n = max(int(cfg.proc_top_n or 10), 10)
        take(lambda p: p.mem_rss or 0, top_n)
        take(lambda p: p.cpu_pct or 0.0, 6)
        take(lambda p: p.io_read_bps or 0.0, 5)
        take(lambda p: p.io_write_bps or 0.0, 5)
        merged = sorted(picked.values(), key=lambda p: p.mem_rss or 0, reverse=True)
        return merged

    # ---------------- 性能回溯快照（参考 Xi 的性能回溯） ----------------
    def _maybe_snapshot(self, sample, all_procs: list, cfg: Settings) -> None:
        if not cfg.snapshot_enabled:
            return
        now = float(sample.ts)
        periodic_due = (now - self._last_snapshot) >= max(int(cfg.snapshot_interval_sec or 300), 30)
        high = (sample.cpu_pct >= cfg.snapshot_high_cpu_pct) or (sample.mem_pct >= cfg.snapshot_high_mem_pct)
        # 高负载快照只在「刚进入高负载」时额外留一份（持续高负载由周期快照兜底），
        # 避免内存长期处于 85% 以上时每 15 秒刷一条快照。
        rising = high and not self._high_active
        self._high_active = high
        high_due = rising and (now - self._last_high_snapshot) >= 60
        if not periodic_due and not high_due:
            return
        try:
            trigger = "high" if high else "periodic"
            picked: dict[int, object] = {}

            def take(keyfn, n: int) -> None:
                for p in sorted(all_procs, key=keyfn, reverse=True)[:n]:
                    picked.setdefault(p.pid, p)

            take(lambda p: p.mem_rss or 0, 15)
            take(lambda p: p.cpu_pct or 0.0, 12)
            take(lambda p: p.io_read_bps or 0.0, 8)
            take(lambda p: p.io_write_bps or 0.0, 8)
            procs = sorted(picked.values(), key=lambda p: p.mem_rss or 0, reverse=True)
            sys_json = json.dumps(sample.to_dict(), ensure_ascii=False, separators=(",", ":"))
            procs_json = json.dumps([p.to_dict() for p in procs], ensure_ascii=False, separators=(",", ":"))
            self.db.execute(
                """INSERT INTO snapshots(host_id, ts, trigger, cpu_pct, mem_pct, disk_read_bps, disk_write_bps,
                                         net_recv_bps, net_sent_bps, system_json, procs_json)
                   VALUES(?,?,?,?,?,?,?,?,?,?,?)""",
                (cfg.host_id, int(sample.ts), trigger, sample.cpu_pct, sample.mem_pct,
                 sample.disk_read_bps, sample.disk_write_bps, sample.net_recv_bps, sample.net_sent_bps,
                 sys_json, procs_json),
            )
            if periodic_due:
                self._last_snapshot = now
            if high_due:
                self._last_high_snapshot = now
            log(f"性能快照已保存 trigger={trigger} cpu={sample.cpu_pct}% mem={sample.mem_pct}% procs={len(procs)}")
        except Exception as exc:
            log(f"性能快照保存失败: {exc!r}")

    def _save_procs(self, cfg: Settings, procs: list) -> None:
        rows = [
            (cfg.host_id, p.ts, p.pid, p.name, p.cpu_pct, p.mem_rss, p.threads, p.username,
             p.create_time, p.handles, p.io_read_bps, p.io_write_bps, p.ppid, p.parent_name)
            for p in procs
        ]
        self.db.executemany(PROC_SQL, rows)

    def _save_ports(self, cfg: Settings) -> int:
        """监听端口快照。"""
        if not cfg.ports_snapshot:
            return 0
        ports = winperf.listening_ports()
        ts = now_ts()
        rows = [(cfg.host_id, ts, p["proto"], p["ip"], p["port"], p["pid"], p["name"]) for p in ports]
        self.db.executemany(
            "INSERT INTO ports(host_id, ts, proto, ip, port, pid, name) VALUES(?,?,?,?,?,?,?)", rows
        )
        # 只保留最近 10 分钟的端口快照
        self.db.execute("DELETE FROM ports WHERE host_id=? AND ts < ?", (cfg.host_id, ts - 600))
        return len(rows)

    # ---------------- 策略 ----------------
    def _is_busy(self, cfg: Settings) -> bool:
        """「大运行时」判定：最近 10 分钟前台应用累计使用时长 ≥ busy_runtime_min 分钟。"""
        if not self.usage:
            return True
        recent = self.usage.recent_seconds(600.0)
        return recent >= cfg.busy_runtime_min * 60

    def _cpu_gate(self, sample, cfg: Settings) -> str | None:
        """CPU 门控：业务进程忙时推迟清理。

        清理动作本身要吃 CPU（遍历进程 + 工作集压缩）。机器已经满载时再动手，
        只会把负载推得更高、拖慢业务。返回拒绝原因，None 表示放行。
        紧急保护不受门控限制——内存危机优先。
        """
        gate = float(cfg.cleanup_cpu_gate_pct or 0)
        if gate <= 0:
            return None
        cpu = float(sample.cpu_pct or 0)
        if cpu >= gate:
            return f"CPU {cpu:.0f}% ≥ 门控 {gate:.0f}%，推迟清理动作"
        return None

    def _evaluate(self, sample, cfg: Settings) -> None:
        mem = sample.mem_pct
        now = time.time()

        if not cfg.auto_guard:
            self._policy_state = {"state": "off", "reason": "自动守护已关闭", "next_in_sec": None}
            return

        if mem >= cfg.emergency_threshold_pct:
            if now - self._last_emergency >= cfg.emergency_cooldown_min * 60:
                self._last_emergency = now
                self._run_action("deep_clean", force=True,
                                 reason=f"紧急保护：内存 {mem:.1f}% ≥ {cfg.emergency_threshold_pct:.0f}%")
            else:
                self._policy_state = {
                    "state": "cooldown",
                    "reason": f"紧急清理冷却中（{cfg.emergency_cooldown_min} 分钟）",
                    "next_in_sec": int(cfg.emergency_cooldown_min * 60 - (now - self._last_emergency)),
                }
            return

        if mem >= cfg.deep_threshold_pct:
            gate = self._cpu_gate(sample, cfg)
            if gate:
                self._policy_state = {"state": "watch", "reason": gate, "next_in_sec": None}
                return
            if now - self._last_deep >= cfg.deep_cooldown_min * 60:
                self._last_deep = now
                self._run_action("deep_clean", force=False,
                                 reason=f"内存 {mem:.1f}% ≥ 深度阈值 {cfg.deep_threshold_pct:.0f}%")
            else:
                self._policy_state = {
                    "state": "cooldown",
                    "reason": f"深度清理冷却中（{cfg.deep_cooldown_min} 分钟）",
                    "next_in_sec": int(cfg.deep_cooldown_min * 60 - (now - self._last_deep)),
                }
            return

        if mem >= cfg.predict_threshold_pct:
            if cfg.predict_only_when_busy and not self._is_busy(cfg):
                self._policy_state = {
                    "state": "watch",
                    "reason": "预测区间内，但当前无大运行负载，保持观察",
                    "next_in_sec": None,
                }
                return
            gate = self._cpu_gate(sample, cfg)
            if gate:
                self._policy_state = {"state": "watch", "reason": gate, "next_in_sec": None}
                return
            if now - self._last_light >= cfg.light_cooldown_min * 60:
                self._last_light = now
                self._run_action("light_recycle", force=False,
                                 reason=f"预测预警：内存 {mem:.1f}% ≥ {cfg.predict_threshold_pct:.0f}%")
            else:
                self._policy_state = {
                    "state": "cooldown",
                    "reason": f"轻量回收冷却中（{cfg.light_cooldown_min} 分钟）",
                    "next_in_sec": int(cfg.light_cooldown_min * 60 - (now - self._last_light)),
                }
            return

        self._policy_state = {
            "state": "healthy",
            "reason": f"内存 {mem:.1f}%，处于安全区间",
            "next_in_sec": None,
        }

    def _run_action(self, action: str, force: bool, reason: str) -> None:
        cfg = self.cfg.get()
        try:
            if action == "deep_clean":
                result = actions.deep_clean(cfg.protected_processes, standby=cfg.standby_purge_enabled)
                level = "success" if not force else "danger"
            elif action == "light_recycle":
                result = actions.light_recycle(cfg.protected_processes)
                level = "info"
            else:
                return
        except Exception as exc:
            log(f"动作 {action} 执行异常: {exc!r}")
            self._record_event("danger", "action", f"{action} 执行失败", repr(exc))
            return

        result["reason"] = reason
        result["forced"] = force
        self._last_action = result
        self._policy_state = {
            "state": "acted",
            "reason": reason,
            "next_in_sec": None,
        }
        self._record_event(level, "action", f"已执行 {action}", reason, float(result.get("count", 0)))
        log(f"动作 {action}: {reason} -> 命中 {result.get('count', 0)} 个进程")

    def run_manual(self, action: str) -> dict:
        """前端手动触发（不受自动冷却限制）。"""
        cfg = self.cfg.get()
        if action == "deep_clean":
            result = actions.deep_clean(cfg.protected_processes, standby=cfg.standby_purge_enabled)
            level = "success"
        elif action == "light_recycle":
            result = actions.light_recycle(cfg.protected_processes)
            level = "info"
        elif action == "standby_purge":
            actions.ensure_privileges()
            ok = actions.purge_standby_list()
            result = {"action": "standby_purge", "standby_purged": ok, "count": 0, "ts": now_ts()}
            level = "success" if ok else "warn"
        else:
            raise ValueError(f"未知动作: {action}")

        result["reason"] = "手动触发"
        result["forced"] = True
        result["manual"] = True
        self._last_action = result
        self._record_event(level, "action", f"手动执行 {action}", "手动触发", float(result.get("count", 0)))
        self._set_manual_marker(result)
        return result

    def _set_manual_marker(self, result: dict) -> None:
        """记录「上次手动清理」时间与回收量，供前端展示。"""
        payload = {
            "ts": result.get("ts", now_ts()),
            "action": result.get("action"),
            "reclaimed": result.get("reclaimed_hint", 0) or 0,
            "count": result.get("count", 0),
        }
        self.db.execute(
            "INSERT INTO settings(k, v) VALUES(?,?) ON CONFLICT(k) DO UPDATE SET v=excluded.v",
            ("last_manual_clean", json.dumps(payload, ensure_ascii=False)),
        )

    def last_manual_clean(self) -> dict | None:
        row = self.db.query_one("SELECT v FROM settings WHERE k='last_manual_clean'")
        if not row:
            return None
        try:
            return json.loads(row["v"])
        except Exception:
            return None

    def _record_event(self, level: str, kind: str, title: str, detail: str, value: float = 0.0) -> None:
        cfg = self.cfg.get()
        self.db.execute(
            "INSERT INTO events(host_id, ts, level, kind, title, detail, value) VALUES(?,?,?,?,?,?,?)",
            (cfg.host_id, now_ts(), level, kind, title, detail, value),
        )

    # ---------------- 保留策略 ----------------
    def _housekeeping(self, cfg: Settings) -> None:
        now = time.monotonic()
        if now - self._housekeep_at < 600:
            return
        self._housekeep_at = now
        removed = self.db.prune(
            sample_days=cfg.sample_retention_days,
            proc_hours=cfg.proc_retention_hours,
            event_days=cfg.event_retention_days,
            snapshot_days=cfg.snapshot_retention_days,
        )
        log(f"保留策略清理: {removed}")

    # ---------------- 对外快照 ----------------
    def live(self) -> dict:
        return self._live

    def policy_state(self) -> dict:
        return self._policy_state

    def last_action(self) -> dict | None:
        return self._last_action


ENGINE = Engine()
