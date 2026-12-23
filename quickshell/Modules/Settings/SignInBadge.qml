import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets

// The round badge that leads a sign-in option or a numbered guide step: an icon, a letter or a spinner.
Rectangle {
    id: root
    property string iconName: ""
    property string letter: ""
    property bool spinning: false
    property color contentColor: Theme.onPrimaryContainer

    anchors.verticalCenter: parent?.verticalCenter
    width: Theme.iconButtonSize
    height: Theme.iconButtonSize
    radius: Theme.fullRadius(width, height)
    color: Theme.primaryContainer

    DIcon {
        anchors.centerIn: parent
        visible: !root.spinning && root.iconName !== ""
        name: root.iconName
        size: Theme.iconSizeMedium
        color: root.contentColor
    }

    StyledText {
        anchors.centerIn: parent
        visible: !root.spinning && root.letter !== ""
        text: root.letter
        font.pixelSize: Theme.fontSizeMedium
        font.weight: Theme.fontWeightMedium
        color: root.contentColor
    }

    LoadingIndicator {
        anchors.centerIn: parent
        visible: root.spinning
        size: root.width
        color: root.contentColor
    }
}
