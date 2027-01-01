pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Window
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Services/Catalog.js" as Catalog

// Everything an online library offers for one of Home's service shelves, as tiles. The route's id is
// "<library>/<shelf>"; a shelf that has more than its first page loads the rest as the view nears its end.
// Recently added, of no library, has the id "recent", and a shelf of the app's own "suggested:<shelf>". A shelf of a
// library's start page has "<library>/feed:<feed>".
Item {
    id: root

    // the window sets it at creation
    property string itemId
    readonly property bool recent: itemId === "recent"
    readonly property string ownShelf: itemId.startsWith("suggested:") ? itemId.slice(10) : ""
    readonly property bool own: ownShelf !== ""
    readonly property int feedCut: itemId.indexOf("/feed:")
    readonly property string feed: feedCut > 0 ? itemId.slice(feedCut + 6) : ""
    readonly property bool fed: feed !== ""
    readonly property int idCut: fed ? feedCut : itemId.lastIndexOf("/")
    readonly property string libraryId: idCut > 0 ? itemId.slice(0, idCut) : ""
    readonly property string shelfId: recent ? "recentlyAdded" : fed ? Catalog.feedShelfId(feed) : own ? Catalog.shelfId(suggestedShelf) : itemId.slice(idCut + 1)
    readonly property var suggestedShelf: ({
            "type": "suggested",
            "options": {
                "shelf": ownShelf
            }
        })
    // Discover says no reason under its items
    readonly property bool explained: own && ownShelf !== "discover"
    readonly property string title: fed ? OnlineCatalogService.recommendationTitle(libraryId, feed) || UiConfig.shelfSourceLabel("recommendation") : own ? UiConfig.suggestedTitle(ownShelf) : UiConfig.shelfSourceLabel(shelfId)
    // [{type, item}] of the shelf's feed, mixed kinds
    property var entries: []
    // the next page's cursor
    property string cursor: ""
    property bool loading: false
    property bool failed: false
    // no answer to show at all
    readonly property bool loadFailed: recent ? CatalogService.recentFailed : own ? RecommendationService.failed : failed
    // no library's pages to come: the list is there or isn't
    readonly property bool waiting: own ? !RecommendationService.loaded : loading || recent && !CatalogService.recentLoaded && !loadFailed
    // a new shelf drops the answers asked for the one before
    property int generation: 0
    readonly property real tileWidth: PlayerMetrics.gridCellWidth
    // the pages only exist while the library can answer for its shelves
    readonly property bool gone: !recent && !own && CatalogService.librariesLoaded && !(fed ? CatalogService.hasCapability(libraryId, "recommendations") : OnlineCatalogService.homeShelfLibrary(libraryId) === libraryId)
    onGoneChanged: {
        if (!gone)
            return;
        Router.forget("serviceShelf", itemId);
        Router.leave();
    }

    // within a screen of the end; true while the tiles don't fill the view
    readonly property bool nearEnd: grid.contentY + grid.height * 2 >= grid.originY + grid.contentHeight
    onNearEndChanged: next()

    // also runs once at creation: the id differs from the default then
    onItemIdChanged: restart()
    // another account's shelf replaces the old one's; -1 until the first ask
    readonly property int account: OnlineCatalogService.accountRevision(libraryId)
    property int askedAccount: -1
    property string askedLibrary: ""
    onAccountChanged: {
        if (askedLibrary === libraryId && askedAccount >= 0 && askedAccount !== account)
            restart();
    }

    Binding {
        target: RecommendationService
        property: "onPage"
        value: true
        when: root.own && root.visible
    }

    Binding {
        target: root
        property: "entries"
        when: root.own
        value: (RecommendationService.shelf(root.ownShelf)?.items ?? []).filter(e => !BlockService.hides(e.type, e.item))
        restoreMode: Binding.RestoreNone
    }

    Binding {
        target: root
        property: "entries"
        when: root.recent
        value: CatalogService.recentEntries()
        restoreMode: Binding.RestoreNone
    }

    function restart() {
        if (recent) {
            CatalogService.wantRecent();
            return;
        }
        if (own) {
            // on the way in, the binding above asks
            if (RecommendationService.failed)
                RecommendationService.refresh();
            return;
        }
        askedAccount = account;
        askedLibrary = libraryId;
        generation++;
        entries = [];
        cursor = "";
        failed = false;
        loading = libraryId !== "";
        if (!loading)
            return;
        const asked = generation;
        if (fed) {
            loadFeed(asked);
            return;
        }
        // the last answer, however old, shows until the fresh one replaces it
        const stale = OnlineCatalogService.knownHomeShelf(libraryId, shelfId);
        const seeded = stale?.items !== undefined;
        if (seeded)
            take(stale);
        const answer = shelf => {
            if (root?.generation !== asked)
                return;
            root.loading = false;
            if (!shelf || shelf.error !== undefined) {
                // a stale list stays when the refresh fails
                root.failed = !seeded;
                return;
            }
            if (seeded)
                root.entries = [];
            root.take(shelf);
        };
        // with the filter on, the list is asked for again past Home's answer, which checked only what its tiles show
        if (OnlineCatalogService.hidesAI(libraryId))
            OnlineCatalogService.homeShelfAll(libraryId, shelfId, answer, true);
        else
            OnlineCatalogService.homeShelf(libraryId, shelfId, answer, true);
    }

    function feedIn(shelves) {
        return Catalog.findFeed(shelves, feed) ?? {
            "items": []
        };
    }

    RecommendationWatch {
        libraries: [root.libraryId]
        active: root.fed && root.visible && root.Window.visibility !== Window.Minimized && root.Window.visibility !== Window.Hidden
    }

    Connections {
        target: OnlineCatalogService
        enabled: root.fed

        function onRecommendationsAnswered(library, shelves) {
            if (library !== root.libraryId || root.loading || Catalog.feedPending(shelves, root.feed))
                return;
            const shelf = root.feedIn(shelves);
            const next = shelf.items.map(i => ({
                        "type": i.type,
                        "item": i[i.type]
                    }));
            if (Catalog.sameItems(next, root.entries))
                return;
            root.entries = [];
            root.take(shelf);
        }
    }

    // the start page comes whole, with no further pages
    function loadFeed(asked) {
        const wanted = feed;
        const stale = OnlineCatalogService.knownRecommendations(libraryId);
        if (stale)
            take(feedIn(stale));
        OnlineCatalogService.recommendations(libraryId, shelves => {
            if (root?.generation !== asked)
                return;
            root.loading = false;
            if (shelves.error !== undefined) {
                root.failed = !stale;
                return;
            }
            if (stale && Catalog.feedPending(shelves, wanted))
                return;
            root.entries = [];
            root.take(root.feedIn(shelves));
        });
    }

    function take(shelf) {
        const known = new Set(entries.map(e => e.item.id));
        const added = shelf.items.map(i => ({
                    "type": i.type,
                    "item": i[i.type]
                })).filter(e => !known.has(e.item.id));
        entries = entries.concat(added);
        cursor = shelf.cursor ?? "";
        Qt.callLater(next);
    }

    function next() {
        if (nearEnd && cursor !== "" && !loading && !failed)
            loadMore();
    }

    function loadMore() {
        loading = true;
        failed = false;
        const asked = generation;
        OnlineCatalogService.homeShelfPage(libraryId, shelfId, cursor, shelf => {
            if (root?.generation !== asked)
                return;
            root.loading = false;
            if (shelf.error !== undefined) {
                root.failed = true;
                return;
            }
            root.take(shelf);
        });
    }

    // the tracks of a mixed shelf play as one queue, from the one clicked
    function play(index) {
        SuggestionService.act("played", shelfId, "track", entries[index].item);
        // a song of the start page starts its radio, as on its shelf
        if (fed && OnlineCatalogService.radioCapable(libraryId)) {
            PlayerService.playRadio(entries[index].item, shelfId);
            return;
        }
        const tracks = entries.filter(e => e.type === "track").map(e => e.item);
        SuggestionService.queued(shelfId, tracks);
        PlayerService.playTracks(PlayerService.refsOf(tracks), tracks.indexOf(entries[index].item), {
            "type": "tracks",
            "shelf": root.shelfId
        });
    }

    PageHeader {
        id: pageHeader
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: root.title
        subtitle: CatalogService.libraryName(root.libraryId)

        DRefreshButton {
            objectName: "refreshButton"
            anchors.verticalCenter: parent.verticalCenter
            visible: root.own
            buttonSize: Theme.buttonHeightS
            iconSize: Theme.iconSize
            busy: RefreshService.busy("", root.ownShelf)
            tooltipText: I18n.tr("Refresh", "tooltip of the button that loads new suggestions")
            onClicked: RefreshService.start("", root.ownShelf)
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
        readonly property SeenArea _seen: SeenArea {
            area: grid
            // only suggestions count what was seen
            shelfId: root.recent ? "" : root.shelfId
            entries: root.entries
            single: true
            view: grid
        }
        readonly property CountWidth countWidth: CountWidth {
            item: grid
        }
        readonly property int columnCount: Math.max(1, Math.floor(countWidth.width / root.tileWidth))
        clip: true
        cellWidth: Math.floor(width / columnCount)
        // the app's own suggestions say why they are there
        cellHeight: cellWidth + PlayerMetrics.gridCaptionHeight + (root.explained ? PlayerMetrics.tileReasonHeight : 0)
        model: RowModel {
            rows: root.entries.length
        }

        header: Column {
            width: grid.width

            Row {
                visible: root.waiting && root.entries.length === 0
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
                visible: (root.recent && CatalogService.recentLoaded || root.own && RecommendationService.loaded || root.fed && !root.loading) && !root.loadFailed && root.entries.length === 0
                iconName: "library_music"
                title: I18n.tr("No music", "home empty state title when no library is set up")
                text: root.own ? UiConfig.shelfEmptyHint(root.suggestedShelf) : root.fed ? UiConfig.shelfEmptyHint({
                    "type": "recommendation",
                    "options": {
                        "source": root.libraryId
                    }
                }) : ""
            }

            EmptyState {
                width: parent.width
                visible: root.loadFailed && root.entries.length === 0
                iconName: "cloud_off"
                text: I18n.tr("Couldn't load %1", "toast when a library's albums or tracks can't be loaded, %1 is the library").arg(root.title)
                actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
                actionIcon: "refresh"
                onActionClicked: root.restart()
            }
        }

        // a footer, not bottomMargin: the view's wheel stops at the content's end and never reaches a margin
        footer: Column {
            width: grid.width

            Row {
                anchors.horizontalCenter: parent.horizontalCenter
                visible: root.loading && root.entries.length > 0
                spacing: Theme.spacingM
                topPadding: Theme.spacingL
                bottomPadding: Theme.spacingL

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
                visible: root.failed && root.entries.length > 0
                iconName: "cloud_off"
                text: I18n.tr("Couldn't load %1", "toast when a library's albums or tracks can't be loaded, %1 is the library").arg(root.title)
                actionText: I18n.tr("Try again", "library action that checks an unavailable library again")
                actionIcon: "refresh"
                onActionClicked: root.loadMore()
            }

            Item {
                width: parent.width
                height: Router.pageEndInset
            }
        }

        delegate: MediaTile {
            shelfId: root.shelfId
            required property int index
            readonly property string type: root.entries[index]?.type ?? "album"
            width: grid.cellWidth
            height: grid.cellHeight
            kind: type
            item: root.entries[index]?.item ?? null
            explained: root.explained
            lines: UiConfig.pageOptions(type + "s", "").lines
            onActivated: root.play(index)
        }
    }
}
