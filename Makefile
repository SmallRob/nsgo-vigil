.PHONY: test vet fmt build server-test server-smoke check

# NSGo target of this machine (windows_x64, macos_arm64, linux_x64, ...).
TARGET ?= $(subst darwin,macos,$(shell go env GOOS))_$(subst amd64,x64,$(shell go env GOARCH))

# Repository root is a Go workspace, so targets name the app folder explicitly.
test:
	go test ./apps/vigil/...

vet:
	go vet ./apps/vigil/...

fmt:
	gofmt -w apps/vigil

build:
	cd apps/vigil && go tool nsgo build -target $(TARGET)

server-test:
	cd apps/server && python -m unittest discover -s tests -p "test_*.py" -v && python tests/dom_ids_check.py

# Run against an already running server; set VIGIL_BASE or pass BASE=<url>.
BASE ?= http://127.0.0.1:8752
server-smoke:
	cd apps/server && python tests/smoke.py --base $(BASE)

check: fmt vet test server-test
