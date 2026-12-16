pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Layouts.js" as Layouts

// The navigation's style and entries (shown or hidden, renamed, pinned items), the pages that have no entry, and the
// buttons and menus of each media type, which open on a page of their own. Edit opens a page in its edit mode in the
// main window; reset clears its changes.
Item {
    id: root

    // a media type: its buttons and menus are open (SettingsWindow sets it for "pages/<type>")
    property string subPage: ""
    readonly property var subViews: itemTypes
    readonly property string subTitle: (editor.item as RowsMenusPage)?.title ?? ""
    // the settings search reads the sub-pages from a copy, which loads nothing
    property bool quiet: false

    // a page no library offers has no row; it keeps its place in the navigation
    readonly property var entries: UiConfig.navigation.filter(listed)
    // Search comes and goes by itself, so it can't be the one that stays
    readonly property int shownCount: entries.filter(e => !e.hidden && e.key !== searchKey && UiConfig.entryValid(e)).length
    readonly property string searchKey: "page:search"
    readonly property var lists: UiConfig.effective.lists
    readonly property var itemTypes: ["track", "album", "artist", "playlist", "genre", "queue"]
    // the page kinds a navigation entry can't reach: one page per item, search results, the queue
    readonly property var otherKinds: UiConfig.pageKinds.filter(p => p.multi || p.route === "search" || p.kind === "queue")
    // the reset the confirm dialog runs
    property var pendingReset: null
    // on a narrow page the types' rows leave out the hover buttons, so their names keep the width
    readonly property bool narrow: page.width < SettingsMetrics.compactTypeRowWidth
    readonly property var firstAlbum: CatalogService.albums.find(a => CatalogService.enabledLibrary(a.library)) ?? null
    readonly property bool trackWanted: !quiet && (subPage === "track" || subPage === "queue")

    signal closeRequested

    onTrackWantedChanged: loadTrack()
    onFirstAlbumChanged: loadTrack()

    // tracks load with the pages that list them; one album is enough for the sample
    function loadTrack() {
        if (trackWanted && firstAlbum && !firstOf("track"))
            CatalogService.loadAlbum(firstAlbum.id);
    }

    function openSubView(id, quiet) {
        root.quiet = quiet;
        subPage = id;
    }

    function goBack() {
        subPage = "";
    }

    function listed(entry) {
        return entry.kind !== "page" || UiConfig.pageAvailable(entry.target);
    }

    // the first item of a kind, null without one: the sample on a type's page, and what Edit opens for all of them
    function firstOf(kind) {
        switch (kind) {
        case "track":
        case "queue":
            return CatalogService.tracks.find(t => CatalogService.enabledLibrary(t.library)) ?? null;
        case "album":
            return firstAlbum;
        case "artist":
            return firstArtist();
        case "playlist":
            return PlayerService.playlists[0] ?? null;
        case "genre":
            return CatalogService.genres.find(g => g.albumCount > 0) ?? null;
        case "library":
            return PlayerService.libraries.find(l => l.enabled) ?? null;
        }
        return null;
    }

    // an artist with an album in an enabled library, as the artists list has it
    function firstArtist() {
        let own = [];
        const artist = CatalogService.artists.find(a => {
            own = (CatalogService.albumsByArtist[a.id] ?? []).filter(al => CatalogService.enabledLibrary(al.library));
            return own.length > 0;
        });
        return artist ? Object.assign({}, artist, {
            "albumCount": own.length
        }) : null;
    }

    // why Edit has nothing to open
    function missingText(kind) {
        switch (kind) {
        case "album":
            return I18n.tr("No albums", "browse page empty state");
        case "artist":
            return I18n.tr("No artists", "browse page empty state");
        case "playlist":
            return I18n.tr("No playlists", "browse page empty state");
        case "genre":
            return I18n.tr("No genres", "browse page empty state");
        }
        return I18n.tr("No libraries", "libraries settings empty state");
    }

    function editKind(entry) {
        if (entry.kind === "queue") {
            openSubView("queue", false);
            return;
        }
        if (!entry.multi) {
            edit(entry.route, "");
            return;
        }
        edit(entry.kind, firstOf(entry.kind).id);
        // a page with options of its own would open on those
        Router.editScope = 1;
        Router.editScopePicked = true;
    }

    function hasKeys(o) {
        return Object.keys(o ?? {}).length > 0;
    }

    // the Favorites page keeps its tabs' options under kinds of their own, a library's page its sections
    function kindsOf(kind) {
        switch (kind) {
        case "favorites":
            return ["favorites", "favorites-tracks", "favorites-albums", "favorites-artists"];
        case "library":
            return ["library", "libraryPage"];
        }
        return [kind];
    }

    // the queue's Edit opens its buttons and menus, so they count with its info lines
    function kindChanged(kind) {
        return kindsOf(kind).some(k => hasKeys(lists.defaults[k]) || UiConfig.changedPages(k) > 0) || kind === "queue" && itemEdited(kind);
    }

    function resetKind(kind) {
        kindsOf(kind).forEach(k => UiConfig.resetKind(k));
        if (kind === "queue")
            UiConfig.resetItem(kind);
    }

    function itemEdited(type) {
        return SettingsData.layout?.items?.[type] !== undefined;
    }

    // how many items of the kind have options of their own
    function changedItems(kind) {
        const kinds = kindsOf(kind);
        const ids = Object.keys(lists.overrides).filter(key => hasKeys(lists.overrides[key]) && kinds.indexOf(key.split(":")[0]) >= 0).map(key => key.slice(key.indexOf(":") + 1));
        return new Set(ids).size;
    }

    function summary(entry) {
        const o = entry.multi ? UiConfig.kindDefault(entry.kind) : UiConfig.pageOptions(entry.kind, "");
        const parts = [];
        if (o.detailLayout === "sideBySide")
            parts.push(I18n.tr("Side by side", "album page layout option"));
        if (o.sections)
            parts.push(o.sections.filter(s => !s.hidden).map(s => UiConfig.sectionLabel(s.type)).join(", "));
        else
            parts.push(UiConfig.layoutChoices().find(l => l.value === o.layout)?.text ?? "");
        if (["history", "album", "search", "queue", "favorites"].indexOf(entry.kind) < 0)
            parts.push(UiConfig.sortLabel(o.sort, o.lineOptions) + (o.descending ? " ↓" : " ↑"));
        const pages = entry.multi ? changedItems(entry.kind) : 0;
        if (pages > 0)
            parts.push(I18n.tr("%1 changed", "settings pages: how many pages of a kind have their own options, %1 is the count").arg(pages));
        return parts.filter(p => p !== "").join(" · ");
    }

    // what Edit and reset act on for a navigation entry: {route, itemId, changed, reset}; null without a page editor
    function pageOf(entry) {
        if (entry.kind === "page") {
            if (entry.target === "home")
                return {
                    "route": "home",
                    "itemId": "",
                    "changed": SettingsData.layout?.surfaces?.home !== undefined,
                    "summary": I18n.tr("%1 shelves", "settings pages: the home page's shelf count").arg((UiConfig.surface("home")?.zones.shelves ?? []).length),
                    "reset": () => UiConfig.resetSurface("home")
                };
            const kind = UiConfig.pageKinds.find(p => p.kind === entry.target && !p.multi);
            if (!kind)
                return null;
            return {
                "route": kind.route,
                "itemId": "",
                "changed": kindChanged(kind.kind),
                "summary": summary(kind),
                "reset": () => resetKind(kind.kind)
            };
        }
        if (entry.kind === "view")
            return {
                "route": "view",
                "itemId": entry.target,
                "changed": false,
                "summary": "",
                "reset": null
            };
        return {
            "route": entry.kind,
            "itemId": entry.target,
            "changed": hasKeys(lists.overrides[entry.kind + ":" + entry.target]),
            "summary": I18n.tr("Changed", "settings pages: a page or type with changes"),
            "reset": () => UiConfig.resetPageOptions(entry.kind, entry.target)
        };
    }

    function edit(route, itemId) {
        Router.editPage(route, itemId);
        root.closeRequested();
    }

    function ask(title, run) {
        resetDialog.title = title;
        pendingReset = run;
        resetDialog.ask();
    }

    function setShown(entry, on) {
        UiConfig.setNavigation(UiConfig.navigation.map(e => e.key === entry.key ? Object.assign({}, e, {
                "hidden": !on
            }) : e));
    }

    function remove(entry) {
        const before = UiConfig.navigation;
        UiConfig.removeEntry(entry.kind, entry.target);
        Router.offerUndo(I18n.tr("Removed \"%1\" from the navigation", "toast after removing a navigation entry").arg(UiConfig.entryLabel(entry)), () => UiConfig.setNavigation(before));
    }

    component EditButton: DButton {
        anchors.verticalCenter: parent?.verticalCenter
        text: I18n.tr("Edit", "settings pages: opens the page in edit mode in the main window")
        backgroundColor: Theme.secondaryContainer
        textColor: Theme.onSecondaryContainer
    }

    // keeps its width while hidden, so the Edit buttons of all rows line up
    component EditSlot: Item {
        id: editSlot
        property alias shown: editButton.visible
        property string label: ""
        signal clicked
        anchors.verticalCenter: parent?.verticalCenter
        width: editButton.width
        height: editButton.height

        EditButton {
            id: editButton
            Accessible.name: editSlot.label
            onClicked: editSlot.clicked()
        }
    }

    // Edit and reset of a plain settings row, in the columns of the navigation rows above (DInstanceRow: actions,
    // eye and remove, spacingXS apart, spacingS from the edge; the rename pencil is the last action)
    component TrailingColumns: Row {
        readonly property real endGap: Theme.buttonHeightXS * 3 + Theme.spacingXS * 3 + Theme.spacingS - SettingsMetrics.rowPaddingH

        anchors.verticalCenter: parent?.verticalCenter
        spacing: Theme.spacingXS
        rightPadding: I18n.isRtl ? 0 : endGap
        leftPadding: I18n.isRtl ? endGap : 0
    }

    component ResetButton: DActionButton {
        property string label: ""
        signal reset
        anchors.verticalCenter: parent?.verticalCenter
        iconName: "restart_alt"
        tooltipText: I18n.tr("Reset %1", "settings pages: resets one page or type, %1 is its name").arg(label)
        Accessible.name: tooltipText
        onClicked: reset()
    }

    // the covers' color at the top of the page, or a plain page
    component CoverPicture: Rectangle {
        property bool tinted: false

        radius: Theme.cornerRadiusS
        color: Theme.surface

        Rectangle {
            anchors.fill: parent
            radius: parent.radius
            visible: parent.tinted
            gradient: Gradient {
                GradientStop {
                    position: 0
                    color: Theme.primaryContainer
                }
                GradientStop {
                    position: 1
                    color: Theme.withAlpha(Theme.primaryContainer, 0)
                }
            }
        }

        Column {
            x: Theme.spacingS
            y: Theme.spacingS
            width: parent.width - x * 2
            spacing: Theme.spacingXS

            Rectangle {
                width: Theme.iconSizeMedium
                height: width
                radius: Theme.cornerRadiusXS
                color: Theme.primary
            }

            PictureLines {
                count: 3
            }
        }
    }

    component PictureLines: Column {
        id: lines
        property int count: 0

        width: parent?.width ?? 0
        spacing: Theme.spacingXS

        Repeater {
            model: lines.count

            Rectangle {
                width: lines.width
                height: Theme.spacingXS
                radius: Theme.fullRadius(width, height)
                color: Theme.outlineVariant
            }
        }
    }

    SettingsPage {
        id: page
        visible: root.subPage === ""

        SettingsCard {
            title: I18n.tr("Navigation", "settings sidebar tab label")
            keywords: "style automatic rail bar top bottom sidebar labels icons"

            SettingsRow {
                searchable: false
                rowColor: "transparent"
                paddingH: 0
                paddingV: 0

                body: NavStyleCards {
                    objectName: "navStyle"
                    name: I18n.tr("Navigation", "settings sidebar tab label")
                }
            }

            SettingsButtonGroupRow {
                objectName: "navBarPosition"
                text: I18n.tr("Bar position", "navigation setting: the bar at the top or the bottom")
                description: enabled ? "" : I18n.tr("Only with the Bar style.", "why the bar position can't be changed")
                keywords: "top bottom header"
                enabled: UiConfig.navStyle === "bar"
                model: [I18n.tr("Top", "bar position option"), I18n.tr("Bottom", "bar position option")]
                currentIndex: UiConfig.navBarPosition === "top" ? 0 : 1
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        SettingsData.navBarPosition = index === 0 ? "top" : "bottom";
                }
            }

            SettingsButtonGroupRow {
                objectName: "navLabels"
                text: I18n.tr("Labels", "navigation setting: names beside the icons")
                description: I18n.tr("The expanded rail always shows labels.", "navigation labels setting description")
                keywords: "icons only names text"
                model: [I18n.tr("Labels", "navigation labels option"), I18n.tr("Icons only", "navigation labels option")]
                currentIndex: SettingsData.navLabels ? 0 : 1
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        SettingsData.navLabels = index === 0;
                }
            }
        }

        SettingsCard {
            title: I18n.tr("All pages", "settings section: options every page shares")

            PictureChoiceRow {
                text: I18n.tr("Cover color on pages", "pages setting: colors the page top with the cover's color")
                description: I18n.tr("Album, artist and playlist pages.", "cover color on pages setting description")
                keywords: "page header tint gradient"
                cardName: "pageCover"
                on: UiConfig.pageTinted
                offPicture: CoverPicture {}
                onPicture: CoverPicture {
                    tinted: true
                }
                onPicked: on => SettingsData.pageHeader = on ? "tint" : "plain"
            }
        }

        SettingsCard {
            title: I18n.tr("Entries", "pages settings section: the navigation entries")
            description: I18n.tr("Drag to reorder. Use the pencil to rename an entry.", "settings pages intro")

            DReorderList {
                id: list
                width: parent.width
                flickable: page
                model: root.entries
                onReordered: indices => UiConfig.setNavigation(Layouts.replaceSlots(UiConfig.navigation, root.listed, indices.map(i => root.entries[i])))

                delegate: DInstanceRow {
                    id: entryRow
                    required property var modelData
                    readonly property bool valid: UiConfig.entryValid(modelData)
                    readonly property bool isSearch: modelData.key === root.searchKey
                    readonly property bool lastShown: !isSearch && !modelData.hidden && root.shownCount <= 1
                    readonly property var target: valid ? root.pageOf(modelData) : null
                    objectName: "entry-" + modelData.target
                    view: list
                    surfaceColor: SettingsMetrics.rowColor
                    iconName: UiConfig.entryIcon(modelData)
                    title: valid ? UiConfig.entryLabel(modelData) : I18n.tr("Removed item", "navigation entry whose target was deleted")
                    subtitle: {
                        if (isSearch)
                            return I18n.tr("Shown without a header field", "why the Search navigation entry can't be hidden");
                        if (lastShown)
                            return I18n.tr("At least one entry must stay visible", "why the last shown navigation entry can't be turned off");
                        const kind = modelData.kind === "page" ? I18n.tr("Page", "navigation entry kind") : UiConfig.shelfSourceLabel(modelData.kind);
                        const name = modelData.label ? I18n.tr("%1, renamed from %2", "navigation entry subtitle: kind, original name").arg(kind).arg(UiConfig.defaultEntryLabel(modelData)) : kind;
                        return target?.changed ? Phrases.join(name, target.summary) : name;
                    }
                    hidden: modelData.hidden === true && !isSearch
                    dimmed: hidden || !valid
                    hideEnabled: !lastShown && valid && !isSearch
                    // pages always have a place; pinned items can go
                    removable: modelData.kind !== "page" && !lastShown
                    onHiddenToggled: hidden => root.setShown(modelData, !hidden)
                    onRemoveRequested: root.remove(modelData)
                    actions: [
                        EditSlot {
                            shown: entryRow.target !== null
                            label: I18n.tr("Edit %1", "settings pages: opens a page in edit mode, %1 is its name").arg(entryRow.title)
                            onClicked: root.edit(entryRow.target.route, entryRow.target.itemId)
                        },
                        // kept when there is nothing to reset, so the buttons line up
                        Item {
                            anchors.verticalCenter: parent?.verticalCenter
                            width: entryReset.width
                            height: entryReset.height

                            ResetButton {
                                id: entryReset
                                visible: entryRow.target?.reset ? true : false
                                enabled: entryRow.target?.changed ?? false
                                label: entryRow.title
                                onReset: root.ask(I18n.tr("Reset %1?", "settings pages: reset confirmation title, %1 is the page").arg(label), entryRow.target.reset)
                            }
                        },
                        Item {
                            anchors.verticalCenter: parent?.verticalCenter
                            width: rename.width
                            height: rename.height

                            DActionButton {
                                id: rename
                                visible: entryRow.valid
                                iconName: "edit"
                                tooltipText: I18n.tr("Rename", "settings pages: renames a navigation entry")
                                Accessible.name: I18n.tr("Rename %1", "settings pages: renames a navigation entry, %1 is its name").arg(entryRow.title)
                                onClicked: prompt.ask(I18n.tr("Rename entry", "navigation rename dialog title"), UiConfig.entryLabel(entryRow.modelData), I18n.tr("Save", "dialog confirm button"), name => UiConfig.renameEntry(entryRow.modelData.key, name === UiConfig.defaultEntryLabel(entryRow.modelData) ? "" : name))
                            }
                        }
                    ]
                }
            }
        }

        DButton {
            anchors.left: parent.left
            text: I18n.tr("Add entry", "navigation settings action")
            iconName: "add"
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: addSheet.opened = true
        }

        SettingsCard {
            width: parent.width
            title: I18n.tr("Other pages", "settings pages section: pages without a navigation entry")

            Repeater {
                model: root.otherKinds

                SettingsRow {
                    id: pageRow
                    required property var modelData
                    readonly property bool edited: root.kindChanged(modelData.kind)
                    readonly property bool openable: !modelData.multi || root.firstOf(modelData.kind) !== null
                    width: parent?.width ?? 0
                    iconName: modelData.icon
                    title: modelData.label
                    subtitle: {
                        if (!openable)
                            return root.missingText(modelData.kind);
                        return edited ? root.summary(modelData) : I18n.tr("Default", "settings pages: a page nobody has changed");
                    }

                    TrailingColumns {
                        EditSlot {
                            objectName: "editKind-" + pageRow.modelData.kind
                            enabled: pageRow.openable
                            label: I18n.tr("Edit %1", "settings pages: opens a page in edit mode, %1 is its name").arg(pageRow.modelData.label)
                            onClicked: root.editKind(pageRow.modelData)
                        }

                        ResetButton {
                            enabled: pageRow.edited
                            label: pageRow.modelData.label
                            onReset: root.ask(I18n.tr("Reset %1?", "settings pages: reset confirmation title, %1 is the page").arg(label), () => root.resetKind(pageRow.modelData.kind))
                        }
                    }
                }
            }
        }

        SettingsCard {
            title: I18n.tr("Buttons and menus", "settings pages section: the row buttons and menus per media type")
            description: I18n.tr("Row buttons, the ⋮ menu and the right-click menu, shared by all pages.", "buttons and menus settings description")
            keywords: "rows and menus quick actions context menu"

            Repeater {
                model: root.itemTypes

                SettingsRow {
                    id: itemRow
                    required property string modelData
                    readonly property bool edited: root.itemEdited(modelData)
                    readonly property string problem: UiConfig.problems(modelData)[0] ?? ""
                    readonly property int menuCount: (UiConfig.item(modelData)?.zones.menu ?? []).filter(i => !i.hidden && i.type !== "divider" && UiConfig.isKnown(i.type)).length
                    objectName: "itemType-" + modelData
                    keywords: modelData + " rows and menus"
                    width: parent?.width ?? 0
                    iconName: UiConfig.pageKindIcon(modelData === "queue" ? "queue" : modelData + "s")
                    title: modelData === "queue" ? UiConfig.pageKindLabel("queue") : UiConfig.typeLabel(modelData + "s")
                    subtitle: problem !== "" ? problem : Phrases.join(edited ? I18n.tr("Changed", "settings pages: a page or type with changes") : I18n.tr("Default", "settings pages: a page nobody has changed"), I18n.tr("%1 in the ⋮ menu", "buttons and menus settings: how many entries a type's menu has, %1 is the count").arg(menuCount))
                    subtitleColor: problem !== "" ? Theme.error : Theme.surfaceVariantText
                    clickable: true
                    showChevron: true
                    onClicked: root.openSubView(modelData, false)

                    TypeButtons {
                        itemType: itemRow.modelData
                        hoverShown: !root.narrow
                    }
                }
            }
        }

        SettingsCard {
            width: parent.width

            SettingsRow {
                title: I18n.tr("Reset navigation", "navigation settings action")
                keywords: "defaults"
                subtitle: I18n.tr("Restores the default entries, names and order.", "navigation reset description")
                iconName: "restart_alt"
                clickable: true
                onClicked: navResetDialog.ask()
            }
        }
    }

    Loader {
        id: editor
        anchors.fill: parent
        active: root.itemTypes.indexOf(root.subPage) >= 0
        sourceComponent: RowsMenusPage {
            itemType: root.subPage
            sample: root.quiet ? null : root.firstOf(root.subPage)
        }
    }

    TextPromptDialog {
        id: prompt
        host: root
    }

    ConfirmDialog {
        id: resetDialog
        host: root
        supportingText: I18n.tr("Its options and page changes are reset.", "settings pages: reset confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: {
            root.pendingReset?.();
            root.pendingReset = null;
        }
        onRejected: root.pendingReset = null
    }

    ConfirmDialog {
        id: navResetDialog
        host: root
        title: I18n.tr("Reset navigation?", "reset navigation confirmation title")
        supportingText: I18n.tr("Pinned entries and custom names are removed.", "reset navigation confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: UiConfig.setNavigation([])
    }

    PinTargetSheet {
        id: addSheet
        title: I18n.tr("Add entry", "navigation settings action")
        // closing, the sheet hands focus back; with the dialog open that would take it from the name field
        returnFocusItem: newPageDialog.opened ? newPageDialog.field : null
        doneFormat: I18n.tr("%1 (already pinned)", "picker item that is already in the navigation")
        isDone: (kind, id) => UiConfig.isPinned(kind, id)
        leading: [
            {
                "title": I18n.tr("Pages", "add entry section"),
                "items": [
                    {
                        "label": I18n.tr("New custom page", "action and dialog that create a custom page"),
                        "icon": "add",
                        "value": ["new", ""],
                        "done": false
                    }
                ].concat(UiConfig.pageTargets.filter(p => p !== "search").map(p => addSheet.item("page", p, UiConfig.pageLabel(p))))
            }
        ]
        onPicked: value => {
            if (value[0] === "new")
                newPageDialog.show();
            else
                UiConfig.pin(value[0], value[1]);
        }
    }

    NewPageDialog {
        id: newPageDialog
        host: root
        onCreated: (name, type) => {
            const id = UiConfig.saveView(name, type, {});
            UiConfig.pin("view", id);
            root.edit("view", id);
        }
    }
}
