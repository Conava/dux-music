import QtQuick
import qs.Common
import qs.Services

// The Privacy page: everything sent to or asked of online services and everything recorded on this device.
SettingsPage {
    id: root

    SettingsCard {
        SettingsToggleRow {
            objectName: "allOnlineRow"
            iconName: "cloud"
            text: I18n.tr("Use online services", "setting: one switch for everything that goes to services other than the libraries")
            keywords: "privacy offline internet network"
            description: I18n.tr("Libraries still connect to their servers.", "description of the switch for all online services")
            checked: OnlineServices.any
            onToggled: value => OnlineServices.setAll(value)
        }
    }

    PrivacyCards {}

    BlockedCard {}
}
