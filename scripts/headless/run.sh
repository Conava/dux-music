#!/usr/bin/env bash
# Runs the real daemon, window and mpv in a nested Hyprland, invisible on the desktop and with no access to the
# developer's session, config or audio. usage: run.sh [scenario.sh]  (default: smoke.sh; see lib.sh for its helpers)
# A scenario's first lines may carry "# headless-timeout: SECONDS" (default 420) and "# headless-nolib": the session
# then adds no Test and no server library before the window opens, so the window starts with an empty library list.
# The session has no offline rule, as an install from before the default one; "# headless-new-install" keeps that rule.
# The lyrics and queue panel starts closed by the user, so playing doesn't open it over the layout a scenario expects;
# `ui pref panelClosed false` lets it open by itself again.
set -u
# The whole script is one group, so bash reads all of it before running any: editing it doesn't disturb a run.
{
here=$(cd "$(dirname "$0")" && pwd)
repo=${HEADLESS_REPO:-$(cd "$here/../.." && pwd)}
scenario=$(realpath "${1:-$here/smoke.sh}")
. "$here/outputs.sh"
# A scenario marked "# headless-timing" measures the machine as much as the app: a missed limit is measured again.
if [ -z "${HEADLESS_ONCE:-}" ] && head -n 10 "$scenario" | grep -q '^# headless-timing'; then
    . "$here/timing.sh"
    measure_twice "$scenario"
    exit
fi
# Held until this script ends: at most JOBS_MAX sessions run on the machine at once, whichever sweep they belong to.
. "$here/slots.sh"
take_slots "$scenario" || exit 1
# Short on purpose: Hyprland's socket path below it has to fit in 108 bytes.
links="$repo/core/bin/.runs"
remove_dead_runs "$links"
W=$(mktemp -d /tmp/dph.XXXXXX)
# Only the screenshots and logs stay, moved out of /tmp: the rest, mostly generated music, is up to 230 MB a run in a
# /tmp that is often RAM.
name=$(basename "$scenario" .sh)
runs="$(output_root)/$(basename "$repo")/$name"
out="$runs/$(date +%Y%m%d-%H%M%S)-$$"
status=1
saved=
finish() {
    [ -n "$saved" ] && return
    saved=1
    stop_sandbox "$W"
    mkdir -p "$out" && proc_id $$ >"$out/$MARK" && cp -a "$W/out/." "$out/" 2>/dev/null
    [ "$status" = 0 ] || touch "$out/failed"
    ln -sfn "$out" "$runs/latest"
    remove_tree "$W"
    rm -rf "$links/$$"
    prune_runs "$runs"
    prune_old
}
trap finish EXIT
# timeout passes the signal to its group, so the session's own cleanup stops the daemon, mpv and the window
stop_session() {
    [ -n "${session:-}" ] && kill -TERM "$session" 2>/dev/null && wait "$session" 2>/dev/null
    exit 130
}
trap stop_session INT TERM HUP
proc_id $$ >"$W/$MARK"
mkdir -p "$W"/{bin,home,out,rt,music,tree,config/qtengine,state,cache,data}
chmod 700 "$W/rt"
# The run keeps its own scripts and binary: an edit or a rebuild meanwhile doesn't change what it runs.
mkdir -p "$W/scripts" "$links/$$"
cp -a "$here/." "$W/scripts/"
case $scenario in "$here"/*) scenario="$W/scripts/${scenario#"$here"/}" ;; esac
here="$W/scripts"
proc_id $$ >"$links/$$/$MARK"
ln "$repo/core/bin/dmusic-dev" "$links/$$/dmusic-dev" || exit 1
# Flatpak makes this folder for an app, and the daemon's socket goes into it.
[ -n "${FLATPAK_ID:-}" ] && mkdir -p "$W/rt/app/$FLATPAK_ID"

# Null audio on top of the private runtime dir, which already keeps mpv away from the real PipeWire.
real_mpv=$(command -v mpv)
printf '#!/bin/sh\nexec %s --ao=null "$@"\n' "$real_mpv" >"$W/bin/mpv"
chmod +x "$W/bin/mpv"

cd "$W/bin" || exit 1
wayland-scanner client-header "$here/vp.xml" vp.h
wayland-scanner private-code "$here/vp.xml" vp.c
gcc -O1 -o ptr "$here/ptr.c" vp.c -I. -lwayland-client || exit 1

# A copy of the UI tree whose shell.qml adds a "headless" IPC target, so scenarios can navigate without clicking.
for f in "$repo"/quickshell/* "$repo"/quickshell/.[a-z]*; do
    [ "$(basename "$f")" = shell.qml ] || ln -s "$f" "$W/tree/"
done
sed -e '0,/^import Quickshell$/s//import Quickshell\nimport Quickshell.Io\nimport "DCommon\/Common\/Contrast.js" as Contrast/' -e '$d' "$repo/quickshell/shell.qml" >"$W/tree/shell.qml"
cat >>"$W/tree/shell.qml" <<'Q'

    // The first frame after the route changes, for clickProbe(): how long it took and which large texts the page pane
    // draws in it (a page's title is the largest), with the opacity they are drawn with.
    QtObject {
        id: clickProbe
        property bool armed: false
        property bool listening: false
        property real routedAt: 0
        property var result: null
        readonly property string route: Router.route
        onRouteChanged: {
            if (!armed || routedAt !== 0)
                return;
            routedAt = Date.now();
            if (!listening)
                frameProbe.window().frameSwapped.connect(clickProbe, clickProbe.framed);
            listening = true;
        }
        // every frame for the first 1.5 s: [{ms, texts}] with each text's size, drawn opacity and y in the pane
        property var frames: []
        // when set, every frame's window is also written there as NNN.png
        property string grabDir: ""
        function pagesState(pane) {
            return Array.from(pane.children).filter(c => c.objectName.startsWith("kept:") || String(c).startsWith("QQuickLoader")).map(c => ({
                        "name": c.objectName || "page",
                        "visible": c.visible,
                        "opacity": c.opacity,
                        "scale": c.scale
                    }));
        }
        function snapshot() {
            const pane = frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "pagePane");
            const texts = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (String(item).startsWith("StyledText") && item.text !== "") {
                    let drawn = 1;
                    for (let i = item; i; i = i.parent)
                        drawn *= i.opacity ?? 1;
                    texts.push({
                        "text": String(item.text),
                        "size": item.font.pixelSize,
                        "opacity": drawn,
                        "y": item.mapToItem(pane, 0, 0).y
                    });
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(pane);
            return texts;
        }
        function framed() {
            // still listening from the last click: this frame comes before the new route
            if (routedAt === 0)
                return;
            const texts = snapshot();
            const ms = Date.now() - routedAt;
            const n = frames.length;
            const paneItem = frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "pagePane");
            frames.push({
                "ms": ms,
                "texts": texts.filter(t => t.y < 500),
                "pages": pagesState(paneItem)
            });
            if (grabDir !== "") {
                const path = grabDir + "/" + String(n).padStart(3, "0") + ".png";
                paneItem.grabToImage(r => r.saveToFile(path));
            }
            if (!result)
                result = {
                    "route": Router.route,
                    "ms": ms,
                    "texts": texts.filter(t => t.size >= Theme.fontSizeXXLarge)
                };
            if (ms > 1500) {
                frameProbe.window().frameSwapped.disconnect(clickProbe, clickProbe.framed);
                listening = false;
                armed = false;
            }
        }
    }

    // how far the side panel stood open in the same turn it opened: 1 without motion, 0 for one that slides in
    QtObject {
        id: panelProbe
        property real openedAt: -1
        readonly property string panel: Router.panel
        onPanelChanged: {
            if (panel !== "")
                Qt.callLater(panelProbe.look);
        }
        function look() {
            openedAt = frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "sidePanelHost")?.reveal ?? -1;
        }
    }

    // the full view's lyrics at every presented frame, for trackLyrics()
    QtObject {
        id: lyricsProbe
        property var samples: []
        property var scrolls: []
        property var list: null
        function scrolled() {
            scrolls.push(Math.round(list.contentY * 10) / 10);
        }
        property bool running: false
        onRunningChanged: {
            const swapped = frameProbe.window().frameSwapped;
            if (running)
                swapped.connect(lyricsProbe, lyricsProbe.sample);
            else
                swapped.disconnect(lyricsProbe, lyricsProbe.sample);
        }
        // how many rows are on the way to another color or size, or still lit after their time
        function changing(list) {
            const under = item => [item].concat(...Array.from(item.children).map(under));
            let count = 0;
            for (let i = 0; i < list.count; i++) {
                const line = list.itemAtIndex(i);
                if (!line)
                    continue;
                const parts = under(line).filter(item => item.layout?.part);
                const moving = parts.some(part => (part.scale !== 1 && part.scale !== PlayerMetrics.lyricsLineInactiveScale) || under(part).some(item => item.restShade !== undefined && String(item.restShade) !== String(part.restColor)));
                if (line.lingering || moving)
                    count++;
            }
            return count;
        }
        // the color each row's text has where no word fill covers it, by row; null for one that isn't laid out
        function colors(list) {
            return Array.from({
                "length": list.count
            }, (_, i) => {
                const line = list.itemAtIndex(i);
                const text = line ? frameProbe.firstIn(line, item => item.unfilledColor !== undefined) : null;
                return text ? String(text.unfilledColor) : null;
            });
        }
        function sample() {
            const root = frameProbe.window().contentItem;
            const pane = frameProbe.firstIn(root, i => i.visible && i.objectName === "fullLyrics");
            const player = frameProbe.firstIn(root, i => i.visible && i.objectName === "fullPlayer");
            const view = pane ? frameProbe.firstIn(pane, i => i.trackedCentre !== undefined) : null;
            if (!view || !player)
                return;
            const x = pane.mapToItem(root, 0, 0).x;
            const at = player.mapToItem(root, 0, 0).x;
            const list = frameProbe.firstIn(view, i => i.itemAtIndex !== undefined && i.visible);
            const middle = list ? list.contentY + list.height / 2 : 0;
            const row = list ? list.indexAt(list.width / 2, middle) : -1;
            const item = row >= 0 ? list.itemAtIndex(row) : null;
            samples.push({
                "centre": view.centreItem,
                "row": row,
                "offset": item ? item.y + item.height / 2 - middle : null,
                "changing": list ? changing(list) : 0,
                "colors": list ? colors(list) : [],
                "side": x < at ? "left" : "right",
                "width": view.width,
                "opacity": pane.shownOpacity,
                "drawn": list?.opacity ?? 0,
                "overlap": Math.min(x + pane.width, at + player.width) - Math.max(x, at)
            });
        }
    }

    // the karaoke rows at every presented frame, for trackKaraoke()
    QtObject {
        id: karaokeProbe
        property var samples: []
        property bool running: false
        onRunningChanged: {
            const swapped = frameProbe.window().frameSwapped;
            if (running)
                swapped.connect(karaokeProbe, karaokeProbe.sample);
            else
                swapped.disconnect(karaokeProbe, karaokeProbe.sample);
        }
        function sample() {
            const lines = frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "karaokeLines");
            if (!lines)
                return;
            const round = n => Math.round(n * 1000) / 1000;
            samples.push(JSON.stringify({
                "at": round(lines.controller.currentTime()),
                "rows": Array.from(lines.children).filter(i => i.place !== undefined && i.visible && i.item.kind === "line").map(i => [i.item.t, round(i.y), round(i.scale), round(i.opacity), i.lit])
            }));
        }
    }

    // ms between frames the window really presented: a stall shows as one long gap
    QtObject {
        id: frameProbe
        // the karaoke lines that glideHook watches, and whether their rows ever moved since the last reset
        property var glideHook: null
        property bool glided: false
        property int placed: 0
        // see karaokeWatchFade
        property real fadedAt: -1
        property var times: []
        property var target: null
        function window() {
            return windowLoader.item.contentItem.Window.window;
        }
        function swapped() {
            times.push(Date.now());
            if (tracked)
                samples.push(tracked());
            if (layout)
                layouts.push(layout());
        }
        // timedFrom and timed's newer actions count every frame of the window and of the menus it opens
        property bool every: false
        property var menus: []
        property var menuWindows: []
        property Timer menuTimer: Timer {
            interval: 20
            repeat: true
            onTriggered: {
                for (const menu of frameProbe.menus) {
                    // a destroyed menu has no children left
                    const w = Array.from(menu?.children ?? []).find(c => c.item)?.item?.contentItem?.Window.window;
                    if (w && frameProbe.menuWindows.indexOf(w) < 0) {
                        frameProbe.menuWindows.push(w);
                        w.frameSwapped.connect(frameProbe, frameProbe.swapped);
                    }
                }
            }
        }
        // the page's and its scrolling view's widths and the view's column count per frame
        property var layout: null
        property var layouts: []
        property real started: 0
        // the windows quietMs watches and when each last presented a frame
        property var watched: ({})
        property var lastFrame: ({})
        property var popups: []
        property int idleCount: 0
        property var idleTarget: null
        function idleFrame() {
            idleCount++;
        }
        // the open settings: inline in the main window, else the settings window's
        function settingsView() {
            return windowLoader.item?.inlineSettings ?? settingsLoader.item?.view ?? null;
        }
        // "settings" is the main window while the settings show inline there
        function windowOf(name) {
            return name === "settings" ? settingsView()?.Window.window ?? null : window();
        }
        // the settings window when it is apart from the main window
        function ownSettingsWindow() {
            const settings = windowOf("settings");
            return settings !== window() ? settings : null;
        }
        // the main window, the settings window and the open menus' popups
        function roots() {
            const out = [window().contentItem];
            const settings = ownSettingsWindow();
            if (settings?.visible)
                out.push(settings.contentItem);
            for (const menu of allMenus()) {
                const popup = menu.opened ? menu.children.find(c => c.item)?.item : null;
                if (popup?.contentItem)
                    out.push(popup.contentItem);
            }
            return out;
        }
        function rowArts() {
            const out = [];
            const walk = item => {
                if (!item || !item.visible || out.length > 1)
                    return;
                if (item.showsCover !== undefined && String(item.parent?.parent?.objectName) === "rowLead") {
                    out.push(item);
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(window().contentItem);
            return out;
        }
        function allMenus() {
            const out = [];
            const walk = item => {
                if (!item)
                    return;
                if (item.highlightIndex !== undefined && item.minimumWidth !== undefined && item.opened !== undefined)
                    out.push(item);
                for (const child of item.children)
                    walk(child);
            };
            walk(window().contentItem);
            walk(ownSettingsWindow()?.contentItem);
            return out;
        }
        // a menu built on its first open takes the focus as it opens
        function focusMoved() {
            const item = window().activeFocusItem;
            if (item?.highlightIndex !== undefined && item.minimumWidth !== undefined && menus.indexOf(item) < 0)
                menus.push(item);
        }
        function startTiming(target) {
            const route = parts().page;
            layout = () => [route?.width ?? 0, Router.pageScroll?.view?.width ?? 0, Router.pageScroll?.view?.columnCount ?? 0];
            layouts = [layout()];
            times = [];
            started = Date.now();
            target.frameSwapped.connect(frameProbe, frameProbe.swapped);
            frameProbe.target = target;
            menus = allMenus();
            menuWindows = [];
            menuTimer.start();
            window().activeFocusItemChanged.connect(frameProbe, frameProbe.focusMoved);
        }
        function stopTiming() {
            menuTimer.stop();
            window().activeFocusItemChanged.disconnect(frameProbe, frameProbe.focusMoved);
            target.frameSwapped.disconnect(frameProbe, frameProbe.swapped);
            for (const w of menuWindows) {
                try {
                    w.frameSwapped.disconnect(frameProbe, frameProbe.swapped);
                } catch (e) {
                    // the popup went with its menu
                }
            }
            layout = null;
        }
        // the actions timed and act share; true when ACTION is one of them
        function act(action, arg) {
            const tracks = () => PlayerService.query("tracks", {});
            switch (action) {
            case "forward":
                Router.forward();
                return true;
            case "next":
                PlayerService.next();
                return true;
            case "play":
                PlayerService.playTracks(tracks().slice(Number(arg), Number(arg) + 1), 0, {
                    "type": "tracks"
                });
                return true;
            case "prev":
                PlayerService.previous();
                return true;
            case "queueAdd":
                PlayerService.enqueue(tracks().slice(0, Number(arg)), true);
                return true;
            case "queueRemove":
                PlayerService.queueRemove(Number(arg));
                return true;
            case "queueMove":
                PlayerService.queueMove(Number(arg.split(" ")[0]), Number(arg.split(" ")[1]));
                return true;
            case "pane":
                if (Router.nowPlayingOpen)
                    Router.viewPanes = arg ? [arg] : [];
                else
                    Router.panel = arg;
                return true;
            case "libraryTab":
                SettingsData.libraryTab = arg;
                return true;
            case "railLabels":
                frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "navRail").toggleRailLabels();
                return true;
            case "prompt":
                Router.prompt(arg, "", arg, () => {});
                return true;
            case "playlistMenu":
                frameProbe.firstIn(frameProbe.window().contentItem, i => i.kind === "playlist" && i.extraTriggered !== undefined)?.extraTriggered(arg);
                return true;
            }
            return false;
        }
        property real t0: 0
        // the open menu and dialog sizes, one sample every few ms while one shows
        property var popupSamples: []
        property var shownMenu: null
        property var shownDialog: null
        // the width of a track row's title column (the Column whose first line is the title), 0 on other rows
        function titleWidthOf(row) {
            const title = row.track?.title;
            const find = item => {
                if (!item)
                    return 0;
                if (String(item).startsWith("QQuickColumn") && item.children.length > 0 && item.children[0].text === title)
                    return item.width;
                for (const child of item.children) {
                    const w = find(child);
                    if (w > 0)
                        return w;
                }
                return 0;
            };
            return title === undefined ? 0 : find(row);
        }
        // the Shelf of the home shelf of this type, null when none
        function homeShelf(type) {
            let shelf = null;
            const find = item => {
                if (!item || shelf)
                    return;
                if (item.modelData?.type === type && item.sourceComponent !== undefined) {
                    shelf = item.item;
                    return;
                }
                for (const child of item.children)
                    find(child);
            };
            find(Router.pageScroll?.view.contentItem);
            return shelf;
        }
        function firstIn(item, wanted) {
            if (wanted(item))
                return item;
            for (const child of item.children) {
                const found = firstIn(child, wanted);
                if (found)
                    return found;
            }
            return null;
        }
        property var shownPopup: null
        // how an open menu is drawn, in its popup's coordinates: up when it sits above its anchor, per row its top and its
        // opacity along the parents, and top and bottom of what the clipping items above the rows leave visible
        function menuShape(popup) {
            const content = popup.contentItem;
            const rows = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.entry !== undefined) {
                    rows.push(item);
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(content);
            if (rows.length === 0)
                return {};
            let top = null;
            let bottom = null;
            for (let i = rows[0].parent; i && i !== content; i = i.parent) {
                if (!i.clip)
                    continue;
                const r = i.mapToItem(content, 0, 0, i.width, i.height);
                top = top === null ? r.y : Math.max(top, r.y);
                bottom = bottom === null ? r.y + r.height : Math.min(bottom, r.y + r.height);
            }
            const round = v => Math.round(v * 10) / 10;
            return {
                "up": popup.upwards === true,
                "top": top === null ? null : round(top),
                "bottom": bottom === null ? null : round(bottom),
                "rows": rows.map(row => {
                    let opacity = 1;
                    for (let i = row; i && i !== content; i = i.parent)
                        opacity *= i.opacity;
                    return [round(row.mapToItem(content, 0, 0).y), Math.round(opacity * 1000) / 1000];
                })
            };
        }
        function sizeOf(kind) {
            if (kind === "menu") {
                const popup = shownMenu?.children.find(c => c.item)?.item;
                return popup ? Object.assign({
                    "kind": kind,
                    "t": Date.now(),
                    "w": popup.menuWidth,
                    "h": popup.menuHeight
                }, menuShape(popup)) : null;
            }
            const surface = shownDialog?.children.find(c => c.entryScale !== undefined);
            return surface ? {
                "kind": kind,
                "t": Date.now(),
                "w": surface.width,
                "h": surface.height,
                "scale": surface.scale
            } : null;
        }
        // a sample per frame the popup window or the main window presented, so a size that only existed between frames doesn't count
        function menuFrame() {
            const sample = sizeOf("menu");
            if (sample)
                popupSamples.push(sample);
        }
        function dialogFrame() {
            const sample = sizeOf("dialog");
            if (sample)
                popupSamples.push(sample);
        }
        // finds the open menu and dialog and listens to their windows' frames
        function samplePopups() {
            const root = window().contentItem;
            if (!shownMenu?.opened)
                shownMenu = firstIn(root, i => i.opened === true && i.highlightIndex !== undefined && i.minimumWidth !== undefined);
            if (!shownDialog?.overlayOpen)
                shownDialog = firstIn(root, i => i.overlayOpen === true && i.embedded === false);
            const popup = shownMenu?.children.find(c => c.item)?.item ?? null;
            if (popup?.contentItem?.Window.window && popup.contentItem.Window.window !== shownPopup) {
                shownPopup = popup.contentItem.Window.window;
                shownPopup?.frameSwapped.connect(frameProbe, frameProbe.menuFrame);
            }
        }
        property Timer popupTimer: Timer {
            interval: 2
            repeat: true
            onTriggered: frameProbe.samplePopups()
        }
        property var tracked: null
        property var samples: []
        function showing(item) {
            return item.visible ? [item].concat(...Array.from(item.children).map(showing)) : [];
        }
        // the moving parts of the main window, found by a property only they have
        function parts() {
            const all = [];
            const walk = item => {
                all.push(item);
                for (const child of item.children)
                    walk(child);
            };
            walk(window().contentItem);
            return {
                bar: all.find(i => i.barReveal !== undefined),
                host: all.find(i => i.fullWidth !== undefined),
                page: all.find(i => i.objectName === "pagePane")?.shown ?? null,
                card: all.find(i => i.sourcePos !== undefined),
                view: all.find(i => typeof i.entry === "number"),
                flight: all.find(i => i.objectName === "flight")
            };
        }
        // where the moving parts are now
        function sampler() {
            const p = parts();
            const panel = Array.from(p.host.children).find(c => c.sourceComponent !== undefined);
            // a cover's place in the window's body: x y width, or empty
            const place = item => {
                const at = item.mapToItem(p.card.parent, 0, 0);
                return {
                    x: at.x,
                    y: at.y,
                    w: item.width
                };
            };
            return () => {
                const host = p.host.mapToItem(p.card.parent, 0, 0);
                const bar = p.bar.mapToItem(p.card.parent, 0, 0);
                return {
                    bar: p.bar.y,
                    barShows: p.bar.visible,
                    barX: bar.x,
                    barY: bar.y,
                    barW: p.bar.width,
                    barH: p.bar.height,
                    host: p.host.width,
                    hostX: host.x,
                    hostY: host.y,
                    hostH: p.host.height,
                    kind: String(panel.item).split("_")[0],
                    panelFade: panel.opacity,
                    panelW: panel.width,
                    page: p.page.height,
                    pages: p.bar.parent.opacity,
                    card: p.card.visible,
                    cardX: p.card.x,
                    cardY: p.card.y,
                    cardW: p.card.width,
                    cardH: p.card.height,
                    remaining: p.card.remaining,
                    fullW: p.card.parent.width,
                    fullH: p.card.parent.height,
                    view: p.view.opacity,
                    flight: p.flight.item?.children[0] ? place(p.flight.item.children[0]) : null,
                    pill: p.bar.cover ? place(p.bar.cover) : null,
                    dest: p.view.item?.artItem?.visible ? place(p.view.item.artItem) : null
                };
            };
        }
    }

    // every notice the window showed, oldest first: a toast is gone again before a scenario's next poll
    Connections {
        id: noticeLog
        property var texts: []
        target: Router
        function onNoticeChanged() {
            if (Router.notice !== "")
                noticeLog.texts = noticeLog.texts.concat([Router.notice]);
        }
    }

    // for large.sh: the longest the interface thread stayed busy, and when a track list being loaded showed. A timer, as
    // a blocked thread presents no frame to count. Until begin() it times the load the window starts by itself.
    Timer {
        id: loadProbe
        property real started: 0
        property real last: 0
        property real longest: 0
        property int over50: 0
        property int expected: 0
        property int rested: 0
        property real firstMs: -1
        property real allMs: -1
        interval: 4
        repeat: true
        // from the start only for a scenario that asks, as the ticks would weigh on the others' frames
        running: Quickshell.env("HEADLESS_LOADPROBE") === "1"
        function begin(count) {
            started = last = Date.now();
            longest = 0;
            over50 = 0;
            expected = count;
            rested = 0;
            firstMs = allMs = -1;
            restart();
        }
        // the load the window starts by itself is timed from the moment it starts, which a tick can miss
        readonly property bool loading: CatalogService.tracksLoading
        onLoadingChanged: {
            if (running && loading && started === 0)
                started = last = Date.now();
        }
        onTriggered: {
            const now = Date.now();
            if (started === 0)
                return;
            longest = Math.max(longest, now - last);
            if (now - last > 50)
                over50++;
            last = now;
            const count = CatalogService.tracks.length;
            // more than the Test library holds
            if (firstMs < 0 && count > 100)
                firstMs = now - started;
            // a sort starts a turn after the load ends, so it has to be at rest for a few ticks
            rested = count >= expected && !CatalogService.tracksLoading && !CatalogService.ordering ? rested + 1 : 0;
            if (allMs < 0 && rested >= 5) {
                allMs = now - started;
            }
        }
    }

    IpcHandler {
        id: headlessTarget
        target: "headless"
        function loadStart(count: int): void {
            loadProbe.begin(count);
        }
        // "first all longest over50 count"; -1 for what hasn't happened yet
        function loadState(): string {
            return [loadProbe.firstMs, loadProbe.allMs, loadProbe.longest, loadProbe.over50, CatalogService.tracks.length].join(" ");
        }
        // only the frames from the first to the last one where a moving part moved: the wait for the move to start is
        // input latency, and a stray repaint before or after it would otherwise count that idle time as a gap
        function framesStart(): void {
            const sample = frameProbe.sampler();
            frameProbe.times = [];
            frameProbe.samples = [JSON.stringify(sample())];
            frameProbe.tracked = () => JSON.stringify(sample());
            frameProbe.target = frameProbe.window();
            frameProbe.target.frameSwapped.connect(frameProbe, frameProbe.swapped);
        }
        function framesStop(): string {
            frameProbe.target.frameSwapped.disconnect(frameProbe, frameProbe.swapped);
            frameProbe.tracked = null;
            const s = frameProbe.samples;
            const moved = frameProbe.times.map((_, i) => s[i + 1] !== s[i]);
            const t = frameProbe.times.slice(moved.indexOf(true), moved.lastIndexOf(true) + 1);
            return t.slice(1).map((x, i) => x - t[i]).join(" ");
        }
        // one JSON line per presented frame with where the moving parts are
        function trackStart(): void {
            const sample = frameProbe.sampler();
            frameProbe.samples = [];
            frameProbe.tracked = () => JSON.stringify(Object.assign({
                    t: Date.now()
                }, sample()));
            frameProbe.target = frameProbe.window();
            frameProbe.target.frameSwapped.connect(frameProbe, frameProbe.swapped);
        }
        // the number of samples; trackLines reads them in pages, since the runtime's IPC server drops a reply of more than about 200 kB
        function trackStop(): int {
            frameProbe.target.frameSwapped.disconnect(frameProbe, frameProbe.swapped);
            frameProbe.tracked = null;
            return frameProbe.samples.length;
        }
        function trackLines(from: int, count: int): string {
            return frameProbe.samples.slice(from, from + count).join("\n");
        }
        // the bar in window coordinates: x y width height
        function barRect(): string {
            const bar = frameProbe.parts().bar;
            const at = bar.mapToItem(null, 0, 0);
            return [at.x, at.y, bar.width, bar.height].map(Math.round).join(" ");
        }
        // the page fade under the floating player in window coordinates: x y width height; empty when it isn't showing
        function fadeRect(): string {
            const fade = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.fadeTo !== undefined && i.opacity > 0);
            if (!fade)
                return "";
            const at = fade.mapToItem(null, 0, 0);
            return [at.x, at.y, fade.width, fade.height].map(Math.round).join(" ");
        }
        // scrolls the page's view to its end
        function scrollToEnd(): void {
            const view = Router.pageScroll?.view;
            if (view)
                view.contentY = view.originY + Math.max(0, view.contentHeight - view.height);
        }
        // where the page's last row ends once it is scrolled to the end, in window coordinates, then 1 when the view rests at its end, else 0
        function listEnd(): string {
            const view = Router.pageScroll?.view;
            if (!view)
                return "";
            const bottom = view.mapToItem(null, 0, view.height).y;
            const atEnd = view.contentY - view.originY >= view.contentHeight - view.height - 1;
            return Math.round(bottom - Router.pageEndInset) + " " + (atEnd ? 1 : 0);
        }
        // the now-playing track info in window coordinates: x y width height, then the drawn text's width
        function stackRect(): string {
            const stack = frameProbe.showing(frameProbe.window().contentItem).find(i => i.textExtent !== undefined && i.items.some(t => t.type === "title"));
            const at = stack.mapToItem(null, 0, 0);
            return [at.x, at.y, stack.width, stack.height, stack.textExtent].map(Math.round).join(" ");
        }
        function viewOpen(): bool {
            return Router.nowPlayingOpen;
        }
        function go(page: string): void {
            Router.go(page);
        }
        function open(page: string, id: string): void {
            Router.go(page, id);
        }
        function back(): void {
            Router.back();
        }
        function route(): string {
            return Router.route;
        }
        // the library list and every enabled library's catalog have arrived: nothing is in flight to the daemon
        function catalogLoaded(): bool {
            return CatalogService.librariesLoaded && !CatalogService.tracksLoading && CatalogService.libraries.every(l => !l.enabled || CatalogService.albumLibraries[l.id] === true);
        }
        function panel(): string {
            return Router.panel;
        }
        function panelOpenedAt(): real {
            return panelProbe.openedAt;
        }
        function offset(): real {
            const view = Router.pageScroll?.view;
            return view ? Math.max(0, view.contentY - view.originY) : 0;
        }
        // whether the page's scrolling view rests at its end
        function nowPlaying(): bool {
            return Router.nowPlayingOpen;
        }
        // the pane the full view shows, the last opened of two: "lyrics", "queue" or ""
        function viewPane(): string {
            return Router.viewPane;
        }
        // every pane the full view shows, the last opened last: "queue lyrics"
        function viewPanes(): string {
            return Router.shownViewPanes.join(" ");
        }
        // whether an open pane covers the full view's player, so Escape closes it first
        function viewCovers(): bool {
            return Router.viewPaneCovers;
        }
        // which of the lyrics and queue toggles inside the item with that objectName are on: "Lyrics Queue"
        function togglesOn(objectName: string): string {
            const host = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            return !host ? "" : ["lyrics", "queue"].map(id => frameProbe.firstIn(host, i => i.visible && i.id_ === id && i.checked === true)).filter(b => b).map(b => b.Accessible.name).join(" ");
        }
        // "X Y W H" of the full view's cover in window coordinates, "" while it is hidden or the view is closed
        function viewArt(): string {
            const view = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.artItem !== undefined && i.ambientReach !== undefined);
            const art = view?.artItem;
            if (!art || !art.visible || art.opacity < 1)
                return "";
            const p = art.mapToItem(frameProbe.window().contentItem, 0, 0);
            return [p.x, p.y, art.width, art.height].map(Math.round).join(" ");
        }
        function entry(index: int): void {
            Router.openEntry(Router.navEntries[index]);
        }
        function expand(on: bool): void {
            if (on)
                Router.openNowPlaying();
            else
                Router.nowPlayingOpen = false;
        }
        function searchEverything(): void {
            Router.searchEverything();
        }
        function focused(): string {
            return String(frameProbe.window()?.activeFocusItem ?? "");
        }
        function focusObject(): string {
            return frameProbe.window()?.activeFocusItem?.objectName ?? "";
        }
        // whether the focus is on the item with that objectName or inside it
        function focusWithin(objectName: string): bool {
            let item = frameProbe.window()?.activeFocusItem ?? null;
            while (item && item.objectName !== objectName)
                item = item.parent;
            return item !== null;
        }
        function focusItem(objectName: string): void {
            frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName)?.forceActiveFocus(Qt.TabFocusReason);
        }
        function focusSearch(): void {
            Router.pageSearch?.forceActiveFocus();
        }
        function focusRole(): int {
            return Router.pageScroll?.view.Window.activeFocusItem?.Accessible.role ?? 0;
        }
        // pins a playlist to the navigation, or unpins it, without navigating: a layout write
        function togglePin(id: string): void {
            if (UiConfig.isPinned("playlist", id))
                UiConfig.removeEntry("playlist", id);
            else
                UiConfig.pin("playlist", id, "Pinned");
        }
        // shows a page in the navigation, as a service that pins its own page does
        function pinPage(page: string): void {
            UiConfig.pin("page", page);
        }
        function deletePlaylist(id: string): void {
            Router.deletePlaylist(id);
        }
        // a message nobody asked for, as a finished download's
        function toast(text: string): void {
            Router.notify(text);
        }
        // a new custom page as the first navigation entry, open in edit mode with no history
        function editFirstView(): void {
            pinFirst("view", "");
            Router.openEntry(Router.navEntries[0]);
            Router.editing = true;
        }
        // pins an item as the first navigation entry without navigating; the view target "" makes a new custom page.
        // Returns its id.
        function pinFirst(kind: string, target: string): string {
            const id = kind === "view" && target === "" ? UiConfig.saveView("First", "albums", {}) : target;
            UiConfig.pin(kind, id, "First");
            const first = e => e.kind === kind && e.target === id;
            UiConfig.setNavigation(UiConfig.navigation.filter(first).concat(UiConfig.navigation.filter(e => !first(e))));
            return id;
        }
        // shows exactly these pages in the navigation, in this order: ui navPages "home tracks albums"
        function navPages(pages: string): void {
            const shown = pages.split(" ");
            const at = e => e.kind === "page" ? shown.indexOf(e.target) : -1;
            const list = UiConfig.navigation.map(e => Object.assign({}, e, {
                        "hidden": at(e) < 0
                    }));
            UiConfig.setNavigation(list.filter(e => !e.hidden).sort((a, b) => at(a) - at(b)).concat(list.filter(e => e.hidden)));
        }
        // removes the first navigation entry without navigating
        function unpinFirst(): void {
            const e = Router.navEntries[0];
            UiConfig.removeEntry(e.kind, e.target);
        }
        // removes the stored list's first entry, shown first or not
        function unpinStoredFirst(): void {
            const e = UiConfig.navigation[0];
            UiConfig.removeEntry(e.kind, e.target);
        }
        // hides or removes the last navigation entry without navigating; Search can't be hidden and stands last, so it is skipped
        function unpinLast(): void {
            const shown = UiConfig.shownNavigation.filter(n => !(n.kind === "page" && n.target === "search"));
            const e = shown[shown.length - 1];
            if (e.kind === "page")
                UiConfig.setNavigation(UiConfig.navigation.map(n => n.key === e.key ? Object.assign({}, n, {
                    "hidden": true
                }) : n));
            else
                UiConfig.removeEntry(e.kind, e.target);
        }
        // changes the stored navigation entry of a page: navPatch collection '{"hidden":true,"label":"Music"}'
        function navPatch(page: string, json: string): void {
            UiConfig.setNavigation(UiConfig.navigation.map(e => e.kind === "page" && e.target === page ? Object.assign({}, e, JSON.parse(json)) : e));
        }
        function openLast(): void {
            Router.openEntry(Router.navEntries[Router.navEntries.length - 1]);
        }
        function albumId(title: string): string {
            return PlayerService.query("albums", {}).find(a => a.title === title)?.id ?? "";
        }
        function artistId(name: string): string {
            return PlayerService.query("artists", {}).find(a => a.name === name)?.id ?? "";
        }
        function shortcutFree(sequence: string): bool {
            return Shortcuts.problem("searchPage", sequence) === "";
        }
        function searchText(): string {
            return Router.pageSearch?.text ?? "";
        }
        // the dialog holding the keyboard focus while closed, "" for none
        function closedDialogFocus(): string {
            for (let item = Router.pageScroll?.view.Window.activeFocusItem ?? null; item; item = item.parent) {
                if (item.embedded === false && item.opened === false)
                    return String(item);
            }
            return "";
        }
        // the item with the keyboard focus lies wholly inside the page's view
        function focusInView(): bool {
            const view = Router.pageScroll?.view ?? null;
            const item = view?.Window.activeFocusItem ?? null;
            if (!item)
                return false;
            const top = item.mapToItem(view, 0, 0).y;
            return top >= 0 && top + item.height <= view.height;
        }
        // the item with the keyboard focus: its accessible name, else its type
        function focusName(): string {
            const item = Router.pageScroll?.view.Window.activeFocusItem ?? null;
            return item ? item.Accessible.name || String(item).replace(/[_(].*/, "") : "";
        }
        // every row that shows: in a group, and rounded by where it sits on screen. One line per fault.
        function cornerFaults(): string {
            const faults = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.isSettingsRow === true && item.parent?.isSettingsGroup !== true)
                    faults.push("outside a group: " + item.title);
                if (item.isSettingsGroup === true) {
                    const rows = Array.from(item.children).filter(c => c.visible && c.isSettingsRow === true).sort((a, b) => a.y - b.y);
                    rows.forEach((row, i) => {
                        const top = i === 0 ? Theme.groupedListOuterRadius : Theme.groupedListInnerRadius;
                        const bottom = i === rows.length - 1 ? Theme.groupedListOuterRadius : Theme.groupedListInnerRadius;
                        if (row.topRadius !== top || row.bottomRadius !== bottom)
                            faults.push("corners of " + row.title + ": " + row.topRadius + "/" + row.bottomRadius + ", wanted " + top + "/" + bottom);
                    });
                }
                for (const child of item.children)
                    walk(child);
            };
            // from the window's root item: dialogs move there, next to the content item
            walk(frameProbe.windowOf("settings")?.contentItem);
            return faults.join("\n");
        }
        // one line per home shelf: type, shown or hidden, item count and the item ids
        function shelves(): string {
            const out = [];
            const walk = item => {
                if (!item)
                    return;
                if (item.modelData?.type !== undefined && item.sourceComponent !== undefined) {
                    // shelves name their content differently: items, tiles (speed dial) or genres (chips)
                    const items = item.item?.items ?? item.item?.tiles ?? item.item?.genres ?? [];
                    const name = item.modelData.type === "suggested" ? "suggested:" + item.modelData.options.shelf : item.modelData.type;
                    out.push([name, item.visible ? "shown" : "hidden", items.length, items.map(i => i.id ?? i.name ?? i).join(",")].join(" "));
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(Router.pageScroll?.view.contentItem);
            return out.join("\n");
        }
        // the first line "WIDTH HEIGHT LAYOUT" of the home shelf of this type, then a line per drawn tile or row: "KIND X Y W H
        // TITLE RANK VALUE" relative to the shelf (a track row's rank and its sort value or play count at the end, 0 and "" on the others)
        // "X Y": the middle of the row of this rank in the home shelf of this type, relative to the window, "" when none
        function shelfRowPoint(type: string, rank: int): string {
            const shelf = frameProbe.homeShelf(type);
            let found = null;
            const walk = item => {
                if (!item || found || !item.visible)
                    return;
                if (item.rank === rank && item.width > 0) {
                    found = item;
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(shelf);
            const p = found ? found.mapToItem(null, found.width / 2, found.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        function shelfBoxes(type: string): string {
            const shelf = frameProbe.homeShelf(type);
            if (!shelf)
                return "";
            const out = [[Math.round(shelf.width), Math.round(shelf.height), shelf.layout, Math.round(shelf.mapToItem(null, 0, 0).y)].join(" ")];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                const name = String(item).split("_")[0];
                if (["MediaTile", "TrackRow", "MediaRow"].indexOf(name) >= 0 && item.width > 0) {
                    const p = item.mapToItem(shelf, 0, 0);
                    const it = item.track ?? item.item;
                    out.push([name, p.x, p.y, item.width, item.height, (it?.title ?? it?.name ?? "").replace(/ /g, "_"), item.rank ?? 0, (item.sortText || ((item.columnSpecs?.length ?? 0) > 0 ? UiConfig.infoText(it, ["playCount"], {}) : "")).replace(/ /g, "_"), frameProbe.titleWidthOf(item)].map(v => typeof v === "number" ? Math.round(v) : v).join(" "));
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(shelf);
            return out.join("\n");
        }
        // one line per home shelf that takes room: "ID Y HEIGHT waiting|filled", Y relative to the page
        function shelfGeometry(): string {
            const out = [];
            const page = Router.pageScroll?.view.contentItem;
            const walk = item => {
                if (!item)
                    return;
                if (item.modelData?.type !== undefined && item.sourceComponent !== undefined) {
                    const shelf = item.item;
                    if (item.visible && shelf)
                        out.push([item.modelData.id, Math.round(item.mapToItem(page, 0, 0).y), Math.round(item.height), shelf.waiting === true ? "waiting" : "filled"].join(" "));
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(page);
            return out.join("\n");
        }
        // forgets what Home's online shelves were told, so the next ones wait for the service
        function forgetHomeShelves(): void {
            OnlineCatalogService._homeShelves = ({});
        }
        // shows these suggestions as if the daemon had answered recs.home with them
        function suggestions(json: string): void {
            RecommendationService._answer = JSON.parse(json);
            RecommendationService.loaded = true;
            RecommendationService._apply();
        }
        // asks the daemon again for what the shelves of Home read from the play history
        function refreshStats(): void {
            StatsService._refreshStats();
        }
        // the libraries the online catalog features see: {catalog, recommendations, explore} as lists of library ids
        function onlineLibraries(): string {
            const ids = list => list.map(l => l.id);
            return JSON.stringify({
                "catalog": ids(OnlineCatalogService.catalogLibraries),
                "recommendations": ids(OnlineCatalogService.recommendationLibraries),
                "explore": ids(OnlineCatalogService.exploreLibraries)
            });
        }
        // what the UI holds of a library's account: {favorites: track ids, albums and songs: the counts of the library
        // page's subtitle, albumIds, playlists: names, mixes: names in the last Mixes for you shelf}
        function accountView(library: string): string {
            const mine = list => list.filter(i => i.library === library);
            const mixes = OnlineCatalogService.knownHomeShelf(library, "mixes");
            return JSON.stringify({
                "favorites": mine(CatalogService.favoriteTrackList).map(t => t.id).sort(),
                "albums": mine(PlayerService.albums).length,
                "albumIds": mine(PlayerService.albums).map(a => a.id).sort(),
                "songs": Phrases.libraryTrackCount(library),
                "playlists": mine(PlayerService.playlists).map(p => p.name).sort(),
                "mixes": (mixes?.items ?? []).map(i => i.playlist?.name ?? "")
            });
        }
        // what the track menu's Start radio entry does
        function startRadio(library: string, id: string, title: string): void {
            OnlineCatalogService.startRadio({
                "library": library,
                "id": id,
                "title": title
            });
        }
        // the number of visible items of the main window and its dialogs labelled `label` (text, title or tooltip),
        // not counting those inside one
        function mainShown(label: string): int {
            let n = 0;
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.text === label || item.title === label || item.tooltipText === label) {
                    n++;
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return n;
        }
        // clicks the row labelled `label` of an open picker sheet in the main window; true when one was pressed
        function pickMain(label: string): bool {
            let hit = null;
            const walk = item => {
                if (!item || !item.visible || hit)
                    return;
                if (item.modelData?.label === label && typeof item.clicked === "function") {
                    hit = item;
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            hit?.clicked();
            return hit !== null;
        }
        // every shown entry, whether or not the window folds some into Library
        function shownEntries(): string {
            return UiConfig.shownNavigation.map(e => e.kind + ":" + e.target).join(" ");
        }
        // writes the settings now, as a window closing does; a restart right after a change would lose it to the save delay
        function flushSettings(): void {
            SettingsData.flush();
        }
        function navEntries(): string {
            return Router.navEntries.map(e => e.kind + ":" + e.target).join(" ");
        }
        // "MODE FORM RAIL": how the navigation shows (rail, top or bottom), the bar's form (inline, inlineIcons, stacked
        // or stackedIcons, "-" with a rail) and the rail (narrow, wide, over while it lies open over the page, moving
        // in between, "-" without one)
        function nav(): string {
            const w = windowLoader.item;
            const bar = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && (i.objectName === "topNavigation" || i.objectName === "bottomNavigation"));
            const r = frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "navRail");
            const rail = !w.railNav ? "-" : r.mix === 0 ? "narrow" : r.mix < 1 ? "moving" : r.over ? "over" : "wide";
            return [w.navMode, bar?.form ?? "-", rail].join(" ");
        }
        // "X Y" of the middle of each entry of the shown rail or bar, in the navigation's order
        function navSpots(): string {
            const main = frameProbe.window().contentItem;
            const nav = frameProbe.firstIn(main, i => i.visible && ["topNavigation", "bottomNavigation", "railDestinations"].indexOf(i.objectName) >= 0);
            const spots = [];
            const walk = item => {
                if (item.modelData !== undefined && item.index !== undefined) {
                    const p = item.mapToItem(null, item.width / 2, item.height / 2);
                    spots[item.index] = Math.round(p.x) + " " + Math.round(p.y);
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            if (nav)
                walk(nav);
            return spots.join("\n");
        }
        function titleBars(on: bool): void {
            SettingsData.windowTitleBars = on;
        }
        // the time, then the middle of every lyrics line as drawn on screen, top to bottom
        function lyricsRows(): string {
            const rows = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.layout?.part)
                    rows.push(item.mapToItem(null, 0, item.height / 2).y);
                for (const child of item.children)
                    walk(child);
            };
            walk(windowLoader.item?.contentItem);
            return Date.now() + " " + rows.sort((a, b) => a - b).join(" ");
        }
        // "CURRENT MIDDLE OFFSET WIDTH" of the lyrics that show: the current line's row, the row in the middle of the list,
        // how far below the middle that row's own middle is, and the list's width
        function lyricsPlace(): string {
            const view = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.trackedCentre !== undefined);
            const list = view ? frameProbe.firstIn(view, i => i.itemAtIndex !== undefined && i.visible) : null;
            if (!list)
                return "";
            const middle = list.contentY + list.height / 2;
            const row = list.indexAt(list.width / 2, middle);
            const item = list.itemAtIndex(row);
            return [view.centreItem, row, item ? Math.round(item.y + item.height / 2 - middle) : 9999, Math.round(list.width)].join(" ");
        }
        // "FOLLOWING CENTRE OFFSET ROWS T": whether the lyrics that show follow playback, the row they are to be on, how far
        // its middle is off the middle of the list (none when it has no row), how many rows there are and when it starts
        function lyricsOff(): string {
            const view = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.trackedCentre !== undefined);
            const list = view ? frameProbe.firstIn(view, i => i.itemAtIndex !== undefined && i.visible) : null;
            if (!list)
                return "";
            const item = list.itemAtIndex(view.trackedCentre);
            const off = item ? Math.round(item.y + item.height / 2 - list.contentY - list.height / 2) : "none";
            return [view.following, view.trackedCentre, off, list.count, view.items[view.trackedCentre]?.t ?? -1].join(" ");
        }
        // shows that lyrics result (JSON) for the current track as if the daemon had sent it; "" for one still loading
        function lyricsEvent(json: string): void {
            const [library, id] = [PlayerService.current.library, PlayerService.current.id];
            PlayerService._applyLyrics({
                "library": library,
                "id": id,
                "state": json === "" ? "loading" : "ready",
                "result": json === "" ? null : JSON.parse(json)
            });
        }
        // records the full view's lyrics once a frame until stopped; lyricsTrack gives the samples: the side of the player
        // they are on, their width, the opacity they are drawn with, how far they reach over the player, the current line's
        // row, the row in the middle and how far that is off it, and how many rows are changing their color or size,
        // and each row's text color
        function trackLyrics(on: bool): void {
            if (on)
                lyricsProbe.samples = [];
            lyricsProbe.running = on;
        }
        function lyricsTrack(): string {
            return JSON.stringify(lyricsProbe.samples);
        }
        // records where the full view's lyrics are scrolled to whenever that changes, until stopped; lyricsScroll gives the
        // positions
        function trackScroll(on: bool): void {
            const pane = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === "fullLyrics");
            const list = pane ? frameProbe.firstIn(pane, i => i.itemAtIndex !== undefined && i.visible) : null;
            if (on) {
                lyricsProbe.scrolls = [list?.contentY];
                list?.contentYChanged.connect(lyricsProbe, lyricsProbe.scrolled);
            } else {
                list?.contentYChanged.disconnect(lyricsProbe, lyricsProbe.scrolled);
            }
            lyricsProbe.list = on ? list : null;
        }
        function lyricsScroll(): string {
            return JSON.stringify(lyricsProbe.scrolls);
        }
        // records the karaoke rows once a frame until stopped; karaokeTrack gives a page of the samples as JSON lines: the
        // position and per line its start, y, scale, opacity and whether it is lit
        function trackKaraoke(on: bool): void {
            if (on)
                karaokeProbe.samples = [];
            karaokeProbe.running = on;
        }
        function karaokeTrack(from: int, count: int): string {
            return karaokeProbe.samples.slice(from, from + count).join("\n");
        }
        // the texts of the lines lit together, and every drawn part's text, scale and whether it is inside the list, as JSON
        function lyricsSung(): string {
            let view = null;
            const find = item => {
                if (!item || view)
                    return;
                if (item.trackedCentre !== undefined && item.visible)
                    view = item;
                for (const child of item.children)
                    find(child);
            };
            find(windowLoader.item?.contentItem);
            if (!view)
                return "{}";
            const kids = item => [item].concat(...Array.from(item.children).map(kids));
            const list = kids(view).find(i => i.itemAtIndex !== undefined);
            const parts = {};
            for (const item of kids(list)) {
                if (!item.layout?.part || !item.visible)
                    continue;
                const top = item.mapToItem(list, 0, 0).y;
                parts[item.layout.part.x] = [Math.round(item.scale * 100) / 100, top >= -0.5 && top + item.height <= list.height + 0.5];
            }
            return JSON.stringify({
                "sung": view.currentRows.map(i => view.items[i].text ?? view.items[i].kind),
                "parts": parts,
                "height": Math.round(list.height)
            });
        }
        // gives the lyrics menu that reply of lyrics.choices (JSON) as the daemon's, until the track's lyrics change
        function lyricsReply(json: string): void {
            const kids = item => [item].concat(...Array.from(item.children).map(kids));
            kids(frameProbe.window().contentItem).find(i => i.sources !== undefined && i.fetchKey !== undefined && i.fetchKey !== "")?.take(JSON.parse(json));
        }
        // the lyrics view's centred line and its source menu, as JSON; points are in window coordinates
        function lyricsMenu(): string {
            let view = null;
            const walk = item => {
                if (!item || view)
                    return;
                if (item.trackedCentre !== undefined && item.visible)
                    view = item;
                for (const child of item.children)
                    walk(child);
            };
            walk(windowLoader.item?.contentItem);
            if (!view)
                return "{}";
            const centre = (item => ({
                        "t": item.t,
                        "text": item.text
                    }))(view.items[view.centreItem] ?? {});
            const kids = item => [item].concat(...Array.from(item.children).map(kids));
            const point = item => {
                const p = item.mapToItem(null, item.width / 2, item.height / 2);
                return [Math.round(p.x), Math.round(p.y)];
            };
            const button = kids(view).find(i => i.iconName === "more_vert");
            const follow = kids(view).find(i => i.iconName === "my_location" && i.visible);
            const menu = kids(view).find(i => i.sources !== undefined && i.opened !== undefined);
            const popup = menu?.opened ? menu.children.find(c => c.item)?.item : null;
            const rows = {};
            const inside = popup?.contentItem ? kids(popup.contentItem) : [];
            for (const row of inside)
                if (row.entry?.id !== undefined && row.entry?.divider !== true && row.height > 0)
                    rows[row.entry.id] = point(row);
            const slider = inside.find(i => i.isDragging !== undefined && i.stepBy !== undefined);
            const end = ratio => {
                const p = slider.mapToItem(null, slider.handleWidth / 2 + (slider.width - slider.handleWidth) * ratio, slider.height / 2);
                return [Math.round(p.x), Math.round(p.y)];
            };
            const reset = inside.find(i => i.iconName === "restart_alt");
            const infos = {};
            for (const row of inside) {
                const info = row.entry?.info ? kids(row).find(i => i.iconName === "info" && i.visible) : null;
                if (info)
                    infos[row.entry.id] = {
                        "at": point(info),
                        "text": row.entry.info,
                        "description": kids(row).find(i => i.Accessible.role === Accessible.MenuItem)?.Accessible.description ?? ""
                    };
            }
            const tips = inside.filter(i => i.shown === true && i.hoverArea !== undefined && i.text).map(i => i.text);
            return JSON.stringify({
                "infos": infos,
                "tips": tips,
                "centre": centre,
                "button": button ? point(button) : null,
                "follow": follow ? point(follow) : null,
                "open": menu?.opened === true,
                "offset": PlayerService.lyricsOffset,
                "width": popup ? popup.menuWidth : 0,
                "highlight": menu?.model[menu.highlightIndex]?.id ?? null,
                "rows": rows,
                "slider": slider ? {
                    "value": slider.value,
                    "start": end(0),
                    "end": end(1)
                } : null,
                "reset": reset?.visible ? point(reset) : null
            });
        }
        // how many views hold the daemon's lyrics lookup
        function lyricsWatchers(): int {
            return DaemonBridge.watchers.lyrics ?? 0;
        }
        function karaoke(on: bool): void {
            if (on) {
                Router.openKaraoke();
                watchGlide(40);
            } else {
                Router.karaokeOpen = false;
            }
        }
        // notes the position at which the karaoke line starting at T begins its fade to the sung color; karaokeFadedAt
        // prints it, -1 before that
        function karaokeWatchFade(t: string): void {
            frameProbe.fadedAt = -1;
            const lines = frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "karaokeLines");
            const line = lines ? Array.from(lines.children).find(i => i.place !== undefined && i.item.t === Number(t)) : null;
            const text = line ? frameProbe.firstIn(line, i => i.sungAmount !== undefined) : null;
            const part = text?.parent;
            part?.sungSoonChanged.connect(() => {
                if (frameProbe.fadedAt < 0 && part.sungSoon)
                    frameProbe.fadedAt = lines.controller.currentTime();
            });
        }
        function karaokeFadedAt(): string {
            return String(frameProbe.fadedAt);
        }
        // latches frameProbe.glided when the karaoke lines turn on their row motion, once their view exists
        function watchGlide(tries: int): void {
            const main = frameProbe.window().contentItem;
            const lines = frameProbe.firstIn(main, i => i.objectName === "karaokeLines");
            if (!lines) {
                if (tries > 0)
                    Qt.callLater(() => watchGlide(tries - 1));
                return;
            }
            if (frameProbe.glideHook === lines)
                return;
            frameProbe.glideHook = lines;
            lines.placesChanged.connect(() => frameProbe.placed++);
            lines.movesChanged.connect(() => {
                if (lines.moves)
                    frameProbe.glided = true;
            });
        }
        function karaokeGlideReset(): void {
            frameProbe.glided = false;
            frameProbe.placed = 0;
        }
        // how many times the karaoke rows were placed again since karaokeGlideReset
        function karaokePlaced(): int {
            return frameProbe.placed;
        }
        // whether the karaoke rows were set to move since karaokeGlideReset: "true" or "false"
        function karaokeGlided(): string {
            return String(frameProbe.glided);
        }
        // the karaoke view as JSON, {} while it is closed: whether it covers the full view, its message, the colors of
        // its background, the least contrast of sung text, of the current line's words to come (ready), of the lines to come
        // (waiting) and of the lines gone by (past), the voice lighting each side (-1 for none), the
        // voices' names, the time of each lyric event (cues), the lines' area and per shown line its role (0 the current
        // one, 1 to 3 the next ones, -1 and -2 the previous), side (-1 start, 1 end, 0 centred), kind, text, start,
        // whether it is lit as one being sung, its scale, the box its text is drawn in ([x, y, width, height] in window coordinates), how far its first row is filled (0 to
        // 1) and how far it has turned to its sung color (sungAmount)
        function karaokeState(): string {
            const main = frameProbe.window().contentItem;
            const view = frameProbe.firstIn(main, i => i.objectName === "karaoke" && i.openness !== undefined);
            const lines = view?.visible ? frameProbe.firstIn(view, i => i.objectName === "karaokeLines") : null;
            if (!lines)
                return "{}";
            const under = item => [item].concat(...Array.from(item.children).map(under));
            const least = colors => Math.min(...colors.map(c => Contrast.worstRatio(c, lines.colors.grounds)));
            const rows = Array.from(lines.children).filter(i => i.place !== undefined && i.visible && i.place?.shown).map(row => {
                const drawn = under(row).filter(i => i.edge !== undefined && i.modelData?.segments !== undefined);
                const boxes = drawn.map(i => {
                    const a = i.mapToItem(main, 0, 0);
                    const b = i.mapToItem(main, i.width, i.height);
                    return [Math.min(a.x, b.x), a.y, Math.max(a.x, b.x), b.y];
                });
                const box = boxes.length === 0 ? null : [Math.min(...boxes.map(b => b[0])), Math.min(...boxes.map(b => b[1])), Math.max(...boxes.map(b => b[2])), Math.max(...boxes.map(b => b[3]))];
                // where each marker stands, as a share of its row of glyphs from the left
                const markers = drawn.map(i => [i, under(i).find(c => c.objectName === "lyricsMarker")]).filter(m => m[1]).map(m => Math.round(m[1].mapToItem(m[0], m[1].width / 2, 0).x / m[0].width * 1000) / 1000);
                return {
                    "markers": markers,
                    "role": row.role,
                    "side": row.side,
                    "lit": row.lit,
                    "scale": Math.round(row.scale * 1000) / 1000,
                    "kind": row.item.kind,
                    "text": row.item.text ?? "",
                    "t": row.item.t,
                    "sungAmount": drawn.length > 0 ? (drawn[0].sungAmount ?? null) : null,
                    "box": box ? [box[0], box[1], box[2] - box[0], box[3] - box[1]].map(Math.round) : null,
                    "fill": drawn.length > 0 ? Math.max(0, Math.min(1, drawn[0].edge + drawn[0].feather)) : null
                };
            }).sort((a, b) => a.role - b.role);
            const area = lines.mapToItem(main, 0, 0);
            const background = frameProbe.firstIn(view, i => i.objectName === "karaokeBackground");
            return JSON.stringify({
                "covers": view.covers,
                "background": background ? [String(background.startColor), String(background.endColor)] : [],
                "message": view.message,
                "ready": lines.visible,
                "contrast": {
                    "sung": least(lines.colors.sung.concat([lines.colors.together])),
                    "ready": least([lines.colors.ready]),
                    "waiting": least([lines.colors.waiting]),
                    "past": least(lines.colors.past.concat([lines.colors.pastTogether]))
                },
                "singing": lines.singing,
                "voices": lines.voices.map(v => v.name),
                "cues": lines.controller.cueTimes.map(c => c.t),
                "area": [area.x, area.y, lines.width, lines.height].map(Math.round),
                "rows": rows
            });
        }
        // timed(ACTION, ARG): starts recording every presented frame, then does the navigation in the same call, so a
        // build that blocks the window shows as a long wait before the first frame. ACTION: go PAGE | open "PAGE ID" |
        // back | expand true|false count up to the last frame in which a moving part moved; act's actions (forward,
        // next, prev, queueAdd N, queueRemove I, queueMove "FROM TO", pane lyrics|queue, libraryTab NAME, railLabels,
        // prompt TITLE) count every frame of the window and its menus. queueAdd puts the first N tracks after
        // the current one; pane shows that pane in the full view when it is open, else in the panel beside the
        // page; prompt opens a text prompt dialog
        function timed(action: string, arg: string): void {
            if (["go", "open", "back", "expand"].indexOf(action) < 0) {
                frameProbe.every = true;
                frameProbe.tracked = null;
                frameProbe.startTiming(frameProbe.window());
                frameProbe.t0 = Date.now();
                frameProbe.act(action, arg);
                return;
            }
            frameProbe.every = false;
            const sample = frameProbe.sampler();
            const all = [];
            const walk = item => {
                all.push(item);
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            const loaders = all.find(i => i.objectName === "pagePane").children.filter(c => c.sourceComponent !== undefined);
            frameProbe.tracked = () => JSON.stringify([sample(), loaders.map(l => [l.opacity, l.scale, l.visible, String(l.item)])]);
            frameProbe.samples = [frameProbe.tracked()];
            frameProbe.startTiming(frameProbe.window());
            frameProbe.t0 = Date.now();
            switch (action) {
            case "go":
                Router.go(arg);
                break;
            case "open":
                Router.go(arg.split(" ")[0], arg.split(" ")[1]);
                break;
            case "back":
                Router.back();
                break;
            case "expand":
                if (arg === "true")
                    Router.openNowPlaying();
                else
                    Router.nowPlayingOpen = false;
                break;
            }
        }
        // the ms from timed() to the first frame, then between the frames after it; the pause after the last one is not a gap
        function timedStop(): string {
            frameProbe.stopTiming();
            frameProbe.tracked = null;
            if (frameProbe.every) {
                // timedFrom has no t0: its action comes later, from the scenario
                const t = (frameProbe.t0 ? [frameProbe.t0] : []).concat(frameProbe.times.slice().sort((a, b) => a - b));
                return t.slice(1).map((x, i) => x - t[i]).join(" ");
            }
            // up to the last frame in which something moved: a timer firing later repaints the idle window unchanged
            const s = frameProbe.samples;
            const moved = frameProbe.times.map((_, i) => s[i + 1] !== s[i]);
            const t = [frameProbe.t0].concat(frameProbe.times.slice(0, moved.lastIndexOf(true) + 1));
            return t.slice(1).map((x, i) => x - t[i]).join(" ");
        }
        // timedFrom(WINDOW): records like timed, without acting: main, or settings for the settings window. The scenario
        // acts (click, pointer, wtype) and calls timedStop, whose gaps start at the first frame.
        function timedFrom(window: string): void {
            frameProbe.every = true;
            frameProbe.tracked = null;
            frameProbe.t0 = 0;
            frameProbe.startTiming(frameProbe.windowOf(window));
        }
        function clickProbeGrab(dir: string): void {
            clickProbe.grabDir = dir;
        }
        // clickProbeStart(): the next route change is recorded, whatever causes it (a click)
        function clickProbeStart(): void {
            clickProbe.result = null;
            clickProbe.frames = [];
            clickProbe.routedAt = 0;
            clickProbe.armed = true;
        }
        // enterCount(): how many page enter animations the window has started
        function enterCount(): int {
            return frameProbe.firstIn(frameProbe.window().contentItem, i => i.objectName === "pagePane").enterCount;
        }
        // clickProbeResult(): JSON {route, ms, texts: [{text, size, opacity}]} of the first frame after the route changed,
        // "" before it came
        function clickProbeResult(): string {
            return clickProbe.result ? JSON.stringify(clickProbe.result) : "";
        }
        // clickProbeFrames(): JSON [{ms, texts: [{text, size, opacity, y}]}] of every frame from the route change on, for 1.5 s
        function clickProbeFrames(): string {
            return JSON.stringify(clickProbe.frames);
        }
        // the ms since the last frame of the recording, or since it started
        function sinceFrame(): int {
            const last = frameProbe.times.length ? Math.max(...frameProbe.times) : frameProbe.t0 || frameProbe.started;
            return Date.now() - last;
        }
        // how often the page's width, its scrolling view's width and the view's column count changed during the
        // recording: "page view columns"
        function timedLayouts(): string {
            const l = frameProbe.layouts;
            const changes = k => l.filter((x, i) => i > 0 && x[k] !== l[i - 1][k] && x[k] > 0 && l[i - 1][k] > 0).length;
            return changes(0) + " " + changes(1) + " " + changes(2);
        }
        // quietMs(WINDOW): ms since that window (main or settings) or a menu popup opened from it last presented a frame,
        // -1 when the window doesn't exist. The first call starts watching, so session.sh makes it before a scenario runs.
        function mainScroll(): string {
            return String(Math.round(Router.pageScroll?.view?.contentY ?? -1));
        }
        function mainScrollTo(y: string): void {
            const view = Router.pageScroll?.view;
            if (view)
                view.contentY = Number(y);
        }
        function miniQueueScroll(y: string): void {
            const list = frameProbe.firstIn(miniLoader.item.contentItem, i => i.objectName === "miniQueueList");
            if (list)
                list.contentY = list.originY + Number(y);
        }
        function addCurrent(playlist: string): void {
            PlaylistService.addToPlaylist(playlist, [PlayerService.current]);
        }
        // the mini player: {shown, built, mainShown, panel, picker, focus, holds, lyricsWatchers, width, height}
        function miniState(): string {
            const mini = miniLoader.item;
            const find = name => mini ? frameProbe.firstIn(mini.contentItem, i => i.visible && i.objectName === name) : null;
            let focus = mini?.contentItem.Window.window?.activeFocusItem ?? null;
            while (focus && focus.objectName === "")
                focus = focus.parent;
            return JSON.stringify({
                "shown": mini?.visible ?? false,
                "built": mini !== null,
                "mainShown": windowLoader.item?.visible ?? false,
                "panel": mini?.panel ?? "",
                "queueY": Math.round(find("miniQueueList")?.contentY ?? -1),
                "focusInPicker": (() => {
                        const popup = find("miniPicker");
                        const item = mini?.contentItem.Window.window?.activeFocusItem;
                        if (!popup || !item)
                            return false;
                        const at = item.mapToItem(popup, 0, 0);
                        return at.x >= 0 && at.y >= 0 && at.x + item.width <= popup.width + 1 && at.y + item.height <= popup.height + 1;
                    })(),
                "picker": find("miniPicker")?.enabled === true && find("miniPicker").opacity === 1,
                "focus": focus?.objectName ?? "",
                "playEnabled": find("miniPlay")?.enabled ?? false,
                "focusText": mini?.contentItem.Window.window?.activeFocusItem?.Accessible.name ?? "",
                "holds": PlayerService._positionHolds,
                "lyricsWatchers": DaemonBridge.watchers.lyrics ?? 0,
                "width": mini?.width ?? 0,
                "height": mini?.height ?? 0
            });
        }
        // "X Y W H" in mini player window coordinates of the first visible item with that objectName, or else that
        // accessible name or text; empty when none shows
        function miniRect(name: string): string {
            const root = miniLoader.item?.contentItem;
            if (!root)
                return "";
            const hit = frameProbe.firstIn(root, i => i.visible && i.objectName === name) ?? frameProbe.firstIn(root, i => i.visible && i.width > 0 && (i.Accessible.name === name || i.text === name));
            if (!hit)
                return "";
            const p = hit.mapToItem(root, 0, 0);
            return [p.x, p.y, hit.width, hit.height].map(Math.round).join(" ");
        }
        function quietMs(window: string): int {
            const w = frameProbe.windowOf(window);
            if (!w)
                return -1;
            if (frameProbe.watched[window] !== w) {
                frameProbe.watched[window] = w;
                frameProbe.lastFrame[window] = Date.now();
                w.frameSwapped.connect(() => {
                    frameProbe.lastFrame[window] = Date.now();
                });
            }
            // a popup is its own window: its frames count too, and one seen for the first time just opened
            for (const menu of frameProbe.allMenus()) {
                const popup = menu.opened ? menu.children.find(c => c.item)?.item?.contentItem?.Window.window : null;
                // opened, with its window still on the way
                if (menu.opened && !popup)
                    return 0;
                if (!popup || frameProbe.popups.indexOf(popup) >= 0)
                    continue;
                frameProbe.popups.push(popup);
                frameProbe.lastFrame.popup = Date.now();
                popup.frameSwapped.connect(() => {
                    frameProbe.lastFrame.popup = Date.now();
                });
            }
            return Date.now() - Math.max(frameProbe.lastFrame[window], frameProbe.lastFrame.popup ?? 0);
        }
        // idleStart(WINDOW) and idleStop(): the frames the main (or settings) window presented in between
        function idleStart(window: string): void {
            frameProbe.idleCount = 0;
            frameProbe.idleTarget = frameProbe.windowOf(window);
            frameProbe.idleTarget.frameSwapped.connect(frameProbe, frameProbe.idleFrame);
        }
        function idleStop(): int {
            frameProbe.idleTarget.frameSwapped.disconnect(frameProbe, frameProbe.idleFrame);
            return frameProbe.idleCount;
        }
        // act(ACTION, ARG): one of timed's newer actions, untimed
        function act(action: string, arg: string): bool {
            return frameProbe.act(action, arg);
        }
        // JSON array of shape width over cover width for every shown cover placeholder (an accent shape, no art)
        function placeholderRatios(): string {
            const out = [];
            const shapeIn = item => {
                for (const child of item.children) {
                    if (child.visible && child.pathData !== undefined)
                        return child;
                    const found = shapeIn(child);
                    if (found)
                        return found;
                }
                return null;
            };
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.showsCover !== undefined && item.handoff !== undefined && !item.showsCover && item.width > 0) {
                    const shape = shapeIn(item);
                    if (shape)
                        out.push(Math.round(shape.width / item.width * 100) / 100);
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            for (const root of frameProbe.roots())
                walk(root);
            return JSON.stringify(out);
        }
        // covers(): one line per visible cover with a kind, "KIND SHEETS STACK X Y W H TITLE" in window points: KIND is the
        // cover's own word (track, single, album, playlist), STACK where its sheets peek out (top, end or none)
        function covers(): string {
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.coverKind !== undefined && item.sheets !== undefined && item.width > 0) {
                    const p = item.mapToItem(null, 0, 0);
                    out.push([item.coverKind, item.sheets, item.stack, ...[p.x, p.y, item.width, item.height].map(Math.round), item.item?.title ?? item.item?.name ?? ""].join(" "));
                }
                for (const child of item.children)
                    walk(child);
            };
            for (const root of frameProbe.roots())
                walk(root);
            return out.join("\n");
        }
        // tiles(): one line per visible tile, "KIND X Y W H SURFACE_TOP INSET TITLE" in window points: SURFACE_TOP is where
        // its hover surface starts below the tile's top, INSET the distance its cover keeps to the surface's sides
        function tiles(): string {
            const out = [];
            const coverOf = item => {
                if (item.coverKind !== undefined && item.sheets !== undefined)
                    return item;
                for (const child of item.children) {
                    const found = coverOf(child);
                    if (found)
                        return found;
                }
                return null;
            };
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.stackGap !== undefined && item.artSize !== undefined && item.width > 0) {
                    const p = item.mapToItem(null, 0, 0);
                    out.push([coverOf(item)?.coverKind, ...[p.x, p.y, item.width, item.height, item.topInset, item.artSize > 0 ? (item.width - item.artSize) / 2 : 0].map(v => Math.round(v * 100) / 100), item.item?.title ?? item.item?.name ?? ""].join(" "));
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            for (const root of frameProbe.roots())
                walk(root);
            return out.join("\n");
        }
        // props(TYPE, PROP): JSON array of PROP over the visible items of the main and settings windows and the open
        // menus whose type name starts with TYPE, or with ".NAME" that have a property NAME. A PROP ending in "*" is
        // multiplied along the item's parents (opacity* is the opacity it is drawn with).
        function props(type: string, prop: string): string {
            const name = prop.replace(/\*$/, "");
            const along = prop.endsWith("*");
            const wanted = type.startsWith(".") ? i => i[type.slice(1)] !== undefined : i => String(i).startsWith(type);
            const out = [];
            const value = item => {
                if (!along)
                    return item[name];
                let v = 1;
                for (let i = item; i; i = i.parent)
                    v *= i[name] ?? 1;
                return v;
            };
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (wanted(item))
                    out.push(value(item));
                for (const child of item.children)
                    walk(child);
            };
            for (const root of frameProbe.roots())
                walk(root);
            return JSON.stringify(out);
        }
        // JSON array of PROP over the rows of the open menus; PROP* as in props
        function menuRows(prop: string): string {
            const name = prop.replace(/\*$/, "");
            const out = [];
            for (const menu of frameProbe.allMenus()) {
                const popup = menu.opened ? menu.children.find(c => c.item)?.item : null;
                const walk = item => {
                    if (!item || !item.visible)
                        return;
                    if (item.entry !== undefined) {
                        let v = item[name];
                        if (prop.endsWith("*"))
                            for (let i = item.parent; i; i = i.parent)
                                v *= i[name] ?? 1;
                        out.push(v);
                        return;
                    }
                    for (const child of item.children)
                        walk(child);
                };
                walk(popup?.contentItem);
            }
            return JSON.stringify(out);
        }
        // "INSET RADIUS" at window point X Y of the main (or settings) window: the largest DPressFeedback inset there, and
        // the corner radius of the innermost pressable control under the point that carries one
        function pressAt(x: real, y: real, window: string): string {
            let inset = 0;
            let radius = -1;
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.pressedInset !== undefined && item.control) {
                    const p = item.mapFromItem(null, x, y);
                    if (p.x >= 0 && p.y >= 0 && p.x <= item.width && p.y <= item.height) {
                        inset = Math.max(inset, item.inset);
                        radius = item.control.radius ?? -1;
                    }
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.windowOf(window).contentItem);
            return (Math.round(inset * 100) / 100) + " " + (Math.round(radius * 100) / 100);
        }
        // the smallest scale an item at window point X Y of the main (or settings) window is drawn with, its parents' included
        function scaleAt(x: real, y: real, window: string): real {
            let least = 1;
            const walk = (item, scale) => {
                if (!item || !item.visible)
                    return;
                const s = scale * item.scale;
                const p = item.mapFromItem(null, x, y);
                if (p.x >= 0 && p.y >= 0 && p.x <= item.width && p.y <= item.height)
                    least = Math.min(least, s);
                for (const child of item.children)
                    walk(child, s);
            };
            walk(frameProbe.windowOf(window).contentItem, 1);
            return Math.round(least * 1000) / 1000;
        }
        function popupsStart(): void {
            frameProbe.popupSamples = [];
            frameProbe.shownMenu = null;
            frameProbe.shownDialog = null;
            frameProbe.shownPopup = null;
            frameProbe.target = frameProbe.window();
            frameProbe.target.frameSwapped.connect(frameProbe, frameProbe.dialogFrame);
            frameProbe.popupTimer.start();
        }
        function popupsStop(): string {
            frameProbe.popupTimer.stop();
            frameProbe.target.frameSwapped.disconnect(frameProbe, frameProbe.dialogFrame);
            try {
                frameProbe.shownPopup?.frameSwapped.disconnect(frameProbe, frameProbe.menuFrame);
            } catch (e) {
                // the popup went with its menu
            }
            return frameProbe.popupSamples.map(s => JSON.stringify(s)).join("\n");
        }
        // the first showing tile of `kind` (album, artist, playlist) titled `title`, any when `title` is empty: "X Y ID
        // TITLE" with the centre of its art in window coordinates, "" when none shows
        function tilePoint(kind: string, title: string): string {
            const root = frameProbe.window().contentItem;
            const pane = frameProbe.firstIn(root, i => i.objectName === "pagePane");
            const area = pane.mapToItem(null, 0, 0, pane.width, pane.height - Router.pageEndInset);
            const at = i => i.mapToItem(null, i.width / 2, i.artSize !== undefined ? i.artSize / 2 : i.height / 2);
            const tile = frameProbe.firstIn(root, i => {
                if (!i.visible || i.width <= 0 || !(String(i).startsWith("MediaTile") || String(i).startsWith("MediaRow")) || i.kind !== kind || !i.item?.id || (title !== "" && (i.item.title ?? i.item.name) !== title))
                    return false;
                const c = at(i);
                return c.x > area.x && c.x < area.x + area.width && c.y > area.y && c.y < area.y + area.height;
            });
            const p = tile ? at(tile) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) + " " + tile.item.id + " " + (tile.item.title ?? tile.item.name) : "";
        }
        // the same for the library row's button of a list (albums, artists, playlists, tracks, favorites)
        function rowButtonPoint(kind: string): string {
            const button = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.width > 0 && i.objectName === "libraryRowButton" && i.modelData?.kind === kind);
            const p = button ? button.mapToItem(null, button.width / 2, button.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // the centre of the first showing track row in window coordinates: "X Y", "" when none
        function trackPoint(): string {
            const row = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.width > 0 && String(i).startsWith("TrackRow"));
            const p = row ? row.mapToItem(null, row.width / 2, row.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // one line "TITLE|X Y W H|GRIP|LX|LY" per showing track row, top to bottom, in window points: the row, 1 when its
        // number is a drag grip, and the middle of its number cell
        function trackRows(): string {
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (String(item).startsWith("TrackRow") && item.width > 0) {
                    const p = item.mapToItem(null, 0, 0);
                    const lead = frameProbe.firstIn(item, i => i.objectName === "rowLead");
                    const l = lead ? lead.mapToItem(null, lead.width / 2, lead.height / 2) : null;
                    out.push({
                        "y": p.y,
                        "line": (item.track?.title ?? "") + "|" + [p.x, p.y, item.width, item.height].map(Math.round).join(" ") + "|" + (item.gripped ? 1 : 0) + "|" + (l ? Math.round(l.x) : "-") + "|" + (l ? Math.round(l.y) : "-")
                    });
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return out.sort((u, v) => u.y - v.y).map(r => r.line).join("\n");
        }
        // the same for the lowest track row shown whole in the page's scrolling view
        function lowestTrackPoint(): string {
            const win = frameProbe.window();
            const view = Router.pageScroll?.view;
            const area = view ? view.mapToItem(null, 0, 0, view.width, view.height) : Qt.rect(0, 0, win.width, win.height);
            let best = null;
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.width > 0 && String(item).startsWith("TrackRow")) {
                    const p = item.mapToItem(null, item.width / 2, item.height / 2);
                    if (p.y + item.height / 2 <= area.y + area.height && (!best || p.y > best.y))
                        best = p;
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(win.contentItem);
            return best ? Math.round(best.x) + " " + Math.round(best.y) : "";
        }
        // "header X" then one "LIBRARY X" per showing track row: the window x of the header cell labelled `label` and of
        // each row's cell for the info line `line`
        function columnXs(label: string, line: string): string {
            const root = frameProbe.window().contentItem;
            const out = [];
            const head = frameProbe.firstIn(root, i => i.visible && i.width > 0 && i.label === label && i.key !== undefined && i.align !== undefined);
            if (head)
                out.push("header " + Math.round(head.mapToItem(null, 0, 0).x));
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (String(item).startsWith("TrackRow") && item.width > 0) {
                    const cell = frameProbe.firstIn(item, i => i.visible && i.modelData?.line === line);
                    if (cell)
                        out.push((item.track?.library ?? "") + " " + Math.round(cell.mapToItem(null, 0, 0).x));
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(root);
            return out.join("\n");
        }
        // one line "X Y W H" per visible item of the main window whose accessible name or text is `label`, in tree order,
        // relative to the window: the rail entry before the tile of the same name
        // the first two track rows' covers are emptied and get their item back with a picture still on its way from
        // url, as a reused row does
        function coverGap(url: string): void {
            for (const art of frameProbe.rowArts()) {
                const item = art.item;
                art.item = null;
                art.imageUrl = url;
                art.item = item;
            }
        }
        // "SHOWS STATUS X Y W H" of each of those two covers
        function coverStates(): string {
            return frameProbe.rowArts().map(art => {
                const image = art.children.find(c => c.retainWhileLoading !== undefined);
                const p = art.mapToItem(null, 0, 0);
                return [art.showsCover ? 1 : 0, image.status === Image.Loading ? "loading" : image.status, ...[p.x, p.y, art.width, art.height].map(Math.round)].join(" ");
            }).join("\n");
        }
        function namedAll(label: string): string {
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                // a button's own text label doesn't count again
                if (item.width > 0 && (item.Accessible.name === label || (item.Accessible.name === "" && item.text === label && !String(item).startsWith("StyledText")))) {
                    const p = item.mapToItem(null, 0, 0);
                    out.push([p.x, p.y, item.width, item.height].map(Math.round).join(" "));
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return out.join("\n");
        }
        // one line "X Y W H" per visible item of the main window with that objectName, in tree order, relative to the window
        function rects(objectName: string): string {
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.objectName === objectName) {
                    const p = item.mapToItem(null, 0, 0);
                    out.push([p.x, p.y, item.width, item.height].map(Math.round).join(" "));
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return out.join("\n");
        }
        // "X Y": the centre of the first visible text of the main window that reads `label`, "" when none
        function textPoint(label: string): string {
            const item = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.width > 0 && i.opacity > 0 && i.text === label);
            const p = item ? item.mapToItem(null, item.width / 2, item.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // "X Y": the centre of the first visible item named `label` inside the first visible item with that objectName, "" when none
        function namedUnder(objectName: string, label: string): string {
            const root = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            const item = root ? frameProbe.firstIn(root, i => i.visible && i.width > 0 && (i.Accessible.name === label || i.text === label)) : null;
            const p = item ? item.mapToItem(null, item.width / 2, item.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // "X Y": the centre of the drag handle inside the first visible item with that objectName, "" when none
        function handleUnder(objectName: string): string {
            const root = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            const item = root ? frameProbe.firstIn(root, i => i.visible && i.width > 0 && i.Accessible.description === "Drag to reorder") : null;
            const p = item ? item.mapToItem(null, item.width / 2, item.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // how many of the welcome page's cover tiles show art
        function welcomeArts(): int {
            let n = 0;
            const walk = item => {
                if (!item)
                    return;
                if (String(item.objectName).startsWith("welcomeCover-") && item.showsArt === true)
                    n++;
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return n;
        }
        // one line "caption X Y W H showsArt" per visible Speed dial tile, relative to the window
        function dialTiles(): string {
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.caption !== undefined && item.showsArt !== undefined) {
                    const p = item.mapToItem(null, 0, 0);
                    out.push([item.caption, Math.round(p.x), Math.round(p.y), Math.round(item.width), Math.round(item.height), item.showsArt].join(" "));
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return out.join("\n");
        }
        // the navigation entry that shows as selected: "kind:target", "" when none
        function navLit(): string {
            const e = Router.navEntries[Router.navIndex];
            return e ? e.kind + ":" + e.target : "";
        }
        // the first visible page tint: "shown HSV-saturation", "" when none
        function tint(): string {
            const item = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && String(i).startsWith("PageTint"));
            return item ? "shown " + item.tint.hsvSaturation.toFixed(2) : "";
        }
        // which object the visible tile titled TITLE is, so a scenario sees it replaced
        function tileObject(title: string): string {
            const tile = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && String(i).startsWith("MediaTile") && i.item?.title === title);
            return tile ? String(tile) : "";
        }
        // the titles of the visible tiles that carry the playing plate, separated by ";"
        function playingTiles(): string {
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (String(item).startsWith("MediaTile") && item.playing && item.color.a > 0)
                    out.push(item.item?.title ?? item.item?.name);
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return out.join(";");
        }
        // the largest horizontal offset of the page's visible carousels
        function carouselX(): real {
            const lists = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (String(item).startsWith("DHorizontalList"))
                    lists.push(item);
                for (const child of item.children)
                    walk(child);
            };
            walk(Router.pageScroll?.view.contentItem);
            return Math.max(-1, ...lists.map(l => Math.round(l.contentX - l.originX)));
        }
        // the title of the tile or row at the top of the page's list or grid once the page's header is scrolled away, "" when none
        function topItem(): string {
            const view = Router.pageScroll?.view;
            const row = view ? view.itemAt(view.contentX + view.width / 4, Math.max(view.contentY, view.originY + (view.headerItem?.height ?? 0)) + 4) : null;
            const it = row?.track ?? row?.item ?? row?.modelData ?? null;
            return it ? it.title ?? it.name ?? "" : "";
        }
        // "X Y W H" of the first visible detail hero (an album's cover and facts) relative to the window, "" when none
        function heroRect(): string {
            const hero = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && String(i).startsWith("DetailHero"));
            const p = hero ? hero.mapToItem(null, 0, 0) : null;
            return p ? [p.x, p.y, hero.width, hero.height].map(Math.round).join(" ") : "";
        }
        // the app setting `name` as JSON
        function prefValue(name: string): string {
            return JSON.stringify(SettingsData[name]);
        }
        // the notices this window showed, one per line
        function notices(): string {
            return noticeLog.texts.join("\n");
        }
        // true while the Settings window has the focus, which is where notices show
        function settingsFocused(): bool {
            return Router.settingsFocused;
        }
        // removes one queue entry the way a queue row's Remove does: at once, with the Undo toast
        // removes a playlist's first track the way its row's Remove does: at once, with the Undo toast
        function removeFirstFromPlaylist(id: string): void {
            Router.removeFromPlaylist(id, [0], PlaylistService.playlist(id).items.slice(0, 1).map(t => t));
        }
        function removeFromQueue(index: int): void {
            Router.removeFromQueue([index]);
        }
        // sets SettingsData[name] to the JSON value; names SettingsData doesn't have are ignored
        function pref(name: string, json: string): void {
            if (name in SettingsData)
                SettingsData[name] = JSON.parse(json);
        }
        // the state before the daemon's library list arrives: no libraries, not loaded
        function forgetLibraries(): void {
            CatalogService.libraries = [];
            CatalogService.librariesLoaded = false;
        }
        function reloadLibraries(): void {
            CatalogService.refreshLibraries(true);
        }
        // The track list on screen as JSON: its column header's height and cells (window points, "text" the drawn
        // title's edges, "cut" when the title doesn't fit) and the title, artist, album and length of its first row.
        function trackHeader(): string {
            const root = frameProbe.window().contentItem;
            const list = frameProbe.firstIn(root, i => i.visible && String(i).startsWith("TrackList_"));
            if (!list)
                return "";
            const at = item => Math.round(item.mapToItem(root, 0, 0).x);
            const cells = [];
            let row = null;
            let strip = 0;
            const walk = (item, visit) => {
                if (!item || !item.visible || item.opacity === 0)
                    return;
                visit(item);
                for (const child of item.children)
                    walk(child, visit);
            };
            walk(list, item => {
                if (item.sortRequested !== undefined && item.labelColor !== undefined) {
                    const label = frameProbe.firstIn(item, i => i.text === item.label && i.elide !== undefined);
                    const p = item.mapToItem(root, 0, 0);
                    cells.push({"key": item.key, "label": item.label, "x": Math.round(p.x), "r": Math.round(p.x + item.width), "y": Math.round(p.y + item.height / 2),
                        "textX": at(label), "textR": at(label) + Math.round(label.width), "cut": label.width + 0.5 < label.implicitWidth});
                    if (item.key === "title" || item.parent?.measure !== undefined)
                        strip = Math.max(strip, Math.round(item.parent.height));
                }
                if (!row && String(item).startsWith("TrackRow_"))
                    row = item;
            });
            const texts = [];
            if (row)
                walk(row, item => {
                    if (item.text !== undefined && item.elide !== undefined && item.text !== "")
                        texts.push({"text": String(item.text), "x": at(item), "r": at(item) + Math.round(item.width)});
                });
            const top = list.view.headerItem;
            const track = row?.track ?? {};
            return JSON.stringify({"columns": list.columns, "sortMenu": list.sortMenu, "x": at(list), "r": at(list) + Math.round(list.width), "height": strip,
                "top": top ? Math.round(top.height) : 0, "cells": cells, "texts": texts,
                "track": {"title": track.title ?? "", "artist": track.artist ?? "", "album": track.album ?? ""}});
        }
        // "X Y W H enabled" of the first visible item with that objectName, in the main window then the settings
        // window, relative to that window's top-left corner; "" when none shows
        function rect(objectName: string): string {
            const wanted = i => i.visible && i.objectName === objectName;
            const main = frameProbe.window().contentItem;
            let root = main;
            let hit = frameProbe.firstIn(main, wanted);
            if (!hit) {
                root = frameProbe.windowOf("settings")?.contentItem;
                hit = root ? frameProbe.firstIn(root, wanted) : null;
            }
            if (!hit)
                return "";
            const p = hit.mapToItem(root, 0, 0);
            return [p.x, p.y, hit.width, hit.height].map(Math.round).join(" ") + " " + hit.enabled;
        }
        // the layout box of every visible transport button of the main window, "name x y w h" per line, in window
        // coordinates and ignoring the button's own scale: a press that moves or resizes a neighbour shows here
        function transportBoxes(): string {
            const root = frameProbe.window().contentItem;
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.baseWidth !== undefined) {
                    const p = item.parent.mapToItem(root, item.x, item.y);
                    out.push([item.objectName || "button", p.x, p.y, item.width, item.height].map(v => typeof v === "number" ? Math.round(v * 100) / 100 : v).join(" "));
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(root);
            return out.join(";");
        }
        // "X Y": the centre of the first visible item of the main window whose tooltip is `label`, "" when none
        function pagePoint(label: string): string {
            const item = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.width > 0 && i.tooltipText === label);
            const p = item ? item.mapToItem(null, item.width / 2, item.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // the open menu's entries as JSON [{id, text, enabled, on, description}], on for a checked or active one, "[]" when none is open
        function menuEntries(): string {
            const menu = frameProbe.allMenus().find(m => m.opened);
            return JSON.stringify((menu?.model ?? []).filter(e => !e.divider).map(e => ({
                        id: e.id ?? "",
                        text: e.text ?? "",
                        enabled: e.enabled !== false,
                        on: e.checked === true || e.active === true,
                        description: e.description ?? ""
                    })));
        }
        // "X Y W H" of the open menu's card in window points, "" when none is open
        function menuBox(): string {
            const menu = frameProbe.allMenus().find(m => m.opened);
            const popup = menu?.children.find(c => c.item)?.item;
            const card = popup ? frameProbe.firstIn(popup.contentItem, i => i.objectName === "menuCard") : null;
            return card ? [card.x, card.y, card.width, card.height].map(Math.round).join(" ") : "";
        }
        // "X Y W H" in window points of the first visible item with that objectName in the open menu, "" when none
        function menuRect(objectName: string): string {
            const popup = frameProbe.allMenus().find(m => m.opened)?.children.find(c => c.item)?.item;
            const hit = popup ? frameProbe.firstIn(popup.contentItem, i => i.visible && i.objectName === objectName) : null;
            const p = hit?.mapToItem(popup.contentItem, 0, 0);
            return p ? [p.x, p.y, hit.width, hit.height].map(Math.round).join(" ") : "";
        }
        // menus on screen, closing ones included: a closing menu's window covers the app and takes the next click
        function menusShown(): int {
            return frameProbe.allMenus().filter(m => m.opened || m.t > 0).length;
        }
        // runs the entry of the open menu with this text as a click does; false when none is open or enabled
        function menuTrigger(label: string): bool {
            const menu = frameProbe.allMenus().find(m => m.opened);
            const i = (menu?.model ?? []).findIndex(e => e.text === label && e.enabled !== false);
            if (i < 0)
                return false;
            menu.trigger(i);
            return true;
        }
        // like pagePoint for a button with a text, such as the snackbar's
        function buttonPoint(label: string): string {
            const item = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.width > 0 && i.text === label && typeof i.clicked === "function");
            const p = item ? item.mapToItem(null, item.width / 2, item.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // the visible track rows as JSON, top to bottom: title, and in window points the [left, right] of the kept mark (null
        // for none), the library badge and the duration's text, and the left of every column
        function rowEnds(): string {
            const root = frameProbe.window().contentItem;
            const kids = item => item.visible ? [item].concat(...Array.from(item.children).map(kids)) : [];
            const span = (item, width) => {
                const left = item.mapToItem(root, item.effectiveHorizontalAlignment === Text.AlignLeft ? 0 : item.width - width, 0).x;
                return [left, left + width].map(Math.round);
            };
            return JSON.stringify(kids(root).filter(i => i.actionTracks !== undefined && i.track && i.width > 0).map(row => {
                const all = kids(row);
                const mark = all.find(i => String(i).startsWith("TransferMark"));
                const badge = all.find(i => String(i).startsWith("LibraryBadge"));
                const time = all.find(i => /^[0-9]+:[0-9]{2}$/.test(i.text ?? ""));
                return {
                    "title": row.track.title,
                    "y": row.mapToItem(root, 0, 0).y,
                    "mark": mark ? span(mark, mark.width) : null,
                    "badge": badge ? span(badge, badge.width) : null,
                    "time": time ? span(time, time.implicitWidth) : null,
                    "columns": all.filter(i => i.modelData?.line !== undefined).map(i => Math.round(i.mapToItem(root, 0, 0).x))
                };
            }).sort((a, b) => a.y - b.y));
        }
        // the screen point of the nth visible track row (page, queue or shelf) of that title, "" when none
        function rowPoint(title: string, n: int): string {
            const hits = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if ((item.actionTracks !== undefined || item.qid !== undefined) && item.track?.title === title && item.width > 0)
                    hits.push(item);
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            const hit = hits[n < 0 ? hits.length + n : n];
            const p = hit ? hit.mapToItem(null, hit.width / 2, hit.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        function showDetails(title: string): void {
            Router.showDetails("track", PlayerService.query("tracks", {}).find(t => t.title === title));
        }
        // the visible rating bar of the open page: its stars, or -1 when none shows
        function ratingShown(): int {
            const bar = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.blocker !== undefined && typeof i.rated === "function");
            return bar ? bar.rating : -1;
        }
        function rate(stars: int): bool {
            const bar = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.blocker !== undefined && typeof i.rated === "function");
            bar?.rated(stars);
            return bar !== null;
        }
        // what the window shows as playing: the current track, loading, the queue's ids and index, the context
        function pickState(): string {
            return JSON.stringify({
                "key": PlayerService.currentKey,
                "title": PlayerService.current?.title ?? "",
                "loading": PlayerService.loading,
                "pending": PlayerService.current?.pending === true,
                "state": PlayerService.playing ? "playing" : "other",
                "position": PlayerService.livePosition(),
                "queue": PlayerService.queue.map(t => t.library + ":" + t.id),
                "index": PlayerService.queueIndex,
                "context": PlayerService.playContext.type + ":" + (PlayerService.playContext.id ?? "")
            });
        }
        function playlistId(name: string): string {
            return PlaylistService.playlists.find(p => p.name === name)?.id ?? "";
        }
        // an add by hand, as a drop on the playlist makes it; tracks: ids of the library, joined by commas
        function addToPlaylist(id: string, library: string, tracks: string): void {
            PlayerService.addToPlaylist(id, tracks.split(",").map(t => ({
                        "library": library,
                        "id": t
                    })));
        }
        function playPlaylist(id: string): void {
            PlayerService.playPlaylist(id, false);
        }
        function loadPlaylist(id: string): void {
            PlaylistService.loadPlaylist(id);
        }
        // the playlist's track ids in order, "" while its tracks aren't loaded
        function playlistOrder(id: string): string {
            return (PlaylistService.playlist(id)?.items ?? []).map(t => t.id).join(",");
        }
        // a drag of the first track to the end
        function moveFirstLast(id: string): void {
            const n = PlaylistService.playlist(id).items.length;
            PlaylistService.reorderPlaylist(id, Array.from({
                length: n
            }, (_, i) => (i + 1) % n));
        }
        // whether the settings window's switch labelled `label` is on: 1, 0, or -1 when none shows
        function toggleOn(label: string): int {
            const row = frameProbe.firstIn(frameProbe.windowOf("settings")?.contentItem, i => i.visible && i.text === label && i.checked !== undefined);
            return row ? (row.checked ? 1 : 0) : -1;
        }
        function customize(surface: string): void {
            Router.customize(surface);
        }
        function settings(page: string): void {
            Router.openSettings(page);
        }
        // Add source as Home's empty state and a service's Log in card ask for it; KIND "" lets the dialog ask
        function addLibrary(kind: string): void {
            Router.addLibrary(kind);
        }
        // the open settings sub-page's title in the header, "" on a page's main view
        function settingsSub(): string {
            return frameProbe.settingsView()?.subTitle ?? "";
        }
        // "X Y": the centre of the nth visible item of the settings window labelled `label`, in window coordinates
        function settingsPoint(label: string, n: int): string {
            const hits = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.text === label || item.title === label || item.tooltipText === label)
                    hits.push(item);
                for (const child of item.children)
                    walk(child);
            };
            const root = frameProbe.windowOf("settings")?.contentItem;
            walk(root);
            const hit = hits[n];
            const p = hit ? hit.mapToItem(root, hit.width / 2, hit.height / 2) : null;
            return p ? Math.round(p.x) + " " + Math.round(p.y) : "";
        }
        // scrolls the settings window's page until that item is in its middle; 1 when it did
        function settingsReveal(objectName: string): int {
            const root = frameProbe.windowOf("settings")?.contentItem;
            const hit = root ? frameProbe.firstIn(root, i => i.visible && i.objectName === objectName) : null;
            let view = hit?.parent ?? null;
            while (view && (view.contentY === undefined || view.contentHeight === undefined))
                view = view.parent;
            if (!view)
                return 0;
            const p = hit.mapToItem(view.contentItem, 0, 0);
            view.contentY = Math.max(0, Math.min(p.y - (view.height - hit.height) / 2, view.contentHeight - view.height));
            return 1;
        }
        // the settings window's focused item: the accessible name of it or the nearest item around it that has one
        function settingsFocus(): string {
            for (let item = frameProbe.settingsView()?.focusedItem ?? null; item; item = item.parent) {
                if (item.Accessible.name)
                    return item.Accessible.name;
            }
            return "";
        }
        // clicks the nth visible control of the settings window or its dialogs labelled `label` (text, title or tooltip); a negative n counts
        // from the last. Returns the number of matches, 0 when nothing was pressed.
        function press(label: string, n: int): int {
            const hits = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                const match = (item.text === label || item.title === label || item.tooltipText === label) && typeof item.clicked === "function";
                if (match)
                    hits.push(item);
                // a button wrapping another with the same label counts once
                for (const child of item.children) {
                    if (match && child.tooltipText === label)
                        continue;
                    walk(child);
                }
            };
            // from the window's root item: dialogs move there, next to the content item
            walk(frameProbe.windowOf("settings")?.contentItem);
            const hit = hits[n < 0 ? hits.length + n : n];
            hit?.clicked();
            return hit ? hits.length : 0;
        }
        // the number of visible items of the settings window or its dialogs labelled `label` (text, title or tooltip),
        // not counting those inside one
        function shown(label: string): int {
            let n = 0;
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.text === label || item.title === label || item.tooltipText === label) {
                    n++;
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.windowOf("settings")?.contentItem);
            return n;
        }
        // clicks the row labelled `label` of an open picker sheet in the settings window; true when one was pressed
        function pick(label: string): bool {
            let hit = null;
            const walk = item => {
                if (!item || !item.visible || hit)
                    return;
                if (item.modelData?.label === label && typeof item.clicked === "function") {
                    hit = item;
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.windowOf("settings")?.contentItem);
            hit?.clicked();
            return hit !== null;
        }
        // like pick for the nth row with that label, when several sections hold one (a negative n counts from the last)
        function pickNth(label: string, n: int): bool {
            const hits = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.modelData?.label === label && typeof item.clicked === "function") {
                    hits.push(item);
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.windowOf("settings")?.contentItem);
            const hit = hits[n < 0 ? hits.length + n : n];
            hit?.clicked();
            return hit !== undefined;
        }
        function look(mode: string): void {
            SettingsData.themeMode = mode;
        }
        function playerLook(look: string): void {
            UiConfig.setNowPlaying({
                playerLook: look
            });
        }
        function artColorMode(mode: string): void {
            SettingsData.artColorMode = mode;
        }
        function element(type: string, context: string): void {
            Router.runElement(type, context);
        }
        // the current track without its album, as online tracks can come; the scanner gives every local one the folder's name
        function dropAlbum(): void {
            PlayerService._statusTrack = Object.assign({}, PlayerService.current, {
                // unknown to the catalog, which would answer with its own copy
                id: "no-album",
                album: "",
                albumId: ""
            });
        }
        function reduceMotion(on: bool): void {
            SettingsData.reduceMotion = on;
        }
        function animationDuration(ms: int): void {
            StyleSource.fallbackAnimationDuration = ms;
        }
        function lyricsDisplay(key: string, value: string): void {
            UiConfig.setLyricsDisplay({
                [key]: value === "true" || (value !== "false" && value)
            });
        }
        function edit(page: string): void {
            Router.editPage(page, "");
        }
        function pageOptions(kind: string, json: string): void {
            UiConfig.setPageOptions(kind, "", Object.assign({}, UiConfig.pageOptions(kind, ""), JSON.parse(json)));
        }
        // auto, bar, rail (narrow) or railLabels (expanded); pref sets navBarPosition and navLabelMode
        function navStyle(style: string): void {
            const rail = style === "rail" || style === "railLabels";
            SettingsData.navStyle = rail ? "rail" : style;
            if (rail)
                SettingsData.railExpanded = style === "railLabels";
        }
        function resetSurface(id: string): void {
            UiConfig.resetSurface(id);
        }
        function surface(id: string, json: string): void {
            UiConfig.setSurface(id, JSON.parse(json));
        }
        function nowPlayingPatch(json: string): void {
            UiConfig.setNowPlaying(JSON.parse(json));
        }
        // the effective Now playing settings as JSON: {playerLook, layout, ambient, controls, seekbar,
        // seekHandle, seekWavy, showAlbum, showAddToPlaylist, showDevice, showVolume}
        function nowPlayingState(): string {
            return JSON.stringify(UiConfig.nowPlaying);
        }
        function pageEndInset(px: real): void {
            Router.pageEndInset = px;
        }
        // the colour Theme[name] as #rrggbb
        function themeColor(name: string): string {
            return Qt.color(Theme[name]).toString();
        }
        // the colour ArtColors[name] (the cover's accent for the now-playing views) as #rrggbb
        function artColor(name: string): string {
            return Qt.color(ArtColors[name]).toString();
        }
        // the text of the first visible item with that objectName in the main window, "" when none
        function objectText(objectName: string): string {
            const hit = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            return hit ? String(hit.text) : "";
        }
        // the shelves Home is set to show, space-separated: a type, or serviceShelf:ID for an online shelf
        function homeShelves(): string {
            return UiConfig.homeShelves().filter(s => !s.hidden).map(s => ["serviceShelf", "suggested"].indexOf(s.type) >= 0 ? s.type + ":" + s.options.shelf : s.type).join(" ");
        }
        // 1 when the search page is set to show the online catalog's results
        function catalogSearch(): int {
            return UiConfig.onlineSearchOn ? 1 : 0;
        }
        // scrolls the view that holds the item with that objectName in the setup's body (the body itself, or a step's
        // own list) so the item shows in the middle of it; 1 when it did
        function reveal(objectName: string): int {
            const main = frameProbe.window().contentItem;
            const body = frameProbe.firstIn(main, i => i.objectName === "setupBody");
            const hit = body ? frameProbe.firstIn(body.contentItem, i => i.visible && i.objectName === objectName) : null;
            if (!hit)
                return 0;
            let view = hit.parent;
            while (view && (view.contentY === undefined || view.contentHeight === undefined))
                view = view.parent;
            if (!view)
                return 0;
            const p = hit.mapToItem(view.contentItem, 0, 0);
            view.contentY = Math.max(0, Math.min(p.y - (view.height - hit.height) / 2, view.contentHeight - view.height));
            return 1;
        }
        // sets the scroll position of the first visible flickable with that objectName; 1 when it did
        function scrollList(objectName: string, y: int): int {
            const view = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            if (!view)
                return 0;
            view.contentY = y;
            return 1;
        }
        // how many tooltips with that text are showing in the main window
        function tooltipShown(text: string): int {
            let n = 0;
            const walk = item => {
                if (item.shown === true && item.text === text && item.presenting !== undefined)
                    n++;
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return n;
        }
        // gives the first visible item with that objectName the focus as a Tab would; 1 when it did
        function focusTab(objectName: string): int {
            const item = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            if (!item)
                return 0;
            item.forceActiveFocus(Qt.TabFocusReason);
            return 1;
        }
        // the shown Home shelves as "type:layout:columns", space-separated, "-" for an option the shelf has none of
        function homeLayouts(): string {
            return UiConfig.homeShelves().filter(s => !s.hidden).map(s => [s.type, s.options?.layout ?? "-", s.options?.columns ?? "-"].join(":")).join(" ");
        }
        // the looks of the Interface step's miniature's Home shelves, space-separated, in order
        function previewLooks(): string {
            const list = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === "previewHome");
            const looks = [];
            for (let i = 0; list && i < list.model.count; i++)
                looks.push(list.model.get(i).look);
            return looks.join(" ");
        }
        // the keys of the rows of the Interface step's miniature list with that objectName ("previewRail" or
        // "previewHome"), space-separated, in order
        function previewKeys(objectName: string): string {
            const list = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            const keys = [];
            for (let i = 0; list && i < list.model.count; i++)
                keys.push(list.model.get(i).key);
            return keys.join(" ");
        }
        // the main window's size on a fresh start, "WIDTH HEIGHT"
        function defaultSize(): string {
            const w = windowLoader.item;
            return Math.round(w.implicitWidth) + " " + Math.round(w.implicitHeight);
        }
        // property `prop` of the first visible item with that objectName in the main window as JSON, "" when none shows
        function objectProp(objectName: string, prop: string): string {
            const hit = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === objectName);
            return hit ? JSON.stringify(hit[prop]) : "";
        }
        // "LABEL_CENTER_X BUTTON_CENTER_X" of the first visible button with that objectName: where its label's ink
        // sits and where the button's middle is, both in window coordinates
        function labelCenter(objectName: string): string {
            const root = frameProbe.window().contentItem;
            const button = frameProbe.firstIn(root, i => i.visible && i.objectName === objectName);
            const label = button ? frameProbe.firstIn(button, i => i.visible && typeof i.text === "string" && i.contentWidth !== undefined && i.text === button.text) : null;
            if (!label)
                return "";
            const inkLeft = label.horizontalAlignment === Text.AlignHCenter ? (label.width - label.contentWidth) / 2 : label.effectiveHorizontalAlignment === Text.AlignRight ? label.width - label.contentWidth : 0;
            const l = label.mapToItem(root, inkLeft + label.contentWidth / 2, 0);
            const b = button.mapToItem(root, button.width / 2, 0);
            return l.x.toFixed(2) + " " + b.x.toFixed(2);
        }
        // one line "NAME X Y W H" per visible clickable control inside the first visible item with that objectName, in
        // window coordinates; NAME is its accessible name or tooltip with spaces taken out, "-" when it has neither
        function controlsIn(objectName: string): string {
            const root = frameProbe.window().contentItem;
            const host = frameProbe.firstIn(root, i => i.visible && i.objectName === objectName);
            const out = [];
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.width > 0 && typeof item.clicked === "function") {
                    const p = item.mapToItem(root, 0, 0);
                    const name = String(item.Accessible.name || item.tooltipText || "-").replace(/\s+/g, "");
                    out.push([name].concat([p.x, p.y, item.width, item.height].map(Math.round)).join(" "));
                    return;
                }
                for (const child of item.children)
                    walk(child);
            };
            if (host)
                walk(host);
            return out.join("\n");
        }
        // how many visible items of the main window have that objectName
        function countObjects(objectName: string): int {
            let n = 0;
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.objectName === objectName)
                    n++;
                for (const child of item.children)
                    walk(child);
            };
            walk(frameProbe.window().contentItem);
            return n;
        }
        // one line "X Y W H chosen" per visible Base color swatch of the settings window, in window coordinates
        function swatches(): string {
            const out = [];
            const root = frameProbe.windowOf("settings")?.contentItem;
            const walk = item => {
                if (!item || !item.visible)
                    return;
                if (item.objectName === "swatch") {
                    const p = item.mapToItem(root, 0, 0);
                    out.push([p.x, p.y, item.width, item.height].map(Math.round).join(" ") + " " + item.chosen);
                }
                for (const child of item.children)
                    walk(child);
            };
            walk(root);
            return out.join("\n");
        }
        // moves the focus into the settings window's search field
        function settingsFocusSearch(): void {
            frameProbe.settingsView()?.focusSearch();
        }
        // the settings window's item with the keyboard focus: its accessible name, else its type
        function settingsFocusName(): string {
            const item = frameProbe.settingsView()?.Window.activeFocusItem ?? null;
            return item ? item.Accessible.name || String(item).replace(/[_(].*/, "") : "";
        }
        function closeSettings(): void {
            frameProbe.settingsView()?.closeRequested();
        }
        // one line "page title" per result of the settings search
        function settingsResults(): string {
            return (frameProbe.settingsView()?.searchResults ?? []).map(e => e.page + " " + e.title).join("\n");
        }
        // the page the settings window shows, "" while it is closed
        function settingsPage(): string {
            const view = frameProbe.settingsView();
            return view?.shown ? view.currentPage : "";
        }
        // the title of the settings row highlighted by a search result, "" when none is
        function settingsHighlight(): string {
            const row = frameProbe.settingsView()?.highlightedRow ?? null;
            return row?.highlighted ? row.title : "";
        }
        // "page title" of the first settings result in app search, "" when none shows
        function appSearchSetting(): string {
            const row = frameProbe.firstIn(frameProbe.window().contentItem, i => i.visible && i.objectName === "searchSettingsRow");
            return row ? row.entry.page + " " + row.entry.title : "";
        }
    }
}
Q

