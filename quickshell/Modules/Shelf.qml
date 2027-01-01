pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Common/Layouts.js" as Layouts
import "../Services/Catalog.js" as Catalog
import "../Services/Refresh.js" as Refresh
import "../Services/Releases.js" as Releases

// One shelf of Home or a library page: a source of items shown as a carousel row, a grid, a list, a ranked list or a
// lead tile with two rows of small ones beside it. The title is the link to the full page; "Continue listening" is a
// single card. Items show the info lines of their page kind.
Column {
    id: root

    // a home shelf instance {id, type, hidden, options: {source?, layout, size}}
    required property var shelf
    required property string title
    // Home in edit mode shows an empty shelf's outlines
    property bool editing: false
    // a library page's section: narrows the album, artist, track, playlist and favorite sources to this library,
    // and the title opens that library's full list
    property string library: ""
    // the page whose refresh button this follows: a library, "" for Home
    property string page: library
    // shows every item, up to shelfFetchLimit
    property bool whole: false
    // the full list a recommendation shelf's title opens, instead of its feed's
    property var opens: null
    readonly property var source: ({
            "type": shelf.type,
            "id": shelf.options.source ?? ""
        })
    readonly property var savedView: source.type === "view" ? UiConfig.effective.savedViews.find(v => v.id === source.id) ?? null : null
    // a recommendation, service or suggested shelf: [{type, item}] of its feed, mixed kinds, filled once it is answered
    property var feedAll: []
    // without what is blocked; lists of the user's own keep it
    readonly property var feedItems: suggests ? feedAll.filter(e => !BlockService.hides(e.type, e.item)) : feedAll
    property bool feedLoaded: false
    readonly property bool recommended: source.type === "recommendation"
    readonly property bool service: source.type === "serviceShelf"
    // the app's own suggestions
    readonly property bool suggested: source.type === "suggested"
    // Recently added: albums, and the songs that came alone
    readonly property bool dated: source.type === "recentlyAdded"
    onDatedChanged: {
        if (dated)
            CatalogService.wantRecent();
    }
    readonly property var datedEntries: dated ? CatalogService.recentEntries() : []
    // what the tiles show: liveEntries and liveItems, but unchanged while Router.holdsShelves
    property var entries: []
    property var items: []
    readonly property var liveEntries: dated ? datedEntries : feedItems
    readonly property bool held: Router.holdsShelves
    onHeldChanged: sync()
    onLiveEntriesChanged: sync()
    onLiveItemsChanged: sync()
    Component.onCompleted: sync()

    function sync() {
        // a shelf built during a press has nothing to keep yet
        if (held && items.length > 0)
            return;
        entries = liveEntries;
        items = liveItems;
    }
    readonly property bool mixed: recommended || service || suggested || dated && datedEntries.some(e => e.type === "track")
    readonly property string serviceLibrary: service ? OnlineCatalogService.homeShelfLibrary(source.id) : ""
    // New releases and Trending of a library without Home shelves (signed out) come from its Explore answer
    readonly property string exploreLibrary: service && serviceLibrary === "" && Catalog.exploreEntries(shelf.options.shelf ?? "", null) !== null && OnlineCatalogService.exploreLibraries.some(l => l.id === source.id) ? source.id : ""
    readonly property string feed: shelf.options.feed ?? ""
    readonly property bool feedCapable: recommended && OnlineCatalogService.recommendationLibraries.some(l => l.id === source.id)
    // the order of a custom page set to Random, fixed per shelf
    readonly property int seed: Date.now() % 1000000007
    readonly property string kind: {
        switch (source.type) {
        case "favoriteTracks":
        case "recentTracks":
        case "mostPlayed":
        case "playlist":
        case "tracks":
            return "track";
        case "artists":
        case "subscriptions":
            return "artist";
        case "playlists":
            return "playlist";
        case "view":
            return UiConfig.kindOf(savedView?.type ?? "albums");
        case "recommendation":
        case "serviceShelf":
        case "suggested":
            return feedItems.length > 0 && feedItems.every(e => e.type === "track") ? "track" : "album";
        case "recentlyAdded":
            return datedEntries.length > 0 && datedEntries.every(e => e.type === "track") ? "track" : "album";
        }
        return "album";
    }
    readonly property var liveItems: {
        switch (source.type) {
        case "favoriteTracks":
            // Home previews a sample of them, the library's page the newest
            return library === "" ? Refresh.sample(PlayerService.favoriteTracks(), RefreshService.favorites, t => CatalogService.heartedAt("track", CatalogService.key(t))) : PlayerService.favoriteTracks().filter(t => t.library === library);
        case "tracks":
            // in the index's order: sorting a large library on every publish would stall the page
            return PlayerService.query("tracks", {
                "sort": "",
                "filters": {
                    "library": library
                }
            });
        case "artists":
            return PlayerService.query("artists", {
                "sort": "name",
                "filters": {
                    "library": library
                }
            });
        case "subscriptions":
            return PlayerService.query("artists", {
                "sort": "name",
                "filters": {
                    "subscribed": true
                }
            });
        case "recentTracks":
            return PlayerService.recentTracks.map(t => PlayerService.track(t)).filter(t => PlayerService.enabledLibrary(t.library));
        case "mostPlayed":
            return PlayerService.mostPlayed();
        case "recentlyAdded":
            return datedEntries.map(e => e.item);
        case "favoriteAlbums":
            return Refresh.sample(PlayerService.visibleAlbums().filter(a => a.favorite), RefreshService.favorites, a => CatalogService.heartedAt("album", a.id));
        case "playlists":
            {
                const all = PlayerService.query("playlists", {
                    "sort": "name"
                });
                return library === "" ? all : all.filter(p => p.kind === "server" && p.library === library);
            }
        case "playlist":
            return PlayerService.playlistTracks(source.id);
        case "library":
            return PlayerService.query("albums", {
                "sort": "title",
                "filters": {
                    "library": source.id
                }
            });
        case "recommendation":
        case "serviceShelf":
        case "suggested":
            return feedItems.map(e => e.item);
        case "view":
            {
                if (!savedView)
                    return [];
                const options = UiConfig.savedViewOptions(savedView);
                return Catalog.shape(PlayerService.query(savedView.type, options.sort === "random" ? Object.assign({}, options, {
                    "sort": ""
                }) : options), options, seed, "");
            }
        }
        return [];
    }
    readonly property var lines: (savedView ? UiConfig.savedViewOptions(savedView) : UiConfig.pageOptions(kind + "s", "")).lines
    // recommendation and service shelves mix kinds, each item with its own kind's lines
    function kindAt(index) {
        return mixed ? entries[index]?.type ?? "album" : kind;
    }

    function linesAt(index) {
        return mixed ? UiConfig.pageOptions(kindAt(index) + "s", "").lines : lines;
    }

    // A recommendation or service shelf is there from the first frame, in its place and at its final size with
    // quiet placeholders, while its answer is on its way. What the UI already knows of it shows at once and is
    // updated in place; a shelf known to be empty, or one whose answer is empty or fails, takes no room.
    property bool feedWaiting: false
    // the last request for its feed got no answer
    property bool feedFailed: false
    readonly property bool waiting: mixed && feedWaiting && items.length === 0
    // the content fades in after a wait
    property real reveal: 1
    // Discover is songs, a row of one line; the other shelves hold albums and playlists, rows of two
    readonly property real waitRowHeight: service && (shelf.options.shelf ?? "") === "discover" ? PlayerMetrics.listRowHeight : PlayerMetrics.listRowTwoLineHeight

    function arrive(entries) {
        const fade = feedWaiting && entries.length > 0 && Theme.animationsEnabled;
        if (fade)
            reveal = 0;
        feedAll = entries;
        feedWaiting = false;
        if (fade)
            revealIn.restart();
    }

    function entriesOf(answer) {
        return (answer?.items ?? []).map(i => ({
                    "type": i.type,
                    "item": i[i.type]
                }));
    }

    // New from followed artists: the followed artists' releases and the service's new releases by artists any library
    // holds, without the albums already played, kept offline or on a playlist. owned: OnlineCatalogService.owned()
    function composeReleases(followed, explore, owned, library) {
        const names = {};
        for (const a of PlayerService.query("artists", {
            "sort": "",
            "filters": {
                "library": ""
            }
        }))
            names[Catalog.fold(a.name)] = true;
        const onPlaylists = [];
        for (const p of PlayerService.query("playlists", {
            "sort": ""
        }))
            for (const t of PlayerService.playlistTracks(p.id))
                onPlaylists.push(Releases.albumOfTrack(t));
        const have = Releases.haveKeys(owned.played.concat(owned.kept.map(Releases.albumOfTrack), onPlaylists), Catalog.fold);
        return Releases.compose({
            "followed": entriesOf(followed),
            "explore": explore && explore.error === undefined ? entriesOf(explore) : [],
            "names": names,
            "fold": Catalog.fold,
            "listened": album => Releases.has(have, album, Catalog.fold),
            "year": new Date().getFullYear(),
            "seed": OnlineCatalogService.drawOf(library, "new-from-artists") || seed,
            "limit": PlayerMetrics.shelfFetchLimit
        });
    }

    function loadFeed() {
        feedAsked = feedAccount;
        feedAskedOf = source.id;
        const library = source.id;
        const wanted = feed;
        const known = Catalog.findFeed(OnlineCatalogService.knownRecommendations(library) ?? [], wanted);
        if (known)
            feedAll = OnlineCatalogService.drawn(library, "feed:" + wanted, entriesOf(known));
        else
            feedWaiting = !SettingsData.shelfKnownEmpty(library, "feed:" + wanted);
        OnlineCatalogService.recommendations(library, shelves => {
            if (root?.source.id !== library || root.feed !== wanted)
                return;
            if (shelves.error !== undefined) {
                root.feedWaiting = false;
                root.feedFailed = true;
                return;
            }
            root.arriveFeed(library, wanted, shelves);
        });
    }

    function arriveFeed(library, wanted, shelves) {
        // what showed before stays until the shelf can be told apart
        if (Catalog.feedPending(shelves, wanted)) {
            feedWaiting = false;
            return;
        }
        const entries = entriesOf(Catalog.findFeed(shelves, wanted));
        SettingsData.setShelfEmpty(library, "feed:" + wanted, entries.length === 0);
        const drawn = OnlineCatalogService.drawn(library, "feed:" + wanted, entries);
        // a repeated answer leaves the tiles that stay alone
        if (feedWaiting || !Catalog.sameItems(drawn, feedAll))
            arrive(drawn);
        feedLoaded = true;
        feedFailed = false;
    }

    Connections {
        target: OnlineCatalogService
        enabled: root.recommended

        function onRecommendationsAnswered(library, shelves) {
            if (library === root.source.id)
                root.arriveFeed(library, root.feed, shelves);
        }
    }

    onFeedCapableChanged: {
        if (feedCapable && !feedLoaded)
            loadFeed();
    }

    // another account's recommendations replace the old one's, also while the old ones are on their way; -1 until
    // the first ask
    readonly property int feedAccount: recommended ? OnlineCatalogService.accountRevision(source.id) : 0
    property int feedAsked: -1
    property string feedAskedOf: ""
    onFeedAccountChanged: {
        if (feedCapable && feedAskedOf === source.id && feedAsked >= 0 && feedAsked !== feedAccount)
            loadFeed();
    }

    function loadService() {
        serviceAsked = serviceAccount;
        serviceAskedOf = serviceLibrary;
        const library = serviceLibrary;
        const wanted = shelf.options.shelf ?? "";
        feedAll = [];
        feedWaiting = false;
        if (library === "")
            return;
        // the last answer in this session, however old, until the new one is in
        const releases = wanted === "new-from-artists";
        const known = OnlineCatalogService.knownHomeShelf(library, wanted);
        const have = releases ? OnlineCatalogService.knownOwned(library) : null;
        // without what the user has, the last answer would show albums that are about to leave
        if (known && (!releases || have)) {
            feedAll = releases ? composeReleases(known, OnlineCatalogService.knownHomeShelf(library, "new-releases"), have, library) : OnlineCatalogService.drawn(library, wanted, entriesOf(known));
        } else {
            // empty last time: no room until the answer says otherwise
            feedWaiting = !SettingsData.shelfKnownEmpty(library, wanted);
        }
        const shown = entries => {
            if (root?.serviceLibrary !== library)
                return;
            if (entries === null)
                root.feedWaiting = false;
            else
                root.arrive(entries);
        };
        if (releases)
            return fetchReleases(library, shown);
        OnlineCatalogService.homeShelf(library, wanted, answer => {
            if (!answer || answer.error !== undefined)
                return shown(null);
            const entries = root?.entriesOf(answer) ?? [];
            SettingsData.setShelfEmpty(library, wanted, entries.length === 0);
            shown(OnlineCatalogService.drawn(library, wanted, entries));
        });
    }

    onServiceLibraryChanged: loadService()
    readonly property int serviceAccount: OnlineCatalogService.accountRevision(serviceLibrary)
    property int serviceAsked: -1
    property string serviceAskedOf: ""
    onServiceAccountChanged: {
        if (serviceAskedOf === serviceLibrary && serviceAsked >= 0 && serviceAsked !== serviceAccount)
            loadService();
    }

    function loadExplore() {
        exploreAsked = exploreAccount;
        exploreAskedOf = exploreLibrary;
        const library = exploreLibrary;
        const wanted = shelf.options.shelf ?? "";
        feedAll = [];
        feedWaiting = false;
        if (library === "")
            return;
        feedWaiting = !SettingsData.shelfKnownEmpty(library, wanted);
        OnlineCatalogService.explore(library, page => {
            if (root?.exploreLibrary !== library)
                return;
            if (page.error !== undefined) {
                root.feedWaiting = false;
                return;
            }
            root.arriveExplore(library, wanted, page);
        }, "shelf:" + wanted);
    }

    function arriveExplore(library, wanted, page) {
        const entries = Catalog.exploreEntries(wanted, page);
        SettingsData.setShelfEmpty(library, wanted, entries.length === 0);
        arrive(OnlineCatalogService.drawn(library, wanted, entries));
    }

    onExploreLibraryChanged: loadExplore()
    readonly property int exploreAccount: OnlineCatalogService.accountRevision(exploreLibrary)
    property int exploreAsked: -1
    property string exploreAskedOf: ""
    onExploreAccountChanged: {
        if (exploreAskedOf === exploreLibrary && exploreAsked >= 0 && exploreAsked !== exploreAccount)
            loadExplore();
    }

    readonly property string ownId: suggested ? shelf.options.shelf ?? "" : ""
    readonly property var own: suggested ? RecommendationService.shelf(ownId) : null
    readonly property bool ownExpected: suggested && RecommendationService.expects(ownId)
    onOwnExpectedChanged: loadOwn()
    onOwnChanged: loadOwn()

    function loadOwn() {
        if (!suggested || releasesHeld && feedAll.length > 0)
            return;
        const mine = own?.first ? own.items.slice(0, own.first) : own?.items ?? [];
        const all = releaseLibrary === "" ? mine : Releases.join(mine, serviceReleases, Catalog.fold, PlayerMetrics.shelfFetchLimit);
        if (all.length === 0 && (own === null && ownExpected || releasesWaiting))
            feedWaiting = true;
        else
            arrive(all);
    }

    // the app's New from followed artists takes in what an online service lists for the followed artists
    readonly property string releaseLibrary: ownId === "newReleases" ? OnlineCatalogService.homeShelfLibrary("") : ""
    property var serviceReleases: []
    property bool releasesWaiting: false
    readonly property int releaseAccount: OnlineCatalogService.accountRevision(releaseLibrary)
    // during a refresh both halves are waited for, so the shelf changes once
    property bool releasesAsked: false
    readonly property bool releasesHeld: releaseLibrary !== "" && (releasesAsked || RecommendationService.redrawing)
    onReleasesHeldChanged: if (!releasesHeld)
        loadOwn()
    onReleaseLibraryChanged: loadReleases()
    onReleaseAccountChanged: loadReleases()

    function loadReleases() {
        const library = releaseLibrary;
        serviceReleases = [];
        releasesWaiting = false;
        if (library === "")
            return loadOwn();
        const known = OnlineCatalogService.knownHomeShelf(library, "new-from-artists");
        const have = OnlineCatalogService.knownOwned(library);
        if (known && have)
            serviceReleases = composeReleases(known, OnlineCatalogService.knownHomeShelf(library, "new-releases"), have, library);
        else
            releasesWaiting = !SettingsData.shelfKnownEmpty(library, "new-from-artists");
        loadOwn();
        fetchReleases(library, entries => {
            if (!root)
                return;
            root.releasesWaiting = false;
            root.serviceReleases = entries ?? root.serviceReleases;
            root.loadOwn();
        });
    }

    // done(entries) with what New from followed artists shows of this library, null when it couldn't be read. anew: the
    // seed of a refresh, which asks the service again
    function fetchReleases(library, done, anew) {
        OnlineCatalogService.homeShelf(library, "new-from-artists", answer => {
            if (!answer || answer.error !== undefined)
                return done(null);
            OnlineCatalogService.homeShelf(library, "new-releases", explore => OnlineCatalogService.owned(library, owned => {
                    if (!root)
                        return done([]);
                    if (anew)
                        OnlineCatalogService.drew(library, "new-from-artists", anew);
                    const entries = root.composeReleases(answer, explore, owned, library);
                    SettingsData.setShelfEmpty(library, "new-from-artists", entries.length === 0);
                    done(entries);
                }), false, anew);
        }, false, anew);
    }

    // asks the services again for what this shelf shows; the tiles stay until they answer
    function refresh(seed) {
        if (serviceLibrary !== "")
            refreshService(serviceLibrary, seed);
        else if (exploreLibrary !== "")
            refreshExplore(exploreLibrary, seed);
        else if (feedCapable)
            refreshFeed(source.id, seed);
        else if (releaseLibrary !== "")
            refreshReleases(releaseLibrary, seed);
    }

    function refreshService(library, seed) {
        const wanted = shelf.options.shelf ?? "";
        const done = RefreshService.hold();
        const shown = entries => {
            done(entries !== null);
            if (entries !== null && root?.serviceLibrary === library)
                root.arrive(entries);
        };
        if (wanted === "new-from-artists")
            return fetchReleases(library, shown, seed);
        OnlineCatalogService.homeShelf(library, wanted, answer => {
            if (!answer || answer.error !== undefined)
                return shown(null);
            if (!root)
                return done(true);
            const entries = root.entriesOf(answer);
            SettingsData.setShelfEmpty(library, wanted, entries.length === 0);
            OnlineCatalogService.drew(library, wanted, seed);
            shown(OnlineCatalogService.drawn(library, wanted, entries));
        }, false, seed);
    }

    function refreshExplore(library, seed) {
        const wanted = shelf.options.shelf ?? "";
        const done = RefreshService.hold();
        OnlineCatalogService.explore(library, page => {
            done(page.error === undefined);
            if (page.error !== undefined || root?.exploreLibrary !== library)
                return;
            OnlineCatalogService.drew(library, wanted, seed);
            root.arriveExplore(library, wanted, page);
        }, "refresh:" + shelf.id, seed);
    }

    function refreshFeed(library, seed) {
        const wanted = feed;
        const done = RefreshService.hold();
        OnlineCatalogService.recommendations(library, shelves => {
            done(shelves.error === undefined);
            if (shelves.error !== undefined || root?.source.id !== library || root.feed !== wanted)
                return;
            OnlineCatalogService.drew(library, "feed:" + wanted, seed);
            root.arriveFeed(library, wanted, shelves);
        }, seed);
    }

    // the app's own shelf is drawn by the daemon; this asks for the service's releases that join it
    function refreshReleases(library, seed) {
        const done = RefreshService.hold();
        releasesAsked = true;
        fetchReleases(library, entries => {
            done(entries !== null);
            if (!root)
                return;
            if (entries !== null && root.releaseLibrary === library) {
                root.serviceReleases = entries;
                root.releasesWaiting = false;
            }
            root.releasesAsked = false;
        }, seed);
    }

    Connections {
        target: RefreshService

        function onStarted(library, seed) {
            if (library === root.page)
                root.refresh(seed);
        }
    }

    NumberAnimation {
        id: revealIn
        target: root
        property: "reveal"
        from: 0
        to: 1
        duration: Theme.expressiveDurations.normal
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
    }

    readonly property string layout: shelf.options.layout ?? "carousel"
    readonly property string size: shelf.options.size ?? "m"
    readonly property real tileWidth: size === "s" ? PlayerMetrics.tileSizeS : size === "l" ? PlayerMetrics.tileSizeL : PlayerMetrics.shelfArtSize
    // the app's own suggestions say why they are here; one item with more to say than the title keeps the line for
    // all, and until they arrive the mixed shelves hold it
    readonly property bool explained: suggested && (items.length > 0 ? items.some(i => Phrases.suggestionReason(i.suggestion) !== "") : ownId === "weekly")
    readonly property real reasonHeight: explained ? PlayerMetrics.tileReasonHeight : 0
    readonly property real captionHeight: (size === "l" ? PlayerMetrics.gridCaptionHeightL : PlayerMetrics.gridCaptionHeight) + reasonHeight
    // a ranked list is numbered, so it holds its rows whatever the size
    readonly property bool ranked: layout === "ranked"
    // the play count is a cell of the row, as wide as the widest count shown
    readonly property string widestCount: {
        let widest = "";
        for (let i = 0; i < listCount; i++) {
            const text = service ? Phrases.compactPlays(items[i]?.plays ?? 0) : Phrases.plays(items[i]?.playCount ?? 0);
            if (text.length > widest.length)
                widest = text;
        }
        // the widest digit in every place, so "10 plays" never measures narrower than "12 plays"
        return widest.replace(/[0-9]/g, "0");
    }
    readonly property StyledText countProbe: StyledText {
        visible: false
        text: root.widestCount
        font.pixelSize: Theme.fontSizeMedium
    }
    readonly property var rankedCells: [
        {
            // a service's chart ranks by the service's own count, which is unknown (and shows nothing) for some songs
            "line": service ? "plays" : "playCount",
            "width": Math.ceil(countProbe.implicitWidth),
            "alignEnd": true
        }
    ]
    readonly property bool listed: layout === "list" || ranked
    readonly property int sizeRows: size === "s" ? 3 : size === "l" ? 10 : 5
    readonly property int wholeRows: whole ? Math.ceil(Math.min(items.length, PlayerMetrics.shelfFetchLimit) / listColumns) : 0
    readonly property int listLimit: ranked ? PlayerMetrics.rankedRows : Math.max(sizeRows, wholeRows)
    // "auto" fits as many columns of at least listColumnMinWidth as the width allows; the size stays rows per column
    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property CountWidth carouselWidth: CountWidth {
        item: carouselList
    }
    readonly property int fittingColumns: Math.max(1, Math.floor((countWidth.width + Theme.spacingS) / (PlayerMetrics.listColumnMinWidth + Theme.spacingS)))
    readonly property int listColumns: ranked ? Math.min(PlayerMetrics.rankedColumns, fittingColumns) : shelf.options.columns === "auto" ? fittingColumns : 1
    // counts, not sliced arrays; the tiles read them through a RowModel, so one under a resting pointer keeps its buttons
    readonly property int listCount: listed ? Math.min(items.length, listLimit * listColumns) : 0
    // a lead tile as tall as the two rows of small tiles beside it; a shelf too narrow for both gives the lead less
    readonly property real smallTileWidth: PlayerMetrics.tileSizeS + PlayerMetrics.tileInset * 2
    readonly property real smallColumnHeight: (smallTileWidth + PlayerMetrics.gridCaptionHeight + reasonHeight) * 2 + Theme.spacingXS
    readonly property real leadFullWidth: smallColumnHeight - PlayerMetrics.gridCaptionHeightL - reasonHeight
    readonly property real leadWidth: Math.max(smallTileWidth, Math.min(leadFullWidth, leadList.width - smallTileWidth - Theme.spacingXS))
    readonly property string leadSize: leadWidth - PlayerMetrics.tileInset * 2 >= PlayerMetrics.shelfArtSize ? "l" : "m"
    readonly property CountWidth leadCountWidth: CountWidth {
        item: leadList
    }
    readonly property int leadLimit: whole ? PlayerMetrics.shelfFetchLimit : Math.max(PlayerMetrics.shelfLimit + 1, 1 + 2 * Math.ceil((leadCountWidth.width - leadFullWidth) / (smallTileWidth + Theme.spacingXS)))
    // the lead tile and its columns of two; one item is the lead alone
    readonly property int leadColumns: leadCount === 0 ? 0 : 1 + Math.ceil((leadCount - 1) / 2)
    // the last column is full: an item that would stand alone in it is left to the full page
    readonly property int leadCount: {
        const n = Math.min(items.length, leadLimit);
        return n > 2 && n % 2 === 0 && seeAll !== null ? n - 1 : n;
    }
    // a carousel and a lead shelf hold enough tiles to fill their width; grid and list shuffle the shelfLimit they always did
    readonly property int shownLimit: whole ? PlayerMetrics.shelfFetchLimit : layout === "carousel" ? Math.max(PlayerMetrics.shelfLimit, Math.ceil(carouselWidth.width / (tileWidth + PlayerMetrics.tileInset * 2 + Theme.spacingXS))) : layout === "lead" ? leadLimit : PlayerMetrics.shelfLimit
    readonly property int carouselCount: Math.min(items.length, shownLimit)
    readonly property int gridRows: size === "s" ? 1 : size === "l" ? 3 : 2
    // the type of the library's full list (route libraryList/<library>/<type>) this shelf's title opens
    readonly property string libraryList: {
        if (library === "")
            return "";
        switch (source.type) {
        case "library":
            return "albums";
        case "artists":
        case "tracks":
        case "playlists":
            return source.type;
        case "favoriteTracks":
            return "favorites";
        }
        return "";
    }
    readonly property var seeAll: {
        if (libraryList !== "")
            return ["libraryList", library + "/" + libraryList];
        switch (source.type) {
        case "favoriteTracks":
        case "favoriteAlbums":
            return ["favorites", ""];
        case "recentTracks":
            return ["history", ""];
        case "mostPlayed":
            return ["mostPlayed", ""];
        case "playlists":
            return UiConfig.playlistsRoute() === "collection" ? ["collection", "", "playlists"] : ["playlists", ""];
        case "recommendation":
            // a shelf that shows all it holds has nothing more to open
            return opens ?? (whole || !feedCapable || feed === "" ? null : ["serviceShelf", source.id + "/feed:" + feed]);
        case "suggested":
            if (own?.first)
                return ["serviceShelf", "suggested:" + ownId];
            return releaseLibrary !== "" ? ["serviceShelf", releaseLibrary + "/new-from-artists"] : null;
        case "serviceShelf":
            if (exploreLibrary !== "")
                return ["explore", exploreLibrary];
            if (serviceLibrary === "")
                return null;
            // these two come from Explore, which has no shelf page of its own
            return ["new-releases", "trending"].indexOf(shelf.options.shelf) >= 0 ? ["explore", serviceLibrary] : ["serviceShelf", serviceLibrary + "/" + (shelf.options.shelf ?? "")];
        case "recentlyAdded":
            return ["albums", "recent"];
        case "subscriptions":
            return ["artists", "subscribed"];
        case "playlist":
        case "library":
        case "view":
            return [source.type, source.id];
        }
        return ["albums", ""];
    }

    readonly property string shelfId: Catalog.shelfId(shelf)
    // a service's own shelves and feeds; a feed's title says whether it is one, so it waits for that
    readonly property string feedTitle: recommended ? OnlineCatalogService.recommendationTitle(source.id, feed) : ""
    readonly property bool suggests: service || suggested || feedTitle !== "" && !Catalog.ownHistoryFeed(feed, feedTitle)
    // what a play from this shelf is, and that it came from here
    readonly property var playContext: Object.assign({
        "shelf": shelfId
    }, sourceContext)
    readonly property var sourceContext: {
        switch (source.type) {
        case "favoriteTracks":
            return {
                "type": "favorites"
            };
        case "playlist":
        case "library":
        case "view":
            return {
                "type": source.type,
                "id": source.id
            };
        case "recentTracks":
            return {
                "type": "history"
            };
        case "tracks":
            return {
                "type": "library",
                "id": library
            };
        }
        return {
            "type": "tracks"
        };
    }
    readonly property bool shuffleable: dated || (mixed ? kind === "track" : source.type !== "continue" && (kind === "track" || kind === "album"))

    function play(index) {
        SuggestionService.act("played", shelfId, kindAt(index), items[index]);
        if (recommended && kindAt(index) === "track" && OnlineCatalogService.radioCapable(items[index].library)) {
            PlayerService.playRadio(items[index], shelfId);
            return;
        }
        if (mixed) {
            const tracks = items.filter((_, i) => kindAt(i) === "track");
            SuggestionService.queued(shelfId, tracks);
            PlayerService.playTracks(PlayerService.refsOf(tracks), tracks.indexOf(items[index]), playContext);
            return;
        }
        if (kind === "track" && savedView && UiConfig.savedViewOptions(savedView).click === "one")
            PlayerService.playTracks(PlayerService.refsOf([items[index]]), 0, playContext);
        else {
            if (kind === "track")
                SuggestionService.queued(shelfId, items);
            PlayerService.playTracks(PlayerService.refsOf(items), index, playContext);
        }
    }

    // An album shelf shuffles the tracks of the albums it shows (up to shownLimit), one
    // browse.album per album not loaded yet
    function shuffleAll() {
        // favorites, playlists and a library page's tracks shuffle in the daemon over all they hold; rankings and a
        // library's favorites shuffle what they show
        if (kind === "track") {
            const whole = library !== "" ? source.type === "tracks" : source.type === "favoriteTracks" || source.type === "playlist";
            PlayerService.shuffleTracks(items, playContext, !whole);
            return;
        }
        // an album shelf shuffles the order of its albums; each one plays in track order
        const context = Object.assign({}, playContext, {
            "albums": true
        });
        if (source.type === "library" && CatalogService.hasCapability(source.id, "randomTracks")) {
            PlayerService.shuffleTracks([], context, false);
            return;
        }
        const shown = items.slice(0, shownLimit);
        let left = shown.length;
        let all = [];
        const add = list => {
            all = all.concat(list);
            if (--left > 0)
                return;
            // a new song of an older album is listed by itself and in the album
            const seen = {};
            PlayerService.shuffleTracks(all.filter(t => !seen[CatalogService.key(t)] && (seen[CatalogService.key(t)] = true)), context, true);
        };
        // Recently added has songs between its albums, and albums known only from a playlist
        shown.forEach((item, i) => {
            if (kindAt(i) === "track")
                add([item]);
            else if (CatalogService.album(item.id))
                CatalogService.withAlbumTracks(item.id, add);
            else
                OnlineCatalogService.itemTracks("album", item, add, () => add([]));
        });
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingS
    readonly property bool hasContent: source.type === "continue" || items.length > 0 || waiting
    readonly property bool outlined: editing && !hasContent
    visible: hasContent || editing

    readonly property SeenArea _seen: SeenArea {
        area: root
        shelfId: root.suggests ? root.shelfId : ""
        entries: root.items
        view: !root.suggests ? null : carouselList.used ? carouselList : leadList.used ? leadList : null
    }

    // the header and tiles bleed into the page padding so their labels and art line up with the page title
    ShelfHeader {
        title: root.source.type === "continue" && PlayerService.neverPlayed ? I18n.tr("Start playing", "setup welcome page button") : root.title
        seeAll: root.source.type === "continue" ? null : root.seeAll
        shuffleShown: root.shuffleable && root.items.length > (root.kind === "album" ? 0 : 1)
        // the button comes with the answer on some shelves, so an online shelf keeps its room from the start
        reserveShuffle: root.mixed
        carousel: root.waiting ? null : carouselList.used ? carouselList : leadList.used ? leadList : null
        tileStep: leadList.used ? root.smallTileWidth + leadList.spacing : root.tileWidth + PlayerMetrics.tileInset * 2 + carouselList.spacing
        onShuffleRequested: root.shuffleAll()
    }

    Loader {
        width: parent.width
        active: root.outlined
        visible: active

        sourceComponent: ShelfOutline {
            layout: root.listed ? "rows" : "tiles"
            hint: root.recommended && root.feedFailed ? I18n.tr("Couldn't load %1", "toast when a library's albums or tracks can't be loaded, %1 is the library").arg(root.title) : UiConfig.shelfEmptyHint(root.shelf, root.recommended && (root.feedLoaded || SettingsData.shelfKnownEmpty(root.source.id, "feed:" + root.feed)))
            tileWidth: root.layout === "lead" ? root.leadFullWidth : root.tileWidth
            captionHeight: root.captionHeight
        }
    }

    // only where it shows: each card stages the first queue, so one per shelf would draw that many shuffles
    Loader {
        width: parent.width
        active: root.source.type === "continue"
        visible: active

        sourceComponent: ContinueCard {
            library: root.library
        }
    }

    DHorizontalList {
        id: carouselList
        x: -PlayerMetrics.tileInset
        width: parent.width + PlayerMetrics.tileInset * 2
        // not `visible`, which follows Home: hidden, it keeps its tiles for the way back
        readonly property bool used: root.layout === "carousel" && root.source.type !== "continue" && !root.outlined
        visible: used
        height: used ? root.tileWidth + PlayerMetrics.tileInset * 2 + root.captionHeight : 0
        spacing: Theme.spacingXS
        model: RowModel {
            rows: carouselList.used ? root.carouselCount : 0
        }
        opacity: root.reveal
        header: root.waiting ? carouselWait : null

        // ends the row where the user is looking
        footer: SeeAllTile {
            visible: root.seeAll !== null && !root.waiting
            width: visible ? root.tileWidth + PlayerMetrics.tileInset * 2 : 0
            height: carouselList.height
            target: root.seeAll
            captionHeight: root.captionHeight
        }

        delegate: MediaTile {
            required property int index
            width: root.tileWidth + PlayerMetrics.tileInset * 2
            tileSize: root.size
            kind: root.kindAt(index)
            item: root.items[index] ?? ({})
            lines: root.linesAt(index)
            shelfId: root.shelfId
            explained: root.explained
            onActivated: root.play(index)
        }
    }

    DHorizontalList {
        id: leadList
        x: -PlayerMetrics.tileInset
        width: parent.width + PlayerMetrics.tileInset * 2
        readonly property bool used: root.layout === "lead" && root.source.type !== "continue" && !root.outlined
        visible: used
        height: used ? root.smallColumnHeight : 0
        spacing: Theme.spacingXS
        model: RowModel {
            rows: leadList.used ? root.leadColumns : 0
        }
        // each delegate holds tiles of its own, so there is nothing for a pool to hand on
        reuseItems: false
        opacity: root.reveal
        header: root.waiting ? leadWait : null

        footer: SeeAllTile {
            visible: root.seeAll !== null && !root.waiting
            width: visible ? root.smallTileWidth : 0
            height: leadList.height
            target: root.seeAll
        }

        // column 0 is the lead tile (item 0); column n holds items 2n-1 above 2n
        delegate: Item {
            id: cell
            required property int index
            readonly property bool lead: index === 0
            readonly property int upper: lead ? 0 : index * 2 - 1
            readonly property int lower: index * 2
            width: lead ? root.leadWidth : root.smallTileWidth
            height: leadList.height

            MediaTile {
                width: cell.width
                tileSize: cell.lead ? root.leadSize : "s"
                kind: root.kindAt(cell.upper)
                item: root.items[cell.upper] ?? ({})
                lines: root.linesAt(cell.upper)
                shelfId: root.shelfId
                explained: root.explained
                onActivated: root.play(cell.upper)
            }

            Loader {
                y: root.smallTileWidth + PlayerMetrics.gridCaptionHeight + root.reasonHeight + Theme.spacingXS
                width: cell.width
                active: !cell.lead && cell.lower < root.leadCount

                sourceComponent: MediaTile {
                    tileSize: "s"
                    kind: root.kindAt(cell.lower)
                    item: root.items[cell.lower] ?? ({})
                    lines: root.linesAt(cell.lower)
                    shelfId: root.shelfId
                    explained: root.explained
                    onActivated: root.play(cell.lower)
                }
            }
        }
    }

    Flow {
        id: flow
        x: -PlayerMetrics.tileInset
        width: parent.width + PlayerMetrics.tileInset * 2
        readonly property bool used: root.layout === "grid" && root.source.type !== "continue" && !root.outlined
        visible: used && !root.waiting
        opacity: root.reveal
        readonly property CountWidth countWidth: CountWidth {
            item: flow
        }
        readonly property int columns: Math.max(1, Math.floor(countWidth.width / (root.tileWidth + PlayerMetrics.tileInset * 2)))
        readonly property int wanted: used ? Math.min(root.items.length, root.whole ? PlayerMetrics.shelfFetchLimit : columns * root.gridRows) : 0
        // tiles are only ever added: a narrower width hides the extra ones, so docking a panel rebuilds none
        property int built: 0
        onWantedChanged: built = wanted === 0 ? 0 : Math.max(built, wanted)
        Component.onCompleted: built = wanted

        Repeater {
            model: RowModel {
                rows: Math.min(flow.built, root.items.length)
            }

            MediaTile {
                required property int index
                visible: index < flow.wanted
                width: flow.width / flow.columns
                tileSize: root.size
                kind: root.kindAt(index)
                item: root.items[index] ?? ({})
                lines: root.linesAt(index)
                shelfId: root.shelfId
                explained: root.explained
                onActivated: root.play(index)
            }
        }
    }

    Row {
        id: listRow
        width: parent.width
        visible: root.listed && root.source.type !== "continue" && !root.waiting
        opacity: root.reveal
        spacing: Theme.spacingS

        // each column is its own connected group, filled top to bottom before the next
        readonly property int columnCount: Math.max(1, Math.ceil(root.listCount / root.listLimit))
        readonly property real columnWidth: (width - spacing * (columnCount - 1)) / columnCount

        Repeater {
            model: root.listed ? listRow.columnCount : 0

            Column {
                id: listColumn
                required property int index
                readonly property int offset: Layouts.columnStart(root.listCount, listRow.columnCount, index)
                width: listRow.columnWidth
                spacing: Theme.groupedListGap

                Repeater {
                    id: rows
                    model: Layouts.columnStart(root.listCount, listRow.columnCount, listColumn.index + 1) - listColumn.offset

                    Loader {
                        id: rowLoader
                        required property int index
                        readonly property int itemIndex: listColumn.offset + index
                        readonly property var modelData: root.items[itemIndex] ?? ({})
                        readonly property string rowKind: root.kindAt(itemIndex)
                        width: parent?.width ?? 0
                        sourceComponent: rowKind === "track" ? trackRow : mediaRow

                        Component {
                            id: trackRow
                            TrackRow {
                                track: rowLoader.modelData
                                showArt: true
                                shelfRow: true
                                shelfId: root.shelfId
                                explained: root.explained
                                rank: root.ranked ? rowLoader.itemIndex + 1 : 0
                                columnSpecs: root.ranked ? root.rankedCells : []
                                lines: root.linesAt(rowLoader.itemIndex)
                                firstInGroup: rowLoader.index === 0
                                lastInGroup: rowLoader.index === rows.count - 1
                                onActivated: root.play(rowLoader.itemIndex)
                            }
                        }

                        Component {
                            id: mediaRow
                            MediaRow {
                                shelfId: root.shelfId
                                explained: root.explained
                                kind: rowLoader.rowKind
                                item: rowLoader.modelData
                                lines: root.linesAt(rowLoader.itemIndex)
                                firstInGroup: rowLoader.index === 0
                                lastInGroup: rowLoader.index === rows.count - 1
                            }
                        }
                    }
                }
            }
        }
    }

    // Placeholders for a shelf that waits: the shapes of its tiles or rows at their real sizes, cover and caption lines
    // in a surface color, pulsing together.
    component WaitTile: Item {
        property real artSize: root.tileWidth
        property bool large: false
        readonly property real titleSize: large ? Theme.fontSizeLarge : Theme.fontSizeMedium
        readonly property real infoSize: large ? Theme.fontSizeMedium : Theme.fontSizeSmall
        readonly property real captionY: PlayerMetrics.tileInset * 2 + artSize

        SkeletonBlock {
            x: PlayerMetrics.tileInset
            y: PlayerMetrics.tileInset
            width: parent.artSize
            height: width
            radius: Theme.cornerRadiusL
        }

        SkeletonBlock {
            x: PlayerMetrics.tileInset
            y: parent.captionY + parent.titleSize * 0.2
            width: parent.artSize * 0.75
            height: parent.titleSize
        }

        SkeletonBlock {
            x: PlayerMetrics.tileInset
            y: parent.captionY + parent.titleSize * 1.3 + Theme.spacingXXS + parent.infoSize * 0.2
            width: parent.artSize * 0.5
            height: parent.infoSize
        }
    }

    Component {
        id: carouselWait

        Row {
            spacing: carouselList.spacing

            Repeater {
                model: Math.ceil(carouselList.width / (root.tileWidth + PlayerMetrics.tileInset * 2 + Theme.spacingXS))

                Item {
                    width: root.tileWidth + PlayerMetrics.tileInset * 2
                    height: carouselList.height

                    WaitTile {
                        artSize: root.tileWidth
                    }
                }
            }
        }
    }

    Component {
        id: leadWait

        Row {
            spacing: leadList.spacing

            Item {
                width: root.leadWidth
                height: leadList.height

                WaitTile {
                    artSize: root.leadWidth - PlayerMetrics.tileInset * 2
                    large: true
                }
            }

            Repeater {
                model: Math.ceil(Math.max(0, leadList.width - root.leadWidth) / (root.smallTileWidth + Theme.spacingXS))

                Column {
                    spacing: Theme.spacingXS

                    Repeater {
                        model: 2

                        Item {
                            width: root.smallTileWidth
                            height: root.smallTileWidth + PlayerMetrics.gridCaptionHeight + root.reasonHeight

                            WaitTile {
                                artSize: PlayerMetrics.tileSizeS
                            }
                        }
                    }
                }
            }
        }
    }

    Item {
        id: gridWait
        x: -PlayerMetrics.tileInset
        width: parent.width + PlayerMetrics.tileInset * 2
        visible: root.waiting && root.layout === "grid"
        height: visible ? root.gridRows * (cellWidth + root.captionHeight) : 0
        readonly property real cellWidth: width / flow.columns

        Repeater {
            model: gridWait.visible ? root.gridRows * flow.columns : 0

            WaitTile {
                required property int index
                x: (index % flow.columns) * gridWait.cellWidth
                y: Math.floor(index / flow.columns) * (gridWait.cellWidth + root.captionHeight)
                artSize: gridWait.cellWidth - PlayerMetrics.tileInset * 2
                large: root.size === "l"
            }
        }
    }

    Row {
        id: listWait
        width: parent.width
        visible: root.waiting && root.listed
        spacing: Theme.spacingS

        Repeater {
            model: listWait.visible ? root.listColumns : 0

            Column {
                id: waitColumn
                width: (listWait.width - listWait.spacing * (root.listColumns - 1)) / root.listColumns
                spacing: Theme.groupedListGap

                Repeater {
                    model: root.listLimit

                    Rectangle {
                        id: waitRow
                        readonly property bool twoLines: root.waitRowHeight > PlayerMetrics.listRowHeight
                        readonly property real thumb: height - Theme.spacingS * 2
                        width: waitColumn.width
                        height: root.waitRowHeight
                        radius: Theme.cornerRadiusM
                        color: Theme.hostChipSurface

                        SkeletonBlock {
                            id: waitThumb
                            x: Theme.spacingS
                            y: Theme.spacingS
                            width: waitRow.thumb
                            height: width
                            radius: Theme.cornerRadiusS
                            color: Theme.chipSurfaceNested
                        }

                        SkeletonBlock {
                            x: waitThumb.x + waitThumb.width + Theme.spacingM
                            y: waitRow.twoLines ? waitRow.height / 2 - Theme.fontSizeMedium - Theme.spacingXXS : (waitRow.height - Theme.fontSizeMedium) / 2
                            width: (waitRow.width - x) * 0.5
                            height: Theme.fontSizeMedium
                            color: Theme.chipSurfaceNested
                        }

                        SkeletonBlock {
                            visible: waitRow.twoLines
                            x: waitThumb.x + waitThumb.width + Theme.spacingM
                            y: waitRow.height / 2 + Theme.spacingXXS
                            width: (waitRow.width - x) * 0.3
                            height: Theme.fontSizeSmall
                            color: Theme.chipSurfaceNested
                        }
                    }
                }
            }
        }
    }
}
