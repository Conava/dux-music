BINARY_NAME=dplayer
# the dev build has no embedded UI; its own name keeps `make install` from ever picking it up
DEV_NAME=dplayer-dev
SOURCE_DIR=cmd/dplayer
BUILD_DIR=bin
SHELL_SRC=../quickshell
EMBED_DIR=internal/shellembed/dist

GO=go
GOLANGCI_LINT=github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.14.0

BASE_VERSION=$(or $(shell git describe --tags --abbrev=0 2>/dev/null | sed 's/^v//'),0.1.0-beta1)
COMMIT_COUNT=$(shell git rev-list --count HEAD 2>/dev/null || echo "0")
COMMIT_HASH=$(shell git rev-parse --short=8 HEAD 2>/dev/null || echo "unknown")
VERSION?=$(BASE_VERSION)+git$(COMMIT_COUNT).$(COMMIT_HASH)
BUILD_TIME?=$(shell date -u '+%Y-%m-%d_%H:%M:%S')
COMMIT?=$(COMMIT_HASH)

BUILD_LDFLAGS=-ldflags='-s -w -X main.Version=$(VERSION) -X main.BuildTime=$(BUILD_TIME) -X main.Commit=$(COMMIT)'

.PHONY: all build dev qtbase clean-qtbase sync-shell clean test test-race test-stress cover fmt vet lint deps help

all: build

# QTBASE=1 builds the quickshell runtime from the dux-qt-base submodule and embeds it in dplayer as libdux-qt-base.so.0,
# which `dplayer qs` dlopens. With QTBASE=0, `dplayer qs` dlopens an installed libdux-qt-base.so.0 (next to dplayer
# or in the system library dirs, e.g. a dux-qt-base package). The root Makefile picks the default.
QTBASE ?= 0
QTBASE_SRC ?= ../dux-qt-base
QTBASE_BUILD ?= build/dux-qt-base
QTBASE_LIB = $(QTBASE_BUILD)/src/libdux-qt-base.so.0
QTBASE_EMBED_DIR = internal/qtbaseembed/lib
# The crash handler needs cpptrace, so it is built only where cpptrace is installed.
QTBASE_CRASH ?= $(if $(wildcard /usr/lib*/cmake/cpptrace /usr/lib/*/cmake/cpptrace /usr/local/lib*/cmake/cpptrace),ON,OFF)
ifeq ($(QTBASE),0)
QTBASE_DEP =
QTBASE_TAG =
else
QTBASE_DEP = qtbase
QTBASE_TAG = withqtbase
endif

qtbase:
	@for tool in cmake ninja strip; do command -v $$tool >/dev/null || { echo "QTBASE=1 needs CMake, Ninja and binutils; see Requirements in the README"; exit 1; }; done
	@test -f $(QTBASE_SRC)/CMakeLists.txt || { echo "dux-qt-base missing: run git submodule update --init"; exit 1; }
	@cmake -S $(QTBASE_SRC) -B $(QTBASE_BUILD) -GNinja -DCMAKE_BUILD_TYPE=Release -DCRASH_HANDLER=$(QTBASE_CRASH) \
		-DDISTRIBUTOR=$(BINARY_NAME)-source -DGIT_REVISION=$$(git -C $(QTBASE_SRC) rev-parse --short=8 HEAD 2>/dev/null || echo unknown)
	cmake --build $(QTBASE_BUILD)
	@mkdir -p $(QTBASE_EMBED_DIR)
	@strip --strip-unneeded -o $(QTBASE_EMBED_DIR)/libdux-qt-base.so.0 $(QTBASE_LIB)
	@sha256sum $(QTBASE_EMBED_DIR)/libdux-qt-base.so.0 | cut -c1-16 > $(QTBASE_EMBED_DIR)/.dankrev

clean-qtbase:
	@rm -rf $(QTBASE_BUILD)

# tar -h dereferences the DCommon submodule symlink (go:embed rejects
# symlinks); .qmlls.ini is a symlink into the quickshell runtime VFS.
sync-shell:
	@test -f $(SHELL_SRC)/DCommon/Widgets/DIcon.qml || { echo "DCommon missing: run git submodule update --init"; exit 1; }
	@rm -rf $(EMBED_DIR)
	@mkdir -p $(EMBED_DIR)
	@tar -C $(SHELL_SRC) --exclude=.qmlls.ini -chf - . | tar -C $(EMBED_DIR) -xf -
	@rm -rf $(EMBED_DIR)/scripts $(EMBED_DIR)/tests $(EMBED_DIR)/.claude

# Release build: the UI tree is embedded. `dev` builds without it; run the
# UI from the source tree with `dplayer show -c ../quickshell`.
build: sync-shell $(QTBASE_DEP)
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 $(GO) build -tags 'withshell $(QTBASE_TAG)' $(BUILD_LDFLAGS) -o $(BUILD_DIR)/$(BINARY_NAME) ./$(SOURCE_DIR)
	@echo $(QTBASE) > $(BUILD_DIR)/.qtbase
	@echo "Build complete: $(BUILD_DIR)/$(BINARY_NAME)"

dev: $(QTBASE_DEP)
	@mkdir -p $(BUILD_DIR)
	CGO_ENABLED=0 $(GO) build -tags '$(QTBASE_TAG)' -o $(BUILD_DIR)/$(DEV_NAME) ./$(SOURCE_DIR)

clean:
	@rm -rf $(BUILD_DIR) $(EMBED_DIR) $(QTBASE_EMBED_DIR)

# A new test order every run; a failure prints the -test.shuffle seed that repeats it.
TEST=GIT_CONFIG_GLOBAL=/dev/null $(GO) test -shuffle=on
COUNT?=20

test:
	CGO_ENABLED=0 $(TEST) ./...

# The race detector needs cgo and a C compiler, for the tests only: builds stay CGO_ENABLED=0.
test-race:
	@command -v $$($(GO) env CC) >/dev/null || { echo "make test-race needs a C compiler (gcc) for the race detector"; exit 1; }
	CGO_ENABLED=1 $(TEST) -race ./...

# COUNT rounds, each in a new order, to bring out a test that fails only sometimes.
test-stress:
	@for i in $$(seq $(COUNT)); do echo "round $$i of $(COUNT)"; CGO_ENABLED=0 $(TEST) ./... || exit 1; done

cover:
	CGO_ENABLED=0 GIT_CONFIG_GLOBAL=/dev/null $(GO) test -coverprofile=coverage.out ./...
	$(GO) tool cover -func=coverage.out

fmt:
	gofmt -s -w cmd internal

vet:
	CGO_ENABLED=0 $(GO) vet ./...

lint: vet
	@out="$$(gofmt -s -l cmd internal)"; [ -z "$$out" ] || { echo "not gofmt -s clean (run make fmt):"; echo "$$out"; exit 1; }
	@$(GO) mod tidy -diff || { echo "go.mod/go.sum not tidy (run make deps)"; exit 1; }
	CGO_ENABLED=0 $(GO) run $(GOLANGCI_LINT) run

deps:
	$(GO) mod tidy
	$(GO) mod download

help:
	@echo "Targets: build dev qtbase clean-qtbase sync-shell clean test test-race test-stress cover fmt vet lint deps"
	@echo "QTBASE=1 embeds the dux-qt-base runtime from the submodule; QTBASE=0 needs an installed dux-qt-base"
