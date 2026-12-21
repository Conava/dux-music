pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Widgets
import "../Services/Transfer.js" as Transfer

// The actions of an album, artist, playlist or genre wherever one shows (tiles, rows, its own page), as set up for
// its type: the ⋮ menu, the right-click menu and the hover buttons. A page adds its own entries with `extra` and
// handles them in `extraTriggered`.
Item {
    id: root

    // "album" | "artist" | "playlist" | "genre"
    property string kind: "album"
    property var item: null
    property var extra: []
    // "menu" (the ⋮ button, the Menu key) | "context" (right-click)
    property string zone: "menu"
    // a settings preview: the menus open as set up, and choosing an entry only closes them
    property bool preview: false

    readonly property string type: kind
    readonly property bool opened: (_menu?.opened ?? false) || (_artistMenu?.opened ?? false)
    readonly property var hoverEntries: item ? entries("hover").filter(e => !e.divider) : []
    readonly property bool favorite: (kind === "artist" ? CatalogService.withArtistMarks(item) : CatalogService.withAlbumMarks(item))?.favorite === true
    readonly property var linkedArtists: (item?.artists ?? []).filter(a => a.id !== "")
    readonly property bool server: kind === "playlist" && item?.kind === "server"
    readonly property bool onHome: (UiConfig.surface("home")?.zones.shelves ?? []).some(s => s.type === kind && s.options.source === (item?.id ?? ""))
    readonly property bool pinned: kind !== "album" && UiConfig.isPinned(kind, item?.id ?? "")

    property Item _anchor: null
    property real _x: 0
    property real _y: 0
    property bool _atPointer: false

    signal extraTriggered(string id)

    // without x, y: the ⋮ menu under anchor; with them: the right-click menu at that point. It opens at once with what is
    // known, or when the daemon has answered about the item if that comes within openWait; later answers fill in.
    function open(anchor, x, y) {
        if (_opening)
            return;
        _anchor = anchor;
        _atPointer = x !== undefined;
        _x = x ?? 0;
        _y = y ?? 0;
        zone = _atPointer ? "context" : "menu";
        touched = true;
        _opening = true;
        const token = ++_openToken;
        const self = root;
        const go = () => {
            if (token !== self._openToken)
                return;
            self._openToken++;
            (transferParts.item as TransferParts)?.wait.stop();
            self.menuBuilt = true;
            self.shownModel = self.menuModel();
            if (self._atPointer)
                self._menu.open(self._anchor, self._x, self._y);
            else
                self._menu.open(self._anchor);
            self._opening = false;
        };
        _go = go;
        if (kind === "playlist" && !server && item?.id !== undefined && !(item.live ?? false))
            PlaylistService.loadPlaylist(item.id, () => {});
        if (saveRef) {
            (transferParts.item as TransferParts)?.wait.restart();
            TransferService.ask([saveRef], [], go);
        } else {
            go();
        }
    }

    // set at the first open: nothing of the Save entries is computed or built before (tiles and rows hold one menu each)
    property bool touched: false
    property var _go: null
    property bool _opening: false
    property int _openToken: 0
    readonly property int openWaitMs: 120

    // a tile recycled for another item, or gone, has no menu to open any more
    onItemChanged: {
        _openToken++;
        _opening = false;
        (transferParts.item as TransferParts)?.wait.stop();
    }
    Component.onDestruction: _openToken++

    // a page's own entry (extra)
    function entry(id, text, icon, blocker) {
        return {
            "id": id,
            "text": text,
            "icon": icon,
            "enabled": (blocker ?? "") === "",
            "description": blocker ?? ""
        };
    }

    // null: the action doesn't apply to this kind (or this item)
    function action(id) {
        const plain = entry(id, UiConfig.actionLabel(kind, id), UiConfig.actionIcon(kind, id));
        switch (id) {
        case "play":
            return kind !== "genre" ? plain : null;
        case "shuffle":
            return plain;
        case "playNext":
        case "addToQueue":
            return kind === "album" || kind === "playlist" ? plain : null;
        case "addToPlaylist":
        case "goToArtist":
            return kind === "album" ? plain : null;
        case "details":
            return kind === "album" || kind === "artist" ? plain : null;
        case "favorite":
            if (kind !== "album" && kind !== "artist")
                return null;
            return Object.assign(entry(id, favorite ? I18n.tr("Remove from favorites", "track menu action") : I18n.tr("Add to favorites", "track menu action"), "favorite", PlayerService.whyNot("favorite", item)), {
                "iconFilled": !favorite
            });
        case "keepOffline":
            {
                const keep = SettingsService.keepState(kind, item);
                if (kind === "genre" || !keep.shown && !preview)
                    return null;
                return Object.assign(entry(id, keep.kept ? I18n.tr("Remove from this device", "menu action that stops keeping an item offline") : plain.text, plain.icon, keep.blocker), {
                    "iconFilled": !keep.kept
                });
            }
        case "pin":
            if (kind === "album")
                return null;
            return Object.assign(entry(id, pinned ? I18n.tr("Unpin from navigation", "pin button") : plain.text, plain.icon), {
                "iconFilled": !pinned
            });
        case "addToHome":
            if (kind !== "playlist")
                return null;
            return entry(id, plain.text, plain.icon, onHome ? I18n.tr("Already on home", "an item that is already a home shelf") : "");
        case "rename":
            return kind === "playlist" ? entry(id, plain.text, plain.icon, PlayerService.whyNot("playlistEdit", item)) : null;
        case "duplicate":
            return kind === "playlist" ? plain : null;
        case "export":
            return kind === "playlist" ? entry(id, plain.text, plain.icon, server ? I18n.tr("Only local playlists can be exported", "why export is disabled for a server playlist") : "") : null;
        case "delete":
            return kind === "playlist" ? entry(id, plain.text, plain.icon, PlayerService.whyNot("playlistDelete", item)) : null;
        }
        return null;
    }

    // A zone's entries in order, dividers collapsed
    function entries(zone) {
        const out = [];
        for (const i of UiConfig.item(kind)?.zones[zone] ?? []) {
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
            if (e)
                out.push(e);
        }
        while (out.length > 0 && out[out.length - 1].divider)
            out.pop();
        return out;
    }

    // the item Save to folder acts on; null for a playlist of this device, whose remote tracks it saves one by one
    readonly property var saveRef: touched && kind !== "genre" && OnlineCatalogService.saveCapable(item?.library ?? "") && (kind !== "playlist" || server || item?.live === true) ? Transfer.itemRef(kind, item?.id) : null
    readonly property var localSaveTracks: touched && kind === "playlist" && !server && item?.live !== true && item ? PlaylistService.playlistTracks(item.id).filter(t => OnlineCatalogService.saveCapable(t.library)) : []
    readonly property bool saves: saveRef !== null || localSaveTracks.length > 0

    // Entries for what a library offers (saving files): not in the page editor, always after the configured ones
    function sourceEntries() {
        return saves && saver && !preview ? saver.entries() : [];
    }

    // then(tracks) with the item's tracks; a live item (outside the synced library) holds them or asks its library
    function withTracks(then) {
        const it = item;
        if (it.live) {
            OnlineCatalogService.itemTracks(kind, it, then);
            return;
        }
        if (kind === "album")
            CatalogService.withAlbumTracks(it.id, then);
        else
            PlaylistService.loadPlaylist(it.id, () => then(PlaylistService.playlistTracks(it.id)));
    }

    // anchor: the hover button the action ran from, for a menu that follows (several artists)
    function run(id, anchor) {
        if (preview)
            return;
        const it = item;
        // a live album or playlist isn't in the catalog: its own tracks play, queue and join playlists
        if (it.live && (kind === "album" || kind === "playlist")) {
            switch (id) {
            case "play":
            case "shuffle":
                PlayerService.playLive(kind, it, id === "shuffle");
                return;
            case "playNext":
            case "addToQueue":
                withTracks(tracks => PlayerService.enqueue(tracks, id === "playNext"));
                return;
            case "addToPlaylist":
                withTracks(tracks => Router.pickPlaylist(tracks));
                return;
            }
        }
        switch (id) {
        case "play":
        case "shuffle":
            if (kind === "album")
                PlayerService.playAlbum(it.id, id === "shuffle");
            else if (kind === "artist")
                PlayerService.playArtist(it, id === "shuffle");
            else if (kind === "genre")
                // Shuffles the genre's tracks loaded so far; a daemon-side genre shuffle when libraries get big
                PlayerService.shuffleTracks(CatalogService.query("tracks", {
                    "filters": {
                        "genre": it.id
                    }
                }), {
                    "type": "genre",
                    "id": it.id
                }, false);
            else
                PlayerService.playPlaylist(it.id, id === "shuffle");
            return;
        case "playNext":
        case "addToQueue":
            if (kind === "album")
                CatalogService.enqueueAlbum(it.id, id === "playNext");
            else
                PlaylistService.enqueuePlaylist(it.id, id === "playNext");
            return;
        case "addToPlaylist":
            CatalogService.withAlbumTracks(it.id, tracks => Router.pickPlaylist(tracks));
            return;
        case "favorite":
            PlayerService.setFavorite(kind, it, !root.favorite);
            return;
        case "goToArtist":
            if (root.linkedArtists.length > 1)
                Qt.callLater(() => {
                    root.artistBuilt = true;
                    const m = _artistMenu;
                    if (anchor)
                        m.open(anchor);
                    else if (root._atPointer)
                        m.open(root._anchor, root._x, root._y);
                    else
                        m.open(root._anchor);
                });
            else
                Router.openArtist(root.linkedArtists[0] ?? {
                    "id": it.artistId,
                    "name": ""
                });
            return;
        case "details":
            Router.showDetails(kind, it);
            return;
        case "keepOffline":
            SettingsService.setKept(kind, it, !SettingsService.keepState(kind, it).kept);
            return;
        case "rename":
            Router.prompt(I18n.tr("Rename playlist", "playlist menu action"), it.name, I18n.tr("Save", "dialog confirm button"), name => PlayerService.renamePlaylist(it.id, name));
            return;
        case "duplicate":
            PlayerService.duplicatePlaylist(it.id, copy => Router.go("playlist", copy));
            return;
        case "export":
            Router.prompt(I18n.tr("Export playlist", "playlist menu action"), "~/" + it.name.replace(/\//g, "-") + ".m3u8", I18n.tr("Export", "custom theme action"), path => PlayerService.exportPlaylist(it.id, Paths.expandTilde(path)), I18n.tr("File (.m3u8 or .pls)", "playlist export path field"));
            return;
        case "addToHome":
            {
                const home = UiConfig.surface("home");
                UiConfig.setSurface("home", {
                    "zones": {
                        "shelves": home.zones.shelves.concat([
                            {
                                "type": kind,
                                "options": {
                                    "source": it.id
                                }
                            }
                        ])
                    }
                });
                return;
            }
        case "pin":
            if (pinned)
                UiConfig.unpin(kind, it.id);
            else
                UiConfig.pin(kind, it.id, it.name);
            return;
        case "delete":
            Router.deletePlaylist(it.id);
            return;
        case "saveHere":
        case "saveAsk":
        case "saveStop":
        case "openFolder":
            saver?.run(id);
            return;
        }
        extraTriggered(id);
    }

    component TransferParts: Item {
        readonly property alias actions: saveActions
        readonly property alias wait: openWait

        SaveActions {
            id: saveActions
            ref: root.saveRef
            trackRefs: () => PlayerService.refsOf(root.localSaveTracks)
            watching: root.opened || root._opening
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

    // built when the menu is first opened
    Loader {
        id: transferParts
        active: root.touched

        sourceComponent: TransferParts {}
    }

    // The menu's rows as the state says now, and as they show: a later answer fills in around the entry the pointer is on
    readonly property var liveModel: menuBuilt && item && (opened || _opening) ? menuModel() : []
    property var shownModel: []

    onLiveModelChanged: settleNow()

    function settleNow() {
        if (menuBuilt && (opened || _opening))
            shownModel = Transfer.settleModel(shownModel, liveModel, highlightedId());
    }

    function highlightedId() {
        const m = _menu;
        return m && m.opened && m.highlightIndex >= 0 ? (shownModel[m.highlightIndex]?.id ?? "") : "";
    }

    function menuModel() {
        const list = entries(zone).concat(sourceEntries());
        if (extra.length > 0)
            return list.concat(list.length > 0 ? [
                {
                    "divider": true
                }
            ] : []).concat(extra);
        return list.length > 0 ? list : [
            {
                "id": "",
                "text": I18n.tr("No actions. Use Edit page to add some.", "an item menu with every action removed"),
                "enabled": false
            }
        ];
    }

    // the menus are built on first use: tiles and rows hold one MediaMenu each
    property bool menuBuilt: false
    readonly property DMenu _menu: menuLoader.item as DMenu
    readonly property DMenu _artistMenu: artistLoader.item as DMenu
    property bool artistBuilt: false

    Loader {
        id: menuLoader
        active: root.menuBuilt
        sourceComponent: DMenu {
            model: root.shownModel
            onTriggered: id => root.run(id)
        }
    }

    Loader {
        id: artistLoader
        active: root.artistBuilt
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
}
