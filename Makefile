# Root Makefile for Dux Music. The Go core builds in core/.

BINARY_NAME=dmusic
DEV_BINARY=dmusic-dev
APP_ID=dev.duxlabs.music
# An install from before the rename left files under this id; both would show in the launcher.
LEGACY_APP_ID=io.github.conava.DuxMusic
ICON_ID=dev.duxlabs.music
CORE_DIR=core
BUILD_DIR=$(CORE_DIR)/bin
SHELL_DIR=quickshell
I18N=PYTHONDONTWRITEBYTECODE=1 python3 $(SHELL_DIR)/scripts/i18n.py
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

LICENSES=$(BUILD_DIR)/THIRD_PARTY_LICENSES
# The lock of the builds in core/: the license script reads the tree they replace.
FLOCK := $(if $(shell command -v flock 2>/dev/null),flock $(BUILD_DIR)/.lock)

.PHONY: all build dev run run-builtin run-default run-setup headless headless-all headless-affected deps clean check check-go check-qml test test-go test-qml test-race test-stress lint lint-go lint-qml lint-qml-format lint-settings-index lint-i18n lint-qml-words fmt install uninstall quit \
	dist flatpak update-common update-qtruntime update-go i18n-extract i18n-import i18n-status settings-index help

all: build

# The license list is made here rather than in install, which often runs as root without the Go module cache.
build:
	@$(MAKE) -C $(CORE_DIR) build
	@$(FLOCK) scripts/third-party-licenses.sh > $(LICENSES).$$$$.tmp && mv $(LICENSES).$$$$.tmp $(LICENSES)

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

# Every scenario, JOBS= at a time (default 8); a table of results at the end.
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

clean:
	@$(MAKE) -C $(CORE_DIR) clean clean-qtruntime

# What CI runs. The QML checks run beside the Go ones, which run one after another so that
# their tests keep the cores to themselves.
check:
	@$(MAKE) --no-print-directory $(if $(findstring -j,$(MAKEFLAGS)),,-j) -k --output-sync=target check-go check-qml

check-go:
	@$(MAKE) --no-print-directory lint-go
	@$(MAKE) --no-print-directory test-go
	@$(MAKE) --no-print-directory test-race
	@$(MAKE) --no-print-directory build

check-qml: lint-qml lint-qml-format lint-settings-index lint-i18n lint-qml-words test-qml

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

lint: lint-go lint-qml lint-qml-format lint-settings-index lint-i18n lint-qml-words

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

# Qt 6.8 to 6.10 reject more reserved words than the qmllint of newer Qt.
lint-qml-words:
	@PYTHONDONTWRITEBYTECODE=1 python3 $(SHELL_DIR)/scripts/test_qml_words.py -q
	@PYTHONDONTWRITEBYTECODE=1 python3 $(SHELL_DIR)/scripts/qml_words.py

lint-settings-index:
	@python3 $(SHELL_DIR)/scripts/settings_index.py --check

fmt:
	@$(MAKE) -C $(CORE_DIR) fmt
	@$(QMLFORMAT) -i $(QML_FILES)

install:
	@test -f $(BUILD_DIR)/$(BINARY_NAME) -a -f $(LICENSES) || { echo "$(BUILD_DIR)/$(BINARY_NAME) not built; run 'make' first"; exit 1; }
	install -Dm755 $(BUILD_DIR)/$(BINARY_NAME) $(DESTDIR)$(BIN_DIR)/$(BINARY_NAME)
	install -Dm644 $(ASSETS_DIR)/$(APP_ID).desktop $(DESTDIR)$(DATA_DIR)/applications/$(APP_ID).desktop
	install -Dm644 $(ASSETS_DIR)/$(ICON_ID).svg $(DESTDIR)$(DATA_DIR)/icons/hicolor/scalable/apps/$(ICON_ID).svg
	install -Dm644 $(ASSETS_DIR)/$(APP_ID).metainfo.xml $(DESTDIR)$(DATA_DIR)/metainfo/$(APP_ID).metainfo.xml
	@rm -f $(DESTDIR)$(DATA_DIR)/applications/$(LEGACY_APP_ID).desktop $(DESTDIR)$(DATA_DIR)/metainfo/$(LEGACY_APP_ID).metainfo.xml
	install -Dm644 LICENSE $(DESTDIR)$(LICENSE_DIR)/LICENSE
	install -Dm644 $(LICENSES) $(DESTDIR)$(LICENSE_DIR)/THIRD_PARTY_LICENSES
	@test -n "$(DESTDIR)" || $(HAS_RUNTIME_BUILT) || echo "warning: $(RUNTIME_MISSING); dmusic needs it to run"
	@test -n "$(DESTDIR)" || { gtk-update-icon-cache -q $(DATA_DIR)/icons/hicolor; update-desktop-database -q $(DATA_DIR)/applications; } 2>/dev/null || true

uninstall:
	rm -f $(DESTDIR)$(BIN_DIR)/$(BINARY_NAME) \
		$(DESTDIR)$(DATA_DIR)/applications/$(APP_ID).desktop \
		$(DESTDIR)$(DATA_DIR)/icons/hicolor/scalable/apps/$(ICON_ID).svg \
		$(DESTDIR)$(DATA_DIR)/metainfo/$(APP_ID).metainfo.xml \
		$(DESTDIR)$(DATA_DIR)/applications/$(LEGACY_APP_ID).desktop \
		$(DESTDIR)$(DATA_DIR)/metainfo/$(LEGACY_APP_ID).metainfo.xml \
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
	scripts/source-tarball.sh "dist/dux-music-$(VERSION).tar.gz" "dux-music-$(VERSION)" "$(VERSION)" $(COMMIT)
	@rm -rf stage-*
	cd dist && sha256sum * > SHA256SUMS

