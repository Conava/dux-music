pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets

// What an empty shelf shows in Home's edit mode: quiet outlines at its size and one line on when it fills.
Column {
    id: root

    // "tiles" | "rows" | "chips"
    property string layout: "tiles"
    property string hint: ""
    property real tileWidth: PlayerMetrics.shelfArtSize
    property real captionHeight: PlayerMetrics.gridCaptionHeight
    property int rows: 3

    objectName: "shelfOutline"
    spacing: Theme.spacingS

    component Outline: Rectangle {
        color: "transparent"
        border.width: Theme.outlineWidth
        border.color: Theme.outlineVariant
    }

    StyledText {
        width: parent.width
        text: root.hint
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        horizontalAlignment: Text.AlignLeft
    }

    Row {
        visible: root.layout !== "rows"
        spacing: root.layout === "chips" ? Theme.spacingS : Theme.spacingXS + PlayerMetrics.tileInset * 2

        Repeater {
            model: root.layout === "rows" ? 0 : Math.max(1, Math.floor(root.width / ((root.layout === "chips" ? Theme.buttonHeightXS * 3 : root.tileWidth) + Theme.spacingXS + PlayerMetrics.tileInset * 2)))

            Outline {
                width: root.layout === "chips" ? Theme.buttonHeightXS * 3 : root.tileWidth
                height: root.layout === "chips" ? Theme.buttonHeightXS : root.tileWidth + root.captionHeight
                radius: root.layout === "chips" ? Theme.cornerRadiusS : Theme.cornerRadiusL
            }
        }
    }

    Column {
        visible: root.layout === "rows"
        width: parent.width
        spacing: Theme.groupedListGap

        Repeater {
            model: root.layout === "rows" ? root.rows : 0

            Outline {
                width: parent.width
                height: PlayerMetrics.listRowHeight
                radius: Theme.cornerRadiusM
            }
        }
    }
}
