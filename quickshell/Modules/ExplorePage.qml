pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// What an online library offers to browse: charts, new releases, moods and genres. A mood or genre opens its
// shelves in place; Back or Escape returns to the overview. The route's id is "" for the first library that offers
// Explore, "<library>", or "<library>/<mood or genre>" to open that one.
Item {
    id: root

    // the window sets it at creation
    property string itemId: ""
    readonly property int idCut: itemId.indexOf("/")
    readonly property string idLibrary: idCut > 0 ? itemId.slice(0, idCut) : itemId
    readonly property string idTag: idCut > 0 ? itemId.slice(idCut + 1) : ""
    readonly property var libraries: OnlineCatalogService.exploreLibraries
    property string chosen: idLibrary
    // the chosen library while it still offers Explore, else the first that does
    readonly property string libraryId: libraries.some(l => l.id === chosen) ? chosen : libraries[0]?.id ?? ""
    readonly property string libraryName: CatalogService.libraryName(libraryId)

    property var overview: null
    property bool loading: false
    property bool failed: false
    // the mood or genre whose shelves show, {id, name, color}
    property var category: null
    property var shelves: []
    property bool categoryLoading: false
    property bool categoryFailed: false
    // the library the last request was made for, so a repeat of the same one asks nothing
    property string _requested: ""

    // another account's Explore replaces the old one's; -1 until the first ask
    readonly property int account: OnlineCatalogService.accountRevision(libraryId)
    property int askedAccount: -1
    property string askedLibrary: ""
    onAccountChanged: {
        if (askedLibrary === libraryId && askedAccount >= 0 && askedAccount !== account)
            load(true);
    }

    function load(force) {
        if (!force && _requested === libraryId)
            return;
        _requested = libraryId;
        askedAccount = account;
        askedLibrary = libraryId;
        category = null;
        overview = null;
        failed = false;
        loading = libraryId !== "";
        if (!loading)
            return;
        const asked = libraryId;
        OnlineCatalogService.explore(asked, reply => {
            if (asked !== root?.libraryId)
                return;
            root.loading = false;
            root.failed = reply.error !== undefined;
            root.overview = root.failed ? null : reply;
            root.openLinked();
        });
    }

    // the mood or genre the route names, once the overview knows it
    function openLinked() {
        if (idTag === "" || overview === null)
            return;
        const tag = overview.moods.concat(overview.genres).find(t => t.id === idTag);
        if (tag)
            openCategory(tag);
    }

    function openCategory(tag) {
        category = tag;
        shelves = [];
        categoryFailed = false;
        categoryLoading = true;
        flick.contentY = flick.originY;
        const asked = libraryId;
        OnlineCatalogService.category(asked, tag.id, reply => {
            if (asked !== root?.libraryId || root.category?.id !== tag.id)
                return;
            root.categoryLoading = false;
            root.categoryFailed = reply.error !== undefined;
            root.shelves = root.categoryFailed ? [] : reply;
        });
    }

    function closeCategory() {
        category = null;
        categoryLoading = false;
    }

    // a shelf's items as the tile rows take them
    function entriesOf(shelf) {
        return shelf.items.map(i => ({
                    "type": i.type,
                    "item": i[i.type]
                }));
    }

    onLibraryIdChanged: load(false)
    Component.onCompleted: load(false)

    readonly property EscapeLayer _categoryLayer: EscapeLayer {
        owner: root
        active: root.category !== null
        onEscaped: root.closeCategory()
    }

    component Loading: Row {
        spacing: Theme.spacingM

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

    component Failure: EmptyState {
        iconName: "cloud_off"
        text: I18n.tr("Couldn't load %1", "toast when a library's albums or tracks can't be loaded, %1 is the library").arg(root.libraryName)
        actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
        actionIcon: "refresh"
    }

    PageHeader {
        id: header
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: root.category?.name ?? UiConfig.pageLabel("explore")
        subtitle: root.category !== null ? UiConfig.pageLabel("explore") : ""
        showBack: root.category === null && Router.canGoBack

        DButton {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.category !== null
            text: I18n.tr("Back", "page header back button")
            iconName: "arrow_back"
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: root.closeCategory()
        }

        DButtonGroup {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.libraries.length > 1
            size: "small"
            model: root.libraries.map(l => CatalogService.libraryName(l.id))
            currentIndex: root.libraries.findIndex(l => l.id === root.libraryId)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    root.chosen = root.libraries[index].id;
            }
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
        anchors.topMargin: PlayerMetrics.sectionSpacing
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        contentHeight: column.height + PlayerMetrics.pagePadding + Router.pageEndInset
        contentWidth: width
        clip: true

        Column {
            id: column
            x: PlayerMetrics.pagePadding
            width: root.width - PlayerMetrics.pagePadding * 2
            spacing: PlayerMetrics.sectionSpacing
            LayoutMirroring.enabled: I18n.isRtl
            LayoutMirroring.childrenInherit: true

            Loading {
                visible: root.category === null ? root.loading : root.categoryLoading
            }

            Failure {
                width: parent.width
                visible: root.category === null ? root.failed : root.categoryFailed
                onActionClicked: {
                    if (root.category === null)
                        root.load(true);
                    else
                        root.openCategory(root.category);
                }
            }

            Column {
                width: parent.width
                visible: root.category === null && root.overview !== null
                spacing: PlayerMetrics.sectionSpacing

                Repeater {
                    model: root.overview?.charts ?? []

                    TileRow {
                        shelfId: "explore-charts"
                        required property var modelData
                        title: modelData.title
                        entries: root.entriesOf(modelData)
                    }
                }

                TileRow {
                    shelfId: "explore-new-releases"
                    title: I18n.tr("New releases", "explore section of recently released albums")
                    entries: (root.overview?.newReleases ?? []).map(a => ({
                                "type": "album",
                                "item": a
                            }))
                }

                TagSection {
                    title: I18n.tr("Moods", "explore section of moods to browse")
                    list: root.overview?.moods ?? []
                    onPicked: tag => root.openCategory(tag)
                }

                TagSection {
                    title: UiConfig.typeLabel("genres")
                    list: root.overview?.genres ?? []
                    onPicked: tag => root.openCategory(tag)
                }
            }

            Column {
                width: parent.width
                visible: root.category !== null && !root.categoryLoading && !root.categoryFailed
                spacing: PlayerMetrics.sectionSpacing

                Repeater {
                    model: root.shelves

                    TileRow {
                        shelfId: "explore-category"
                        required property var modelData
                        title: modelData.title
                        entries: root.entriesOf(modelData)
                    }
                }
            }
        }
    }
}