# Generated music, so no scenario depends on anyone's library.
album="$W/music/Test Artist/Test Album"
mkdir -p "$album"
for i in 1 2 3 4 5 6 7 8; do
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((220 * i)):duration=20" \
        -metadata title="Track $i" -metadata artist="Test Artist" -metadata album="Test Album" -metadata track="$i" \
        "$album/$i.flac" || exit 1
done

# SERVER=1: files and a manifest for fakesubsonic.py, which session.sh adds as a server library.
if [ -n "${SERVER:-}" ]; then
    mkdir -p "$W/server"
    n=0
    {
        printf '{"artists": ['
        sep_artist=
        for spec in "Server Artist One|First Light:7,Second Wind:6" "Server Artist Two|Night Drive:8"; do
            artist=${spec%%|*}
            printf '%s{"name": "%s", "albums": [' "$sep_artist" "$artist"
            sep_artist=,
            sep_album=
            IFS=, read -ra list <<<"${spec#*|}"
            for entry in "${list[@]}"; do
                name=${entry%%:*}
                dir="$W/server/$artist/$name"
                mkdir -p "$dir"
                printf '%s{"name": "%s", "year": %d, "genre": "Electronic", "tracks": [' "$sep_album" "$name" "$((2018 + n % 5))"
                sep_album=,
                for i in $(seq 1 "${entry#*:}"); do
                    n=$((n + 1))
                    duration=$((40 + n * 3))
                    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((180 + n * 37)):duration=$duration" \
                        -metadata title="$name $i" -metadata artist="$artist" -metadata album="$name" -metadata track="$i" \
                        "$dir/$i.flac" </dev/null || exit 1
                    [ "$i" -gt 1 ] && printf ','
                    printf '{"title": "%s %d", "track": %d, "duration": %d, "path": "%s"}' "$name" "$i" "$i" "$duration" "$dir/$i.flac"
                done
                printf ']}'
            done
            printf ']}'
        done
        printf ']}\n'
    } >"$W/server/manifest.json" || exit 1
