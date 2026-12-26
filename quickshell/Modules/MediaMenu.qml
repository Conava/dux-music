pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import "../Services/Suggestions.js" as Suggestions
import "../Services/Transfer.js" as Transfer

// The menus of an album, artist, playlist or genre wherever one shows (tiles, rows, its own page). A page adds its
// own entries with `extra` and handles them in `extraTriggered`.
ItemMenu {
    id: root

    // "album" | "artist" | "playlist" | "genre"
    property string kind: "album"
    property var item: null
    // the shelf the item was on, "" for none; a play is recorded under it
    property string shelfId: ""
    // the menu of the item's own page: what it starts isn't taken up from the shelf
    property bool ownPage: false
    property var extra: []
    type: kind
    hasSubject: !!item
    followsCache: true
    readonly property var hoverEntries: item ? entries("hover").filter(e => !e.divider) : []
    readonly property bool favorite: (kind === "artist" ? CatalogService.withArtistMarks(item) : CatalogService.withAlbumMarks(item))?.favorite === true
    linkedArtists: (item?.artists ?? []).filter(a => a.id !== "")
    readonly property bool server: kind === "playlist" && item?.kind === "server"
    readonly property bool onHome: (UiConfig.surface("home")?.zones.shelves ?? []).some(s => s.type === kind && s.options.source === (item?.id ?? ""))
    readonly property bool pinned: kind !== "album" && UiConfig.isPinned(kind, item?.id ?? "")

    signal extraTriggered(string id)

    function prepare() {
        if (kind === "playlist" && !server && item?.id !== undefined && !(item.live ?? false))
            PlaylistService.loadPlaylist(item.id, () => {});
    }

    function request() {
        return saveRef ? {
            "items": [saveRef],
            "tracks": []
        } : null;
    }

    // a tile recycled for another item has no menu to open any more
    onItemChanged: cancelOpen()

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
                const keep = CacheService.keepState(kind, item);
                if (kind === "genre" || !keep.shown && !preview)
                    return null;
                return Object.assign(entry(id, keep.kept ? I18n.tr("Remove from cache", "menu action that takes an item out of the cache") : plain.text, plain.icon, keep.blocker), {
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

    // the item Download to folder acts on; null for a playlist of this device, whose remote tracks it saves one by one
    saveRef: touched && kind !== "genre" && OnlineCatalogService.saveCapable(item?.library ?? "") && (kind !== "playlist" || server || item?.live === true) ? Transfer.itemRef(kind, item?.id) : null
    readonly property var localSaveTracks: touched && kind === "playlist" && !server && item?.live !== true && item ? PlaylistService.playlistTracks(item.id).filter(t => OnlineCatalogService.saveCapable(t.library)) : []
    readonly property bool saves: saveRef !== null || localSaveTracks.length > 0
    saveTrackRefs: () => PlayerService.refsOf(localSaveTracks)

    // what "Copy link" names, when the item's library has web links
    readonly property var linkRef: {
        const ref = touched && kind !== "genre" && (kind !== "playlist" || server || item?.live === true) ? Transfer.itemRef(kind, item?.id) : null;
        return ref && CatalogService.hasCapability(ref.library, "shareLinks") ? ref : null;
    }

    // an own playlist of a server that can say who sees it
    readonly property bool shareable: touched && server && item?.readOnly !== true && CatalogService.hasCapability(item?.library ?? "", "playlistVisibility")

    // Entries for what a library offers (sharing, links, saving files): not in the page editor, always after the configured ones
    function sourceEntries() {
        if (preview)
            return [];
        const link = linkRef ? [entry("copyLink", I18n.tr("Copy link", "menu action that copies the web link of an item"), "link")] : [];
        const share = shareable ? [entry("share", I18n.tr("Sharing…", "menu action on an own online playlist: who can see it, invite link"), "group_add")] : [];
        const all = share.concat(link, folderEntries());
        return saves && saver ? all.concat(saver.entries()) : all;
    }

    // a playlist of the device or a server, which a folder can hold
    function folderEntries() {
        if (kind !== "playlist" || !item || item.live === true)
            return [];
        const move = entry("moveToFolder", I18n.tr("Move to folder…", "playlist menu action"), "folder");
        return PlaylistService.folderOfPlaylist[item.id] ? [move, entry("removeFromFolder", I18n.tr("Remove from folder", "playlist menu action"), "folder_off")] : [move];
    }

    // who a suggestion is by; hiding also applies on an artist's own page
    readonly property var suggestedArtist: touched && (ownPage ? kind === "artist" : item?.suggestion !== undefined || SuggestionService.suggests(shelfId)) ? Suggestions.artistOf(kind, item) : null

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

    function run(id, anchor) {
        if (preview)
            return;
        if (runSuggestion(id, suggestedArtist))
            return;
        const it = item;
        const from = ownPage || shelfId === "" ? null : {
            "type": kind,
            "id": it.id,
            "name": it.title ?? it.name ?? "",
            "shelf": shelfId
        };
        if (!ownPage && Suggestions.takesUp(id))
            SuggestionService.act("played", shelfId, kind, it);
        // a live album or playlist isn't in the catalog: its own tracks play, queue and join playlists
        if (it.live && (kind === "album" || kind === "playlist")) {
            switch (id) {
            case "play":
            case "shuffle":
                PlayerService.playLive(kind, it, id === "shuffle", undefined, undefined, undefined, shelfId);
                return;
            case "playNext":
            case "addToQueue":
                withTracks(tracks => PlayerService.enqueue(tracks, id === "playNext", from));
                return;
            case "addToPlaylist":
                withTracks(tracks => Router.pickPlaylist(tracks));
                return;
            }
        }
        switch (id) {
        case "share":
            PlaylistService.share(it.id);
            return;
        case "moveToFolder":
            Router.folderPick = it.id;
            return;
        case "removeFromFolder":
            Router.moveToFolder(it.id, "");
            return;
        case "copyLink":
            SearchService.copyLink(linkRef.kind, linkRef.library, linkRef.id);
            return;
        case "play":
        case "shuffle":
            if (kind === "album")
                PlayerService.playAlbum(it.id, id === "shuffle", undefined, null, shelfId);
            else if (kind === "artist")
                PlayerService.playArtist(it, id === "shuffle", shelfId);
            else if (kind === "genre")
                // Shuffles the genre's tracks loaded so far; a daemon-side genre shuffle when libraries get big
                PlayerService.shuffleTracks(CatalogService.query("tracks", {
                    "filters": {
                        "genre": it.id
                    },
                    // a shuffle needs no order, and a long sorted list isn't there at once
                    "sort": ""
                }), {
                    "type": "genre",
                    "id": it.id,
                    "shelf": shelfId
                }, false);
            else
                PlayerService.playPlaylist(it.id, id === "shuffle", undefined, undefined, undefined, shelfId);
            return;
        case "playNext":
        case "addToQueue":
            if (kind === "album")
                CatalogService.enqueueAlbum(it.id, id === "playNext", from);
            else
                PlaylistService.enqueuePlaylist(it.id, id === "playNext", from);
            return;
        case "addToPlaylist":
            CatalogService.withAlbumTracks(it.id, tracks => Router.pickPlaylist(tracks));
            return;
        case "favorite":
            PlayerService.setFavorite(kind, it, !root.favorite);
            return;
        case "goToArtist":
            goToArtist(it.artistId, anchor);
            return;
        case "details":
            Router.showDetails(kind, it);
            return;
        case "keepOffline":
            CacheService.setKept(kind, it, !CacheService.keepState(kind, it).kept);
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

    function sections() {
        const about = suggestionEntries(suggestedArtist, ownPage);
        return [entries(zone).concat(sourceEntries()), about.length > 0 && extra.length > 0 ? extra.concat([
                {
                    "divider": true
                }
            ], about) : extra.concat(about)];
    }
}
