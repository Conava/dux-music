import QtQuick
import qs.Common
import qs.DCommon.Widgets

// The round badge that leads a sign-in option or a numbered guide step: an icon, a letter or a spinner.
Rectangle {
    id: root
    property string iconName: ""
    property string letter: ""
    property bool spinning: false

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
        color: Theme.onPrimaryContainer
    }

    StyledText {
        anchors.centerIn: parent
        visible: !root.spinning && root.letter !== ""
        text: root.letter
        font.pixelSize: Theme.fontSizeMedium
        font.weight: Theme.fontWeightMedium
        color: Theme.onPrimaryContainer
    }

    DLoadingIndicator {
        anchors.centerIn: parent
        visible: root.spinning
        size: root.width
        color: Theme.onPrimaryContainer
    }
}
