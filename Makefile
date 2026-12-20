# Root Makefile for Dux Music. The Go core builds in core/.

BINARY_NAME=dmusic
DEV_BINARY=dmusic-dev
APP_ID=io.github.conava.DuxMusic
ICON_ID=dev.duxlabs.music
CORE_DIR=core
BUILD_DIR=$(CORE_DIR)/bin
SHELL_DIR=quickshell
ASSETS_DIR=assets
QMLFORMAT ?= /usr/lib/qt6/bin/qmlformat
# find doesn't follow the DCommon symlink, so the submodule is left out
QML_FILES = $(shell find $(SHELL_DIR) -name '*.qml')

PREFIX ?= /usr/local
DESTDIR ?=
BIN_DIR=$(PREFIX)/bin
DATA_DIR=$(PREFIX)/share
LICENSE_DIR ?= $(DATA_DIR)/licenses/dux-music

# Embed the dux-qt-runtime library when none is installed, so a plain `make` always starts.
# QTRUNTIME=0 or QTRUNTIME=1 forces either way.
LDCONFIG ?= /sbin/ldconfig
# libdux-qt-base is the library's old name, still in older packages; dmusic loads either.
RUNTIME_INSTALLED = $(LDCONFIG) -p 2>/dev/null | grep -qE 'libdux-qt-(runtime|base)\.so\.0'
QTRUNTIME ?= $(if $(shell $(RUNTIME_INSTALLED) && echo yes),0,1)
export QTRUNTIME

.PHONY: all build dev run run-builtin run-default run-setup headless headless-all headless-affected deps clean check test test-go test-qml test-race test-stress lint lint-go lint-qml lint-qml-format lint-settings-index fmt vet install uninstall quit \
	dist update-common update-qtruntime clean-qtruntime i18n-extract settings-index help

all: build

build:
	@$(MAKE) -C $(CORE_DIR) build

dev:
	@$(MAKE) -C $(CORE_DIR) dev

# Opens the window from the source tree, so QML edits hot-reload. A daemon left over from an older build is
# stopped first, or the new window would attach to the old code.
run: deps settings-index dev quit
	$(BUILD_DIR)/$(DEV_BINARY) show -c $(CURDIR)/$(SHELL_DIR)

# Like run, with a first start's settings and the real libraries; the real config is left alone. scripts/run-default.sh explains it.
run-default: deps settings-index dev quit
	@scripts/run-default.sh $(BUILD_DIR)/$(DEV_BINARY) $(CURDIR)/$(SHELL_DIR) $(CURDIR)/$(BUILD_DIR)/default-home

# Like run-default, without the libraries: the window opens the first-run setup. A server or YouTube Music added there stores its secret in the real keyring.
run-setup: deps settings-index dev quit
	@scripts/run-default.sh --no-libraries $(BUILD_DIR)/$(DEV_BINARY) $(CURDIR)/$(SHELL_DIR) $(CURDIR)/$(BUILD_DIR)/default-home

# Like run, with the built-in player playing even though mpv is installed.
run-builtin: deps dev quit
	DMUSIC_BACKEND=builtin $(BUILD_DIR)/$(DEV_BINARY) show -c $(CURDIR)/$(SHELL_DIR)

# The real app in a nested Hyprland, invisible on the desktop: scripts/headless/run.sh explains it. SCENARIO= picks one.
headless: deps dev
	@scripts/headless/run.sh $(SCENARIO)

# Every scenario, JOBS= at a time (default 4); a table of results at the end.
headless-all: deps dev
	@scripts/headless/sweep.sh all

# Only the scenarios that cover the files changed since BASE= (default: merge-base with origin/master).
headless-affected: deps dev
	@scripts/headless/sweep.sh affected $(BASE)

# What run needs; install only warns about the runtime part, since a staged or packaged install runs elsewhere.
# QTRUNTIME_BUILT is the value the last `make build` used, which can differ from today's default.
QTRUNTIME_BUILT = $$(cat $(BUILD_DIR)/.qtruntime 2>/dev/null || echo "$(QTRUNTIME)")
HAS_RUNTIME = { test "$(QTRUNTIME)" != 0 || $(RUNTIME_INSTALLED); }
HAS_RUNTIME_BUILT = { test "$(QTRUNTIME_BUILT)" != 0 || $(RUNTIME_INSTALLED); }
RUNTIME_MISSING = dux-qt-runtime (libdux-qt-runtime.so.0) not found and QTRUNTIME=0 skips embedding it; see Requirements in the README
deps:
	@command -v go >/dev/null || { echo "go not found; see Requirements in the README"; exit 1; }
	@$(HAS_RUNTIME) || { echo "$(RUNTIME_MISSING)"; exit 1; }
	@test -f $(SHELL_DIR)/DCommon/Widgets/DIcon.qml || { echo "dux-qml-common is missing: run git submodule update --init"; exit 1; }

