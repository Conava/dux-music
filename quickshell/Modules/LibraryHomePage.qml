pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// A library's own page: its sections as shelves, each title opening that list in full. Edit page reorders them,
// removes them and adds them back, like Home.
Item {
    id: root

    // the route this page shows; a kept page is given its own and stays on it while another one shows
    property string page: Router.page
    property string itemId: Router.itemId
    readonly property bool current: page === Router.page && itemId === Router.itemId
    readonly property string libraryId: itemId
    readonly property string name: CatalogService.libraryName(libraryId)
    readonly property bool editing: Router.editing && current
    readonly property var options: UiConfig.pageOptions("libraryPage", libraryId)
    // every known section, in the page's order; removing one hides it, since the layout model adds missing ones back
    readonly property var sections: options.sections ?? []
    readonly property var listed: sections.filter(s => !s.hidden)
    readonly property bool discoverOn: OnlineCatalogService.homeShelfLibrary(libraryId) === libraryId
    readonly property bool playlistsOn: CatalogService.hasCapability(libraryId, "playlists")
    readonly property var editRows: listed.filter(s => available(s.type))
    readonly property var addable: sections.filter(s => s.hidden && available(s.type))

    // Discover needs the library's Home shelves and Playlists its server playlists
    function available(type) {
        switch (type) {
        case "discover":
            return discoverOn;
        case "playlists":
            return playlistsOn;
        }
        return true;
    }

    function shelfOf(type) {
        const options = {
            "source": libraryId,
            "layout": type === "tracks" || type === "favorites" ? "list" : "carousel",
            "size": "m"
        };
        switch (type) {
        case "albums":
            return {
                "type": "library",
                "options": options
            };
        case "favorites":
            return {
                "type": "favoriteTracks",
                "options": options
            };
        case "discover":
            return {
                "type": "serviceShelf",
                "options": Object.assign(options, {
                    "shelf": "discover"
                })
            };
        }
        return {
            "type": type,
            "options": options
        };
    }

    function setSections(list) {
        UiConfig.setPageOptions("libraryPage", libraryId, Object.assign({}, options, {
            "sections": list
        }));
    }

    // the editor lists only the shown sections; the others keep their order after them
    function reorder(indices) {
        const rows = indices.map(i => editRows[i]);
        setSections(rows.concat(sections.filter(s => !rows.some(r => r.type === s.type))));
    }

    function removeSection(type) {
        const library = libraryId;
        const before = options;
        setSections(sections.map(s => s.type === type ? Object.assign({}, s, {
                "hidden": true
            }) : s));
        Router.offerUndo(I18n.tr("Removed %1", "toast after removing a section from a library page").arg(UiConfig.sectionLabel(type)), () => UiConfig.setPageOptions("libraryPage", library, before));
    }

    // an added section goes after the last one shown
    function addSection(type) {
        const rest = sections.filter(s => s.type !== type);
        let at = 0;
        rest.forEach((s, i) => {
            if (!s.hidden && available(s.type))
                at = i + 1;
        });
        rest.splice(at, 0, Object.assign({}, sections.find(s => s.type === type), {
            "hidden": false
        }));
        setSections(rest);
    }

    onCurrentChanged: {
        if (current)
            CatalogService.openedLibrary(libraryId);
    }
    Component.onCompleted: {
        if (current)
            CatalogService.openedLibrary(libraryId);
    }

    PageHeader {
        id: header
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        title: root.name
        subtitle: root.editing ? I18n.tr("Drag to reorder.", "home edit mode hint") : Phrases.libraryCounts(root.libraryId)
        editable: true
        editing: root.editing
        onEditRequested: Router.editing = true
        onResetRequested: resetDialog.ask()
        onDone: Router.editing = false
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

            // availability only toggles a delegate: the libraries change with every scan step
            Repeater {
                model: root.editing ? [] : root.listed

                Loader {
                    id: sectionLoader
                    required property var modelData
                    readonly property Shelf shelfItem: item as Shelf
                    width: parent?.width ?? 0
                    active: root.available(modelData.type)
                    visible: active && (shelfItem?.hasContent ?? false)

                    sourceComponent: Shelf {
                        shelf: root.shelfOf(sectionLoader.modelData.type)
                        title: UiConfig.sectionLabel(sectionLoader.modelData.type)
                        library: root.libraryId
                    }
                }
            }

            EmptyState {
                width: parent.width
                visible: !root.editing && CatalogService.librariesLoaded && root.editRows.length === 0
                iconName: "dashboard_customize"
                title: I18n.tr("%1 is empty", "library page without sections, %1 is the library").arg(root.name)
            }

            DReorderList {
                id: reorder
                width: parent.width
                visible: root.editing
                flickable: flick
                model: root.editing ? root.editRows : []
                onReordered: indices => root.reorder(indices)

                delegate: DInstanceRow {
                    required property var modelData

                    view: reorder
                    iconName: UiConfig.sectionIcon(modelData.type)
                    surfaceColor: Theme.chipSurface
                    title: UiConfig.sectionLabel(modelData.type)
                    hideable: false
                    onRemoveRequested: root.removeSection(modelData.type)
                }
            }

            DButton {
                visible: root.editing && root.addable.length > 0
                text: I18n.tr("Add section", "library page edit action")
                iconName: "add"
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: addSheet.opened = true
            }
        }
    }

    PickerSheet {
        id: addSheet
        title: I18n.tr("Add section", "library page edit action")
        sections: [
            {
                "title": root.name,
                "items": root.addable.map(s => ({
                            "label": UiConfig.sectionLabel(s.type),
                            "icon": UiConfig.sectionIcon(s.type),
                            "value": s.type
                        }))
            }
        ]
        onPicked: value => root.addSection(value)
    }

    ConfirmDialog {
        id: resetDialog
        host: root
        title: I18n.tr("Reset %1?", "reset a library page confirmation title, %1 is the library").arg(root.name)
        supportingText: I18n.tr("Its sections are reset.", "reset a library page confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: UiConfig.resetPageOptions("libraryPage", root.libraryId)
    }
}
