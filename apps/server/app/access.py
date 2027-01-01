"""Administrator lock and access control.

- When locked, every ``/api/*`` route returns 423 except health checks, the
  lock/unlock endpoints and remote-agent ingest.
- Unlocking requires the administrator password configured in
  ``settings.admin_password`` or ``VIGIL_ADMIN_PASSWORD``. There is no
  built-in default password.
- An unlocked browser receives an HttpOnly session cookie (``vigil_unlock``)
  whose random token lives in memory.
- Lock state persists in ``$VIGIL_HOME/data/lock_state.json`` so a restart
  stays locked. Repeated wrong passwords trigger a short cooldown.
"""
from __future__ import annotations

import hmac
import json
import os
import secrets
import threading
import time

from .config import CONFIG, DATA_DIR, log

STATE_PATH = DATA_DIR / "lock_state.json"
COOKIE_NAME = "vigil_unlock"
TOKEN_TTL = 7 * 86400
MAX_FAILS = 5
FAIL_LOCK_SEC = 30.0

_lock = threading.RLock()
_locked = False
_tokens: dict[str, float] = {}
_fail_count = 0
_fail_until = 0.0


def _save_state(locked: bool) -> None:
    try:
        DATA_DIR.mkdir(parents=True, exist_ok=True)
        tmp = STATE_PATH.with_suffix(".json.tmp")
        tmp.write_text(json.dumps({"locked": bool(locked)}, ensure_ascii=False), encoding="utf-8")
        os.replace(tmp, STATE_PATH)
    except Exception as exc:
        log(f"锁定状态保存失败: {exc}")


def _load_state() -> bool:
    try:
        if STATE_PATH.exists():
            raw = json.loads(STATE_PATH.read_text(encoding="utf-8"))
            return bool(raw.get("locked"))
    except Exception as exc:
        log(f"锁定状态读取失败，按未锁定处理: {exc}")
    return False


_locked = _load_state()


def _event(level: str, kind: str, title: str, detail: str) -> None:
    try:
        from .db import DB, now_ts
        cfg = CONFIG.get()
        DB.execute(
            "INSERT INTO events(host_id, ts, level, kind, title, detail, value) VALUES(?,?,?,?,?,?,?)",
            (cfg.host_id, now_ts(), level, kind, title, detail, None),
        )
    except Exception:
        pass


def is_locked() -> bool:
    return _locked


def lock() -> None:
    global _locked
    with _lock:
        _locked = True
        _tokens.clear()
        _save_state(True)
    log("界面已锁定")
    _event("warn", "lock", "界面已锁定", "Vigil 网页端进入锁定状态")


def _expected_password() -> str:
    env_pwd = os.environ.get("VIGIL_ADMIN_PASSWORD", "").strip()
    if env_pwd:
        return env_pwd
    return (CONFIG.get().admin_password or "").strip()


def password_configured() -> bool:
    return bool(_expected_password())


def _prune_tokens(now: float) -> None:
    expired = [t for t, exp in _tokens.items() if exp <= now]
    for t in expired:
        _tokens.pop(t, None)


def unlock(password: str) -> tuple[bool, dict]:
    """Validate the admin password.

    Returns ``(True, {"token": ...})`` on success, or ``(False, {"status", "error"})``.
    """
    global _locked, _fail_count, _fail_until
    with _lock:
        now = time.time()
        if now < _fail_until:
            remain = int(_fail_until - now) + 1
            return False, {"status": 429, "error": f"尝试过于频繁，请 {remain} 秒后再试"}
        expected = _expected_password()
        if not expected:
            return False, {
                "status": 503,
                "error": "管理员密码尚未设置：请在设置页配置，或设置环境变量 VIGIL_ADMIN_PASSWORD 后重启",
            }
        if not hmac.compare_digest(str(password or "").encode("utf-8"), expected.encode("utf-8")):
            _fail_count += 1
            if _fail_count >= MAX_FAILS:
                _fail_count = 0
                _fail_until = now + FAIL_LOCK_SEC
                log("管理员密码连续错误，进入冷却")
                return False, {"status": 429, "error": f"密码错误次数过多，请 {int(FAIL_LOCK_SEC)} 秒后再试"}
            log("解锁失败：管理员密码错误")
            return False, {"status": 401, "error": "管理员密码错误"}
        _fail_count = 0
        _fail_until = 0.0
        _locked = False
        _tokens.clear()
        token = secrets.token_urlsafe(32)
        _tokens[token] = now + TOKEN_TTL
        _save_state(False)
    log("界面已解锁")
    _event("info", "unlock", "界面已解锁", "管理员密码校验通过")
    return True, {"token": token}


def is_authorized(token: str | None) -> bool:
    if not _locked:
        return True
    if not token:
        return False
    now = time.time()
    with _lock:
        _prune_tokens(now)
        exp = _tokens.get(token)
        return bool(exp and exp > now)
