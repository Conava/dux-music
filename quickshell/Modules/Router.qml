pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "../Common/EditSnapshot.js" as EditSnapshot
import "../Common/AutoPanel.js" as AutoPanel
import "../Common/EscapeStack.js" as Escape
import "../Common/Layouts.js" as Layouts
import "../Common/NoticeQueue.js" as NoticeQueue
import "../Common/Setup.js" as Setup
import "../Services/Catalog.js" as Catalog

// Navigation and transient UI state of the main window.
Singleton {
    id: root

    // The first-run setup stands in for the app until it is finished. Decided once per window, when the daemon's
    // library list first answers, so a library added or removed later never opens or closes it. A list that
    // failed leaves the app, since an existing user must never meet the setup.
    readonly property bool setupDecided: _setupDecided
    readonly property bool setupOpen: _setupOpen
    property bool _setupDecided: false
    property bool _setupOpen: false
    readonly property bool librariesAnswered: CatalogService.librariesLoaded || CatalogService.librariesFailed
    onLibrariesAnsweredChanged: _decideSetup()
    Component.onCompleted: _decideSetup()

    function _decideSetup() {
        if (_setupDecided || !librariesAnswered)
            return;
        _setupOpen = Setup.wanted(CatalogService.librariesLoaded, CatalogService.libraries.length);
        _setupDecided = true;
    }

    function finishSetup() {
        _setupOpen = false;
    }

    // Set from the setup's last step: the first page and its data are built behind the setup, so Finish shows a
    // finished page. It stays set, so it never undoes a page already built.
    readonly property bool homePrepared: _homePrepared
    property bool _homePrepared: false

    function prepareHome() {
        _homePrepared = true;
    }

    // set by the main window: there is no room for every entry
    property bool navFolded: false
    onNavFoldedChanged: UiConfig.navFolded = navFolded
    // the entries the window shows
    readonly property var navEntries: UiConfig.windowNavigation

    // the entry the app opens on, null without one. Search comes and goes with the window's width, so it is skipped
    readonly property var startEntry: UiConfig.shownNavigation.find(e => !(e.kind === "page" && e.target === "search")) ?? null
    // the start entry's whole route until something navigates, so a config or catalog that loads late still sets it
    readonly property var startRoute: startEntry ? UiConfig.entryRoute(startEntry) : {
        "page": "home",
        "itemId": ""
    }
    property string page: startRoute.page
    property string itemId: startRoute.itemId
    property var history: []
    property var forwardHistory: []
    // the route of the last page that has its own navigation entry, null without one; every step carries its own
    property var navFrom: null
    // the shelf the shown page was opened from, "" for none; every step carries its own
    property string fromShelf: ""
    // the main window's side panel beside the pages: "" | "queue" | "lyrics"
    property string panel: ""
    property bool nowPlayingOpen: false
    // the full view's open panes ("lyrics" | "queue"), the last opened last
    property var viewPanes: []
    // set by the main window: the full view has room for one open pane, so only the last opened shows
    property bool viewPaneSingle: true
    // set by the main window while an open pane covers the full view's player: Escape closes that first
    property bool viewPaneCovers: false
    readonly property var shownViewPanes: viewPaneSingle ? viewPanes.slice(-1) : viewPanes
    // the shown pane opened last, "" with none
    readonly property string viewPane: shownViewPanes[shownViewPanes.length - 1] ?? ""
    // the pane of the full view that showed last, which the bottom sheet keeps while it leaves
    property string lastViewPane: "lyrics"
    onViewPaneChanged: {
        if (viewPane !== "")
            lastViewPane = viewPane;
    }
    property bool devicePickerOpen: false
    // set by the window while the floating player covers the end of the page: pages pad their scrolling views by it
    property real pageEndInset: 0
    // set by the window while the rail or side panel moves: how much wider the page gets once it settles. Column and tile
    // counts read it through CountWidth, so they change once when the motion starts while sizes follow the width
    property real pageWidthAhead: 0
    onNowPlayingOpenChanged: {
        // opened by other means: the step that would reopen it is spent
        if (nowPlayingOpen && forwardHistory[forwardHistory.length - 1]?.view === true)
            forwardHistory = forwardHistory.slice(0, -1);
        if (!nowPlayingOpen)
            karaokeOpen = false;
    }
    // the karaoke view over the full view; it closes with it and never opens by itself
    property bool karaokeOpen: false
    // the full view shows only with a track: an emptied queue closes it, so the window doesn't stay blank
    readonly property bool hasTrack: PlayerService.current !== null
    onHasTrackChanged: {
        if (!hasTrack) {
            nowPlayingOpen = false;
            _panelReturns = false;
        }
    }
    property bool sleepPickerOpen: false
    property bool speedPickerOpen: false
    // the shown page's own search field, which Ctrl+F focuses before the global search
    property Item pageSearch: null
    // the main window's controls while its top moves the window from the pages' headers (handle and hidden layouts), else null
    property var windowDragControls: null
    // the search page while it shows, which the search fields hand Down and Enter to
    property SearchPage searchResults: null
    // the shown page's scrolling view, through its PageScroll
    property PageScroll pageScroll: null
    // the offset the route being shown goes back to, -1 for a new visit; only set while the page changes, so a view
    // built later starts at the top
    property real restoreOffset: -1
    // set while a route change sets the page and then its id, so the window builds the page for the final route only
    property bool switching: false
    // restoreOffset of the last route change, kept: a page built asynchronously reads it after the change
    property real arrivalOffset: -1
    // set by the main window while its header shows the search field, so the search page drops its own
    property bool headerSearchField: false
    // the list picked in last (a track list, search results or the queue): Ctrl+A acts on its selection
    property Item selectionOwner: null
    // the active EscapeLayers, the last activated on top
    property var escapeLayers: []
    // the shown page is in edit mode; set by editPage, cleared by any navigation
    property bool editing: false
    onEditingChanged: {
        _editBefore = editing ? SettingsData.layout : null;
        _editSeen = editing ? _layoutCopy() : null;
        _edited = false;
    }
    // the layout as edit mode found it, for cancelEdit. The layout functions copy what they change, so it stays as it was.
    property var _editBefore: null
    // Whether edit mode changed the layout since it began, also when the change was taken back by hand. Told by content:
    // a settings file read again from disk brings an equal layout in new objects.
    property bool _edited: false
    property var _editSeen: null
    readonly property Connections _editWatch: Connections {
        target: SettingsData
        enabled: root.editing

        function onLayoutChanged() {
            const now = root._layoutCopy();
            if (EditSnapshot.changed(now, root._editSeen))
                root._edited = true;
            root._editSeen = now;
        }
    }

    // while the file loads the adapter holds its lists as QML sequences, which a copy turns into arrays
    function _layoutCopy() {
        return JSON.parse(JSON.stringify(SettingsData.layout ?? {}));
    }

    // tracks waiting for the add-to-playlist dialog
    property var playlistPick: []
    property string playlistPickReason: ""
    // the playlist waiting for the Move to folder dialog, "" for none
    property string folderPick: ""
    // the playlist being dragged onto a folder
    property string dragPlaylist: ""
    // tracks being dragged, for drop targets (queue, playlists)
    property var dragTracks: []
    // the playlist a drag started in, so dropping back onto it doesn't duplicate tracks
    property string dragSource: ""
    // the shelf a drag started on, "" for none
    property string dragShelf: ""
    // a track drag's chip or the queue row being moved; other rows still get hover events meanwhile. Null again on its
    // own when that item is destroyed
    property Item dragged: null

    // the snackbar's text, "" when none shows
    property string notice: ""
    // the Settings window has the focus; the snackbar of the focused window shows the notice
    property bool settingsFocused: false
    // the action the snackbar offers, null when it offers none; its button reads noticeActionLabel, Undo when empty
    property var noticeUndo: null
    // noticeUndo was offered after a change in edit mode, so it may be one of the changes cancelEdit takes back
    property bool _undoInEdit: false
    property string noticeActionLabel: ""
    // bottom sheets on screen, so the snackbar of their window shows above them
    property var sheets: []
    // the pages' primary buttons that show, which a toast stands above
    property var fabs: []
    // a button is held in the main window, or an item's menu is open: shelves keep their order meanwhile, so the
    // click or menu entry acts on the item it was aimed at
    property bool pointerDown: false
    property var menus: []
    readonly property bool holdsShelves: pointerDown || menus.length > 0
    property var _pendingCommit: null
    // {kind: "track"|"album", item} for the details dialog, null when closed
    property var details: null
    // the Libraries settings page opens its add dialog: "" none, "any" or the library kind to add
    property string wantAddLibrary: ""

    signal importListsRequested
    signal settingsRequested(string page)
    // the settings window opens at a settings search entry, its row highlighted
    signal settingsAtRequested(var entry)
    // the main window should come to the front (from the settings window)
    signal raiseRequested
    // edit mode ends without its changes: an editor drops what it hasn't applied yet
    signal editCancelled
    // the window shows one text prompt; callback(text) runs on confirm
    signal promptRequested(string title, string initial, string confirmText, var callback, string label)
    // the window asks before something is removed; callback() runs on confirm
    signal confirmRequested(string title, string text, string confirmText, var callback)
    // the window asks for the folder to save target ({ref, tracks}) to
    signal saveFolderRequested(var target)

    // the last route change was Back or Forward rather than a new visit
    readonly property bool historyStep: _historyStep
    property bool _historyStep: false
    readonly property bool canGoBack: history.length > 0
    readonly property bool canGoForward: forwardHistory.length > 0
    readonly property string route: page + "/" + itemId
    readonly property int _ownIndex: _entryIndex(page, itemId)
    // a page without an entry lights up the one it was reached from, else the one its kind belongs to
    readonly property int navIndex: {
        if (_ownIndex >= 0)
            return _ownIndex;
        const from = navFrom ? _entryIndex(navFrom.page, navFrom.itemId) : -1;
        if (from >= 0)
            return from;
        if (page === "libraryList") {
            const library = itemId.split("/")[0];
            return _findEntry(e => e.kind === "library" && e.target === library);
        }
        const parent = {
            // every subscription, opened from the Artists page
            "artists": "artists",
            "album": "albums",
            "artist": "artists",
            "artistSongs": "artists",
            "artistReleases": "artists",
            "playlist": "playlists",
            "genre": "genres",
            "serviceShelf": "home",
            "search": "search",
            "catalogSearch": "search"
        }[page] ?? "";
        const parentIndex = _findEntry(e => e.kind === "page" && e.target === parent);
        if (parentIndex >= 0 || ["album", "artist", "artistSongs", "artistReleases", "genre", "albums", "artists", "tracks", "genres"].indexOf(page) < 0)
            return parentIndex;
        return _libraryIndex();
    }

    function _libraryIndex() {
        return navEntries.findIndex(e => e.kind === "page" && e.target === "collection");
    }

    // the shown entry that matches, or Library for one folded into it; -1 without one
    function _findEntry(matches) {
        const index = navEntries.findIndex(matches);
        return index < 0 && navFolded && UiConfig.shownNavigation.some(matches) ? _libraryIndex() : index;
    }

    function _entryIndex(target, id) {
        return _findEntry(e => {
            const route = UiConfig.entryRoute(e);
            return route.page === target && route.itemId === id;
        });
    }

    // the search page over everything, its field focused
    function searchEverything() {
        nowPlayingOpen = false;
        if (page === "search")
            pageSearch?.forceActiveFocus();
        else
            go("search");
    }

    // What the click knows of a page it opens, by route, newest last: the page shows it as its header until the
    // data arrives. Bounded, so a long session doesn't hold every tile it clicked.
    property var _seeds: ({})
    property var _seedOrder: []
    readonly property int seedMax: 24

    // the item the route was opened from, null when it was opened without one
    function seedOf(target, id) {
        const seed = _seeds[target + "/" + id] ?? null;
        // only the item the route names: a seed that doesn't match exactly is another page's
        return seed?.id === id ? seed : null;
    }

    function _plant(target, id, seed) {
        const key = target + "/" + id;
        const order = _seedOrder.filter(k => k !== key).concat([key]);
        const next = Object.assign({}, _seeds, {
            [key]: seed
        });
        for (const old of order.splice(0, Math.max(0, order.length - seedMax)))
            delete next[old];
        _seeds = next;
        _seedOrder = order;
    }

    // seed: the item the click came from (a tile's), shown as the page's header while its data loads. shelf: the id of
    // the shelf it was on, which a play from the page is recorded under
    function go(target, id, seed, shelf) {
        if (seed && id)
            _plant(target, id, seed);
        if (target === page && (id ?? "") === itemId)
            return;
        const from = _ownIndex < 0 ? navFrom : {
            "page": page,
            "itemId": itemId
        };
        history = history.concat([_here()]);
        forwardHistory = [];
        _show(target, id ?? "", from, -1, false, shelf);
        nowPlayingOpen = false;
    }

    // an offset still waiting for its rows counts, not where the view sits until they arrive
    function pageOffset() {
        const scroll = pageScroll;
        if (!scroll)
            return 0;
        return scroll.pending >= 0 ? scroll.pending : Math.max(0, scroll.view.contentY - scroll.view.originY);
    }

    function _here() {
        return {
            "page": page,
            "itemId": itemId,
            "from": navFrom,
            "shelf": fromShelf,
            "offset": pageOffset()
        };
    }

    function _show(target, id, from, offset, step, shelf) {
        _historyStep = step === true;
        navFrom = from;
        fromShelf = shelf ?? "";
        restoreOffset = offset;
        arrivalOffset = offset;
        switching = true;
        // the page the switch builds reads the id at once and must not get the last page's
        if (target !== page)
            itemId = "";
        page = target;
        itemId = id;
        switching = false;
        restoreOffset = -1;
        editing = false;
    }

    // whether a list with a selection takes Ctrl+A: it was picked in last, or the last one has none
    function ownsSelectionKeys(list) {
        const owner = selectionOwner;
        return owner === list || owner === null || !owner.visible || !owner.selecting;
    }

    function raiseEscape(layer) {
        escapeLayers = Escape.raise(escapeLayers, layer);
    }

    function dropEscape(layer) {
        const next = Escape.drop(escapeLayers, layer);
        if (next !== escapeLayers)
            escapeLayers = next;
    }

    // a page in edit mode (Settings → Pages)
    function editPage(target, id) {
        go(target, id);
        editing = true;
        raiseRequested();
    }

    // leaves edit mode with everything it can change as it was before
    function cancelEdit() {
        if (!editing)
            return;
        editCancelled();
        const restored = EditSnapshot.restore(SettingsData.layout, _editBefore);
        const undone = restored !== SettingsData.layout;
        if (undone)
            SettingsData.layout = restored;
        editing = false;
        // an Undo offered meanwhile would bring a change back; a held-back deletion isn't one and keeps its Undo
        if (noticeUndo && _undoInEdit && !_pendingCommit)
            _clearNotice();
        if (undone)
            notify(I18n.tr("Changes undone", "toast after Cancel in a page's edit mode"));
        else
            _showWaiting();
    }

    function openEntry(entry) {
        if (entry.kind === "settings") {
            openSettings("");
            return;
        }
        const route = UiConfig.entryRoute(entry);
        history = [];
        forwardHistory = [];
        _show(route.page, route.itemId, null, -1);
        nowPlayingOpen = false;
    }

    // what a web link names: a song plays, the rest opens its page
    function openLink(reply) {
        const lib = reply.library;
        switch (reply.kind) {
        case "track":
            PlayerService.playTracks([Catalog.liveTrack(reply.item, lib)], 0);
            break;
        case "album":
            openItem("album", Catalog.liveAlbum(reply.item, lib));
            break;
        case "artist":
            openItem("artist", Catalog.liveArtist(reply.item, lib).artist);
            break;
        case "playlist":
            openItem("playlist", Catalog.livePlaylist(reply.item, lib));
            break;
        }
    }

    readonly property Connections _links: Connections {
        target: SearchService

        function onLinkRequested(reply) {
            root.openLink(reply);
        }
    }

    function openItem(kind, item, shelf) {
        SuggestionService.act("opened", shelf ?? "", kind, item);
        go(kind, item.id, item, shelf);
    }

    // the album of a track, opened with its title: the one fact the page repeats as it is
    function openAlbumOf(track) {
        go("album", track.albumId, {
            "id": track.albumId,
            "library": track.library,
            "title": track.album,
            "name": track.album
        });
    }

    // an artist named by a link: ref is {id, name}, library the one it belongs to. A name that isn't one artist's
    // (a track's joined "A & B") stays out of ref.
    function openArtist(ref, library, shelf) {
        go("artist", ref.id, {
            "id": ref.id,
            "library": library ?? ref.library ?? _libraryOf(ref.id),
            "name": ref.name ?? "",
            "coverId": ref.coverId ?? ""
        }, shelf);
    }

    function _libraryOf(id) {
        return id.slice(0, Math.max(0, id.indexOf(":")));
    }

    // closes the full view first, then steps back through the pages. Closing it leaves a step in the forward history
    // that opens it again over this page.
    function back() {
        if (nowPlayingOpen) {
            nowPlayingOpen = false;
            forwardHistory = forwardHistory.concat([
                {
                    "page": page,
                    "itemId": itemId,
                    "view": true
                }
            ]);
            return;
        }
        _stepBack();
    }

    function _stepBack() {
        if (history.length === 0)
            return;
        const last = history[history.length - 1];
        history = history.slice(0, -1);
        forwardHistory = forwardHistory.concat([_here()]);
        _show(last.page, last.itemId, last.from, last.offset, true, last.shelf);
    }

    function forward() {
        if (forwardHistory.length === 0)
            return;
        const next = forwardHistory[forwardHistory.length - 1];
        forwardHistory = forwardHistory.slice(0, -1);
        if (next.view) {
            if (hasTrack)
                nowPlayingOpen = true;
            else
                forward();
            return;
        }
        history = history.concat([_here()]);
        _show(next.page, next.itemId, next.from, next.offset, true, next.shelf);
        nowPlayingOpen = false;
    }

    // this page is gone: back, or to the first navigation entry or Home when there is no history; not forward-reachable
    function leave() {
        if (canGoBack)
            _stepBack();
        else if (startEntry)
            openEntry(startEntry);
        else
            _show("home", "", null, -1);
        forwardHistory = [];
        nowPlayingOpen = false;
    }

    // a deleted playlist or custom page: back and forward must not open it again, nor stay put where it was between
    // two visits of one route. The top of both stacks is their last entry, next to the current route.
    function forget(target, id) {
        const kept = e => e.page !== target || e.itemId !== id;
        const same = (a, b) => a.page === b.page && a.itemId === b.itemId && a.view === b.view;
        const tidy = stack => stack.filter(kept).filter((e, i, a) => !same(e, a[i + 1] ?? {
                    "page": page,
                    "itemId": itemId
                }));
        history = tidy(history);
        forwardHistory = tidy(forwardHistory);
    }

    readonly property bool lyricsOn: UiConfig.lyricsOn
    onLyricsOnChanged: {
        if (lyricsOn)
            return;
        karaokeOpen = false;
        if (panel === "lyrics")
            _setPanelByApp("");
        viewPanes = viewPanes.filter(p => p !== "lyrics");
    }

    // pane: "lyrics" | "queue", or "" for what was open last
    function openNowPlaying(pane) {
        viewPanes = pane ? [pane] : UiConfig.startPanes;
        nowPlayingOpen = true;
    }

    function openKaraoke() {
        if (lyricsOn && nowPlayingOpen)
            karaokeOpen = true;
    }

    // remembered for the next opening
    function setViewPanes(panes) {
        viewPanes = panes;
        SettingsData.lastPane = panes.join(" ");
    }

    // shows pane in the full view, or hides it when it already shows
    function toggleViewPane(pane) {
        setViewPanes(Layouts.toggleViewPane(viewPanes, pane, viewPaneSingle));
    }

    function escapeNowPlaying() {
        if (karaokeOpen)
            karaokeOpen = false;
        else if (viewPaneCovers)
            setViewPanes([]);
        else
            nowPlayingOpen = false;
    }

    // opens the side panel on view, or closes it when it already shows view
    function togglePanel(view) {
        panel = panel === view ? "" : view;
    }

    // The panel also opens by itself (AutoPanel). panelAuto: the app opened the shown or last panel, which then
    // never covers the page. Set by the main window: the page area's width, whether the window and what plays are
    // known and on screen, and whether something stands over the pages.
    property bool panelAuto: false
    property real panelRoom: 0
    property bool panelReady: false
    property bool panelBlocked: false
    // Set while a window that just came up takes its size, so its panel stands there without moving. The compositor
    // may name the final size only after the first frame.
    property bool panelPlacing: false
    readonly property int panelSettleDelay: 500
    readonly property Timer _panelSettle: Timer {
        interval: root.panelSettleDelay
        onTriggered: root.panelPlacing = false
    }
    // the app closed its panel for a narrow window and brings it back
    property bool _panelReturns: false
    readonly property string panelMove: AutoPanel.move({
        "ready": panelReady,
        "panel": panel,
        "auto": panelAuto,
        "closed": SettingsData.panelClosed,
        "returns": _panelReturns,
        "blocked": panelBlocked || nowPlayingOpen,
        "loaded": hasTrack,
        "playing": PlayerService.playing,
        "width": panelRoom,
        "minWidth": PlayerMetrics.autoPanelMinWidth,
        "slack": PlayerMetrics.autoPanelSlack
    })
    // later, as a resize changes several of these one after another
    onPanelMoveChanged: Qt.callLater(_movePanel)
    onPanelReadyChanged: {
        if (panelReady) {
            panelPlacing = true;
            _panelSettle.restart();
        }
        Qt.callLater(_movePanel);
    }
    onPanelRoomChanged: {
        if (panelPlacing)
            _panelSettle.restart();
    }

    function _movePanel() {
        if (!panelReady)
            return;
        const move = panelMove;
        if (move === "open") {
            panelAuto = true;
            _panelReturns = false;
            _setPanelByApp(Layouts.sidePanelView(UiConfig.panes, SettingsData.panelView));
        } else if (move === "close") {
            _panelReturns = hasTrack;
            _setPanelByApp("");
        }
    }

    function _setPanelByApp(view) {
        _panelByApp = true;
        panel = view;
        _panelByApp = false;
    }

    // Any other change is the user's: opening and closing are remembered, and so is the view a panel showing the queue
    // or the lyrics was last on, for the lyrics and queue toggle. A button that opens the only view it has leaves that
    // choice alone.
    property bool _panelByApp: false
    property bool _panelOpening: false
    property string _panelWas: ""
    onPanelChanged: {
        const was = _panelWas;
        _panelWas = panel;
        if (_panelByApp)
            return;
        // switching the view of an open panel leaves it as whoever opened it left it
        if (was === "" || panel === "") {
            panelAuto = false;
            _panelReturns = false;
            SettingsData.panelClosed = panel === "";
        }
        if (!_panelOpening && (panel === "lyrics" || panel === "queue"))
            SettingsData.panelView = panel;
    }

    // the lyrics and queue toggle: closes the open panel, else opens the remembered view
    function toggleSidePanel() {
        if (panel !== "") {
            panel = "";
            return;
        }
        const views = UiConfig.panes;
        const view = Layouts.sidePanelView(views, SettingsData.panelView);
        _panelOpening = views.length < 2;
        panel = view;
        _panelOpening = false;
    }

    // Settings → Now playing on one of its sub pages ("bar")
    function customize(surface) {
        openSettings("nowplaying/" + surface);
    }

    // a now-playing button's action. context: "bar" (lyrics and the queue open the main window's panel) or "view"
    // (the full view's pane)
    function runElement(type, context) {
        // the item a start shows while its track isn't known is no track to act on
        const track = PlayerService.current?.pending === true ? null : PlayerService.current;
        switch (type) {
        case "shuffle":
            PlayerService.toggleShuffle();
            return;
        case "repeat":
            PlayerService.cycleRepeat();
            return;
        case "previous":
            PlayerService.previous();
            return;
        case "next":
            PlayerService.next();
            return;
        case "playPause":
            PlayerService.toggle();
            return;
        case "sidePanel":
            toggleSidePanel();
            return;
        case "speed":
            speedPickerOpen = true;
            return;
        case "sleep":
            sleepPickerOpen = true;
            return;
        case "device":
        case "castTarget":
            devicePickerOpen = true;
            return;
        case "favorite":
            PlayerService.setFavorite("track", track, CatalogService.withMarks(track)?.favorite !== true);
            return;
        case "lyrics":
        case "queue":
        case "playingFrom":
            {
                const pane = type === "playingFrom" ? "queue" : type;
                if (context === "view")
                    toggleViewPane(pane);
                else if (context === "bar")
                    togglePanel(pane);
                else
                    openNowPlaying(pane);
                return;
            }
        case "addToPlaylist":
            if (track)
                pickPlaylist([track]);
            return;
        case "goToAlbum":
            if (track?.albumId)
                openAlbumOf(track);
            return;
        case "goToArtist":
            {
                const linked = (track?.artists ?? []).find(a => a.id !== "");
                if (linked)
                    openArtist(linked);
                else if ((track?.artistId ?? "") !== "")
                    openArtist({
                        "id": track.artistId,
                        "name": ""
                    });
                return;
            }
        case "details":
            if (track)
                showDetails("track", track);
            return;
        }
    }

    // reason: "queue" when the tracks are the queue being saved, which is no add by hand
    function pickPlaylist(tracks, reason) {
        playlistPickReason = reason ?? "";
        playlistPick = tracks;
    }

    // label: the field's label; empty means "Name"
    function prompt(title, initial, confirmText, callback, label) {
        promptRequested(title, initial, confirmText, callback, label ?? "");
    }

    signal servicesAsked

    // the question about online services again, after it was closed without an answer
    function askServices() {
        servicesAsked();
    }

    function openSettings(page) {
        settingsRequested(page);
    }

    // entry: a settings search entry (page, subView, title, isPage)
    function openSettingsAt(entry) {
        settingsAtRequested(entry);
    }

    function pickSaveFolder(target) {
        saveFolderRequested(target);
    }

    function confirm(title, text, confirmText, callback) {
        confirmRequested(title, text, confirmText, callback);
    }

    function showDetails(kind, item) {
        // the track of an open menu can have left the library
        if (!item)
            return;
        details = {
            "kind": kind,
            "item": item
        };
    }

    // Removes playlist entries (positions in the playlist and the tracks shown there) and offers Undo, which puts them
    // back.
    function removeFromPlaylist(id, positions, tracks) {
        const p = PlaylistService.playlist(id);
        const entries = PlaylistService.entriesAt(id, positions, tracks);
        if (!p || entries.length === 0 || !PlayerService.allows("playlistRemove", p))
            return;
        const removal = PlaylistService.removeEntries(id, entries);
        offerUndo(I18n.tr("Removed from %1", "toast after removing tracks from a playlist, %1 is the playlist").arg(p.name), () => PlaylistService.restoreRemoval(removal));
    }

    // Removes a queue entry and offers Undo, which puts the track back at its place.
    // indexes: queue positions; done() runs once they are removed
    function removeFromQueue(indexes, done) {
        const at = indexes.filter(i => PlayerService.queue[i]).sort((a, b) => a - b);
        if (at.length === 0)
            return;
        const refs = at.map(i => ({
                    "library": PlayerService.queue[i].library,
                    "id": PlayerService.queue[i].id
                }));
        for (let k = at.length - 1; k >= 0; k--)
            PlayerService.queueRemove(at[k]);
        if (done)
            done();
        // "at" past the end appends, and only then do the tracks get back where they were queued from
        offerUndo(I18n.tr("Removed from the queue", "toast after removing a track from the queue"), () => DaemonBridge.request("queue.add", {
                "tracks": refs,
                "at": 1000000000
            }, I18n.tr("Couldn't add to the queue", "toast when adding tracks to the play queue fails"), q => {
                // appended in queue order; moving each back in that order leaves the later ones in place
                const start = (q.items ?? []).length - refs.length;
                at.forEach((to, k) => {
                    if (start + k > to)
                        DaemonBridge.request("queue.move", {
                            "from": start + k,
                            "to": to
                        }, I18n.tr("Couldn't restore the queue order", "toast when undoing a queue removal can't put a track back in place"));
                });
            }));
    }

    // folderId "" takes the playlist out of its folder; the toast's Undo puts it back where it was
    function moveToFolder(id, folderId) {
        const was = PlaylistService.folderOfPlaylist[id] ?? "";
        if (folderId === was)
            return;
        PlaylistService.moveToFolder(id, folderId, () => root.offerMoveUndo(id, PlaylistService.folder(folderId)?.name ?? "", was));
    }

    function offerMoveUndo(id, name, was) {
        offerUndo(name === "" ? I18n.tr("Removed from folder", "toast after taking a playlist out of its folder") : I18n.tr("Moved to %1", "toast after moving a playlist into a folder, %1 is the folder").arg(name), () => PlaylistService.moveToFolder(id, was));
    }

    // Imports a file: a song list is matched and checked on its own page, any other file opens as the playlist it becomes
    function importFile(path) {
        ImportService.open(path, started => {
            if (started)
                go("import");
            else
                root.importListsRequested();
        }, playlist => go("playlist", playlist));
    }

    // Deletes a playlist: held back behind the undo toast.
    function deletePlaylist(id) {
        const p = PlaylistService.playlist(id);
        if (!p)
            return;
        PlaylistService.setHidden(id, true);
        forget("playlist", id);
        if (page === "playlist" && itemId === id)
            leave();
        offerUndo(I18n.tr("Deleted \"%1\"", "toast after deleting a playlist").arg(p.name), () => PlaylistService.setHidden(id, false), done => {
            UiConfig.removeEntry("playlist", id);
            PlaylistService.deletePlaylist(id, done);
        });
    }

    // kind: the library kind to add; none lets the dialog ask. A kind whose library has no account opens that
    // library's Log in instead.
    function addLibrary(kind) {
        wantAddLibrary = kind || "any";
        openSettings("libraries");
    }

    function notify(text) {
        _post(text, "", null);
    }

    // A toast with a button that runs `run`, e.g. Open folder.
    function notifyAction(text, label, run) {
        _post(text, label, run);
    }

    function _post(text, label, run) {
        const entry = {
            "text": text,
            "label": label,
            "run": run,
            "at": Date.now()
        };
        if (NoticeQueue.waits(notice, text, readTimer.running, _undoOffered))
            _waiting = NoticeQueue.add(_waiting, entry);
        else
            _showNotice(entry);
    }

    function _showNotice(entry) {
        notice = entry.text;
        noticeUndo = entry.run;
        _undoInEdit = false;
        noticeActionLabel = entry.label;
        noticeTimer.interval = entry.label === "" ? PlayerMetrics.snackbarDuration : PlayerMetrics.undoDuration;
        noticeTimer.restart();
        readTimer.restart();
    }

    // After removing something: a toast with Undo. commit(done), when given, is the removal itself,
    // held back until the toast ends.
    function offerUndo(text, undo, commit) {
        _settle(null);
        notice = text;
        noticeUndo = undo;
        _undoInEdit = editing && _edited;
        noticeActionLabel = "";
        _pendingCommit = commit ?? null;
        noticeTimer.interval = PlayerMetrics.undoDuration;
        noticeTimer.restart();
        readTimer.stop();
    }

    function showSheet(sheet, shown) {
        const rest = sheets.filter(s => s !== sheet);
        sheets = shown ? rest.concat([sheet]) : rest;
    }

    function showFab(fab, shown) {
        const rest = fabs.filter(f => f !== fab);
        fabs = shown ? rest.concat([fab]) : rest;
    }

    function showMenu(menu, shown) {
        if (shown)
            menus = menus.filter(m => m !== menu).concat([menu]);
        else
            // later: a picked entry closes the menu before it runs
            Qt.callLater(_dropMenus);
    }

    function _dropMenus() {
        menus = menus.filter(m => m?.opened === true);
    }

    function undo() {
        const run = noticeUndo;
        _pendingCommit = null;
        _clearNotice();
        run?.();
        _showWaiting();
    }

    // messages that wait for the toast on screen (NoticeQueue)
    readonly property bool _undoOffered: noticeUndo !== null && noticeActionLabel === ""
    property var _waiting: []

    function _showWaiting() {
        const next = NoticeQueue.next(_waiting, Date.now(), PlayerMetrics.noticeMaxAge, readTimer.running, _undoOffered);
        _waiting = next.rest;
        if (next.entry)
            _showNotice(next.entry);
    }

    readonly property Timer _readTimer: Timer {
        id: readTimer
        interval: PlayerMetrics.noticeReadDuration
        onTriggered: {
            if (!root._undoOffered)
                root._showWaiting();
        }
    }

    function _clearNotice() {
        noticeTimer.stop();
        readTimer.stop();
        notice = "";
        noticeUndo = null;
        noticeActionLabel = "";
    }

    // runs a held-back removal before the window quits; done() once the daemon has it
    function flushUndo(done) {
        if (!_pendingCommit) {
            done();
            return;
        }
        quitFallback.callback = done;
        quitFallback.start();
        _settle(() => {
            quitFallback.stop();
            done();
        });
    }

    // stops the player and the window; a held-back removal is saved first
    function quitPlayer() {
        flushUndo(() => SuggestionService.finish(() => DaemonBridge.request("daemon.quit", null, I18n.tr("Couldn't quit the player", "toast when quitting the player fails"))));
    }

    function _settle(done) {
        const commit = _pendingCommit;
        _pendingCommit = null;
        commit?.(done);
    }

    readonly property Timer _noticeTimer: Timer {
        id: noticeTimer
        interval: PlayerMetrics.snackbarDuration
        onTriggered: {
            root._clearNotice();
            root._settle(null);
            root._showWaiting();
        }
    }

    // a daemon that doesn't answer mustn't keep the window open
    readonly property int quitFallbackDelay: 2000
    readonly property Timer _quitFallback: Timer {
        id: quitFallback
        property var callback: null
        interval: root.quitFallbackDelay
        onTriggered: callback?.()
    }

    readonly property Connections _bridgeNotices: Connections {
        target: DaemonBridge
        function onNoticeAction(text, label, run) {
            root.notifyAction(text, label, run);
        }
    }

    // set before this window exists too: a bound handler runs once at creation
    readonly property bool _settingsBroken: SettingsData.fileBroken
    on_SettingsBrokenChanged: {
        if (_settingsBroken)
            notify(I18n.tr("Couldn't read settings", "toast when the settings file is invalid and a copy was kept"));
    }

    // the list can be refused before this window exists
    readonly property string _playlistsUnavailable: PlaylistService.unavailable
    on_PlaylistsUnavailableChanged: {
        if (_playlistsUnavailable !== "")
            notify(_playlistsUnavailable);
    }

    readonly property Connections _serviceNotices: Connections {
        target: PlayerService
        function onNotice(text) {
            root.notify(text);
        }
    }
}
