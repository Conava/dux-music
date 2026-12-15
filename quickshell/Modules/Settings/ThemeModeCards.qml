pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// Three cards that pick the color mode (System, Light, Dark), each a small window painted in its mode with the
// colors in use. A radio group with one Tab stop: the arrows move and pick. The cards shrink to fit one row and
// wrap below their minimum width.
Flow {
    id: root

    // "auto", "light" or "dark"
    property string mode: "auto"

    signal picked(string mode)

    readonly property real cardWidth: Math.max(PlayerMetrics.modeCardMinWidth, Math.min(PlayerMetrics.modeCardWidth, (width - spacing * (choices.length - 1)) / choices.length))

    readonly property var choices: [
        {
            "mode": "auto",
            "label": I18n.tr("System", "theme mode"),
            "icon": "brightness_auto"
        },
        {
            "mode": "light",
            "label": I18n.tr("Light", "theme mode"),
            "icon": "light_mode"
        },
        {
            "mode": "dark",
            "label": I18n.tr("Dark", "theme mode"),
            "icon": "dark_mode"
        }
    ]

    function focusSelected(): void {
        for (let i = 0; i < cards.count; i++) {
            const card = cards.itemAt(i) as ModeCard;
            if (card?.selected) {
                card.forceActiveFocus();
                return;
            }
        }
    }

    function step(delta: int): void {
        const i = choices.findIndex(c => c.mode === mode);
        const next = (Math.max(0, i) + delta + choices.length) % choices.length;
        // the focus moves first: a card that stops being a Tab stop can't keep it
        (cards.itemAt(next) as ModeCard)?.forceActiveFocus();
        picked(choices[next].mode);
    }

    spacing: Theme.spacingM
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true
    Accessible.role: Accessible.Grouping
    Accessible.name: I18n.tr("Color mode", "appearance setting for light or dark")

    // Right and Left mean the screen side, so RTL flips the logical step.
    Keys.onPressed: event => {
        const forward = event.key === Qt.Key_Right || event.key === Qt.Key_Down;
        const backward = event.key === Qt.Key_Left || event.key === Qt.Key_Up;
        if (!forward && !backward)
            return;
        const horizontal = event.key === Qt.Key_Left || event.key === Qt.Key_Right;
        event.accepted = true;
        step((forward ? 1 : -1) * (horizontal && I18n.isRtl ? -1 : 1));
    }

    // A window in miniature: rail, title bar, now playing pill, tiles and two buttons, in one mode's colors.
    component WindowPreview: Rectangle {
        id: window

        required property bool light
        readonly property var c: Theme.previewColors(light)

        color: c.surface
        radius: Theme.cornerRadiusL
        border.width: Theme.outlineWidth
        border.color: c.outlineVariant

        Row {
            anchors.fill: parent
            anchors.margins: Theme.spacingS
            spacing: Theme.spacingS

            Column {
                width: Theme.spacingL
                height: parent.height
                spacing: Theme.spacingS
                topPadding: Theme.spacingXS

                Repeater {
                    model: 4

                    Item {
                        required property int index
                        width: Theme.spacingL
                        height: Theme.spacingM

                        Rectangle {
                            anchors.centerIn: parent
                            width: Theme.spacingM
                            height: width
                            radius: Theme.fullRadius(width, height)
                            color: parent.index === 0 ? window.c.primary : window.c.outlineVariant
                        }
                    }
                }
            }

            Rectangle {
                width: parent.width - Theme.spacingL - parent.spacing
                height: parent.height
                radius: Theme.cornerRadiusM
                color: window.c.surfaceContainer

                Column {
                    anchors.fill: parent
                    anchors.margins: Theme.spacingS
                    spacing: Theme.spacingS

                    Rectangle {
                        width: parent.width * 0.3
                        height: Theme.spacingS
                        radius: Theme.fullRadius(width, height)
                        color: window.c.primary
                    }

                    Rectangle {
                        width: parent.width
                        height: Theme.spacingXL
                        radius: Theme.cornerRadiusS
                        color: window.c.primaryContainer

                        Rectangle {
                            anchors.verticalCenter: parent.verticalCenter
                            anchors.left: parent.left
                            anchors.leftMargin: Theme.spacingXS
                            width: Theme.spacingL
                            height: width
                            radius: Theme.cornerRadiusXS
                            color: window.c.primary
                        }

                        Rectangle {
                            anchors.verticalCenter: parent.verticalCenter
                            anchors.right: parent.right
                            anchors.rightMargin: Theme.spacingS
                            width: Theme.spacingM
                            height: width
                            radius: Theme.fullRadius(width, height)
                            color: window.c.primary
                        }
                    }

                    Row {
                        id: tiles
                        width: parent.width
                        spacing: Theme.spacingXS

                        Repeater {
                            model: 4

                            Rectangle {
                                required property int index
                                width: (tiles.width - Theme.spacingXS * 3) / 4
                                height: width
                                radius: Theme.cornerRadiusXS
                                color: index % 2 === 0 ? window.c.surfaceContainerHigh : window.c.primaryContainer
                                border.width: index % 2 === 0 ? Theme.outlineWidth : 0
                                border.color: window.c.outlineVariant
                            }
                        }
                    }
                }
            }
        }
    }

    component ModeCard: StyledButton {
        id: card

        required property var modelData
        required property int index
        readonly property bool selected: modelData.mode === root.mode

        objectName: "modeCard-" + modelData.mode
        width: root.cardWidth
        implicitHeight: PlayerMetrics.modePreviewHeight + label.height + Theme.spacingS * 3
        // only the picked card is a Tab stop
        focusPolicy: selected ? Qt.StrongFocus : Qt.ClickFocus
        radius: Theme.cornerRadiusXL
        color: selected ? Theme.primaryContainer : Theme.surfaceContainerHigh
        border.width: Theme.outlineWidthFocused
        border.color: selected ? Theme.primary : Theme.outlineVariant
        Accessible.role: Accessible.RadioButton
        Accessible.name: modelData.label
        Accessible.checked: selected
        onClicked: root.picked(modelData.mode)

        Behavior on color {
            enabled: Theme.animationsEnabled
            ColorAnimation {
                duration: Theme.expressiveDurations.expressiveFastEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
            }
        }

        Behavior on border.color {
            enabled: Theme.animationsEnabled
            ColorAnimation {
                duration: Theme.expressiveDurations.expressiveFastEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
            }
        }

        Item {
            id: preview
            x: Theme.spacingS
            y: Theme.spacingS
            width: card.width - Theme.spacingS * 2
            height: PlayerMetrics.modePreviewHeight
            Accessible.ignored: true

            WindowPreview {
                anchors.fill: parent
                light: card.modelData.mode !== "dark"
            }

            // System shows the light window on one half and the dark one on the other
            Item {
                visible: card.modelData.mode === "auto"
                anchors.top: parent.top
                anchors.bottom: parent.bottom
                anchors.left: parent.left
                width: parent.width / 2
                clip: true

                WindowPreview {
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    anchors.left: parent.left
                    width: preview.width
                    light: false
                }
            }
        }

        Row {
            id: label
            anchors.top: preview.bottom
            anchors.topMargin: Theme.spacingS
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingM
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingM
            spacing: Theme.spacingS

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: card.modelData.icon
                size: Theme.iconSizeSmall
                color: card.selected ? Theme.onPrimaryContainer : Theme.surfaceVariantText
            }

            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                width: parent.width - Theme.iconSizeSmall - Theme.iconSize - parent.spacing * 2
                text: card.modelData.label
                font.pixelSize: Theme.fontSizeMedium
                font.weight: card.selected ? Theme.fontWeightMedium : Font.Normal
                color: card.selected ? Theme.onPrimaryContainer : Theme.surfaceVariantText
                elide: Text.ElideRight
            }

            Rectangle {
                anchors.verticalCenter: parent.verticalCenter
                width: Theme.iconSize
                height: width
                radius: Theme.fullRadius(width, height)
                color: Theme.primary
                scale: card.selected ? 1 : 0

                Behavior on scale {
                    enabled: Theme.animationsEnabled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.expressiveFastEffects
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                    }
                }

                DIcon {
                    anchors.centerIn: parent
                    name: "check"
                    size: Theme.iconSizeSmall
                    color: Theme.primaryText
                }
            }
        }

        DPressFeedback {
            control: card
        }

        StateLayer {
            control: card
            stateColor: Theme.onSurface
        }

        FocusRing {
            visible: card.visualFocus
        }
    }

    Repeater {
        id: cards
        model: root.choices

        ModeCard {}
    }
}
