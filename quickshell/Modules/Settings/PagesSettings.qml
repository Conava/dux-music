pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Layouts.js" as Layouts

// The navigation's style and entries (reordered, removed or added back), and the buttons and menus of each
// media type, which open on a page of their own.
Item {
    id: root

    // a media type: its buttons and menus are open (SettingsWindow sets it for "pages/<type>")
    property string subPage: ""
    readonly property var subViews: itemTypes
    readonly property string subTitle: (editor.item as RowsMenusPage)?.title ?? ""
    // the settings search reads the sub-pages from a copy, which loads nothing
    property bool quiet: false
    // the settings search needs the rows that aren't built yet too
    property alias buildAll: page.buildAll

    // a page no library offers or that is turned off has no row; it keeps its place in the navigation
    readonly property var entries: UiConfig.navigation.filter(listed)
    // Search comes and goes by itself and always stands last, so it has its own row and can't be the one that stays
    readonly property var searchEntries: UiConfig.navigation.filter(e => e.key === searchKey)
    readonly property int shownCount: entries.filter(e => UiConfig.entryValid(e)).length
    readonly property string searchKey: "page:search"
    readonly property var itemTypes: ["track", "album", "artist", "playlist", "genre", "queue"]
    // on a narrow page the types' rows leave out the hover buttons, so their names keep the width
    readonly property bool narrow: page.width < SettingsMetrics.compactTypeRowWidth
    readonly property var firstAlbum: CatalogService.albums.find(a => CatalogService.enabledLibrary(a.library)) ?? null
    readonly property bool trackWanted: !quiet && (subPage === "track" || subPage === "queue")

    // a navigation entry's row: handle, icon, title and remove. Search keeps no place of its own, so its row has no handle
    component EntryRow: DInstanceRow {
        id: entryRow
        required property var modelData
        readonly property bool valid: UiConfig.entryValid(modelData)
        readonly property bool isSearch: modelData.key === root.searchKey
        readonly property bool lastShown: valid && root.shownCount <= 1
        objectName: "entry-" + modelData.target
        surfaceColor: SettingsMetrics.rowColor
        iconName: UiConfig.entryIcon(modelData)
        brand: UiConfig.entryBrand(modelData)
        title: valid ? UiConfig.entryLabel(modelData) : I18n.tr("Removed item", "navigation entry whose target was deleted")
        subtitle: isSearch ? I18n.tr("Shown without a header field", "why the Search navigation entry can't be removed") : ""
        movable: !isSearch
        hideable: false
        dimmed: !valid
        // every entry but Home and Search can go: a page is turned off (Add entry brings it back), an added item is dropped
        removable: !isSearch && !lastShown && !(modelData.kind === "page" && modelData.target === "home")
        onRemoveRequested: root.remove(modelData)
    }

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
        return entry.key !== searchKey && !entry.hidden && (entry.kind !== "page" || UiConfig.pageAvailable(entry.target));
    }

    // the first item of a kind, null without one: the sample on a type's page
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

    function itemEdited(type) {
        return SettingsData.layout?.items?.[type] !== undefined;
    }

    function edit(route, itemId) {
        Router.editPage(route, itemId);
        root.closeRequested();
    }

    function remove(entry) {
        const before = UiConfig.navigation;
        if (entry.kind === "page")
            UiConfig.unpin("page", entry.target);
        else
            UiConfig.removeEntry(entry.kind, entry.target);
        Router.offerUndo(I18n.tr("Removed \"%1\" from the navigation", "toast after removing a navigation entry").arg(UiConfig.entryLabel(entry)), () => UiConfig.setNavigation(before));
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
                paddingV: Theme.spacingS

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
                description: I18n.tr("Automatic shows them on the rail only.", "navigation labels setting description")
                keywords: "icons only names text"
                model: [UiConfig.navStyleLabel("auto"), I18n.tr("Labels", "navigation labels option"), I18n.tr("Icons only", "navigation labels option")]
                currentIndex: UiConfig.navLabelModes.indexOf(UiConfig.navLabelMode)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        SettingsData.navLabelMode = UiConfig.navLabelModes[index];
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
            keywords: "add entry pin page"
            headerActions: SectionAddButton {
                accessibleName: I18n.tr("Add entry", "navigation settings action")
                onClicked: addSheet.opened = true
            }

            DReorderList {
                id: list
                width: parent.width
                flickable: page
                model: root.entries
                onReordered: indices => UiConfig.setNavigation(Layouts.replaceSlots(UiConfig.navigation, root.listed, indices.map(i => root.entries[i])))

                delegate: EntryRow {
                    view: list
                }
            }

            DReorderList {
                id: searchList
                width: parent.width
                flickable: page
                model: root.searchEntries

                delegate: EntryRow {
                    view: searchList
                }
            }
        }

        SettingsSection {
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
        }

        SettingsCard {
            width: parent.width

            SettingsRow {
                title: I18n.tr("Reset navigation", "navigation settings action")
                keywords: "defaults"
                subtitle: I18n.tr("Restores the default entries, names and order.", "navigation reset description")
                iconName: "restart_alt"
                clickable: true
                onClicked: (navResetDialog.get() as ConfirmDialog).ask()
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

    OnDemand {
        id: navResetDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Reset navigation?", "reset navigation confirmation title")
            supportingText: I18n.tr("Pinned entries and custom names are removed.", "reset navigation confirmation")
            confirmText: I18n.tr("Reset", "button that restores the defaults")
            onConfirmed: UiConfig.setNavigation([])
        }
    }

    PinTargetSheet {
        id: addSheet
        title: I18n.tr("Add entry", "navigation settings action")
        // closing, the sheet hands focus back; with the dialog open that would take it from the name field
        readonly property NewPageDialog nameDialog: newPageDialog.item as NewPageDialog
        returnFocusItem: nameDialog?.opened ? nameDialog.field : null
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
                (newPageDialog.get() as NewPageDialog).show();
            else
                UiConfig.pin(value[0], value[1]);
        }
    }

    OnDemand {
        id: newPageDialog

        NewPageDialog {
            host: root
            onCreated: (name, type) => {
                const id = UiConfig.saveView(name, type, {});
                UiConfig.pin("view", id);
                root.edit("view", id);
            }
        }
    }
}
