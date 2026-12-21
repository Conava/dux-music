pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Format.js" as Format
import "../Common/Layouts.js" as Layouts
import "../Common/ColumnDrag.js" as ColumnDrag
import "../Services/Catalog.js" as Catalog

// The track list every view shares: rows, multi-select with a selection bar, drag to queue or playlist,
// per-track menu, and on wide windows sortable columns.
Item {
    id: root

    property var tracks: []
    property var lines: ["artist", "album"]
    // each custom line's title, template, sort and width, and the other columns' sort and width
    property var lineOptions: ({})
    // "list" | "compact"
    property string layout: "list"
    property bool showArt: true
    property bool numbered: false
    // columns need a sortable view; album and playlist pages keep their own order
    property bool sortable: false
    property string sortKey: ""
    property bool descending: false
    // the sort key of the number column ("#"), for lists with an order of their own; "" leaves it unsortable
    property string orderKey: ""
    // tracks carry `position` (their place in the playlist) so a sorted list still edits the right entries
    property string playlistId: ""
    // what playing from this list starts, for Continue listening
    property var context: playlistId !== "" ? {
        "type": "playlist",
        "id": playlistId
    } : {
        "type": "tracks"
    }
    property Component header: null
    property Component footer: null
    // a ListView section property such as "day", or ""
    property string sectionProperty: ""
    // or one section name per track
    property var sectionNames: []
    readonly property bool sectioned: sectionProperty !== "" || sectionNames.length > 0
    // rank numbers (1, 2, 3 in list order) in place of covers
    property bool ranked: false
    // a click plays that track alone, not the list from there
    property bool playsOne: false
    // the tracks are the first of a longer list: a row asks the page to play the whole list from it
    property bool partial: false
    signal playWholeRequested(var track)
    property real bottomInset: Router.pageEndInset
    // the rows carry a handle that moves them; moveRequested says where, as indexes in `tracks`
    property bool reorderable: false
    // one frame at 60 Hz
    readonly property int autoScrollInterval: 16
    // the row being dragged and the index it holds now; the rows move ahead of `tracks` meanwhile
    property int dragFrom: -1
    property int dragAt: -1
    // where the pointer holds the dragged row, in the list's content
    property real dragY: 0
    property real dragGrab: 0

    property var selectedIndexes: []
    property int anchorIndex: -1

    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property bool columns: sortable && layout === "list" && countWidth.width >= PlayerMetrics.compactBreakpoint
    // a row of a server gives every row of the columns room for its marks, or for the cloud of one that is down
    readonly property int reservedMarks: {
        if (!columns)
            return 0;
        const held = {};
        for (const t of tracks)
            held[t?.library ?? ""] = true;
        const libs = Object.keys(held).filter(id => PlayerService.isRemote(id));
        if (libs.length === 0)
            return 0;
        return Math.max(TransferService.markSlots, libs.some(id => PlayerService.library(id)?.available === false) ? 1 : 0);
    }
    // the widest library badge, so the column takes no more than the names need
    readonly property real libraryWidth: badgeSizes.implicitWidth

    Column {
        id: badgeSizes
        opacity: 0
        enabled: false
        height: 0

        Repeater {
            model: root.columns ? CatalogService.libraries.filter(l => l.enabled).map(l => l.id) : []

            LibraryBadge {
                required property string modelData
                named: shared
                plate: true
                libraryId: modelData
                maximumWidth: PlayerMetrics.columnLibraryWidth
                Accessible.ignored: true
            }
        }
    }

    // widths of the columns being dragged, by line; only written to the settings on release
    property var draft: ({})
    readonly property var columnOptions: ({
            "lines": lines,
            "lineOptions": sizedLineOptions
        })
    readonly property var sizedLineOptions: {
        const out = Object.assign({}, lineOptions);
        for (const line of Object.keys(draft))
            out[line] = Object.assign({}, out[line], {
                "size": draft[line]
            });
        return out;
    }
    // fixed columns never go under what their text or stars need, whatever width is stored
    readonly property var baseColumns: (columns ? UiConfig.trackColumns(columnOptions) : []).map(c => {
        // the header shows its sort arrow beside the label
        const min = c.line === "added" ? Math.ceil(Math.max(dateText.advanceWidth, addedLabel.advanceWidth + Theme.iconSize)) + Theme.spacingS : c.line === "rating" ? PlayerMetrics.columnRatingWidth : Theme.buttonMinWidth;
        return Object.assign({}, c, {
            "min": min,
            // what the size multiplies; the drag math needs it where the minimum holds the column
            "natural": c.width,
            "width": c.width !== undefined ? Math.max(min, c.width) : undefined
        });
    })

    TextMetrics {
        id: addedLabel
        font.pixelSize: Theme.fontSizeSmall
        font.weight: Theme.fontWeightMedium
        text: UiConfig.sortLabel("added")
    }

    TextMetrics {
        id: dateText
        font.pixelSize: Theme.fontSizeSmall
        text: Phrases.shortDate(new Date(2000, 11, 28))
    }
    readonly property real titleWeight: columns ? UiConfig.titleWeight(columnOptions) : PlayerMetrics.titleColumnWeight
    // The width the title and the fill columns share: the row less everything of fixed width. The layout's own
    // stretch factors don't split it by weight, so each fill column gets its pixels here and the title takes the rest.
    property real endWidth: 0
    readonly property real fillTotal: view.width - Theme.spacingL - (orderKey === "" && showArt ? PlayerMetrics.rowArtSize : PlayerMetrics.columnNumberWidth) - (orderKey !== "" && showArt ? PlayerMetrics.rowArtSize + Theme.spacingM : 0) - Theme.spacingS - endWidth - Theme.spacingM * (baseColumns.length + 2) - baseColumns.reduce((n, c) => n + (c.width ?? 0), 0)
    readonly property real weightTotal: baseColumns.reduce((n, c) => n + (c.fill ?? 0), titleWeight)
    // pixels per unit of weight; the title never goes under its minimum
    readonly property real pixelsPerWeight: Math.max(fillTotal, PlayerMetrics.columnTitleMinWidth * weightTotal / titleWeight) / weightTotal
    // fill columns carry their weight and the pixels it comes to, as a width
    readonly property var columnList: baseColumns.map(c => Object.assign({}, c, {
            "weight": c.fill,
            "width": c.fill !== undefined ? Math.max(c.min, c.fill * pixelsPerWeight) : c.width
        }))
    // as wide as the header's label or the longest length, so the slot before it keeps its distance
    readonly property real timeWidth: columns ? (Math.ceil(Math.max(timeLabel.advanceWidth, longestTime.advanceWidth)) + Theme.spacingM) * Layouts.columnSize(columnOptions, "duration") : PlayerMetrics.columnTimeWidth

    TextMetrics {
        id: timeLabel
        font.pixelSize: Theme.fontSizeSmall
        font.weight: Theme.fontWeightMedium
        text: UiConfig.sortLabel("duration")
    }

    TextMetrics {
        id: longestTime
        font.pixelSize: Theme.fontSizeSmall
        text: root.columns ? Format.duration(root.tracks.reduce((most, t) => Math.max(most, t?.duration ?? 0), 0)).replace(/[0-9]/g, "0") : ""
    }

    readonly property string titleSort: Layouts.columnSort(columnOptions, "title")
    // the sort has no header cell (Plays, Last played, ...), so it gets one of its own to show and flip it
    readonly property bool sortHidden: columns && sortKey !== "" && sortKey !== titleSort && sortKey !== "duration" && sortKey !== orderKey && !columnList.some(c => c.sort === sortKey)
    // without the header (narrow window, compact layout) the page's TrackSortButton changes the sort
    readonly property bool sortMenu: sortable && !columns && tracks.length > 0
    readonly property var sortEntries: Layouts.sortKeys(columnOptions, orderKey, UiConfig.sortChoices("tracks"), sortKey).map(key => ({
                "key": key,
                "label": UiConfig.sortLabel(key === titleSort ? "title" : key, sizedLineOptions)
            }))
    readonly property var selectedSet: {
        const set = {};
        for (const i of selectedIndexes)
            set[i] = true;
        return set;
    }
    readonly property var selectedTracks: selectedIndexes.slice().sort((a, b) => a - b).map(i => tracks[i]).filter(t => t !== undefined)
    readonly property var selectedPositions: positionsOf(selectedIndexes)
    readonly property bool selecting: selectedIndexes.length > 0
    readonly property var vanishing: ({
            "library": "",
            "id": "",
            "title": ""
        })
    readonly property alias view: list
    // what the rows show; it follows `tracks` once an edit has reached the rows, so a removed row keeps its track
    property var shownTracks: []
    // an in-place edit (tracks removed, added or moved) is being applied; only those animate, never a new list
    property bool rowEdit: false
    // the rows come a frame after the list, so a page's first frame builds only its header
    property bool rowsReady: false

    signal sortRequested(string key)
    // a drag or reset changed these columns' widths: line key to the stored size (1 is Medium)
    signal columnsResized(var sizes)
    // scrolled to the last row, for lists that load more on demand
    signal endReached
    // the track at index `from` goes to index `to`
    signal moveRequested(int from, int to)

    // A removal, insertion or move within the shown list goes to the rows as that edit, so they slide; anything else,
    // or a list that starts or ends empty, replaces the rows at once.
    function applyTracks() {
        // the edit the drag is making shows already; the list catches up once it ends
        if (dragFrom >= 0)
            return;
        const edit = rowsReady && shownTracks.length > 0 && tracks.length > 0 ? Catalog.diff(shownTracks.map(t => CatalogService.key(t)), tracks.map(t => CatalogService.key(t))) : null;
        if (!edit || !(edit.move || edit.remove === 0 || edit.insert.length === 0)) {
            shownTracks = tracks;
            return;
        }
        rowEdit = true;
        if (edit.move)
            rowModel.move(edit.move[0], edit.move[1], 1);
        else if (edit.remove > 0)
            rowModel.remove(edit.at, edit.remove);
        else
            rowModel.insert(edit.at, edit.insert.map(() => ({
                        "group": ""
                    })));
        shownTracks = tracks;
        // the view starts its transitions while laying out, so the edit flag has to hold until then
        list.forceLayout();
        rowEdit = false;
    }

    function positionsOf(indexes) {
        return indexes.map(i => root.tracks[i]?.position ?? i);
    }

    function dragTo(cols, index, dx) {
        const sizes = ColumnDrag.push(cols, index, dx);
        const next = {};
        for (const k of Object.keys(sizes))
            next[cols[k].line] = sizes[k];
        draft = next;
    }

    function endDrag() {
        const sizes = {};
        for (const line of Object.keys(draft))
            sizes[line] = ColumnDrag.stored(draft[line]);
        if (Object.keys(sizes).length > 0)
            columnsResized(sizes);
        draft = {};
    }

    function edgeDirection() {
        const edge = PlayerMetrics.listRowTwoLineHeight;
        if (dragY - list.contentY < edge && list.contentY > list.originY)
            return -1;
        if (list.contentY + list.height - dragY < edge && list.contentY < list.maximumContentY)
            return 1;
        return 0;
    }

    // the row under the pointer; one beyond the list counts as at its edge, so the dragged row stays built
    function dragIndex() {
        const y = Math.max(list.contentY, Math.min(list.contentY + list.height - 1, dragY));
        return list.indexAt(list.width / 2, y);
    }

    function previewMove(to) {
        if (to < 0 || to === dragAt)
            return;
        rowEdit = true;
        rowModel.move(dragAt, to, 1);
        const next = shownTracks.slice();
        next.splice(to, 0, next.splice(dragAt, 1)[0]);
        shownTracks = next;
        list.forceLayout();
        rowEdit = false;
        dragAt = to;
    }

    function endReorder(apply) {
        const from = dragFrom;
        const to = dragAt;
        if (from < 0)
            return;
        if (!apply)
            previewMove(from);
        dragFrom = -1;
        dragAt = -1;
        if (apply && from !== to)
            moveRequested(from, to);
        applyTracks();
    }

    function clearSelection() {
        selectedIndexes = [];
        anchorIndex = -1;
    }

    function select(index, modifiers) {
        Router.selectionOwner = root;
        selectionLayer.raise();
        if (modifiers & Qt.ShiftModifier && anchorIndex >= 0) {
            const low = Math.min(anchorIndex, index);
            const high = Math.max(anchorIndex, index);
            const next = selectedIndexes.filter(i => i < low || i > high);
            for (let i = low; i <= high; i++)
                next.push(i);
            selectedIndexes = next;
            return;
        }
        anchorIndex = index;
        selectedIndexes = selectedSet[index] ? selectedIndexes.filter(i => i !== index) : selectedIndexes.concat([index]);
    }

    function selectAll() {
        Router.selectionOwner = root;
        selectedIndexes = tracks.map((_, i) => i);
        selectionLayer.raise();
    }

    // a reloaded list keeps the selection; a different one (other length or ends) clears it
    readonly property string signature: tracks.length === 0 ? "" : tracks.length + "|" + CatalogService.key(tracks[0]) + "|" + CatalogService.key(tracks[tracks.length - 1])
    onSignatureChanged: clearSelection()
    onTracksChanged: {
        // an edit from elsewhere makes the drag's indexes stale
        endReorder(false);
        applyTracks();
    }
    onReorderableChanged: endReorder(false)
    Component.onCompleted: applyTracks()

    FrameAnimation {
        running: !root.rowsReady
        onTriggered: {
            if (currentFrame >= 2)
                root.rowsReady = true;
        }
    }

    // near an edge during a drag the list keeps scrolling while the pointer rests
    Timer {
        interval: root.autoScrollInterval
        repeat: true
        running: root.dragFrom >= 0 && root.edgeDirection() !== 0
        onTriggered: {
            const before = list.contentY;
            list.contentY = Math.max(list.originY, Math.min(list.maximumContentY, before + PlayerMetrics.listRowTwoLineHeight / 8 * root.edgeDirection()));
            // the pointer stays where it is on screen, so it moves along in the content
            root.dragY += list.contentY - before;
            root.previewMove(root.dragIndex());
        }
    }

    Shortcut {
        sequence: StandardKey.SelectAll
        enabled: root.visible && root.selecting && Router.ownsSelectionKeys(root)
        onActivated: root.selectAll()
    }

    readonly property EscapeLayer _selectionLayer: EscapeLayer {
        id: selectionLayer
        owner: root
        active: root.selecting
        onEscaped: root.clearSelection()
    }

    component SortCell: DSortHeaderCell {
        property string key: ""
        active: root.sortKey === key
        descending: root.descending
        onSortRequested: root.sortRequested(key)
    }

    // the grip between a header cell and the next one; its parent is the cell
    component ColumnHandle: MouseArea {
        id: handle
        // the header row, which knows the cells
        required property var strip
        // index of the column on its start side
        property int column: 0
        property real startX: 0
        property var cols: []
        readonly property real dir: I18n.isRtl ? -1 : 1

        anchors.left: parent.right
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        width: Theme.spacingM
        hoverEnabled: true
        preventStealing: true
        cursorShape: Qt.SplitHCursor
        Accessible.role: Accessible.Grip
        Accessible.name: I18n.tr("Resize column", "track list column border handle")
        onPressed: mouse => {
            cols = strip.measure();
            startX = mapToItem(root.view, mouse.x, 0).x;
        }
        onPositionChanged: mouse => {
            if (pressed)
                root.dragTo(cols, column, (mapToItem(root.view, mouse.x, 0).x - startX) * dir);
        }
        onReleased: root.endDrag()
        onCanceled: root.endDrag()
        onDoubleClicked: {
            root.draft = {};
            const sizes = {};
            sizes[strip.lineAt(column)] = 1;
            sizes[strip.lineAt(column + 1)] = 1;
            root.columnsResized(sizes);
        }

        Rectangle {
            anchors.centerIn: parent
            width: Theme.groupedListGap
            height: parent.height
            radius: Theme.fullRadius(width, height)
            color: Theme.primary
            visible: handle.pressed || handle.containsMouse
        }
    }

    DListView {
        id: list
        anchors.fill: parent
        clip: true
        reuseItems: true
        spacing: Theme.groupedListGap
        bottomMargin: PlayerMetrics.pagePadding + (root.selecting ? selectionBar.height + Theme.spacingL : 0)
        // not the array: Qt copies an array model item by item (a quarter second at 100k tracks), and a re-sorted
        // list of the same length keeps its rows
        model: RowModel {
            id: rowModel
            rows: root.rowsReady ? root.shownTracks.length : 0
            groups: root.sectionNames.length > 0 ? root.sectionNames : root.sectionProperty === "" ? [] : root.shownTracks.map(t => String(t[root.sectionProperty] ?? ""))
        }
        displaced: DListMotion.Displaced {
            active: root.rowEdit
        }
        move: DListMotion.Move {
            active: root.rowEdit
        }
        add: DListMotion.Add {
            active: root.rowEdit
        }
        remove: DListMotion.Remove {
            active: root.rowEdit
        }
        // unset, the view makes the first row current as rows arrive, and that row takes the focus
        currentIndex: -1
        readonly property PageScroll _scroll: PageScroll {
            view: list
        }
        onAtYEndChanged: {
            if (atYEnd && count > 0)
                root.endReached();
        }
        // a footer, not bottomMargin: the view's wheel stops at the content's end and never reaches a margin
        footer: Column {
            width: list.width

            Loader {
                width: parent.width
                sourceComponent: root.footer
            }

            Item {
                width: parent.width
                height: root.bottomInset
            }
        }
        header: Column {
            width: list.width

            Loader {
                width: parent.width
                sourceComponent: root.header
            }

            // mirrors TrackRow's wide layout; built only with columns, and with the rows
            Loader {
                width: parent?.width ?? 0
                active: root.rowsReady && root.columns && root.tracks.length > 0
                visible: active
                sourceComponent: columnHeader
            }

            Item {
                width: parent.width
                height: root.sortHidden ? hiddenSort.height + Theme.spacingXS : 0
                visible: root.sortHidden

                SortCell {
                    id: hiddenSort
                    anchors.right: parent.right
                    anchors.rightMargin: Theme.spacingL
                    label: UiConfig.sortLabel(root.sortKey, root.lineOptions)
                    key: root.sortKey
                }
            }

            // keeps the first row off the header
            Item {
                width: 1
                height: root.rowsReady && root.columns && root.tracks.length > 0 ? Theme.spacingXS : 0
            }
        }

        Component {
            id: columnHeader

            Item {
                implicitHeight: header.implicitHeight

                // the header's row end mirrors the rows' (same hover buttons and slots)
                TrackMenu {
                    id: headerActions
                    tracks: root.tracks.length > 0 ? [root.tracks[0]] : []
                    playlistId: root.playlistId
                }

                RowLayout {
                    id: header
                    width: parent.width
                    spacing: Theme.spacingM

                    Binding {
                        target: root
                        property: "endWidth"
                        value: headerEnd.implicitWidth
                    }

                    // the resizable columns, title first, as the drag math wants them
                    function lineAt(k) {
                        return k === 0 ? "title" : root.columnList[k - 1].line;
                    }

                    function measure() {
                        const cells = [titleCell].concat(root.columnList.map((_, i) => columnRepeater.itemAt(i)));
                        return cells.map((cell, k) => {
                            const line = lineAt(k);
                            const spec = k === 0 ? null : root.columnList[k - 1];
                            const size = Layouts.columnSize(root.columnOptions, line);
                            return {
                                "line": line,
                                "fill": k === 0 || spec.weight !== undefined,
                                "size": size,
                                "base": (k === 0 ? root.titleWeight : spec.weight ?? spec.natural) / size,
                                "px": cell.width,
                                "min": k === 0 ? PlayerMetrics.columnTitleMinWidth : spec.min
                            };
                        });
                    }

                    Item {
                        visible: root.orderKey === ""
                        Layout.leftMargin: Theme.spacingL
                        Layout.preferredWidth: root.showArt ? PlayerMetrics.rowArtSize : PlayerMetrics.columnNumberWidth
                    }

                    // the sign stands centred over the numbers, its sort arrow after it
                    Item {
                        visible: root.orderKey !== ""
                        Layout.leftMargin: Theme.spacingL
                        Layout.preferredWidth: PlayerMetrics.columnNumberWidth
                        Layout.preferredHeight: orderCell.height

                        SortCell {
                            id: orderCell
                            x: Math.round((parent.width - orderSign.advanceWidth) / 2)
                            width: Math.ceil(orderSign.advanceWidth) + Theme.iconSizeSmall + Theme.spacingXS
                            label: I18n.tr("#", "track list column: the position in a playlist")
                            key: root.orderKey
                        }

                        TextMetrics {
                            id: orderSign
                            font.pixelSize: Theme.fontSizeSmall
                            font.weight: Theme.fontWeightMedium
                            text: orderCell.label
                        }
                    }

                    // the covers' place, where the number stands before them
                    Item {
                        visible: root.orderKey !== "" && root.showArt
                        Layout.preferredWidth: PlayerMetrics.rowArtSize
                    }

                    SortCell {
                        id: titleCell
                        Layout.fillWidth: true
                        Layout.preferredWidth: root.titleWeight
                        Layout.minimumWidth: PlayerMetrics.columnTitleMinWidth
                        label: UiConfig.sortLabel("title")
                        key: root.titleSort

                        ColumnHandle {
                            strip: header
                            visible: root.columnList.length > 0
                            column: 0
                        }
                    }

                    Repeater {
                        id: columnRepeater
                        // a count, so a drag that changes the widths keeps the cells (and the handle being dragged)
                        model: root.columnList.length

                        SortCell {
                            required property int index
                            readonly property var modelData: root.columnList[index] ?? ({})
                            Layout.preferredWidth: modelData.width ?? 0
                            label: modelData.label ?? ""
                            key: modelData.sort ?? ""

                            // the last column borders the length slot, which has no handle
                            ColumnHandle {
                                strip: header
                                visible: parent.index < root.columnList.length - 1
                                column: parent.index + 1
                            }
                        }
                    }

                    RowEnd {
                        id: headerEnd
                        Layout.rightMargin: Theme.spacingS
                        actions: headerActions
                        item: root.tracks[0] ?? null
                        libraryWidth: root.libraryWidth
                        reservedMarks: root.reservedMarks
                        overlayHover: true
                        timeWidth: root.timeWidth
                        timeHeader: Component {
                            // the cell's arrow reaches out of the slot, over the header's empty end
                            Item {
                                width: root.timeWidth
                                height: timeCell.height

                                SortCell {
                                    id: timeCell
                                    anchors.right: parent.right
                                    label: UiConfig.sortLabel("duration")
                                    key: "duration"
                                    align: Text.AlignRight
                                }
                            }
                        }
                    }
                }
            }
        }

        section.property: root.sectioned ? "group" : ""
        // without a section property a count model would still get a header per row
        section.delegate: root.sectioned ? sectionHeader : null

        Component {
            id: sectionHeader

            StyledText {
                required property string section
                width: list.width
                topPadding: Theme.spacingL
                bottomPadding: Theme.spacingS
                text: section
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: Theme.primary
            }
        }

        delegate: TrackRow {
            id: row
            required property int index
            readonly property var live: root.shownTracks[index]
            // a removed row (index -1) keeps its track while it leaves; a shorter list reaches the rows a moment before
            // the count drops and the extra rows go
            property var held: root.vanishing
            readonly property var modelData: live ?? held
            onLiveChanged: {
                if (live !== undefined)
                    held = live;
            }
            // DListView hides removed rows, also while their remove transition runs
            property bool leaving: false
            ListView.onRemove: leaving = list.remove.enabled
            // a row pooled after its remove transition would otherwise stay, transparent but clickable
            ListView.onPooled: {
                leaving = false;
                visible = false;
                // the view can release a far scrolled row, which would strand the drag
                if (reordering)
                    root.endReorder(false);
            }
            // the remove transition left it at the end edge
            ListView.onReused: x = 0
            onVisibleChanged: {
                if (leaving && !visible && opacity > 0)
                    visible = true;
            }
            Component.onCompleted: {
                if (!root.rowEdit)
                    list.fadeIn(row, index);
            }
            readonly property bool inSelection: root.selectedSet[index] === true
            width: list.width
            z: reordering ? 2 : 1
            // the model only moves a row between slots; this keeps it under the pointer on the way
            transform: Translate {
                y: row.reordering ? root.dragY - root.dragGrab - row.y : 0
            }
            reorderable: root.reorderable
            reordering: root.dragFrom >= 0 && root.dragAt === index
            canMoveUp: index > 0
            canMoveDown: index < root.tracks.length - 1
            onReorderStarted: position => {
                root.dragY = position.y;
                root.dragGrab = position.y - row.y;
                root.dragFrom = index;
                root.dragAt = index;
            }
            onReorderMoved: position => {
                root.dragY = position.y;
                root.previewMove(root.dragIndex());
            }
            onReorderFinished: root.endReorder(true)
            onReorderCanceled: root.endReorder(false)
            onMoveRequested: delta => root.moveRequested(index, index + delta)
            track: CatalogService.withMarks(modelData)
            rank: root.orderKey !== "" && root.showArt ? (modelData.position ?? index) + 1 : 0
            plainRank: true
            number: root.ranked ? index + 1 : root.numbered ? (modelData.position !== undefined ? modelData.position + 1 : modelData.number ?? index + 1) : 0
            showArt: root.showArt
            columns: root.columns
            libraryWidth: root.libraryWidth
            reservedMarks: root.reservedMarks
            compact: root.layout === "compact"
            lines: root.lines
            lineOptions: root.lineOptions
            sortKey: root.sortKey
            columnSpecs: root.columnList
            titleWeight: root.titleWeight
            timeWidth: root.timeWidth
            selecting: root.selecting
            selected: inSelection
            actionTracks: inSelection && root.selectedIndexes.length > 1 ? root.selectedTracks : [modelData]
            playlistId: root.playlistId
            playlistIndexes: inSelection && root.selectedIndexes.length > 1 ? root.selectedPositions : root.positionsOf([index])
            // sections (discs, days) each start a group of their own
            firstInGroup: index === 0 || ListView.section !== ListView.previousSection
            lastInGroup: index === root.tracks.length - 1 || ListView.section !== ListView.nextSection
            onActivated: {
                if (root.playsOne)
                    PlayerService.playTracks([modelData], 0, root.context);
                else if (root.partial)
                    root.playWholeRequested(modelData);
                else
                    PlayerService.playTracks(root.tracks, index, root.context);
            }
            selectable: true
            onSelectRequested: modifiers => root.select(index, modifiers)
            onSelectModeRequested: root.select(index, Qt.ControlModifier)
        }
    }

    SelectionBar {
        id: selectionBar
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingL + root.bottomInset
        width: Math.min(implicitWidth, parent.width - Theme.spacingL * 2)
        visible: root.selecting
        tracks: root.selectedTracks
        total: root.tracks.length
        playlistId: root.playlistId
        context: root.context
        onRemoveRequested: {
            Router.removeFromPlaylist(root.playlistId, root.selectedPositions);
            root.clearSelection();
        }
        onDone: root.clearSelection()
        onSelectAllRequested: root.selectAll()
    }
}
