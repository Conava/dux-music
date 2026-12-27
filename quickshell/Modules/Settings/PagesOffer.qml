pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// The navigation entry and Home shelves an online library brings, offered as switches after it was added. Nothing is
// written until apply().
Column {
    id: root

    // the service's name, shown on the tags and in the features group; never empty
    property string serviceName: ""

    // the new library; the offer shows only what it supports
    property string libraryId: ""

    property bool entryOn: true
    property var shelvesOn: UiConfig.serviceShelfIds.slice()
    property bool searchOn: SettingsService.settings.onlineSearch !== false
    property bool hideAIOn: true

    // the library is in the list, so its capabilities are known
    readonly property bool ready: CatalogService.library(libraryId) !== null
    readonly property bool exploreOffered: CatalogService.hasCapability(libraryId, "explore")
    readonly property bool shelvesOffered: CatalogService.hasCapability(libraryId, "homeShelves")
    readonly property bool searchOffered: CatalogService.hasCapability(libraryId, "onlineCatalog")
    readonly property bool hideAIOffered: CatalogService.library(libraryId)?.hideAI !== undefined
    readonly property bool anyOffered: exploreOffered || shelvesOffered || searchOffered || hideAIOffered
    readonly property var choices: ({
            "library": libraryId,
            "entry": exploreOffered ? entryOn : null,
            "shelves": shelvesOffered ? UiConfig.serviceShelfIds.filter(id => shelvesOn.indexOf(id) >= 0) : null,
            "search": searchOffered ? searchOn : null,
            "hideAI": hideAIOffered ? hideAIOn : null
        })

    function reset() {
        entryOn = true;
        shelvesOn = UiConfig.serviceShelfIds.slice();
        searchOn = SettingsService.settings.onlineSearch !== false;
        hideAIOn = true;
    }

    function focusFirst() {
        const first = exploreOffered ? entryRow : shelvesOffered ? shelfRows.itemAt(0) : searchOffered ? searchRow : hideAIRow;
        first?.forceActiveFocus();
    }

    function toggleShelf(id) {
        shelvesOn = shelvesOn.indexOf(id) >= 0 ? shelvesOn.filter(s => s !== id) : shelvesOn.concat([id]);
    }

    function apply() {
        if (ready)
            UiConfig.applyServicePages(choices);
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingXL

    component OfferRow: ServiceToggleRow {
        serviceName: root.serviceName
    }

    SettingsCard {
        visible: root.exploreOffered
        title: I18n.tr("Navigation pages", "add pages step: group of pages to pin in the navigation")

        OfferRow {
            id: entryRow
            text: I18n.tr("Library page", "add pages step: the navigation entry that opens the online library's own page")
            checked: root.entryOn
            onToggled: value => root.entryOn = value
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
                serviceName: UiConfig.shelfService({
                    "type": "serviceShelf",
                    "options": {
                        "shelf": modelData
                    }
                })
                checked: root.shelvesOn.indexOf(modelData) >= 0
                onToggled: root.toggleShelf(modelData)
            }
        }
    }

    SettingsCard {
        visible: root.searchOffered || root.hideAIOffered
        title: I18n.tr("%1 features", "add pages step: group of an online service's features, %1 is the service").arg(root.serviceName)

        SettingsToggleRow {
            id: searchRow
            visible: root.searchOffered
            searchable: false
            text: I18n.tr("Search %1", "add pages step: show the online service's results in search, %1 is the service").arg(root.serviceName)
            checked: root.searchOn
            onToggled: value => root.searchOn = value
        }

        HideAIRow {
            id: hideAIRow
            visible: root.hideAIOffered
            checked: root.hideAIOn
            onToggled: value => root.hideAIOn = value
        }
    }
}
