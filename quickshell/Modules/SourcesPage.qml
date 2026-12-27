pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Services/Catalog.js" as Catalog

// The Sources tab of the Library page: every enabled source, and behind a local one the folders its tracks lie in; with
// a single local source, those folders alone. It stands where the other tabs have their BrowseList, so it answers what
// BrowsePage asks of one.
Item {
    id: root
    objectName: "sourcesPage"

    property string filterText: ""

    signal filterCleared

    // as BrowseList
    readonly property string type: library === "" ? "sources" : "tracks"
    readonly property string tab: "sources"
    readonly property string pageItem: ""
    readonly property var context: ({
            "type": type,
            "kind": library === "" ? "sources" : "folders",
            "title": UiConfig.pageLabel("collection")
        })
    // the list of sources is short enough without a search
    readonly property string searchPlaceholder: library === "" ? "" : I18n.tr("Search in folder", "search field while browsing the folders of a source")
    readonly property var items: []
    readonly property var savedView: null
    readonly property bool countless: true
    readonly property bool ruled: false
    readonly property bool onHome: false
    readonly property bool isPlaylists: false
    readonly property bool isArtists: false
    readonly property bool mostPlayed: false
    readonly property var view: list.view

    function slide(from: real): void {
        tabSlide.from = from;
        tabSlide.restart();
    }

    function startAtTop(routed: bool): void {
        const scroll = list.view._scroll as PageScroll;
        scroll.pending = -1;
        list.view.contentY = list.view.originY;
        if (routed)
            Router.pageScroll = scroll;
    }

    // the only source when it is a local one: no list stands above its folders
    readonly property string only: UiConfig.foldersOnly ? UiConfig.enabledSources[0].id : ""
    onOnlyChanged: {
        if (library !== only)
            showHome();
    }

    // the folder shown; "" and "" is the list of sources, a library with "" its top folders
    property string library: ""
    property string path: ""
    // the daemon's answer for it; null until it is in
    property var folder: null
    // the library has one folder, so there is no list above it
    property bool single: false
    // the library and its state as `single` was counted
    property string counted: ""
    // how many folder rows are built; a folder can hold thousands
    property int shownFolders: folderStep
    readonly property int folderStep: 200

    readonly property var sources: CatalogService.libraries.filter(l => l.enabled)
    readonly property string sourceName: CatalogService.libraryName(library)
    readonly property string query: filterText.trim()
    readonly property var folders: folder?.folders ?? []
    readonly property var tracks: folder?.tracks ?? []
    readonly property var crumbs: {
        if (library === "")
            return [];
        const own = folder?.crumbs ?? [];
        // one folder stands for the source itself
        const top = {
            "library": library,
            "path": single ? own[0]?.path ?? "" : "",
            "name": sourceName
        };
        const below = [top].concat(single ? own.slice(1) : own);
        return only !== "" ? below : [
            {
                "library": "",
                "path": "",
                "name": I18n.tr("Sources", "the music sources: page, settings tab, section, Library tab, folder path")
            }
        ].concat(below);
    }
    readonly property var playContext: library === "" ? {
        "type": "tracks"
    } : {
        "type": "folder",
        "id": library + ":" + path,
        "name": path === "" ? sourceName : folder?.crumbs?.[folder.crumbs.length - 1]?.name ?? ""
    }

    // what the answer depends on; a scan moves the revision
    readonly property string request: JSON.stringify([library, path, query, sources.map(l => l.id), CatalogService.revision])
    property int generation: 0
    onRequestChanged: wait.restart()
    Component.onCompleted: load()

    Timer {
        id: wait
        interval: 200
        onTriggered: root.load()
    }

    // a folder the user opens; the focus stays on the page, so Backspace goes back up
    function go(entry: var): void {
        root.forceActiveFocus();
        open(entry);
    }

    function open(entry: var): void {
        if (entry.library === library && entry.path === path)
            return;
        library = entry.library;
        path = entry.path;
        folder = null;
        shownFolders = folderStep;
        list.view.contentY = list.view.originY;
        // a folder found by a search opens with everything in it
        filterCleared();
    }

    function up(): bool {
        if (crumbs.length < 2)
            return false;
        go(crumbs[crumbs.length - 2]);
        return true;
    }

    // a local source opens its folders here, any other one its own page
    function openSource(source: var): void {
        if (!CatalogService.hasCapability(source.id, "folders")) {
            Router.go("library", source.id);
            return;
        }
        go({
            "library": source.id,
            "path": ""
        });
    }

    function showHome(): void {
        open({
            "library": only,
            "path": ""
        });
    }

    function load() {
        const asked = ++generation;
        if (library === "") {
            folder = null;
            return;
        }
        if (!sources.some(l => l.id === library)) {
            showHome();
            return;
        }
        if (path !== "")
            count();
        fetch(library, {
            "path": path,
            "query": query
        }, reply => {
            if (asked !== generation)
                return;
            // the folder is gone: back to the start
            if (reply.error) {
                showHome();
                return;
            }
            if (path === "" && query === "") {
                single = (reply.folders ?? []).length === 1;
                counted = librariesState();
                if (single) {
                    open(reply.folders[0]);
                    return;
                }
            }
            show(reply);
        });
    }

    function librariesState(): string {
        return JSON.stringify([library, CatalogService.revision]);
    }

    // `single` again, when the library changed while a folder is open
    function count() {
        const now = librariesState();
        if (now === counted)
            return;
        counted = now;
        fetch(library, {}, reply => single = (reply.folders ?? []).length === 1);
    }

    function show(reply) {
        folder = {
            "crumbs": (reply.crumbs ?? []).map(c => Object.assign({}, c)),
            "folders": reply.folders ?? [],
            "tracks": (reply.tracks ?? []).map(t => Catalog.track(t))
        };
    }

    function fetch(id: string, params: var, then: var): void {
        DaemonBridge.call("browse.folders", Object.assign({
            "library": id
        }, params), then);
    }

    // then(refs) with every track below a folder, in folder order
    function below(entry: var, then: var): void {
        DaemonBridge.request("browse.folders", {
            "library": entry.library,
            "path": entry.path,
            "all": true
        }, I18n.tr("Couldn't load the folder", "toast when a folder's tracks can't be listed"), reply => {
            if ((reply.refs ?? []).length > 0)
                then(reply.refs);
        });
    }

    function contextOf(entry: var): var {
        return {
            "type": "folder",
            "id": entry.library + ":" + entry.path,
            "name": entry.name
        };
    }

    function run(action: string, entry: var): void {
        below(entry, refs => {
            switch (action) {
            case "play":
                PlayerService.playTracks(refs, undefined, contextOf(entry));
                break;
            case "shuffle":
                PlayerService.shuffleTracks(refs, contextOf(entry));
                break;
            case "queue":
                PlayerService.enqueue(refs, false);
                break;
            case "playlist":
                Router.pickPlaylist(refs);
                break;
            }
        });
    }

    Keys.onPressed: event => {
        if (event.key === Qt.Key_Backspace)
            event.accepted = up();
    }

    property var menuEntry: null

    DMenu {
        id: menu
        model: [
            {
                "id": "play",
                "text": I18n.tr("Play", "button that starts playback"),
                "icon": "play_arrow"
            },
            {
                "id": "shuffle",
                "text": I18n.tr("Shuffle", "button or mode that plays in random order"),
                "icon": "shuffle"
            },
            {
                "id": "queue",
                "text": I18n.tr("Add to queue", "track row action"),
                "icon": "add_to_queue"
            },
            {
                "id": "playlist",
                "text": I18n.tr("Add to playlist", "track row action"),
                "icon": "playlist_add"
            }
        ]
        onTriggered: id => root.run(id, root.menuEntry)
    }

    Item {
        anchors.fill: parent
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        transform: Translate {
            id: shift
        }

        ParallelAnimation {
            id: tabSlide
            property real from: 0

            NumberAnimation {
                target: shift
                property: "x"
                from: tabSlide.from
                to: 0
                duration: Theme.expressiveDurations.expressiveFastSpatial
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveFastSpatial
            }
        }

        TrackList {
            id: list
            anchors.fill: parent
            tracks: root.tracks
            context: root.playContext
            lines: UiConfig.pageOptions("folders", "").lines
            lineOptions: UiConfig.pageOptions("folders", "").lineOptions ?? ({})
            layout: UiConfig.pageOptions("folders", "").layout

            header: Component {
                Column {
                    width: parent?.width ?? 0
                    spacing: Theme.spacingM
                    bottomPadding: Theme.spacingM

                    Flow {
                        width: parent.width
                        visible: root.crumbs.length > 0

                        Repeater {
                            model: root.crumbs

                            Row {
                                id: crumb
                                required property var modelData
                                required property int index
                                readonly property bool last: index === root.crumbs.length - 1

                                DIcon {
                                    anchors.verticalCenter: parent.verticalCenter
                                    visible: crumb.index > 0
                                    name: I18n.isRtl ? "chevron_left" : "chevron_right"
                                    size: Theme.iconSizeSmall
                                    color: Theme.surfaceVariantText
                                }

                                DButton {
                                    text: crumb.modelData.name
                                    buttonHeight: Theme.buttonHeightXS
                                    backgroundColor: "transparent"
                                    textColor: crumb.last ? Theme.surfaceText : Theme.primary
                                    Accessible.description: crumb.last ? I18n.tr("Current folder", "state of the last step of a folder path") : ""
                                    onClicked: root.go(crumb.modelData)
                                }
                            }
                        }
                    }

                    PlayButtons {
                        anchors.left: parent.left
                        visible: (root.path !== "" || root.only !== "") && root.query === "" && root.folders.length + root.tracks.length > 0
                        onPlay: shuffle => root.run(shuffle ? "shuffle" : "play", {
                                "library": root.library,
                                "path": root.path,
                                "name": root.playContext.name
                            })
                    }

                    Grid {
                        id: sourceGrid
                        readonly property real cellWidth: Math.floor((width - spacing * (columns - 1)) / columns)

                        width: parent.width
                        columns: Math.max(1, Math.floor((width + spacing) / (PlayerMetrics.sourceCardMinWidth + spacing)))
                        spacing: Theme.spacingM

                        // Right and Left mean the screen side; Down into a shorter last row takes its last card
                        Keys.onPressed: event => {
                            const side = I18n.isRtl ? -1 : 1;
                            let step = 0;
                            switch (event.key) {
                            case Qt.Key_Left:
                                step = -side;
                                break;
                            case Qt.Key_Right:
                                step = side;
                                break;
                            case Qt.Key_Up:
                                step = -columns;
                                break;
                            case Qt.Key_Down:
                                step = columns;
                                break;
                            }
                            if (step === 0 || event.modifiers & ~Qt.KeypadModifier)
                                return;
                            event.accepted = true;
                            const count = sourceCards.count;
                            let at = 0;
                            while (at < count && !sourceCards.itemAt(at).activeFocus)
                                at++;
                            let to = at + step;
                            if (step === columns && to >= count && Math.floor(at / columns) < Math.floor((count - 1) / columns))
                                to = count - 1;
                            sourceCards.itemAt(to)?.forceActiveFocus(Qt.TabFocusReason);
                        }

                        Repeater {
                            id: sourceCards
                            model: root.library === "" ? root.sources : []

                            DListItem {
                                id: sourceCard
                                required property var modelData
                                readonly property bool remote: PlayerService.isRemote(modelData.id)
                                readonly property string detail: {
                                    const status = Phrases.libraryStatus(modelData);
                                    // a source that keeps no catalog here has nothing to count
                                    const counts = Phrases.libraryTrackCount(modelData.id) > 0 ? Phrases.libraryCounts(modelData.id) : "";
                                    return Phrases.joinAll([CatalogService.kindLabel(modelData.kind), status || counts]);
                                }

                                objectName: "sourceCard"
                                width: sourceGrid.cellWidth
                                implicitHeight: cardContent.height + Theme.spacingXL * 2
                                radius: Theme.groupedListOuterRadius
                                surfaceColor: PlayerMetrics.listRowColor
                                Accessible.name: Phrases.named(modelData.name, detail)
                                onClicked: root.openSource(modelData)
                                // the list doesn't follow the focus into its header
                                onVisualFocusChanged: {
                                    if (!visualFocus)
                                        return;
                                    const top = mapToItem(list.view.contentItem, 0, 0).y;
                                    list.view.revealRange(top - Theme.spacingXS, top + height + Router.pageEndInset);
                                }

                                Column {
                                    id: cardContent
                                    x: Theme.spacingL
                                    y: Theme.spacingXL
                                    width: sourceCard.width - Theme.spacingL * 2
                                    spacing: Theme.spacingXS

                                    Rectangle {
                                        anchors.left: parent.left
                                        width: Theme.buttonHeightM
                                        height: Theme.buttonHeightM
                                        radius: Theme.fullRadius(width, height)
                                        color: sourceCard.remote ? Theme.tertiaryContainer : Theme.secondaryContainer

                                        DBrandIcon {
                                            anchors.centerIn: parent
                                            name: UiConfig.entryIcon({
                                                "kind": "library",
                                                "target": sourceCard.modelData.id
                                            })
                                            brand: sourceCard.modelData.kind
                                            size: Theme.iconSizeLarge
                                            color: sourceCard.remote ? Theme.onTertiaryContainer : Theme.onSecondaryContainer
                                        }
                                    }

                                    Item {
                                        width: 1
                                        height: Theme.spacingS
                                    }

                                    StyledText {
                                        width: parent.width
                                        text: sourceCard.modelData.name
                                        elide: Text.ElideRight
                                        wrapMode: Text.NoWrap
                                        font.pixelSize: Theme.fontSizeLarge
                                        font.weight: Theme.fontWeightMedium
                                        color: sourceCard.contentColor
                                        horizontalAlignment: Text.AlignLeft
                                    }

                                    // two lines, kept when one is enough, so the cards are all one height
                                    StyledText {
                                        id: detailText
                                        width: parent.width
                                        height: Math.ceil(detailMetrics.lineSpacing * maximumLineCount)
                                        text: sourceCard.detail
                                        elide: Text.ElideRight
                                        wrapMode: Text.Wrap
                                        maximumLineCount: 2
                                        verticalAlignment: Text.AlignTop
                                        font.pixelSize: Theme.fontSizeSmall
                                        color: sourceCard.supportingContentColor
                                        horizontalAlignment: Text.AlignLeft

                                        FontMetrics {
                                            id: detailMetrics
                                            font: detailText.font
                                        }
                                    }
                                }

                                // inside the card: the list clips what reaches past its edge
                                FocusRing {
                                    anchors.margins: 0
                                    radius: sourceCard.radius
                                    visible: sourceCard.visualFocus
                                }
                            }
                        }
                    }

                    Column {
                        width: parent.width
                        spacing: Theme.groupedListGap

                        Repeater {
                            model: root.folders.slice(0, root.shownFolders)

                            DListItem {
                                id: row
                                required property var modelData
                                required property int index
                                readonly property string counts: modelData.unavailable ? I18n.tr("Unavailable", "a folder whose files aren't there") : modelData.folders > 0 ? Phrases.folders(modelData.folders) : Phrases.tracks(modelData.tracks)

                                width: parent.width
                                surfaceColor: PlayerMetrics.listRowColor
                                firstInGroup: index === 0
                                lastInGroup: index === Math.min(root.folders.length, root.shownFolders) - 1
                                Accessible.name: Phrases.named(modelData.name, counts)
                                onClicked: root.go(modelData)
                                onContextMenuRequested: (x, y) => {
                                    root.menuEntry = modelData;
                                    menu.open(row, x, y);
                                }

                                DIcon {
                                    id: folderIcon
                                    anchors.left: parent.left
                                    anchors.leftMargin: Theme.spacingL
                                    anchors.verticalCenter: parent.verticalCenter
                                    name: row.modelData.unavailable ? "folder_off" : "folder"
                                    size: Theme.iconSize
                                    color: row.contentColor
                                }

                                Column {
                                    anchors.left: folderIcon.right
                                    anchors.leftMargin: Theme.spacingL
                                    anchors.right: actions.left
                                    anchors.rightMargin: Theme.spacingS
                                    anchors.verticalCenter: parent.verticalCenter

                                    StyledText {
                                        width: parent.width
                                        text: row.modelData.name
                                        elide: Text.ElideRight
                                        wrapMode: Text.NoWrap
                                        color: row.contentColor
                                        horizontalAlignment: Text.AlignLeft
                                    }

                                    StyledText {
                                        width: parent.width
                                        text: row.counts
                                        elide: Text.ElideRight
                                        wrapMode: Text.NoWrap
                                        font.pixelSize: Theme.fontSizeSmall
                                        color: row.supportingContentColor
                                        horizontalAlignment: Text.AlignLeft
                                    }
                                }

                                Row {
                                    id: actions
                                    anchors.right: parent.right
                                    anchors.rightMargin: Theme.spacingS
                                    anchors.verticalCenter: parent.verticalCenter

                                    DIconButton {
                                        iconName: "play_arrow"
                                        tooltipText: I18n.tr("Play", "button that starts playback")
                                        Accessible.name: Phrases.named(tooltipText, row.modelData.name)
                                        onClicked: root.run("play", row.modelData)
                                    }

                                    DIconButton {
                                        id: more
                                        iconName: "more_vert"
                                        tooltipText: I18n.tr("More", "track row menu button")
                                        Accessible.name: Phrases.named(tooltipText, row.modelData.name)
                                        onClicked: {
                                            root.menuEntry = row.modelData;
                                            menu.open(more);
                                        }
                                    }
                                }
                            }
                        }
                    }

                    DButton {
                        visible: root.folders.length > root.shownFolders
                        text: I18n.tr("Show more", "expands an artist's biography")
                        backgroundColor: "transparent"
                        textColor: Theme.primary
                        onClicked: root.shownFolders += root.folderStep
                    }

                    EmptyState {
                        width: parent.width
                        visible: root.library !== "" && root.folder !== null && root.folders.length + root.tracks.length === 0
                        iconName: root.query === "" ? "folder_off" : "search_off"
                        title: root.query === "" ? I18n.tr("No tracks", "browse page empty state") : I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(root.query)
                    }
                }
            }
        }
    }
}
