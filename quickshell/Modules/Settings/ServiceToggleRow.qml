import QtQuick
import qs.Common
import qs.Services

// A switch row for something an online service brings, tagged with the service's name.
SettingsToggleRow {
    id: row

    property string serviceName: ""

    searchable: false
    Accessible.description: serviceName
    subtitleContent: ServiceTag {
        visible: row.serviceName !== ""
        text: row.serviceName
        iconName: OnlineCatalogService.serviceIcon
    }
}
