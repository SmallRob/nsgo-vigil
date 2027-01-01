"""Global configuration: defaults, JSON persistence and hot reload.

Settings are written by the web UI (``/api/settings``) to
``$VIGIL_HOME/data/settings.json`` and re-read by the engine on every sample,
so saving takes effect without restarting the service.

The data directory defaults to ``~/.vigil`` and can be overridden with
``VIGIL_HOME`` (used by tests and packaged services).
"""
from __future__ import annotations

import json
import os
import platform
import socket
import threading
from dataclasses import dataclass, asdict, fields
from pathlib import Path

APP_DIR = Path(__file__).resolve().parent.parent


def home_dir() -> Path:
    raw = os.environ.get("VIGIL_HOME", "").strip()
    if raw:
        return Path(raw).expanduser()
    return Path.home() / ".vigil"


DATA_DIR = home_dir() / "data"
CONFIG_PATH = DATA_DIR / "settings.json"
LOG_DIR = home_dir() / "logs"


def default_remote_env_file() -> str:
    return str(DATA_DIR / "remote.env")


def _env_admin_password() -> str:
    return os.environ.get("VIGIL_ADMIN_PASSWORD", "").strip()


@dataclass
class Settings:
    # --- identity ---
    host_id: str = ""
    host_name: str = ""

    # --- sampling ---
    interval_sec: float = 2.0          # system sample interval (seconds)
    proc_top_n: int = 10               # top N processes persisted per sample
    app_poll_sec: float = 1.0          # foreground application poll interval

    # --- guard thresholds (percent) ---
    deep_threshold_pct: float = 95.0
    predict_threshold_pct: float = 88.0
    emergency_threshold_pct: float = 98.0

    # --- cooldowns (minutes) ---
    deep_cooldown_min: int = 15
    light_cooldown_min: int = 5
    emergency_cooldown_min: int = 3

    # --- guard switches ---
    auto_guard: bool = True
    predict_only_when_busy: bool = True
    busy_runtime_min: int = 5
    standby_purge_enabled: bool = True
    protected_processes: str = ""
    cleanup_cpu_gate_pct: float = 85.0
    collect_watchdog_sec: int = 45
    ports_snapshot: bool = True

    # --- retention ---
    sample_retention_days: int = 7
    proc_retention_hours: int = 6
    event_retention_days: int = 30

    # --- performance replay snapshots ---
    snapshot_enabled: bool = True
    snapshot_interval_sec: int = 300
    snapshot_retention_days: int = 30
    snapshot_high_cpu_pct: float = 80.0
    snapshot_high_mem_pct: float = 85.0

    # --- remote Linux hosts (SSH probe) ---
    remote_monitor_enabled: bool = True
    remote_interval_sec: int = 20
    remote_timeout_sec: int = 20
    remote_hosts_disabled: str = ""          # comma-separated short IDs disabled in Vigil
    remote_env_file: str = ""                # optional path to an SSH hosts env file

    # --- service ---
    server_host: str = "127.0.0.1"
    server_port: int = 8752
    agent_token: str = ""                    # optional shared secret for /api/agent/ingest
    admin_password: str = ""                 # web lock password; never returned by the API

    def ensure_identity(self) -> "Settings":
        if not self.host_id:
            self.host_id = f"{socket.gethostname()}-{platform.node()}"
        if not self.host_name:
            self.host_name = socket.gethostname() or "local"
        return self

    def to_dict(self) -> dict:
        return asdict(self)

    @classmethod
    def from_dict(cls, data: dict) -> "Settings":
        known = {f.name for f in fields(cls)}
        clean = {k: v for k, v in (data or {}).items() if k in known}
        obj = cls(**clean)
        obj.ensure_identity()
        if not obj.admin_password:
            obj.admin_password = _env_admin_password()
        return obj


class ConfigManager:
    """Thread-safe settings container: one copy in memory, one on disk."""

    def __init__(self, path: Path = CONFIG_PATH):
        self._path = path
        self._lock = threading.RLock()
        self._settings = self._load()

    def _load(self) -> Settings:
        try:
            if self._path.exists():
                raw = json.loads(self._path.read_text(encoding="utf-8"))
                return Settings.from_dict(raw)
        except Exception as exc:
            _log(f"配置读取失败，使用默认值: {exc}")
        return Settings().ensure_identity()

    def _save(self, settings: Settings) -> None:
        self._path.parent.mkdir(parents=True, exist_ok=True)
        tmp = self._path.with_suffix(".json.tmp")
        tmp.write_text(json.dumps(settings.to_dict(), ensure_ascii=False, indent=2), encoding="utf-8")
        os.replace(tmp, self._path)

    def get(self) -> Settings:
        with self._lock:
            return Settings.from_dict(self._settings.to_dict())

    def update(self, patch: dict) -> Settings:
        with self._lock:
            merged = self._settings.to_dict()
            for key, value in (patch or {}).items():
                if key in merged and value is not None:
                    merged[key] = value
            new = Settings.from_dict(merged)
            self._settings = new
            self._save(new)
            return new

    def reset(self) -> Settings:
        with self._lock:
            new = Settings().ensure_identity()
            self._settings = new
            self._save(new)
            return new


def _log(msg: str) -> None:
    import datetime as _dt
    try:
        LOG_DIR.mkdir(parents=True, exist_ok=True)
        line = f"[{_dt.datetime.now():%Y-%m-%d %H:%M:%S}] {msg}\n"
        with open(LOG_DIR / "vigil.log", "a", encoding="utf-8") as fh:
            fh.write(line)
    except Exception:
        pass


log = _log

CONFIG = ConfigManager()
