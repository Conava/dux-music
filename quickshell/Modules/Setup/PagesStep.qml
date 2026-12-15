pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.Modules.Settings
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Layouts.js" as Layouts

// The navigation's pages and Home's shelves, each in the order they will have, with the Pages editor's handle and
// eye. Every switch and drop writes at once.
SetupStep {
    id: root

    readonly property string serviceName: OnlineCatalogService.sessionKinds[0]?.defaultName ?? ""
    // the service's library exists but without an account, which has no Home shelves
    readonly property bool serviceWithoutAccount: CatalogService.libraries.some(l => l.enabled && l.anonymous)
    readonly property int shownCount: UiConfig.shownNavigation.length
    // the navigation's pages in the rail's order, hidden ones in their place
    readonly property var pageEntries: UiConfig.navigation.filter(e => e.kind === "page")
    // Home's shelves in Home's order, hidden ones in their place, then the ones it doesn't have yet
    readonly property var shelves: Layouts.setupShelves(UiConfig.homeShelves(), UiConfig.shelfSourceTypes)
    // the view the lists scroll with while a row is dragged
    property var scroller: null

    // contentHeight doesn't change while scrolling, so the lookup binds to nothing that moves
    function scrollerOf(item) {
        let p = item;
        while (p && p.contentHeight === undefined)
            p = p.parent;
        return p;
    }

    Component.onCompleted: scroller = scrollerOf(root)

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

    // A section: its title, the picture of what it holds, then the list.
    component Section: Column {
        id: section

        property string title: ""
        property string kind: "page"
        default property alias content: holder.data

        width: root.width
        spacing: 0

        SectionLabel {
            width: parent.width
            text: section.title
        }

        PagesExplainer {
            width: parent.width
            kind: section.kind
            bottomPadding: Theme.spacingM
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
        readonly property bool switchedOn: available && on
        // the eye can be used
        readonly property bool switchable: available && hideEnabled

        surfaceColor: SettingsMetrics.rowColor
        subtitle: reason
        hidden: available && !on
        dimmed: hidden || !available
        hideable: available
        removable: false
    }

    Section {
        title: I18n.tr("Pages", "settings sidebar tab label")
        kind: "page"

        DReorderList {
            id: pageList
            flickable: root.scroller
            model: root.pageEntries
            onReordered: indices => root.writePages(indices.map(i => root.pageEntries[i]))

            delegate: SetupRow {
                id: pageRow

                required property var modelData
                readonly property string target: modelData.target
                readonly property bool searchLocked: target === "search" && UiConfig.navigationForced
                readonly property bool lastShown: !modelData.hidden && root.shownCount <= 1

                objectName: "page-" + target
                view: pageList
                iconName: UiConfig.entryIcon(modelData)
                title: UiConfig.entryLabel(modelData)
                // Explore needs a library that offers it and takes the service's name
                available: target !== "explore" || OnlineCatalogService.exploreLibraries.length > 0
                on: !modelData.hidden || searchLocked
                hideEnabled: !lastShown && !searchLocked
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
        kind: "shelf"

        DReorderList {
            id: shelfList
            flickable: root.scroller
            model: root.shelves
            onReordered: indices => root.writeShelves(indices.map(i => root.shelves[i]))

            delegate: SetupRow {
                id: shelfRow

                required property var modelData
                readonly property bool service: modelData.type === "serviceShelf"
                readonly property string shelfId: service ? modelData.options.shelf : modelData.type

                objectName: (service ? "serviceShelf-" : "shelf-") + shelfId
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
