"""SQLite 存储层。

要点（来自生产经验，避免重蹈覆辙）：
- WAL 模式 + busy_timeout=30s：多写者（采集线程 / 清理线程 / HTTP 线程）共用一个库。
- 进程内再用一把写锁做互斥，SQLite 不会因并发写直接抛 "database is locked"。
- 每线程独立连接（threading.local），避免跨线程复用 connection 对象。
- 保留策略：原始采样按天滚动清理，进程采样只保留最近几小时。
"""
from __future__ import annotations

import sqlite3
import threading
import time
from pathlib import Path
from typing import Any, Iterable, Sequence

from .config import DATA_DIR

_local = threading.local()
_write_lock = threading.RLock()

SCHEMA = """
CREATE TABLE IF NOT EXISTS hosts (
    id          TEXT PRIMARY KEY,
    name        TEXT,
    platform    TEXT,
    first_seen  INTEGER,
    last_seen   INTEGER
);

CREATE TABLE IF NOT EXISTS samples (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id        TEXT NOT NULL,
    ts             INTEGER NOT NULL,
    cpu_pct        REAL,
    mem_pct        REAL,
    mem_used       INTEGER,
    mem_total      INTEGER,
    swap_pct       REAL,
    disk_pct       REAL,
    disk_free      INTEGER,
    disk_read_bps  REAL,
    disk_write_bps REAL,
    net_recv_bps   REAL,
    net_sent_bps   REAL,
    load1          REAL,
    procs_total    INTEGER,
    procs_running  INTEGER
);
CREATE INDEX IF NOT EXISTS idx_samples_host_ts ON samples(host_id, ts);

CREATE TABLE IF NOT EXISTS proc_samples (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id     TEXT NOT NULL,
    ts          INTEGER NOT NULL,
    pid         INTEGER NOT NULL,
    name        TEXT,
    cpu_pct     REAL,
    mem_rss     INTEGER,
    threads     INTEGER,
    username    TEXT,
    create_time REAL
);
CREATE INDEX IF NOT EXISTS idx_proc_host_ts ON proc_samples(host_id, ts);
CREATE INDEX IF NOT EXISTS idx_proc_name ON proc_samples(host_id, name, ts);

CREATE TABLE IF NOT EXISTS app_usage (
    host_id   TEXT NOT NULL,
    day       TEXT NOT NULL,
    app_key   TEXT NOT NULL,
    app_name  TEXT,
    seconds   REAL DEFAULT 0,
    first_ts  INTEGER,
    last_ts   INTEGER,
    PRIMARY KEY (host_id, day, app_key)
);
CREATE INDEX IF NOT EXISTS idx_app_usage_day ON app_usage(host_id, day, seconds DESC);

CREATE TABLE IF NOT EXISTS events (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id TEXT NOT NULL,
    ts      INTEGER NOT NULL,
    level   TEXT,       -- info / warn / danger / success
    kind    TEXT,       -- sample / action / policy / system
    title   TEXT,
    detail  TEXT,
    value   REAL
);
CREATE INDEX IF NOT EXISTS idx_events_host_ts ON events(host_id, ts DESC);

CREATE TABLE IF NOT EXISTS settings (
    k TEXT PRIMARY KEY,
    v TEXT
);

CREATE TABLE IF NOT EXISTS ports (
    id      INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id TEXT NOT NULL,
    ts      INTEGER NOT NULL,
    proto   TEXT,
    ip      TEXT,
    port    INTEGER,
    pid     INTEGER,
    name    TEXT
);
CREATE INDEX IF NOT EXISTS idx_ports_host_ts ON ports(host_id, ts);

CREATE TABLE IF NOT EXISTS agent_heartbeat (
    host_id TEXT PRIMARY KEY,
    ts      INTEGER,
    meta    TEXT
);

-- 性能回溯快照：每 5 分钟或高负载时留一份进程快照，可回看当时谁在忙
CREATE TABLE IF NOT EXISTS snapshots (
    id             INTEGER PRIMARY KEY AUTOINCREMENT,
    host_id        TEXT NOT NULL,
    ts             INTEGER NOT NULL,
    trigger        TEXT,
    cpu_pct        REAL,
    mem_pct        REAL,
    disk_read_bps  REAL,
    disk_write_bps REAL,
    net_recv_bps   REAL,
    net_sent_bps   REAL,
    system_json    TEXT,
    procs_json     TEXT
);
CREATE INDEX IF NOT EXISTS idx_snapshots_host_ts ON snapshots(host_id, ts DESC);

-- 按小时的应用时长（应用时长统计仪表的小时分布）
CREATE TABLE IF NOT EXISTS app_hourly (
    host_id   TEXT NOT NULL,
    day       TEXT NOT NULL,
    hour      INTEGER NOT NULL,
    app_key   TEXT NOT NULL,
    app_name  TEXT,
    seconds   REAL DEFAULT 0,
    PRIMARY KEY (host_id, day, hour, app_key)
);
CREATE INDEX IF NOT EXISTS idx_app_hourly_day ON app_hourly(host_id, day);
"""

