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
    readonly property var shownRows: listed.filter(s => available(s.type))

    // Discover needs the library's Home shelves and Playlists its server playlists
    function available(type) {
        switch (type) {
        case "discover":
            return discoverOn;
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

    onCurrentChanged: {
        if (current)
            CatalogService.openedLibrary(libraryId);
    }
    Component.onCompleted: {
        if (current)
            CatalogService.openedLibrary(libraryId);
    }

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
                    readonly property Shelf shelfItem: item as Shelf
                    width: parent?.width ?? 0
                    active: root.available(modelData.type)
                    visible: active && (shelfItem?.hasContent ?? false)

                    sourceComponent: Shelf {
                        shelf: root.shelfOf(sectionLoader.modelData.type)
                        title: UiConfig.sectionLabel(sectionLoader.modelData.type)
                        library: root.libraryId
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
