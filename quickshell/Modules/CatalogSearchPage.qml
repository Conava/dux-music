pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// An online library's search for one type, page after page as the view nears its end. The route is
// catalogSearch/<library>/<type>; the chips change the type in place.
Item {
    id: root

    readonly property var types: ["tracks", "albums", "artists", "playlists"]
    // "<library>/<type>"; held while the window moves on to another page, so this one asks nothing for that route
    property string routeItem: ""
    Binding on routeItem {
        when: Router.page === "catalogSearch" && !Router.switching
        value: Router.itemId
        restoreMode: Binding.RestoreNone
    }
    readonly property int slash: routeItem.lastIndexOf("/")
    readonly property string libraryId: slash >= 0 ? routeItem.slice(0, slash) : routeItem
    readonly property string routeType: slash >= 0 ? routeItem.slice(slash + 1) : ""
    property string chosenType: ""
    readonly property string type: chosenType !== "" ? chosenType : types.indexOf(routeType) >= 0 ? routeType : types[0]
    readonly property string libraryName: CatalogService.libraryName(libraryId)

    readonly property string query: PlayerService.searchQuery.trim()
    readonly property bool active: libraryId !== "" && query.length >= PlayerMetrics.searchMinLength

    property var items: []
    // the next page's cursor; "" once the last page came
    property string cursor: ""
    property bool loading: false
    property bool failed: false
    // the first page came
    property bool answered: false
    // pages after the first rise into place; a new list lands at once
    property bool appending: false
    // an answer for an older query or type is dropped
    property int _ticket: 0
    property bool _ready: false
    // the account changed or the AI filter was switched: the list is asked for again
    readonly property int revision: OnlineCatalogService.accountRevision(libraryId)
    onRevisionChanged: {
        if (_ready)
            restart();
    }

    readonly property Flickable view: content.item as Flickable
    // within a screen of the end
    readonly property bool nearEnd: view !== null && view.contentY + view.height * 2 >= view.originY + view.contentHeight
    readonly property var trackOptions: UiConfig.pageOptions("search", "")

    onNearEndChanged: more()
    // the same page opened for another type or library starts at the route's type
    onRouteItemChanged: chosenType = ""
    onTypeChanged: clearAndSchedule()
    onLibraryIdChanged: clearAndSchedule()
    onQueryChanged: {
        if (_ready)
            queryTimer.restart();
    }
    Component.onCompleted: {
        _ready = true;
        restart();
    }

    // the view for the new type must not build one frame with the old type's items
    function clearAndSchedule() {
        _ticket++;
        items = [];
        answered = false;
        if (_ready)
            Qt.callLater(restart);
    }

    function restart() {
        queryTimer.stop();
        _ticket++;
        items = [];
        cursor = "";
        failed = false;
        answered = false;
        appending = false;
        loading = false;
        if (view)
            view.contentY = view.originY;
        if (active)
            fetch();
    }

    readonly property bool off: SettingsService.settings.onlineSearch === false
    onOffChanged: restart()

    function fetch() {
        const ticket = _ticket;
        loading = true;
        failed = false;
        OnlineCatalogService.searchPage(libraryId, query, type, cursor, reply => {
            if (ticket !== root?._ticket)
                return;
            root.loading = false;
            if (reply.error !== undefined) {
                root.failed = !root.off;
                return;
            }
            root.appending = root.items.length > 0;
            root.items = root.items.concat(reply.items);
            root.cursor = reply.cursor;
            root.answered = true;
            // a short page leaves the view near its end
            Qt.callLater(root.more);
        });
    }

    function more() {
        if (active && answered && nearEnd && cursor !== "" && !loading && !failed)
            fetch();
    }

    Timer {
        id: queryTimer
        interval: PlayerMetrics.catalogSearchDelay
        onTriggered: root.restart()
    }

    // under the results: loading, a failure, nothing found, then room for the floating player
    component Status: Column {
        id: status

        width: parent?.width ?? 0
        topPadding: Theme.spacingL
        bottomPadding: PlayerMetrics.pagePadding + Router.pageEndInset

        Item {
            width: status.width
            height: Theme.listItemHeight
            visible: root.loading

            LoadingIndicator {
                anchors.centerIn: parent
                size: Theme.iconSizeLarge
            }
        }

        EmptyState {
            width: status.width
            visible: root.failed
            iconName: "cloud_off"
            text: I18n.tr("Couldn't search %1", "toast when searching a library fails, %1 is the library").arg(root.libraryName)
            actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
            actionIcon: "refresh"
            onActionClicked: root.fetch()
        }

        // reached through Back or a link after online search was turned off
        EmptyState {
            width: status.width
            visible: root.off
            iconName: "search_off"
            text: I18n.tr("Turn on YouTube Music in search first.", "why the online search page is empty")
            actionText: I18n.tr("Settings", "navigation rail entry")
            actionIcon: "settings"
            onActionClicked: Router.openSettings("online")
        }

        EmptyState {
            width: status.width
            visible: !root.off && root.answered && !root.loading && !root.failed && root.items.length === 0
            iconName: "search_off"
            text: I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(root.query)
        }
    }

    Column {
        id: head
        x: PlayerMetrics.pagePadding
        width: parent.width - PlayerMetrics.pagePadding * 2
        spacing: Theme.spacingS
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        PageHeader {
            title: root.libraryName
            subtitle: root.query !== "" ? I18n.tr("Results for \"%1\"", "search group page subtitle, %1 is the query").arg(PlayerService.searchQuery.trim()) : ""
            searchPlaceholder: Router.headerSearchField ? "" : I18n.tr("Search albums, artists and tracks", "search field placeholder")
            searchText: PlayerService.searchQuery
            onSearchEdited: text => PlayerService.search(text)
        }

        DButtonGroup {
            objectName: "catalogSearchFilter"
            size: "small"
            model: [I18n.tr("Songs", "online catalog search: the songs section and its filter"), UiConfig.typeLabel("albums"), UiConfig.typeLabel("artists"), UiConfig.typeLabel("playlists")]
            currentIndex: root.types.indexOf(root.type)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    root.chosenType = root.types[index];
            }
        }
    }

    Loader {
        id: content
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: head.bottom
        anchors.bottom: parent.bottom
        anchors.topMargin: Theme.spacingL
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        sourceComponent: root.type === "tracks" ? songsComponent : tilesComponent
    }

    Component {
        id: songsComponent

        DListView {
            id: list
            // unset, the view makes the first row current as rows arrive, and that row takes the focus
            currentIndex: -1
            readonly property PageScroll _scroll: PageScroll {
                view: list
            }
            clip: true
            spacing: Theme.groupedListGap
            displaced: DListMotion.Displaced {
                active: root.appending
            }
            add: DListMotion.Add {
                active: root.appending
            }
            model: RowModel {
                rows: root.items.length
            }
            // a footer, not bottomMargin: the view's wheel stops at the content's end and never reaches a margin
            footer: Status {
                width: list.width
            }

            delegate: TrackRow {
                required property int index
                width: list.width
                track: root.items[index] ?? null
                showArt: true
                lines: root.trackOptions.lines
                lineOptions: root.trackOptions.lineOptions ?? ({})
                firstInGroup: index === 0
                lastInGroup: index === root.items.length - 1
                onActivated: PlayerService.playTracks(PlayerService.refsOf(root.items), index, {
                    "type": "search"
                })
            }
        }
    }

    Component {
        id: tilesComponent

        DGridView {
            id: grid
            // unset, the view makes the first tile current as tiles arrive, and that tile takes the focus
            currentIndex: -1
            readonly property PageScroll _scroll: PageScroll {
                view: grid
            }
            readonly property CountWidth countWidth: CountWidth {
                item: grid
            }
            readonly property int columnCount: Math.max(1, Math.floor(countWidth.width / PlayerMetrics.gridCellWidth))
            readonly property string kind: root.type.slice(0, -1)
            readonly property var options: UiConfig.pageOptions(root.type, "")
            clip: true
            layoutDirection: I18n.isRtl ? Qt.RightToLeft : Qt.LeftToRight
            cellWidth: Math.floor(width / columnCount)
            cellHeight: cellWidth + PlayerMetrics.gridCaptionHeight
            displaced: DListMotion.Displaced {
                axes: "x,y"
                active: root.appending
            }
            add: DListMotion.Add {
                active: root.appending
            }
            model: RowModel {
                rows: root.items.length
            }
            footer: Status {
                width: grid.width
            }

            delegate: MediaTile {
                required property int index
                width: grid.cellWidth
                height: grid.cellHeight
                kind: grid.kind
                item: root.items[index] ?? null
                // a search artist carries no counts worth a line
                lines: grid.kind === "artist" ? [] : grid.options.lines
                lineOptions: grid.options.lineOptions ?? ({})
            }
        }
    }
}
