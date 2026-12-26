# go-xslt desktop GUI — convenience build targets (no external `task` runner
# required). This is a separate Go module (github.com/tim-riep/go-xslt/desktop)
# that consumes the engine library from the repo root via a replace directive.
#
# The Wails-generated Taskfile.yml still works if you install go-task, but these
# targets cover the common flows with plain make + the wails3 CLI.

APP      := go-xslt
BIN      := build/bin
GOBIN    := $(shell go env GOPATH)/bin
WAILS    := $(GOBIN)/wails3
# wails3's own scaffolded Taskfile (build/{windows,darwin,linux}/Taskfile.yml)
# shells out to a bare `wails3` in a few places (e.g. detecting a C compiler
# before routing macOS/Linux builds native-vs-Docker) — that only resolves if
# GOBIN is on PATH, which it often isn't in a plain `make` invocation, so every
# `$(WAILS) task ...` call below runs with it prepended.
TASKPATH := PATH="$(GOBIN):$$PATH"
GO_FILES := $(shell find . -name '*.go' -not -path './frontend/*')

# The version shown in the macOS "About go-xslt" panel (CFBundleShortVersionString),
# taken from the git tag (v0.1.5 -> 0.1.5; between tags 0.1.5-3-gabc1234). CI passes
# VERSION explicitly. CFBundleVersion wants a plain dotted number, so it gets the
# numeric prefix; the panel shows "Version X (Y)" only when the two differ.
VERSION        ?= $(shell git describe --tags --always --dirty 2>/dev/null | sed 's/^v//')
BUNDLE_VERSION := $(or $(shell printf '%s' '$(VERSION)' | grep -oE '^[0-9]+(\.[0-9]+)*'),0.0.0)

# stamp-version: write the version into the binary (version_stamp.go, gitignored;
# see version.go). Every build target depends on it, so a release build reports
# its own version to the in-app update check.
.PHONY: stamp-version
stamp-version:
	printf 'package main\n\nfunc init() { appVersion = "%s" }\n' '$(VERSION)' > version_stamp.go

# stamp-mac,<bundle>: write the version into a built .app and re-sign it ad hoc
# (changing Info.plist invalidates the signature; CI signs with Developer ID after).
define stamp-mac
	plutil -replace CFBundleShortVersionString -string '$(VERSION)' $(1)/Contents/Info.plist
	plutil -replace CFBundleVersion -string '$(BUNDLE_VERSION)' $(1)/Contents/Info.plist
	codesign --force --deep --sign - $(1)
endef

.PHONY: all dev bindings frontend build \
	build-mac build-mac-arm64 build-mac-amd64 \
	build-win build-win-amd64 build-win-arm64 \
	build-linux setup-docker \
	build-all clean test tidy

all: build-all

## dev: run the app with live frontend reload (needs go-task: `go install ...`/brew)
dev:
	rm -f version_stamp.go
	$(WAILS) dev

## bindings: regenerate TypeScript bindings from Go services (-ts for real
## .ts output, -i for interfaces instead of classes — frontend/src/lib/api.ts
## re-exports these generated types directly rather than hand-mirroring them)
bindings:
	$(WAILS) generate bindings -ts -i

## frontend: install deps (first run) and build the production bundle into frontend/dist
frontend:
	cd frontend && npm install && npm run build

## build: native build for the host OS (embeds frontend/dist)
build: frontend stamp-version
	mkdir -p $(BIN)
	go build -o $(BIN)/$(APP) .

