pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../../Common/Layouts.js" as Layouts

// The pages and Home shelves an online library brings, offered as switches after it was added. Nothing is
// written until apply().
Column {
    id: root

    // the service's name, shown on the tags and in the features group; never empty
    property string serviceName: ""

    // the new library; the offer shows only what it supports
    property string libraryId: ""

    property bool exploreOn: true
    property var shelvesOn: UiConfig.serviceShelfIds.slice()
    property bool searchOn: true

    // the library is in the list, so its capabilities are known
    readonly property bool ready: CatalogService.library(libraryId) !== null
    readonly property bool exploreOffered: CatalogService.hasCapability(libraryId, "explore")
    readonly property bool shelvesOffered: CatalogService.hasCapability(libraryId, "homeShelves")
    readonly property bool searchOffered: CatalogService.hasCapability(libraryId, "onlineCatalog")
    readonly property bool anyOffered: exploreOffered || shelvesOffered || searchOffered
    readonly property var choices: ({
            "explore": exploreOffered && exploreOn,
            "shelves": shelvesOffered ? UiConfig.serviceShelfIds.filter(id => shelvesOn.indexOf(id) >= 0) : [],
            "search": searchOffered && searchOn
        })
    readonly property real tagHeight: Theme.spacingL + Theme.spacingXS

    function reset() {
        exploreOn = true;
        shelvesOn = UiConfig.serviceShelfIds.slice();
        searchOn = true;
    }

    function focusFirst() {
        const first = exploreOffered ? exploreRow : shelvesOffered ? shelfRows.itemAt(0) : searchRow;
        first?.forceActiveFocus();
    }

    function toggleShelf(id) {
        shelvesOn = shelvesOn.indexOf(id) >= 0 ? shelvesOn.filter(s => s !== id) : shelvesOn.concat([id]);
    }

    // Home's shelves with the chosen service shelves shown: kept ones stay in place, missing ones go to the top
    // in the listed order, unchosen ones are removed
    function homeShelves(shelves, chosen) {
        const isService = s => s.type === "serviceShelf";
        const kept = shelves.filter(s => !isService(s) || chosen.indexOf(s.options.shelf) >= 0).map(s => isService(s) && s.hidden ? Object.assign({}, s, {
                "hidden": false
            }) : s);
        const missing = chosen.filter(id => !kept.some(s => isService(s) && s.options.shelf === id));
        return missing.map(id => Layouts.serviceShelf("service-" + id, id)).concat(kept);
    }

    // one layout write per area, none for an area that already matches
    function apply() {
        if (!ready)
            return;
        const chosen = choices;
        if (chosen.explore && !UiConfig.isPinned("page", "explore"))
            UiConfig.pin("page", "explore");

        const shelves = UiConfig.surface("home").zones.shelves;
        const nextShelves = homeShelves(shelves, chosen.shelves);
        if (shelvesOffered && JSON.stringify(nextShelves) !== JSON.stringify(shelves))
            UiConfig.setSurface("home", {
                "zones": {
                    "shelves": nextShelves
                }
            });

        const search = UiConfig.pageOptions("search", "");
        const sections = search.sections ?? [];
        if (searchOffered && sections.some(s => s.type === "catalog" && s.hidden === chosen.search))
            UiConfig.setPageOptions("search", "", Object.assign({}, search, {
                "sections": sections.map(s => s.type === "catalog" ? Object.assign({}, s, {
                        "hidden": !chosen.search
                    }) : s)
            }));
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingXL

    component ServiceTag: Rectangle {
        id: tag

        property string text: ""
        property string iconName: ""

        implicitWidth: tagRow.implicitWidth + Theme.spacingXS + Theme.spacingS
        implicitHeight: root.tagHeight
        radius: Theme.cornerRadiusXS
        color: Theme.secondaryContainer
        Accessible.ignored: true

        Row {
            id: tagRow
            anchors.verticalCenter: parent.verticalCenter
            x: I18n.isRtl ? Theme.spacingS : Theme.spacingXS
            spacing: Theme.spacingXS
            LayoutMirroring.enabled: I18n.isRtl
            LayoutMirroring.childrenInherit: true

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: tag.iconName
                size: Theme.iconSizeSmall
                color: Theme.onSecondaryContainer
            }

            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                text: tag.text
                font.pixelSize: Theme.fontSizeSmall
                font.weight: Theme.fontWeightMedium
                color: Theme.onSecondaryContainer
            }
        }
    }

    component OfferRow: SettingsToggleRow {
        searchable: false
        Accessible.description: root.serviceName
        subtitleContent: ServiceTag {
            visible: root.serviceName !== ""
            text: root.serviceName
            iconName: OnlineCatalogService.serviceIcon
        }
    }

    SettingsCard {
        visible: root.exploreOffered
        title: I18n.tr("Navigation pages", "add pages step: group of pages to pin in the navigation")

        OfferRow {
            id: exploreRow
            text: UiConfig.pageLabel("explore")
            checked: root.exploreOn
            onToggled: value => root.exploreOn = value
        }
    }

    SettingsCard {
        visible: root.shelvesOffered
        title: I18n.tr("Home shelves", "add pages step: group of shelves to add to Home")

        Repeater {
            id: shelfRows
            model: UiConfig.serviceShelfIds

            OfferRow {
                required property string modelData

                text: UiConfig.shelfSourceLabel(modelData)
                checked: root.shelvesOn.indexOf(modelData) >= 0
                onToggled: root.toggleShelf(modelData)
            }
        }
    }

    SettingsCard {
        visible: root.searchOffered
        title: I18n.tr("%1 features", "add pages step: group of an online service's features, %1 is the service").arg(root.serviceName)

        SettingsToggleRow {
            id: searchRow
            searchable: false
            text: I18n.tr("Search %1", "add pages step: show the online service's results in search, %1 is the service").arg(root.serviceName)
            checked: root.searchOn
            onToggled: value => root.searchOn = value
        }
    }
}
