pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import "../Services/Catalog.js" as Catalog

// The sections of an online library's page, and of the Home shelf that holds all of that page: each a shelf, the row
// of saved lists, the start page's shelves, the mood chips or the sign-in card.
Column {
    id: root

    required property string libraryId
    // [{type}] in the order shown
    required property var listed
    // the page whose refresh button the sections follow: a library, "" for Home
    property string page: libraryId
    // the style chosen for Home's shelf {layout, size, columns, entries}; null on a library's page
    property var look: null
    // feeds that show elsewhere
    property var skippedFeeds: []
    // false while a kept page is behind another
    property bool wanted: true
    component SectionLoader: Loader {
        // whether it is shown: the type is available and has something
        // untyped: the section components share hasContent, not a type
        readonly property var section: item
        readonly property bool filled: active && (section?.hasContent ?? false)
    }

    readonly property bool hasContent: {
        let any = false;
        for (let i = 0; i < rows.count; i++)
            any = (rows.itemAt(i) as SectionLoader)?.filled || any;
        return any;
    }

    readonly property bool discoverOn: OnlineCatalogService.homeShelfLibrary(libraryId) === libraryId
    readonly property bool playlistsOn: CatalogService.hasCapability(libraryId, "playlists")
    readonly property bool feedOn: CatalogService.hasCapability(libraryId, "recommendations")
    readonly property bool exploreOn: CatalogService.hasCapability(libraryId, "explore")
    readonly property var library: PlayerService.libraries.find(l => l.id === libraryId) ?? null
    readonly property var sessionKind: OnlineCatalogService.sessionKinds.find(k => k.kind === library?.kind) ?? null
    // the row's buttons: the lists that hold something, each opening its full page
    readonly property var libraryTiles: {
        const filters = {
            "library": libraryId
        };
        const counts = {
            "favorites": PlayerService.favoriteTracks().filter(t => t.library === libraryId).length,
            "albums": PlayerService.query("albums", {
                "sort": "",
                "filters": filters
            }).length,
            "playlists": PlayerService.query("playlists", {
                "sort": ""
            }).filter(p => p.kind === "server" && p.library === libraryId).length,
            "artists": PlayerService.query("artists", {
                "sort": "",
                "filters": filters
            }).length
        };
        const look = {
            "favorites": [UiConfig.pageLabel("favorites"), "favorite"],
            "albums": [UiConfig.typeLabel("albums"), "album"],
            "playlists": [UiConfig.typeLabel("playlists"), "queue_music"],
            "artists": [UiConfig.typeLabel("artists"), "person"]
        };
        return Catalog.libraryTiles(counts).map(kind => ({
                    "kind": kind,
                    "caption": look[kind][0],
                    "icon": look[kind][1],
                    "count": counts[kind],
                    "route": {
                        "page": "libraryList",
                        "itemId": root.libraryId + "/" + kind
                    }
                }));
    }
    // the start page's shelves, for the sections that show one of its rows; null until answered
    property var startPage: null
    readonly property var homeShelves: page === "" ? UiConfig.homeShelves() : []

    // the library's Explore overview, which its Moods and genres chips show
    property var overview: null

    function available(type) {
        switch (type) {
        case "playlists":
            return playlistsOn;
        case "feed":
            return feedOn;
        }
        return true;
    }

    // a curated section's service shelf, in the style it has on Home unless another is chosen
    function curatedShelf(type) {
        const layouts = {
            "new-releases": "lead",
            "trending": "ranked"
        };
        return {
            "type": "serviceShelf",
            "options": Object.assign({
                "source": libraryId,
                "shelf": type
            }, Catalog.sectionLook(look, layouts[type] ?? "carousel"))
        };
    }

    function curatedTitle(type) {
        switch (type) {
        case "mixes":
            return I18n.tr("Mixes for you", "library page shelf of an online library: personal mixes");
        case "new-from-artists":
            return I18n.tr("New from followed artists", "home shelf of an online library: new releases of followed artists");
        case "new-releases":
            return I18n.tr("New releases", "library page shelf of an online library: recently released albums");
        case "trending":
            return I18n.tr("Trending", "library page shelf of an online library: the songs on the rise");
        }
        return I18n.tr("Discover mix", "library page shelf of an online library: a mix of new music");
    }

    // one of the fixed sections rather than one picked for a library's page
    function isCurated(type) {
        return Catalog.curatedSections(false).indexOf(type) >= 0;
    }

    // by the section's own type: a section of the other kind of page may still be on its way out
    function shelfOf(type) {
        if (isCurated(type))
            return curatedShelf(type);
        const options = {
            "source": libraryId,
            "layout": type === "tracks" || type === "favorites" ? "list" : "carousel",
            "size": "m"
        };
        switch (type) {
        case "albums":
            return {
                "type": "library",
                "options": options
            };
        case "favorites":
            return {
                "type": "favoriteTracks",
                "options": options
            };
        }
        return {
            "type": type,
            "options": options
        };
    }

    // "feed" | "section" | "none" as Catalog.sectionSource has it, "" while the start page is on its way
    function sourceOf(type) {
        if (feedOn && startPage === null)
            return "";
        return Catalog.sectionSource(type, startPage ?? [], skippedFeeds, homeShelves);
    }

    // a row of the start page at a section's place, in the section's style and with its full list
    function rowShelf(type) {
        return {
            "type": "recommendation",
            "options": Object.assign({}, curatedShelf(type).options, {
                "feed": Catalog.sectionFeed(type)
            })
        };
    }

    function loadStartPage(seed) {
        if (!feedOn)
            return;
        const asked = libraryId;
        const known = OnlineCatalogService.knownRecommendations(asked);
        if (known && !seed)
            startPage = known;
        OnlineCatalogService.recommendations(asked, shelves => {
            if (asked !== root?.libraryId)
                return;
            if (shelves.error === undefined)
                root.startPage = shelves;
            else if (root.startPage === null)
                root.startPage = [];
        }, seed);
    }

    onFeedOnChanged: loadStartPage()

    Connections {
        target: RefreshService

        function onStarted(library, seed) {
            if (library === root.page)
                root.loadStartPage(seed);
        }
    }

    function loadExplore() {
        askedAccount = account;
        askedLibrary = libraryId;
        if (!exploreOn) {
            overview = null;
            return;
        }
        const asked = libraryId;
        OnlineCatalogService.explore(asked, reply => {
            if (asked !== root?.libraryId || !root.exploreOn)
                return;
            root.overview = reply.error === undefined ? reply : null;
            if (root.overview)
                SettingsData.setShelfEmpty(asked, "moods", root.overview.moods.length + root.overview.genres.length === 0);
        }, "library");
    }

    onWantedChanged: {
        if (!wanted)
            return;
        loadExplore();
        loadStartPage();
    }
    onExploreOnChanged: loadExplore()
    // another account's Explore replaces the old one's; -1 until the first ask
    readonly property int account: OnlineCatalogService.accountRevision(libraryId)
    property int askedAccount: -1
    property string askedLibrary: ""
    onAccountChanged: {
        if (askedLibrary !== libraryId || askedAccount < 0 || askedAccount === account)
            return;
        startPage = null;
        loadExplore();
        loadStartPage();
    }
    Component.onCompleted: {
        if (wanted && askedAccount < 0) {
            loadExplore();
            loadStartPage();
        }
    }

    spacing: PlayerMetrics.shelfSpacing

    // availability only toggles a delegate: the libraries change with every scan step
    Repeater {
        id: rows
        model: root.listed

        // whichever component shows the section says whether it has anything
        SectionLoader {
            id: sectionLoader
            required property var modelData
            width: parent?.width ?? 0
            active: root.available(modelData.type)
            visible: filled

            sourceComponent: {
                switch (modelData.type) {
                case "library":
                    return libraryRow;
                case "signIn":
                    return signInCard;
                case "feed":
                    return feedShelves;
                case "moods":
                    return moodChips;
                }
                if (Catalog.sectionFeed(modelData.type) === "")
                    return shelfSection;
                switch (root.sourceOf(modelData.type)) {
                case "feed":
                    return feedRow;
                case "section":
                    return shelfSection;
                case "none":
                    return null;
                }
                return rowWait;
            }

            Component {
                id: shelfSection

                Shelf {
                    shelf: root.shelfOf(sectionLoader.modelData.type)
                    title: root.isCurated(sectionLoader.modelData.type) ? root.curatedTitle(sectionLoader.modelData.type) : UiConfig.sectionLabel(sectionLoader.modelData.type)
                    library: root.libraryId
                    page: root.page
                    whole: root.look?.entries === "all"
                }
            }

            Component {
                id: feedRow

                Shelf {
                    shelf: root.rowShelf(sectionLoader.modelData.type)
                    title: OnlineCatalogService.recommendationTitle(root.libraryId, shelf.options.feed)
                    library: root.libraryId
                    page: root.page
                    whole: root.look?.entries === "all"
                    opens: sectionLoader.modelData.type === "mixes" ? ["serviceShelf", root.libraryId + "/mixes"] : ["explore", root.libraryId]
                }
            }

            Component {
                id: rowWait

                SkeletonShelf {
                    readonly property bool hasContent: true
                    tileSize: PlayerMetrics.shelfArtSize
                }
            }

            Component {
                id: libraryRow

                LibraryRow {
                    tiles: root.libraryTiles
                    title: I18n.tr("Your library", "library page row of the lists saved in an online library")
                }
            }

            Component {
                id: signInCard

                ServiceSetupCard {
                    sessionKind: root.sessionKind
                    removable: false
                    cardName: "librarySignInCard"
                    heading: I18n.tr("Sign in to %1", "library page card that offers to sign in to an online library, %1 is the service").arg(CatalogService.libraryName(root.libraryId))
                    blurb: I18n.tr("Adds your library and mixes.", "library page card that offers to sign in to an online library")
                }
            }

            Component {
                id: feedShelves

                FeedShelves {
                    library: root.libraryId
                    page: root.page
                    look: root.look
                    skipped: root.skippedFeeds
                }
            }

            Component {
                id: moodChips

                ExploreTags {
                    libraryId: root.libraryId
                    overview: root.overview
                    title: I18n.tr("Moods and genres", "library page shelf: chips of the moods and genres to explore")
                }
            }
        }
    }
}
