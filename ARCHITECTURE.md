# Architecture

Vigil is a monorepo with a native Go desktop app and an optional Python service that also serves a web dashboard.

```
┌──────────────────────────── apps/vigil (Go 1.27.5, NSGo v0.8.0) ───────────────────────────┐
│  main.go / app.go        unified entry, config dir, theme, lifecycle                       │
│  shell.go                sidebar with two sections: This computer (6) + Servers (5)         │
│                                                                                             │
│  internal/local    ──►   internal/platform   (psutil-free Go: ctypes/sysctl/shell probes)  │
│  internal/fleet    ──►   HTTP/SSE client ──► apps/server (FastAPI, SQLite)                 │
│                        └─ optional auto-launch of server/main.py through VIGIL_SERVER_DIR  │
└─────────────────────────────────────────────────────────────────────────────────────────────┘
                                             │
                                             ▼
┌──────────────────────────── apps/server (Python 3.10+, FastAPI) ───────────────────────────┐
│  main.py          lifespan: ENGINE.start(), REMOTE.start(); static mount of web/            │
│  app/config.py    $VIGIL_HOME data dirs, dataclass Settings, JSON persistence + hot reload  │
│  app/db.py        SQLite WAL schema (hosts, samples, proc_samples, snapshots, app_usage, …) │
│  app/engine.py    sampling loop, guard policy, watchdog, retention cleanup, actions         │
│  app/collectors/  system.py / processes.py / apps.py / temperature.py / winperf.py          │
│  app/remote_monitor.py  SSH scheduler + read-only POSIX probe parser                        │
│  app/ssh_hosts.py       remote.env registry + paramiko transport + credential redaction    │
│  app/access.py    web lock state, password verification, session cookie, cooldown          │
│  app/api.py       REST + SSE endpoints                                                      │
│  app/diagnostics.py     crash/hang aggregates + system/action timeline                      │
│  web/             static SPA: index.html, css/, js/app.js, js/views.js, vendor/echarts      │
└─────────────────────────────────────────────────────────────────────────────────────────────┘
```

## Desktop app (`apps/vigil`)

- **Single shell.** `shell.go` owns navigation (`local:*` and `fleet:*`), the top bar, tray icon, keyboard shortcuts and the settings dialog entry. Page state uses `core.Signal`; background goroutines post updates back to the UI thread with `cx.Post`.
- **Local module (`internal/local`).** Local computer views and store:
  - `local:overview` — health cards, one-click tune, cleanup summary.
  - `local:clean` — memory trim card and categorized junk cleanup with confirmation.
  - `local:tweaks` — reversible per-platform tuning switches.
  - `local:processes` — sortable process table and safe termination.
  - `local:autostart` — startup entry toggles.
  - `local:diag` — environment report.
  `internal/platform` isolates OS specifics behind one interface (`platform.System`) with build-tag files for Windows, macOS and Linux (`windows.go`, `windows_tweaks.go`, `darwin.go`, `linux.go`, `util_*.go`).
- **Fleet module (`internal/fleet`).** HTTP/SSE client and server views:
  - `fleet:overview`, `fleet:realtime`, `fleet:trends`, `fleet:apps`, `fleet:diag`.
  - `api.go` resolves the server address (explicit URL, settings host/port) and can start the bundled server (`EnsureDaemon`) using the Python environment found in `apps/server`.
  - `state.go` holds signals and polling; pages only poll while visible; `/api/stream` (SSE) drives live data.
  - `settings.go` edits server settings through `PUT /api/settings`.
- **Persistence.** Desktop preferences are stored under `%APPDATA%\Vigil` (or `VIGIL_CONFIG_DIR`) via NSGo `core.Persisted`; fleet and local window state use separate key namespaces (`local.window.*`, `fleet.window.*`).
- **Headless tests.** `app_test.go` runs the NSGo test harness with injected fake backends (`newSystem`, fake HTTP server) and never touches the real host, server data or network.

## Server (`apps/server`)

### Request lifecycle

1. `main.py` creates the FastAPI app with a lifespan that starts `ENGINE` (sampling/guard) and `REMOTE` (SSH scheduler).
2. An HTTP middleware enforces the web lock: while locked, every `/api/*` route returns `423` except `/api/health`, `/healthz`, `/api/lock`, `/api/unlock` and `/api/agent/ingest` unless the request carries a valid `vigil_unlock` cookie.
3. `app.mount("/", StaticFiles(..., html=True))` serves the dashboard and its assets.
4. `GET /api/stream` is a Server-Sent Events stream pushing one live snapshot per second.

### Data and storage

- `$VIGIL_HOME` defaults to `~/.vigil`; `data/vigil.db` is SQLite in WAL mode. Tables cover hosts, system samples, process samples, snapshots, application usage, events, agent heartbeats and ports.
- Settings live in `data/settings.json` and are loaded through `ConfigManager`; the engine reads a fresh copy on every sample so saving in the UI takes effect without a restart.
- Retention windows for samples, process samples, events and snapshots are applied periodically by the engine.

### Guard engine

