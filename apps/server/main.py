"""Vigil server entry point.

Runs the FastAPI API, the sampling/guard engine, the optional remote SSH
monitor and serves the bundled web dashboard.

    python main.py --host 127.0.0.1 --port 8752

Data lives in ``$VIGIL_HOME`` (default ``~/.vigil``): ``data/`` for SQLite and
settings, ``logs/`` for text logs.
"""
from __future__ import annotations

import sys
import threading
from contextlib import asynccontextmanager
from pathlib import Path

APP_DIR = Path(__file__).resolve().parent
if str(APP_DIR) not in sys.path:
    sys.path.insert(0, str(APP_DIR))

import uvicorn
from fastapi import FastAPI, Request
from fastapi.responses import JSONResponse
from fastapi.staticfiles import StaticFiles

from app import access
from app.api import router
from app.config import CONFIG, LOG_DIR, log
from app.engine import ENGINE
from app.remote_monitor import REMOTE

FRONTEND_DIR = APP_DIR / "web"
VERSION = "0.1.0"

@asynccontextmanager
async def lifespan(_app: FastAPI):
    LOG_DIR.mkdir(parents=True, exist_ok=True)
    ENGINE.start()
    REMOTE.start()
    log(f"Vigil 服务端启动 v{VERSION}")
    try:
        yield
    finally:
        REMOTE.stop()
        ENGINE.stop()
        log("Vigil 服务端停止")


app = FastAPI(title="Vigil", version=VERSION, docs_url="/api/docs", lifespan=lifespan)
app.include_router(router)

# API routes that stay reachable while the web UI is locked.
LOCK_PUBLIC_API = {"/api/health", "/healthz", "/api/lock", "/api/unlock", "/api/agent/ingest"}


@app.middleware("http")
async def _access_gate(request: Request, call_next):
    path = request.url.path
    if access.is_locked() and path.startswith("/api/") and path not in LOCK_PUBLIC_API:
        token = request.cookies.get(access.COOKIE_NAME)
        if not access.is_authorized(token):
            return JSONResponse(status_code=423, content={"detail": "已锁定，请输入管理员密码解锁", "locked": True})
    return await call_next(request)


@app.get("/healthz")
def healthz():
    return {"ok": True, "version": VERSION}


if FRONTEND_DIR.exists():
    app.mount("/", StaticFiles(directory=str(FRONTEND_DIR), html=True), name="frontend")


def serve(host: str | None = None, port: int | None = None, background: bool = False):
    cfg = CONFIG.get()
    host = host or cfg.server_host
    port = port or cfg.server_port
    if background:
        thread = threading.Thread(
            target=uvicorn.run,
            args=(app,),
            kwargs={"host": host, "port": port, "log_level": "warning"},
            daemon=True,
            name="vigil-api",
        )
        thread.start()
        return thread
    uvicorn.run(app, host=host, port=port, log_level="warning")


if __name__ == "__main__":
    import argparse

    ap = argparse.ArgumentParser(description="Vigil server")
    ap.add_argument("--host", default=None, help="bind address (default: settings.server_host)")
    ap.add_argument("--port", type=int, default=None, help="listen port (default: 8752)")
    ap.add_argument("--version", action="version", version=f"Vigil {VERSION}")
    args = ap.parse_args()
    serve(args.host, args.port)