fi

# CAST=1: fakecast.py stands in for cast-helper. Without it the app doesn't look for a helper at all, since a real one
# would search the real network.
if [ -n "${CAST:-}" ]; then
    mkdir -p "$W/cast"
    printf '#!/bin/sh\nexec python3 -I %q %q\n' "$here/fakecast.py" "$W/cast" >"$W/bin/cast-helper"
    chmod +x "$W/bin/cast-helper"
fi

# YTM=1: audio for every song of fakeytmusic.py, and the certificate its https needs (the client keeps only https
# thumbnails). session.sh starts the server; the scenario adds the library through the sign-in dialog.
if [ -n "${YTM:-}" ]; then
    command -v openssl >/dev/null || { echo "YTM=1 needs openssl"; exit 1; }
    command -v wl-copy >/dev/null || { echo "YTM=1 needs wl-copy"; exit 1; }
    mkdir -p "$W/ytm"
    python3 -I "$here/fakeytmusic.py" prepare "$W/ytm" || exit 1
    openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 2 -subj /CN=127.0.0.1 \
        -addext subjectAltName=IP:127.0.0.1 -keyout "$W/ytm/key.pem" -out "$W/ytm/cert.pem" 2>/dev/null || exit 1
    # The sign-in window must never open an installed browser, which would reach the real service: the fake comes first
    # on the PATH and opens the https links of the sandbox.
    for b in firefox chromium; do
        printf '#!/bin/sh\nexec python3 -I %q "$@"\n' "$here/fakebrowser.py" >"$W/bin/$b"
        chmod +x "$W/bin/$b"
    done
    mkdir -p "$W/home/.config"
    printf '[Default Applications]\nx-scheme-handler/https=firefox.desktop\n' | tee "$W/config/mimeapps.list" >"$W/home/.config/mimeapps.list"
