pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import "../../Common/Format.js" as Format

// What the row ends with, drawn only: the hover buttons fainter, then the fixed ones.
Row {
    id: buttons

    property string itemType: ""
    property bool hoverShown: true
    property int duration: 226

    function shown(zone) {
        return (UiConfig.item(itemType)?.zones[zone] ?? []).filter(i => !i.hidden && UiConfig.isKnown(i.type) && i.type !== "spacer").map(i => i.type);
    }

    anchors.verticalCenter: parent?.verticalCenter
    spacing: Theme.spacingS

    Repeater {
        model: buttons.hoverShown ? buttons.shown("hover") : []

        DIcon {
            required property string modelData
            anchors.verticalCenter: parent?.verticalCenter
            name: UiConfig.actionIcon(buttons.itemType, modelData)
            size: Theme.iconSizeSmall
            color: Theme.onSurface_38
        }
    }

    Repeater {
        model: buttons.shown("trailing")

        Loader {
            id: slot
            required property string modelData
            anchors.verticalCenter: parent?.verticalCenter
            sourceComponent: modelData === "duration" ? length : icon

            Component {
                id: length

                StyledText {
                    text: Format.duration(buttons.duration)
                    font.pixelSize: Theme.fontSizeSmall
                    color: Theme.surfaceVariantText
                }
            }

            Component {
                id: icon

                DIcon {
                    // the row draws Remove as a cross
                    name: slot.modelData === "remove" ? "close" : UiConfig.actionIcon(buttons.itemType, slot.modelData)
                    size: Theme.iconSizeSmall
                    color: Theme.surfaceVariantText
                }
            }
        }
    }
}
