BINARY_NAME=dmusic
# the dev build has no embedded UI; its own name keeps `make install` from ever picking it up
DEV_NAME=dmusic-dev
SOURCE_DIR=cmd/dmusic
BUILD_DIR=bin
SHELL_SRC=../quickshell
EMBED_DIR=internal/shellembed/dist

GO=go
GOLANGCI_LINT=github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0
GOVULNCHECK=golang.org/x/vuln/cmd/govulncheck@v1.11.0

# A source tarball has no .git; scripts/source-tarball.sh writes its VERSION and COMMIT into this file.
-include ../version.mk
BASE_VERSION=$(or $(shell git describe --tags --match 'v[0-9]*' --abbrev=0 2>/dev/null | sed 's/^v//'),0.1.1)
COMMIT_COUNT=$(shell git rev-list --count HEAD 2>/dev/null || echo "0")
COMMIT_HASH=$(shell git rev-parse --short=8 HEAD 2>/dev/null || echo "unknown")
VERSION?=$(BASE_VERSION)+git$(COMMIT_COUNT).$(COMMIT_HASH)
BUILD_TIME?=$(shell date -u '+%Y-%m-%d_%H:%M:%S')
COMMIT?=$(COMMIT_HASH)

# Go links in its temp folder, which would otherwise be the RAM-backed /tmp.
ifneq ($(wildcard /var/tmp),)
export GOTMPDIR ?= /var/tmp
endif

# Builds in one worktree share sync-shell's tree, the embedded library and bin/, so they take turns.
FLOCK := $(if $(shell command -v flock 2>/dev/null),flock $(BUILD_DIR)/.lock)

BUILD_LDFLAGS=-ldflags='-s -w -X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME) -X main.Commit=$(COMMIT)'

.PHONY: all build _build dev _dev qtruntime clean-qtruntime sync-shell _sync-shell clean test test-race test-stress cover fmt vet lint vuln deps help

all: build

# QTRUNTIME=1 builds the quickshell runtime from the dux-qt-runtime submodule and embeds it in dmusic as libdux-qt-runtime.so.0,
# which `dmusic qs` dlopens. With QTRUNTIME=0, `dmusic qs` dlopens an installed libdux-qt-runtime.so.0 (next to dmusic
# or in the system library dirs, e.g. a dux-qt-runtime package). The root Makefile picks the default.
QTRUNTIME ?= 0
QTRUNTIME_SRC ?= ../dux-qt-runtime
QTRUNTIME_BUILD ?= build/dux-qt-runtime
QTRUNTIME_LIB = $(QTRUNTIME_BUILD)/src/libdux-qt-runtime.so.0
QTRUNTIME_EMBED_DIR = internal/qtruntimeembed/lib
# The crash handler needs cpptrace, so it is built only where cpptrace is installed.
QTRUNTIME_CRASH ?= $(if $(wildcard /usr/lib*/cmake/cpptrace /usr/lib/*/cmake/cpptrace /usr/local/lib*/cmake/cpptrace),ON,OFF)
ifeq ($(QTRUNTIME),0)
QTRUNTIME_DEP =
QTRUNTIME_TAG =
else
QTRUNTIME_DEP = qtruntime
QTRUNTIME_TAG = withqtruntime
endif

