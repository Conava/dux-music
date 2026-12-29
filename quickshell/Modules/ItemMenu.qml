pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Widgets
import "../Services/Transfer.js" as Transfer

// The ⋮ menu, right-click menu and hover buttons of one item or of a set of tracks. `type` fixes their actions and
// groups (Layouts.js); TrackMenu and MediaMenu say which of them apply and what they do.
Item {
    id: root

    property string type: ""
    // set at the first open and kept: nothing of the menu or its Save entries is computed or built before
    property bool touched: false
    property bool hasSubject: true
    property var linkedArtists: []

    readonly property bool opened: (_menu?.opened ?? false) || (_artistMenu?.opened ?? false) || (_otherMenu?.opened ?? false)

    // what Download to folder acts on: one item, else the tracks of saveTrackRefs
    property var saveRef: null
    property var saveTrackRefs: () => []
    property string saveBlocker: ""
    // tracks whose cache state the menu follows while it is open
    property var watchedTracks: []

    // the menu has an entry that depends on the offline cache's rules
    property bool followsCache: false

    // a second submenu next to the artists', a DMenu
    property Component otherSubmenu: null

    // The five below are for the menus built on this one.
    // null: the action doesn't apply
    function action(id) {
        return null;
    }

    // entries whose presence or words depend on more than the action: what a library offers, suggestions, a page's own
    function otherEntries() {
        return [];
    }

    // what follows the groups after a divider, under its own heading
    function appendix() {
        return [];
    }

    // what to ask the daemon about before the menu opens, {items, tracks}; null to open at once
    function request() {
        return null;
    }

    function prepare() {
    }

    // anchor: the hover button the action ran from, for a menu that follows (several artists)
    function run(id, anchor) {
    }

    // the hover buttons; an entry marked inert keeps its place so the rows stay aligned
    function hoverList() {
        return UiConfig.hoverActions(type).map(id => action(id)).filter(e => e !== null);
    }

    function menuModel() {
        const list = UiConfig.menuActions(type).map(id => action(id)).filter(e => e !== null && !e.inert).concat(otherEntries());
        const grouped = UiConfig.arrangeMenu(type, list);
        const tail = appendix();
        return tail.length > 0 ? grouped.concat([
            {
                "divider": true
            }
        ], tail) : grouped;
    }

    // The entries about suggesting an artist ({library, artistId, artist}, null for none).
    // pageOnly: the artist's own page, where only blocking applies.
    function suggestionEntries(artist, pageOnly) {
        if (!artist)
            return [];
        // of several artists only the first is meant, so it is named
        const named = artist.several === true && artist.artist !== "";
        if (BlockService.artistBlocked(artist))
            return [
                {
                    "id": "unblockArtist",
                    "text": named ? I18n.tr("Unblock %1", "menu action, %1 is a blocked artist").arg(artist.artist) : I18n.tr("Unblock artist", "menu action"),
                    "icon": "check_circle"
                }
            ];
        const block = {
            "id": "blockArtist",
            "text": named ? I18n.tr("Block %1", "menu action: never suggest this artist, %1 is the artist").arg(artist.artist) : I18n.tr("Block artist", "menu action: never suggest this artist"),
            "icon": "block"
        };
        return pageOnly ? [block] : [
            {
                "id": "suggestLess",
                "text": named ? I18n.tr("Suggest less of %1", "menu action, %1 is an artist").arg(artist.artist) : I18n.tr("Suggest less of this artist", "menu action"),
                "icon": "thumb_down"
            },
            block];
    }

    // true when id was one of them
    function runSuggestion(id, artist) {
        const undo = () => RecommendationService.undo(artist);
        const name = artist?.artist || I18n.tr("Artist", "track list column");
        switch (id) {
        case "suggestLess":
            RecommendationService.less(artist);
            Router.offerUndo(I18n.tr("Suggesting less of %1", "toast, %1 is an artist").arg(name), undo);
            return true;
        case "blockArtist":
            BlockService.blockArtist(artist);
            Router.offerUndo(I18n.tr("Blocked", "toast after a song is blocked"), () => BlockService.unblockArtist(artist));
            return true;
        case "unblockArtist":
            BlockService.unblockArtist(artist);
            return true;
        }
        return false;
    }

    function goToArtist(artistId, anchor) {
        if (linkedArtists.length > 1)
            openSubmenu("artist", anchor);
        else
            Router.openArtist(linkedArtists[0] ?? {
                "id": artistId,
                "name": ""
            });
    }

    // A submenu opens once the main menu's popup is gone: the popup outlives `opened` while it fades, and a
    // second popup made meanwhile is refused by the compositor, so the submenu would be open but never shown.
    property string _pendingSubmenu: ""
    property var _pendingAnchor: null
    readonly property bool _menuGone: !_menu || (!_menu.opened && _menu.t === 0)
    on_MenuGoneChanged: Qt.callLater(_flushSubmenu)

    // kind: "artist" | "other"
    function openSubmenu(kind, anchor) {
        _pendingSubmenu = kind;
        _pendingAnchor = anchor;
        Qt.callLater(_flushSubmenu);
    }

    function _flushSubmenu() {
        if (!_pendingSubmenu || !_menuGone)
            return;
        const kind = _pendingSubmenu;
        const anchor = _pendingAnchor;
        _pendingSubmenu = "";
        _pendingAnchor = null;
        if (kind === "artist")
            _artistBuilt = true;
        else
            _otherBuilt = true;
        const menu = kind === "artist" ? _artistMenu : _otherMenu;
        if (anchor)
            menu.open(anchor);
        else
            menu.openLike(_menu);
    }

    // without x, y: the ⋮ menu under anchor; with them: the right-click menu at that point. It opens at once with what is
    // known, or when the daemon has answered if that comes within openWaitMs; later answers fill in.
    function open(anchor, x, y) {
        if (_opening)
            return;
        touched = true;
        _opening = true;
        const token = ++_openToken;
        const self = root;
        const go = () => {
            if (token !== self._openToken)
                return;
            self._openToken++;
            (transferParts.item as TransferParts)?.wait.stop();
            self._menuBuilt = true;
            self.shownModel = self.menuModel();
            if (x === undefined)
                self._menu.open(anchor);
            else
                self._menu.open(anchor, x, y);
            self._opening = false;
        };
        _go = go;
        prepare();
        const ask = request();
        if (!ask) {
            go();
            return;
        }
        (transferParts.item as TransferParts)?.wait.restart();
        TransferService.ask(ask.items, ask.tracks, go);
    }

    property var _go: null
    property bool _opening: false
    property int _openToken: 0
    readonly property int openWaitMs: 120

    // for a row or tile recycled for something else: what it was asked to open is gone
    function cancelOpen() {
        _openToken++;
        _opening = false;
        (transferParts.item as TransferParts)?.wait.stop();
    }
    onOpenedChanged: Router.showMenu(root, opened)
    Component.onDestruction: {
        _openToken++;
        if (opened)
            Router.showMenu(root, false);
    }

    // The rows as the state says now, and as they show: a later answer fills in around the entry the pointer is on, and
    // what was held back lands when the pointer moves to another row or leaves. Closed, nothing is computed.
    readonly property var liveModel: _menuBuilt && hasSubject && (opened || _opening) ? menuModel() : []
    property var shownModel: []

    onLiveModelChanged: settleNow()

    function settleNow() {
        if (_menuBuilt && (opened || _opening))
            shownModel = Transfer.settleModel(shownModel, liveModel, highlightedId());
    }

    function highlightedId() {
        const m = _menu;
        return m && m.opened && m.highlightIndex >= 0 ? (shownModel[m.highlightIndex]?.id ?? "") : "";
    }

    // what the transfer entries need, built when the menu is first opened: the Save entries, the watch on the menu's
    // tracks (followed while it is open, whether or not a row shows them), the wait for the daemon's answer and the
    // re-settling of rows as the pointer moves
    component TransferParts: Item {
        readonly property alias actions: saveActions
        readonly property alias wait: openWait

        SaveActions {
            id: saveActions
            ref: root.saveRef
            trackRefs: root.saveTrackRefs
            blocker: root.saveBlocker
            watching: root.opened || root._opening
        }

        TransferWatch {
            tracks: root.watchedTracks
            active: root.opened || root._opening
        }

        CacheWatch {
            active: root.followsCache && (root.opened || root._opening)
        }

        Timer {
            id: openWait
            interval: root.openWaitMs
            onTriggered: root._go?.()
        }

        Connections {
            target: root._menu

            function onHighlightIndexChanged() {
                root.settleNow();
            }
        }
    }

    readonly property SaveActions saver: (transferParts.item as TransferParts)?.actions ?? null

    Loader {
        id: transferParts
        active: root.touched

        sourceComponent: TransferParts {}
    }

    // the menus are built on first use: every row and tile holds one of these
    property bool _menuBuilt: false
    property bool _artistBuilt: false
    property bool _otherBuilt: false
    readonly property DMenu _menu: menuLoader.item as DMenu
    readonly property DMenu _artistMenu: artistLoader.item as DMenu
    readonly property DMenu _otherMenu: otherLoader.item as DMenu

    Loader {
        id: menuLoader
        active: root._menuBuilt
        sourceComponent: DMenu {
            model: root.shownModel
            onTriggered: id => root.run(id)
        }
    }

    Loader {
        id: artistLoader
        active: root._artistBuilt
        sourceComponent: DMenu {
            model: root.linkedArtists.map(a => ({
                        "id": a.id,
                        "text": a.name,
                        "icon": "artist"
                    }))
            onTriggered: id => Router.openArtist(root.linkedArtists.find(a => a.id === id) ?? {
                    "id": id
                })
        }
    }

    Loader {
        id: otherLoader
        active: root._otherBuilt
        sourceComponent: root.otherSubmenu
    }
}
