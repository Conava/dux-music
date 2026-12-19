pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// Titled chips of moods or genres in a wrapping row; list is [{id, name, color}].
Column {
    id: tags

    required property string title
    required property var list
    signal picked(var tag)

    width: parent?.width ?? 0
    visible: list.length > 0
    spacing: Theme.spacingS

    StyledText {
        width: parent.width
        text: tags.title
        font.pixelSize: Theme.fontSizeLarge
        font.weight: Theme.fontWeightMedium
        color: Theme.surfaceText
        horizontalAlignment: Text.AlignLeft
    }

    Flow {
        width: parent.width
        spacing: Theme.spacingS

        Repeater {
            model: tags.list

            TagChip {
                required property var modelData
                tag: modelData
                onClicked: tags.picked(modelData)
            }
        }
    }
}
