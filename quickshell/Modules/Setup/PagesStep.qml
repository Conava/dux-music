pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.Modules.Settings
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Layouts.js" as Layouts
import "../../Common/Setup.js" as Setup
import "../Settings/HideAIText.js" as HideAIText

// A miniature of the app that follows the choices beside them: the player look, the navigation's shown entries and
// Home's shelves, each in the order they will have, with the Pages editor's handle, and each list with a button
// that adds what it doesn't have. Every switch and drop
// writes at once. Only the choices scroll: the step fills the window area, the miniature stays in view.
SetupStep {
    id: root

    wantedWidth: PlayerMetrics.setupSplitWidth
    height: viewportHeight
    // the lists and the miniature side by side, else the miniature above
    readonly property bool split: width >= PlayerMetrics.setupSplitMinWidth

    readonly property string serviceName: OnlineCatalogService.sessionKinds[0]?.defaultName ?? ""
    // the navigation's shown entries in the rail's order; Search comes and goes by itself
    readonly property var pageEntries: UiConfig.navigation.filter(ordered)
    readonly property int shownCount: pageEntries.length
    // Home's shown shelves in Home's order; an online service's need a library that offers them
    readonly property var shelves: UiConfig.homeShelves().filter(listed)
    readonly property string playerLook: UiConfig.nowPlaying.playerLook
    readonly property var playerLooks: ["floating", "card"]
    // what the miniature draws: the rail's entries and Home's shelves that are shown, in order
    readonly property var previewPages: UiConfig.shownNavigation.map(e => ({
                "key": pageKey(e),
                "icon": UiConfig.entryIcon(e),
                "logo": UiConfig.entryBrand(e),
                "label": UiConfig.entryLabel(e)
            }))
    readonly property var previewShelves: UiConfig.homeShelves().filter(s => !s.hidden && (s.type !== "serviceShelf" || OnlineCatalogService.homeShelfLibraries.length > 0)).map(s => ({
                "key": shelfKey(s),
                "title": UiConfig.shelfTitle(s),
                "look": Setup.shelfLook(s)
            }))
    readonly property bool homeShown: UiConfig.shownNavigation.some(e => e.kind === "page" && e.target === "home")
    // the key of the row under the pointer or the keyboard, which the miniature marks
    property string markedKey: ""

    function ordered(entry) {
        return !entry.hidden && !(entry.kind === "page" && entry.target === "search") && UiConfig.entryValid(entry);
    }

    function listed(shelf) {
        return !shelf.hidden && (shelf.type !== "serviceShelf" || OnlineCatalogService.homeShelfLibraries.length > 0);
    }

    function pageKey(entry) {
        return entry.kind + ":" + entry.target;
    }

    function shelfKey(shelf) {
        const source = shelf.type === "serviceShelf" ? shelf.options.shelf : shelf.options?.source ?? "";
        return "shelf:" + shelf.type + (source !== "" ? ":" + source : "");
    }

    function mark(key, on) {
        if (on)
            markedKey = key;
        else if (markedKey === key)
            markedKey = "";
    }

    function focusFirst() {
        (pageList.itemAt(0) as Item)?.forceActiveFocus();
    }

    // the entries the list doesn't show keep their places in the navigation
    function writePages(next) {
        UiConfig.setNavigation(Layouts.replaceSlots(UiConfig.navigation, ordered, next));
    }

    function writeShelves(next) {
        UiConfig.setHomeShelves(Layouts.replaceSlots(UiConfig.homeShelves(), listed, next));
    }

    component PageRow: SetupRow {
        id: pageRow

        required property var modelData
        readonly property string target: modelData.target
        readonly property bool lastShown: root.shownCount <= 1

        objectName: modelData.kind === "page" ? "page-" + target : "entry-" + modelData.kind + "-" + target
        markKey: root.pageKey(modelData)
        iconName: UiConfig.entryIcon(modelData)
        brand: UiConfig.entryBrand(modelData)
        title: UiConfig.entryLabel(modelData)
        fromService: modelData.kind === "page" && target === "explore"
        // every entry but Home can go: a page is turned off (Add entry brings it back), an added item is dropped
        removable: !(modelData.kind === "page" && target === "home") && !lastShown
        onRemoveRequested: modelData.kind === "page" ? UiConfig.unpin("page", target) : UiConfig.removeEntry(modelData.kind, target)
    }

    // a row that needs the online service: off and disabled with the reason while no library offers it
    component ServiceRow: ServiceToggleRow {
        property bool available: true
        // shown while the row is usable
        property string availableDescription: ""

        serviceName: root.serviceName
        enabled: available
        description: available ? availableDescription : root.serviceName === "" ? "" : I18n.tr("Add %1 first.", "why an online service's setting is disabled, %1 is the service").arg(root.serviceName)
    }

    // A section: its title, then the list.
    component Section: Column {
        id: section

        property string title: ""
        property alias actions: label.actions
        default property alias content: holder.data

        width: parent.width
        spacing: 0

        SectionLabel {
            id: label
            width: parent.width
            text: section.title
        }

        Item {
            id: holder
            width: parent.width
            height: childrenRect.height
        }
    }

    // A row of the Pages editor or the shelves list: handle, icon, title and a remove button where it applies.
    component SetupRow: DInstanceRow {
        id: row

        // what the miniature marks while the row is pointed at or focused
        property string markKey: ""
        // a row an online service brings carries its name
        property bool fromService: false

        surfaceColor: SettingsMetrics.rowColor
        hideable: false
        removable: false
        badge: ServiceTag {
            objectName: "serviceBadge"
            anchors.verticalCenter: parent.verticalCenter
            visible: row.fromService && root.serviceName !== ""
            text: root.serviceName
            iconName: OnlineCatalogService.serviceIcon
        }
        onAttendedChanged: root.mark(markKey, attended)
        Component.onDestruction: root.mark(markKey, false)
    }

    Item {
        id: layout
        width: root.width
        height: root.height

        InterfacePreview {
            id: preview
            anchors.top: parent.top
            anchors.topMargin: root.split ? Theme.spacingXL : 0
            anchors.left: parent.left
            width: root.split ? PlayerMetrics.previewWidth : parent.width
            height: root.split ? Math.min(implicitHeight, parent.height - anchors.topMargin) : implicitHeight
            stacked: !root.split
            pages: root.previewPages
            shelves: root.previewShelves
            homeShown: root.homeShown
            floatingBar: UiConfig.floatingLook
            marked: root.markedKey
        }

        Item {
            id: listArea
            anchors.top: root.split ? parent.top : preview.bottom
            anchors.topMargin: root.split ? 0 : Theme.spacingM
            anchors.bottom: parent.bottom
            anchors.right: parent.right
            anchors.left: root.split ? preview.right : parent.left
            anchors.leftMargin: root.split ? Theme.spacingXL : 0

            DEndFade {
                id: endFade
                objectName: "interfaceEndFade"
                visible: painting
                anchors.top: listScroll.bottom
                width: listScroll.width
                height: listScroll.fadeLength
                target: listScroll
            }

            DFlickable {
                id: listScroll
                objectName: "interfaceLists"
                anchors.fill: parent
                // the end fades in the strip below, so the view ends a strip above where the lists may run
                anchors.bottomMargin: endFade.painting ? fadeLength : 0
                clip: true
                contentWidth: width
                contentHeight: lists.height + Theme.spacingM

                Column {
                    id: lists
                    width: listScroll.width
                    spacing: Theme.spacingL

                    SettingsCard {
                        title: I18n.tr("Player", "now playing surface: the player at the bottom or side")

                        SettingsButtonGroupRow {
                            objectName: "playerLookRow"
                            text: I18n.tr("Player look", "now playing setting")
                            model: [I18n.tr("Floating", "player look option"), I18n.tr("Connected", "setup: player look attached to the window")]
                            currentIndex: root.playerLooks.indexOf(root.playerLook)
                            onSelectionChanged: (index, selected) => {
                                if (selected)
                                    UiConfig.setNowPlaying({
                                        "playerLook": root.playerLooks[index]
                                    });
                            }
                        }
                    }

                    Section {
                        title: I18n.tr("Pages", "settings sidebar tab label")
                        actions: SectionAddButton {
                            objectName: "addEntry"
                            accessibleName: I18n.tr("Add entry", "navigation settings action")
                            onClicked: entrySheet.opened = true
                        }

                        DReorderList {
                            id: pageList
                            flickable: listScroll
                            model: root.pageEntries
                            onReordered: indices => root.writePages(indices.map(i => root.pageEntries[i]))

                            delegate: PageRow {
                                view: pageList
                            }
                        }
                    }

                    Section {
                        title: I18n.tr("Home page shelves", "setup: section of the switches for the shelves on Home")
                        actions: SectionAddButton {
                            objectName: "addShelf"
                            accessibleName: I18n.tr("Add shelf", "home edit action")
                            onClicked: shelfSheet.opened = true
                        }

                        Column {
                            width: parent.width
                            spacing: Theme.spacingS

                            DReorderList {
                                id: shelfList
                                flickable: listScroll
                                model: root.shelves
                                onReordered: indices => root.writeShelves(indices.map(i => root.shelves[i]))

                                delegate: SetupRow {
                                    id: shelfRow

                                    required property var modelData
                                    readonly property bool service: modelData.type === "serviceShelf"
                                    readonly property string shelfId: service ? modelData.options.shelf : modelData.type

                                    objectName: (service ? "serviceShelf-" : "shelf-") + shelfId
                                    markKey: root.shelfKey(modelData)
                                    fromService: service
                                    view: shelfList
                                    iconName: UiConfig.shelfIcon(modelData)
                                    title: UiConfig.shelfTitle(modelData)
                                    removable: true
                                    onRemoveRequested: root.writeShelves(root.shelves.filter((s, i) => i !== index))
                                }
                            }

                            SettingsGroup {
                                visible: root.shelves.length === 0

                                SettingsEmptyRow {
                                    title: I18n.tr("No shelves", "empty list of the shelves on Home")
                                }
                            }
                        }
                    }

                    SettingsCard {
                        id: serviceCard
                        title: I18n.tr("%1 features", "add pages step: group of an online service's features, %1 is the service").arg(root.serviceName)

                        ServiceRow {
                            objectName: "catalogSearch"
                            available: OnlineCatalogService.catalogLibraries.length > 0
                            text: I18n.tr("Search %1", "add pages step: show the online service's results in search, %1 is the service").arg(root.serviceName)
                            checked: available && UiConfig.catalogSearchShown()
                            onToggled: value => UiConfig.setCatalogSearchShown(value)
                        }

                        ServiceRow {
                            objectName: "hideAI"
                            // every library that offers the option
                            readonly property var filterable: CatalogService.libraries.filter(l => l.enabled && l.hideAI !== undefined)
                            available: filterable.length > 0
                            availableDescription: HideAIText.html(sentence)
                            subtitleFormat: Text.StyledText
                            onSubtitleLinkActivated: link => Qt.openUrlExternally(link)
                            readonly property string sentence: I18n.tr("Uses YouTube's AI labels and the %1 blocklist.", "setting description: what decides which songs count as AI-generated; %1 is the name of a public blocklist")
                            text: I18n.tr("Hide known AI songs", "setting: leave AI-generated songs and artists out of an online service's suggestions and search")
                            checked: available && filterable.every(l => l.hideAI)
                            onToggled: value => CatalogService.setHideAI(filterable.map(l => l.id), value)
                        }
                    }
                }
            }
        }

        // what the lists don't have: pinned playlists, pages and libraries, and the other shelves
        PinTargetSheet {
            id: entrySheet
            title: I18n.tr("Add entry", "navigation settings action")
            doneFormat: I18n.tr("%1 (already pinned)", "picker item that is already in the navigation")
            isDone: (kind, id) => UiConfig.isPinned(kind, id)
            leading: [
                {
                    "title": I18n.tr("Pages", "add entry section"),
                    "items": UiConfig.pageTargets.filter(p => p !== "search").map(p => entrySheet.item("page", p, UiConfig.pageLabel(p)))
                }
            ]
            onPicked: value => UiConfig.pin(value[0], value[1])
        }

        AddShelfSheet {
            id: shelfSheet
            shelves: root.shelves
            onAdd: shelf => root.writeShelves(root.shelves.concat([shelf]))
        }
    }
}
