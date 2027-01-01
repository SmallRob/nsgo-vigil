<p align="center">
  <img src="docs/assets/icon.png" alt="Vigil icon" width="112">
</p>

<h1 align="center">Vigil</h1>

<p align="center">
  <strong>Local tuning and server monitoring in one native desktop app — with an optional web dashboard and SSH fleet view.</strong>
</p>

<p align="center">
  <strong>English</strong> |
  <a href="docs/readme/README.zh-CN.md">简体中文</a>
</p>

<p align="center">
  <a href="https://github.com/SmallRob/nsgo-vigil/actions/workflows/ci.yml"><img alt="CI" src="https://github.com/SmallRob/nsgo-vigil/actions/workflows/ci.yml/badge.svg?branch=main"></a>
  <a href="https://github.com/SmallRob/nsgo-vigil/releases"><img alt="Latest release" src="https://img.shields.io/github/v/release/nsgo-dev/nsgo-vigil?sort=semver"></a>
  <a href="LICENSE"><img alt="License" src="https://img.shields.io/github/license/nsgo-dev/nsgo-vigil"></a>
  <img alt="Go" src="https://img.shields.io/badge/Go-1.27.5-00ADD8?logo=go&logoColor=white">
  <img alt="Python" src="https://img.shields.io/badge/Python-3.10%2B-3776AB?logo=python&logoColor=white">
</p>

