"""Self-contained SSH host registry and read-only command runner.

Hosts are described by an env-style file (default: ``$VIGIL_HOME/data/remote.env``)
with keys ``REMOTE_<ID>_<FIELD>`` where FIELD is one of name, host, user,
password, port, group, note, enabled, timeout.  The file is never returned by
the API (``public_host`` strips credentials); missing passwords fall back to
the process environment under the same key name.

Paramiko is optional: the server still starts and shows the configured host
list when it is missing, but collection fails with a clear message until
``pip install paramiko`` is done.
"""
from __future__ import annotations

import io
import os
from pathlib import Path
from typing import Any, Optional

FIELDS = ("name", "host", "user", "password", "port", "group", "note", "enabled", "timeout")
PUBLIC_FIELDS = ("id", "name", "host", "user", "port", "group", "note", "enabled")


def paramiko_available() -> bool:
    try:
        import paramiko  # noqa: F401
        return True
    except Exception:
        return False


def parse_env_file(path: str | Path) -> dict[str, str]:
    """Parse a KEY=VALUE env file (comments, optional ``export``, quotes)."""
    out: dict[str, str] = {}
    try:
        with io.open(path, "r", encoding="utf-8") as fh:
            text = fh.read()
    except OSError:
        return out
    for raw in text.splitlines():
        line = raw.strip()
        if not line or line.startswith("#"):
            continue
        if line.startswith("export "):
            line = line[len("export "):].strip()
        if "=" not in line:
            continue
        key, _, value = line.partition("=")
        key = key.strip()
        if not key:
            continue
        value = value.strip()
        if len(value) >= 2 and value[0] == value[-1] and value[0] in ("'", '"'):
            value = value[1:-1]
        out[key] = value
    return out


def _as_bool(value: str | None, default: bool = True) -> bool:
    if value is None:
        return default
    return str(value).strip().lower() in ("1", "true", "yes", "on", "enabled")


def load_hosts(env_file: str | Path) -> tuple[list[dict], list[str]]:
    """Load the host table. Returns ``(hosts, problems)``."""
    values = parse_env_file(env_file)
    hosts: list[dict] = []
    problems: list[str] = []

    ids: list[str] = []
    for key in values:
        if not key.startswith("REMOTE_"):
            continue
        rest = key[len("REMOTE_"):]
        if "_" not in rest:
            continue
        sid, _, field = rest.partition("_")
        sid = sid.lower()
        if field.upper() in {f.upper() for f in FIELDS} and sid not in ids:
            ids.append(sid)

    for sid in sorted(ids):
        entry: dict[str, Any] = {"id": sid}
        for field in FIELDS:
            raw = values.get(f"REMOTE_{sid.upper()}_{field.upper()}")
            if raw is None:
                raw = os.environ.get(f"REMOTE_{sid.upper()}_{field.upper()}")
            entry[field] = raw
        entry["enabled"] = _as_bool(entry.get("enabled"), True)
        try:
            entry["port"] = int(entry.get("port") or 22)
        except (TypeError, ValueError):
            entry["port"] = 22
        try:
            entry["timeout"] = int(entry.get("timeout") or 25)
        except (TypeError, ValueError):
            entry["timeout"] = 25
        entry["name"] = entry.get("name") or sid
        entry["group"] = entry.get("group") or "remote"

        if not entry.get("host"):
            problems.append(f"{sid}: no host")
            continue
        if not entry.get("user"):
            entry["user"] = "root"
        if not entry.get("password") and not entry.get("key_file"):
            problems.append(f"{sid}: no password configured")
        hosts.append(entry)

    if not hosts and not problems:
        problems.append(f"no remote hosts configured in {env_file}")
    return hosts, problems


def public_host(host: dict) -> dict:
    """Return the host record without credentials."""
    return {k: host.get(k) for k in PUBLIC_FIELDS}


def find_host(hosts: list[dict], wanted: str) -> Optional[dict]:
    """Look a host up by id (case-insensitive) or by address."""
    if not wanted:
        return None
    key = wanted.strip().lower()
    for host in hosts:
        if str(host.get("id", "")).lower() == key:
            return host
    for host in hosts:
        if str(host.get("host")) == wanted.strip():
            return host
    return None


def _decode(data: bytes | str | None) -> str:
    if data is None:
        return ""
    if isinstance(data, str):
        return data
    for enc in ("utf-8", "gbk", "latin-1"):
        try:
            return data.decode(enc)
        except UnicodeDecodeError:
            continue
    return data.decode("utf-8", "replace")


def run_on_host(host: dict, script: str, timeout: int = 25) -> tuple[int, str, str]:
    """Run a single read-only script over SSH and return ``(rc, stdout, stderr)``.

    The caller is responsible for keeping the script non-destructive; Vigil only
    sends read-only probes (cat/grep/ps/ss/df).
    """
    try:
        import paramiko
    except Exception as exc:  # pragma: no cover - depends on optional dependency
        raise RuntimeError("paramiko 未安装，无法采集远程主机（pip install paramiko）") from exc

    client = paramiko.SSHClient()
    client.set_missing_host_key_policy(paramiko.AutoAddPolicy())
    limit = max(5, int(timeout))
    connect_kwargs: dict[str, Any] = {
        "hostname": host.get("host"),
        "port": int(host.get("port") or 22),
        "username": host.get("user") or "root",
        "timeout": min(limit, 15),
        "banner_timeout": min(limit, 15),
        "auth_timeout": min(limit, 15),
        "look_for_keys": False,
        "allow_agent": False,
    }
    if host.get("password"):
        connect_kwargs["password"] = host.get("password")
    else:
        connect_kwargs["password"] = ""
    try:
        client.connect(**connect_kwargs)
        stdin, stdout, stderr = client.exec_command(script, timeout=limit)
        stdout.channel.settimeout(limit)
        stderr.channel.settimeout(limit)
        out = _decode(stdout.read())
        err = _decode(stderr.read())
        rc = stdout.channel.recv_exit_status()
        return rc, out, err
    finally:
        try:
            client.close()
        except Exception:
            pass