`app/engine.py` samples the local host, evaluates memory pressure against three thresholds (predict / deep / emergency), honors cooldowns and a CPU gate, and records actions in the event log. Only manual actions (`/api/actions/{action}`) and automatic guard steps can trim working sets or clean junk; protected processes are never touched.

### API surface

| Area | Endpoints |
| --- | --- |
| Health / identity | `GET /api/health`, `GET /healthz`, `GET /api/hosts` |
| Live and history | `GET /api/overview`, `/api/series`, `/api/realtime`, `/api/stream`, `/api/processes`, `/api/ports`, `/api/peak-minutes` |
| Snapshots | `GET /api/snapshots`, `/api/snapshots/near`, `/api/snapshots/{id}` |
| Application usage | `GET /api/apps`, `/api/apps/range`, `/api/apps/hourly`, `/api/apps/calendar`, `/api/apps/export.csv` |
| Diagnostics | `GET /api/diagnostics`, `/api/events` |
| Settings and lock | `GET/PUT /api/settings`, `POST /api/settings/reset`, `GET/POST /api/lock`, `POST /api/unlock` |
| Actions | `POST /api/actions/{light_recycle|deep_clean|standby_purge}` |
| Remote hosts and agent | `GET /api/remote-hosts`, `POST /api/remote-hosts/{id}/collect`, `PUT /api/remote-hosts/{id}`, `POST /api/agent/ingest` |

### Remote Linux hosts

`app/remote_monitor.py` schedules one read-only POSIX probe per enabled host through `app/ssh_hosts.py`.

- **Host registry.** `remote.env` uses `REMOTE_<ID>_<FIELD>=value`; fields are `NAME, HOST, USER, PASSWORD, PORT, GROUP, NOTE, ENABLED, TIMEOUT`. Passwords can also come from environment variables with the same key. `public_host()` strips credentials before anything is logged or returned; the API exposes the env file path but never its contents.
- **Transport.** `ssh_hosts.run_on_host` opens one `paramiko` connection, runs one exec and decodes UTF-8 with GBK/latin-1 fallback. The optional dependency is detected at runtime.
- **Probe parser.** The probe emits marked sections (`@@META@@`, `@@MEM@@`, `@@DF@@`, `@@PS@@`, `@@STAT1/2@@`, `@@NET1/2@@`, `@@DSTAT1/2@@`, `@@PSTAT1/2@@`, `@@PORTS@@`, etc.). `parse_probe()` computes deltas for CPU, network and disk I/O and returns normalized samples, processes, ports and metadata. Covered by `tests/test_remote_monitor.py`.
- **Read-only guarantee.** Remote hosts never receive cleanup or action requests; `POST /api/actions/*` rejects a `host_id` other than the local host.

### Access control and lock screen

- `app/access.py` keeps lock state in `data/lock_state.json` and valid unlock tokens in memory.
- There is **no default password**. `password_configured()` checks `VIGIL_ADMIN_PASSWORD` first, then `settings.admin_password`. Locking before a password exists returns `503`; unlocking without one returns `503`.
- Passwords are compared with `hmac.compare_digest`; five consecutive failures trigger a 30-second cooldown; a successful unlock issues an HttpOnly `vigil_unlock` cookie valid for seven days.
- `GET /api/settings` hides `admin_password` and returns only `admin_password_set`; `PUT /api/settings` ignores empty or `********` values so saving other fields never clears the password.

### Web dashboard (`web/`)

- `index.html` defines the shell, sidebar, views and lock/about modals. `css/app.css` holds the design tokens and layout, `css/theme.css` the light theme and lock screen, `css/views.css` the real-time / trends / apps / diagnostics views.
- `js/app.js` contains core helpers, data fetching, settings and overview rendering; `js/views.js` contains the multi-view pages. Charts use the bundled `vendor/echarts.min.js` (no CDN requests).
- Dark and light themes follow `vigil_theme` in `localStorage`, and `tests/dom_ids_check.py` guards against JS referencing ids missing from the HTML.

## Security boundaries

| Boundary | Enforcement |
| --- | --- |
| Desktop local destructive actions | Explicit confirmation dialogs; protected process list; platform layer only cleans known cache/junk locations. |
| Remote SSH hosts | Read-only probe script; credentials never serialized to API responses or logs; host enable/disable state stored separately from `remote.env`. |
| Web lock | HTTP middleware returns 423 for protected `/api/*` paths while locked; no hard-coded password; signed-compare password check and failure cooldown. |
| Agent ingest | Optional shared token via `X-Vigil-Token`; host id required. |
| Local data | `$VIGIL_HOME` files; `.gitignore` excludes DBs, logs, settings and env files. |

## Build and test flow

- **Desktop:** `gofmt -w apps/vigil`, `go vet ./apps/vigil/...`, `go test ./apps/vigil/...`, `cd apps/vigil && go tool nsgo build -target <target>`.
- **Server:** `cd apps/server && python -m unittest discover -s tests -p "test_*.py" -v`, `python tests/dom_ids_check.py`, and `python tests/smoke.py --base <url>` against a running instance.
- **CI:** `.github/workflows/ci.yml` runs desktop checks on Windows/Ubuntu/macOS and server checks on Ubuntu; `.github/workflows/release.yml` builds tagged releases per platform.