Vigil is a native desktop application built on [NSGo](https://github.com/nsgo-dev/nsgo) that covers two jobs that usually need two tools:

- **This computer** — disk and memory cleanup, reversible system tweaks, startup items, running processes and a troubleshooting report for Windows, macOS and Linux desktops (including UOS and Kylin).
- **Servers** — live resource monitoring, replay snapshots, per-application usage and system diagnostics for the local server, plus read-only SSH monitoring of remote Linux hosts and a browser dashboard.

Both halves live behind one shell: one window, one sidebar, one theme toggle, one tray icon and one settings dialog. No account, no telemetry and no built-in password.


## Screenshots

| Desktop — server fleet | Web dashboard — overview |
| --- | --- |
| ![Vigil desktop — server fleet overview](docs/assets/screenshots/desktop-fleet-overview.png) | ![Vigil web dashboard — overview](docs/assets/screenshots/web-overview-dark.png) |

| Web dashboard — real-time monitor | Web dashboard — trends and replay |
| --- | --- |
| ![Vigil web dashboard — real-time monitor](docs/assets/screenshots/web-realtime-dark.png) | ![Vigil web dashboard — trends and replay](docs/assets/screenshots/web-trends-dark.png) |

<sub>Screenshots use synthetic demo data (host `demo-server`, example processes).</sub>

## Features

### Desktop — local computer

- **Overview.** At-a-glance health cards for memory, disks, startup items and recent cleanups, with a single "one-click tune" action.
- **Cleanup.** Reclaimable space breakdown (temporary files, browser caches, update caches, recycle bin and more), memory working-set trim, optional periodic auto-clean, and explicit confirmation before anything is removed.
- **System tweaks.** A curated list of reversible optimizations per platform (Windows registry/visual effects, macOS defaults, Linux desktop tweaks) that can be toggled back individually.
- **Processes and startup.** Sortable process list with CPU/memory usage and end-process confirmation; enable or disable startup entries without editing system files by hand.
- **Diagnostics.** Environment report covering OS, hardware, permissions and tool availability to paste into an issue.

### Desktop — server fleet

- **Overview and real-time monitor.** Memory ring gauge, CPU/memory/disk/network charts, per-core CPU bars, top processes by CPU, memory or I/O, and live alerts.
- **Trends and replay.** Minute-level history, automatic snapshots on high load and a replay view for any recorded point in time.
- **Application usage.** Foreground application timeline with hourly and daily breakdowns.
- **Diagnostics.** Crash/hang summary and a timeline of boots, sleep/wake, updates and Vigil actions.
- **Fleet bar.** When a fleet page is active, the top bar shows the host selector, auto-guard toggle and connection state. The desktop client can start its bundled local server on demand.

### Server and web dashboard

- **Bundled FastAPI service** with SQLite (WAL) storage, background sampling engine, retention policies and optional CPU-gated automatic cleanup.
- **Web dashboard** with dark and light themes, a lock screen protected by an administrator password (no default password), live SSE updates and the same real-time / trends / apps / diagnostics views as the desktop app.
- **Remote Linux hosts over SSH.** A self-contained read-only probe collects whole-machine and per-core CPU, memory/swap/cache, root filesystem, network, disk I/O, processes and listening ports in one round trip. Hosts and credentials are described in an env file that is never returned by the API.
- **Remote agent ingest** (`POST /api/agent/ingest`) for pushing samples from lightweight agents on other machines, optionally protected by a shared token.

## Platforms

| Component | Windows | macOS | Linux |
| --- | --- | --- | --- |
| Desktop app (NSGo) | x64 | Apple silicon | x64 |
| Local computer features | Yes | Yes | Yes (UOS / Kylin / generic) |
| Server monitoring and web dashboard | Yes | Partial | Partial |

The server's deep Windows counters (commit charge, handles, per-process I/O, foreground app tracking, event log diagnostics) use Windows APIs through `psutil`/`ctypes`. On Linux and macOS the server runs with the portable subset of collectors; remote Linux monitoring over SSH works from any server host with `paramiko` installed.

## Safety and privacy

- **Local-first data.** Settings, samples, snapshots and logs stay in `$VIGIL_HOME` (default `~/.vigil`). Nothing is uploaded.
- **No default password.** The web lock is disabled until an administrator password is configured in Settings or `VIGIL_ADMIN_PASSWORD` is set. Passwords are stored locally and never returned by the API.
- **Read-only remote probes.** SSH collection only runs a fixed read-only POSIX probe. Remote hosts cannot be cleaned, tuned or terminated from Vigil.
- **Confirm before acting.** Memory trims, cleanup runs and ending a process always ask for confirmation. Cleanup never touches protected system processes or user documents.
- **Credentials stay out of git.** `remote.env`, `settings.json`, databases and logs are ignored by git and excluded from release artifacts.

## Install and run

### Desktop app

Prebuilt packages are published on [Releases](https://github.com/SmallRob/nsgo-vigil/releases). To build from source you need Go 1.27.5 (the repository is a Go workspace; NSGo v0.8.0 is pinned as a Go tool in `apps/vigil/go.mod`):

```bash
go test ./apps/vigil/...
cd apps/vigil
go tool nsgo build -target windows_x64     # windows_x64 | macos_arm64 | linux_x64
```

The output is written to `apps/vigil/dist/Vigil-<version>-<target>/`.

On first launch the desktop app looks for `apps/server/main.py` next to the repository (or a `server/` folder beside the executable). If the server is not running, the Fleet pages offer to start it with the Python environment found in the server folder.

Useful environment variables for development:

| Variable | Purpose |
| --- | --- |
| `VIGIL_PAGE` | Initial page, e.g. `local:overview`, `fleet:overview` |
| `VIGIL_CONFIG_DIR` | Desktop config/log directory (default `%APPDATA%\Vigil` on Windows) |
| `VIGIL_SERVER_DIR` | Explicit path to `apps/server` |
| `VIGIL_API_URL` | Connect the desktop Fleet pages to an already running server |
| `VIGIL_NO_LAUNCH` | Do not auto-start the bundled server (tests) |

### Server and web dashboard

Requirements: Python 3.10+.

```bash
cd apps/server
python -m venv .venv
# Windows: .venv\Scripts\activate    macOS/Linux: source .venv/bin/activate
pip install -r requirements.txt
python main.py --host 127.0.0.1 --port 8752
```

Open <http://127.0.0.1:8752/>. To allow access from other machines on your network, bind with `--host 0.0.0.0` (or set `server_host` in Settings) and configure an administrator password first.

| Variable | Default | Purpose |
| --- | --- | --- |
| `VIGIL_HOME` | `~/.vigil` | Data directory (`data/vigil.db`, `data/settings.json`, `data/remote.env`, `logs/`) |
| `VIGIL_ADMIN_PASSWORD` | unset | Administrator password for the web lock (overrides the value saved in Settings) |
| `VIGIL_REMOTE_ENV` | `$VIGIL_HOME/data/remote.env` | SSH host registry file |

### Remote Linux hosts (optional)

Add hosts to `$VIGIL_HOME/data/remote.env`:

```dotenv
REMOTE_WEB1_NAME=web-01
REMOTE_WEB1_HOST=192.0.2.10
REMOTE_WEB1_USER=ops
REMOTE_WEB1_PASSWORD=change-me
REMOTE_WEB1_PORT=22
REMOTE_WEB1_GROUP=prod
REMOTE_WEB1_ENABLED=true
```

Fields: `NAME`, `HOST`, `USER`, `PASSWORD`, `PORT`, `GROUP`, `NOTE`, `ENABLED`, `TIMEOUT`. A missing `PASSWORD` falls back to the process environment under the same key. `paramiko` is required for SSH collection; without it, the host list is still visible and collection reports a clear error. Hosts can be enabled or disabled in Vigil without editing the file.

## Development

```bash
# Desktop (from repository root, Go 1.27.5 + NSGo v0.8.0)
gofmt -l apps/vigil
go vet ./apps/vigil/...
go test ./apps/vigil/...

# Server unit tests (no server or network needed)
cd apps/server
python -m unittest discover -s tests -p "test_*.py" -v
python tests/dom_ids_check.py

# End-to-end smoke test against a running server
VIGIL_HOME=/tmp/vigil-dev python main.py --port 8752 &
python tests/smoke.py --base http://127.0.0.1:8752
```

See [ARCHITECTURE.md](ARCHITECTURE.md) for module boundaries, data flow and security design, [CONTRIBUTING.md](CONTRIBUTING.md) for the contribution workflow, and [AGENTS.md](AGENTS.md) for a compact map for coding agents.

## Repository layout

```
apps/
  vigil/                 NSGo desktop app (Go 1.27.5, NSGo v0.8.0, nsgo-ui)
    internal/local/      Local computer features (overview, clean, tweaks, processes, startup, diagnostics)
    internal/fleet/      Server monitoring client (overview, realtime, trends, apps, diagnostics, settings)
    internal/platform/   Cross-platform capability layer (Windows / macOS / Linux)
  server/                FastAPI service and bundled web dashboard
    app/                 Config, storage, engine, collectors, remote SSH monitor, access control
    web/                 Static dashboard (vanilla JS + ECharts vendor bundle)
    tests/               Unit tests, DOM id check, smoke test
docs/                    Architecture notes, translations, assets
scripts/                 Maintainer scripts (icon generation)
.github/                 CI, release workflow, issue and PR templates
```

## Contributing

Issues and pull requests are welcome. Please read [CONTRIBUTING.md](CONTRIBUTING.md) and [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md) first. For security reports, follow [SECURITY.md](SECURITY.md) instead of opening a public issue.

## Credits

Vigil is built on [NSGo](https://github.com/nsgo-dev/nsgo) and `nsgo-ui`. The web dashboard bundles [Apache ECharts](https://echarts.apache.org/). Go module and vendor notices are collected in [THIRD_PARTY_NOTICES.txt](THIRD_PARTY_NOTICES.txt).

## License

[MIT](LICENSE) © 2027 Vigil contributors