# 增量迁移：老库缺列时补齐（SQLite 没有 ADD COLUMN IF NOT EXISTS，只能查 pragma）
MIGRATIONS: dict[str, dict[str, str]] = {
    "samples": {
        "commit_pct": "REAL",
        "commit_total": "INTEGER",
        "cache_bytes": "INTEGER",
        "handle_count": "INTEGER",
        "net_conns": "INTEGER",
        "uptime_sec": "REAL",
        "cpu_cores": "TEXT",
        "temp_cpu": "REAL",
        "cpu_freq": "REAL",
    },
    "proc_samples": {
        "handles": "INTEGER",
        "io_read_bps": "REAL",
        "io_write_bps": "REAL",
        "ppid": "INTEGER",
        "parent_name": "TEXT",
    },
}


class Database:
    def __init__(self, path: Path | str = DATA_DIR / "vigil.db"):
        self.path = Path(path)
        self.path.parent.mkdir(parents=True, exist_ok=True)
        self._init_schema()

    # ---------------- 连接 ----------------
    def _conn(self) -> sqlite3.Connection:
        conn = getattr(_local, "conn", None)
        if conn is not None and getattr(_local, "path", None) == str(self.path):
            return conn
        conn = sqlite3.connect(self.path, timeout=30.0, check_same_thread=False)
        conn.row_factory = sqlite3.Row
        conn.execute("PRAGMA journal_mode=WAL")
        conn.execute("PRAGMA synchronous=NORMAL")
        conn.execute("PRAGMA busy_timeout=30000")
        conn.execute("PRAGMA wal_autocheckpoint=2000")
        _local.conn = conn
        _local.path = str(self.path)
        return conn

    def _init_schema(self) -> None:
        with _write_lock:
            conn = self._conn()
            conn.executescript(SCHEMA)
            conn.commit()
        self._migrate()

    def _migrate(self) -> None:
        """按需补列，保证老库能平滑升级。"""
        with _write_lock:
            conn = self._conn()
            for table, cols in MIGRATIONS.items():
                try:
                    have = {r["name"] for r in conn.execute(f"PRAGMA table_info({table})").fetchall()}
                except Exception:
                    continue
                if not have:
                    continue
                for col, ctype in cols.items():
                    if col in have:
                        continue
                    try:
                        conn.execute(f"ALTER TABLE {table} ADD COLUMN {col} {ctype}")
                    except Exception:
                        pass
            conn.commit()

    # ---------------- 写 ----------------
    def execute(self, sql: str, params: Sequence = ()) -> int:
        with _write_lock:
            conn = self._conn()
            cur = conn.execute(sql, tuple(params))
            conn.commit()
            return cur.lastrowid or 0

    def executemany(self, sql: str, seq: Iterable[Sequence]) -> None:
        rows = list(seq)
        if not rows:
            return
        with _write_lock:
            conn = self._conn()
            conn.executemany(sql, rows)
            conn.commit()

    # ---------------- 读 ----------------
    def query(self, sql: str, params: Sequence = ()) -> list[dict]:
        conn = self._conn()
        cur = conn.execute(sql, tuple(params))
        return [dict(r) for r in cur.fetchall()]

    def query_one(self, sql: str, params: Sequence = ()) -> dict | None:
        conn = self._conn()
        cur = conn.execute(sql, tuple(params))
        row = cur.fetchone()
        return dict(row) if row else None

    def scalar(self, sql: str, params: Sequence = (), default: Any = None) -> Any:
        conn = self._conn()
        cur = conn.execute(sql, tuple(params))
        row = cur.fetchone()
        if not row or row[0] is None:
            return default
        return row[0]

    # ---------------- 保留策略 ----------------
    def prune(self, sample_days: int = 7, proc_hours: int = 6, event_days: int = 30,
              snapshot_days: int = 30) -> dict:
        now = int(time.time())
        s_cut = now - sample_days * 86400
        p_cut = now - proc_hours * 3600
        e_cut = now - event_days * 86400
        snap_cut = now - snapshot_days * 86400
        removed = {}
        with _write_lock:
            conn = self._conn()
            removed["samples"] = conn.execute("DELETE FROM samples WHERE ts < ?", (s_cut,)).rowcount
            removed["proc_samples"] = conn.execute("DELETE FROM proc_samples WHERE ts < ?", (p_cut,)).rowcount
            removed["events"] = conn.execute("DELETE FROM events WHERE ts < ?", (e_cut,)).rowcount
            removed["snapshots"] = conn.execute("DELETE FROM snapshots WHERE ts < ?", (snap_cut,)).rowcount
            conn.commit()
        return removed

    def vacuum(self) -> None:
        with _write_lock:
            self._conn().execute("VACUUM")


DB = Database()


def now_ts() -> int:
    return int(time.time())
