pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Home: the user's shelves, the large search field among them. Edit page turns them into a list to reorder,
// hide, remove and set each shelf's layout and size.
Item {
    id: root

    readonly property bool editing: Router.editing
    readonly property var shelves: UiConfig.surface("home").zones.shelves
    readonly property bool hasLibraries: CatalogService.libraries.length > 0
    // the shelves that read from the daemon ask only while Home is on screen; it stays built while hidden
    readonly property bool onScreen: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    // the header field and the libraries only toggle a delegate; a new model would rebuild every shelf
    readonly property var shown: shelves.filter(s => !s.hidden && UiConfig.isKnown(s.type))
    readonly property var sizes: ["s", "m", "l"]
    readonly property var columnOptions: ["one", "auto"]
    // the kind of library that brings the service shelves; null when the daemon offers none
    readonly property var sessionKind: OnlineCatalogService.sessionKinds[0] ?? null
    // a library of the kind exists, enabled or not; the card is for setting the service up, not for enabling it. One
    // without an account has no service shelves, so the card stays to log in.
    readonly property bool serviceAdded: sessionKind !== null && PlayerService.libraries.some(l => l.kind === sessionKind.kind && !l.anonymous)
    // the shown service shelves without a library share one setup card, drawn in place of the first of them; before the
    // daemon's library list arrives every shelf is unserved, so the card waits for it
    readonly property string cardShelf: sessionKind && CatalogService.librariesLoaded && !serviceAdded ? shown.find(s => unserved(s))?.id ?? "" : ""

    function unserved(shelf) {
        return shelf.type === "serviceShelf" && OnlineCatalogService.homeShelfLibrary(shelf.options.source ?? "") === "";
    }

    // a service shelf without a library draws nothing unless it holds the card
    function drawsNothing(shelf) {
        return unserved(shelf) && shelf.id !== cardShelf;
    }

    function serviceName(shelf) {
        const library = OnlineCatalogService.homeShelfLibrary(shelf.options.source ?? "");
        return library !== "" ? CatalogService.libraryName(library) : UiConfig.shelfSourceLabel(shelf.type);
    }

    function hasOptions(shelf) {
        return UiConfig.isKnown(shelf.type) && ["search", "continue", "genreChips", "statistics"].indexOf(shelf.type) < 0;
    }

    // Speed dial's size sets its rows; it has no carousel, grid or list
    function hasLayout(shelf) {
        return hasOptions(shelf) && shelf.type !== "speedDial" && UiConfig.shelfLayouts(shelf.type).length > 0;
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
                model: root.editing ? [] : root.shown

                Loader {
                    id: shelfLoader
                    required property var modelData
                    // untyped: the three shelf components share hasContent, not a type
                    readonly property var shelfItem: item
                    readonly property bool unserved: root.unserved(modelData)
                    width: parent?.width ?? 0
                    // an empty shelf takes no spacing; the setup card shows before any library exists
                    visible: {
                        // a bar at the top has Search as an entry, so no field here
                        if (modelData.type === "search")
                            return !Router.headerSearchField && !(UiConfig.navStyle === "bar" && UiConfig.navBarPosition === "top");
                        if (unserved)
                            return modelData.id === root.cardShelf;
                        return root.hasLibraries && (shelfItem?.hasContent ?? false);
                    }
                    sourceComponent: {
                        if (unserved)
                            return modelData.id === root.cardShelf ? setupCard : null;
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
                            title: UiConfig.shelfTitle(shelfLoader.modelData)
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
                actionText: I18n.tr("Add library", "libraries settings primary action")
                actionIcon: "add"
                onActionClicked: Router.addLibrary()
            }

            StyledText {
                width: parent.width
                visible: !root.editing && root.hasLibraries && !root.shown.some(s => s.type !== "search" && !root.drawsNothing(s))
                text: I18n.tr("Home is empty. Use Edit page to add shelves.", "home empty state")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
            }

            DReorderList {
                id: reorder
                width: parent.width
                visible: root.editing
                flickable: flick
                model: root.editing ? root.shelves : []
                onReordered: indices => root.setShelves(indices.map(i => root.shelves[i]))

                delegate: DInstanceRow {
                    required property var modelData
                    readonly property bool known: UiConfig.isKnown(modelData.type)
                    readonly property string name: UiConfig.shelfTitle(modelData)
                    readonly property string sourceLabel: modelData.type === "serviceShelf" ? root.serviceName(modelData) : UiConfig.shelfSourceLabel(modelData.type)

                    view: reorder
                    iconName: UiConfig.shelfIcon(modelData)
                    surfaceColor: Theme.chipSurface
                    title: known ? name : modelData.type
                    subtitle: {
                        if (!known)
                            return I18n.tr("Not available in this version", "editor row of an element saved by a newer version");
                        const source = sourceLabel !== name ? sourceLabel : "";
                        if (!root.hasOptions(modelData))
                            return source;
                        return Phrases.joinAll([source, root.hasLayout(modelData) ? UiConfig.optionLabel(modelData.options.layout) : "", UiConfig.shelfHasSize(modelData) ? UiConfig.optionLabel(modelData.options.size) : ""]);
                    }
                    hidden: modelData.hidden
                    dimmed: hidden || !known
                    hideable: known
                    hasOptions: root.hasOptions(modelData)
                    onOptionsRequested: optionsDialog.show(index)
                    onHiddenToggled: hidden => root.patchShelf(index, {
                            "hidden": hidden
                        })
                    onRemoveRequested: root.removeShelf(index)
                }
            }

            DButton {
                visible: root.editing
                text: I18n.tr("Add shelf", "home edit action")
                iconName: "add"
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: addSheet.opened = true
            }
        }
    }

    AddShelfSheet {
        id: addSheet
        shelves: root.shelves
        onAdd: shelf => root.setShelves(root.shelves.concat([shelf]))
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
                readonly property var layouts: optionsDialog.shelf ? UiConfig.shelfLayouts(optionsDialog.shelf.type) : []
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
        supportingText: I18n.tr("Home shelves are reset.", "reset home confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: UiConfig.resetSurface("home")
    }
}
