pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Modules
import qs.Modules.Settings
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Layouts.js" as Layouts
import "../../Common/ServiceOffer.js" as ServiceOffer
import "../../Common/Setup.js" as Setup
import "../../Services/Catalog.js" as Catalog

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
    // Home's shown shelves in Home's order; an online service's need a library that offers them, and those
    // "YouTube Music home" replaces are left out
    readonly property string feedHolder: UiConfig.feedHolder(UiConfig.homeShelves())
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
    readonly property var previewShelves: UiConfig.homeShelves().filter(s => !s.hidden && !UiConfig.replacedByFeed(s, feedHolder) && (s.type !== "serviceShelf" || OnlineCatalogService.homeShelfLibraries.length > 0)).map(s => ({
                "key": shelfKey(s),
                "title": UiConfig.shelfTitle(s, true),
                "look": Setup.shelfLook(s)
            }))
    readonly property bool homeShown: UiConfig.shownNavigation.some(e => e.kind === "page" && e.target === "home")
    // the key of the row under the pointer or the keyboard, which the miniature marks
    property string markedKey: ""

    // the online source's preselection, whose state survives the step in `start`
    property var start: null
    readonly property string serviceLibrary: (OnlineCatalogService.homeShelfLibraries[0] ?? OnlineCatalogService.curatedLibraries[0])?.id ?? ""
    readonly property bool pageOffered: CatalogService.hasCapability(serviceLibrary, "explore")
    // what Home starts with of it, which follows a scan until the user changes something
    readonly property string preselected: {
        const library = CatalogService.library(serviceLibrary);
        if (!library)
            return "";
        const account = CatalogService.hasCapability(serviceLibrary, "homeShelves");
        if (!account && !(library.anonymous === true && CatalogService.hasCapability(serviceLibrary, "explore")))
            return "";
        return ServiceOffer.setupKeys(account, OnlineCatalogService.curatedLibraries.some(l => l.id === serviceLibrary), ServiceOffer.mainly(CatalogService.libraries, library.kind)).join(" ");
    }
    // a row must not appear or vanish under the pointer
    readonly property bool busy: listsHover.hovered || pageList.draggingIndex >= 0 || shelfList.draggingIndex >= 0

    onPreselectedChanged: Qt.callLater(root.preselect)
    onBusyChanged: Qt.callLater(root.preselect)
    onStartChanged: Qt.callLater(root.preselect)

    function preselect() {
        if (!start || serviceLibrary === "" || busy || start.touched)
            return;
        const next = ServiceOffer.setupShelves(UiConfig.homeShelves(), preselected.split(" ").filter(k => k !== ""), serviceLibrary, start.added, CatalogService.libraries.map(l => l.id));
        start.added = next.added;
        UiConfig.setHomeShelves(next.shelves);
        placePage();
    }

    // "YouTube Music home" takes the place of the source's page, unless the user added or removed that
    function placePage() {
        if (!start || !pageOffered)
            return;
        const on = ServiceOffer.pageShown(feedHolder === serviceLibrary, start.page);
        if (on === UiConfig.isPinned("library", serviceLibrary))
            return;
        if (on)
            UiConfig.pin("library", serviceLibrary, undefined, true);
        else
            UiConfig.unpin("library", serviceLibrary);
    }

    // a library entry's row added or removed by hand
    function setPage(target, on) {
        if (!start || target !== serviceLibrary)
            return;
        start.page = on;
        start.touched = true;
    }

    function ordered(entry) {
        return !entry.hidden && !(entry.kind === "page" && entry.target === "search") && UiConfig.entryValid(entry);
    }

    function listed(shelf) {
        if (UiConfig.replacedByFeed(shelf, feedHolder))
            return false;
        if (shelf.hidden || shelf.type !== "serviceShelf" || OnlineCatalogService.homeShelfLibraries.length > 0)
            return !shelf.hidden;
        // signed out, a library's Explore page still fills New releases and Trending, and its start page the feed shelf
        const service = shelf.options.shelf === "feed" ? OnlineCatalogService.curatedLibraries : Catalog.exploreEntries(shelf.options.shelf, null) !== null ? OnlineCatalogService.exploreLibraries : [];
        return service.some(l => shelf.options.source === "" || l.id === shelf.options.source);
    }

    function pageKey(entry) {
        return entry.kind + ":" + entry.target;
    }

    function shelfKey(shelf) {
        const source = Layouts.shelfWhich(shelf) || (shelf.options?.source ?? "");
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
        if (start && ServiceOffer.touches(pageEntries, next, e => e.kind === "library" && e.target === serviceLibrary))
            start.touched = true;
        UiConfig.setNavigation(Layouts.replaceSlots(UiConfig.navigation, ordered, next), true);
    }

    function writeShelves(next) {
        saveShelves(next, Layouts.replaceSlots(UiConfig.homeShelves(), listed, next));
    }

    function removeShelf(id) {
        saveShelves(shelves.filter(s => s.id !== id), Layouts.removeShelf(UiConfig.homeShelves(), id));
    }

    // shown: the rows the list then has; all: Home's shelves
    function saveShelves(shown, all) {
        if (start && ServiceOffer.touches(shelves, shown, s => UiConfig.shelfService(s) !== ""))
            start.touched = true;
        UiConfig.setHomeShelves(all);
        placePage();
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
        onRemoveRequested: {
            if (modelData.kind === "page")
                UiConfig.unpin("page", target);
            else {
                root.setPage(target, false);
                UiConfig.removeEntry(modelData.kind, target);
            }
        }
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

                    HoverHandler {
                        id: listsHover
                    }

                    SettingsCard {
                        title: I18n.tr("Player", "now playing surface: the player at the bottom or side")

                        SettingsButtonGroupRow {
                            objectName: "playerLookRow"
                            text: I18n.tr("Player look", "now playing setting")
                            model: [I18n.tr("Floating", "player look option"), I18n.tr("Card", "player look option")]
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
                                    readonly property string shelfId: Layouts.shelfWhich(modelData) || modelData.type

                                    objectName: (service ? "serviceShelf-" : "shelf-") + shelfId
                                    markKey: root.shelfKey(modelData)
                                    fromService: UiConfig.shelfService(modelData) !== ""
                                    view: shelfList
                                    iconName: UiConfig.shelfIcon(modelData)
                                    brand: UiConfig.shelfBrand(modelData)
                                    title: UiConfig.shelfTitle(modelData, true)
                                    subtitle: brand !== "" ? UiConfig.feedNote : ""
                                    removable: true
                                    onRemoveRequested: root.removeShelf(modelData.id)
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
                }
            }
        }

        // what the lists don't have: pinned playlists, pages and libraries, and the other shelves
        PinTargetSheet {
            id: entrySheet
            title: I18n.tr("Add entry", "navigation settings action")
            doneReason: I18n.tr("Already pinned", "why a picker item can't be chosen: it is in the navigation")
            noteFor: (kind, id) => kind === "library" && id === root.serviceLibrary && root.feedHolder === id ? I18n.tr("Included in Home", "add pages step: the source's page holds nothing Home doesn't") : ""
            isDone: (kind, id) => UiConfig.isPinned(kind, id)
            leading: [
                {
                    "title": I18n.tr("Pages", "add entry section"),
                    "items": UiConfig.pageTargets.filter(p => p !== "search").map(p => entrySheet.item("page", p, UiConfig.pageLabel(p)))
                }
            ]
            onPicked: value => {
                if (value[0] === "library")
                    root.setPage(value[1], true);
                UiConfig.pin(value[0], value[1], undefined, true);
            }
        }

        AddShelfSheet {
            id: shelfSheet
            shelves: root.shelves
            onAdd: shelf => root.writeShelves(root.shelves.concat([shelf]))
        }
    }
}
