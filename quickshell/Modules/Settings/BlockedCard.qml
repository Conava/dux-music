pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules

// artists kept out of suggestions and autoplay
SettingsCard {
    title: I18n.tr("Hidden artists", "online services settings section: artists never suggested")
    keywords: "suggestions recommendations unhide block"

    Repeater {
        model: RecommendationService.hidden

        SettingsRow {
            id: hiddenRow
            required property var modelData
            title: modelData.artist || modelData.artistId
            searchable: false
            subtitle: CatalogService.manyLibraries ? CatalogService.libraryName(modelData.library) : ""
            iconName: "visibility_off"
            iconColor: Theme.surfaceVariantText

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Unhide", "button that shows a hidden song again")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: RecommendationService.unhide(hiddenRow.modelData)
            }
        }
    }

    SettingsEmptyRow {
        visible: RecommendationService.hidden.length === 0
        title: I18n.tr("No hidden artists", "empty list of the artists never suggested")
    }
}
