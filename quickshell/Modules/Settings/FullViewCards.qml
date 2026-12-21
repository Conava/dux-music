pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The full view layout's own choice as cards with a window in miniature each: lyrics and queue in one panel or two, or
// with `controls` the bottom bar as a raised card or a flush bar.
PictureCards {
    id: root

    property bool controls: false

    objectName: "fullViewCards"
    name: controls ? I18n.tr("Full view controls", "now playing setting") : I18n.tr("Lyrics and queue", "now playing setting: how the full view's side panels are opened")
    columns: 2
    spacing: Theme.spacingS
    cardWidth: SettingsMetrics.choiceCardWidth
    cardColor: Theme.surfaceContainerHighest
    cardOutline: Theme.outlineVariant
    cardOutlineWidth: Theme.outlineWidth
    pictureHeight: SettingsMetrics.choicePictureHeight
    current: controls ? (UiConfig.cardControls ? "card" : "integrated") : (UiConfig.sideButtons ? "buttons" : "tabs")
    choices: controls ? [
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
    ] : [
        {
            "value": "tabs",
            "label": I18n.tr("One panel", "full view option: lyrics and queue as tabs of one panel"),
            "picture": onePicture
        },
        {
            "value": "buttons",
            "label": I18n.tr("Two panels", "full view option: lyrics and queue in a panel each"),
            "picture": twoPicture
        }
    ]
    onPicked: value => UiConfig.setNowPlaying(controls ? {
            "controls": value
        } : {
            "sidePanes": value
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

    // the cover, a line and what is under it, in the middle of the window
    component Player: Column {
        id: player

        property bool toggles: false

        width: Math.round((parent?.width ?? 0) * PlayerMetrics.sidePlayerShare)
        spacing: root.inset

        Rectangle {
            width: parent.width
            height: width
            radius: Theme.cornerRadiusXS
            color: Theme.primary
        }

        Mark {
            width: parent.width
        }

        Row {
            anchors.horizontalCenter: parent.horizontalCenter
            spacing: root.inset

            Repeater {
                model: player.toggles ? 2 : 1

                Mark {
                    width: player.toggles ? height : player.width / 2
                    color: player.toggles ? Theme.primary : Theme.outlineVariant
                }
            }
        }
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
        id: onePicture

        Frame {
            Player {
                anchors.centerIn: parent
            }

            Item {
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.bottom: parent.bottom
                anchors.margins: root.inset
                width: Math.round(parent.width * SettingsMetrics.fullPicturePaneShare)

                // the selector, its first half picked
                Mark {
                    id: selector
                    width: parent.width
                    height: root.inset * 2
                    color: SettingsMetrics.rowColor

                    Mark {
                        anchors.left: parent.left
                        width: parent.width / 2
                        height: parent.height
                        color: Theme.primary
                    }
                }

                Pane {
                    anchors.fill: parent
                    anchors.topMargin: selector.height + root.inset
                }
            }
        }
    }

    Component {
        id: twoPicture

        Frame {
            Player {
                anchors.centerIn: parent
                toggles: true
            }

            Repeater {
                model: 2

                Pane {
                    required property int index
                    x: index === 0 ? root.inset : parent.width - width - root.inset
                    y: root.inset
                    width: Math.round(parent.width * SettingsMetrics.fullPicturePaneShare)
                    height: parent.height - root.inset * 2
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