fi

# Icon lookups only cost what they cost on a real desktop with a real theme.
[ -f "$HOME/.config/qtengine/config.json" ] && cp "$HOME/.config/qtengine/config.json" "$W/config/qtengine/"

# A long scenario sets its own limit with a "# headless-timeout: SECONDS" line.
line=$(head -n 10 "$scenario" | grep -m1 '^# headless-timeout:' || true)
limit=$(sed 's/^# headless-timeout:[[:space:]]*//; s/[[:space:]]*$//' <<<"$line")
case $limit in
'' | *[!0-9]*)
    [ -n "$line" ] && echo "headless: ignoring '# headless-timeout: $limit' in $scenario, not a number" >&2
    limit=420
    ;;
esac

line=$(head -n 10 "$scenario" | grep -m1 '^# headless-nolib[[:space:]]*$' || true)
nolib=${line:+1}

# So that playing doesn't fill the downloads that scenarios count.
if ! head -n 10 "$scenario" | grep -q '^# headless-new-install[[:space:]]*$'; then
    mkdir -p "$W/config/dmusic"
    echo '{"rules":[]}' >"$W/config/dmusic/cache.json"
fi

mkdir -p "$W/state/dmusic"
echo '{"panelClosed":true}' >"$W/state/dmusic/ui-state.json"

