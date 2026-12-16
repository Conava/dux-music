pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import qs.Modules.Settings
import "../Services/Catalog.js" as Catalog
import "Settings/SettingsSearch.js" as SettingsSearch
import "Settings/SettingsSearchIndex.js" as SettingsSearchIndex

// Search over every enabled library, the online ones included, and the settings. search/ sums up: the best match, then
// the groups by how well they fit (Catalog.orderSearchGroups), the libraries' and each online service's apart, Settings
// last. search/<group> lists one group of the libraries in full.
Item {
    id: root

    readonly property var options: UiConfig.pageOptions("search", "")
    readonly property bool editing: Router.editing
    readonly property var shownSections: (options.sections ?? []).filter(s => !s.hidden).map(s => s.type)
    readonly property string query: PlayerService.searchQuery.trim()
    readonly property bool queryLong: query.length >= PlayerMetrics.searchMinLength
    readonly property var results: Object.assign({}, PlayerService.searchResults, {
        "playlists": queryLong ? Catalog.filterText(PlayerService.playlists, query) : []
    })
    readonly property var tracks: results.tracks ?? []

    readonly property var groupIds: ["tracks", "albums", "artists", "playlists", "settings"]
    // "" for the summary
    readonly property string group: Router.page === "search" && groupIds.indexOf(Router.itemId) >= 0 ? Router.itemId : ""
    readonly property bool full: group !== ""
    readonly property int summaryCount: 5
    // "catalog" only switches the online results on. A group's id is its kind, with "@library" for an online one.
    readonly property var groupOrder: {
        if (full)
            return [group];
        const kinds = shownSections.filter(s => s !== "catalog");
        const groups = [];
        for (const kind of kinds) {
            groups.push({
                "id": kind,
                "kind": kind,
                "online": false,
                "items": listOf(kind)
            });
            for (const lib of onlineLibraries)
                groups.push({
                    "id": kind + "@" + lib,
                    "kind": kind,
                    "online": true,
                    "items": listOf(kind + "@" + lib)
                });
        }
        return ["top"].concat(Catalog.orderSearchGroups(groups, query, topResult?.kind ?? ""), ["settings"]);
    }

    readonly property real topArtSize: 120
    readonly property real topArtCompactSize: 90
    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property bool compact: countWidth.width < PlayerMetrics.compactBreakpoint

    // the best match, whichever kind it is, from the libraries or, when it fits better, online; ties go to the artist,
    // then the album, the playlist, the track. A service's playlists are other people's and never the best match.
    readonly property var topResult: {
        const own = bestMatch(results);
        const found = bestMatch({
            "artists": onlineOf("artists"),
            "albums": onlineOf("albums"),
            "tracks": onlineOf("tracks")
        });
        return found !== null && (own === null || found.score > own.score) ? found : own;
    }

    // the settings window's index, as its own search reads it
    readonly property var settingsEntries: SettingsSearchIndex.entries.map(e => ({
                "page": e.page,
                "pageLabel": tabOf(e.page).label,
                "title": translated(e.title),
                "section": e.section ? translated(e.section) : "",
                "text": (e.text ?? []).map(translated).join(" "),
                "keywords": e.keywords ?? ""
            }))
    readonly property var settingsResults: queryLong ? SettingsSearch.search(settingsEntries, query) : []

    // online libraries are searched apart from the local ones, once typing has paused
    readonly property var catalogLibraries: OnlineCatalogService.catalogLibraries
    readonly property bool catalogActive: catalogLibraries.length > 0 && queryLong && shownSections.indexOf("catalog") >= 0
    property var catalogResults: []
    property bool catalogLoading: false
    // a reply for text typed since is dropped
    property int _catalogTicket: 0
    readonly property var catalogFailed: catalogActive ? catalogResults.filter(r => r.error !== undefined) : []
    // what the loading line and the failed libraries under the results say
    readonly property bool catalogNoted: catalogActive && group !== "settings" && (catalogLoading || catalogFailed.length > 0)
    readonly property var onlineLibraries: catalogActive ? catalogResults.filter(r => r.error === undefined).map(r => r.library) : []

    // what the hint says "Nothing matches" about: nothing came, and nothing is still on its way or failed
    readonly property bool empty: !catalogNoted && (full ? listOf(group).length === 0 : topResult === null && settingsResults.length === 0)

    // the libraries' track rows shown: a few on the summary, all on the Tracks page
    readonly property var listedTracks: full ? (group === "tracks" ? tracks : []) : tracks.slice(0, summaryCount)
    property var selectedIndexes: []
    property int anchorIndex: -1
    readonly property bool selecting: selectedIndexes.length > 0
    readonly property var selectedSet: {
        const set = {};
        for (const i of selectedIndexes)
            set[i] = true;
        return set;
    }
    readonly property var selectedTracks: selectedIndexes.slice().sort((a, b) => a - b).map(i => listedTracks[i]).filter(t => t !== undefined)

    // what Down and Enter in a search field reach, while this page is the one showing
    readonly property bool shown: visible && enabled
    onShownChanged: {
        claim();
        cancelMove();
    }

    // the results are for the text as typed, not the text before the search delay
    readonly property bool resultsCurrent: PlayerService.searchResultsCurrent
    readonly property bool searchDone: PlayerService.searchDone
    // Down or Enter before the results for the typed text came; more typing drops it
    property bool _focusWhenDone: false
    readonly property string typed: PlayerService.searchQuery
    onTypedChanged: cancelMove()
    onSearchDoneChanged: Qt.callLater(_pendingMove)
    onCatalogLoadingChanged: Qt.callLater(_pendingMove)

    readonly property Item focusItem: Window.activeFocusItem
    readonly property bool resultFocused: shown && lineOf(focusItem) !== null
    onQueryChanged: scheduleCatalog()
    onCatalogActiveChanged: scheduleCatalog()
    Component.onCompleted: {
        claim();
        scheduleCatalog();
    }
    Component.onDestruction: {
        if (Router.searchResults === root)
            Router.searchResults = null;
    }

    // an index pair: [source, context] for I18n.tr, or [text, ""] for a brand name
    function translated(pair) {
        return pair[1] === "" ? pair[0] : I18n.tr(pair[0], pair[1]);
    }

    function tabOf(id) {
        return SettingsTabs.tabs.find(t => t.id === id) ?? SettingsTabs.tabs[0];
    }

    function groupLabel(id) {
        return id === "settings" ? I18n.tr("Settings", "the settings window") : UiConfig.typeLabel(id);
    }

    // the best match of one source's kinds, or null
    function bestMatch(source) {
        let best = null;
        for (const kind of ["artists", "albums", "playlists", "tracks"]) {
            if (shownSections.indexOf(kind) < 0)
                continue;
            for (const item of source[kind] ?? []) {
                const score = Catalog.searchScore(item, kind, query);
                if (best === null || score > best.score)
                    best = {
                        "kind": kind,
                        "item": item,
                        "score": score
                    };
            }
        }
        return best;
    }

    // an online group's library, "" for a group of the libraries
    function onlineLibrary(id) {
        return id.split("@")[1] ?? "";
    }

    // one kind of every service's results. An artist or album the libraries hold too is left out: both open the same page.
    function onlineOf(kind, library) {
        const found = catalogActive ? catalogResults.filter(r => r.error === undefined && (library === undefined || r.library === library)).reduce((all, r) => all.concat(r[kind] ?? []), []) : [];
        return kind === "artists" || kind === "albums" ? Catalog.notIn(found, results[kind] ?? []) : found;
    }

    function listOf(id) {
        switch (id) {
        case "top":
            return topResult ? [topResult] : [];
        case "settings":
            return settingsResults;
        }
        return onlineLibrary(id) !== "" ? onlineOf(id.split("@")[0], onlineLibrary(id)) : results[id] ?? [];
    }

    function kindLabel(kind) {
        switch (kind) {
        case "artists":
            return I18n.tr("Artist", "kind of the top search result");
        case "albums":
            return I18n.tr("Album", "kind of the top search result");
        case "playlists":
            return I18n.tr("Playlist", "kind of the top search result");
        }
        return I18n.tr("Track", "kind of the top search result");
    }

    function topSubtitle(kind, item) {
        switch (kind) {
        case "artists":
            return Phrases.joinAll([item.albumCount > 0 ? Phrases.albums(item.albumCount) : "", item.trackCount > 0 ? Phrases.tracks(item.trackCount) : ""]);
        case "albums":
            return Phrases.joinAll([item.artist, item.year > 0 ? String(item.year) : ""]);
        case "playlists":
            return item.trackCount > 0 ? Phrases.tracks(item.trackCount) : "";
        }
        return Phrases.joinAll([item.artist, item.album]);
    }

    // a click on the top result: the page of an album, artist or playlist; a track plays
    function openTop() {
        const top = topResult;
        switch (top?.kind) {
        case undefined:
            return;
        case "artists":
            Router.openItem("artist", top.item);
            return;
        case "albums":
            Router.openItem("album", top.item);
            return;
        case "playlists":
            Router.openItem("playlist", top.item);
            return;
        }
        playTrack(top.item);
    }

    function playTop() {
        const top = topResult;
        switch (top?.kind) {
        case undefined:
            return;
        case "artists":
            PlayerService.playArtist(top.item, false);
            return;
        case "albums":
            if (top.item.live)
                PlayerService.playLive("album", top.item, false);
            else
                PlayerService.playAlbum(top.item.id, false);
            return;
        case "playlists":
            if (top.item.live)
                PlayerService.playLive("playlist", top.item, false);
            else
                PlayerService.playPlaylist(top.item.id, false);
            return;
        }
        playTrack(top.item);
    }

    // a row's modelData is a copy of the track, so it is found by library and id; an online track queues the tracks
    // its library found
    function playTrack(track) {
        const queue = track.live ? onlineOf("tracks", track.library) : tracks;
        const at = queue.findIndex(t => t.library === track.library && t.id === track.id);
        PlayerService.playTracks(PlayerService.refsOf(queue), Math.max(0, at), {
            "type": "search"
        });
    }

    function scheduleCatalog() {
        _catalogTicket++;
        catalogTimer.stop();
        catalogLoading = catalogActive;
        if (!catalogActive)
            catalogResults = [];
        else
            catalogTimer.restart();
    }

    function askCatalog() {
        const ticket = _catalogTicket;
        OnlineCatalogService.search(query, reply => {
            if (ticket !== root._catalogTicket)
                return;
            root.catalogLoading = false;
            root.catalogResults = reply.error !== undefined ? root.catalogLibraries.map(l => ({
                        "library": l.id,
                        "error": reply.error
                    })) : reply;
        });
    }

    function catalogFailedText(entry) {
        return I18n.tr("Couldn't search %1", "toast when searching a library fails, %1 is the library").arg(CatalogService.libraryName(entry.library));
    }

    function claim() {
        if (shown)
            Router.searchResults = root;
        else if (Router.searchResults === root)
            Router.searchResults = null;
    }

    // The keyboard's lines through the results, top to bottom: the top result card, each track or settings row, each
    // line of tiles. Left and Right move within a line, Up and Down between them.
    function lines(): var {
        let all = [];
        for (let i = 0; i < groupRepeater.count; i++) {
            const shownGroup = groupRepeater.itemAt(i) as ResultGroup;
            if (shownGroup?.visible)
                all = all.concat(shownGroup.lines());
        }
        return all;
    }

    // the line holding item or one of its ancestors, with that entry; null outside the results
    function lineOf(item: Item): var {
        if (!item)
            return null;
        const all = lines();
        for (let up = item; up; up = up.parent) {
            for (const line of all) {
                if (line.indexOf(up) >= 0)
                    return {
                        "line": all.indexOf(line),
                        "entry": up,
                        "lines": all
                    };
            }
        }
        return null;
    }

    function _centre(item: Item): real {
        return item.mapToItem(column, item.width / 2, 0).x;
    }

    // the entry of line whose centre is nearest x; side -1 or 1 takes only entries on that side
    function _nearest(line, x: real, side: int): Item {
        let best = null;
        let bestGap = Infinity;
        for (const entry of line) {
            const offset = _centre(entry) - x;
            if (side !== 0 && Math.sign(offset) !== side)
                continue;
            if (Math.abs(offset) < bestGap) {
                best = entry;
                bestGap = Math.abs(offset);
            }
        }
        return best;
    }

    function _focus(item: Item) {
        item.forceActiveFocus(Qt.TabFocusReason);
        const top = item.mapToItem(flick.contentItem, 0, 0).y;
        if (top < flick.contentY)
            flick.contentY = Math.max(flick.originY, top - Theme.spacingL);
        else if (top + item.height > flick.contentY + flick.height)
            flick.contentY = top + item.height - flick.height + Theme.spacingL;
    }

    function _focusFirst(): bool {
        const first = lines()[0]?.[0] ?? null;
        if (first)
            _focus(first);
        return first !== null;
    }

    // Down or Enter in a search field: the first result now, or once the results for the typed text are in.
    // false when there is nothing to wait for, so Down goes on to the field.
    function enterResults(): bool {
        if (resultsCurrent && _focusFirst())
            return true;
        if (searchDone && !catalogLoading)
            return false;
        _focusWhenDone = true;
        return true;
    }

    function _pendingMove() {
        if (!_focusWhenDone || !searchDone)
            return;
        if (_focusFirst() || !catalogLoading)
            _focusWhenDone = false;
    }

    function cancelMove() {
        _focusWhenDone = false;
    }

    // an arrow on a result; false when the focus isn't on one
    function moveFocus(key: int): bool {
        const at = lineOf(focusItem);
        if (!at)
            return false;
        const x = _centre(at.entry);
        let target = null;
        switch (key) {
        case Qt.Key_Left:
            target = _nearest(at.lines[at.line], x, -1);
            break;
        case Qt.Key_Right:
            target = _nearest(at.lines[at.line], x, 1);
            break;
        case Qt.Key_Up:
            if (at.line === 0) {
                Router.pageSearch?.forceActiveFocus();
                return true;
            }
            target = _nearest(at.lines[at.line - 1], x, 0);
            break;
        case Qt.Key_Down:
            target = _nearest(at.lines[at.line + 1] ?? [], x, 0);
            break;
        }
        if (target)
            _focus(target);
        return true;
    }

    Keys.onPressed: event => {
        if ([Qt.Key_Left, Qt.Key_Right, Qt.Key_Up, Qt.Key_Down].indexOf(event.key) >= 0 && event.modifiers === Qt.NoModifier)
            event.accepted = moveFocus(event.key);
    }

    readonly property EscapeLayer _resultLayer: EscapeLayer {
        owner: root
        active: root.resultFocused
        onEscaped: Router.pageSearch?.forceActiveFocus()
    }

    // new results are a new list
    onListedTracksChanged: clearSelection()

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
        selectedIndexes = listedTracks.map((_, i) => i);
        selectionLayer.raise();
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

    PageHeader {
        id: header
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: root.full ? root.groupLabel(root.group) : root.editing ? UiConfig.pageKindLabel("search") : UiConfig.pageLabel("search")
        subtitle: root.full && root.query !== "" ? I18n.tr("Results for \"%1\"", "search group page subtitle, %1 is the query").arg(root.query) : ""
        // the summary is a top-level destination, like the navigation pages
        showBack: root.full
        editable: !root.full
        editing: root.editing
        onEditRequested: Router.editing = true
        onDone: Router.editing = false
        onResetRequested: (editorLoader.item as PageEditor)?.reset()
    }

    // the shell's launcher search: a pill on the chip surface, large text, the search icon and a clear button
    ScopedSearch {
        id: field
        anchors.top: header.bottom
        anchors.left: parent.left
        anchors.leftMargin: PlayerMetrics.pagePadding
        width: Math.min(parent.width - PlayerMetrics.pagePadding * 2, SettingsMetrics.contentMaxWidth)
        height: visible ? Theme.listItemHeight : 0
        visible: !Router.headerSearchField
        font.pixelSize: Theme.fontSizeLarge
        placeholderText: I18n.tr("Search albums, artists and tracks", "search field placeholder")
        text: PlayerService.searchQuery
        onTextChanged: PlayerService.search(text)
        Component.onCompleted: {
            if (visible)
                forceActiveFocus();
        }
        // Hiding clears the focus after `visible` is already false, so remember it while shown.
        property bool hadFocus: false
        onInputFocusedChanged: {
            if (visible)
                hadFocus = inputFocused;
        }
        // widened while typing: the header's field shows in its place and takes over
        onVisibleChanged: {
            if (visible || !hadFocus)
                return;
            hadFocus = false;
            Qt.callLater(() => {
                if (Router.headerSearchField && Router.page === "search")
                    Router.pageSearch?.forceActiveFocus();
            });
        }
    }

    // built only while editing
    Loader {
        id: editorLoader
        anchors.top: field.bottom
        anchors.topMargin: active ? Theme.spacingL : 0
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        // a Loader keeps its last size after unloading
        height: (item as PageEditor)?.implicitHeight ?? 0
        active: root.editing

        sourceComponent: PageEditor {
            id: editor
            sheetHost: root
            kind: "search"
            type: "tracks"
            itemType: "track"
        }
    }

    DFlickable {
        id: flick
        readonly property PageScroll _scroll: PageScroll {
            view: flick
        }
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: editorLoader.bottom
        anchors.bottom: parent.bottom
        anchors.topMargin: Theme.spacingL
        contentHeight: column.height + PlayerMetrics.pagePadding + Router.pageEndInset + (root.selecting ? selectionBar.height + Theme.spacingL : 0)
        contentWidth: width
        clip: true

        Column {
            id: column
            x: PlayerMetrics.pagePadding
            width: parent.width - PlayerMetrics.pagePadding * 2
            spacing: PlayerMetrics.sectionSpacing

            StyledText {
                width: parent.width
                visible: root.empty
                text: root.query === "" ? I18n.tr("Search all enabled libraries.", "search page hint") : I18n.tr("Nothing matches \"%1\".", "search page empty result").arg(PlayerService.searchQuery)
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                horizontalAlignment: Text.AlignHCenter
            }

            Repeater {
                id: groupRepeater
                model: ScriptModel {
                    values: root.groupOrder
                }

                ResultGroup {}
            }

            Column {
                id: catalogNote
                objectName: "searchCatalogNote"
                width: parent.width
                visible: root.catalogNoted
                spacing: Theme.spacingS

                Row {
                    visible: root.catalogLoading
                    spacing: Theme.spacingM

                    DLoadingIndicator {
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

                Repeater {
                    model: root.catalogLoading ? [] : root.catalogFailed

                    StyledText {
                        required property var modelData
                        width: catalogNote.width
                        text: root.catalogFailedText(modelData)
                        font.pixelSize: Theme.fontSizeMedium
                        color: Theme.surfaceVariantText
                        horizontalAlignment: Text.AlignLeft
                    }
                }
            }

            SettingsLink {
                width: parent.width
                visible: !root.full && root.query === "" && Router.settingsFromSearch
            }
        }
    }

    Timer {
        id: catalogTimer
        interval: PlayerMetrics.catalogSearchDelay
        onTriggered: root.askCatalog()
    }

    // One group: its title, a link to all of it, and its entries. "top" is the top result card.
    component ResultGroup: Column {
        id: resultGroup

        required property string modelData
        readonly property string searchGroup: modelData.split("@")[0]
        readonly property string online: root.onlineLibrary(modelData)
        readonly property var list: root.listOf(modelData)
        readonly property bool tiles: ["albums", "artists", "playlists"].indexOf(searchGroup) >= 0
        readonly property real tileWidth: PlayerMetrics.shelfArtSize + PlayerMetrics.tileInset * 2
        // the tiles of one line on the summary
        readonly property CountWidth countWidth: CountWidth {
            item: resultGroup
        }
        readonly property int tilesFit: Math.max(1, Math.floor((countWidth.width + PlayerMetrics.tileInset * 2 + Theme.spacingXS) / (tileWidth + Theme.spacingXS)))
        readonly property var shownList: root.full ? list : list.slice(0, tiles ? Math.min(tilesFit, root.summaryCount) : root.summaryCount)

        function itemsOf(repeater: Repeater): var {
            const items = [];
            for (let i = 0; i < repeater.count; i++) {
                const item = repeater.itemAt(i);
                if (item?.visible)
                    items.push(item);
            }
            return items;
        }

        // see root.lines()
        function lines(): var {
            switch (searchGroup) {
            case "top":
                return topLoader.item ? [[topLoader.item]] : [];
            case "settings":
                return itemsOf(settingsRows).map(row => [row]);
            case "tracks":
                return itemsOf(trackRows).concat(itemsOf(onlineTrackRows)).map(row => [row]);
            }
            // one line on the summary, the grid's rows on the group's page
            const rows = [];
            for (const tile of itemsOf(tileRepeater)) {
                const last = rows[rows.length - 1];
                if (last && last[0].y === tile.y)
                    last.push(tile);
                else
                    rows.push([tile]);
            }
            return rows;
        }

        width: column.width
        spacing: Theme.spacingS
        visible: list.length > 0

        ShelfHeader {
            visible: !root.full && resultGroup.searchGroup !== "top"
            title: root.groupLabel(resultGroup.searchGroup)
            seeAll: resultGroup.online !== "" ? ["catalogSearch", resultGroup.online + "/" + resultGroup.searchGroup] : ["search", resultGroup.searchGroup]
            tagText: resultGroup.online !== "" ? CatalogService.libraryName(resultGroup.online) : ""
            tagIcon: OnlineCatalogService.serviceIcon
        }

        Loader {
            id: topLoader
            width: parent.width
            active: resultGroup.searchGroup === "top" && root.topResult !== null
            visible: active
            sourceComponent: TopResult {}
        }

        Column {
            width: parent.width
            visible: resultGroup.searchGroup === "tracks"
            spacing: Theme.groupedListGap

            Repeater {
                id: trackRows
                model: resultGroup.modelData === "tracks" ? root.listedTracks : []

                TrackRow {
                    required property var modelData
                    required property int index
                    readonly property bool inSelection: root.selectedSet[index] === true
                    objectName: "searchTrackRow"
                    width: resultGroup.width
                    track: modelData
                    showArt: true
                    lines: root.options.lines
                    lineOptions: root.options.lineOptions ?? ({})
                    selecting: root.selecting
                    selected: inSelection
                    actionTracks: inSelection && root.selectedIndexes.length > 1 ? root.selectedTracks : [modelData]
                    firstInGroup: index === 0
                    lastInGroup: index === root.listedTracks.length - 1
                    onActivated: root.playTrack(modelData)
                    onSelectRequested: modifiers => root.select(index, modifiers)
                }
            }

            // no selection on these rows: the bar acts on library tracks
            Repeater {
                id: onlineTrackRows
                model: resultGroup.online !== "" && resultGroup.searchGroup === "tracks" ? resultGroup.shownList : []

                TrackRow {
                    required property var modelData
                    required property int index
                    objectName: "searchOnlineTrackRow"
                    width: resultGroup.width
                    track: modelData
                    showArt: true
                    lines: root.options.lines
                    lineOptions: root.options.lineOptions ?? ({})
                    firstInGroup: index === 0
                    lastInGroup: index === resultGroup.shownList.length - 1
                    onActivated: root.playTrack(modelData)
                }
            }
        }

        // one line that fits the width on the summary, a grid on the group's page
        Flow {
            x: -PlayerMetrics.tileInset
            width: parent.width + PlayerMetrics.tileInset * 2
            visible: resultGroup.tiles
            spacing: Theme.spacingXS

            Repeater {
                id: tileRepeater
                model: resultGroup.tiles ? resultGroup.shownList : []

                MediaTile {
                    required property var modelData
                    readonly property var tileOptions: UiConfig.pageOptions(resultGroup.searchGroup, "")
                    width: resultGroup.tileWidth
                    kind: resultGroup.searchGroup.slice(0, -1)
                    item: modelData
                    lines: tileOptions.lines
                    lineOptions: tileOptions.lineOptions ?? ({})
                    // an online group names its service in the title
                    showLibrary: resultGroup.online === ""
                }
            }
        }

        // the way on to each online library's own search for this group
        Repeater {
            model: root.full && resultGroup.searchGroup !== "settings" && resultGroup.searchGroup !== "top" && root.catalogActive ? root.catalogResults.filter(r => r.error === undefined) : []

            DButton {
                required property var modelData
                objectName: "searchOnlineMore"
                text: I18n.tr("Search in %1", "a page's own search field, %1 is the page, playlist or artist").arg(CatalogService.libraryName(modelData.library))
                variant: "text"
                onClicked: Router.go("catalogSearch", modelData.library + "/" + resultGroup.searchGroup)
            }
        }

        Column {
            width: parent.width
            visible: resultGroup.searchGroup === "settings"
            spacing: Theme.groupedListGap

            Repeater {
                id: settingsRows
                model: resultGroup.searchGroup === "settings" ? resultGroup.shownList : []

                SettingsResult {
                    required property var modelData
                    required property int index
                    width: resultGroup.width
                    entry: modelData
                    firstInGroup: index === 0
                    lastInGroup: index === resultGroup.shownList.length - 1
                }
            }
        }
    }

    // Settings itself, for a layout with no other way into it
    component SettingsLink: DListItem {
        id: link

        objectName: "searchSettingsLink"
        implicitHeight: PlayerMetrics.listRowHeight
        surfaceColor: PlayerMetrics.listRowColor
        Accessible.name: label.text
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true
        onClicked: Router.openSettings("")

        Rectangle {
            id: linkBadge
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            width: PlayerMetrics.rowArtSize
            height: width
            radius: Theme.fullRadius(width, height)
            color: Theme.secondaryContainer

            DIcon {
                anchors.centerIn: parent
                name: "settings"
                size: Theme.iconSize
                color: Theme.onSecondaryContainer
            }
        }

        StyledText {
            id: label
            anchors.left: linkBadge.right
            anchors.leftMargin: Theme.spacingL
            anchors.right: linkChevron.left
            anchors.rightMargin: Theme.spacingM
            anchors.verticalCenter: parent.verticalCenter
            text: I18n.tr("Settings", "the settings window")
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: link.contentColor
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignLeft
        }

        DIcon {
            id: linkChevron
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            name: "chevron_right"
            rotation: I18n.isRtl ? 180 : 0
            size: Theme.iconSize
            color: link.supportingContentColor
        }
    }

    // the best music match: large art, its kind, title and facts, and Play
    component TopResult: StyledButton {
        id: topCard

        readonly property var best: root.topResult
        readonly property string kind: best?.kind ?? ""
        readonly property var item: best?.item ?? null
        readonly property string title: item?.title ?? item?.name ?? ""
        readonly property real artSize: root.compact ? root.topArtCompactSize : root.topArtSize

        objectName: "searchTop"
        height: artSize + Theme.spacingL * 2
        radius: Theme.cornerRadiusXL
        color: PlayerMetrics.listRowColor
        Accessible.name: Phrases.named(title, root.kindLabel(kind))
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true
        onClicked: root.openTop()

        StateLayer {
            anchors.margins: feedback.inset
            control: topCard
            stateColor: Theme.onSurface
        }

        DPressFeedback {
            id: feedback
            control: topCard
        }

        MediaArt {
            id: topArt
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            width: topCard.artSize
            height: width
            stack: "end"
            kind: topCard.kind.slice(0, -1)
            item: topCard.item
            radius: Theme.cornerRadiusL
        }

        Column {
            anchors.left: topArt.right
            anchors.leftMargin: root.compact ? Theme.spacingL : Theme.spacingXL
            anchors.right: playButton.left
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingXS

            StyledText {
                width: parent.width
                text: root.kindLabel(topCard.kind)
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: Theme.primary
                elide: Text.ElideRight
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                objectName: "searchTopTitle"
                width: parent.width
                text: topCard.title
                font.pixelSize: root.compact ? Theme.fontSizeXLarge : Theme.fontSizeXXLarge
                font.weight: Theme.fontWeightMedium
                color: Theme.surfaceText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                width: parent.width
                visible: text !== ""
                text: topCard.item ? root.topSubtitle(topCard.kind, topCard.item) : ""
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        DButton {
            id: playButton
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            text: I18n.tr("Play", "button that starts playback")
            iconName: "play_arrow"
            onClicked: root.playTop()
        }
    }

    // a setting: its page's icon, its title and where it is; opens the settings window at that row
    component SettingsResult: DListItem {
        id: settingsRow

        required property var entry
        readonly property var tab: root.tabOf(entry.page)
        readonly property string place: Phrases.joinAll([tab.label, entry.section ?? ""])

        objectName: "searchSettingsRow"
        implicitHeight: PlayerMetrics.listRowTwoLineHeight
        surfaceColor: PlayerMetrics.listRowColor
        Accessible.name: Phrases.named(entry.title, place)
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true
        onClicked: Router.openSettingsAt(entry)

        Rectangle {
            id: badge
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            width: PlayerMetrics.rowArtSize
            height: width
            radius: Theme.fullRadius(width, height)
            color: Theme.secondaryContainer

            DIcon {
                anchors.centerIn: parent
                name: settingsRow.tab.icon
                size: Theme.iconSize
                color: Theme.onSecondaryContainer
            }
        }

        Column {
            anchors.left: badge.right
            anchors.leftMargin: Theme.spacingL
            anchors.right: chevron.left
            anchors.rightMargin: Theme.spacingM
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingXXS

            StyledText {
                width: parent.width
                text: settingsRow.entry.title
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: settingsRow.contentColor
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                width: parent.width
                text: settingsRow.place
                font.pixelSize: Theme.fontSizeSmall
                color: settingsRow.supportingContentColor
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        DIcon {
            id: chevron
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            name: "chevron_right"
            rotation: I18n.isRtl ? 180 : 0
            size: Theme.iconSize
            color: settingsRow.supportingContentColor
        }
    }

    SelectionBar {
        id: selectionBar
        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingL + Router.pageEndInset
        width: Math.min(implicitWidth, parent.width - Theme.spacingL * 2)
        visible: root.selecting
        tracks: root.selectedTracks
        total: root.listedTracks.length
        context: ({
                "type": "search"
            })
        onDone: root.clearSelection()
        onSelectAllRequested: root.selectAll()
    }
}
