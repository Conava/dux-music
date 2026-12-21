pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Widgets
import "../Services/Transfer.js" as Transfer

// A track's actions as set up for its type (Edit page → Rows and menus): the ⋮ menu, the right-click menu and
// the hover buttons. "queue" is a queue entry: the track's actions plus the queue's own.
Item {
    id: root

    // "track" | "queue"
    property string type: "track"
    property var tracks: []
    // set when the tracks sit in a playlist the user may edit
    property string playlistId: ""
    property var playlistIndexes: []
    // queue entries: their places in the queue
    property var queueIndexes: []
    // the list can select: the menus offer Select, above the entry that removes
    property bool selectable: false
    // "menu" (the ⋮ button, the Menu key) | "context" (right-click)
    property string zone: "menu"
    // false until the actions are shown: a list row's entries keep their count and places, without the lookups.
    // A caller may bind it, so open() sets opening rather than assigning it.
    property bool live: true
    // a settings preview: the menus open as set up, and choosing an entry only closes them. Entries that depend on
    // the list or the library show as configured.
    property bool preview: false
    property bool opening: false
    readonly property bool looksUp: live || opening

    readonly property bool opened: (_menu?.opened ?? false) || (_artistMenu?.opened ?? false) || (_rateMenu?.opened ?? false)
    readonly property var hoverEntries: entries("hover", true).filter(e => !e.divider)
    readonly property var first: tracks[0] ?? null
    // a mixed selection acts on the tracks whose library supports favorites
    readonly property var favorable: looksUp ? PlayerService.partition("favorite", tracks) : ({
            "ok": [],
            "skipped": []
        })
    readonly property bool allFavorite: favorable.ok.length > 0 && favorable.ok.every(t => CatalogService.withMarks(t).favorite)
    readonly property string removeBlocker: looksUp && playlistId !== "" ? PlayerService.whyNot("playlistRemove", PlayerService.playlist(playlistId)) : ""
    readonly property bool stopsHere: looksUp && queueIndexes.length === 1 && (PlayerService.sleepMode === "afterEntry" && PlayerService.queue[queueIndexes[0]]?.qid === PlayerService.sleepEntry || PlayerService.sleepMode === "endOfTrack" && queueIndexes[0] === PlayerService.queueIndex)
    readonly property var linkedArtists: (first?.artists ?? []).filter(a => a.id !== "")
    // Nothing below is computed before the menu is first opened (`opening`): a list holds one TrackMenu per row.
    // A pending pick has no id yet: it is neither kept nor saved.
    readonly property var known: opening ? tracks.filter(Transfer.hasId) : []
    // only server tracks have a copy to keep
    readonly property var keepable: known.filter(t => CatalogService.isRemote(t.library))
    // how many of keepable are kept by hand and how many only a rule holds
    readonly property var keepState: Transfer.keepCounts(keepable.map(t => TransferService.keepTrack(t)))
    readonly property bool allKept: keepable.length > 0 && keepState.kept + keepState.held >= keepable.length
    // what holds the copies that Remove can't take away
    readonly property string heldBy: Transfer.heldBy(keepable.map(t => TransferService.keepTrack(t)))
    // the tracks Save to folder acts on: those of libraries that can save files
    readonly property bool saves: known.length > 0 && known.every(t => OnlineCatalogService.saveCapable(t.library))
    readonly property var oneRef: known.length === 1 ? {
        "library": known[0].library,
        "kind": "track",
        "id": known[0].id
    } : null
    // a lone track the service can't give: say why instead of trying; a left-out save doesn't block Keep, nor the reverse
    readonly property string saveBlocker: blockerOf(known.length === 1 ? TransferService.saveTrack(known[0]) : undefined)
    readonly property string keepBlocker: blockerOf(known.length === 1 ? TransferService.keepTrack(known[0]) : undefined)

    // Rate… needs a library that stores ratings; Show in folder a local library's file
    readonly property bool rates: opening && !!first?.id && PlayerService.whyNot("rate", first) === ""
    readonly property bool inFolder: opening && !!first?.id && CatalogService.library(first.library)?.kind === "local"
    readonly property int currentRating: rates ? (CatalogService.withMarks(first).rating ?? 0) : 0

    function blockerOf(state) {
        if (state?.state === "skipped" && ["ageRestricted", "ageNotConfirmed", "trackUnavailable"].indexOf(state.code) >= 0)
            return Phrases.reason(state.code, "");
        return "";
    }

    function heldText() {
        switch (heldBy) {
        case "album":
            return I18n.tr("Kept with the album", "why a track can't be removed from this device");
        case "playlist":
            return I18n.tr("Kept with the playlist", "why a track can't be removed from this device");
        case "artist":
            return I18n.tr("Kept with the artist", "why a track can't be removed from this device");
        }
        return I18n.tr("Kept by an offline rule", "why a track can't be removed from this device");
    }

    // removing queue entries is the list's job (one undo for many)
    signal queueRemoveRequested
    signal selectRequested

    // A submenu opens once the main menu's popup is gone: the popup outlives `opened` while it fades, and a
    // second popup made meanwhile is refused by the compositor, so the submenu would be open but never shown.
    property string pendingSubmenu: ""
    property var pendingAnchor: null
    readonly property bool menuGone: !_menu || (!_menu.opened && _menu.t === 0)
    onMenuGoneChanged: Qt.callLater(flushSubmenu)

    function openSubmenu(kind, anchor) {
        pendingSubmenu = kind;
        pendingAnchor = anchor;
        Qt.callLater(flushSubmenu);
    }

    function flushSubmenu() {
        if (!pendingSubmenu || !menuGone)
            return;
        const kind = pendingSubmenu;
        const anchor = pendingAnchor;
        pendingSubmenu = "";
        pendingAnchor = null;
        if (kind === "rate")
            rateBuilt = true;
        else
            artistBuilt = true;
        const menu = kind === "rate" ? _rateMenu : _artistMenu;
        if (anchor)
            menu.open(anchor);
        else
            menu.openLike(_menu);
    }

    // without x, y: the ⋮ menu under anchor; with them: the right-click menu at that point. It opens at once with what is
    // known, or when the daemon has answered about the tracks if that comes within openWaitMs; later answers fill in.
    function open(anchor, x, y) {
        if (_opening)
            return;
        opening = true;
        zone = x === undefined ? "menu" : "context";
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
            if (x === undefined)
                self._menu.open(anchor);
            else
                self._menu.open(anchor, x, y);
            self._opening = false;
        };
        _go = go;
        if (keepable.length === 0 && !saves) {
            go();
            return;
        }
        (transferParts.item as TransferParts)?.wait.restart();
        TransferService.ask(oneRef && saves ? [oneRef] : [], keepable.map(Transfer.trackKey), go);
    }

    property var _go: null
    property bool _opening: false
    property int _openToken: 0
    readonly property int openWaitMs: 120

    // a recycled row, or a row that is gone, has no menu to open any more
    onTracksChanged: {
        _openToken++;
        _opening = false;
        (transferParts.item as TransferParts)?.wait.stop();
    }
    Component.onDestruction: _openToken++

    // The rows as the state says now, and as they show: a later answer fills in around the entry the pointer is on, and
    // what was held back lands when the pointer moves to another row or leaves. Closed, nothing is computed.
    readonly property var liveModel: menuBuilt && (opened || _opening) ? menuModel() : []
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

    // null: the action doesn't apply in this list. inert: it doesn't apply to these tracks (a selection, the
    // current queue entry); hover keeps its place so the rows stay aligned.
    function action(id) {
        const entry = {
            "id": id,
            "text": UiConfig.actionLabel(type, id),
            "icon": UiConfig.actionIcon(type, id)
        };
        switch (id) {
        case "playNext":
        case "addToQueue":
        case "addToPlaylist":
            return entry;
        case "favorite":
            return Object.assign(entry, {
                "text": allFavorite ? I18n.tr("Remove from favorites", "track menu action") : I18n.tr("Add to favorites", "track menu action"),
                "iconFilled": !allFavorite,
                "enabled": favorable.ok.length > 0,
                "description": looksUp && favorable.ok.length === 0 ? PlayerService.whyNot("favorite", first) : ""
            });
        case "goToAlbum":
        case "goToArtist":
        case "details":
            entry.inert = tracks.length !== 1;
            return entry;
        case "rate":
            if (!rates && !preview)
                return null;
            entry.inert = tracks.length !== 1;
            return entry;
        case "showInFolder":
            if (!inFolder && !preview)
                return null;
            entry.inert = tracks.length !== 1;
            return entry;
        case "keepTrack":
            if (keepable.length === 0 && !preview)
                return null;
            if (!allKept)
                return Object.assign(entry, {
                    "enabled": keepBlocker === "",
                    "description": keepBlocker
                });
            return Object.assign(entry, {
                "text": I18n.tr("Remove from this device", "track menu action that lets go of a kept copy"),
                "enabled": keepState.kept > 0,
                "description": keepState.kept > 0 ? "" : heldText()
            });
        case "hide":
            return preview || tracks.length > 0 && tracks.every(t => OnlineCatalogService.hideable(t)) ? entry : null;
        case "removeFromPlaylist":
            if (playlistId === "" && !preview)
                return null;
            return Object.assign(entry, {
                "enabled": removeBlocker === "",
                "description": removeBlocker
            });
        case "playAfter":
            if (type !== "queue")
                return null;
            entry.inert = queueIndexes.length !== 1 || queueIndexes[0] === PlayerService.queueIndex;
            return entry;
        case "stopAfter":
            if (type !== "queue")
                return null;
            entry.inert = queueIndexes.length !== 1;
            if (!stopsHere && queueIndexes.length === 1 && queueIndexes[0] < PlayerService.queueIndex && PlayerService.repeat !== "all")
                return Object.assign(entry, {
                    "enabled": false,
                    "description": I18n.tr("Already played", "why stop after this track is unavailable for a track before the current one")
                });
            if (stopsHere)
                entry.text = I18n.tr("Don't stop", "queue row action that clears stop after this track");
            return entry;
        case "removeFromQueue":
            return queueIndexes.length > 0 ? entry : null;
        }
        return null;
    }

    // A zone's entries in order, dividers collapsed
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

    // Entries for what a library offers (radio, saving files): not in the page editor, always last in the menus.
    function sourceEntries() {
        const out = [];
        if (preview)
            return out;
        if (tracks.length === 1 && OnlineCatalogService.radioCapable(first.library))
            out.push({
                "id": "startRadio",
                "text": I18n.tr("Start radio", "track menu action that plays songs similar to the track"),
                "icon": "radio"
            });
        return saves && saver ? out.concat(saver.entries()) : out;
    }

    // the menu's rows: the configured entries, then the sources'
    function menuModel() {
        const list = entries(zone, false);
        const more = sourceEntries();
        if (selectable) {
            // right above the entry that removes, else at the end of the configured entries
            const at = list.findIndex(e => ["removeFromPlaylist", "hide", "removeFromQueue"].indexOf(e.id) >= 0);
            list.splice(at < 0 ? list.length : at, 0, {
                "id": "select",
                "text": I18n.tr("Select", "track menu action that starts selecting tracks"),
                "icon": "check_box"
            });
        }
        if (more.length > 0)
            return list.concat(list.length > 0 ? [
                {
                    "divider": true
                }
            ] : []).concat(more);
        return list.length > 0 ? list : [
            {
                "id": "",
                "text": I18n.tr("No actions. Use Edit page to add some.", "an item menu with every action removed"),
                "enabled": false
            }
        ];
    }

    // anchor: the hover button the action ran from, for a menu that follows (several artists)
    function run(id, anchor) {
        if (preview)
            return;
        switch (id) {
        case "playNext":
            PlayerService.enqueue(tracks, true);
            break;
        case "addToQueue":
            PlayerService.enqueue(tracks, false);
            break;
        case "addToPlaylist":
            Router.pickPlaylist(tracks);
            break;
        case "favorite":
            {
                const value = !allFavorite;
                for (const t of favorable.ok)
                    PlayerService.setFavorite("track", t, value);
                PlayerService.reportSkipped(favorable.skipped);
                break;
            }
        case "goToAlbum":
            Router.openAlbumOf(first);
            break;
        case "goToArtist":
            if (linkedArtists.length > 1)
                openSubmenu("artist", anchor);
            else
                Router.openArtist(linkedArtists[0] ?? {
                    "id": first.artistId,
                    "name": ""
                });
            break;
        case "details":
            Router.showDetails("track", first);
            break;
        case "rate":
            openSubmenu("rate", anchor);
            break;
        case "showInFolder":
            DaemonBridge.request("track.reveal", {
                "library": first.library,
                "id": first.id
            }, I18n.tr("Couldn't open the folder", "toast when the file manager can't be started"));
            break;
        case "keepTrack":
            SettingsService.keepTracks(keepable, !allKept);
            break;
        case "hide":
            tracks.forEach(t => OnlineCatalogService.hideTrack(t));
            DaemonBridge.notice(I18n.tr("Hidden", "toast after an online song is hidden"));
            break;
        case "removeFromPlaylist":
            Router.removeFromPlaylist(playlistId, playlistIndexes);
            break;
        case "playAfter":
            {
                const from = queueIndexes[0];
                const current = PlayerService.queueIndex;
                PlayerService.queueMove(from, from < current ? current : current + 1);
                break;
            }
        case "stopAfter":
            if (stopsHere)
                PlayerService.cancelSleepTimer();
            else
                PlayerService.setSleepAfter(queueIndexes[0]);
            break;
        case "removeFromQueue":
            queueRemoveRequested();
            break;
        case "select":
            selectRequested();
            break;
        case "startRadio":
            OnlineCatalogService.startRadio(first);
            break;
        case "saveHere":
        case "saveAsk":
        case "saveStop":
        case "openFolder":
            saver?.run(id);
            break;
        }
    }

    // what the transfer entries need, built when the menu is first opened: the Save entries, the watch on the menu's
    // tracks (followed while it is open, whether or not a row shows them), the wait for the daemon's answer and the
    // re-settling of rows as the pointer moves
    component TransferParts: Item {
        readonly property alias actions: saveActions
        readonly property alias wait: openWait

        SaveActions {
            id: saveActions
            ref: root.oneRef
            trackRefs: () => PlayerService.refsOf(root.known.filter(t => OnlineCatalogService.saveCapable(t.library)))
            blocker: root.saveBlocker
            watching: root.opened || root._opening
        }

        TransferWatch {
            tracks: root.keepable
            active: root.opened || root._opening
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
        active: root.opening

        sourceComponent: TransferParts {}
    }

    // the menus are built on first use: a list holds one TrackMenu per row
    property bool menuBuilt: false
    readonly property DMenu _menu: menuLoader.item as DMenu
    readonly property DMenu _artistMenu: artistLoader.item as DMenu
    property bool artistBuilt: false
    readonly property DMenu _rateMenu: rateLoader.item as DMenu
    property bool rateBuilt: false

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

    Loader {
        id: rateLoader
        active: root.rateBuilt
        sourceComponent: DMenu {
            model: [5, 4, 3, 2, 1].map(n => ({
                        "id": String(n),
                        "text": UiConfig.stars(n),
                        "checked": root.currentRating === n
                    })).concat([
                {
                    "id": "0",
                    "text": I18n.tr("Remove rating", "menu action that clears a track's star rating"),
                    "enabled": root.currentRating > 0
                }
            ])
            onTriggered: id => PlayerService.setRating("track", root.first, Number(id))
        }
    }
}
