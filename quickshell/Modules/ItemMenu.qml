pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Widgets
import "../Services/Transfer.js" as Transfer

// The ⋮ menu, right-click menu and hover buttons of one item or of a set of tracks, as set up for `type` in
// Settings → Pages → Buttons and menus. TrackMenu and MediaMenu say which actions there are and what they do.
Item {
    id: root

    property string type: ""
    // "menu" (the ⋮ button, the Menu key) | "context" (right-click)
    property string zone: "menu"
    // a settings preview: the menus open as set up, and choosing an entry only closes them
    property bool preview: false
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

    // [the configured entries, the entries that follow them after a divider]
    function sections() {
        return [entries(zone), []];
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

    // A zone's entries in order, dividers collapsed. An entry marked inert keeps its place only with keepInert.
    function entries(zone, keepInert) {
        const out = [];
        for (const i of UiConfig.item(type)?.zones[zone] ?? []) {
            if (i.hidden || !UiConfig.isKnown(i.type))
                continue;
            if (i.type === "divider") {
                if (out.length > 0 && !out[out.length - 1].divider)
                    out.push({
                        "divider": true
                    });
                continue;
            }
            const e = action(i.type);
            if (e && (keepInert || !e.inert))
                out.push(e);
        }
        while (out.length > 0 && out[out.length - 1].divider)
            out.pop();
        return out;
    }

    function menuModel() {
        const [list, tail] = sections();
        if (tail.length > 0)
            return list.concat(list.length > 0 ? [
                {
                    "divider": true
                }
            ] : []).concat(tail);
        return list.length > 0 ? list : [
            {
                "id": "",
                "text": I18n.tr("No actions. Set them up in Buttons and menus.", "an item menu with every action removed"),
                "enabled": false
            }
        ];
    }

    // The entries about suggesting an artist ({library, artistId, artist}, null for none), after the configured ones.
    // pageOnly: the artist's own page, where only hiding applies.
    function suggestionEntries(artist, pageOnly) {
        if (!artist || preview)
            return [];
        // of several artists only the first is meant, so it is named
        const named = artist.several === true && artist.artist !== "";
        if (RecommendationService.hidesArtist(artist))
            return [
                {
                    "id": "unhideArtist",
                    "text": named ? I18n.tr("Unhide %1", "menu action: suggest a hidden artist again, %1 is the artist").arg(artist.artist) : I18n.tr("Unhide artist", "menu action: suggest a hidden artist again"),
                    "icon": "visibility"
                }
            ];
        const hide = {
            "id": "hideArtist",
            "text": named ? I18n.tr("Hide %1", "menu action: never suggest this artist, %1 is the artist").arg(artist.artist) : I18n.tr("Hide artist", "menu action: never suggest this artist"),
            "icon": "visibility_off"
        };
        return pageOnly ? [hide] : [
            {
                "id": "suggestLess",
                "text": named ? I18n.tr("Suggest less of %1", "menu action, %1 is an artist").arg(artist.artist) : I18n.tr("Suggest less of this artist", "menu action"),
                "icon": "thumb_down"
            },
            hide];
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
        case "hideArtist":
            RecommendationService.hide(artist);
            Router.offerUndo(I18n.tr("Hid %1 from suggestions", "toast, %1 is an artist").arg(name), undo);
            return true;
        case "unhideArtist":
            RecommendationService.unhide(artist);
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
        zone = x === undefined ? "menu" : "context";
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
    Component.onDestruction: _openToken++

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
            onTriggered: id => {
                if (!root.preview)
                    Router.openArtist(root.linkedArtists.find(a => a.id === id) ?? {
                        "id": id
                    });
            }
        }
    }

    Loader {
        id: otherLoader
        active: root._otherBuilt
        sourceComponent: root.otherSubmenu
    }
}
