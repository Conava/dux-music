pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog
import "Refresh.js" as Refresh
import "Blocked.js" as Blocked

// What online libraries add to the library catalog: search, live album, artist and playlist pages for items
// outside the synced library, recommendations, Explore, radio, and the sign-in with a browser session. Nothing
// here asks the daemon until a library offers the capability. Every call answers through `then(result)`;
// a failure is {error, code}, a late answer for a request that was replaced is dropped.
Singleton {
    id: root

    readonly property var log: Log.scoped("OnlineCatalogService")

    // the icon every online service carries
    readonly property string serviceIcon: "smart_display"
    // [{kind, signInUrl, defaultName}]: kinds whose libraries sign in with a browser session
    property var sessionKinds: []

    // enabled libraries by capability
    readonly property var catalogLibraries: _withCapability("onlineCatalog")
    readonly property var recommendationLibraries: _withCapability("recommendations")
    readonly property var exploreLibraries: _withCapability("explore")
    readonly property var homeShelfLibraries: _withCapability("homeShelves")

    // libraries whose page is the fixed one with the service's sections: signed in, or signed out with Explore
    readonly property var curatedLibraries: homeShelfLibraries.concat(exploreLibraries.filter(l => !homeShelfLibraries.some(h => h.id === l.id) && PlayerService.libraries.some(p => p.id === l.id && p.anonymous === true)))

    // the shelf titles of the last recommendations per "library\nfeed", for Home shelves that name the feed
    property var recommendationTitles: ({})

    readonly property int cacheSize: 40

    // What is blocked never comes back as a suggestion. Answers are cut when they arrive, and the held ones are
    // dropped when the lists change so the next ask applies them.
    readonly property var blocked: BlockService.index
    onBlockedChanged: {
        _recommended = ({});
        _unresolved = ({});
        _homeShelves = ({});
        _searches = [];
        _answers = ({});
    }

    // library id -> how often its account changed this session; views that show what an account has ask again when
    // theirs moves, and an answer asked for before a change is dropped
    property var accountRevisions: ({})

    function accountRevision(libraryId) {
        return accountRevisions[libraryId] ?? 0;
    }

    // Forgets everything held of a library's old account.
    // answers asked for this library so far are about to be dropped
    signal forgetting(string libraryId)

    function forgetAccount(libraryId) {
        forgetting(libraryId);
        const prefix = libraryId + "\n";
        const without = (map, match) => {
            const out = {};
            for (const k in map)
                if (!match(k))
                    out[k] = map[k];
            return out;
        };
        const tickets = _tickets;
        for (const channel in tickets)
            if (channel.split("\n").indexOf(libraryId) >= 0)
                tickets[channel]++;
        // those still waiting for one are told it won't come
        const dropped = [];
        for (const flights of [_recommending, _homeShelving])
            for (const k in flights)
                if (k.split("\n")[0] === libraryId)
                    dropped.push(...flights[k]);
        _draws = without(_draws, k => k.startsWith(prefix));
        _recommended = without(_recommended, k => k === libraryId);
        _unresolved = without(_unresolved, k => k === libraryId);
        _recommending = without(_recommending, k => k.split("\n")[0] === libraryId);
        _homeShelves = without(_homeShelves, k => k.startsWith(prefix));
        _homeShelving = without(_homeShelving, k => k.startsWith(prefix));
        _owned = without(_owned, k => k === libraryId);
        recommendationTitles = without(recommendationTitles, k => k.startsWith(prefix));
        _searches = [];
        _answers = without(_answers, k => k.startsWith(prefix));
        forgetPages();
        dropped.forEach(w => w?.({
                "error": "account changed",
                "code": ""
            }));
        // last, as the views ask again at once
        accountRevisions = Object.assign({}, accountRevisions, {
            [libraryId]: accountRevision(libraryId) + 1
        });
    }

    // answers given while the server was empty don't hold either
    readonly property Connections _refilled: Connections {
        target: CatalogService

        function onLibraryRefilled(id) {
            root.forgetAccount(id);
        }
    }

    // Switching Hide AI-generated music makes every answer of the library stale: what is held goes, and views that
    // follow the account's revision ask again.
    property var _hideAI: ({})
    readonly property string hideAIStates: CatalogService.libraries.filter(l => l.hideAI !== undefined).map(l => l.id + "\n" + l.hideAI).join("\n\n")
    onHideAIStatesChanged: {
        const next = {};
        for (const l of CatalogService.libraries)
            if (l.hideAI !== undefined)
                next[l.id] = l.hideAI;
        for (const id in next)
            if (id in _hideAI && _hideAI[id] !== next[id])
                forgetAccount(id);
        _hideAI = next;
    }

    // then({played: [{library, id, name, artist}], kept: [track]}): what the user already has of a library's
    // albums, raw ids. Played is every album played on this device, kept the tracks stored offline.
    function owned(libraryId, then) {
        DaemonBridge.call("history.albums", {}, played => {
            DaemonBridge.call("cache.list", {
                "library": libraryId
            }, kept => {
                const answer = {
                    "played": played.error ? [] : played,
                    "kept": kept.error ? [] : kept.map(c => c.track)
                };
                root._owned[libraryId] = answer;
                then(answer);
            });
        });
    }

    property var _owned: ({})

    // the last answer of owned() in this session, null before the first
    function knownOwned(libraryId) {
        return _owned[libraryId] ?? null;
    }

    function _withCapability(capability) {
        return CatalogService.libraries.filter(l => l.enabled && (l.capabilities ?? []).indexOf(capability) >= 0);
    }

    function radioCapable(libraryId) {
        return _usable(libraryId, "radio");
    }

    function saveCapable(libraryId) {
        return _usable(libraryId, "saveFiles");
    }

    function _usable(libraryId, capability) {
        return CatalogService.enabledLibrary(libraryId) && CatalogService.hasCapability(libraryId, capability);
    }

    // a Home shelf's library: source "" is the first library with Home shelves; "" when none can answer
    function homeShelfLibrary(source) {
        if (source === "")
            return homeShelfLibraries[0]?.id ?? "";
        return homeShelfLibraries.some(l => l.id === source) ? source : "";
    }

    // the "YouTube Music home" shelf's library: source "" is the first; "" when none can answer
    function feedLibrary(source) {
        if (source === "")
            return curatedLibraries[0]?.id ?? "";
        return curatedLibraries.some(l => l.id === source) ? source : "";
    }

    // the last answer's, else as it was last sent
    function recommendationTitle(libraryId, feed) {
        return recommendationTitles[libraryId + "\n" + feed] || SettingsData.feedTitle(libraryId, feed);
    }

    // Requests

    // the newest request of a channel; an older one's answer is dropped
    property var _tickets: ({})
    // [{key, value}] of live albums, artists and playlists, oldest first, for Back and Forward
    property var _pages: []
    // callbacks of the live page requests in flight, by the same key
    property var _paging: ({})

    function _issue(channel) {
        const tickets = _tickets;
        tickets[channel] = (tickets[channel] ?? 0) + 1;
        return tickets[channel];
    }

    function _current(channel, ticket) {
        return _tickets[channel] === ticket;
    }

    function _ask(channel, method, params, convert, then) {
        const ticket = _issue(channel);
        DaemonBridge.call(method, params, reply => {
            if (!_current(channel, ticket))
                return;
            if (reply.error) {
                then?.({
                    "error": reply.error,
                    "code": reply.code ?? ""
                });
                return;
            }
            then?.(convert(reply));
        });
    }

    // the cached answer or a fresh one, asked once while a page and a play button wait for it; kind is "album",
    // "artist" or "playlist". A list the service cut short isn't cached. first: a playlist page may answer with its
    // first page only; the whole one is asked again when it ends.
    function _page(kind, libraryId, rawId, convert, then, prefetch, first) {
        const cacheKey = kind + "\n" + libraryId + "\n" + rawId;
        const hit = Catalog.lruGet(_pages, cacheKey);
        if (hit !== undefined) {
            _pages = Catalog.lruTouch(_pages, cacheKey);
            then?.(hit);
            return;
        }
        const key = first === true ? cacheKey + "\nfirst" : cacheKey;
        // a page the user opened doesn't wait on a request asked ahead, which the daemon serves last
        const flying = _paging[key];
        if (flying && (prefetch === true || flying.prefetch !== true)) {
            flying.push(then);
            return;
        }
        const waiters = [then];
        waiters.prefetch = prefetch === true;
        _paging[key] = waiters;
        const params = {
            "library": libraryId,
            "id": rawId
        };
        if (prefetch === true)
            params.prefetch = true;
        if (first === true)
            params.first = true;
        DaemonBridge.call("catalog." + kind, params, reply => {
            // forgetPages may have made room for a newer request
            const current = root._paging[key] === waiters;
            if (current)
                delete root._paging[key];
            if (reply.error) {
                waiters.forEach(w => w?.({
                        "error": reply.error,
                        "code": reply.code ?? ""
                    }));
                return;
            }
            let live = convert(reply, libraryId);
            // a reply in part to a request for the whole list: the service cut it short, so nothing more follows
            if (reply.partial === true && first !== true) {
                live = Object.assign({}, live, {
                    "partial": false,
                    "cut": true
                });
                if (prefetch !== true)
                    DaemonBridge.notice(I18n.tr("Some tracks couldn't be loaded", "toast when a playlist of an online library loaded only in part"));
            }
            if (current && reply.partial !== true)
                root._pages = Catalog.lruPut(root._pages, cacheKey, live, root.cacheSize);
            waiters.forEach(w => w?.(live));
        });
    }

    // The synced catalog answers for what it holds; then(result) gets its object (an artist as
    // {artist, topTracks: [], sections: [], related: []}), not marked live.
    function album(libraryId, rawId, then) {
        const synced = CatalogService.album(libraryId + ":" + rawId);
        if (synced) {
            then?.(synced);
            return;
        }
        _page("album", libraryId, rawId, Catalog.liveAlbum, then);
    }

    // then({artist, topTracks, sections: [{id, title, more, albums}], related})
    function artist(libraryId, rawId, then) {
        const synced = CatalogService.artist(libraryId + ":" + rawId);
        if (synced) {
            then?.({
                "artist": synced,
                "topTracks": [],
                "sections": [],
                "playlists": [],
                "related": []
            });
            return;
        }
        liveArtist(libraryId, rawId, then);
    }

    // The library's own answer even for an artist the catalog holds, for its live sections.
    function liveArtist(libraryId, rawId, then) {
        _page("artist", libraryId, rawId, Catalog.liveArtist, then);
    }

    // first: a page asks for the first tracks only when the playlist is long
    function playlist(libraryId, rawId, then, first) {
        const synced = PlaylistService.playlist(libraryId + ":" + rawId);
        if (synced) {
            then?.(synced);
            return;
        }
        _page("playlist", libraryId, rawId, Catalog.livePlaylist, then, false, first);
    }

    // then(tracks) with the tracks of a live album or playlist: its own when it holds them (a page's copy), else
    // what its library answers. A failure toasts and skips then; failed() runs after the toast.
    function itemTracks(kind, item, then, failed) {
        const own = kind === "album" ? item.tracks : item.items;
        if ((own ?? []).length > 0 && item.partial !== true) {
            then(own);
            return;
        }
        const answer = reply => {
            if (reply.error) {
                DaemonBridge.notice(I18n.tr("Couldn't load the tracks", "toast when the tracks of an album or playlist can't be loaded"));
                failed?.();
                return;
            }
            then((kind === "album" ? reply.tracks : reply.items) ?? []);
        };
        if (kind === "album")
            album(item.library, item.rawId, answer);
        else
            playlist(item.library, item.rawId, answer);
    }

    // Fetches the page of an album, artist or playlist tile ahead, at the daemon's lowest priority, into the cache the
    // page reads. Nothing for what the catalog holds or a library without an online catalog.
    function prefetchPage(kind, item) {
        const library = item?.library ?? "";
        const id = item?.id ?? "";
        if (library === "" || !id.startsWith(library + ":") || !_usable(library, "onlineCatalog"))
            return;
        const raw = id.slice(library.length + 1);
        switch (kind) {
        case "album":
            if (!CatalogService.album(id))
                _page("album", library, raw, Catalog.liveAlbum, null, true);
            return;
        case "artist":
            _page("artist", library, raw, Catalog.liveArtist, null, true);
            return;
        case "playlist":
            if (!PlaylistService.playlist(id))
                _page("playlist", library, raw, Catalog.livePlaylist, null, true, true);
            return;
        }
    }

    // The answers of the lists a page asks for, by "library\n…" key, for Back and for a page opened again: {value, at},
    // reused for recommendationsMaxAge and dropped with the account.
    property var _answers: ({})
    property var _answerOrder: []
    readonly property int answerMax: 40

    function _known(key) {
        const hit = _answers[key];
        return hit && Date.now() - hit.at < recommendationsMaxAge ? hit.value : undefined;
    }

    // _ask for an answer worth keeping: a hit answers at once, a failure isn't kept
    function _askKept(key, channel, method, params, convert, then, anew) {
        const hit = anew ? undefined : _known(key);
        if (hit !== undefined) {
            then?.(hit);
            return;
        }
        _ask(channel, method, params, convert, reply => {
            if (!reply?.error) {
                const order = root._answerOrder.filter(k => k !== key).concat([key]);
                const next = Object.assign({}, root._answers, {
                    [key]: {
                        "value": reply,
                        "at": Date.now()
                    }
                });
                for (const old of order.splice(0, Math.max(0, order.length - root.answerMax)))
                    delete next[old];
                root._answers = next;
                root._answerOrder = order;
            }
            then?.(reply);
        });
    }

    // then([albums]): the whole section
    function artistAlbums(libraryId, rawId, section, then) {
        _askKept(libraryId + "\nartistAlbums\n" + rawId + "\n" + section, "artistAlbums\n" + libraryId + "\n" + rawId + "\n" + section, "catalog.artistAlbums", {
            "library": libraryId,
            "id": rawId,
            "section": section
        }, reply => reply.map(a => Catalog.liveAlbum(a, libraryId)), then);
    }

    // [{key, value: {results, at}}] of the last searches, oldest first, so Back from a result needn't search again
    property var _searches: []
    readonly property int searchMaxAge: 600000

    function _searchKey(query) {
        return catalogLibraries.map(l => l.id).join(",") + "\n" + query;
    }

    // the answer of an earlier search of this query, undefined when there is none or it is old
    function knownSearch(query) {
        const hit = Catalog.lruGet(_searches, _searchKey(query));
        return hit !== undefined && Date.now() - hit.at < searchMaxAge ? hit.results : undefined;
    }

    // then([{library, artists, albums, tracks, playlists} or {library, error, code}]), one per library
    function search(query, then) {
        const key = _searchKey(query);
        _ask("search", "catalog.search", {
            "query": query
        }, reply => Catalog.liveSearch(reply), reply => {
            if (Array.isArray(reply) && !reply.some(r => r.error !== undefined))
                root._searches = Catalog.lruPut(root._searches, key, {
                    "results": reply,
                    "at": Date.now()
                }, root.cacheSize);
            then?.(reply);
        });
    }

    // then({type, cursor, items}) with one page of a library's search for one type; a newer request of the
    // library drops the answer, so a new query or type wins over pages still on their way
    function searchPage(libraryId, query, type, cursor, then) {
        const params = {
            "library": libraryId,
            "query": query,
            "type": type
        };
        if (cursor)
            params.cursor = cursor;
        _ask("searchPage\n" + libraryId, "catalog.searchPage", params, reply => Catalog.liveSearchPage(reply, libraryId), then);
    }

    // then([album]) with every release of an artist; sort is "newest" or "popular"
    function artistReleases(libraryId, rawId, sort, then) {
        _askKept(libraryId + "\nartistReleases\n" + rawId + "\n" + sort, "artistReleases\n" + libraryId + "\n" + rawId, "catalog.artistReleases", {
            "library": libraryId,
            "id": rawId,
            "sort": sort
        }, reply => (reply ?? []).map(a => Catalog.liveAlbum(a, libraryId)), then);
    }

    // then({cursor, items: [track]}) with one page of an artist's songs; sort is "newest" or "plays", and the
    // cursor is "" after the last page
    function artistSongs(libraryId, rawId, sort, cursor, then) {
        const params = {
            "library": libraryId,
            "id": rawId,
            "sort": sort
        };
        if (cursor)
            params.cursor = cursor;
        const convert = reply => ({
                    "cursor": reply.cursor ?? "",
                    "items": (reply.items ?? []).map(t => Catalog.liveTrack(t, libraryId))
                });
        const channel = "artistSongs\n" + libraryId + "\n" + rawId;
        // only the first page is kept; the later ones follow a cursor
        if (cursor)
            _ask(channel, "catalog.artistSongs", params, convert, then);
        else
            _askKept(libraryId + "\nartistSongs\n" + rawId + "\n" + sort, channel, "catalog.artistSongs", params, convert, then);
    }

    // How long a library's recommendations are reused: Home shelves and the Add shelf sheet ask for the same feeds.
    readonly property int recommendationsMaxAge: 120000
    // [{shelves, at}] by library
    property var _recommended: ({})
    // callbacks of the request in flight by library
    property var _recommending: ({})

    // by "library\nshelf", the seed of the last refresh that answered
    property var _draws: ({})

    function drew(libraryId, shelfId, seed) {
        _draws[libraryId + "\n" + shelfId] = seed;
    }

    // the seed of a shelf's last refresh, 0 before one
    function drawOf(libraryId, shelfId) {
        return _draws[libraryId + "\n" + shelfId] ?? 0;
    }

    // the entries of a shelf as the last refresh has them
    function drawn(libraryId, shelfId, entries) {
        return Refresh.vary(entries, shelfId, drawOf(libraryId, shelfId));
    }

    // a library's last recommendations this session, however old, or null
    function knownRecommendations(libraryId) {
        return _recommended[libraryId]?.shelves ?? null;
    }

    // how soon an answer with a shelf whose kind is still being worked out is asked for again
    readonly property int pendingKindsDelay: 5000
    // an answer that followed such a one
    signal recommendationsAnswered(string libraryId, var shelves)
    // by library: how often in a row its pending answer was asked again, and how many views show its recommendations
    property var _unresolved: ({})
    property var _watched: ({})

    // libraries: ids, one per line
    function watchRecommendations(libraries, by) {
        for (const id of libraries.split("\n").filter(l => l !== ""))
            _watched[id] = (_watched[id] ?? 0) + by;
        _arm();
    }

    function _due() {
        return Object.keys(_unresolved).filter(id => Catalog.asksAgain(true, _unresolved[id], _watched[id] > 0) && !_recommending[id]);
    }

    function _arm() {
        if (_due().length === 0)
            kindsTimer.stop();
        else if (!kindsTimer.running)
            kindsTimer.start();
    }

    // then([{id, title, library, items: [{type, track|album|playlist|artist}]}]); asks once per library
    // while several shelves wait for the same answer. anew: past what is kept.
    function recommendations(libraryId, then, anew) {
        const hit = _recommended[libraryId];
        const attempts = _unresolved[libraryId];
        // a pending answer isn't kept for long, until it was asked again often enough
        const maxAge = attempts !== undefined && Catalog.asksAgain(true, attempts, true) ? pendingKindsDelay : recommendationsMaxAge;
        if (!anew && hit && Date.now() - hit.at < maxAge) {
            then?.(hit.shelves);
            return;
        }
        // past the normal time, it may be asked again as often as before
        if (attempts !== undefined && !Catalog.asksAgain(true, attempts, true))
            _unresolved[libraryId] = 0;
        _askRecommendations(libraryId, then, anew);
    }

    function _askRecommendations(libraryId, then, anew) {
        // a refresh isn't answered by a request from before it
        const key = libraryId + (anew ? "\nanew" : "");
        const waiting = _recommending[key];
        if (waiting) {
            waiting.push(then);
            return;
        }
        _recommending[key] = [then];
        const account = accountRevision(libraryId);
        const params = {
            "library": libraryId
        };
        if (anew)
            params.refresh = true;
        DaemonBridge.call("catalog.recommendations", params, reply => {
            if (root.accountRevision(libraryId) !== account)
                return;
            const waiters = root._recommending[key] ?? [];
            delete root._recommending[key];
            if (reply.error) {
                const failure = {
                    "error": reply.error,
                    "code": reply.code ?? ""
                };
                waiters.forEach(w => w?.(failure));
                root._arm();
                return;
            }
            const shelves = Blocked.shelves(root.blocked, Catalog.liveShelves(reply, libraryId));
            const followsPending = root._unresolved[libraryId] !== undefined;
            if (Catalog.anyPending(shelves))
                root._unresolved[libraryId] = root._unresolved[libraryId] ?? 0;
            else
                delete root._unresolved[libraryId];
            root._recommended[libraryId] = {
                "shelves": shelves,
                "at": Date.now()
            };
            const titles = Object.assign({}, root.recommendationTitles);
            for (const sh of shelves) {
                titles[libraryId + "\n" + sh.id] = Catalog.feedHeading(sh, Phrases.join);
                if (sh.kind !== "")
                    titles[libraryId + "\n" + sh.kind] = Catalog.feedHeading(Catalog.findFeed(shelves, sh.kind), Phrases.join);
            }
            root.recommendationTitles = titles;
            const upgraded = Catalog.upgradeFeeds(UiConfig.homeShelves(), libraryId, shelves);
            if (upgraded)
                UiConfig.setHomeShelves(upgraded);
            SettingsData.rememberFeeds(libraryId, shelves);
            waiters.forEach(w => w?.(shelves));
            if (followsPending)
                root.recommendationsAnswered(libraryId, shelves);
            root._arm();
        });
    }

    Timer {
        id: kindsTimer
        interval: root.pendingKindsDelay
        onTriggered: {
            for (const id of root._due()) {
                root._unresolved[id]++;
                root._askRecommendations(id, null);
            }
        }
    }

    // the daemon gives up on a Home shelf after 5 minutes (New from followed artists reads every followed artist), so
    // the UI waits a little longer
    readonly property int homeShelfTimeout: 305000
    // {shelf, at} by "library\nshelf"
    property var _homeShelves: ({})
    // callbacks of the request in flight by "library\nshelf"
    property var _homeShelving: ({})

    // the last answer for a Home shelf this session, however old; null before the first, and for one that left with
    // tracks unchecked for AI labels: showing it first would put rows in that the next answer takes out
    function knownHomeShelf(libraryId, shelfId) {
        const shelf = _homeShelves[libraryId + "\n" + shelfId]?.shelf;
        return shelf && shelf.unchecked !== true ? shelf : null;
    }

    // whether the library hides AI-generated music
    function hidesAI(libraryId) {
        return CatalogService.library(libraryId)?.hideAI === true;
    }

    // then({id, title, library, items: [{type, track|album|playlist|artist}]}) with one of Home's shelves for a
    // library's account; asks once while several shelves wait for the same answer. page: the shelf is the page the
    // user opened, which the daemon serves before the Home shelves it fills in the background. anew: past what is
    // kept.
    function homeShelf(libraryId, shelfId, then, page, anew) {
        const cacheKey = libraryId + "\n" + shelfId;
        const hit = _homeShelves[cacheKey];
        if (!anew && hit && hit.shelf.unchecked !== true && Date.now() - hit.at < recommendationsMaxAge) {
            then?.(hit.shelf);
            return;
        }
        const key = cacheKey + (page === true ? "\npage" : "") + (anew ? "\nanew" : "");
        const waiting = _homeShelving[key];
        if (waiting) {
            waiting.push(then);
            return;
        }
        _homeShelving[key] = [then];
        const account = accountRevision(libraryId);
        const params = {
            "library": libraryId,
            "id": shelfId
        };
        if (page === true)
            params.page = true;
        if (anew)
            params.refresh = true;
        DaemonBridge.call("catalog.homeShelf", params, reply => {
            if (root.accountRevision(libraryId) !== account)
                return;
            const waiters = root._homeShelving[key] ?? [];
            delete root._homeShelving[key];
            if (reply.error) {
                const failure = {
                    "error": reply.error,
                    "code": reply.code ?? ""
                };
                waiters.forEach(w => w?.(failure));
                return;
            }
            const shelf = Blocked.shelves(root.blocked, Catalog.liveShelves([reply], libraryId))[0];
            root._homeShelves[cacheKey] = {
                "shelf": shelf,
                "at": Date.now()
            };
            waiters.forEach(w => w?.(shelf));
        }, homeShelfTimeout);
    }

    // then(shelf) like homeShelf for a shelf opened as a list of its own. A held answer that left nothing unchecked
    // is used as it is; else the daemon checks every track before it answers, so the list is shown once and never
    // changes, and the answer is kept for Home.
    function homeShelfAll(libraryId, shelfId, then, page) {
        const key = libraryId + "\n" + shelfId;
        const hit = _homeShelves[key];
        if (hit && hit.shelf.unchecked !== true && Date.now() - hit.at < recommendationsMaxAge) {
            then?.(hit.shelf);
            return;
        }
        const channel = "homeShelfAll\n" + key;
        const ticket = _issue(channel);
        const account = accountRevision(libraryId);
        const params = {
            "library": libraryId,
            "id": shelfId,
            "all": true
        };
        if (page === true)
            params.page = true;
        DaemonBridge.call("catalog.homeShelf", params, reply => {
            if (!root._current(channel, ticket) || root.accountRevision(libraryId) !== account)
                return;
            if (reply.error) {
                then?.({
                    "error": reply.error,
                    "code": reply.code ?? ""
                });
                return;
            }
            const shelf = Blocked.shelves(root.blocked, Catalog.liveShelves([reply], libraryId))[0];
            root._homeShelves[key] = {
                "shelf": shelf,
                "at": Date.now()
            };
            then?.(shelf);
        }, homeShelfTimeout);
    }

    // then({id, title, library, cursor, items}) with the page of a Home shelf after cursor; the cursor of a
    // shelf or of its previous page, "" in the answer after the last page
    function homeShelfPage(libraryId, shelfId, cursor, then) {
        _ask("homeShelfPage\n" + libraryId + "\n" + shelfId, "catalog.homeShelf", {
            "library": libraryId,
            "id": shelfId,
            "cursor": cursor
        }, reply => Blocked.shelves(root.blocked, Catalog.liveShelves([reply], libraryId))[0], then);
    }

    // then({library, charts: [shelf], newReleases: [album], moods: [{id, name, color}], genres: [...]})
    // `asker` keeps a request of the Explore page and one of a library page from replacing each other. anew: past what
    // is kept.
    function explore(libraryId, then, asker, anew) {
        const key = libraryId + "\nexplore";
        const params = {
            "library": libraryId
        };
        if (anew)
            params.refresh = true;
        _askKept(key, "explore\n" + (asker ?? "") + "\n" + libraryId, "catalog.explore", params, reply => {
            const page = Catalog.liveExplore(reply, libraryId);
            return Object.assign({}, page, {
                "charts": Blocked.shelves(root.blocked, page.charts ?? [])
            });
        }, then, anew);
    }

    // then([shelf]) for a mood or genre of Explore
    function category(libraryId, id, then) {
        _askKept(libraryId + "\ncategory\n" + id, "category\n" + libraryId + "\n" + id, "catalog.category", {
            "library": libraryId,
            "id": id
        }, reply => Blocked.shelves(root.blocked, Catalog.liveShelves(reply, libraryId)), then);
    }

    // Forgets the cached live pages, e.g. after an edit that changes what a page shows.
    function forgetPages() {
        _answers = ({});
        _pages = [];
        _paging = {};
    }

    function startRadio(track, shelf) {
        PlayerService.playRadio(track, shelf);
    }

    // Sign-in with a browser session

    // then([{id, browser, profile, default, signedIn}])
    function browserSessions(kind, then) {
        _ask("browserSessions\n" + kind, "libraries.browserSessions", {
            "kind": kind
        }, reply => reply, then);
    }

    // then([{browser, source, folders}]): where each browser keeps its profiles, as Flatpak --filesystem folders
    function browserFolders(then) {
        _ask("browserFolders", "libraries.browserFolders", null, reply => reply, then);
    }

    // Reads the cookies of a browser profile (browserId) or a pasted text; then({ticket, account}) or {error, code}.
    // The ticket goes to CatalogService.addSessionLibrary or updateLibrary({session}). Signing libraryId in again, the
    // ticket keeps the account that library acts as while the session holds it.
    function importSession(kind, browserId, cookies, libraryId, then) {
        const params = {
            "kind": kind
        };
        if (libraryId)
            params.library = libraryId;
        if (browserId)
            params.browser = browserId;
        else
            params.cookies = cookies;
        _ask("importSession", "libraries.importSession", params, reply => reply, then);
    }

    // The sign-in window: a browser with a profile of the app's own. then({browser, flatpak}), browser "" when no
    // supported one is installed.
    function windowSignInBrowser(then) {
        _ask("windowSignInBrowser", "libraries.windowSignInBrowser", null, reply => reply, then);
    }

    // then({session, browser, source, commands}) or {error, code}; commands, in a Flatpak only, are what the user runs.
    // Every reply is delivered, so a caller that left can cancel the window it opened.
    function windowSignIn(kind, libraryId, then) {
        const params = {
            "kind": kind
        };
        if (libraryId)
            params.library = libraryId;
        DaemonBridge.call("libraries.windowSignIn", params, then);
    }

    // then() gets the daemon's state reply; SignIn.js reads it
    function windowSignInState(session, then) {
        DaemonBridge.call("libraries.windowSignInState", {
            "session": session
        }, then, 0, true);
    }

    // closes the window and forgets its ticket; not after a library took the ticket
    function windowSignInCancel(session) {
        DaemonBridge.call("libraries.windowSignInCancel", {
            "session": session
        }, null, 0, true);
    }

    // The accounts a stored library (libraryId) or a sign-in ticket can act as, then([{id, name, handle, email,
    // photo, brand, selected}]) or {error, code}. Each caller guards against stale replies itself.
    function accounts(kind, libraryId, ticket, then) {
        DaemonBridge.call("libraries.accounts", libraryId !== "" ? {
            "library": libraryId
        } : {
            "kind": kind,
            "session": ticket
        }, reply => then(reply.error ? {
                "error": reply.error,
                "code": reply.code ?? ""
            } : reply));
    }

    // Makes the library or the ticket act as the account `id` from accounts(); then(reply) with {error, code} on failure.
    function setAccount(kind, libraryId, ticket, id, then) {
        DaemonBridge.call("libraries.setAccount", libraryId !== "" ? {
            "library": libraryId,
            "account": id
        } : {
            "kind": kind,
            "session": ticket,
            "account": id
        }, then);
    }

    function openSignIn(kind) {
        const url = sessionKinds.find(k => k.kind === kind)?.signInUrl ?? "";
        if (url !== "")
            Qt.openUrlExternally(url);
    }

    function _loadKinds() {
        DaemonBridge.call("libraries.sessionKinds", null, r => {
            if (!r.error)
                root.sessionKinds = r;
        });
    }

    Component.onCompleted: {
        if (DaemonBridge.subscribed)
            _loadKinds();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._loadKinds();
        }
    }

    Connections {
        target: CatalogService

        function onAccountChanged(id) {
            SettingsData.forgetFeeds(id);
            root.forgetAccount(id);
        }
    }
}
