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

// The navigation's pages and Home's shelves, each in the order they will have, with the Pages editor's handle and
// eye, beside a miniature of the app that follows them. Every switch and drop writes at once. Only the lists
// scroll: the step fills the window area, the miniature stays in view.
SetupStep {
    id: root

    wantedWidth: PlayerMetrics.setupSplitWidth
    height: viewportHeight
    // the lists and the miniature side by side, else the miniature above
    readonly property bool split: width >= PlayerMetrics.setupSplitMinWidth

    readonly property string serviceName: OnlineCatalogService.sessionKinds[0]?.defaultName ?? ""
    // the service's library exists but without an account, which has no Home shelves
    readonly property bool serviceWithoutAccount: CatalogService.libraries.some(l => l.enabled && l.anonymous)
    readonly property int shownCount: UiConfig.shownNavigation.length
    // pages that are on, which a layout may already hold more of than the cap lets the step turn on
    readonly property int pageCount: Setup.shownPages(UiConfig.navigation, page => UiConfig.pageAvailable(page), page => page === "search" && UiConfig.navigationForced)
    readonly property int pagesLeft: Setup.pagesLeft(pageCount)
    // the navigation's pages in the rail's order, hidden ones in their place
    readonly property var pageEntries: UiConfig.navigation.filter(e => e.kind === "page")
    // Home's shelves in Home's order, hidden ones in their place, then the ones it doesn't have yet
    readonly property var shelves: Layouts.setupShelves(UiConfig.homeShelves(), UiConfig.shelfSourceTypes)
    // what the miniature draws: the rail's entries and Home's shelves that are shown, in order
    readonly property var previewPages: UiConfig.shownNavigation.map(e => ({
                "key": pageKey(e),
                "icon": UiConfig.entryIcon(e),
                "label": UiConfig.entryLabel(e)
            }))
    readonly property var previewShelves: UiConfig.homeShelves().filter(s => !s.hidden && (s.type !== "serviceShelf" || OnlineCatalogService.homeShelfLibraries.length > 0)).map(s => ({
                "key": shelfKey(s),
                "title": UiConfig.shelfTitle(s),
                "look": Setup.shelfLook(s.type, s.options?.shelf ?? "")
            }))
    readonly property bool homeShown: UiConfig.shownNavigation.some(e => e.kind === "page" && e.target === "home")
    // the key of the row under the pointer or the keyboard, which the miniature marks
    property string markedKey: ""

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

    // entries other than pages keep their places in the navigation
    function writePages(next) {
        UiConfig.setNavigation(Layouts.replaceSlots(UiConfig.navigation, e => e.kind === "page", next));
    }

    function writeShelves(next) {
        UiConfig.setHomeShelves(Layouts.withSetupShelves(UiConfig.homeShelves(), next));
    }

    // a row that needs the online service: off and disabled with the reason while no library offers it
    component ServiceRow: ServiceToggleRow {
        property bool available: true

        serviceName: root.serviceName
        enabled: available
        description: available || root.serviceName === "" ? "" : I18n.tr("Add %1 first.", "why an online service's setting is disabled, %1 is the service").arg(root.serviceName)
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

    // A row of the Pages editor, with its eye as the switch. `reason` says why the eye is off, `available` is false
    // while the row needs a library that isn't there (the row then keeps its place but can't be switched).
    component SetupRow: DInstanceRow {
        id: row

        property bool on: true
        property bool available: true
        property string reason: ""
        // what the miniature marks while the row is pointed at or focused
        property string markKey: ""
        readonly property bool switchedOn: available && on
        // the eye can be used
        readonly property bool switchable: available && hideEnabled && hideBlocked === ""
        // a row an online service brings carries its name
        property bool fromService: false

        surfaceColor: SettingsMetrics.rowColor
        subtitle: reason
        hidden: available && !on
        dimmed: hidden || !available
        hideable: available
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
            anchors.right: parent.right
            width: root.split ? PlayerMetrics.previewWidth : parent.width
            height: root.split ? Math.min(implicitHeight, parent.height) : implicitHeight
            stacked: !root.split
            pages: root.previewPages
            shelves: root.previewShelves
            homeShown: root.homeShown
            marked: root.markedKey
        }

        Item {
            id: listArea
            anchors.top: root.split ? parent.top : preview.bottom
            anchors.topMargin: root.split ? 0 : Theme.spacingM
            anchors.bottom: parent.bottom
            anchors.left: parent.left
            anchors.right: root.split ? preview.left : parent.right
            anchors.rightMargin: root.split ? Theme.spacingXL : 0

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

                    Section {
                        title: I18n.tr("Pages", "settings sidebar tab label")
                        actions: StyledText {
                            objectName: "pageCount"
                            text: I18n.tr("%1 of %2", "setup: how many pages are on of the most that can be").arg(root.pageCount).arg(Setup.pageCap)
                            font.pixelSize: Theme.fontSizeMedium
                            font.weight: Theme.fontWeightMedium
                            color: root.pagesLeft === 0 ? Theme.primary : Theme.surfaceVariantText
                        }

                        DReorderList {
                            id: pageList
                            flickable: listScroll
                            model: root.pageEntries
                            onReordered: indices => root.writePages(indices.map(i => root.pageEntries[i]))

                            delegate: SetupRow {
                                id: pageRow

                                required property var modelData
                                readonly property string target: modelData.target
                                readonly property bool searchLocked: target === "search" && UiConfig.navigationForced
                                readonly property bool lastShown: !modelData.hidden && root.shownCount <= 1

                                objectName: "page-" + target
                                markKey: root.pageKey(modelData)
                                view: pageList
                                iconName: UiConfig.entryIcon(modelData)
                                title: UiConfig.entryLabel(modelData)
                                // Explore needs a library that offers it and takes the service's name
                                available: target !== "explore" || OnlineCatalogService.exploreLibraries.length > 0
                                on: !modelData.hidden || searchLocked
                                fromService: target === "explore"
                                hideEnabled: !lastShown && !searchLocked
                                // a page that is off can only be turned on while the pages stay under the cap
                                hideBlocked: available && !on && root.pagesLeft === 0 ? I18n.tr("Too many active pages", "why a page can't be turned on while as many pages as the step allows are on") : ""
                                onHideBlockedClicked: Router.notify(hideBlocked)
                                reason: {
                                    if (!available)
                                        return I18n.tr("Add %1 first.", "why an online service's setting is disabled, %1 is the service").arg(root.serviceName);
                                    if (searchLocked)
                                        return I18n.tr("Shown while title bars are off", "why the Search navigation entry can't be hidden");
                                    if (lastShown)
                                        return I18n.tr("At least one entry must stay visible", "why the last shown navigation entry can't be turned off");
                                    return "";
                                }
                                onHiddenToggled: hidden => hidden ? UiConfig.unpin("page", target) : UiConfig.pin("page", target)
                            }
                        }
                    }

                    Section {
                        title: I18n.tr("Home page shelves", "setup: section of the switches for the shelves on Home")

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
                                available: !service || OnlineCatalogService.homeShelfLibraries.length > 0
                                on: !modelData.hidden
                                reason: {
                                    if (available || root.serviceName === "")
                                        return "";
                                    if (root.serviceWithoutAccount)
                                        return I18n.tr("Log in to %1 first.", "why an online service's setting is disabled, %1 is the service").arg(root.serviceName);
                                    return I18n.tr("Add %1 first.", "why an online service's setting is disabled, %1 is the service").arg(root.serviceName);
                                }
                                onHiddenToggled: hidden => root.writeShelves(root.shelves.map((s, i) => i === index ? Object.assign({}, s, {
                                            "hidden": hidden
                                        }) : s))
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
                    }
                }
            }
        }
    }
}
