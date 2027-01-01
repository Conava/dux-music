import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// A switch row for something an online service brings, tagged with the service's name.
SettingsToggleRow {
    id: row

    property string serviceName: ""

    // beside the tag, so the row keeps its height
    property string note: ""

    searchable: false
    Accessible.description: note === "" ? serviceName : serviceName + ", " + note
    subtitleContent: Row {
        spacing: Theme.spacingS

        ServiceTag {
            id: tag
            visible: row.serviceName !== ""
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