# The bus socket goes into the run's runtime dir: the default config leaves it in /tmp when the run is killed.
sed "s|<listen>[^<]*</listen>|<listen>unix:dir=$W/rt</listen>|" /usr/share/dbus-1/session.conf >"$W/dbus.conf"
# includedir is relative to the config file
sed -i 's|<includedir>session.d</includedir>|<includedir>/usr/share/dbus-1/session.d</includedir>|' "$W/dbus.conf"

# The dead proxy keeps lyrics providers and artist lookups off the network (localhost, the fake server, bypasses it). Switching the lyrics setting off instead would drop the menu rows the lyrics scenario checks.
# In the background and waited for, so a signal reaches the trap at once; the session holds no slot.
(
drop_slots
exec env -i LANG=C.UTF-8 USER="$USER" HOME="$W/home" PATH="$W/bin:$links/$$:/usr/bin:/bin" XDG_RUNTIME_DIR="$W/rt" \
    XDG_CONFIG_HOME="$W/config" XDG_STATE_HOME="$W/state" XDG_CACHE_HOME="$W/cache" XDG_DATA_HOME="$W/data" \
    HTTP_PROXY=http://127.0.0.1:9 HTTPS_PROXY=http://127.0.0.1:9 NO_PROXY=0.0.0.0 ${FLATPAK_ID:+FLATPAK_ID="$FLATPAK_ID"} \
    XDG_DATA_DIRS="${XDG_DATA_DIRS:-/usr/share}" QT_QPA_PLATFORMTHEME=qtengine DMUSIC_WINRULES=off DMUSIC_CAST="$([ -n "${CAST:-}" ] && echo on || echo off)" DMUSIC_BACKEND="${DMUSIC_BACKEND:-}" \
    DMUSIC_DISABLE_HOT_RELOAD=1 HYPRLAND_NO_SD_NOTIFY=1 HYPRLAND_NO_SD_VARS=1 HYPRLAND_NO_CRASHREPORTER=1 \
    W="$W" LIB="$here/lib.sh" HEADLESS_REPO="$repo" SCENARIO="$scenario" HEADLESS_NOLIB="$nolib" SERVER="${SERVER:-}" YTM="${YTM:-}" GAP_MAX="${GAP_MAX:-}" SEEN_MAX="${SEEN_MAX:-}" DELAY="${DELAY:-}" LARGE_COUNT="${LARGE_COUNT:-}" SETTLE="${SETTLE:-}" FEEL_LEGS="${FEEL_LEGS:-}" FEEL_SPEED="${FEEL_SPEED:-}" FEEL_COST="${FEEL_COST:-}" HEADLESS_PROFILE="${HEADLESS_PROFILE:-}" HEADLESS_SCALE="${HEADLESS_SCALE:-}" HEADLESS_LOADPROBE="$(head -n 10 "$scenario" | grep -c '^# headless-loadprobe$')" \
    timeout -k 30 "${HEADLESS_TIMEOUT:-$limit}" dbus-run-session --config-file="$W/dbus.conf" -- bash "$here/session.sh"
) &
session=$!
wait "$session"
status=$?

log="$W/out/ui.log"
# without the lines of a window that closes, whose bindings go one by one, and the line the shared button group logs
# when translated options replace the English ones
errors=$(sed '/Exiting due to IPC request/,/Launching config/d' "$log" 2>/dev/null | grep -hE 'TypeError|ReferenceError|Cannot assign|is not a function|Cannot instantiate|Cannot specify anchors for items inside|\.qml[:[][0-9]+.*(rror|nable)' |
    grep -v "DButtonGroup\.qml.*'filled' of undefined" | sort -u)
[ -n "$errors" ] && { echo "QML errors:"; echo "$errors" | cut -c1-200 | head -20; status=1; }
finish
echo "output: $out"
ls "$out"
exit "$status"
}
