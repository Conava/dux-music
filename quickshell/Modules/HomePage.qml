pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Services/Catalog.js" as Catalog
import "../Common/ShelfDrag.js" as ShelfDrag

// Home: the user's shelves, the large search field among them. Edit mode frames each shelf with a bar to drag it,
// change what it is, set its layout and size, hide or remove it, and ends with a tile that adds one.
Item {
    id: root

    // a kept page stays built under other pages, whose pen must not put it in edit mode
    readonly property bool current: Router.page === "home"
    readonly property bool editing: Router.editing && current
    readonly property var shelves: UiConfig.surface("home").zones.shelves
    readonly property bool hasLibraries: CatalogService.libraries.length > 0
    // the shelves that read from the daemon ask only while Home is on screen; it stays built while hidden
    readonly property bool onScreen: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    readonly property var shown: shelves.filter(s => !s.hidden && UiConfig.isKnown(s.type))
    readonly property var sizes: ["s", "m", "l"]
    readonly property var columnOptions: ["one", "auto"]
    readonly property var entryCounts: ["normal", "all"]
    // the kind of library that brings the service shelves; null when the daemon offers none
    readonly property var sessionKind: OnlineCatalogService.sessionKinds[0] ?? null
    // a library of the kind exists, enabled or not; the card is for setting the service up, not for enabling it. One
    // without an account has no service shelves, so the card stays to log in.
    readonly property bool serviceAdded: sessionKind !== null && PlayerService.libraries.some(l => l.kind === sessionKind.kind && !l.anonymous)
    // the shown service shelves without a library share one setup card, drawn in place of the first of them; before the
    // daemon's library list arrives every shelf is unserved, so the card waits for it
    readonly property string cardShelf: sessionKind && CatalogService.librariesLoaded && !serviceAdded ? shown.find(s => unserved(s) && !isFeed(s) && !UiConfig.replacedByFeed(s, feedHolder))?.id ?? "" : ""
    readonly property string feedHolder: UiConfig.feedHolder(shelves)
    // those Home draws: what "YouTube Music home" replaces stays in the model, so the delegates aren't rebuilt
    readonly property var live: shown.filter(s => !UiConfig.replacedByFeed(s, feedHolder))

    RecommendationWatch {
        libraries: root.live.filter(s => s.type === "recommendation" || root.isFeed(s)).map(s => s.type === "recommendation" ? s.options.source : OnlineCatalogService.feedLibrary(s.options.source ?? ""))
        active: root.onScreen
    }

    Binding {
        target: RecommendationService
        property: "onHome"
        value: root.onScreen && root.live.some(s => s.type === "suggested")
    }

    // "YouTube Music home" also shows signed out, with what the library's page has then
    function unserved(shelf) {
        if (shelf.type !== "serviceShelf")
            return false;
        const source = shelf.options.source ?? "";
        // New releases and Trending also come from the Explore page of a library without an account
        if (Catalog.exploreEntries(shelf.options.shelf, null) !== null && OnlineCatalogService.exploreLibraries.some(l => l.id === source))
            return false;
        return (isFeed(shelf) ? OnlineCatalogService.feedLibrary(source) : OnlineCatalogService.homeShelfLibrary(source)) === "";
    }

    // everything an online library's page shows, one entry here
    function isFeed(shelf) {
        return shelf.type === "serviceShelf" && shelf.options.shelf === "feed";
    }

    function feedSections(library) {
        return Catalog.homeSections(OnlineCatalogService.homeShelfLibrary(library) !== library);
    }

    // what edit mode says about "YouTube Music home", which it shows no picture of: what it does, or why it shows nothing
    function feedLine(source) {
        const library = OnlineCatalogService.feedLibrary(source);
        // the titles are replaced with every answer, which the kept shelves alone don't announce
        const known = OnlineCatalogService.recommendationTitles ? OnlineCatalogService.knownRecommendations(library) : null;
        return Catalog.sectionsEmpty(feedSections(library), known, type => SettingsData.shelfKnownEmpty(library, type)) ? UiConfig.noDataHint(library) : UiConfig.feedNote;
    }

    // a service shelf without a library draws nothing unless it holds the card
    function drawsNothing(shelf) {
        return unserved(shelf) && shelf.id !== cardShelf;
    }

    function serviceName(shelf) {
        const library = shelf.type === "recommendation" ? shelf.options.source : OnlineCatalogService.homeShelfLibrary(shelf.options.source ?? "");
        return CatalogService.libraryName(library) || UiConfig.shelfSourceLabel(shelf.type);
    }

    function hasOptions(shelf) {
        return UiConfig.isKnown(shelf.type) && ["search", "continue", "genreChips", "statistics"].indexOf(shelf.type) < 0;
    }

    // Speed dial's size sets its rows; it has no carousel, grid or list
    function hasLayout(shelf) {
        return hasOptions(shelf) && shelf.type !== "speedDial" && UiConfig.shelfLayouts(shelf.type, shelf.options.shelf).length > 0;
    }

    function setShelves(list) {
        UiConfig.setSurface("home", {
            "zones": {
                "shelves": list
            }
        });
    }

    function patchShelf(index, patch) {
        setShelves(shelves.map((s, i) => i === index ? Object.assign({}, s, patch) : s));
    }

    function setOption(index, key, value) {
        const options = Object.assign({}, shelves[index].options);
        options[key] = value;
        patchShelf(index, {
            "options": options
        });
    }

    function removeUnserved() {
        const before = UiConfig.surface("home");
        const name = root.sessionKind?.defaultName ?? "";
        setShelves(shelves.filter(s => !unserved(s)));
        Router.offerUndo(I18n.tr("Removed \"%1\" from home", "toast after removing a home shelf").arg(name), () => UiConfig.setSurface("home", before));
    }

    function removeShelf(index) {
        const before = UiConfig.surface("home");
        const name = UiConfig.shelfTitle(shelves[index]);
        setShelves(shelves.filter((s, i) => i !== index));
        Router.offerUndo(I18n.tr("Removed \"%1\" from home", "toast after removing a home shelf").arg(name), () => UiConfig.setSurface("home", before));
    }

    // the shelf being dragged, the place it would take and how far the pointer has moved it, scrolling included. Only
    // the frames move until the release writes the order.
    property int dragIndex: -1
    property int dragSlot: -1
    property real dragTranslation: 0
    property real dragSceneY: 0
    property real dragStartContent: 0
    readonly property real dragDy: dragIndex < 0 ? 0 : dragTranslation + flick.contentY - dragStartContent
    // any other write may rebuild the dragged frame, whose handler then never reports the end
    readonly property string layoutKey: JSON.stringify(shelves)

    onDragDyChanged: arrange()
    onEditingChanged: cancelDrag()
    onOnScreenChanged: cancelDrag()
    onLayoutKeyChanged: cancelDrag()

    function frames() {
        return Array.from({
            length: shelfFrames.count
        }, (_, i) => shelfFrames.itemAt(i));
    }

    function moveShelf(from, to) {
        if (to < 0 || to >= shelves.length || to === from)
            return;
        const next = shelves.slice();
        next.splice(to, 0, next.splice(from, 1)[0]);
        setShelves(next);
    }

    function dragStart(index) {
        frames().forEach((frame, i) => frame.lifted = frame.follows = i === index);
        dragTranslation = 0;
        dragStartContent = flick.contentY;
        dragSlot = index;
        dragIndex = index;
    }

    function dragMove(index, translation, sceneY) {
        if (dragIndex !== index)
            return;
        dragSceneY = sceneY;
        dragTranslation = translation;
    }

    // puts the dragged frame under the pointer and the others out of its way
    function arrange() {
        if (dragIndex < 0)
            return;
        const all = frames();
        const heights = all.map(frame => frame.height);
        const gap = column.spacing;
        const offset = ShelfDrag.clamp(heights, gap, dragIndex, dragDy);
        dragSlot = ShelfDrag.slot(heights, gap, dragIndex, dragSlot, all[dragIndex].y + offset);
        all.forEach((frame, i) => frame.offset = i === dragIndex ? offset : ShelfDrag.shift(heights, gap, dragIndex, dragSlot, i));
    }

    // writes the order shown; each frame stays where it is seen and eases the rest of the way
    function dragEnd(index) {
        if (dragIndex !== index)
            return;
        const to = dragSlot;
        const seen = frames().map(frame => ({
                    "frame": frame,
                    "y": frame.y + frame.offset
                }));
        dragIndex = -1;
        moveShelf(index, to);
        column.forceLayout();
        seen.forEach(was => {
            was.frame.jump(was.y - was.frame.y);
            was.frame.follows = false;
            was.frame.offset = 0;
        });
    }

    function cancelDrag() {
        if (dragIndex < 0)
            return;
        dragIndex = -1;
        frames().forEach(frame => {
            frame?.jump(0);
        });
    }

    PageHeader {
        id: header
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: I18n.tr("Home", "navigation destination")
        subtitle: root.editing ? I18n.tr("Drag to reorder.", "home edit mode hint") : ""
        editable: true
        editing: root.editing
        onEditRequested: Router.editing = true
        onResetRequested: resetDialog.ask()
        onDone: Router.editing = false

        DRefreshButton {
            objectName: "refreshButton"
            anchors.verticalCenter: parent.verticalCenter
            visible: root.hasLibraries
            buttonSize: Theme.buttonHeightS
            iconSize: Theme.iconSize
            busy: RefreshService.busy("")
            tooltipText: I18n.tr("Refresh", "tooltip of the button that loads new suggestions")
            onClicked: RefreshService.start("")
        }

        DIconButton {
            anchors.verticalCenter: parent.verticalCenter
            iconName: "history"
            tooltipText: I18n.tr("History", "navigation destination")
            Accessible.name: tooltipText
            onClicked: Router.go("history")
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

            Repeater {
                id: shelfFrames
                // Rows are told apart by their content, so a new order moves the frames and any other change rebuilds its own.
                // Edit mode isn't part of it: building every shelf again stalls the window.
                model: ScriptModel {
                    values: (root.editing ? root.shelves : root.shown).map(s => JSON.stringify(s))
                }

                ShelfEditFrame {
                    id: cell
                    required property string modelData
                    required property int index
                    readonly property var entry: JSON.parse(modelData)
                    readonly property string sourceLabel: entry.type === "serviceShelf" || entry.type === "recommendation" ? root.serviceName(entry) : UiConfig.shelfSourceLabel(entry.type)
                    width: parent?.width ?? 0
                    visible: root.editing || shelfLoader.wanted
                    editing: root.editing
                    known: UiConfig.isKnown(entry.type)
                    readonly property bool picksSong: entry.type === "suggested" && entry.options.shelf === "because"
                    title: UiConfig.shelfTitle(entry, root.editing)
                    readonly property bool replaced: UiConfig.replacedByFeed(entry, root.feedHolder)
                    note: replaced ? UiConfig.includedNote : ""
                    subtitle: {
                        if (root.editing && root.isFeed(entry) && !root.unserved(entry))
                            return root.feedLine(entry.options.source ?? "");
                        if (picksSong)
                            return I18n.tr("Picks another song each time the app opens.", "home edit mode: what the More like shelf does");
                        const source = sourceLabel !== title ? sourceLabel : "";
                        if (!root.hasOptions(entry))
                            return source;
                        return Phrases.joinAll([source, root.hasLayout(entry) ? UiConfig.optionLabel(entry.options.layout) : "", UiConfig.shelfHasSize(entry) ? UiConfig.optionLabel(entry.options.size) : ""]);
                    }
                    badge: UiConfig.shelfService(entry)
                    hidden: entry.hidden
                    hasStyle: root.hasOptions(entry)
                    bodyHeight: shelfLoader.wanted ? shelfLoader.height : 0
                    onTypeRequested: {
                        typeSheet.index = index;
                        typeSheet.opened = true;
                    }
                    onStyleRequested: optionsDialog.show(index)
                    onHideToggled: hidden => root.patchShelf(index, {
                            "hidden": hidden
                        })
                    onRemoveRequested: root.removeShelf(index)
                    onHeightChanged: root.arrange()
                    onDragStarted: root.dragStart(index)
                    onDragMoved: (translation, sceneY) => root.dragMove(index, translation, sceneY)
                    onDragEnded: root.dragEnd(index)
                    onDragCanceled: root.cancelDrag()
                    onStepRequested: delta => root.moveShelf(index, index + delta)

                    Loader {
                        id: shelfLoader
                        // untyped: the three shelf components share hasContent, not a type
                        readonly property var shelfItem: item
                        readonly property var modelData: cell.entry
                        readonly property bool unserved: root.unserved(modelData)
                        // edit mode hides the combined shelf; one built before it stays, as building it is the slowest
                        readonly property bool outsideEdit: !root.editing
                        property bool wasOutsideEdit: false
                        onOutsideEditChanged: if (outsideEdit)
                            wasOutsideEdit = true
                        width: parent?.width ?? 0
                        // nothing of a replaced shelf is built, so it asks for nothing
                        active: !(root.editing && modelData.hidden) && !cell.replaced
                        // an empty shelf takes no spacing; the setup card shows before any library exists. Kept apart from
                        // `visible`, which a hidden frame would pin to false.
                        readonly property bool wanted: {
                            if (cell.replaced)
                                return false;
                            // edit mode shows the combined shelf as its bar alone
                            if (root.editing)
                                return cell.known && !modelData.hidden && !root.isFeed(modelData);
                            // a bar at the top has Search as an entry, so no field here
                            if (modelData.type === "search")
                                return !Router.headerSearchField && !(UiConfig.navStyle === "bar" && UiConfig.navBarPosition === "top");
                            if (unserved)
                                return modelData.id === root.cardShelf;
                            return root.hasLibraries && (shelfItem?.hasContent ?? false);
                        }
                        visible: wanted
                        sourceComponent: {
                            if (!cell.known)
                                return null;
                            if (unserved)
                                return modelData.id === root.cardShelf ? setupCard : null;
                            if (root.isFeed(modelData))
                                return outsideEdit || wasOutsideEdit ? feed : null;
                            switch (modelData.type) {
                            case "search":
                                return searchBox;
                            case "speedDial":
                                return speedDial;
                            case "genreChips":
                                return genreChips;
                            case "statistics":
                                return statistics;
                            }
                            return shelf;
                        }

                        Component {
                            id: searchBox
                            SearchBox {}
                        }

                        Component {
                            id: setupCard
                            ServiceSetupCard {
                                sessionKind: root.sessionKind
                                onRemoveRequested: root.removeUnserved()
                            }
                        }

                        Component {
                            id: feed
                            LibrarySections {
                                // a string, so another change of Home doesn't rebuild the sections
                                readonly property string types: root.feedSections(libraryId).join(" ")
                                libraryId: OnlineCatalogService.feedLibrary(shelfLoader.modelData.options.source ?? "")
                                listed: types.split(" ").map(type => ({
                                            "type": type
                                        }))
                                page: ""
                                look: shelfLoader.modelData.options
                                wanted: root.onScreen
                            }
                        }

                        Component {
                            id: speedDial
                            SpeedDialShelf {
                                shelf: shelfLoader.modelData
                                title: UiConfig.shelfTitle(shelfLoader.modelData)
                            }
                        }

                        Component {
                            id: genreChips
                            GenreChipsShelf {
                                title: UiConfig.shelfTitle(shelfLoader.modelData)
                                editing: root.editing
                            }
                        }

                        Component {
                            id: statistics
                            StatisticsShelf {
                                title: UiConfig.shelfTitle(shelfLoader.modelData)
                                pageShown: root.onScreen
                            }
                        }

                        Component {
                            id: shelf
                            Shelf {
                                shelf: shelfLoader.modelData
                                title: cell.title
                                editing: root.editing
                            }
                        }
                    }
                }
            }

            // nothing to show until a library exists
            EmptyState {
                width: parent.width
                visible: !root.editing && CatalogService.librariesLoaded && !root.hasLibraries
                iconName: "library_music"
                title: I18n.tr("No music", "home empty state title when no library is set up")
                text: I18n.tr("Add a music folder or server.", "home empty state when no library is set up")
                actionText: I18n.tr("Add source", "libraries settings primary action")
                actionIcon: "add"
                onActionClicked: Router.addLibrary()
            }

            StyledText {
                width: parent.width
                visible: !root.editing && root.hasLibraries && !root.shown.some(s => s.type !== "search" && !root.drawsNothing(s))
                text: I18n.tr("Home is empty. Use the pen button to add shelves.", "home empty state")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            Rectangle {
                visible: root.editing
                width: parent.width
                height: Theme.buttonHeightM
                radius: height / 2
                color: addTileArea.containsMouse ? Theme.surfaceContainerLow : "transparent"
                border.width: Theme.layerOutlineWidth
                border.color: Theme.primary
                Accessible.role: Accessible.Button
                Accessible.name: addText.text

                Row {
                    anchors.centerIn: parent
                    spacing: Theme.spacingS

                    DIcon {
                        anchors.verticalCenter: parent.verticalCenter
                        name: "add"
                        size: Theme.iconSize
                        color: Theme.primary
                    }

                    StyledText {
                        id: addText
                        anchors.verticalCenter: parent.verticalCenter
                        text: I18n.tr("Add shelf", "home edit action")
                        font.pixelSize: Theme.fontSizeMedium
                        color: Theme.primary
                    }
                }

                MouseArea {
                    id: addTileArea
                    anchors.fill: parent
                    hoverEnabled: true
                    cursorShape: Qt.PointingHandCursor
                    onClicked: addSheet.opened = true
                }
            }
        }
    }

    // scrolls while a shelf is dragged near the top or bottom of the page
    Timer {
        interval: 16
        repeat: true
        running: root.dragIndex >= 0
        onTriggered: {
            const y = flick.mapFromGlobal(0, 0).y;
            const edge = Theme.spacingXL * 2;
            const inside = root.dragSceneY + y;
            const step = Theme.spacingM;
            if (inside < edge)
                flick.contentY = Math.max(0, flick.contentY - step);
            else if (inside > flick.height - edge)
                flick.contentY = Math.min(Math.max(0, flick.contentHeight - flick.height), flick.contentY + step);
        }
    }

    AddShelfSheet {
        id: addSheet
        shelves: root.shelves
        onAdd: shelf => root.setShelves(root.shelves.concat([shelf]))
    }

    AddShelfSheet {
        id: typeSheet
        property int index: -1
        replaced: index
        shelves: root.shelves
        onAdd: shelf => root.setShelves(root.shelves.map((s, i) => i === index ? shelf : s))
    }

    WindowDialog {
        id: optionsDialog

        property int index: -1
        readonly property var shelf: root.shelves[index] ?? null

        function show(i) {
            index = i;
            opened = true;
        }

        host: root
        title: shelf ? UiConfig.shelfTitle(shelf) : ""
        acceptEnabled: false
        onRejected: opened = false

        Column {
            width: parent?.width ?? 0
            spacing: Theme.spacingM

            StyledText {
                visible: layoutGroup.visible
                text: I18n.tr("Layout", "view options section")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            DButtonGroup {
                id: layoutGroup
                readonly property var layouts: optionsDialog.shelf ? UiConfig.shelfLayouts(optionsDialog.shelf.type, optionsDialog.shelf.options.shelf) : []
                visible: optionsDialog.shelf !== null && root.hasLayout(optionsDialog.shelf)
                model: layouts.map(l => UiConfig.optionLabel(l))
                currentIndex: layouts.indexOf(optionsDialog.shelf?.options.layout ?? "")
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        root.setOption(optionsDialog.index, "layout", layouts[index]);
                }
            }

            StyledText {
                visible: sizeGroup.visible
                text: I18n.tr("Tile size", "view options section")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            DButtonGroup {
                id: sizeGroup
                visible: optionsDialog.shelf !== null && UiConfig.shelfHasSize(optionsDialog.shelf)
                model: root.sizes.map(s => UiConfig.optionLabel(s))
                currentIndex: root.sizes.indexOf(optionsDialog.shelf?.options.size ?? "")
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        root.setOption(optionsDialog.index, "size", root.sizes[index]);
                }
            }

            StyledText {
                visible: columnsGroup.visible
                text: I18n.tr("Columns", "home shelf list columns section")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            DButtonGroup {
                id: columnsGroup
                visible: optionsDialog.shelf?.options.layout === "list"
                model: root.columnOptions.map(c => UiConfig.optionLabel(c))
                currentIndex: Math.max(0, root.columnOptions.indexOf(optionsDialog.shelf?.options.columns ?? "one"))
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        root.setOption(optionsDialog.index, "columns", root.columnOptions[index]);
                }
            }

            StyledText {
                visible: entriesGroup.visible
                text: I18n.tr("Entries per shelf", "view options section: how many entries each shelf shows")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            DButtonGroup {
                id: entriesGroup
                visible: optionsDialog.shelf !== null && root.isFeed(optionsDialog.shelf)
                model: [I18n.tr("Standard", "shelf entries option: the usual number"), I18n.tr("All", "shelf entries option: every entry")]
                currentIndex: root.entryCounts.indexOf(optionsDialog.shelf?.options.entries ?? "")
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        root.setOption(optionsDialog.index, "entries", root.entryCounts[index]);
                }
            }
        }

        actions: [
            DButton {
                text: I18n.tr("Close", "dialog dismiss button")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: optionsDialog.opened = false
            }
        ]
    }

    ConfirmDialog {
        id: resetDialog
        host: root
        title: I18n.tr("Reset home?", "reset home confirmation title")
        supportingText: I18n.tr("This will restore the default home shelves.", "reset home confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: UiConfig.resetSurface("home")
    }
}
