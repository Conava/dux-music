pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Services/Catalog.js" as Catalog

// The Folders tab of the Library page: the local libraries by the folders their tracks lie in. It stands where the
// other tabs have their BrowseList, so it answers what BrowsePage asks of one.
Item {
    id: root
    objectName: "foldersPage"

    property string filterText: ""

    signal filterCleared

    // as BrowseList
    readonly property string type: "tracks"
    readonly property string tab: "folders"
    readonly property string pageItem: ""
    readonly property var context: ({
            "type": "tracks",
            "kind": "folders",
            "title": UiConfig.pageLabel("collection")
        })
    readonly property string searchPlaceholder: I18n.tr("Search in folder", "search field of the Library's Folders tab")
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

    // the folder shown; "" and "" is the list of every library's folders
    property string library: ""
    property string path: ""
    // the daemon's answer for it; null until it is in
    property var folder: null
    // every library has one folder, so there is no list above it
    property bool single: false
    // the libraries and their state as `single` was counted
    property string counted: ""
    // how many folder rows are built; a folder can hold thousands
    property int shownFolders: folderStep
    readonly property int folderStep: 200

    readonly property var libraries: CatalogService.libraries.filter(l => l.enabled && CatalogService.hasCapability(l.id, "folders")).map(l => l.id)
    readonly property string query: filterText.trim()
    readonly property var folders: folder?.folders ?? []
    readonly property var tracks: folder?.tracks ?? []
    readonly property var crumbs: {
        const own = folder?.crumbs ?? [];
        return single || library === "" ? own : [
            {
                "library": "",
                "path": "",
                "name": I18n.tr("Folders", "Library tab and the first step of a folder path")
            }
        ].concat(own);
    }
    // a search at the top lists tracks of no one folder
    readonly property var playContext: library === "" ? {
        "type": "tracks"
    } : {
        "type": "folder",
        "id": library + ":" + path,
        "name": folder?.crumbs?.[folder.crumbs.length - 1]?.name ?? ""
    }

    // what the answer depends on; a scan moves the revision
    readonly property string request: JSON.stringify([library, path, query, libraries, CatalogService.revision])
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

    function load() {
        const asked = ++generation;
        if (library !== "" && libraries.indexOf(library) >= 0) {
            count();
            fetch(library, {
                "path": path,
                "query": query
            }, reply => {
                if (asked !== generation)
                    return;
                // the folder is gone: back to the top
                if (reply.error)
                    open({
                        "library": "",
                        "path": ""
                    });
                else
                    show(reply);
            });
            return;
        }
        if (library !== "") {
            open({
                "library": "",
                "path": ""
            });
            return;
        }
        roots(query, (folders, tracks) => {
            if (asked !== generation)
                return;
            if (query === "") {
                single = folders.length === 1;
                counted = librariesState();
                if (single) {
                    open(folders[0]);
                    return;
                }
            }
            show({
                "folders": folders,
                "tracks": tracks
            });
        });
    }

    function librariesState(): string {
        return JSON.stringify([libraries, CatalogService.revision]);
    }

    // `single` again, when the libraries changed while a folder is open
    function count() {
        const now = librariesState();
        if (now === counted)
            return;
        counted = now;
        roots("", folders => single = folders.length === 1);
    }

    // then(folders, tracks) of the top of every library together
    function roots(text: string, then: var): void {
        const all = libraries;
        const answers = [];
        let left = all.length;
        if (left === 0)
            then([], []);
        all.forEach((id, i) => fetch(id, {
                "query": text
            }, reply => {
                answers[i] = reply;
                if (--left === 0)
                    then([].concat(...answers.map(a => a.folders ?? [])), [].concat(...answers.map(a => a.tracks ?? [])));
            }));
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
                        visible: root.library !== "" && root.query === "" && root.folders.length + root.tracks.length > 0
                        onPlay: shuffle => root.run(shuffle ? "shuffle" : "play", {
                                "library": root.library,
                                "path": root.path,
                                "name": root.playContext.name
                            })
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
                        visible: root.folder !== null && root.folders.length + root.tracks.length === 0
                        iconName: root.query === "" ? "folder_off" : "search_off"
                        title: root.query === "" ? I18n.tr("No tracks", "browse page empty state") : I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(root.query)
                    }
                }
            }
        }
    }
}