# Builds the Flatpak from the working tree, untracked files included, the way Flathub builds a release, and installs
# it for this user. VERSION and COMMIT are read from core/Makefile, so they match what `make build` stamps.
FLATPAK_DIR = build/flatpak
FLATPAK_TARBALL = $(FLATPAK_DIR)/dux-music-local.tar.gz
FLATPAK_MANIFEST = $(FLATPAK_DIR)/$(APP_ID).json
CORE_VAR = $(MAKE) -s --no-print-directory -C $(CORE_DIR) --eval 'print-%: ; @echo $$($$*)'
flatpak:
	@if command -v flatpak-builder >/dev/null; then builder=flatpak-builder; \
	elif flatpak info org.flatpak.Builder >/dev/null 2>&1; then builder="flatpak run org.flatpak.Builder"; \
	else echo "flatpak-builder not found; install it with: flatpak install --user flathub org.flatpak.Builder"; exit 1; fi; \
	mkdir -p $(FLATPAK_DIR) && \
	scripts/source-tarball.sh --untracked $(FLATPAK_TARBALL) dux-music-local \
		"$$($(CORE_VAR) print-VERSION)" "$$($(CORE_VAR) print-COMMIT)" && \
	python3 distro/flatpak/local-manifest.py $(FLATPAK_TARBALL) $(FLATPAK_MANIFEST) && \
	$$builder --user --install --install-deps-from=flathub --force-clean --state-dir=$(FLATPAK_DIR)/state \
		$(FLATPAK_DIR)/build $(FLATPAK_MANIFEST)

update-common:
	git submodule update --remote --merge dux-qml-common

update-qtruntime:
	git submodule update --remote --merge dux-qt-runtime

DUX_GO_MODULES ?= dux-go

# GOWORK=off so a local go.work never leaks checkout paths into go.mod/go.sum.
update-go:
	cd core && GOWORK=off GOPROXY=direct go get $(addprefix github.com/duxlabs-dev/,$(addsuffix @master,$(DUX_GO_MODULES)))
	cd core && GOWORK=off go mod tidy

# Regenerates quickshell/Modules/Settings/SettingsSearchIndex.js from the settings pages.
settings-index:
	@python3 $(SHELL_DIR)/scripts/settings_index.py

# Regenerates quickshell/translations/en.json (and template.json) from the I18n.tr() calls.
i18n-extract:
	@python3 $(SHELL_DIR)/translations/extract_translations.py

# Writes translations/poexports/$(LANG).json from a POEditor key-value export; FILE may name several parts.
i18n-import:
	@test "$(origin LANG)" = "command line" -a -n "$(FILE)" || { echo "usage: make i18n-import LANG=de FILE=export.json"; exit 2; }
	@$(I18N) import "$(LANG)" $(FILE)

i18n-status:
	@$(I18N) status

lint-i18n:
	@PYTHONDONTWRITEBYTECODE=1 python3 $(SHELL_DIR)/scripts/test_i18n.py -q
	@$(I18N) check

help:
	@echo "Build and install (PREFIX=$(PREFIX), DESTDIR= to stage):"
	@echo "  make                Build $(BUILD_DIR)/$(BINARY_NAME) with the UI embedded; VERSION= overrides git describe"
	@echo "  make install        Install it (PREFIX=~/.local for one user)"
	@echo "  make uninstall      Remove what install put there"
	@echo "  make clean          Remove the build output"
	@echo "  dux-qt-runtime is built in when none is installed; QTRUNTIME=0 or 1 forces either way."
	@echo ""
	@echo "Development (see CONTRIBUTING.md):"
	@echo "  run                 Open the window from quickshell/ with QML hot reload"
	@echo "  run-default         Same, with a first start's settings and the real libraries"
	@echo "  run-setup           Same, with no libraries, so the first-run setup opens"
	@echo "  run-builtin         Same, playing with the built-in player instead of mpv"
	@echo "  quit                Stop the running player"
	@echo "  check               lint, test, test-race and build, as CI runs them"
	@echo "  lint                Go, qmllint, qmlformat, the settings index, the translations and reserved words"
	@echo "  test                test-go and test-qml; TESTFLAGS=-shuffle=on passes flags to go test"
	@echo "  test-race           The Go tests under the race detector (needs gcc)"
	@echo "  test-stress         The Go tests COUNT times (default 20), each in a new order"
	@echo "  fmt                 Format the Go and QML code"
	@echo "  headless            The app in a sandboxed nested compositor, with screenshots; SCENARIO= picks one"
	@echo "  headless-affected   The scenarios for the changes since BASE=, once at the end of a batch"
	@echo "  headless-all        Every scenario, JOBS= at a time (default 8), under 10 minutes, before a release"
	@echo "  settings-index      Regenerate the settings search index"
	@echo "  i18n-extract        Regenerate translations/en.json from the I18n.tr() calls"
	@echo "  i18n-import         Write a language from an export: LANG=de FILE=export.json"
	@echo "  i18n-status         List the missing texts per language"
	@echo "  update-common       Bump the dux-qml-common submodule"
	@echo "  update-qtruntime    Bump the dux-qt-runtime submodule"
	@echo "  update-go           Bump the dux-go module to its latest master"
	@echo "  dist                Release tarballs and checksums in dist/; VERSION= required"
	@echo "  flatpak             Build and install the Flatpak for this user"
