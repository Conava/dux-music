import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// A switch row for something an online service brings, tagged with the service's name where the content is its own.
SettingsToggleRow {
    id: row

    property string serviceName: ""
    property bool tagged: true

    // beside the tag, so the row keeps its height
    property string note: ""

    searchable: false
    // also without a tag, so a note showing up doesn't resize the row
    minHeight: Theme.listItemTwoLineHeight
    Accessible.description: [tagged ? serviceName : "", note].filter(s => s !== "").join(", ")
    subtitleContent: Row {
        spacing: Theme.spacingS

        ServiceTag {
            id: tag
            visible: row.tagged && row.serviceName !== ""
            text: row.serviceName
            iconName: OnlineCatalogService.serviceIcon
        }

        StyledText {
            anchors.verticalCenter: tag.verticalCenter
            visible: row.note !== ""
            text: row.note
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.surfaceVariantText
        }
    }
}
