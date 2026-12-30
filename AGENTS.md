# Dux Music

A standalone music player for Linux in the look and feel of [Dux Shell](https://github.com/duxlabs-dev/dux-shell). It plays local libraries and streams from (Open-)Subsonic, Jellyfin and YouTube Music. Go daemon and CLI plus a QML UI that runs on dux-qt-runtime (`libdux-qt-runtime.so.0`, loaded by `dmusic qs`), built on [dux-qml-common](https://github.com/duxlabs-dev/dux-qml-common) and [dux-go](https://github.com/duxlabs-dev/dux-go).

Names: binary and XDG dirs `dmusic`, app id `io.github.conava.DuxMusic`, icon `dev.duxlabs.music` (Dux Icons themes only `dev.duxlabs.*` icons; the launcher name is just "Music"), MPRIS `org.mpris.MediaPlayer2.dmusic`.

## Repo structure

- `core/`: Go module. `cmd/dmusic` is the CLI and daemon entrypoint, `internal/` holds the packages.
- `quickshell/`: the UI. `Common/` (Theme, SettingsData, I18n, …), `Services/` (bridge to core, non-UI logic), `Modules/` (windows and views), `Widgets/` (local `D*` widgets), `translations/`.
- `dux-qml-common/`: submodule, symlinked in as `quickshell/DCommon`.
- `dux-qt-runtime/`: submodule, built and embedded when the library isn't installed; `QTRUNTIME=0/1` forces either way, CI and releases pin 0.

`core` and `quickshell` talk over a unix socket (requests plus an event stream): changing one side means checking the other.

## Working on this project

- **Build what was asked.** No unrequested features, settings or UI. If a request needs something extra or has a glaring problem, say so first.
- **Never use `sudo`;** hand root commands to the developer.
- **Never create or post an issue, discussion, PR or comment.** Those are written by the human (see CONTRIBUTING.md). Leave the posting to them; AI-gathered context they want to add goes in the AIDR section at the very bottom.

### Definition of done

1. `make check` passes.
2. The headless scenarios covering the change pass and you have read their screenshots.
3. No dead code, no leftover old path. README, `docs/FEATURES.md` and other docs match the change.
4. `make run` exercises the change end to end with no extra env vars, flags or wrappers.

### Commands

- `make check`: `lint` (Go, qmllint, qmlformat, settings index, translations, reserved words in QML; changes nothing), `test`, `test-race`, `build`. CI runs them as parallel jobs, with the Go tests shuffled and uncached.
- `make test` and `make test-race` reuse cached results of unchanged packages, which don't notice a new mpv or ffmpeg or a file outside `core/`. `TESTFLAGS=-count=1` runs everything, `TESTFLAGS=-shuffle=on` also reorders, `make test-stress COUNT=n` repeats shuffled.
- `make fmt`, `make settings-index`, `make i18n-extract`: format, regenerate the settings search index, extract strings.
- `make headless`, `make headless-affected`, `make headless-all`: the sandboxed real app, see below.
- `make run`: dev build and window with QML hot reload, for the developer. `run-default` and `run-setup` start with fresh settings, the latter with no libraries. `make help` lists the rest.

## Testing without touching the live desktop

The developer's desktop session keeps running while you work. Never restart session services, never `make install`, never use `make run` or `make quit` for tests (`quit` can stop the real player), never write to the real config, and read a script before running it if it touches system state. Don't pick PIDs with `pgrep -f` (it matches your own shell); start test processes yourself and use `$!`.

`make headless` runs the real daemon, window and player in an invisible nested Hyprland with private `HOME`, XDG dirs, session bus and a generated library. It writes screenshots and `ui.log` to a folder, prints the path and fails on QML errors. A clean run says nothing about the look: read the screenshots.

- Three levels:
  - `make headless-quick`, about two minutes: every change.
  - `make headless-affected`, the scenarios covering the files changed since `BASE=` (default: merge-base with `origin/master`) with the environment each needs: before a handover. `DRY=1` only prints the pick.
  - `make headless-all`, every scenario: before a release or a large merge.
- The file-to-scenario table is in `scripts/headless/sweep.sh`: a new scenario needs a row, and a scenario that covers new files an update. `make lint` fails on a UI file no row covers.
- `make headless SCENARIO=scripts/headless/NAME.sh` runs one. The script's header says what it checks. Set the environment its row in `sweep.sh` lists: `SERVER=1` (fake Subsonic server), `YTM=1` (fake YouTube Music), `CAST=1` (fake cast-helper), `DMUSIC_BACKEND=builtin` (built-in player on a private PipeWire). Run `YTM=1` scenarios with both backends when their header says so.
- `HEADLESS_SCALE=1.5` tests a fractional scale like the developer's screen. Use it for anything about sharpness, edges or covers (`stacks.sh`).
- `lib.sh` lists the helpers for scenarios; add to the `headless` IPC target in `run.sh` what they lack. Wait for a state (`settle`, `wait_until`), not a time. Pointer feel goes through `pointer`/`click`, since QtTest events hide lag.
- What the table can't know: a new settings page joins `corners.sh`; a new navigation style or player look `navstyles.sh`; a new field, popup or overlay `keys.sh`; anything new that covers the window `cursors.sh`; a new page's scrolling view declares a `PageScroll` and joins `scroll.sh`. After changing a motion, run `feel.sh` (`FEEL_LEGS="queue press"` for some legs) and report `gaps.txt` before and after. `readme.sh` regenerates `docs/screenshots/` when the look changes.
- All sessions on the machine share `JOBS_MAX` slots (default: a third of the CPU threads, at least 4). A timing run that waits for all of them lets others in between tries and gives up after `SLOT_WAIT` seconds (default 3600), naming the holders.
- A scenario marked `# headless-timing` measures frame gaps or click timing. It takes every slot and runs apart from the rest. A check of a time goes through `within`; a run that fails only on such limits is run again, and only a limit missed twice fails.
- Output goes to `~/.cache/dmusic-headless/<worktree>/<scenario>/`, `latest` pointing at the newest. The last 3 runs and the last failed one stay, nothing older than 14 days; a file named `keep` protects a run.
- A scenario's call timeout must exceed its own (`# headless-timeout`, default 420 s). Past 590 s, start it detached: `setsid make headless SCENARIO=… > "$log" 2>&1 & echo $!`, then check on the PID with `timeout 590 tail --pid=PID -f /dev/null; tail -5 "$log"`.

## Architecture rules

- **The daemon owns playback,** the queue, library index, sources and MPRIS. The UI sends commands and renders events. Closing the window must not stop playback when "keep running" is on.
- **mpv plays the audio** when installed, as a child process over its JSON IPC socket; otherwise the built-in engine (`internal/player/engine`) answers the same IPC in-process, with fewer formats and no crossfade or speed. Only `internal/player` talks to either. A crashed backend is restarted and the position restored. A feature that needs mpv checks the capability fields in the player status, never the binary.
- **Sources are plugins.** A library is an instance of a source kind; a new kind is one package under `internal/source/` plus one registry line. Required behavior is a small interface, optional features are separate interfaces checked with a type assertion. Player, IPC and UI never switch on the kind, they ask for capabilities. A source with `CatalogSync` is read into the same `library.Store` tables as rows with an empty path; until its first sync completes, browsing is live.
- **Tracks are addressed by library and id,** never by path or URL alone. Local playlists can hold tracks from any library; server playlists are edited through their server.
- **Credentials go in the keyring,** never in settings, logs, IPC events or crash output. Stream URLs that carry tokens are secrets too.
- **Optional integrations are detected, never required.** When missing, their UI doesn't show and they do no work.
- **Every action has a CLI command** that starts the daemon hidden if needed, so compositor keybinds work with no window open.

## Dux ecosystem

- Never patch or fork a shared widget here. Fix it in dux-qml-common as its own upstream PR, then bump the submodule (`make update-common`).
- A widget the library lacks is built in `quickshell/Widgets/` in its style (`D` prefix, reads only `DC.Style` and its contract), so it can move upstream unchanged; delete the local copy after the bump that brings it. `DMenu` replaces the shared one of the same name: a file that uses it imports `qs.Widgets` after `qs.DCommon.Widgets`.
- Use dux-go (`ipc`, `log`, `lyrics`, `paths`, `portal`, …) before writing your own.
- Before building something a sibling app or the shell already has (settings pages, media controls, about page), read theirs and match it.
- The app follows the shell's colors and style settings, and must also look right without the shell.
- The app injects its singletons into DCommon at startup (`DC.Style.theme`, `DC.Paths.backend`, …). When bumping the submodule, diff the stubs in `dux-qml-common/Common/` and `Services/` against ours and add what's new.

## Design: Material 3 Expressive

- **Tokens only.** Every color, size, spacing, radius, font size, elevation and duration comes from Theme or `DC.Style`. A spec value without a token becomes one named readonly property. No literal colors or alphas.
- **Shapes** follow `dux-qml-common/SHAPES.md`: radius tokens and `fullRadius()` / `buttonRadius()`, never pixel radii.
- **D\* widgets only,** never raw Qt Controls, ListView, Flickable or ScrollView.
- **One filled button per section.** Secondary actions are tonal, dialog dismiss is a text button, a page's primary action is a FAB at the bottom center.
- **Forms and detail panes** are contained lists: every field or fact is a row in one connected group, like the Settings pages, with one label and one field style. Collapsible sections show as one card.
- **Content never outgrows its window.** Clamp popups and sheets and scroll instead.
- **Navigation never waits for data:** a page opens on the click and fills in as its content arrives. Its header comes from what the click knows (`Router.openItem` plants the clicked item), placeholders stand at their final size, and the page is built in the click's frame and enters once. A seed holds only what the page itself shows unchanged.
- **Interaction:** a row click does the row's main action, its switch only toggles. A disabled action says why in visible text. Backspace acts like Delete; removing something takes more than a plain right-click. Enter submits, Escape closes.
- **Controls never resize when their state changes:** set `reserveText` to a button's other label.
- **Accessibility and RTL:** custom controls set role, name and checked state; use `Row` or mirrored anchors, never a left-only chain; flip literal arrows.
- A setting that turns a feature off greys out that feature's other settings.

### Motion

Durations are `Theme.expressiveDurations.*` (`DC.Style` inside `Widgets/`), never literal milliseconds.

| What | Duration and curve |
|---|---|
| Small things moving (buttons, chips, thumbs, rows, tab indicator) | `expressiveFastSpatial` |
| Cards and tiles; overshoot at most by their own size | `expressiveDefaultSpatial` |
| Large panels and pages, no overshoot | `normal`/`large` with `emphasized`, `emphasizedDecel` or `standard` |
| Shape morphs, no overshoot | `expressiveEffects` on `standard` |
| Fades, color and blur cross-fades | `expressiveEffects`; quick ones (press-in, hover, checks) `expressiveFastEffects` |
| Enter, from the first frame the content is ready | `normal` with `emphasizedDecel` |
| Exit | `expressiveEffects` with `emphasizedAccel` |

- **Lists** use `Widgets/DListMotion.qml`. Adds are never staggered; a first build staggers by `listStaggerStep` up to `listStaggerMax`.
- **Menus** grow from their anchor's edge (or the pointer) as one piece and leave by fading. Rows never move on their own.
- **Press** goes through `DPressFeedback`, never a `scale` on a control with text or icons (it blurs at fractional scales). Buttons morph their corners, rows and tiles draw their surface in, FABs, chips and navigation entries show the state layer only (`depth: 0`). Hover never scales.
- **Text** that changes with the track slides through `TextSlide`. Pages settle from `pageBackScale` on Back and Forward, else from `pageEnterScale`.
- **No new `SpringMotion`** where a `Behavior` with a token works.
- Every animation is off when `Theme.animationsEnabled` is false (`DC.Style.reduceMotion` or speed None in `Widgets/`) and lands on its end state.
- Nothing animates on first placement or while hidden. No Behavior on a value that follows a drag or the pointer.
- `alwaysRunToEnd` only on enter and exit sequences.
- No infinite animation, `FrameAnimation`, repeating `Timer`, layer or effect while its item is hidden, the window is minimized, playback is paused (unless it is about playback) or the motion has settled.

## Go

- `CGO_ENABLED=0` and no GPL-3 dependencies; something that needs C is an external binary. Only `make test-race` uses cgo.
- Guard clauses and early returns; switch over if/else chains.
- Every exec, network call and backend command has a timeout and bounded output, and none runs while holding a lock. Processes run with argv, never `sh -c` with data in it. Clamp server-supplied delays and sizes.
- Every failure path returns a readable error, including a clean EOF or a peer that hangs up.
- An optional subsystem never blocks startup.
- No library for a simple problem; a well-maintained one for a complex, common problem.
- A struct field that's set but never read in production is a missing feature or dead code.
- Never edit generated code.

## QML

- **In per-item components (delegates, rows, pages), no `Connections` for `on<Prop>Changed`:** bind to a typed readonly property (never `var`) and handle its change. That handler also fires once at creation, so its body must be idempotent.
- **Services never import `Modules/`.** The UI holds a reference count on a service; timers, watchers and subscriptions run only while something is visible.
- **Qt's JS engine lacks ES2019+** (`Array.flat`/`flatMap`, `Object.fromEntries`). Node tests pass anyway.
- **A view with a field in its header takes a `RowModel`** and `currentIndex: -1`, never an array or a count: a new model makes row 0 current, which takes the focus from the field.
- **Every settings row is a direct child of a `SettingsGroup`,** which works out the corners. A content-sized item (Column, Row) in one needs an explicit `width`, or the group renders 0×0.
- A `DDropdown` drops a plain binding once the user picks; re-bind resettable ones with a `Binding` element.
- Guard live lists that can be empty for a moment (`Quickshell.screens`).
- **qmllint warnings are blockers:** an unresolved type or a missing property only warns, yet breaks at runtime.
- **A popup or overlay that takes keys stops the window's `Shortcut`s,** which fire before the focused item; `DMenu` does it with `Keys.onShortcutOverride`.
- **Settings search is generated** by `quickshell/scripts/settings_index.py`; never edit `SettingsSearchIndex.js`. A title is found only as one literal `I18n.tr(…)` call. `keywords: "…"` adds English synonyms, `searchable: false` excludes a status line. A new row type or page file goes into the script's tables.

## State and persistence

- Derived state must not depend on which refresh runs first. Test the real startup order.
- Pending flags are cleared on every path. An async reply checks it still belongs to the current request.
- Runtime state (paused, a preview value, a typed password) never overwrites saved settings.
- A changed persisted key or format ships a migration. Reading then writing a file keeps what it doesn't understand.
- Imported and fetched data (servers, playlist files, tags) is hostile: check types, reject control characters, cap sizes, never let it reach a shell.

## Strings

- Every user-facing string goes through `I18n.tr("Text", "translator context")`. Search `quickshell/translations/en.json` first and reuse a term where it reads right. Strings under `DCommon/` belong to dux-qml-common. Never edit catalogs by hand.
- IPC and CLI replies stay plain English.

Write like a shipped desktop app: correct, concise, neutral. Agent-written text is usually too long, so check every new string:

- **Labels:** sentence case noun or verb phrases of two to five words ("Download on metered connections"). Options are one or two words ("Whole app").
- **Descriptions** only when the label doesn't say it: one sentence or fragment of at most about ten words on what the setting does, starting with the verb or the fact ("Holds tracks from any library.").
- **No "you" or "your".** No mechanics, no UI tours, no conditions the app can't detect; if uncertain, say so briefly.
- **Dialogs:** the title names the thing or asks the question, buttons are verbs ("Delete and exclude"). A confirmation says in full sentences what will happen ("This will remove…"), names the exact thing affected, says what is not deleted when that is in doubt, and says so when it can't be undone. The ten-word limit doesn't apply. No clipped fragments ("Downloaded files stay.").
- **Toasts** state the result in a few words ("Couldn't connect to server"), never a bare feature name or the raw error.
- **Disabled reasons** are one imperative sentence: "Turn on a server library first."

| Written | Shipped |
|---|---|
| Drag to set the navigation order; the eye shows or hides a page there. Select an entry to rename it. Edit opens the page in its edit mode. | Drag to reorder. Use the pencil to rename an entry. |
| The playlist is deleted from %1 and every device that uses it. The tracks stay in their libraries. | This will delete the playlist from %1 on all devices. Its tracks are not deleted. |
| Turn off when the server sends its plays to the same accounts. | Plays may count twice if the server also scrobbles. |

## Comments and Markdown

- Comment only what the code can't say: a non-obvious why, a trap, a workaround. A line or two. Never narrate code or explain a rejected alternative, and never reference anything a reader of the public repo can't open (local notes, plan numbers, agent names). Delete paragraph comments you come across.
- Markdown has one line per paragraph, list item or table row, never hard-wrapped.

## Tests

- A test must fail on the broken code; prove it by breaking the guard once.
- Test what loses data or breaks a user flow: parsers, the IPC protocol, queue and playlist logic, migrations, source adapters against recorded responses. Outcomes only. Small fixes don't add tests.
- Independent cases are one table with `t.Run`.
- One feature step by step is one test: `s := testenv.NewSteps(t)`, `s.Step("what should happen")`, and `s` passed to `assert` and `require`, so a failure names its step. Under `synctest`, make `s` inside the bubble.
- Merge tests of one feature into steps, up to about 80 lines and 6 steps, with `require` where later steps need the result. Keep tests with different fakes or start states apart.
- Before deleting a merged test, check that coverage doesn't drop and that breaking its guard fails the new one at the right step.
- Go tests use testify, with no network or system services. Files go in `t.TempDir()`, unix sockets in `testenv.SocketDir(t)`.
- A test package's `TestMain` calls `testenv.Main(m)`: own `TMPDIR` (removed afterwards) and runtime dir, no session or system bus, display or sound server, C.UTF-8 and UTC.
- `testenv.NotUnderRace(t, reason)` only where the code starts no goroutine and shares nothing, or another named test runs the same goroutines under race; the reason says which.
- Wait for what should happen with `testenv.Wait` as the limit, as in `assert.Eventually`.
- QML tests call `.js` modules and `Services/`/`Common/` logic directly; never load `Modules/` or spawn a compositor.

## Commits and pull requests

- Commit messages are Conventional Commits: `kind(area): what and why`, e.g. `fix(player): keep the position when the queue is reordered, so the song doesn't start over`. Someone who has never seen the code should understand what changed. A breaking change gets a `!` after the area and a `BREAKING CHANGE:` footer that explains it. A body only for important things, wrapped at ~72 columns.
- One PR does one thing; a shared-widget fix goes to dux-qml-common.
- Once a branch is pushed, add commits instead of rewriting it, and merge `master` instead of rebasing.
- Before a PR, read the whole diff: the PR explains every removed line, every moved call site keeps its old behavior, and `git log -S` shows whether something you remove was an earlier fix.
