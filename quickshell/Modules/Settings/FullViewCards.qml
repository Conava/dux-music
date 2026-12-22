pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The bottom bar layout's controls as cards with a window in miniature each: a raised card or a flush bar.
PictureCards {
    id: root

    objectName: "fullViewCards"
    name: I18n.tr("Full view controls", "now playing setting")
    columns: 2
    spacing: Theme.spacingS
    cardWidth: SettingsMetrics.choiceCardWidth
    cardColor: Theme.surfaceContainerHighest
    cardOutline: Theme.outlineVariant
    cardOutlineWidth: Theme.outlineWidth
    pictureHeight: SettingsMetrics.choicePictureHeight
    current: UiConfig.cardControls ? "card" : "integrated"
    choices: [
        {
            "value": "card",
            "label": I18n.tr("Card", "full view controls option: a raised card"),
            "picture": cardPicture
        },
        {
            "value": "integrated",
            "label": I18n.tr("Integrated", "full view controls option: a bar flush with the view"),
            "picture": integratedPicture
        }
    ]
    onPicked: value => UiConfig.setNowPlaying({
            "controls": value
        })

    readonly property real inset: Theme.spacingXS

    component Frame: Rectangle {
        color: Theme.hostSurface
        radius: Theme.cornerRadiusS
    }

    component Pane: Rectangle {
        color: SettingsMetrics.rowColor
        radius: Theme.cornerRadiusXS
    }

    component Mark: Rectangle {
        height: Theme.spacingXS
        radius: Theme.fullRadius(width, height)
        color: Theme.outlineVariant
    }

    // the bottom bar layout: the cover with its lines, over the bar this holds
    component BarFrame: Frame {
        id: frame

        property real barMargin: 0
        property real barRadius: 0

        Rectangle {
            id: cover
            anchors.left: parent.left
            anchors.top: parent.top
            anchors.margins: root.inset
            width: height
            height: bar.y - root.inset * 2
            radius: Theme.cornerRadiusXS
            color: Theme.primary
        }

        Column {
            anchors.left: cover.right
            anchors.leftMargin: root.inset * 2
            anchors.verticalCenter: cover.verticalCenter
            spacing: root.inset

            Mark {
                width: Math.round(frame.width * 0.35)
            }

            Mark {
                width: Math.round(frame.width * 0.2)
            }
        }

        Pane {
            id: bar
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.bottom: parent.bottom
            anchors.margins: frame.barMargin
            height: SettingsMetrics.navPictureBarHeight
            radius: frame.barRadius
            bottomLeftRadius: Math.max(frame.barRadius, frame.radius - frame.barMargin)
            bottomRightRadius: bottomLeftRadius

            Row {
                anchors.centerIn: parent
                spacing: root.inset

                Repeater {
                    model: 3

                    Mark {
                        required property int index
                        width: index === 1 ? height * 2 : height
                        color: index === 1 ? Theme.primary : Theme.outlineVariant
                    }
                }
            }
        }
    }

    Component {
        id: cardPicture

        BarFrame {
            barMargin: root.inset
            barRadius: Theme.cornerRadiusXS
        }
    }

    Component {
        id: integratedPicture
        BarFrame {}
    }
}
