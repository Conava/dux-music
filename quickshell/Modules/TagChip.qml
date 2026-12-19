import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/Scheme.js" as Scheme

// A mood or genre: tinted with its colour when it has one. tag is {id, name, color}.
StyledButton {
    id: chip

    required property var tag
    readonly property bool tinted: tag.color !== ""

    width: label.implicitWidth + Theme.spacingL * 2
    height: Theme.buttonHeightM
    radius: Theme.fullRadius(width, height)
    color: tinted ? Scheme.primaryContainer(tag.color, Theme.isLightMode, true) : Theme.secondaryContainer
    Accessible.role: Accessible.Button
    Accessible.name: tag.name

    StyledText {
        id: label
        anchors.centerIn: parent
        text: chip.tag.name
        font.pixelSize: Theme.fontSizeMedium
        font.weight: Theme.fontWeightMedium
        color: chip.tinted ? Theme.surfaceText : Theme.onSecondaryContainer
    }

    StateLayer {
        control: chip
        stateColor: chip.tinted ? Theme.surfaceText : Theme.onSecondaryContainer
    }

    // chips show a press with the state layer only
    DPressFeedback {
        control: chip
        depth: 0
    }
}
