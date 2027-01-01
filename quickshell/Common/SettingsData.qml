pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.Services
import "LayoutMigrations.js" as Migrations
import "Layouts.js" as Layouts
import "NavLayout.js" as NavLayout
import "../Services/Catalog.js" as Catalog
import "StockTheme.js" as StockTheme
import "Upgrade.js" as Upgrade

// UI-only settings. Playback, libraries and lyrics settings belong to the daemon (PlayerService.settings).
// Runtime state that should survive a restart goes to ui-state.json in the state dir, never in here.
Singleton {
    id: root

    readonly property string settingsPath: Paths.configDir + "/ui-settings.json"
    readonly property string statePath: Paths.stateDir + "/ui-state.json"

    property alias themeMode: settingsAdapter.themeMode
    property alias presetTheme: settingsAdapter.presetTheme
    // "" (unset: shell colors when detected, else the stock preset) | "stock" | "seed" | "custom"
    property alias colorScheme: settingsAdapter.colorScheme
    property alias seedColor: settingsAdapter.seedColor
    // a validated theme from CustomTheme.parse: {name, dark, light}
    property alias customTheme: settingsAdapter.customTheme
    // per style group: "shell" | "custom" (used while Follow Dux Shell is off)
    property alias styleGroups: settingsAdapter.styleGroups
    property alias windowTransparency: settingsAdapter.windowTransparency
    // true | false | null (never chosen)
    property alias opacityOn: settingsAdapter.opacityOn
    // an unset switch follows whether the window is already see-through
    readonly property bool opacityEnabled: typeof opacityOn === "boolean" ? opacityOn : windowTransparency < 1
    property alias foregroundOpacity: settingsAdapter.foregroundOpacity
    property alias density: settingsAdapter.density
    property alias reduceMotion: settingsAdapter.reduceMotion
    property alias springBounce: settingsAdapter.springBounce
    property alias monoFontFamily: settingsAdapter.monoFontFamily
    property alias displayFontFamily: settingsAdapter.displayFontFamily
    property alias fontScale: settingsAdapter.fontScale
    property alias focusRingWidth: settingsAdapter.focusRingWidth
    property alias focusRingColor: settingsAdapter.focusRingColor
    property alias windowTitleBars: settingsAdapter.windowTitleBars
    // "integrated" | "handle" | "hidden": the window's top with title bars on (WindowChrome.js)
    property alias windowLayout: settingsAdapter.windowLayout
    // "window" or "inline": where Settings open
    property alias settingsWindow: settingsAdapter.settingsWindow
    property alias language: settingsAdapter.language
    // take every style value from Dux Shell when it is detected
    property alias followShell: settingsAdapter.followShell
    // Customization: surfaces, row actions, list options, navigation and saved views, in one versioned object
    // (Layouts.js) whose contents round-trip untouched. Read it through UiConfig, which applies the defaults.
    property alias layout: settingsAdapter.layout
    property alias lyricsDisplay: settingsAdapter.lyricsDisplay
    // "auto" (rail when wide, bottom bar when narrow) | "rail" | "bar"; read it through UiConfig
    property alias navStyle: settingsAdapter.navStyle
    // "top" | "bottom": where the style "bar" has its bar; read it through UiConfig
    property alias navBarPosition: settingsAdapter.navBarPosition
    // "auto" (labels in the rail, icons only in the bars) | "labels" | "icons"; the expanded rail always has labels
    property alias navLabelMode: settingsAdapter.navLabelMode
    // "tint" | "plain": the album, artist and playlist page header
    property alias pageHeader: settingsAdapter.pageHeader
    // {action id: key sequence in Qt's portable text, "" for none}: what differs from the defaults (Shortcuts)
    property alias shortcuts: settingsAdapter.shortcuts
    // colors from the current album art override the palette: in now playing, or in the whole app
    property alias artColorMode: settingsAdapter.artColorMode
    // ui-state.json: the full view's last pane ("lyrics" | "queue" | "")
    property alias lastPane: stateAdapter.lastPane
    // "" (never chosen) | "queue" | "lyrics": the view the side panel toggle opens
    property alias panelView: stateAdapter.panelView
    // the user closed the side panel, so it doesn't open by itself
    property alias panelClosed: stateAdapter.panelClosed
    // the Statistics page's range in days: 7 | 14 | 30
    property alias statsDays: stateAdapter.statsDays
    // the wide rail as it was left: expanded, with labels beside the icons, or narrow
    property alias railExpanded: stateAdapter.autoRailLabels
    // the mini player's size as it was left; 0 for the smallest
    property alias miniWidth: stateAdapter.miniWidth
    property alias miniHeight: stateAdapter.miniHeight
    // the Library page's last tab, one of its sections; "" until one is picked
    property alias libraryTab: stateAdapter.libraryTab
    // online Home shelves whose last complete answer was empty: {"libraryId\nshelfId": true}; they reserve no room at
    // the next start. Only that fact is kept, no content.
    property alias emptyShelves: stateAdapter.emptyShelves
    // the shelves each online library's start page has sent, so they can be added while it doesn't send them; read
    // through Catalog, which checks them
    property alias feedShelves: stateAdapter.feedShelves
    // songs hidden by an earlier version, moved to the daemon's blocks once: [{library, id, name, artist}]
    property alias hiddenItems: stateAdapter.hiddenItems
    // what the switches for all online services and for online lyrics turned off, to turn on again: {all, lyrics}
    property alias servicesBefore: stateAdapter.servicesBefore
    // the suggested shelves that had something last time, which keep their room until the first answer
    property alias suggestedShelves: stateAdapter.suggestedShelves

    function shelfKnownEmpty(library, shelf) {
        return emptyShelves[library + "\n" + shelf] === true;
    }

    // a complete answer: empty or not; a failed one is not recorded
    function setShelfEmpty(library, shelf, empty) {
        if (shelfKnownEmpty(library, shelf) === empty)
            return;
        const next = Object.assign({}, emptyShelves);
        if (empty)
            next[library + "\n" + shelf] = true;
        else
            delete next[library + "\n" + shelf];
        emptyShelves = next;
    }

    function rememberFeeds(library, shelves) {
        const next = Catalog.rememberFeeds(_stateFeeds(), library, shelves);
        if (next)
            feedShelves = next;
    }

    // another account's shelves are not this one's
    function forgetFeeds(library) {
        const next = Catalog.pruneFeeds(_stateFeeds(), Object.keys(feedShelves).filter(id => id !== library));
        if (next)
            feedShelves = next;
    }

    function feedTitle(library, feed) {
        return Catalog.rememberedFeeds(_stateFeeds(), library).find(f => f.id === feed)?.title ?? "";
    }

    function offeredFeeds(library, anonymous, held) {
        return Catalog.offeredFeeds(_stateFeeds(), library, anonymous, held);
    }

    // lists read from the file are sequences, which Array.isArray rejects
    function _stateFeeds() {
        return JSON.parse(JSON.stringify(feedShelves ?? {}));
    }

    // forgets the shelves of libraries that no longer exist
    function pruneEmptyShelves(libraryIds) {
        const feeds = Catalog.pruneFeeds(_stateFeeds(), libraryIds);
        if (feeds)
            feedShelves = feeds;
        const next = {};
        let changed = false;
        for (const key of Object.keys(emptyShelves)) {
            if (libraryIds.indexOf(key.split("\n")[0]) >= 0)
                next[key] = true;
            else
                changed = true;
        }
        if (changed)
            emptyShelves = next;
    }

    function flush() {
        _saveState();
        // Quickshell blanks the pending data when a blocking write has to wait for a running one, and saves an empty file
        settingsWriter.waitForJob();
        if (!writeDebounce.running || _heldRail !== null)
            return;
        writeDebounce.stop();
        settingsWriter.blockWrites = true;
        settingsFile._write();
        settingsWriter.blockWrites = false;
    }

    // true while ui-settings.json is there but isn't a settings object; the window says so once per breakage
    property bool fileBroken: false

    // Files from before the layout object: build it from the old keys, which the next write drops
    function migrate() {
        const text = settingsFile.text();
        let raw = null;
        try {
            raw = JSON.parse(text);
        } catch (e) {}
        if (!Layouts.isObject(raw)) {
            // saving would replace the file with the defaults, so nothing is saved until it is valid or gone
            if (text.trim() === "") {
                fileBroken = false;
                return;
            }
            settingsFile._loaded = false;
            fileBroken = true;
            Log.warn("settings file is invalid, not saving over it; a copy has the suffix .bad");
            brokenCopy.path = root.settingsPath + ".bad";
            brokenCopy.setText(text);
            return;
        }
        fileBroken = false;
        settingsFile._extra = Migrations.extraTop(raw);
        const upgraded = Upgrade.settingsFile(raw);
        for (const key in upgraded.set)
            root[key] = upgraded.set[key];
        const layout = upgraded.layout;
        _heldRail = upgraded.railExpanded;
        _applyRail();
        if (layout !== raw.layout) {
            root.layout = layout;
            return;
        }
        // JsonAdapter loads nested lists as QML sequences, which Array.isArray rejects, so Layouts would read every
        // stored list as unset and the next edit would save the defaults. This is the file's content: no write.
        settingsFile._loaded = false;
        root.layout = raw.layout;
        settingsFile._loaded = true;
    }

    // The rail's state an older settings file means, held until ui-state.json is loaded: loading it overwrites what was
    // set before, and either file can come first. The settings aren't saved meanwhile, as the file then no longer says it.
    property var _heldRail: null

    function _applyRail() {
        if (_heldRail === null || !stateFile._loaded)
            return;
        railExpanded = _heldRail;
        _heldRail = null;
    }

    // older state files always name a Library tab, also when nobody picked one
    property alias _stateFormat: stateAdapter.navigationFormat

    function _clearOldTab() {
        if (_stateFormat >= NavLayout.format)
            return;
        _stateFormat = NavLayout.format;
        libraryTab = "";
    }

    // Writes a waiting state now and returns once it is on disk
    function _saveState() {
        stateFile.waitForJob();
        if (!stateDebounce.running)
            return;
        stateDebounce.stop();
        stateFile.blockWrites = true;
        stateFile.writeAdapter();
        stateFile.blockWrites = false;
    }

    property alias stored: settingsAdapter

    // writeAdapter would drop the keys the adapter doesn't declare
    function fileText(extra: var): string {
        const props = JSON.parse(JSON.stringify(root.stored));
        delete props.objectName;
        return JSON.stringify(Object.assign({}, extra, props), null, 4);
    }

    // A layout from an older version is brought up to this one
    function upgradeLayout() {
        if (!settingsFile._loaded)
            return;
        const stored = JSON.parse(JSON.stringify(root.layout ?? {}));
        const next = Migrations.upgradeLayout(stored);
        if (next !== stored)
            root.layout = next;
    }

    Component.onDestruction: flush()

    Timer {
        id: writeDebounce

        interval: 400
        onTriggered: {
            if (!Paths.ready || root._heldRail !== null) {
                restart();
                return;
            }
            settingsFile._write();
        }
    }

    FileView {
        id: settingsFile
        path: _rereading ? "" : root.settingsPath
        blockLoading: true
        watchChanges: true
        printErrors: false

        property bool _loaded: false
        // the file's content as far as this process knows, to tell our own writes from outside changes
        property string _known: ""
        property bool _rereading: false
        // top-level keys the adapter doesn't declare, written back so a newer or older version's keys survive
        property var _extra: ({})

        onLoaded: {
            _known = text();
            _loaded = true;
            root.migrate();
            root.upgradeLayout();
        }
        // an existing file that won't load stays untouched: writing would replace it with the defaults
        onLoadFailed: error => {
            _loaded = error === FileViewError.FileNotFound;
            root.fileBroken = !_loaded;
            if (!_loaded)
                Log.warn("settings file won't load, not saving over it:", FileViewError.toString(error));
            root.upgradeLayout();
        }
        // Our own writes arrive here too, some of them twice. Passing through an empty path makes the adapter read
        // the file even when it went back to what this view read last, which reload() would skip.
        onFileChanged: {
            settingsWriter.reload();
            if (settingsWriter.text() === _known)
                return;
            _rereading = true;
            _rereading = false;
        }
        onAdapterUpdated: {
            if (!_loaded)
                return;
            writeDebounce.restart();
        }

        function _write() {
            if (!_loaded)
                return;
            // first, so a kill between the two can't leave an upgraded layout without the state it came with
            root._saveState();
            _known = root.fileText(_extra);
            settingsWriter.setText(_known);
        }

        JsonAdapter {
            id: settingsAdapter
            property string themeMode: "auto"
            property string colorScheme: ""
            property string seedColor: "#6750a4"
            property var customTheme: null
            property var styleGroups: ({})
            property real windowTransparency: 1.0
            property var opacityOn: null
            property real foregroundOpacity: 1.0
            property string presetTheme: "dux"
            property string density: "comfortable"
            property bool reduceMotion: false
            property int springBounce: 1
            property string monoFontFamily: ""
            property string displayFontFamily: ""
            property real fontScale: 1.0
            property real focusRingWidth: 1.5
            property string focusRingColor: "primary"
            property bool windowTitleBars: true
            property string windowLayout: "integrated"
            property string settingsWindow: "inline"
            property string language: ""
            // marked, so a first start is never taken for an older layout
            property var layout: ({
                    "version": Layouts.version,
                    "navigationFormat": NavLayout.format
                })
            property var lyricsDisplay: ({})
            property string navStyle: "auto"
            property string navBarPosition: "bottom"
            property string navLabelMode: "auto"
            property string pageHeader: "tint"
            property var shortcuts: ({})
            property string artColorMode: "off"
            property bool followShell: true
        }
    }

    Timer {
        id: stateDebounce

        interval: 400
        onTriggered: {
            if (!Paths.ready) {
                restart();
                return;
            }
            stateFile.writeAdapter();
        }
    }

    // Writes go through their own view: a write on settingsFile would load its text back into the adapter, undoing
    // an edit made meanwhile and turning the layout's lists into sequences that Layouts reads as unset.
    FileView {
        id: settingsWriter
        path: root.settingsPath
        blockAllReads: true
        atomicWrites: true
        printErrors: false

        onSaveFailed: error => Log.warn("settings file couldn't be saved:", FileViewError.toString(error))
    }

    FileView {
        id: brokenCopy
        atomicWrites: true
    }

    FileView {
        id: stateFile
        path: root.statePath
        blockLoading: true
        atomicWrites: true
        printErrors: false

        property bool _loaded: false

        onLoaded: {
            _loaded = true;
            root._clearOldTab();
            root._applyRail();
        }
        // without a file the mark waits for the first write
        onLoadFailed: {
            root._clearOldTab();
            _loaded = true;
            root._applyRail();
        }
        onSaveFailed: error => Log.warn("window state couldn't be saved:", FileViewError.toString(error))
        onAdapterUpdated: {
            if (_loaded)
                stateDebounce.restart();
        }

        JsonAdapter {
            id: stateAdapter
            property string lastPane: ""
            // no longer read; declared so a rewrite keeps them for an older version
            property string sideTab: "cover"
            property string dock: ""
            property string panelView: ""
            property bool panelClosed: false
            property int statsDays: 7
            property bool autoRailLabels: false
            property string libraryTab: ""
            property int navigationFormat: 0
            property var emptyShelves: ({})
            property var feedShelves: ({})
            property var hiddenItems: []
            property int miniWidth: 0
            property int miniHeight: 0
            property var servicesBefore: ({})
            property var suggestedShelves: []
        }
    }
}
