# Contributing

Thanks for helping with Dux Music. It is in beta, so expect things to move fast.

## Before you start

- Please start a discussion before big features, rewrites or refactorings. Questions go to Discussions too; bugs and small requests are issues.
- Open an issue with a sketch or screenshot before building a new screen or control. Scope and look are the maintainer's call.
- AI tools are welcome for writing code, but you own the result: test it thoroughly by hand and understand what was done and what the change does.
- Issues, pull requests and comments are written by you, not by an AI. The one exception is an AIDR section (see below).
- [AGENTS.md](AGENTS.md) is the detailed rule set for AI agents working on the project. You don't need to read it to contribute.

## AIDR

AIDR is like TL;DR, but for context gathered with an AI tool. Put it in a section called AIDR at the very bottom of an issue, discussion, pull request or comment. Use it for what you couldn't produce yourself, for example an analysis of a hard problem in code you don't know well. It is extra context: it never replaces your own description, and it always comes last. The issue, discussion and pull request templates have the section.

## Development

```sh
git clone --recursive https://github.com/duxlabs-dev/dux-music
cd dux-music
make run
```

With Nix, `nix develop` provides the toolchain.

`make run` builds a development binary and opens the window straight from `quickshell/`, so QML edits reload live. It stops a running `dmusic` first. Variants:

| Target | Starts with |
|---|---|
| `make run-default` | A first start's settings and your real libraries. The real config stays untouched |
| `make run-setup` | No libraries, so the first-run setup opens. Secrets added there go to the real keyring |
| `make run-builtin` | The built-in player instead of mpv |

Install [prek](https://prek.j178.dev/) and activate the pre-commit hooks:

```sh
prek install
```

They check only what a commit touches: `gofmt -s`, `go vet`, `go mod tidy` and the Go tests for `core/`; the QML logic tests, the settings index and the translation catalogs for `quickshell/`; whitespace and YAML everywhere. `prek run --all-files` runs them all.

The checks need more than the [requirements](README.md#requirements):

| Tool | Used by |
|---|---|
| Node.js | `make test`, the QML logic tests |
| gcc | `make test-race`, for the race detector |
| Quickshell (`qs`), qmlformat from Qt 6, Python 3 | `make lint` |
| mpv, ffmpeg | the tests that play or measure audio, skipped without them |
| Hyprland, gnome-keyring, openssl | `make headless` |

Where dux-qt-runtime is not installed, every build embeds it from the submodule. `QTRUNTIME=0` uses the installed library and `QTRUNTIME=1` always embeds it.

Other targets (`make help` lists them all):

- `make check` runs lint, tests, the race detector and the build. CI runs the same as parallel jobs, with the Go tests shuffled and uncached, and checks for vulnerabilities the code reaches (`make -C core vuln`).
- `make test` and `make test-race` skip Go packages that haven't changed since they passed; `TESTFLAGS=-count=1` runs them all.
- `make test-stress` repeats the Go tests `COUNT` times (default 20) in a new order each round, to bring out one that fails only sometimes.
- `make headless` runs the real app in an invisible nested Hyprland with its own home, session bus and a generated library, and saves screenshots. `SCENARIO=scripts/headless/NAME.sh` picks a scenario, `make headless-affected` runs the ones for your changes, once they are complete; `make headless-all` runs every one.
- `make fmt` formats Go and QML, and `make settings-index` regenerates the settings search index after a settings page changes.

## Making a change

- Try to keep PRs small and focused. One PR per feature is preferred, but small changes or bug fixes discovered on the way can be included. A fix to a shared widget goes to [dux-qml-common](https://github.com/duxlabs-dev/dux-qml-common).
- Run `make check` before you open a pull request, as a normal user: root ignores file permissions, which some tests rely on.
- Try the change by hand with `make run`, then use the rest of the app around it to check nothing else broke. Describe the steps to test your change in the PR. Every visual change or addition requires a screenshot.
- The UI follows Material 3 Expressive like the rest of the Dux suite. Use the shared widgets (`DButton`, `DSlider`, …) from [dux-qml-common](https://github.com/duxlabs-dev/dux-qml-common) and take colors, sizes, spacing and radii from `Theme` or `DC.Style`, never fixed values.
- UI text is short and in sentence case: "Download on metered connections", not "Download On Metered Connections". Leave out descriptions the label already says, and don't address the user as "you".
- Go code builds without cgo, and new dependencies must not be GPL-3. Passwords and sign-in tokens go in the keyring, never in settings or logs.
- User-facing text goes through `I18n.tr()`. Run `make i18n-extract` when you add or change strings; never edit the translation files by hand.
- Translations come in as POEditor key-value exports: `make i18n-import LANG=de FILE=export.json` checks one and writes the language file, and `make i18n-status` lists what is missing. See [the translations README](quickshell/translations/README.md).
- Keep the docs current: a change to features, requirements, commands, settings or online services updates the README and any other affected docs in the same PR.
- Commit messages are [Conventional Commits](https://www.conventionalcommits.org): `kind(area): what and why`, for example `fix(player): keep the position when the queue is reordered, so the song doesn't start over`. A breaking change gets a `!` after the area and a `BREAKING CHANGE:` footer.
- Once a branch is pushed, add commits instead of force-pushing, and merge `master` into it instead of rebasing.

## Reporting bugs

Use the bug report template. It asks for what you did, what you expected and what happened, plus `dmusic version`, your distribution and compositor, and which libraries are involved. Logs from `dmusic daemon` in a terminal help.
