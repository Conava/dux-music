pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Widgets
import qs.DCommon.FileBrowser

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
    // "menu" (the ⋮ button, the Menu key) | "context" (right-click)
    property string zone: "menu"
    // false until the actions are shown: a list row's entries keep their count and places, without the lookups.
    // A caller may bind it, so open() sets opening rather than assigning it.
    property bool live: true
    property bool opening: false
    readonly property bool looksUp: live || opening

    readonly property bool opened: (_menu?.opened ?? false) || (_artistMenu?.opened ?? false)
    readonly property var hoverEntries: entries("hover", true).filter(e => !e.divider)
    readonly property var first: tracks[0] ?? null
    // a mixed selection acts on the tracks whose library supports favorites
    readonly property var favorable: looksUp ? PlayerService.partition("favorite", tracks) : ({
            "ok": [],
            "skipped": []
        })
    readonly property bool allFavorite: favorable.ok.length > 0 && favorable.ok.every(t => CatalogService.withMarks(t).favorite)
    readonly property string removeBlocker: looksUp && playlistId !== "" ? PlayerService.whyNot("playlistEdit", PlayerService.playlist(playlistId)) : ""
    readonly property bool stopsHere: looksUp && queueIndexes.length === 1 && (PlayerService.sleepMode === "afterEntry" && PlayerService.queue[queueIndexes[0]]?.qid === PlayerService.sleepEntry || PlayerService.sleepMode === "endOfTrack" && queueIndexes[0] === PlayerService.queueIndex)
    readonly property var linkedArtists: (first?.artists ?? []).filter(a => a.id !== "")
    // only server tracks have a copy to keep
    readonly property var keepable: tracks.filter(t => CatalogService.isRemote(t.library))
    // {kept, held} of keepable, asked when a menu opens
    property var keepState: ({
            "kept": 0,
            "held": 0
        })
    readonly property bool allKept: keepable.length > 0 && keepState.kept + keepState.held >= keepable.length

    // removing queue entries is the list's job (one undo for many)
    signal queueRemoveRequested

    // only the newest reply counts; new tracks (a recycled row) drop a pending one
    property int keepAsked: 0
    onTracksChanged: keepAsked++

    // done: called after the reply or its failure
    function askKeepState(done) {
        if (keepable.length === 0) {
            done?.();
            return;
        }
        const asked = ++keepAsked;
        // ids throw once this is destroyed; a captured object reads undefined, so the checks below drop the reply
        const self = root;
        DaemonBridge.request("cache.keepState", {
            "tracks": PlayerService.refsOf(keepable)
        }, "", state => {
            if (asked !== self.keepAsked)
                return;
            self.keepState = state;
            done?.();
        }, () => {
            if (asked === self.keepAsked)
                done?.();
        });
    }

    // without x, y: the ⋮ menu under anchor; with them: the right-click menu at that point
    function open(anchor, x, y) {
        opening = true;
        zone = x === undefined ? "menu" : "context";
        keepState = {
            "kept": 0,
            "held": 0
        };
        // the keep entry's text depends on the reply, so the menu opens after it
        askKeepState(() => {
            menuBuilt = true;
            if (x === undefined)
                _menu.open(anchor);
            else
                _menu.open(anchor, x, y);
        });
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
        case "keepTrack":
            if (keepable.length === 0)
                return null;
            if (!allKept)
                return entry;
            return Object.assign(entry, {
                "text": I18n.tr("Remove from this device", "track menu action that lets go of a kept copy"),
                "enabled": keepState.kept > 0,
                "description": keepState.kept > 0 ? "" : I18n.tr("Kept by an offline rule", "why a track can't be removed from this device")
            });
        case "removeFromPlaylist":
            if (playlistId === "")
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
        if (tracks.length === 1 && OnlineCatalogService.radioCapable(first.library))
            out.push({
                "id": "startRadio",
                "text": I18n.tr("Start radio", "track menu action that plays songs similar to the track"),
                "icon": "radio"
            });
        if (tracks.length > 0 && tracks.every(t => OnlineCatalogService.saveCapable(t.library)))
            out.push({
                "id": "saveToFolder",
                "text": I18n.tr("Save to folder…", "track menu action that writes the track as a file"),
                "icon": "folder_open"
            });
        return out;
    }

    // the menu's rows: the configured entries, then the sources'
    function menuModel() {
        const list = entries(zone, false);
        const more = sourceEntries();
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
            Router.go("album", first.albumId);
            break;
        case "goToArtist":
            if (linkedArtists.length > 1)
                // after this menu's popup is gone, so the new one can take the grab
                Qt.callLater(() => {
                    artistBuilt = true;
                    if (anchor)
                        _artistMenu.open(anchor);
                    else
                        _artistMenu.openLike(_menu);
                });
            else
                Router.go("artist", linkedArtists[0]?.id ?? first.artistId);
            break;
        case "details":
            Router.showDetails("track", first);
            break;
        case "keepTrack":
            SettingsService.keepTracks(keepable, !allKept, () => root.askKeepState());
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
        case "startRadio":
            OnlineCatalogService.startRadio(first);
            break;
        case "saveToFolder":
            // after this menu's popup is gone, so the picker can take the grab
            Qt.callLater(() => {
                saveTracks = tracks;
                saveBuilt = true;
                _savePicker.open();
            });
            break;
        }
    }

    // the tracks the folder picker was opened for
    property var saveTracks: []
    property bool saveBuilt: false
    readonly property FileBrowserModal _savePicker: saveLoader.item as FileBrowserModal

    function savingText(n) {
        return n === 1 ? I18n.tr("Saving 1 track", "toast when saving one track to a folder starts") : I18n.tr("Saving %1 tracks", "toast when saving tracks to a folder starts").arg(n);
    }

    // the menus are built on first use: a list holds one TrackMenu per row
    property bool menuBuilt: false
    readonly property DMenu _menu: menuLoader.item as DMenu
    readonly property DMenu _artistMenu: artistLoader.item as DMenu
    property bool artistBuilt: false

    Loader {
        id: menuLoader
        active: root.menuBuilt
        sourceComponent: DMenu {
            model: root.menuModel()
            onTriggered: id => root.run(id)
        }
    }

    Loader {
        id: saveLoader
        active: root.saveBuilt
        sourceComponent: FileBrowserModal {
            parentModal: root.QsWindow.window
            browserTitle: I18n.tr("Choose folder", "library dialog folder action")
            bucket: "save"
            folderMode: true
            onFileSelected: path => {
                const refs = PlayerService.refsOf(root.saveTracks);
                SaveService.saveTracks(refs, path, r => {
                    if (!r.error)
                        Router.notify(root.savingText(refs.length));
                });
            }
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
            onTriggered: id => Router.go("artist", id)
        }
    }
}