# Stops the running player: daemon, window, mpv and its PipeWire children.
quit:
	@{ $(BUILD_DIR)/$(DEV_BINARY) quit || dmusic quit; } 2>/dev/null || true

clean: clean-qtruntime
	@$(MAKE) -C $(CORE_DIR) clean

clean-qtruntime:
	@$(MAKE) -C $(CORE_DIR) clean-qtruntime

# What CI runs.
check: lint test test-race build

test: test-go test-qml

test-go:
	@$(MAKE) -C $(CORE_DIR) test

test-qml:
	@for t in $(SHELL_DIR)/tests/*.test.js; do node "$$t" || exit 1; done

# The Go tests under the race detector; needs a C compiler (gcc).
test-race:
	@$(MAKE) -C $(CORE_DIR) test-race

# The Go tests COUNT times (default 20), each round in a new order.
test-stress:
	@$(MAKE) -C $(CORE_DIR) test-stress

lint: lint-go lint-qml lint-qml-format lint-settings-index

lint-go:
	@$(MAKE) -C $(CORE_DIR) lint

# Every .qml with warnings on; builds the Quickshell tooling VFS first when it is missing or stale.
lint-qml:
	@./$(SHELL_DIR)/scripts/qmllint-entrypoints.sh

# Options come from .qmlformat.ini, which editors read too.
lint-qml-format:
	@command -v $(QMLFORMAT) >/dev/null || { echo "qmlformat (Qt 6) not found; set QMLFORMAT="; exit 127; }
	@out="$$(for f in $(QML_FILES); do $(QMLFORMAT) "$$f" | cmp -s - "$$f" || echo "$$f"; done)"; \
		[ -z "$$out" ] || { echo "not qmlformat clean (run make fmt):"; echo "$$out"; exit 1; }

# The settings search index is generated from the settings pages; a stale one fails the check.
lint-settings-index:
	@python3 $(SHELL_DIR)/scripts/settings_index.py --check

fmt:
	@$(MAKE) -C $(CORE_DIR) fmt
	@$(QMLFORMAT) -i $(QML_FILES)

vet:
	@$(MAKE) -C $(CORE_DIR) vet

install:
	@test -f $(BUILD_DIR)/$(BINARY_NAME) || { echo "$(BUILD_DIR)/$(BINARY_NAME) not found; run 'make build' first"; exit 1; }
	install -Dm755 $(BUILD_DIR)/$(BINARY_NAME) $(DESTDIR)$(BIN_DIR)/$(BINARY_NAME)
	install -Dm644 $(ASSETS_DIR)/$(APP_ID).desktop $(DESTDIR)$(DATA_DIR)/applications/$(APP_ID).desktop
	install -Dm644 $(ASSETS_DIR)/$(ICON_ID).svg $(DESTDIR)$(DATA_DIR)/icons/hicolor/scalable/apps/$(ICON_ID).svg
	install -Dm644 $(ASSETS_DIR)/$(APP_ID).metainfo.xml $(DESTDIR)$(DATA_DIR)/metainfo/$(APP_ID).metainfo.xml
	install -Dm644 LICENSE $(DESTDIR)$(LICENSE_DIR)/LICENSE
	scripts/third-party-licenses.sh > $(DESTDIR)$(LICENSE_DIR)/THIRD_PARTY_LICENSES
	@test -n "$(DESTDIR)" || $(HAS_RUNTIME_BUILT) || echo "warning: $(RUNTIME_MISSING); dmusic needs it to run"
	@test -n "$(DESTDIR)" || { gtk-update-icon-cache -q $(DATA_DIR)/icons/hicolor; update-desktop-database -q $(DATA_DIR)/applications; } 2>/dev/null || true

uninstall:
	rm -f $(DESTDIR)$(BIN_DIR)/$(BINARY_NAME) \
		$(DESTDIR)$(DATA_DIR)/applications/$(APP_ID).desktop \
		$(DESTDIR)$(DATA_DIR)/icons/hicolor/scalable/apps/$(ICON_ID).svg \
		$(DESTDIR)$(DATA_DIR)/metainfo/$(APP_ID).metainfo.xml \
		$(DESTDIR)$(LICENSE_DIR)/LICENSE $(DESTDIR)$(LICENSE_DIR)/THIRD_PARTY_LICENSES
	-rmdir $(DESTDIR)$(LICENSE_DIR) 2>/dev/null
	@test -n "$(DESTDIR)" || { gtk-update-icon-cache -q $(DATA_DIR)/icons/hicolor; update-desktop-database -q $(DATA_DIR)/applications; } 2>/dev/null || true

# Release artifacts in dist/: one `make install` tree per architecture, a
# source tarball that builds offline (submodules and vendored Go modules included), and SHA256SUMS.
# Asset names follow `uname -m`.
DIST_ARCHES = amd64:x86_64 arm64:aarch64
dist:
	@test -n "$(VERSION)" || { echo "set VERSION, e.g. make dist VERSION=0.1.0"; exit 1; }
	@rm -rf dist stage-*
	@mkdir -p dist
	@for arch in $(DIST_ARCHES); do \
		GOARCH=$${arch%%:*} $(MAKE) build QTRUNTIME=0 VERSION="$(VERSION)" $(if $(COMMIT),COMMIT="$(COMMIT)") || exit 1; \
		$(MAKE) install QTRUNTIME=0 DESTDIR="$(CURDIR)/stage-$${arch##*:}" PREFIX=/usr || exit 1; \
		tar -C "stage-$${arch##*:}" -czf "dist/dmusic-$(VERSION)-$${arch##*:}.tar.gz" usr || exit 1; \
	done
	cd $(CORE_DIR) && go mod vendor
	{ git ls-files --recurse-submodules; find $(CORE_DIR)/vendor -type f; } | \
		tar -czf "dist/dux-music-$(VERSION).tar.gz" --transform "s,^,dux-music-$(VERSION)/,S" -T -
	@rm -rf $(CORE_DIR)/vendor stage-*
	cd dist && sha256sum * > SHA256SUMS

update-common:
	git submodule update --remote --merge dux-qml-common

update-qtruntime:
	git submodule update --remote --merge dux-qt-runtime

# Regenerates quickshell/Modules/Settings/SettingsSearchIndex.js from the settings pages.
settings-index:
	@python3 $(SHELL_DIR)/scripts/settings_index.py

# Regenerates quickshell/translations/en.json (and template.json) from the I18n.tr() calls.
i18n-extract:
	@python3 $(SHELL_DIR)/translations/extract_translations.py

help:
	@echo "Develop:"
	@echo "  run            - Dev build, then open the window from quickshell/ with hot reload"
	@echo "  run-builtin    - Same, playing with the built-in player instead of mpv"
	@echo "  run-default    - Same, with a first start's settings and the real libraries"
	@echo "  run-setup      - Same, with no libraries (first-run setup); secrets added there go to the real keyring"
	@echo "  headless       - Run the app in a sandboxed nested compositor and take screenshots; SCENARIO=file.sh"
	@echo "  headless-all   - Run every headless scenario, JOBS= at a time (default 4)"
	@echo "  headless-affected - Run the headless scenarios that cover the changed files; BASE= picks the base"
	@echo "  quit           - Stop the running player (daemon, window, mpv)"
	@echo "  deps           - Check that go and dux-qt-runtime (installed or embedded) are available (run does this first)"
	@echo "  dev            - Fast build without the embedded UI ($(BUILD_DIR)/$(DEV_BINARY)); embeds dux-qt-runtime like build"
	@echo "  build          - Release build with the UI embedded; VERSION= overrides git describe"
	@echo "                   embeds the dux-qt-runtime library when none is installed (QTRUNTIME=0/1 to force)"
	@echo "  clean"
	@echo ""
	@echo "Check:"
	@echo "  check          - lint, test, test-race and build: what CI runs"
	@echo "  lint           - lint-go (gofmt -s, go vet, go mod tidy, golangci-lint), lint-qml (qmllint with warnings; needs Quickshell, qs), lint-qml-format (qmlformat) and lint-settings-index"
	@echo "  test           - test-go (sandboxed Go tests, in a new order each run) and test-qml (node logic tests)"
	@echo "  test-race      - The Go tests under the race detector (needs gcc)"
	@echo "  test-stress    - The Go tests COUNT times (default 20), to catch one that fails only sometimes"
	@echo "  fmt            - gofmt -s the Go code and qmlformat the QML"
	@echo "  vet"
	@echo ""
	@echo "Install (PREFIX=$(PREFIX), DESTDIR for staging):"
	@echo "  install        - Binary, desktop entry, icon, metainfo, licenses (after make build; PREFIX=~/.local for one user)"
	@echo "  uninstall"
	@echo ""
	@echo "Release:"
	@echo "  dist           - Release tarballs and checksums in dist/ (VERSION= required)"
	@echo ""
	@echo "Other:"
	@echo "  update-common  - Bump the dux-qml-common submodule"
	@echo "  update-qtruntime  - Bump the dux-qt-runtime submodule"
	@echo "  clean-qtruntime   - Remove the dux-qt-runtime build tree"
	@echo "  i18n-extract   - Regenerate translations/en.json from I18n.tr() calls"
	@echo "  settings-index - Regenerate the settings search index from the settings pages (run does this too)"
