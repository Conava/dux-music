pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog
import "SearchPopup.js" as SearchPopup
import "Replies.js" as Replies
import "Rules.js" as Rules
import "../Common/Layouts.js" as Layouts

// Libraries and what they hold: albums, artists, tracks (loaded on demand), covers, search, favorites and
// ratings. Lists are replaced, never edited in place, so bindings see each change; `revision` moves when
// tracks or marks change without a new list.
Singleton {
    id: root

    readonly property var log: Log.scoped("CatalogService")

    // {id, name, kind, enabled, available, folders, url, user, capabilities, noticeCodes, error, scanning,
    // lastScan (unix s), writeMarks}
    property var libraries: []
    // libraries.list has answered once, so an empty `libraries` means there are none
    property bool librariesLoaded: false
    // the first library list was refused or failed, so whether any library exists is unknown
    property bool librariesFailed: false
    // library id -> {done, total} while it scans; apart from libraries so progress doesn't re-run everything
    property var scanProgress: ({})
    // library id -> a sync the user asked for that would clear much of the library, waiting for their say:
    // {library, tracks, favorites, empty, shrunk}
    property var clearAsks: ({})
    // kinds the daemon can add: local, subsonic, jellyfin
    property var libraryKinds: []
    property var albums: []
    // "library:old album id" -> "library:album id" for albums a scan merged into another, so old ids in pins,
    // shelves and history still open the album
    property var albumMoves: ({})
    // library id -> true once its albums are in `albums`
    property var albumLibraries: ({})
    // counts every replacement of `albums`, so a reload that keeps the length is still noticed
    property int albumsRevision: 0
    onAlbumsChanged: {
        albumsRevision++;
        Qt.callLater(root._fetchRecent);
    }
    property var artists: []
    // tracks seen so far: album pages, playlists, and every page once a full track list is shown
    property var tracks: []
    property bool tracksLoading: false
    // a long list is being sorted a part at a time; query() answers with what it had until then
    property bool ordering: false
    // moves when such a sort is done
    property int orderRevision: 0
    // moves when tracks or favorites/ratings change; track() and withMarks() depend on it
    property int revision: 0
    property var favoriteTrackList: []
    // Recently added as the daemon orders it, [{type, item}]; asked for once something shows it
    property var recentList: []
    property bool recentLoaded: false
    property bool recentFailed: false
    property bool _recentWanted: false
    property int _recentSeq: 0
    // "library:id" of cached tracks, for libraries that are unavailable right now
    property var cachedKeys: ({})

    property string searchQuery: ""
    property var searchResults: ({
            "albums": [],
            "artists": [],
            "tracks": []
        })
    // the trimmed query searchResults answer; behind searchQuery until the search for the new text starts
    property string searchResultsQuery: ""
    // searchResults are for the text as typed, though libraries may still be answering
    readonly property bool searchResultsCurrent: !searchDelay.running && searchResultsQuery === searchQuery.trim()
    // every library answered the current text
    readonly property bool searchDone: searchResultsCurrent && _searchPending === 0
    property int _searchPending: 0
    // a reply of an older run must not count against the current one
    property int _searchRun: 0

    // "library:coverId" → file URL / dominant "#rrggbb"; "" while it loads or when there is none
    property var covers: ({})
    property var coverColors: ({})
    // artist id → the image browse.artistImage found (library, artist.jpg or online), "" when there is none
    property var artistImages: ({})
    // The orders last given out, [{key, value}] as Catalog.lru* keep them: {list: [], …}. Filled from inside bindings, so it is
    // changed in place: a new object would re-run them.
    readonly property var _orders: ({
            "kept": []
        })
    // enough for the pages the window keeps built and Home's shelves
    readonly property int ordersMax: 24

    // `libraries` as lists and covers need it. A scan replaces `libraries` several times, and what depends on this doesn't run
    // again for it.
    readonly property string _factsKey: JSON.stringify(Catalog.libraryFacts(libraries))
    readonly property var _facts: JSON.parse(_factsKey)
    // lists that mix libraries name each item's
    readonly property bool manyLibraries: _facts.filter(l => l.enabled).length > 1
    // logo -> how many enabled libraries show it
    readonly property var _logoCounts: _facts.filter(l => l.enabled).reduce((out, l) => {
        out[logoOf(l.kind)] = (out[logoOf(l.kind)] ?? 0) + 1;
        return out;
    }, {})

    readonly property var albumsByArtist: Catalog.groupBy(albums, a => a.artistId)

    // What reads every track is computed when asked for and kept until the lists change: a binding would redo it on each
    // publish, whether anything shows it or not.
    readonly property var _derived: ({})

    function genres() {
        const t = tracks;
        const a = albums;
        const f = _facts;
        if (_derived.genreTracks !== t || _derived.genreAlbums !== a || _derived.genreFacts !== f) {
            const on = _enabledSet();
            _derived.genres = Catalog.genreList(a, t, lib => on[lib] === true);
            _derived.genreTracks = t;
            _derived.genreAlbums = a;
            _derived.genreFacts = f;
        }
        return _derived.genres;
    }

    function _tracksByAlbum() {
        const t = tracks;
        if (_derived.albumTracks !== t) {
            _derived.byAlbum = Catalog.groupBy(t, i => i.albumId);
            _derived.albumTracks = t;
        }
        return _derived.byAlbum;
    }

    signal serverTestFinished(bool ok, string message, int ticket, string code, string detail)

    // Quick Connect, one request at a time. state: "" | "requesting" | "waiting" | "approved" | "done" | "expired"
    // | "off" | "failed"; errorCode and errorDetail are the daemon's reason behind "failed". The secret stays in the daemon.
    property var quickConnect: ({
            "state": "",
            "session": "",
            "code": "",
            "library": "",
            "errorCode": "",
            "errorDetail": ""
        })
    // the kinds that sign in with Quick Connect
    property var quickConnectKinds: []
    // a library's catalog was (re)loaded, or went away (disabled, removed)
    signal libraryLoaded(string id)
    // a scan left the library as it was, so it isn't loaded again
    signal libraryUnchanged(string id)
    signal libraryDropped(string id)
    // a server has its music again: nothing read while it was empty holds
    signal libraryRefilled(string id)
    // a library acts as another account now: nothing read from the old one holds
    signal accountChanged(string id)
    // a library's index of which playlists hold which artists changed
    signal artistPlaylistsChanged(string library)

    function key(ref) {
        return ref.library + ":" + ref.id;
    }

    // Catalog tracks win, so favorites stay current; queue, history and playlist entries carry their own copy
    // for tracks the catalog doesn't hold.
    function track(ref) {
        if (!ref || revision < 0)
            return null;
        return withMarks(_trackIndex[key(ref)] ?? (ref.title !== undefined ? Catalog.libraryDated(ref) : null));
    }

    // The item with the favorite and rating set since it was loaded; the same object when nothing changed.
    function withMarks(t) {
        if (!t || revision < 0)
            return t;
        const m = _marks[key(t)];
        return m ? Catalog.marked(t, m) : t;
    }

    // an artist with the marks set since it was loaded (an artist page's copy isn't in `artists`)
    function withArtistMarks(a) {
        if (!a || revision < 0)
            return a;
        const m = _marks["artist|" + a.library + ":" + a.rawId];
        return m ? Object.assign({}, a, m) : a;
    }

    // a live album (one the catalog doesn't hold) with the favorite set since it was loaded
    function withAlbumMarks(a) {
        if (!a || !a.live || revision < 0)
            return a;
        const m = _marks["album|" + a.library + ":" + a.rawId];
        return m ? Object.assign({}, a, m) : a;
    }

    // ids are folded genre names; a stored "Rock" finds "rock"
    function genre(id) {
        const k = Catalog.fold(id);
        return genres().find(g => g.id === k) ?? null;
    }

    function album(id) {
        const k = albumMoves[id] ?? id;
        return albums.find(a => a.id === k) ?? null;
    }

    // true once the albums of the id's library are in and none matches; a library that only has an online catalog keeps none
    function albumMissing(id) {
        const lib = id.split(":")[0];
        return librariesLoaded && !album(id) && (!enabledLibrary(lib) || albumLibraries[lib] === true || !hasCapability(lib, "browse") && hasCapability(lib, "onlineCatalog"));
    }

    function artist(id) {
        return artists.find(a => a.id === id) ?? null;
    }

    function library(id) {
        return libraries.find(l => l.id === id) ?? null;
    }

    function _fact(id) {
        return _facts.find(l => l.id === id) ?? null;
    }

    // the kinds with a logo of their own; every other one shows the cloud
    function logoOf(kind) {
        return ["jellyfin", "ytmusic", "local"].indexOf(kind) >= 0 ? kind : "cloud";
    }

    // several enabled libraries show this kind's logo, so only the name tells them apart
    function sharesLogo(kind) {
        return (_logoCounts[logoOf(kind)] ?? 0) > 1;
    }

    function libraryName(id) {
        return _fact(id)?.name ?? "";
    }

    // a library that is gone has no name to show
    function loadFailedText(id) {
        const name = libraryName(id);
        return name ? I18n.tr("Couldn't load %1", "toast when a library's albums or tracks can't be loaded, %1 is the library").arg(name) : I18n.tr("Couldn't load the source", "toast when a source that no longer exists can't be loaded");
    }

    function hasCapability(libraryId, capability) {
        return (_fact(libraryId)?.capabilities ?? []).indexOf(capability) >= 0;
    }

    // remote sources are the ones that can be pinged
    function isRemote(libraryId) {
        return hasCapability(libraryId, "ping");
    }

    function kindLabel(kind) {
        switch (kind) {
        case "local":
            return I18n.tr("Folders", "library kind option");
        case "subsonic":
            return I18n.tr("Subsonic", "library kind option");
        case "jellyfin":
            return I18n.tr("Jellyfin", "library kind option");
        case "ytmusic":
            return I18n.tr("YouTube Music", "library kind option");
        }
        return kind;
    }

    // What a server library supports, compactly: "Favorites · Playlists · Scrobbling · No star ratings"
    function featureSummary(libraryId) {
        // a synced library that couldn't be built lists no "scan", and what it supports isn't known
        if (!isRemote(libraryId) || !hasCapability(libraryId, "scan"))
            return "";
        const features = [["favorites", I18n.tr("Favorites", "favorite tracks: page, cache mode, library feature"), I18n.tr("No favorites", "library feature missing")], ["ratings", I18n.tr("Star ratings", "library feature"), I18n.tr("No star ratings", "library feature missing")], ["playlists", I18n.tr("Playlists", "playlists: page, section, library feature"), I18n.tr("No playlists", "library feature missing")], ["scrobble", I18n.tr("Scrobbling", "scrobbling: feature and settings tab"), I18n.tr("No scrobbling", "library feature missing")]];
        const have = features.filter(f => hasCapability(libraryId, f[0])).map(f => f[1]);
        const missing = features.filter(f => !hasCapability(libraryId, f[0])).map(f => f[2]);
        return have.concat(missing).join(" · ");
    }

    function enabledLibrary(id) {
        return _fact(id)?.enabled ?? false;
    }

    function isCached(t) {
        return !!t && cachedKeys[key(t)] === true;
    }

    // Why a track can't play right now ("" when it can): its file is gone, or its library is unreachable and
    // no cached copy exists.
    function unavailableReason(t) {
        if (!t)
            return "";
        const lib = library(t.library);
        if (t.unavailable)
            return Phrases.reason(t.unavailableCode, t.unavailable, lib?.folders?.[0]);
        if (!lib || lib.available !== false || !lib.enabled || isCached(t))
            return "";
        return Phrases.libraryError(lib) || I18n.tr("%1 is unavailable", "why a track can't play, %1 is its library").arg(lib.name);
    }

    // One answer to "can this item do X", for tracks, albums, artists and playlists. Returns "" when it can,
    // else the reason to show. action: favorite | subscribe | rate | playlistEdit | playlistRemove | playlistReorder | playlistCover |
    // playlistDelete | playlistAdd (target: the playlist the item would go into)
    function whyNot(action, item, target) {
        if (!item)
            return "";
        const lib = item.library ?? "";
        const name = libraryName(lib);
        switch (action) {
        case "favorite":
            return hasCapability(lib, "favorites") ? "" : I18n.tr("%1 doesn't support favorites", "why the heart is disabled, %1 is the library").arg(name);
        case "subscribe":
            return hasCapability(lib, "subscribe") ? whyNot("favorite", item) : I18n.tr("Sign in to subscribe.", "why Subscribe to an artist is disabled in a library without an account");
        case "rate":
            return hasCapability(lib, "ratings") ? "" : I18n.tr("%1 doesn't support star ratings", "why the stars are disabled, %1 is the library").arg(name);
        case "playlistAdd":
            if (!target)
                return "";
            if (target.kind !== "local" && lib !== target.library)
                return I18n.tr("Only tracks from %1 can be added", "why a server playlist cannot take the picked tracks, %1 is the server library").arg(libraryName(target.library));
            return whyNot("playlistEdit", target);
        case "playlistEdit":
        case "playlistRemove":
        case "playlistReorder":
        case "playlistCover":
        case "playlistDelete":
            return playlistBlocker(action, item);
        }
        return "";
    }

    function playlistBlocker(action, playlist) {
        if (playlist.kind === "local")
            return "";
        const name = libraryName(playlist.library);
        // servers show their own playlist art, and none lets a client set it
        if (action === "playlistCover")
            return I18n.tr("%1 manages this playlist's cover.", "cover dialog note for server playlists without custom covers").arg(name);
        if (playlist.readOnly)
            return I18n.tr("This playlist belongs to another user on %1", "why a server playlist cannot be edited, %1 is the server library").arg(name);
        if (action === "playlistDelete")
            return hasCapability(playlist.library, "playlistDelete") ? "" : I18n.tr("%1 can't delete playlists", "why deleting is disabled, %1 is the server library").arg(name);
        if (!hasCapability(playlist.library, "playlistEdit"))
            return I18n.tr("%1 doesn't support editing playlists", "why playlist editing is disabled, %1 is the server library").arg(name);
        if (action === "playlistReorder" && !hasCapability(playlist.library, "playlistReorder"))
            return I18n.tr("%1 can't reorder playlists", "why reordering is disabled, %1 is the server library").arg(name);
        // removing, undoing and moving count from the end of the whole list
        if ((action === "playlistRemove" || action === "playlistReorder") && playlist.loaded === true && !Catalog.holdsWhole(playlist)) {
            if (playlist.cut === true)
                return I18n.tr("Open the playlist again to load the rest.", "why a playlist can't be edited after some of its tracks couldn't be loaded");
            return I18n.tr("Wait until the playlist has loaded.", "why a playlist can't be edited while its tracks are still coming in");
        }
        return "";
    }

    function allows(action, item, target) {
        return whyNot(action, item, target) === "";
    }

    // Splits a mixed selection into the items that support the action and a count of the rest.
    function partition(action, items, target) {
        const ok = items.filter(i => allows(action, i, target));
        return {
            "ok": ok,
            "skipped": items.length - ok.length
        };
    }

    function reportSkipped(count) {
        if (count > 0)
            DaemonBridge.notice(I18n.tr("%1 skipped: their source doesn't support this", "snackbar after acting on a mixed selection, %1 is a count").arg(count));
    }

    function albumTracks(albumId) {
        return (_tracksByAlbum()[albumMoves[albumId] ?? albumId] ?? []).slice().sort((a, b) => a.disc - b.disc || a.number - b.number || Catalog.naturalCompare(a.title, b.title));
    }

    function artistAlbums(artistId) {
        const on = _enabledSet();
        return (albumsByArtist[artistId] ?? []).filter(a => on[a.library]).sort((a, b) => b.year - a.year);
    }

    function visibleAlbums() {
        const on = _enabledSet();
        return albums.filter(a => on[a.library]);
    }

    function visibleTracks() {
        const on = _enabledSet();
        return tracks.filter(t => on[t.library]);
    }

    // a track for the settings' previews; with none loaded, the first of a library is asked for
    function sampleTrack() {
        const on = _enabledSet();
        const found = tracks.find(t => on[t.library]);
        if (!found)
            Qt.callLater(root._loadSample);
        return found ?? null;
    }

    function _loadSample() {
        const first = libraries.find(l => Catalog.browsable(l));
        if (!first || _paging[first.id] !== undefined)
            return;
        DaemonBridge.call("browse.tracks", {
            "library": first.id,
            "limit": 1
        }, r => {
            if (r.error || !(r.tracks?.length > 0))
                return;
            root._ingest(r.tracks.map(t => Catalog.track(t)));
            root._publishTracks();
        }, 0, true);
    }

    function favoriteTracks() {
        const on = _enabledSet();
        return datedFavorites.map(t => Catalog.listDated(track(t) ?? t, t.favoritedAt)).filter(t => t.favorite && on[t.library]);
    }

    // newest heart first
    readonly property var datedFavorites: Catalog.newestFirst(favoriteTrackList)

    // also asks again after a failure
    function wantRecent() {
        if (_recentWanted && !recentFailed)
            return;
        _recentWanted = true;
        Qt.callLater(root._fetchRecent);
    }

    // Recently added of the enabled libraries, with the items as they are now
    function recentEntries() {
        const on = _enabledSet();
        // album() searches the list, too slow for hundreds of entries in a large library
        const held = {};
        for (const a of albums)
            held[a.id] = a;
        return recentList.filter(e => on[e.item.library]).map(e => ({
                    "type": e.type,
                    "item": (e.type === "track" ? track(e.item) : held[albumMoves[e.item.id] ?? e.item.id]) ?? e.item
                }));
    }

    // Browse query over the loaded catalog (albums, artists, tracks, genres): filters {library, genre,
    // favorites} for what a page is locked to, rules, a sort key, descending.
    function query(type, options) {
        const lib = options.filters?.library ?? "";
        let list;
        switch (type) {
        case "albums":
            list = visibleAlbums();
            break;
        case "artists":
            {
                // a followed artist needs no album of its own to show; a library that follows artists lists only
                // those, unless the list asks for all of them
                const follows = lib !== "" && Catalog.followingLibraries(_facts).indexOf(lib) >= 0;
                const wantGenres = Rules.uses(options.rules, type, "genre");
                if (options.filters?.subscribed || follows && !options.allArtists) {
                    list = Catalog.subscribedArtists(artists, _facts);
                    if (lib !== "")
                        list = list.filter(a => a.library === lib);
                    if (wantGenres)
                        list = list.map(a => Object.assign({}, a, {
                                "genres": (albumsByArtist[a.id] ?? []).map(al => al.genre)
                            }));
                    break;
                }
                const on = _enabledSet();
                list = [];
                for (const a of artists) {
                    const own = (albumsByArtist[a.id] ?? []).filter(al => on[al.library]);
                    // the same object where nothing is added, so a kept order knows it again
                    if (own.length > 0)
                        list.push(own.length === a.albumCount && !wantGenres ? a : Object.assign({}, a, {
                            "albumCount": own.length
                        }, wantGenres ? {
                            "genres": own.map(al => al.genre)
                        } : {}));
                }
                if (lib !== "")
                    list = list.filter(a => a.libraries.indexOf(lib) >= 0);
                if (follows)
                    list = Catalog.withFollowed(list, Catalog.subscribedArtists(artists, _facts).filter(a => a.library === lib).map(a => wantGenres ? Object.assign({}, a, {
                            "genres": (albumsByArtist[a.id] ?? []).map(al => al.genre)
                        }) : a));
                break;
            }
        case "tracks":
            if (options.filters?.favorites || Rules.onlyFavorites(options.rules, type))
                list = favoriteTracks();
            else {
                // later, so this binding doesn't depend on the flag it sets
                Qt.callLater(root._wantAllTracks);
                return _queryAllTracks(visibleTracks(), options);
            }
            break;
        case "genres":
            // albumsOnly: the genres some album has, without reading every library's tracks
            if (options.albumsOnly) {
                const on = _enabledSet();
                list = Catalog.genreList(albums, [], l => on[l] === true);
            } else {
                Qt.callLater(root._wantAllTracks);
                list = genres().filter(g => g.albumCount > 0);
            }
            if (lib !== "")
                list = list.filter(g => g.libraries.indexOf(lib) >= 0);
            break;
        default:
            return [];
        }
        return refine(list, type, options);
    }

    // Sorting a long list is too slow for each edit of a rule that keeps most of it, so then the order of the whole list, which
    // refine keeps, is filtered instead. A rule that keeps few sorts what it keeps.
    function _queryAllTracks(list, options) {
        const passes = options.sort === "" ? null : Rules.compile(options.rules, "tracks", Date.now() / 1000);
        if (!passes || list.filter(passes).length * 2 < list.length)
            return refine(list, "tracks", options);
        return refine(list, "tracks", Object.assign({}, options, {
            "rules": null
        })).filter(passes);
    }

    // {memo, list, step} of the long sorts under way, the oldest first
    readonly property var _sorts: []

    function _sortLater(memo, list, step) {
        // later, as this runs inside bindings
        if (Catalog.queueSort(_sorts, memo, list, step))
            Qt.callLater(root._startSorting);
    }

    function _startSorting() {
        if (_sorts.length === 0)
            return;
        ordering = true;
        sortSlices.start();
    }

    function _sortSlice() {
        if (Catalog.runSorts(_sorts, _orders.kept, PlayerMetrics.sortStepItems, Date.now() + PlayerMetrics.sortSlice) > 0)
            orderRevision++;
        if (_sorts.length === 0) {
            sortSlices.stop();
            ordering = false;
        }
    }

    Timer {
        id: sortSlices
        interval: 1
        repeat: true
        onTriggered: root._sortSlice()
    }

    // The filters, rules and sort of query() over a list from elsewhere (playlists, most played). An empty
    // sort leaves the order, for callers that only count. The result may be handed out again: copy it to change it.
    // Sorts and rules use the values the list was loaded with; a new favorite or play shows on the row at
    // once (withMarks) and moves it on the next load, so a play doesn't re-sort a 100k-track list.
    // options.now sorts a long list at once, for a caller that acts on the answer.
    function refine(list, type, options) {
        const filters = options.filters ?? {};
        const lib = filters.library ?? "";
        if (lib !== "" && (type === "albums" || type === "tracks"))
            list = list.filter(i => i.library === lib);
        if ((filters.genre ?? "") !== "") {
            const k = Catalog.fold(filters.genre);
            list = list.filter(i => Catalog.hasGenre(i, k));
        }
        if (filters.favorites)
            list = list.filter(i => i.favorite);
        const passes = Rules.compile(options.rules, type, Date.now() / 1000);
        if (passes)
            list = list.filter(passes);
        const sortKey = options.sort ?? "name";
        if (sortKey === "")
            return list;
        const value = sortKey === "library" ? i => libraryName(i.library) : sortKey === "name" ? i => i.name ?? i.title : i => i[sortKey];
        const key = Catalog.sortSignature(type, options, sortKey, _facts);
        const memo = Catalog.lruGet(_orders.kept, key) ?? {};
        _orders.kept = Catalog.lruPut(_orders.kept, key, memo, ordersMax);
        const label = i => String(i.title ?? i.name ?? "");
        if (type === "tracks" && list.length > PlayerMetrics.sortSlicedAbove && !options.now && Catalog.sortsAnew(memo, list) && orderRevision >= 0) {
            _sortLater(memo, list, Catalog.sortSteps(list, value, label, options.descending === true));
            return memo.sorted ?? [];
        }
        return Catalog.resort(memo, list, value, label, options.descending === true);
    }

    // A file URL for an item's cover (album, track, artist, playlist entry), fetched on first use.
    function coverUrl(item) {
        const k = _coverKey(item);
        return k === "" ? "" : covers[k] ?? "";
    }

    // An artist's image for a tile or row, "" until it arrives; asked once per artist when a view shows it.
    function artistImageUrl(artist) {
        const id = artist?.id ?? "";
        if (id.indexOf(":") < 0)
            return "";
        const url = artistImages[id];
        if (url === undefined && Replies.ask(_artistImageLookups, id, Date.now())) {
            // a pinned artist that isn't loaded yet is only an id and a name
            _artistImageQueue.push(artist.library ? artist : Object.assign({
                "library": _splitId(id).library,
                "rawId": _splitId(id).id
            }, artist));
            // asked from bindings: the request goes out later, so the binding doesn't depend on the bridge
            Qt.callLater(root._requestArtistImages);
        }
        return url ?? "";
    }

    // The cover's dominant color, "#rrggbb", or "" until it loads.
    function coverColor(item) {
        const k = _coverKey(item);
        return k === "" ? "" : coverColors[k] ?? "";
    }

    // Favorites and ratings, synced to the server for server libraries. kind: "track" (ref {library, id}) |
    // "album" | "artist" (the item). The heart changes at once and goes back if the daemon refuses.
    function setFavorite(kind, ref, value) {
        const mark = {
            "library": ref.library,
            "kind": kind,
            "id": kind === "track" ? ref.id : ref.rawId
        };
        _applyMark(Object.assign({
            "favorite": value
        }, mark));
        const added = kind === "artist" && value && _addArtist(ref);
        DaemonBridge.request("marks.setFavorite", Object.assign({
            "favorite": value
        }, mark), I18n.tr("Couldn't save the favorite", "toast when setting or clearing a favorite fails"), null, () => {
            root._applyMark(Object.assign({
                "favorite": !value
            }, mark));
            if (added)
                root._dropArtist(ref);
        });
    }

    // A followed artist the loaded list lacks (found by search, or on another artist's page) joins it at once, so
    // the Subscriptions section shows it before the next load brings the daemon's row. True when it was added.
    function _addArtist(ref) {
        if (!ref.rawId || artists.some(a => a.library === ref.library && a.rawId === ref.rawId))
            return false;
        artists = artists.concat([Catalog.artist({
                "library": ref.library,
                "id": ref.rawId,
                "name": ref.name,
                "coverId": ref.coverId,
                "favorite": true
            })]);
        return true;
    }

    function _dropArtist(ref) {
        artists = artists.filter(a => a.library !== ref.library || a.rawId !== ref.rawId);
    }

    // The stars change at once and go back if the server refuses.
    function setRating(kind, ref, stars) {
        const mark = {
            "library": ref.library,
            "kind": kind,
            "id": kind === "track" ? ref.id : ref.rawId
        };
        const rating = Math.max(0, Math.min(5, stars));
        const before = (kind === "track" ? track(ref)?.rating : kind === "album" ? albums.find(a => a.library === ref.library && a.rawId === ref.rawId)?.rating : artists.find(a => a.library === ref.library && a.rawId === ref.rawId)?.rating) ?? ref.rating ?? 0;
        _applyMark(Object.assign({
            "rating": rating
        }, mark));
        DaemonBridge.request("marks.setRating", Object.assign({
            "rating": rating
        }, mark), I18n.tr("Couldn't save the rating", "toast when setting a star rating fails"), null, () => root._applyMark(Object.assign({
                "rating": before
            }, mark)));
    }

    // Search: every enabled, reachable library; each library's results show as they come in.

    function search(text) {
        searchQuery = text;
        searchDelay.restart();
        // the slowest library mustn't keep results for the old text
        if (text.trim().length < PlayerMetrics.searchMinLength)
            searchResults = _emptyResults();
    }

    function _emptyResults() {
        return {
            "albums": [],
            "artists": [],
            "tracks": []
        };
    }

    // Each library answers with its best matches; merged, they are ranked again so a better match from a later
    // library goes above a weaker one from an earlier library.
    function _runSearch() {
        const text = searchQuery;
        const q = text.trim();
        const run = ++_searchRun;
        _searchPending = 0;
        // servers match nothing on one letter, and a pasted link is opened rather than searched for
        if (q.length < PlayerMetrics.searchMinLength || SearchPopup.isLink(q)) {
            searchResults = _emptyResults();
            searchResultsQuery = q;
            return;
        }
        searchResults = _emptyResults();
        const order = libraries.map(l => l.id);
        const at = lib => order.indexOf(lib);
        for (const l of libraries) {
            if (!Catalog.browsable(l))
                continue;
            const lib = l.id;
            _searchPending++;
            DaemonBridge.call("browse.search", {
                "library": lib,
                "query": q,
                "limit": PlayerMetrics.searchLimit
            }, result => {
                if (run !== root._searchRun)
                    return;
                // in finally, so searchDone turns true only once the last results are in
                try {
                    if (root.searchQuery !== text)
                        return;
                    if (result.error) {
                        root.log.warn("search failed in", lib, result.error);
                        DaemonBridge.notice(root.libraryName(lib) ? I18n.tr("Couldn't search %1", "toast when searching a library fails, %1 is the library").arg(root.libraryName(lib)) : I18n.tr("Couldn't search the source", "toast when searching a source that no longer exists fails"));
                        return;
                    }
                    const r = root.searchResults;
                    root.searchResults = {
                        "albums": Catalog.mergeRanked(r.albums, (result.albums ?? []).map(a => Catalog.album(a)), "albums", q, at),
                        "artists": Catalog.mergeRanked(r.artists, (result.artists ?? []).map(a => Catalog.artist(a, root.albums.filter(al => al.artistId === a.library + ":" + a.id))), "artists", q, at),
                        "tracks": Catalog.mergeRanked(r.tracks, (result.tracks ?? []).map(t => Catalog.track(t)), "tracks", q, at)
                    };
                } finally {
                    root._searchPending--;
                }
            });
        }
        // last, once the replies are counted: searchResultsCurrent must not see the new text over the old results
        searchResultsQuery = q;
    }

    // Libraries

    // A server library's fallback name: its address without the scheme and trailing slashes.
    function _addressName(url) {
        return url.replace(/^[a-z][a-z0-9+.-]*:\/\//i, "").replace(/\/+$/, "");
    }

    // done gets the daemon's reply: {…} or {error, code, detail} when it refuses
    function addLocalLibrary(name, folders, subfolders, done) {
        DaemonBridge.call("libraries.add", {
            "kind": "local",
            "name": name || (folders[0] ?? "").split("/").filter(part => part !== "").pop() || "",
            "folders": folders,
            "subfolders": subfolders
        }, done);
    }

    // The password goes to the keyring in the daemon; it never lands in libraries or settings.
    // fingerprint: here and below, a certificate accepted for the address, "" for none
    // connection: {library} of an edit, else what reaching a new server takes, see libraries.test
    function testServer(kind, url, user, password, ticket, fingerprint, connection) {
        DaemonBridge.call("libraries.test", Object.assign({
            "kind": kind,
            "url": url,
            "username": user,
            "password": password,
            "fingerprint": fingerprint
        }, connection), info => root.serverTestFinished(!info.error, info.error ? Phrases.reason(info.code, info.error) : "", ticket, info.code ?? "", info.detail ?? ""));
    }

    // done gets the daemon's reply: {type, version, quickConnect?} or {error, code}
    function probeServer(kind, url, done, fingerprint, connection) {
        DaemonBridge.call("libraries.probe", Object.assign({
            "kind": kind,
            "url": url,
            "fingerprint": fingerprint
        }, connection), done);
    }

    function addServerLibrary(kind, name, url, user, password, done, fingerprint, connection) {
        DaemonBridge.call("libraries.add", Object.assign({
            "kind": kind,
            "name": name || _addressName(url),
            "url": url,
            "username": user,
            "password": password,
            "fingerprint": fingerprint
        }, connection), done);
    }

    function otherServer(saved, typed) {
        return Catalog.otherServer(saved, typed);
    }

    // change: {secondAddress, certificate, fingerprint, clientCert, clientCertPassword, header, value, useHere}, see
    // libraries.setConnection. done gets the daemon's reply.
    function setConnection(libraryId, change, done) {
        DaemonBridge.call("libraries.setConnection", Object.assign({
            "library": libraryId
        }, change), done);
    }

    // A library of a kind that signs in with a browser session; ticket is from OnlineCatalogService.importSession,
    // "" for one without an account.
    function addSessionLibrary(kind, name, ticket, done) {
        const params = {
            "kind": kind,
            "name": name
        };
        if (ticket === "")
            params.anonymous = true;
        else
            params.session = ticket;
        DaemonBridge.call("libraries.add", params, done);
    }

    // counts requests and cancels; a reply of an older one is not the current request
    property int _quickConnectTicket: 0

    function _setQuickConnect(patch) {
        root.quickConnect = Object.assign({}, root.quickConnect, patch);
    }

    // libraryId: sign in again to that library; otherwise a new library of `kind` at `url`
    function startQuickConnect(libraryId, kind, name, url, fingerprint, connection) {
        cancelQuickConnect();
        const ticket = ++_quickConnectTicket;
        _setQuickConnect({
            "state": "requesting",
            "session": "",
            "code": "",
            "library": "",
            "errorCode": "",
            "errorDetail": ""
        });
        DaemonBridge.call("libraries.quickConnect", libraryId ? {
            "library": libraryId
        } : Object.assign({
            "kind": kind,
            "name": name || _addressName(url),
            "url": url,
            "fingerprint": fingerprint
        }, connection), r => {
            if (ticket !== root._quickConnectTicket) {
                if (!r.error)
                    DaemonBridge.call("libraries.quickConnectCancel", {
                        "session": r.session
                    });
                return;
            }
            if (r.error) {
                _setQuickConnect({
                    "state": r.code === "quickConnectOff" ? "off" : "failed",
                    "errorCode": r.code,
                    "errorDetail": r.detail
                });
                return;
            }
            _setQuickConnect({
                "state": "waiting",
                "session": r.session,
                "code": r.code
            });
        });
    }

    // the user gave up or left the dialog; a request still being made is dropped when its answer arrives
    function cancelQuickConnect() {
        _quickConnectTicket++;
        const session = root.quickConnect.session;
        if (session !== "")
            DaemonBridge.call("libraries.quickConnectCancel", {
                "session": session
            });
        if (root.quickConnect.state !== "")
            _setQuickConnect({
                "state": "",
                "session": "",
                "code": ""
            });
    }

    // patch: name, folders and subfolders (local), url, user, password (servers; left out keeps the saved one, empty clears it),
    // auth ("" signs in with the password again)
    // done, when given, gets the daemon's reply
    function updateLibrary(id, patch, done) {
        const params = {
            "library": id,
            "name": patch.name
        };
        if (patch.folders !== undefined)
            params.folders = patch.folders;
        if (patch.subfolders !== undefined)
            params.subfolders = patch.subfolders;
        if (patch.url !== undefined)
            params.url = patch.url;
        if (patch.user !== undefined)
            params.username = patch.user;
        if (patch.password !== undefined)
            params.password = patch.password;
        if (patch.auth !== undefined)
            params.auth = patch.auth;
        if (patch.fingerprint)
            params.fingerprint = patch.fingerprint;
        if (patch.session !== undefined)
            params.session = patch.session;
        const old = library(id);
        // a sign-in again sends no name, and an undefined one would blank the shown name until the reply
        const shown = {};
        const undo = {};
        for (const k of ["name", "folders", "subfolders", "url", "user"]) {
            if (patch[k] === undefined)
                continue;
            shown[k] = patch[k];
            undo[k] = old?.[k];
        }
        if (old)
            patchLibrary(id, shown);
        Object.assign(params, patch.connection);
        DaemonBridge.call("libraries.update", params, r => {
            if (done)
                done(r);
            if (r.error) {
                // a refusal names the folder or the library that already holds it
                DaemonBridge.notice(Phrases.reason(r.code, "", r.detail) || I18n.tr("Couldn't save the source", "toast when editing a source's name, folders or server fails"));
                if (old)
                    root.patchLibrary(id, undo);
                return;
            }
            // a rename or a new url doesn't change what the daemon's libraries event compares
            root.refreshLibraries(false);
            // a changed folder list or subfolders switch makes the daemon scan by itself and report it
            root._loadLibrary(id);
        });
    }

    // The switch changes at once; the load or drop waits for the daemon (refreshLibraries compares with the
    // state before the switch).
    function setLibraryEnabled(id, enabled) {
        const old = library(id);
        if (old && old.enabled !== enabled) {
            // a second toggle while the first is out keeps the state from before the first
            if (!_unsettled[id])
                _unsettled[id] = old;
            patchLibrary(id, {
                "enabled": enabled
            });
        }
        DaemonBridge.request("libraries.setEnabled", {
            "library": id,
            "enabled": enabled
        }, I18n.tr("Couldn't change the source", "toast when turning a source on or off fails"), () => root.refreshLibraries(false), () => {
            if (!root._unsettled[id])
                return;
            delete root._unsettled[id];
            root.patchLibrary(id, {
                "enabled": old.enabled
            });
        });
    }

    // done gets the library's Info, or {error, code} when the daemon refuses
    function setLibraryOptions(libraryId, options, done) {
        DaemonBridge.call("libraries.setOptions", Object.assign({
            "library": libraryId
        }, options), reply => {
            if (!reply.error)
                root.libraries = root.libraries.map(l => l.id === libraryId ? Catalog.library(reply, l) : l);
            if (done)
                done(reply);
        });
    }

    // Switches Hide AI-generated music for libraries; a refusal says so.
    function setHideAI(libraryIds, value) {
        for (const id of libraryIds)
            setLibraryOptions(id, {
                "hideAI": value
            }, reply => {
                if (reply.error)
                    DaemonBridge.notice(I18n.tr("Couldn't change the source", "toast when turning a source on or off fails"));
            });
    }

    function retryLibrary(id) {
        DaemonBridge.request("libraries.retry", {
            "library": id
        }, I18n.tr("Couldn't reach %1", "toast when retrying an unavailable library fails, %1 is the library").arg(libraryName(id)), info => {
            if (info.available === false)
                DaemonBridge.notice(I18n.tr("%1 is still unavailable", "snackbar after a retry, %1 is the library").arg(root.libraryName(id)));
            root.refreshLibraries(false);
        });
    }

    // Opening an unavailable library's page checks it again, at most every 10 s, quietly: the page shows the state.
    function openedLibrary(id) {
        const lib = library(id);
        const now = Date.now();
        if (!lib || !lib.enabled || lib.available !== false || now - (_openRetries[id] ?? 0) < 10000)
            return;
        _openRetries[id] = now;
        DaemonBridge.request("libraries.retry", {
            "library": id
        }, null, () => root.refreshLibraries(false));
    }

    function dropClearAsk(id) {
        const next = Object.assign({}, clearAsks);
        delete next[id];
        clearAsks = next;
    }

    // Local libraries rescan their folders; a server that keeps no catalog is fetched again.
    // confirmed is the clearAsks entry the user agreed to: the sync may clear that much and no more
    function rescanLibrary(id, confirmed) {
        if (!hasCapability(id, "scan")) {
            _loadLibrary(id);
            return;
        }
        dropClearAsk(id);
        _setScanning(id, true);
        DaemonBridge.request("libraries.scan", {
            "library": id,
            "confirm": confirmed !== undefined,
            "tracks": confirmed?.tracks ?? 0,
            "favorites": confirmed?.favorites ?? 0
        }, I18n.tr("Couldn't start the scan", "toast when a library scan can't start"), null, () => root._setScanning(id, false));
    }

    function removeLibrary(id) {
        DaemonBridge.request("libraries.remove", {
            "library": id
        }, I18n.tr("Couldn't remove the source", "toast when removing a source fails"));
    }

    // every track of an album into the queue, at the end or next
    function enqueueAlbum(id, next, from) {
        DaemonBridge.request("queue.add", PlayerService.shelfParams({
            "album": id,
            "next": next === true
        }, from), I18n.tr("Couldn't add to the queue", "toast when adding tracks to the play queue fails"));
    }

    // then(tracks) with the album's tracks in order, fetched when they aren't all here yet
    function withAlbumTracks(id, then) {
        const a = album(id);
        if (!a)
            return;
        if ((_tracksByAlbum()[a.id] ?? []).length >= a.trackCount) {
            then(albumTracks(a.id));
            return;
        }
        const drops = _drops[a.library];
        DaemonBridge.request("browse.album", {
            "library": a.library,
            "id": a.rawId
        }, root.loadFailedText(a.library), result => {
            if (root._drops[a.library] !== drops)
                return;
            const list = (result.tracks ?? []).map(t => Catalog.track(t));
            root._ingest(list);
            root._publishTracks();
            then(list);
        });
    }

    // Everything the daemon can tell about a track or album, for the details dialog; then({}) when it can't.
    function details(kind, item, then) {
        DaemonBridge.call("browse.details", {
            "library": item.library,
            "kind": kind,
            "id": kind === "track" ? item.id : item.rawId
        }, result => {
            if (result.error)
                root.log.info("details", item.library, result.error);
            then(result.error ? {} : result);
        });
    }

    function loadAlbum(id) {
        const a = album(id);
        if (!a || _albumLoads[id] || _paging[a.library]?.done)
            return;
        _albumLoads[id] = true;
        const drops = _drops[a.library];
        DaemonBridge.call("browse.album", {
            "library": a.library,
            "id": a.rawId
        }, result => {
            delete root._albumLoads[id];
            if (root._drops[a.library] !== drops)
                return;
            if (result.error) {
                root.log.warn("album", id, result.error);
                root._loadFailed(a.library);
                return;
            }
            root._ingest((result.tracks ?? []).map(t => Catalog.track(t)));
            publishDelay.restart();
        });
    }

    // Artist pages. Ids are "library:artistId". Each then() runs once; a failed lookup hands over the empty
    // value, since the page shows whatever it has.

    function _loadFailed(library) {
        DaemonBridge.notice(root.loadFailedText(library));
    }

    function _splitId(id) {
        const at = id.indexOf(":");
        return {
            "library": id.slice(0, at),
            "id": id.slice(at + 1)
        };
    }

    // browse.artist: the catalog's artist plus biography, biographySource {name, url}, similar artists
    function artistInfo(id, then) {
        DaemonBridge.call("browse.artist", _splitId(id), a => {
            if (a.error) {
                root.log.info("artist", id, a.error);
                if (a.code === "notFound") {
                    then(null);
                    return;
                }
                root._loadFailed(root._splitId(id).library);
                then(null);
                return;
            }
            then(Object.assign(Catalog.artist(a), {
                "trackCount": a.trackCount ?? 0,
                "biography": a.biography ?? "",
                "biographySource": a.biographySource ?? null,
                "musicBrainzId": a.musicBrainzId ?? "",
                "similar": (a.similar ?? []).map(s => Catalog.artist(s))
            }));
        });
    }

    // then(fileUrl, failed): the library's image, a local artist.jpg, or one found online; "" when none
    function artistImage(artist, then) {
        DaemonBridge.call("browse.artistImage", {
            "library": artist.library,
            "id": artist.rawId,
            "name": artist.name,
            "coverId": artist.coverId ?? ""
        }, r => {
            if (r.error)
                root._reportUnlessGone(artist.library, r.code, () => root.log.warn("browse.artistImage", r.error));
            then(r.error || !r.path ? "" : "file://" + r.path.split("/").map(encodeURIComponent).join("/"), !!r.error);
        }, 0, true);
    }

    // every album the artist appears on, also as a track artist only
    function artistAlbumList(id, then) {
        DaemonBridge.call("browse.albums", {
            "library": _splitId(id).library,
            "artist": _splitId(id).id
        }, list => {
            if (list.error) {
                root.log.info("artist albums", id, list.error);
                root._loadFailed(root._splitId(id).library);
            }
            then(list.error ? [] : list.map(a => Catalog.album(a)).sort((a, b) => b.year - a.year));
        });
    }

    // The first page (trackPage) of the artist's tracks; paging only if an artist outgrows it
    function artistTracks(id, then) {
        const library = _splitId(id).library;
        const drops = _drops[library];
        DaemonBridge.call("browse.tracks", {
            "library": library,
            "artist": _splitId(id).id,
            "limit": PlayerMetrics.trackPage
        }, r => {
            if (root._drops[library] !== drops) {
                then([]);
                return;
            }
            if (r.error) {
                root.log.info("artist tracks", id, r.error);
                root._loadFailed(library);
                then([]);
                return;
            }
            const list = (r.tracks ?? []).map(t => Catalog.track(t));
            root._ingest(list);
            publishDelay.restart();
            then(list);
        });
    }

    // then([playlist id]): local and server playlists holding the artist's tracks, most matches first
    function artistPlaylists(artist, then) {
        DaemonBridge.call("browse.artistPlaylists", {
            "library": artist.library,
            "id": artist.rawId,
            "name": artist.name
        }, list => {
            if (list.error) {
                root.log.info("artist playlists", artist.id, list.error);
                root._loadFailed(artist.library);
            }
            then(list.error ? [] : list.slice().sort((a, b) => (b.matches ?? 0) - (a.matches ?? 0)).map(p => (p.library ?? "") + ":" + p.id));
        });
    }

    // Daemon link

    // the index behind tracks, filled page by page and published in one go: key -> track, key -> position
    property var _trackIndex: ({})
    property var _trackPos: ({})
    property var _trackList: []
    // "library:id" -> {favorite?, rating?} from marks events since that track was loaded
    property var _marks: ({})
    // an older marks.favorites reply must not overwrite a newer one
    property int _favoritesSeq: 0
    // library id -> when opening its page last retried it
    property var _openRetries: ({})
    property var _coverPending: ({})
    property var _coverInbox: ({})
    // "library:coverId" -> {library, id} whose lookup failed; asked again when the library is back
    property var _coverFailed: ({})
    // per library, so a reply from an older load is dropped
    property var _loadGeneration: ({})
    // library id -> the generation of the load that is in; behind _loadGeneration while one runs
    property var _loadedGeneration: ({})
    // folder libraries read during a scan, which stores files before it groups them into albums
    property var _loadedMidScan: ({})
    // library id -> the changed items asked for and not shown yet (Catalog.mergeItems)
    property var _itemsAsked: ({})
    // library id -> {named, reply} of a browse.items that came, shown by itemsFlush
    property var _itemsInbox: ({})
    // per library, how often its index was dropped: tracks asked for before that don't go back in
    property var _drops: ({})
    // libraries whose latest load is missing something
    property var _loadFailures: ({})
    // track paging per library: {offset, seen, generation, done}
    property var _paging: ({})
    property var _albumLoads: ({})
    // library id -> what its indexChanged events name (Catalog.mergeItems), until the watcher settles
    property var _indexChanged: ({})
    // ids that left the daemon's library list; ids are never reused
    property var _removedLibraries: ({})
    property bool _allTracksWanted: false

    function _enabledSet() {
        const on = {};
        for (const l of _facts) {
            if (l.enabled)
                on[l.id] = true;
        }
        return on;
    }

    property var _artistImageLookups: Replies.lookups()
    property var _artistImageQueue: []
    property var _artistImageInbox: ({})

    // what decides whether pictures are looked for online: an artist who had none may have one after a change
    readonly property string _artistImageLookupSettings: [SettingsService.settings.artistInfoOnline, SettingsService.settings.servicesSeen, (SettingsService.artistInfo.providers ?? []).map(p => p.hasKey)].join()
    on_ArtistImageLookupSettingsChanged: artistImages = Replies.forgetEmpty(_artistImageLookups, artistImages)

    function _requestArtistImages() {
        const queue = _artistImageQueue;
        _artistImageQueue = [];
        for (const a of queue.filter(a => !root._removedLibraries[a.library]))
            artistImage(a, (url, failed) => {
                if (!Replies.keep(root._artistImageLookups, a, failed, Date.now()))
                    return;
                root._artistImageInbox[a.id] = url;
                Qt.callLater(root._publishArtistImages);
            });
    }

    // answers arrive one by one; the map is replaced once per batch so tiles don't re-bind per answer
    function _publishArtistImages() {
        const inbox = _artistImageInbox;
        if (Object.keys(inbox).length === 0)
            return;
        _artistImageInbox = {};
        artistImages = Object.assign({}, artistImages, inbox);
    }

    function _coverKey(item) {
        if (!item?.coverId)
            return "";
        const k = item.library + ":" + item.coverId;
        if (covers[k] === undefined && !_coverPending[k] && !_coverFailed[k] && hasCapability(item.library, "cover")) {
            // asked from bindings: the request goes out later, so the binding doesn't depend on the bridge
            _coverPending[k] = {
                "library": item.library,
                "id": item.coverId
            };
            Qt.callLater(root._requestCovers);
        }
        return k;
    }

    function _requestCovers() {
        for (const k in _coverPending) {
            const want = _coverPending[k];
            if (want === true)
                continue;
            _coverPending[k] = true;
            DaemonBridge.call("browse.cover", {
                "library": want.library,
                "id": want.id,
                "size": PlayerMetrics.coverFetchSize
            }, result => {
                delete root._coverPending[k];
                if (result.error) {
                    root._coverFailed[k] = want;
                    return;
                }
                root._coverInbox[k] = {
                    "url": result.path ? "file://" + result.path.split("/").map(encodeURIComponent).join("/") : "",
                    "color": result.color ?? ""
                };
                coverFlush.restart();
            });
        }
    }

    // the library is back: the covers and artist images that failed are asked for again
    function _retryImages(libraryId) {
        const artistsAgain = Replies.retry(_artistImageLookups, libraryId);
        if (artistsAgain.length > 0) {
            _artistImageQueue = _artistImageQueue.concat(artistsAgain);
            _requestArtistImages();
        }
        let any = false;
        for (const k in _coverFailed) {
            if (_coverFailed[k].library !== libraryId)
                continue;
            _coverPending[k] = _coverFailed[k];
            delete _coverFailed[k];
            any = true;
        }
        if (any)
            _requestCovers();
    }

    function _setScanning(id, on, patch) {
        const wasScanning = library(id)?.scanning ?? false;
        if (wasScanning !== on || patch)
            patchLibrary(id, Object.assign({
                "scanning": on
            }, patch));
        // a finished scan moved the track counts
        if (!on && wasScanning)
            refreshLibraries(false);
        if (!on && scanProgress[id] !== undefined) {
            const next = Object.assign({}, scanProgress);
            delete next[id];
            scanProgress = next;
        }
    }

    // Sync favorites went off: the daemon cleared the library's service likes, so no heart of it stays shown,
    // except on the artists it follows.
    function _resetMarks(library) {
        const follows = hasCapability(library, "subscribe");
        _marks = Catalog.unmarkFavorites(_marks, library, follows);
        const clear = {
            "favorite": false
        };
        const fresh = list => list.map(i => i.library === library && i.favorite ? Object.assign({}, i, clear) : i);
        let loaded = false;
        for (const t of _trackList) {
            if (t.library !== library || !t.favorite)
                continue;
            loaded = true;
            const gone = Object.assign({}, t, clear);
            _trackList[_trackPos[key(t)]] = gone;
            _trackIndex[key(t)] = gone;
        }
        if (loaded)
            _publishTracks();
        else
            revision++;
        albums = fresh(albums);
        if (!follows)
            artists = fresh(artists);
        searchResults = Catalog.unfavoriteResults(searchResults, library, follows);
        Qt.callLater(root._fetchFavorites);
    }

    // "kind|library:rawId" -> unix seconds of a heart set in this window
    property var _hearted: ({})

    // ref: "library:rawId"
    function heartedAt(kind, ref) {
        return _hearted[kind + "|" + ref] ?? 0;
    }

    function _noteHearted(kind, ref) {
        _hearted[kind + "|" + ref] = Math.floor(Date.now() / 1000);
    }

    function _applyMark(m) {
        if (m.reset === true && typeof m.library === "string") {
            _resetMarks(m.library);
            return;
        }
        if (m.refused > 0) {
            DaemonBridge.notice(I18n.tr("Couldn't save some favorites to %1 (%2). They are kept in Dux Music.", "toast, %1 is a library, %2 how many favorites").arg(libraryName(m.library)).arg(m.refused));
            return;
        }
        const patch = {};
        if (m.favorite !== undefined)
            patch.favorite = m.favorite;
        if (m.rating !== undefined)
            patch.rating = m.rating;
        const ids = Catalog.markIds(m);
        if (ids.length === 0)
            return;
        switch (m.kind) {
        case "track":
            // before the list changes, so it shows last in the sample
            if (Catalog.heartedHere(m) && !favoriteTrackList.some(t => t.library === m.library && t.id === m.id))
                _noteHearted(m.kind, m.library + ":" + m.id);
            for (const id of ids) {
                const k = m.library + ":" + id;
                _marks[k] = Object.assign({}, _marks[k], patch);
            }
            revision++;
            if (m.favorite !== undefined)
                Qt.callLater(root._fetchFavorites);
            return;
        case "album":
        case "artist":
            {
                // before the list changes, so it shows last in the sample
                if (m.kind === "album" && Catalog.heartedHere(m) && !albums.some(a => a.favorite && a.library === m.library && a.rawId === m.id))
                    _noteHearted(m.kind, m.library + ":" + m.id);
                for (const id of ids) {
                    const k = m.kind + "|" + m.library + ":" + id;
                    _marks[k] = Object.assign({}, _marks[k], patch);
                }
                revision++;
                const shown = Catalog.patchMarked(m.kind === "album" ? albums : artists, m.library, ids, patch);
                if (shown && m.kind === "album")
                    albums = shown;
                else if (shown)
                    artists = shown;
                const list = m.kind + "s";
                const found = Catalog.patchMarked(searchResults[list], m.library, ids, patch);
                if (found)
                    searchResults = Object.assign({}, searchResults, {
                        [list]: found
                    });
                return;
            }
        }
    }

    function _onLibrariesEvent(e) {
        switch (e.type) {
        case "changed":
            refreshLibraries(false);
            return;
        case "accountChanged":
            if (library(e.library)?.enabled) {
                _dropLibrary(e.library);
                _loadLibrary(e.library);
            }
            favoriteTrackList = favoriteTrackList.filter(t => t.library !== e.library);
            _fetchFavorites();
            accountChanged(e.library);
            return;
        case "removed":
            // ahead of the libraries.list that "changed" started, so no more requests go out for it
            _removedLibraries[e.library] = true;
            delete _indexChanged[e.library];
            delete _unsettled[e.library];
            if (library(e.library)?.enabled)
                _dropLibrary(e.library);
            libraries = libraries.filter(l => l.id !== e.library);
            return;
        case "indexChanged":
            // the folder watcher sends one every few seconds while files change; reload once it settles
            _indexChanged[e.library] = Catalog.mergeItems(_indexChanged[e.library], e.items);
            indexSettle.restart();
            return;
        case "quickConnect":
            if (e.session === quickConnect.session)
                _setQuickConnect({
                    "state": e.state,
                    "code": e.code ?? quickConnect.code,
                    "library": e.library ?? "",
                    "errorCode": e.errorCode ?? "",
                    "errorDetail": e.errorDetail ?? ""
                });
            return;
        case "scanProgress":
            {
                _setScanning(e.library, true);
                if (_loadedGeneration[e.library] !== _loadGeneration[e.library])
                    _noteMidScan(e.library);
                const next = Object.assign({}, scanProgress);
                next[e.library] = {
                    "done": e.done ?? 0,
                    "total": e.total ?? 0
                };
                scanProgress = next;
                return;
            }
        case "scanDone":
            Qt.callLater(root._fetchRecent);
            _setScanning(e.library, false, {
                "lastScan": Date.now() / 1000,
                "error": "",
                "errorCode": ""
            });
            // a load that failed or never finished is made up for by any scan
            if (e.changed === false && albumLibraries[e.library] && !_loadFailures[e.library] && !_loadedMidScan[e.library]) {
                libraryUnchanged(e.library);
                return;
            }
            _loadChanged(e.library, Catalog.mergeItems(undefined, e.items));
            return;
        case "scanConfirm":
            _setScanning(e.library, false);
            {
                const next = Object.assign({}, clearAsks);
                next[e.library] = {
                    "library": e.library,
                    "tracks": e.tracks ?? 0,
                    "favorites": e.favorites ?? 0,
                    "empty": e.empty === true,
                    "shrunk": e.shrunk === true
                };
                clearAsks = next;
                return;
            }
        case "scanFailed":
            _setScanning(e.library, false);
            // a sync the daemon started by itself tries again later
            if (e.background)
                return;
            patchLibrary(e.library, {
                "error": e.error ?? "",
                "errorCode": e.code ?? ""
            });
            DaemonBridge.notice(e.code === "serverUnreachable" ? Phrases.reason(e.code, e.error) : I18n.tr("Couldn't scan %1", "toast when a library scan fails, %1 is the library").arg(libraryName(e.library)));
            return;
        }
    }

    function _refreshAll() {
        DaemonBridge.request("libraries.kinds", null, null, kinds => root.libraryKinds = kinds);
        DaemonBridge.request("libraries.quickConnectKinds", null, null, kinds => root.quickConnectKinds = kinds);
        // after a drop, events may have been missed: reload what is there
        refreshLibraries(true);
        _fetchFavorites();
        _fetchRecent();
    }

    // the daemon answers at most this many; the shelf and the page share them
    readonly property int recentMax: 500

    function _fetchRecent() {
        if (!_recentWanted)
            return;
        const seq = ++_recentSeq;
        recentFailed = false;
        DaemonBridge.request("browse.recent", {
            "limit": recentMax
        }, null, r => {
            if (seq !== root._recentSeq)
                return;
            root.recentList = (r.items ?? []).map(e => e.type === "track" ? {
                    "type": "track",
                    "item": Catalog.track(e.track)
                } : {
                    "type": "album",
                    // one the catalog doesn't hold, known from a playlist, opens as the service has it
                    "item": root.hasCapability(e.album.library, "onlineCatalog") ? Catalog.liveAlbum(e.album, e.album.library) : Catalog.album(e.album)
                });
            root.recentLoaded = true;
        }, () => {
            if (seq === root._recentSeq)
                root.recentFailed = true;
        });
    }

    function _fetchFavorites() {
        const seq = ++_favoritesSeq;
        DaemonBridge.request("marks.favorites", null, null, r => {
            if (seq === root._favoritesSeq)
                root.favoriteTrackList = (r.tracks ?? []).map(t => Catalog.track(t));
        });
    }

    // only libraries that are unreachable need to know which tracks still play from the cache
    function _refreshCachedKeys() {
        const down = libraries.filter(l => l.enabled && l.available === false && isRemote(l.id));
        if (down.length === 0) {
            if (Object.keys(cachedKeys).length > 0)
                cachedKeys = {};
            return;
        }
        const keys = {};
        let pending = down.length;
        for (const l of down)
            DaemonBridge.call("cache.list", {
                "library": l.id
            }, list => {
                if (!list.error) {
                    for (const c of list)
                        keys[root.key(c.track)] = true;
                }
                if (--pending === 0)
                    root.cachedKeys = keys;
            });
    }

    // Loads the catalog of libraries that are new, just turned on or reachable again (every ready one with
    // reloadAll), and drops what went away.
    function refreshLibraries(reloadAll) {
        DaemonBridge.request("libraries.list", null, null, reply => {
            root.librariesFailed = false;
            // a reply sent before a removal still lists the removed library
            const list = (reply ?? []).filter(l => !root._removedLibraries[l.id]);
            const settled = root.libraries.map(l => root._unsettled[l.id] ?? l);
            // an entry goes once the daemon's list shows its switch, so an earlier list can't use it up
            for (const l of list)
                if (root._unsettled[l.id] && root._unsettled[l.id].enabled !== l.enabled)
                    delete root._unsettled[l.id];
            const before = settled.filter(Catalog.browsable).map(l => l.id);
            const online = settled.filter(l => l.available !== false).map(l => l.id);
            const wasEnabled = settled.filter(l => l.enabled).map(l => l.id);
            for (const l of root.libraries)
                if (!list.some(n => n.id === l.id))
                    root._removedLibraries[l.id] = true;
            root.libraries = list.map(l => Catalog.library(l, reloadAll ? null : root.library(l.id)));
            root.librariesLoaded = true;
            SettingsData.pruneEmptyShelves(root.libraries.map(l => l.id));
            const now = root.libraries.filter(Catalog.browsable).map(l => l.id);
            const refilled = Catalog.refilled(settled, root.libraries);
            for (const id of wasEnabled) {
                if (!root.enabledLibrary(id))
                    root._dropLibrary(id);
            }
            for (const id of now) {
                if (reloadAll || before.indexOf(id) < 0 || refilled.indexOf(id) >= 0) {
                    root._loadLibrary(id);
                    root._retryImages(id);
                } else if (online.indexOf(id) < 0 && root.library(id).available) {
                    root._retryImages(id);
                }
            }
            if (refilled.length > 0) {
                root._fetchFavorites();
                root._fetchRecent();
                refilled.forEach(id => root.libraryRefilled(id));
            }
            if (reloadAll)
                root.scanProgress = {};
            root._refreshCachedKeys();
        }, () => {
            root.librariesFailed = true;
        });
    }

    function _noteMidScan(id) {
        if (!isRemote(id))
            _loadedMidScan[id] = true;
    }

    // Brings a library up to date after a scan or a change on disk: only the named items when the rest is in, else all of it.
    function _loadChanged(id, items) {
        const whole = albumLibraries[id] === true && _loadedGeneration[id] === _loadGeneration[id] && !_loadFailures[id] && !_loadedMidScan[id] && _paging[id]?.done !== false;
        const asked = _itemsAsked[id];
        const named = items ? Catalog.mergeItems(asked, items) : null;
        if (!named || !whole) {
            _loadLibrary(id);
            // a server's sync brings its likes; several libraries' scans ask once
            Qt.callLater(root._fetchFavorites);
            return;
        }
        // a reply that is still out is older than this change, so its items are asked for again
        _itemsAsked[id] = named;
        libraryLoaded(id);
        if (named.tracks.length + named.albums.length + named.artists.length === 0) {
            delete _itemsAsked[id];
            return;
        }
        DaemonBridge.call("browse.items", Object.assign({
            "library": id
        }, named), r => {
            if (root._itemsAsked[id] !== named)
                return;
            if (r.error) {
                root._loadChanged(id, null);
                return;
            }
            root._itemsInbox[id] = {
                "named": named,
                "reply": r
            };
            itemsFlush.restart();
        }, 0, true);
    }

    function _applyItems(id, named, r) {
        delete _itemsAsked[id];
        if (library(id)?.scanning)
            _noteMidScan(id);
        const moves = _withMoves(id, r.moves);
        if (JSON.stringify(moves) !== JSON.stringify(albumMoves))
            albumMoves = moves;
        const oldAlbums = albums;
        const newAlbums = Catalog.patchRows(albums, id, named.albums, (r.albums ?? []).map(a => Catalog.album(a)));
        const newArtists = Catalog.patchArtists(artists, id, named, r.artists ?? [], oldAlbums, newAlbums);
        if (newArtists !== artists)
            artists = newArtists;
        if (newAlbums !== albums)
            albums = newAlbums;

        const left = {};
        const rows = (r.tracks ?? []).map(t => Catalog.track(t));
        for (const t of rows)
            left[key(t)] = true;
        const gone = named.tracks.map(t => id + ":" + t).filter(k => !left[k] && _trackIndex[k] !== undefined);
        const liked = rows.some(t => t.favorite) || favoriteTrackList.some(t => t.library === id && named.tracks.indexOf(t.id) >= 0);
        if (gone.length > 0) {
            const drop = Catalog.idSet(gone);
            _forget(t => drop[key(t)] === true);
        }
        // before the full list is wanted, only the tracks of albums that were opened are here
        const mine = _paging[id] !== undefined ? rows : rows.filter(t => _trackIndex[key(t)] !== undefined || _tracksByAlbum()[t.albumId] !== undefined);
        _ingest(mine);
        if (gone.length + mine.length > 0)
            publishDelay.restart();
        if (liked)
            Qt.callLater(root._fetchFavorites);
    }

    function _loadLibrary(id) {
        const generation = (_loadGeneration[id] ?? 0) + 1;
        _loadGeneration[id] = generation;
        const stale = () => root._loadGeneration[id] !== generation;
        delete _loadFailures[id];
        delete _itemsAsked[id];
        delete _loadedMidScan[id];
        if (library(id)?.scanning)
            _noteMidScan(id);
        libraryLoaded(id);
        if (!hasCapability(id, "browse"))
            return;
        const failText = root.loadFailedText(id);
        // then(reply) runs while this is the library's latest load; a failed optional step passes its error on
        const step = (method, optional, then) => DaemonBridge.call(method, {
                "library": id
            }, r => {
                if (stale())
                    return;
                if (!r.error) {
                    then(r);
                    return;
                }
                root._reportUnlessGone(id, r.code, () => {
                    if (stale())
                        return;
                    if (r.code !== "daemonOffline")
                        root.log.warn(method, id, r.error);
                    if (optional)
                        then(r);
                    else {
                        root._loadFailures[id] = true;
                        DaemonBridge.notice(failText);
                    }
                });
            }, 0, true);
        // the moves come first, so an old id never shows as missing between the albums and their moves
        // a source answers an empty list with JSON null, which DaemonBridge passes on as {}
        const list = r => Array.isArray(r) ? r : [];
        step("browse.albumMoves", true, moves => step("browse.artists", false, artistReply => step("browse.albums", false, albumReply => {
                    if (stale())
                        return;
                    const artistList = list(artistReply);
                    const libAlbums = list(albumReply).map(a => Catalog.album(a));
                    const own = Catalog.groupBy(libAlbums, a => a.artistId);
                    root._releaseOrders();
                    root.albumMoves = root._withMoves(id, moves);
                    root.artists = root.artists.filter(a => a.library !== id).concat(artistList.map(a => Catalog.artist(a, own[a.library + ":" + a.id])));
                    root.albums = root.albums.filter(a => a.library !== id).concat(libAlbums);
                    root.albumLibraries = Object.assign({}, root.albumLibraries, {
                        [id]: true
                    });
                    root._loadedGeneration[id] = generation;
                })));
        if (_paging[id] !== undefined || _allTracksWanted)
            _pageTracks(id);
    }

    // albumMoves with the library's entries replaced by a browse.albumMoves reply ({old: new}); an error or
    // anything else counts as no moves
    function _withMoves(library, moves) {
        const out = {};
        const prefix = library + ":";
        for (const k in albumMoves) {
            if (!k.startsWith(prefix))
                out[k] = albumMoves[k];
        }
        if (!moves || typeof moves !== "object" || moves.error || Array.isArray(moves))
            return out;
        for (const old in moves) {
            if (typeof moves[old] === "string")
                out[prefix + old] = prefix + moves[old];
        }
        return out;
    }

    // The first full track list shown pages every library in once and keeps it;
    // the UI sorts and filters locally. Paging by scroll position would need server-side sorts across libraries.
    function _wantAllTracks() {
        if (_allTracksWanted)
            return;
        _allTracksWanted = true;
        for (const l of libraries) {
            if (Catalog.browsable(l))
                _pageTracks(l.id);
        }
    }

    // Pages into the index quietly and publishes twice: after the first page, so lists fill at once, and
    // when the library is complete. Each publish re-sorts whatever shows the tracks.
    function _pageTracks(id) {
        const state = {
            "offset": 0,
            "seen": {},
            "generation": (_paging[id]?.generation ?? 0) + 1,
            "done": false
        };
        _paging[id] = state;
        tracksLoading = true;
        const nextPage = () => {
            DaemonBridge.call("browse.tracks", {
                "library": id,
                "offset": state.offset,
                // the first page is small, so the list shows at once
                "limit": state.offset === 0 ? PlayerMetrics.trackPage : PlayerMetrics.trackPageNext
            }, result => {
                if (root._paging[id] !== state)
                    return;
                const page = (result.tracks ?? []).map(t => Catalog.track(t));
                for (const t of page)
                    state.seen[t.id] = true;
                root._ingest(page);
                if (state.offset === 0)
                    root._publishTracks();
                state.offset += page.length;
                if (!result.error && page.length > 0 && state.offset < (result.total ?? 0)) {
                    nextPage();
                    return;
                }
                if (result.error)
                    root._reportUnlessGone(id, result.code, () => {
                        if (root._paging[id] !== state)
                            return;
                        root.log.warn("browse.tracks", id, result.error);
                        root._loadFailures[id] = true;
                        root._loadFailed(id);
                    });
                else
                    // a full pass drops tracks the library no longer has
                    root._forget(t => t.library === id && !state.seen[t.id]);
                state.done = true;
                root._releaseOrders();
                root._publishTracks();
                root._updateTracksLoading();
            }, 0, true);
        };
        nextPage();
    }

    // A request in flight when its library was removed fails with notFound. The reply can arrive before the
    // removed event, so a library not yet known to be gone is checked against libraries.list before reporting.
    function _reportUnlessGone(id, code, report) {
        if (code !== "notFound") {
            report();
            return;
        }
        if (_removedLibraries[id])
            return;
        DaemonBridge.call("libraries.list", null, list => {
            if (list.error || list.some(l => l.id === id))
                report();
        });
    }

    // Kept orders hold the lists a load replaces. The long one used last stays: the page showing it has something to show
    // while the new list is sorted.
    function _releaseOrders() {
        const large = _orders.kept.filter(e => (e.value.list?.length ?? 0) > PlayerMetrics.sortSlicedAbove);
        const shown = large[large.length - 1];
        _orders.kept = _orders.kept.filter(e => e === shown || e.value.sorting);
        _derived.genres = _derived.genreTracks = _derived.byAlbum = _derived.albumTracks = undefined;
    }

    function _updateTracksLoading() {
        tracksLoading = Object.keys(_paging).some(l => !_paging[l].done);
    }

    // new and refreshed tracks go into the index; they show with the next _publishTracks
    function _ingest(list) {
        for (const t of list) {
            const k = key(t);
            const at = _trackPos[k];
            if (at === undefined) {
                _trackPos[k] = _trackList.length;
                _trackList.push(t);
            } else
                _trackList[at] = t;
            _trackIndex[k] = t;
            delete _marks[k];
        }
    }

    function _forget(gone) {
        const kept = [];
        const pos = {};
        for (const t of _trackList) {
            const k = key(t);
            if (gone(t))
                delete _trackIndex[k];
            else {
                pos[k] = kept.length;
                kept.push(t);
            }
        }
        _trackList = kept;
        _trackPos = pos;
    }

    function _publishTracks() {
        tracks = _trackList.slice();
        revision++;
    }

    function _dropLibrary(id) {
        _drops[id] = (_drops[id] ?? 0) + 1;
        _loadGeneration[id] = (_loadGeneration[id] ?? 0) + 1;
        delete _itemsAsked[id];
        _orders.kept = [];
        artists = artists.filter(a => a.library !== id);
        albums = albums.filter(a => a.library !== id);
        albumMoves = _withMoves(id, null);
        albumLibraries = Object.assign({}, albumLibraries, {
            [id]: false
        });
        _forget(t => t.library === id);
        _publishTracks();
        delete _paging[id];
        _updateTracksLoading();
        libraryDropped(id);
    }

    // id -> the library as the daemon last reported it, while a switch of its enabled state is on screen but
    // not confirmed
    property var _unsettled: ({})

    // shows a change of one library at once; the caller sends it, and undoes it here when the daemon refuses
    function patchLibrary(id, patch) {
        libraries = libraries.map(l => l.id === id ? Object.assign({}, l, patch) : l);
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("libraries", e => root._onLibrariesEvent(e));
        DaemonBridge.subscribeTopic("marks", m => root._applyMark(m));
        DaemonBridge.subscribeTopic("cache", () => root._refreshCachedKeys());
        DaemonBridge.subscribeTopic("artistPlaylists", e => root.artistPlaylistsChanged(e.library ?? ""));
        if (DaemonBridge.subscribed)
            _refreshAll();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._refreshAll();
        }
    }

    // typing sends one search per pause, not one per key
    Timer {
        id: searchDelay
        interval: PlayerMetrics.searchDelay
        onTriggered: root._runSearch()
    }

    // album loads come in bursts (an artist page); one publish per burst
    Timer {
        id: publishDelay
        interval: PlayerMetrics.coverFlushDelay
        onTriggered: root._publishTracks()
    }

    Timer {
        id: indexSettle
        interval: PlayerMetrics.indexSettleDelay
        onTriggered: {
            const changed = root._indexChanged;
            root._indexChanged = {};
            for (const id in changed)
                root._loadChanged(id, changed[id]);
        }
    }

    // The end of a scan already takes the window a frame; the lists change in another one, and the tracks after them.
    Timer {
        id: itemsFlush
        interval: PlayerMetrics.coverFlushDelay
        onTriggered: {
            const inbox = root._itemsInbox;
            root._itemsInbox = {};
            for (const id in inbox) {
                if (root._itemsAsked[id] === inbox[id].named)
                    root._applyItems(id, inbox[id].named, inbox[id].reply);
            }
        }
    }

    // cover replies come in bursts; one map update per burst
    Timer {
        id: coverFlush
        interval: PlayerMetrics.coverFlushDelay
        onTriggered: {
            const urls = Object.assign({}, root.covers);
            const colors = Object.assign({}, root.coverColors);
            for (const k in root._coverInbox) {
                urls[k] = root._coverInbox[k].url;
                colors[k] = root._coverInbox[k].color;
            }
            root._coverInbox = {};
            root.covers = urls;
            root.coverColors = colors;
        }
    }
}
