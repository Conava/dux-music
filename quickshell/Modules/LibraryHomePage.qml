pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Services/Catalog.js" as Catalog

// A library's own page: its sections as shelves, each title opening that list in full. The pen button shows or hides
// them. A library that has Explore and Home shelves, or is signed out (YouTube Music), gets a fixed page instead: its
// saved lists in a row of buttons, then what it suggests, as the sections of Catalog.curatedSections.
Item {
    id: root

    // the route this page shows; a kept page is given its own and stays on it while another one shows
    property string page: Router.page
    property string itemId: Router.itemId
    readonly property bool current: page === Router.page && itemId === Router.itemId
    readonly property string libraryId: itemId
    readonly property string name: CatalogService.libraryName(libraryId)
    readonly property bool editing: Router.editing && current && !curated
    readonly property var options: UiConfig.pageOptions("libraryPage", libraryId)
    readonly property var sections: options.sections ?? []
    readonly property var listed: curated ? curatedList : sections.filter(s => !s.hidden)
    readonly property bool discoverOn: OnlineCatalogService.homeShelfLibrary(libraryId) === libraryId
    readonly property bool playlistsOn: CatalogService.hasCapability(libraryId, "playlists")
    readonly property bool feedOn: CatalogService.hasCapability(libraryId, "recommendations")
    readonly property bool exploreOn: CatalogService.hasCapability(libraryId, "explore")
    readonly property var library: PlayerService.libraries.find(l => l.id === libraryId) ?? null
    readonly property bool signedOut: library?.anonymous === true
    // signed out the library has no Home shelves, and the page takes what it shows from Explore
    readonly property bool curated: exploreOn && (discoverOn || signedOut)
    readonly property var sessionKind: OnlineCatalogService.sessionKinds.find(k => k.kind === library?.kind) ?? null
    readonly property var curatedList: Catalog.curatedSections(root.signedOut).map(type => ({
                "type": type
            }))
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
    // the library's Explore overview, which its Moods and genres chips show
    property var overview: null
    readonly property var shownRows: listed.filter(s => available(s.type))

    function available(type) {
        switch (type) {
        case "playlists":
            return playlistsOn;
        case "feed":
            return feedOn;
        }
        return true;
    }

    // a curated section's service shelf, in the style it has on Home
    function curatedShelf(type) {
        const layouts = {
            "new-releases": "lead",
            "trending": "ranked"
        };
        return {
            "type": "serviceShelf",
            "options": {
                "source": libraryId,
                "shelf": type,
                "layout": layouts[type] ?? "carousel",
                "size": "m"
            }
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

    // by the section's own type: a section of the other kind of page may still be on its way out
    function shelfOf(type) {
        if (curatedList.some(c => c.type === type))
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

    function loadExplore() {
        askedAccount = account;
        askedLibrary = libraryId;
        if (!exploreOn) {
            overview = null;
            return;
        }
        const asked = libraryId;
        OnlineCatalogService.explore(asked, reply => {
            if (asked === root?.libraryId && root.exploreOn)
                root.overview = reply.error === undefined ? reply : null;
        }, "library");
    }

    function opened() {
        if (!current)
            return;
        CatalogService.openedLibrary(libraryId);
        loadExplore();
    }

    onCurrentChanged: opened()
    onExploreOnChanged: loadExplore()
    // another account's Explore replaces the old one's; -1 until the first ask
    readonly property int account: OnlineCatalogService.accountRevision(libraryId)
    property int askedAccount: -1
    property string askedLibrary: ""
    onAccountChanged: {
        if (askedLibrary === libraryId && askedAccount >= 0 && askedAccount !== account)
            loadExplore();
    }
    Component.onCompleted: opened()

    PageHeader {
        id: header
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: root.name
        subtitle: root.curated ? "" : Phrases.libraryCounts(root.libraryId)
        editable: !root.curated
        onEditRequested: Router.editing = true

        DRefreshButton {
            objectName: "refreshButton"
            anchors.verticalCenter: parent.verticalCenter
            visible: root.curated
            buttonSize: Theme.buttonHeightS
            iconSize: Theme.iconSize
            busy: RefreshService.busy(root.libraryId)
            tooltipText: I18n.tr("Refresh", "tooltip of the button that loads new suggestions")
            onClicked: RefreshService.start(root.libraryId)
        }
    }

    DFlickable {
        id: flick
        readonly property PageScroll _scroll: PageScroll {
            view: flick
        }
        readonly property SeenArea _seen: SeenArea {
            view: flick
        }
        anchors.top: header.bottom
        anchors.topMargin: PlayerMetrics.shelfSpacing
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        contentHeight: column.height + PlayerMetrics.pagePadding + Router.pageEndInset
        contentWidth: width
        clip: true

        Column {
            id: column
            x: PlayerMetrics.pagePadding
            width: flick.width - PlayerMetrics.pagePadding * 2
            spacing: PlayerMetrics.shelfSpacing

            // availability only toggles a delegate: the libraries change with every scan step
            Repeater {
                model: root.listed

                Loader {
                    id: sectionLoader
                    required property var modelData
                    // the section, whichever component shows it; each says whether it has anything to show
                    readonly property var section: item
                    width: parent?.width ?? 0
                    active: root.available(modelData.type)
                    visible: active && (section?.hasContent ?? false)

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
                        return shelfSection;
                    }

                    Component {
                        id: shelfSection

                        Shelf {
                            shelf: root.shelfOf(sectionLoader.modelData.type)
                            title: root.curatedList.some(c => c.type === sectionLoader.modelData.type) ? root.curatedTitle(sectionLoader.modelData.type) : UiConfig.sectionLabel(sectionLoader.modelData.type)
                            library: root.libraryId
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
                            heading: I18n.tr("Sign in to %1", "library page card that offers to sign in to an online library, %1 is the service").arg(root.name)
                            blurb: I18n.tr("Adds your library and mixes.", "library page card that offers to sign in to an online library")
                        }
                    }

                    Component {
                        id: feedShelves

                        FeedShelves {
                            library: root.libraryId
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

            EmptyState {
                width: parent.width
                visible: CatalogService.librariesLoaded && root.shownRows.length === 0
                iconName: "dashboard_customize"
                title: I18n.tr("%1 is empty", "library page without sections, %1 is the library").arg(root.name)
            }
        }
    }

    PageEditor {
        shown: root.editing
        kind: "libraryPage"
        itemId: root.libraryId
        sectionsKind: "libraryPage"
        sectionsItemId: root.libraryId
        sectionsTitle: I18n.tr("Sections", "page options: the sections of a library page that can be shown")
        sectionsAvailable: type => root.available(type)
        linesEditable: false
    }
}
