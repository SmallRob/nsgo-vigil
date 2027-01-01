# Contributing to Vigil

Thanks for taking the time to improve Vigil. Issues and pull requests are welcome.

## Before you start

- For bugs, open an issue with the platform, Vigil version and steps to reproduce. Use the bug report template.
- For security issues, do **not** open a public issue; follow [SECURITY.md](SECURITY.md).
- For larger features, open an issue to agree on the design before writing a lot of code.

## Development setup

Requirements:

- Go **1.27.5** (NSGo v0.8.0 is a Go tool dependency, so network access is needed the first time it builds).
- Python **3.10+** for the server and web dashboard.
- Node is only needed if you want to lint the inline JavaScript with `node --check`.

```bash
go test ./apps/vigil/...
cd apps/server
python -m venv .venv
source .venv/bin/activate       # Windows: .venv\Scripts\activate
pip install -r requirements.txt
python -m unittest discover -s tests -p "test_*.py" -v
python tests/dom_ids_check.py
```

## Coding guidelines

- **Go:** run `gofmt -w apps/vigil`, `go vet ./apps/vigil/...` and `go test ./apps/vigil/...` before pushing. Keep OS-specific code in files with the right suffix or build tag. Do not call live host APIs in tests unless the test skips by default behind an environment flag.
- **UI:** use `nsgo-ui` components and the colors defined in `theme.go`/`ui_kit.go`; keep pages usable at the minimum window size; avoid starting timers or polling loops outside the currently visible page.
- **Python:** keep `app/` self-contained, avoid new dependencies without updating `requirements.txt` and `ARCHITECTURE.md`, and keep routes read-only unless they are explicitly documented actions. Store data only under `$VIGIL_HOME`.
- **Web dashboard:** no CDN or external requests (the project ships its own vendor bundle); keep dark and light themes in sync; update `tests/dom_ids_check.py` expectations only when ids genuinely change.
- **Privacy:** never commit credentials, real host names, internal IPs, `remote.env`, settings files, databases or logs. Use documentation addresses such as `192.0.2.x` in examples and fixtures.

## Pull requests

1. Keep the change focused; one topic per PR.
2. Add a `changelog.d/<topic>.md` fragment when the change is user-visible (see `changelog.d/README.md`).
3. Make sure CI is green (desktop checks and server checks).
4. Fill in the pull request template, including how you tested the change and screenshots for UI changes.
5. By contributing you agree that your contribution is licensed under the repository's [MIT License](LICENSE).
