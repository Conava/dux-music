pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// Shown in an account list's place when listing the accounts failed; Try again asks once more.
SettingsRow {
    id: root

    required property var choices

    visible: choices.failed
    title: I18n.tr("Couldn't load accounts", "sign-in step, listing the session's accounts failed")
    searchable: false

    DButton {
        anchors.verticalCenter: parent.verticalCenter
        text: I18n.tr("Try again", "library action that checks an unavailable library again")
        backgroundColor: "transparent"
        textColor: Theme.primary
        enabled: root.choices.loaded
        onClicked: root.choices.reload()
    }
}
