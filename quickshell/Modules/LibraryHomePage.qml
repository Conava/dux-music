pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Window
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
    readonly property bool exploreOn: CatalogService.hasCapability(libraryId, "explore")
    readonly property var library: PlayerService.libraries.find(l => l.id === libraryId) ?? null
    readonly property bool signedOut: library?.anonymous === true
    // signed out the library has no Home shelves, and the page takes what it shows from Explore
    readonly property bool curated: exploreOn && (discoverOn || signedOut)
    readonly property var curatedList: Catalog.curatedSections(root.signedOut).map(type => ({
                "type": type
            }))
    readonly property var shownRows: listed.filter(s => content.available(s.type))

    RecommendationWatch {
        libraries: [root.libraryId]
        active: root.current && root.visible && root.Window.visibility !== Window.Minimized && root.Window.visibility !== Window.Hidden
    }

    function opened() {
        if (current)
            CatalogService.openedLibrary(libraryId);
    }

    onCurrentChanged: opened()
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

            LibrarySections {
                id: content
                width: parent.width
                visible: root.shownRows.length > 0
                libraryId: root.libraryId
                listed: root.listed
                wanted: root.current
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
        sectionsAvailable: type => content.available(type)
        linesEditable: false
    }
}