## build-mac-arm64: macOS build for Apple Silicon. Native CGo (webkit) via the
## wails3 task pipeline (icon/bindings generation included) — cross-compiles
## cleanly from an Intel Mac too, since Xcode's clang targets both Apple archs.
## Uses `darwin:package`, not `darwin:build` — the latter alone only emits a
## bare Mach-O executable (no Info.plist/icon/bundle structure), which
## Finder can't launch and Gatekeeper won't run via double-click; `package`
## wraps it into a real, ad-hoc-signed `.app` (see build/darwin/Taskfile.yml
## create:app:bundle + codesign:adhoc). `package`'s own output path isn't
## configurable — it always writes to plain `bin/` (wails3's own default,
## same mismatch build-win-* below already works around), not $(BIN) — so
## the resulting bin/go-xslt.app is moved into $(BIN) and renamed after.
build-mac-arm64: stamp-version
	mkdir -p $(BIN)
	$(TASKPATH) $(WAILS) task darwin:package ARCH=arm64
	rm -rf $(BIN)/$(APP)-darwin-arm64.app
	mv bin/$(APP).app $(BIN)/$(APP)-darwin-arm64.app
	rm -f bin/$(APP)
	$(call stamp-mac,$(BIN)/$(APP)-darwin-arm64.app)

## build-mac-amd64: macOS build for Intel. Same pipeline, cross-compiles
## cleanly from an Apple Silicon Mac too.
build-mac-amd64: stamp-version
	mkdir -p $(BIN)
	$(TASKPATH) $(WAILS) task darwin:package ARCH=amd64
	rm -rf $(BIN)/$(APP)-darwin-amd64.app
	mv bin/$(APP).app $(BIN)/$(APP)-darwin-amd64.app
	rm -f bin/$(APP)
	$(call stamp-mac,$(BIN)/$(APP)-darwin-amd64.app)

## build-mac: both macOS architectures (Apple Silicon + Intel)
build-mac: build-mac-arm64 build-mac-amd64

# The bindings generator type-checks the app for the platform it is told, by
# default the host: on Linux without GTK it warned about Wails' own Linux files,
# which GitHub showed as errors of a build that had succeeded.
WINENV := GOOS=windows CGO_ENABLED=0

## build-win-amd64: Windows x64 (pure Go, no CGo, CGO_ENABLED=0 -H=windowsgui)
build-win-amd64: stamp-version
	mkdir -p $(BIN)
	$(WINENV) $(TASKPATH) $(WAILS) task windows:build ARCH=amd64
	mv bin/$(APP).exe $(BIN)/$(APP)-windows-amd64.exe

## build-win-arm64: Windows ARM64 (pure Go, no CGo, CGO_ENABLED=0 -H=windowsgui)
build-win-arm64: stamp-version
	mkdir -p $(BIN)
	$(WINENV) $(TASKPATH) $(WAILS) task windows:build ARCH=arm64
	mv bin/$(APP).exe $(BIN)/$(APP)-windows-arm64.exe

## build-win: both Windows architectures (x64 + ARM64)
build-win: build-win-amd64 build-win-arm64

## setup-docker: one-time (~800MB download) — builds the wails-cross image
## build-linux needs. Requires Docker Desktop (or another docker daemon).
setup-docker:
	$(WAILS) task setup:docker

## build-linux: Linux x64 via Docker cross-compile. Unlike Windows, Linux needs
## real CGo (webkitgtk) — there's no pure-Go GUI backend for it — and there's
## no macOS-hosted C toolchain that can link against Linux's GTK/WebKitGTK, so
## this always goes through Docker (run `make setup-docker` once first).
build-linux: stamp-version
	mkdir -p $(BIN)
	$(TASKPATH) $(WAILS) task linux:build ARCH=amd64 OUTPUT=$(BIN)/$(APP)-linux-amd64

## build-all: every target platform — Windows x64 + ARM64, macOS Apple Silicon
## + Intel, Linux x64 — into $(BIN), each arch-suffixed.
build-all: build-win-amd64 build-win-arm64 build-mac-arm64 build-mac-amd64 build-linux

## test: run the desktop module's unit tests (internal/project). The engine +
## conformance tests live in the root library module — run `make test` there.
test:
	go test ./...

tidy:
	go mod tidy

clean:
	rm -rf $(BIN) bin frontend/dist
