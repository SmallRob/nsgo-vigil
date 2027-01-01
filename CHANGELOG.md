# Changelog

All notable changes to Vigil are documented in this file. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and the project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

### Fixed

- Web dashboard overview trend chart now converts API timestamps from seconds to milliseconds, so the time axis and curve align with actual sample time; bumped the dashboard asset cache-busting query.

### Documentation

- Added screenshot tables (desktop server overview and web dashboard overview, real-time monitor and trends/replay) to the English and Chinese READMEs using synthetic demo data.


## [0.1.0] - 2027-01-01

First public release under the `nsgo-dev` umbrella.

### Added

- Unified NSGo desktop app that combines local computer maintenance and server fleet monitoring behind one shell.
  - Local pages: overview, cleanup, tweaks, processes, startup items and environment diagnostics for Windows, macOS and Linux desktops (including UOS and Kylin).
  - Server pages: overview, real-time monitor, trends/replay, per-application usage and system diagnostics, with a dynamic fleet top bar (host selector, auto-guard toggle, connection state).
  - Single sidebar, tray icon, keyboard shortcuts, dark/light theme and settings dialog shared by both sections.
- FastAPI server (`apps/server`) with SQLite (WAL) storage, background engine, retention cleanup and CPU-gated auto guard.
- Web dashboard with dark/light themes, SSE live updates, lock screen protected by an administrator password (no default password) and real-time / trends / apps / diagnostics views.
- Self-contained remote Linux monitoring over SSH: `app/ssh_hosts.py` (env registry, credential redaction, paramiko transport) and `app/remote_monitor.py` (read-only POSIX probe parser and scheduler).
- Desktop app starts the bundled server on demand and accepts `VIGIL_API_URL` for an existing server.
- Open-source repository scaffolding: English and Chinese README, architecture notes, contribution/security policies, CI workflow, release workflow, issue and PR templates, changelog fragments and third-party notices.

### Security

- Removed built-in default administrator password; locking requires a configured password or `VIGIL_ADMIN_PASSWORD`.
- Remote host credentials never leave the server process; API responses expose only redacted host metadata.
- No telemetry and no external network requests from the web dashboard (ECharts is vendored locally).
