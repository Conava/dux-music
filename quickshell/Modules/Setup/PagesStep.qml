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
                "title": UiConfig.shelfTitle(s, true),
                "look": Setup.shelfLook(s)
            }))
    readonly property bool homeShown: UiConfig.shownNavigation.some(e => e.kind === "page" && e.target === "home")
    // the key of the row under the pointer or the keyboard, which the miniature marks
    property string markedKey: ""

    // the online source's switches, which survive the step in `start`
    property var start: null
    readonly property string serviceLibrary: (OnlineCatalogService.homeShelfLibraries[0] ?? OnlineCatalogService.curatedLibraries[0])?.id ?? ""
    readonly property bool pageOffered: CatalogService.hasCapability(serviceLibrary, "explore")
    readonly property ServiceOfferModel offer: ServiceOfferModel {
        libraryId: root.serviceLibrary
    }
    // what the switches stand for, which Home follows
    readonly property string offerKey: JSON.stringify([offer.rows, offer.entry.on])

    onOfferKeyChanged: Qt.callLater(root.writeOffer)
    onStartChanged: {
        if (!start)
            return;
        if (start.choice)
            offer.choice = start.choice;
        Qt.callLater(root.writeOffer);
    }

    function writeOffer() {
        if (!start || offer.rows.length === 0)
            return;
        if (offer.choice.before === null)
            offer.change({
                "before": offer.feedState,
                "entryOn": !pageOffered || UiConfig.isPinned("library", serviceLibrary)
            });
        const before = UiConfig.homeShelves();
        const next = ServiceOffer.apply(before, offer.rows, serviceLibrary, {
            "setup": true,
            "own": offer.choice.own,
            "libraries": CatalogService.libraries.map(l => l.id)
        });
        const added = next.filter(s => !before.some(b => b.id === s.id)).map(s => s.id);
        if (added.length > 0)
            offer.change({
                "own": offer.choice.own.concat(added)
            });
        start.choice = offer.choice;
        UiConfig.setHomeShelves(next);
        if (pageOffered)
            pinPage(offer.entry.on);
    }

    function pinPage(on) {
        if (on === UiConfig.isPinned("library", serviceLibrary))
            return;
        if (on)
            UiConfig.pin("library", serviceLibrary, undefined, true);
        else
            UiConfig.unpin("library", serviceLibrary);
    }

    function ordered(entry) {
        return !entry.hidden && !(entry.kind === "page" && entry.target === "search") && UiConfig.entryValid(entry);
    }

    function listed(shelf) {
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

    // after a change by hand the switches show what it left
    function adopted() {
        if (offer.rows.length === 0)
            return;
        offer.adopt(UiConfig.homeShelves());
        if (pageOffered && UiConfig.isPinned("library", serviceLibrary) !== offer.entry.on)
            offer.setEntry(!offer.entry.on);
    }

    // the entries the list doesn't show keep their places in the navigation
    function writePages(next) {
        UiConfig.setNavigation(Layouts.replaceSlots(UiConfig.navigation, ordered, next));
        adopted();
    }

    function writeShelves(next) {
        UiConfig.setHomeShelves(Layouts.replaceSlots(UiConfig.homeShelves(), listed, next));
        adopted();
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
            else
                UiConfig.removeEntry(modelData.kind, target);
            root.adopted();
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

                            SettingsGroup {
                                visible: root.offer.rows.length > 0

                                Repeater {
                                    model: ScriptModel {
                                        values: root.offer.rows.map(r => r.key)
                                    }

                                    OfferShelfRow {
                                        offer: root.offer
                                        serviceName: root.serviceName
                                    }
                                }

                                ServiceToggleRow {
                                    objectName: "sourcePageSwitch"
                                    visible: root.pageOffered
                                    serviceName: root.serviceName
                                    text: I18n.tr("Source page", "add pages step: the navigation entry that opens the online library's own page")
                                    note: root.offer.feedOn ? I18n.tr("Included in Home", "add pages step: the source's page holds nothing Home doesn't") : ""
                                    checked: UiConfig.isPinned("library", root.serviceLibrary)
                                    onToggled: value => root.offer.setEntry(value)
                                }
                            }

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
                                    title: UiConfig.shelfTitle(modelData, true)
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
            onPicked: value => {
                UiConfig.pin(value[0], value[1]);
                root.adopted();
            }
        }

        AddShelfSheet {
            id: shelfSheet
            shelves: root.shelves
            onAdd: shelf => root.writeShelves(root.shelves.concat([shelf]))
        }
    }
}
