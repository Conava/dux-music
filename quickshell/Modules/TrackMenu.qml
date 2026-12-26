pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Widgets
import "../Services/Catalog.js" as Catalog
import "../Services/Suggestions.js" as Suggestions
import "../Services/Transfer.js" as Transfer

// A track's menus. "queue" is a queue entry: the track's actions plus the queue's own.
ItemMenu {
    id: root

    // "track" | "queue"
    type: "track"
    property var tracks: []
    // the shelf of suggestions the track is on, "" for none
    property string shelfId: ""
    // set when the tracks sit in a playlist the user may edit
    property string playlistId: ""
    property var playlistIndexes: []
    // queue entries: their places in the queue
    property var queueIndexes: []
    // the list can select: the menus offer Select, above the entry that removes
    property bool selectable: false
    // false until the actions are shown: a list row's entries keep their count and places, without the lookups.
    // A caller may bind it, so open() sets touched rather than assigning it.
    property bool live: true
    readonly property bool looksUp: live || touched

    readonly property var hoverEntries: entries("hover", true).filter(e => !e.divider)
    readonly property var first: tracks[0] ?? null
    // a mixed selection acts on the tracks whose library supports favorites
    readonly property var favorable: looksUp ? PlayerService.partition("favorite", tracks) : ({
            "ok": [],
            "skipped": []
        })
    readonly property bool allFavorite: favorable.ok.length > 0 && favorable.ok.every(t => CatalogService.withMarks(t).favorite)
    readonly property bool allBlocked: looksUp && tracks.length > 0 && tracks.every(t => BlockService.songBlocked(t))
    readonly property string removeBlocker: looksUp && playlistId !== "" ? PlayerService.whyNot("playlistRemove", PlayerService.playlist(playlistId)) : ""
    readonly property bool stopsHere: looksUp && queueIndexes.length === 1 && (PlayerService.sleepMode === "afterEntry" && PlayerService.queue[queueIndexes[0]]?.qid === PlayerService.sleepEntry || PlayerService.sleepMode === "endOfTrack" && queueIndexes[0] === PlayerService.queueIndex)
    linkedArtists: (first?.artists ?? []).filter(a => a.id !== "")
    // Nothing below is computed before the menu is first opened (`touched`): a list holds one TrackMenu per row.
    // A pending pick has no id yet: it is neither kept nor saved.
    readonly property var known: touched ? tracks.filter(Transfer.hasId) : []
    // only server tracks have a copy to keep
    readonly property var keepable: known.filter(t => CatalogService.isRemote(t.library))
    // how many of keepable are kept by hand and how many only a rule holds
    readonly property var keepState: Transfer.keepCounts(keepable.map(t => TransferService.keepTrack(t)))
    readonly property bool allKept: keepable.length > 0 && keepState.kept + keepState.held >= keepable.length
    // what holds the copies that Remove can't take away
    readonly property string heldBy: Transfer.heldBy(keepable.map(t => TransferService.keepTrack(t)))
    // the tracks Download to folder acts on: those of libraries that can save files
    readonly property bool saves: known.length > 0 && known.every(t => OnlineCatalogService.saveCapable(t.library))
    readonly property var oneRef: known.length === 1 ? {
        "library": known[0].library,
        "kind": "track",
        "id": known[0].id
    } : null
    // a lone track the service can't give: say why instead of trying; a left-out save doesn't block Keep, nor the reverse
    saveBlocker: blockerOf(known.length === 1 ? TransferService.saveTrack(known[0]) : undefined)
    readonly property string keepBlocker: blockerOf(known.length === 1 ? TransferService.keepTrack(known[0]) : undefined)

    // Rate… needs a library that stores ratings; Show in folder a local library's file
    readonly property bool rates: touched && !!first?.id && PlayerService.whyNot("rate", first) === ""
    readonly property bool inFolder: touched && !!first?.id && CatalogService.library(first.library)?.kind === "local"
    readonly property int currentRating: rates ? (CatalogService.withMarks(first).rating ?? 0) : 0

    function blockerOf(state) {
        if (state?.state === "skipped" && ["ageRestricted", "trackUnavailable"].indexOf(state.code) >= 0)
            return Phrases.reason(state.code, "");
        return "";
    }

    function heldText() {
        switch (heldBy) {
        case "album":
            return I18n.tr("Cached with the album", "why a track can't be removed from the cache");
        case "playlist":
            return I18n.tr("Cached with the playlist", "why a track can't be removed from the cache");
        case "artist":
            return I18n.tr("Cached with the artist", "why a track can't be removed from the cache");
        }
        return I18n.tr("Cached by a rule", "why a track can't be removed from the cache");
    }

    // the libraries the song can play from, asked as the menu opens; empty when only one has it
    property var copies: []
    property var copiesOf: null

    function songParams(track) {
        return {
            "library": track.library,
            "id": track.id,
            "title": track.title ?? "",
            "artist": track.artist ?? "",
            "artists": (track.artists ?? []).map(a => a.name),
            "album": track.album ?? "",
            "duration": track.duration ?? 0
        };
    }

    function prepare() {
        copies = [];
        copiesOf = null;
        const track = first;
        if (preview || tracks.length !== 1 || !Transfer.hasId(track) || PlayerService.libraries.length < 2)
            return;
        copiesOf = track;
        DaemonBridge.request("tracks.copies", songParams(track), null, r => {
            if (root.copiesOf === track)
                root.copies = r.copies ?? [];
        });
    }

    function copyEntries() {
        if (copies.length === 0 || first !== copiesOf)
            return [];
        return [
            {
                "header": I18n.tr("Also in", "menu heading over the libraries that have the same song")
            }
        ].concat(copies.map(c => ({
                    "id": "copy:" + c.library,
                    "text": CatalogService.libraryName(c.library),
                    "description": Phrases.joinAll([c.format ?? "", c.bitrate > 0 ? I18n.tr("%1 kbps", "bitrate").arg(c.bitrate) : ""]),
                    "icon": "library_music",
                    "checked": c.plays
                })));
    }

    function pickCopy(library) {
        const params = Object.assign(songParams(copiesOf), {
            "from": library
        });
        DaemonBridge.request("tracks.pickCopy", params, I18n.tr("Couldn't switch the library", "toast when a song can't be played from the chosen library"), () => Router.notify(I18n.tr("Plays from %1", "toast after choosing which library a song plays from, %1 is the library").arg(CatalogService.libraryName(library))));
    }

    // removing queue entries is the list's job (one undo for many)
    signal queueRemoveRequested
    signal selectRequested

    saveRef: oneRef
    saveTrackRefs: () => PlayerService.refsOf(known.filter(t => OnlineCatalogService.saveCapable(t.library)))
    watchedTracks: keepable

    // a recycled row has no menu to open any more
    onTracksChanged: cancelOpen()

    function request() {
        if (keepable.length === 0 && !saves)
            return null;
        return {
            "items": oneRef && saves ? [oneRef] : [],
            "tracks": keepable.map(Transfer.trackKey)
        };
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
                "text": I18n.tr("Remove from cache", "track menu action that takes a track out of the cache"),
                "enabled": keepState.kept > 0,
                "description": keepState.kept > 0 ? "" : heldText()
            });
        case "hide":
            if (!preview && (tracks.length === 0 || !tracks.every(Transfer.hasId)))
                return null;
            if (allBlocked)
                entry.text = I18n.tr("Unblock", "menu action that takes a block back");
            else if (tracks.length > 1)
                entry.text = I18n.tr("Block songs", "track menu action for several selected songs");
            return entry;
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

    // Entries for what a library offers (radio, saving files): not in the page editor, always last in the menus.
    function sourceEntries() {
        const out = [];
        if (preview)
            return out;
        if (tracks.length === 1 && first.id && CatalogService.hasCapability(first.library, "shareLinks"))
            out.push({
                "id": "copyLink",
                "text": I18n.tr("Copy link", "menu action that copies the web link of an item"),
                "icon": "link"
            });
        if (tracks.length === 1 && OnlineCatalogService.radioCapable(first.library))
            out.push({
                "id": "startRadio",
                "text": I18n.tr("Start radio", "track menu action that plays songs similar to the track"),
                "icon": "radio"
            });
        return saves && saver ? out.concat(saver.entries()) : out;
    }

    readonly property var suggestedArtist: touched && tracks.length === 1 && (first.suggestion !== undefined || SuggestionService.suggests(shelfId)) ? Suggestions.artistOf("track", first) : null

    function sections() {
        const list = entries(zone);
        if (selectable) {
            // right above the entry that removes, else at the end of the configured entries
            const at = list.findIndex(e => ["removeFromPlaylist", "hide", "removeFromQueue"].indexOf(e.id) >= 0);
            list.splice(at < 0 ? list.length : at, 0, {
                "id": "select",
                "text": I18n.tr("Select", "track menu action that starts selecting tracks"),
                "icon": "check_box"
            });
        }
        const source = sourceEntries();
        const about = suggestionEntries(suggestedArtist, false);
        const tail = [source, about, copyEntries()].filter(part => part.length > 0).reduce((all, part) => all.concat(all.length > 0 ? [
                {
                    "divider": true
                }
            ] : [], part), []);
        return [list, tail];
    }

    // Undo gives back the hearts blocking took
    function block(songs) {
        const hearted = songs.filter(t => CatalogService.withMarks(t).favorite);
        songs.forEach(t => {
            SuggestionService.rejected(t, shelfId);
            BlockService.blockSong(t);
        });
        Router.offerUndo(I18n.tr("Blocked", "toast after a song is blocked"), () => {
            songs.forEach(t => BlockService.unblockSong(t));
            hearted.forEach(t => PlayerService.setFavorite("track", t, true));
        });
    }

    function run(id, anchor) {
        if (preview)
            return;
        if (id.startsWith("copy:")) {
            pickCopy(id.slice("copy:".length));
            return;
        }
        if (runSuggestion(id, suggestedArtist))
            return;
        if (Suggestions.takesUp(id))
            tracks.forEach(t => SuggestionService.act("played", shelfId, "track", t));
        switch (id) {
        case "copyLink":
            SearchService.copyLink("track", first.library, first.id);
            break;
        case "playNext":
            PlayerService.enqueue(tracks, true, Catalog.queuedFrom(tracks, shelfId));
            break;
        case "addToQueue":
            PlayerService.enqueue(tracks, false, Catalog.queuedFrom(tracks, shelfId));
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
            goToArtist(first.artistId, anchor);
            break;
        case "details":
            Router.showDetails("track", first);
            break;
        case "rate":
            openSubmenu("other", anchor);
            break;
        case "showInFolder":
            DaemonBridge.request("track.reveal", {
                "library": first.library,
                "id": first.id
            }, I18n.tr("Couldn't open the folder", "toast when the file manager can't be started"));
            break;
        case "keepTrack":
            CacheService.keepTracks(keepable, !allKept);
            break;
        case "hide":
            if (allBlocked)
                tracks.forEach(t => BlockService.unblockSong(t));
            else
                block(tracks.filter(t => !BlockService.songBlocked(t)));
            break;
        case "removeFromPlaylist":
            Router.removeFromPlaylist(playlistId, playlistIndexes, tracks);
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
            OnlineCatalogService.startRadio(first, shelfId);
            break;
        case "saveHere":
        case "saveAsk":
        case "saveStop":
        case "openFolder":
            saver?.run(id);
            break;
        }
    }

    otherSubmenu: DMenu {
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
