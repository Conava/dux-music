pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Services/Catalog.js" as Catalog

// Every album or every single of an online artist as a grid. The route's id is "<artist id>/albums" or
// "<artist id>/singles".
Item {
    id: root

    // the window sets it at creation
    property string itemId
    readonly property string route: itemId
    readonly property int typeCut: route.lastIndexOf("/")
    readonly property string artistId: typeCut > 0 ? route.slice(0, typeCut) : ""
    readonly property bool singles: route.slice(typeCut + 1) === "singles"
    readonly property int idCut: artistId.indexOf(":")
    readonly property string libraryId: idCut > 0 ? artistId.slice(0, idCut) : ""
    readonly property string rawId: idCut > 0 ? artistId.slice(idCut + 1) : ""
    property string artistName: ""
    // "newest" or "popular"; runtime only
    property string sort: "newest"
    readonly property var sorts: [
        {
            "id": "newest",
            "text": I18n.tr("Newest first", "sort of an artist's songs or releases")
        },
        {
            "id": "popular",
            "text": I18n.tr("Popular", "sort of an artist's releases")
        }
    ]
    // every release of the artist; a source that doesn't type its releases lists albums only
    property var releases: []
    readonly property var shown: releases.filter(a => (Catalog.coverKind("album", a, false) === "single") === singles)
    property bool loading: false
    property bool failed: false
    // an answer for this artist is in
    property bool loaded: false
    // a new request drops the answer asked for the one before
    property int generation: 0
    readonly property real tileWidth: PlayerMetrics.gridCellWidth

    // also runs once at creation: the ids differ from the default then
    // an account change or the AI filter switched asks again
    readonly property string listKey: artistId + "\n" + sort + "\n" + OnlineCatalogService.accountRevision(libraryId)
    onListKeyChanged: load()
    onArtistIdChanged: {
        releases = [];
        loaded = false;
        loadName();
    }

    // a new sort keeps the tiles until its answer comes
    function load() {
        generation++;
        failed = false;
        loading = libraryId !== "";
        if (!loading)
            return;
        const asked = generation;
        OnlineCatalogService.artistReleases(libraryId, rawId, sort, reply => {
            if (root?.generation !== asked)
                return;
            root.loading = false;
            root.failed = reply.error !== undefined;
            if (root.failed)
                return;
            root.releases = reply;
            root.loaded = true;
        });
    }

    function loadName() {
        artistName = "";
        if (libraryId === "")
            return;
        const id = artistId;
        OnlineCatalogService.artist(libraryId, rawId, reply => {
            if (root?.artistId === id && !reply.error)
                root.artistName = reply.artist?.name ?? "";
        });
    }

    PageHeader {
        id: pageHeader
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: root.singles ? I18n.tr("EPs and singles", "an artist's singles and EPs") : UiConfig.typeLabel("albums")
        subtitle: root.artistName

        ArtistSortButton {
            anchors.verticalCenter: parent.verticalCenter
            sorts: root.sorts
            sort: root.sort
            onPicked: id => root.sort = id
        }
    }

    DGridView {
        id: grid
        anchors.top: pageHeader.bottom
        anchors.topMargin: PlayerMetrics.sectionSpacing
        anchors.bottom: parent.bottom
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        // unset, the view makes the first item current as items arrive, and that item takes the focus
        currentIndex: -1
        readonly property PageScroll _scroll: PageScroll {
            view: grid
        }
        readonly property CountWidth countWidth: CountWidth {
            item: grid
        }
        readonly property int columnCount: Math.max(1, Math.floor(countWidth.width / root.tileWidth))
        clip: true
        cellWidth: Math.floor(width / columnCount)
        cellHeight: cellWidth + PlayerMetrics.gridCaptionHeight
        // a re-sorted list of the same length keeps its tiles
        model: RowModel {
            rows: root.shown.length
        }

        header: Column {
            width: grid.width

            Row {
                visible: root.loading && root.releases.length === 0
                spacing: Theme.spacingM
                topPadding: Theme.spacingL

                LoadingIndicator {
                    anchors.verticalCenter: parent.verticalCenter
                    size: Theme.iconSizeLarge
                }

                StyledText {
                    anchors.verticalCenter: parent.verticalCenter
                    text: I18n.tr("Loading", "something still waiting for data: the play button, a list")
                    font.pixelSize: Theme.fontSizeMedium
                    color: Theme.surfaceVariantText
                }
            }

            EmptyState {
                width: parent.width
                visible: root.failed && !root.loading
                iconName: "cloud_off"
                text: I18n.tr("Couldn't load the releases", "an artist's albums or singles page when the list can't be loaded")
                actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
                actionIcon: "refresh"
                onActionClicked: root.load()
            }

            EmptyState {
                width: parent.width
                visible: root.loaded && !root.failed && root.shown.length === 0
                iconName: "album"
                title: root.singles ? I18n.tr("No EPs or singles", "artist releases page empty state") : I18n.tr("No albums", "browse page empty state")
            }
        }

        // a footer, not bottomMargin: the view's wheel stops at the content's end and never reaches a margin
        footer: Item {
            width: grid.width
            height: Router.pageEndInset
        }

        delegate: MediaTile {
            required property int index
            width: grid.cellWidth
            height: grid.cellHeight
            kind: "album"
            item: root.shown[index] ?? null
            lines: ["year"]
        }
    }
}