qtruntime:
	@for tool in cmake ninja strip; do command -v $$tool >/dev/null || { echo "QTRUNTIME=1 needs CMake, Ninja and binutils; see Requirements in the README"; exit 1; }; done
	@test -f $(QTRUNTIME_SRC)/CMakeLists.txt || { echo "dux-qt-runtime missing: run git submodule update --init"; exit 1; }
	@cmake -S $(QTRUNTIME_SRC) -B $(QTRUNTIME_BUILD) -GNinja -DCMAKE_BUILD_TYPE=Release -DCRASH_HANDLER=$(QTRUNTIME_CRASH) \
		-DDISTRIBUTOR=$(BINARY_NAME)-source -DGIT_REVISION=$$(git -C $(QTRUNTIME_SRC) rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
	cmake --build $(QTRUNTIME_BUILD)
	@mkdir -p $(QTRUNTIME_EMBED_DIR)
	@strip --strip-unneeded -o $(QTRUNTIME_EMBED_DIR)/libdux-qt-runtime.so.0 $(QTRUNTIME_LIB)
	@sha256sum $(QTRUNTIME_EMBED_DIR)/libdux-qt-runtime.so.0 | cut -c1-16 > $(QTRUNTIME_EMBED_DIR)/.dankrev

clean-qtruntime:
	@rm -rf $(QTRUNTIME_BUILD)

# tar -h dereferences the DCommon submodule symlink (go:embed rejects
# symlinks); .qmlls.ini is a symlink into the quickshell runtime VFS.
sync-shell:
	@mkdir -p $(BUILD_DIR)
	@$(FLOCK) $(MAKE) --no-print-directory _sync-shell

_sync-shell:
	@test -f $(SHELL_SRC)/DCommon/Widgets/DIcon.qml || { echo "DCommon missing: run git submodule update --init"; exit 1; }
	@rm -rf $(EMBED_DIR)
	@mkdir -p $(EMBED_DIR)
	@tar -C $(SHELL_SRC) --exclude=.qmlls.ini -chf - . | tar -C $(EMBED_DIR) -xf -
	@rm -rf $(EMBED_DIR)/scripts $(EMBED_DIR)/tests $(EMBED_DIR)/.claude

# Release build: the UI tree is embedded. `dev` builds without it; run the
# UI from the source tree with `dmusic show -c ../quickshell`.
build:
	@mkdir -p $(BUILD_DIR)
	@$(FLOCK) $(MAKE) --no-print-directory _build

_build: _sync-shell $(QTRUNTIME_DEP)
	CGO_ENABLED=0 $(GO) build -tags 'withshell $(QTRUNTIME_TAG)' $(BUILD_LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./$(SOURCE_DIR)
	@echo $(QTRUNTIME) > $(BUILD_DIR)/.qtruntime
	@echo "Build complete: $(BUILD_DIR)/$(BINARY_NAME)"

dev:
	@mkdir -p $(BUILD_DIR)
	@$(FLOCK) $(MAKE) --no-print-directory _dev

_dev: $(QTRUNTIME_DEP)
	CGO_ENABLED=0 $(GO) build -tags '$(QTRUNTIME_TAG)' -o $(BUILD_DIR)/$(DEV_NAME) ./$(SOURCE_DIR)

clean:
	@rm -rf $(BUILD_DIR) $(EMBED_DIR) $(QTRUNTIME_EMBED_DIR)

# No -shuffle by default: it turns off Go's test result cache. TESTFLAGS adds flags,
# as in `make test TESTFLAGS=-shuffle=on`.
TEST=GIT_CONFIG_GLOBAL=/dev/null $(GO) test -timeout 20m $(TESTFLAGS)
COUNT?=20

test:
	CGO_ENABLED=0 $(TEST) ./...

# SQLite is C translated to Go. Watching its every memory access doubles the time of
# the race tests and finds nothing of ours, so it is compiled without.
UNRACED=$(foreach p,modernc.org/sqlite/lib modernc.org/libc/... modernc.org/memory,-gcflags=$(p)=-race=false)

# The race detector needs cgo and a C compiler, for the tests only: builds stay CGO_ENABLED=0.
test-race:
	@command -v $$($(GO) env CC) >/dev/null || { echo "make test-race needs a C compiler (gcc) for the race detector"; exit 1; }
	CGO_ENABLED=1 $(TEST) -race $(UNRACED) ./...

# COUNT rounds, each in a new order, to bring out a test that fails only sometimes.
# A failure prints the -test.shuffle seed that repeats it.
test-stress:
	@for i in $$(seq $(COUNT)); do echo "round $$i of $(COUNT)"; CGO_ENABLED=0 $(TEST) -shuffle=on ./... || exit 1; done

cover:
	CGO_ENABLED=0 GIT_CONFIG_GLOBAL=/dev/null $(GO) test -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out

fmt:
	gofmt -s -w cmd internal

vet:
	CGO_ENABLED=0 $(GO) vet ./...

lint: vet
	@out="$$(gofmt -s -l cmd internal)"; [ -z "$$out" ] || { echo "not gofmt -s clean (run make fmt):"; echo "$$out"; exit 1; }
	@$(GO) mod tidy -diff || { echo "go.mod/go.sum not tidy (run go mod tidy in core)"; exit 1; }
	CGO_ENABLED=0 $(GO) run $(GOLANGCI_LINT) run --allow-parallel-runners

# Fails only for a vulnerability the code calls, not for one in a package or module it merely holds.
vuln:
	CGO_ENABLED=0 $(GO) run $(GOVULNCHECK) ./...

deps:
	$(GO) mod tidy
	$(GO) mod download

help:
	@echo "Targets: build dev qtruntime clean-qtruntime sync-shell clean test test-race test-stress cover fmt vet lint vuln deps"
	@echo "QTRUNTIME=1 embeds the dux-qt-runtime library from the submodule; QTRUNTIME=0 needs an installed dux-qt-runtime"
