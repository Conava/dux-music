import QtQuick
import qs.Common
import qs.DCommon.Widgets

// What a window shows instead of stale data while the bridge redials.
Column {
    spacing: Theme.spacingS

    DIcon {
        anchors.horizontalCenter: parent.horizontalCenter
        name: "link_off"
        size: Theme.iconSizeLarge
        color: Theme.hostTextVariant
    }

    StyledText {
        width: parent.width
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
        text: I18n.tr("Not connected to the player", "main window state when the daemon is unreachable")
        font.pixelSize: Theme.fontSizeLarge
        color: Theme.surfaceText
    }

    StyledText {
        width: parent.width
        horizontalAlignment: Text.AlignHCenter
        text: I18n.tr("Trying again…", "main window state when the daemon is unreachable")
        color: Theme.hostTextVariant
    }
}
