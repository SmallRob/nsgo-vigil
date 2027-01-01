# AGENTS.md — Vigil

Compact map for coding agents working in this repository.

## Repository shape

- Go workspace root: `go.work` uses `./apps/vigil` (`github.com/nsgo-dev/nsgo-vigil/apps/vigil`, Go 1.27.5, NSGo v0.8.0, `nsgo-ui`).
- Desktop app: `apps/vigil`
  - `shell.go`, `app.go`, `main.go`, `theme.go`, `ui_kit.go` — unified shell, entry, theme, shared widgets.
  - `internal/local/` — local computer pages (`overview`, `clean`, `tweaks`, `processes`, `autostart`, `diag`), store and widgets.
  - `internal/fleet/` — server monitoring pages (`overview`, `realtime`, `trends`, `apps`, `diag`), API client, SSE, settings, charts.
  - `internal/platform/` — OS capability layer; platform files use suffixes (`windows.go`, `darwin.go`, `linux.go`, `util_*.go`, `os_windows.go`, `os_other.go`).
  - Tests: `app_test.go`, `local_fixtures_test.go`, `fleet_fixtures_test.go`, `internal/platform/*_test.go` (headless, fake backends).
- Server: `apps/server` — FastAPI app in `app/`, static dashboard in `web/`, tests in `tests/`.
- Docs: `README.md` (English), `docs/readme/README.zh-CN.md` (Chinese), `ARCHITECTURE.md`, `CHANGELOG.md`, `changelog.d/`.

## Commands

Use Go **1.27.5** (NSGo v0.8.0 is pinned as a Go tool in `apps/vigil/go.mod`). If your host has another Go version first on `PATH`, point `GOROOT` and `PATH` at a 1.27.5 installation before running the commands below.

```bash
gofmt -l apps/vigil
gofmt -w apps/vigil
go vet ./apps/vigil/...
go test ./apps/vigil/...
cd apps/vigil && go tool nsgo build -target windows_x64   # windows_x64 | macos_arm64 | linux_x64
```

Server (use an existing venv with `fastapi`, `uvicorn`, `psutil`, `paramiko`; never commit a venv):

```bash
cd apps/server
python -m unittest discover -s tests -p "test_*.py" -v
python tests/dom_ids_check.py
# smoke (needs running server and same VIGIL_HOME as the server)
VIGIL_HOME=/tmp/vigil-dev python main.py --host 127.0.0.1 --port 18753
VIGIL_HOME=/tmp/vigil-dev python tests/smoke.py --base http://127.0.0.1:18753
```

`tests/smoke.py` will run a real `light_recycle` only when passed `--action`; otherwise it is read-only plus a settings round-trip. Unit tests and headless Go tests must never depend on the live host, network or DB.

## Invariants

- **No secrets or internal identifiers** in code, docs, tests, fixtures or screenshots: no real IPs/domains, no default passwords, no employee/user paths. Use `example` domains and RFC 5737 test addresses (`192.0.2.x`).
- **No default admin password.** The web lock must stay unusable until a password is configured; `GET /api/settings` must never return `admin_password`.
- **Remote SSH is read-only.** `remote.env` credentials are only used by `app/ssh_hosts.py` to connect; never return them from the API, never log them, and never run mutating commands on remote hosts.
- **NSGo state rules.** UI state lives in `core.Signal`; background goroutines return to the UI thread with `cx.Post`; only visible pages poll; persisted keys use the `local.*`, `fleet.*`, `ui.*` and `window.*` namespaces.
- **Theme tokens.** Pages use theme/UI-kit colors and shared components instead of hard-coded palette values; charts resolve colors through `cx.ResolveColor`.
- **Tests stay headless.** Gate live-system probes behind explicit env vars (`VIGIL_PROBE=1`, `VIGIL_LIVE_TWEAK=1`, `VIGIL_LIVE_CLEAN=1`) and skip by default.

## Change checklist

1. If desktop behavior changes, update/add fake fixtures and run `go test ./apps/vigil/...`.
2. If server API or schema changes, update `apps/server/tests`, the web client under `web/`, and this document/`ARCHITECTURE.md` as needed.
3. Add a `changelog.d/<topic>.md` fragment, or update `CHANGELOG.md` for the release, for user-visible changes.
4. Keep `apps/vigil/nsgo.yaml` version in sync with release tags and changelog.
5. Run `git grep -nE "(password|token|secret|10\.|192\.168\.)"` on your diff before pushing.
