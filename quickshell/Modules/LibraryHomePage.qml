pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// A library's own page: its sections as shelves, each title opening that list in full. The pen button shows or hides them.
Item {
    id: root

    // the route this page shows; a kept page is given its own and stays on it while another one shows
    property string page: Router.page
    property string itemId: Router.itemId
    readonly property bool current: page === Router.page && itemId === Router.itemId
    readonly property string libraryId: itemId
    readonly property string name: CatalogService.libraryName(libraryId)
    readonly property bool editing: Router.editing && current
    readonly property var options: UiConfig.pageOptions("libraryPage", libraryId)
    readonly property var sections: options.sections ?? []
    readonly property var listed: sections.filter(s => !s.hidden)
    readonly property bool discoverOn: OnlineCatalogService.homeShelfLibrary(libraryId) === libraryId
    readonly property bool playlistsOn: CatalogService.hasCapability(libraryId, "playlists")
    readonly property bool exploreOn: CatalogService.hasCapability(libraryId, "explore")
    // the library's Explore overview, which its Explore and Moods and genres sections show
    property var overview: null
    readonly property var shownRows: listed.filter(s => available(s.type))

    // Discover needs the library's Home shelves, Playlists its server playlists, the two Explore sections its Explore
    function available(type) {
        switch (type) {
        case "discover":
            return discoverOn;
        case "explore":
        case "moods":
            return exploreOn;
        case "playlists":
            return playlistsOn;
        }
        return true;
    }

    function shelfOf(type) {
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
        case "discover":
            return {
                "type": "serviceShelf",
                "options": Object.assign(options, {
                    "shelf": "discover"
                })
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
            if (asked === root.libraryId && root.exploreOn)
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
        subtitle: Phrases.libraryCounts(root.libraryId)
        editable: true
        onEditRequested: Router.editing = true
    }

    DFlickable {
        id: flick
        readonly property PageScroll _scroll: PageScroll {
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
                        case "explore":
                            return exploreTiles;
                        case "moods":
                            return exploreTags;
                        }
                        return shelfSection;
                    }

                    Component {
                        id: shelfSection

                        Shelf {
                            shelf: root.shelfOf(sectionLoader.modelData.type)
                            title: UiConfig.sectionLabel(sectionLoader.modelData.type)
                            library: root.libraryId
                        }
                    }

                    Component {
                        id: exploreTiles

                        ExploreTiles {
                            libraryId: root.libraryId
                            overview: root.overview
                        }
                    }

                    Component {
                        id: exploreTags

                        ExploreTags {
                            libraryId: root.libraryId
                            overview: root.overview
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
