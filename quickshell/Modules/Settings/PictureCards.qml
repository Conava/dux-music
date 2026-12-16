pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// Cards with a small picture and a label, one of them picked. A radio group with one Tab stop: the arrows move and
// pick. Cards are found as "<objectName>-<value>".
Grid {
    id: root

    // [{value, label, picture: Component}]
    property var choices: []
    property string current: ""
    property string name: ""
    property real pictureHeight: 0
    property real cardWidth: 0
    property real cardRadius: Theme.cornerRadiusM
    property real labelSize: Theme.fontSizeSmall
    property color cardColor: Theme.surfaceContainerHighest

    signal picked(string value)

    function step(delta: int): void {
        const at = Math.max(0, choices.findIndex(c => c.value === current));
        const next = (at + delta + choices.length) % choices.length;
        // the focus moves first: a card that stops being a Tab stop can't keep it
        (cards.itemAt(next) as Card)?.forceActiveFocus();
        picked(choices[next].value);
    }

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true
    Accessible.role: Accessible.Grouping
    Accessible.name: name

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

    component Card: StyledButton {
        id: card

        required property var modelData
        readonly property bool selected: modelData.value === root.current

        objectName: root.objectName + "-" + modelData.value
        width: root.cardWidth
        implicitHeight: label.y + label.height + picture.y
        // only the picked card is a Tab stop
        focusPolicy: selected ? Qt.StrongFocus : Qt.ClickFocus
        radius: root.cardRadius
        color: root.cardColor
        border.width: selected ? Theme.outlineWidthFocused : Theme.outlineWidth
        border.color: selected ? Theme.primary : Theme.outlineVariant
        Accessible.role: Accessible.RadioButton
        Accessible.name: modelData.label
        Accessible.checked: selected
        onClicked: root.picked(modelData.value)

        Behavior on border.color {
            enabled: Theme.animationsEnabled
            ColorAnimation {
                duration: Theme.expressiveDurations.expressiveFastEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
            }
        }

        Loader {
            id: picture
            x: Theme.spacingXS + Theme.outlineWidthFocused
            y: x
            width: card.width - x * 2
            height: root.pictureHeight
            sourceComponent: card.modelData.picture
        }

        StyledText {
            id: label
            anchors.top: picture.bottom
            anchors.topMargin: Theme.spacingXS
            anchors.horizontalCenter: parent.horizontalCenter
            width: picture.width
            text: card.modelData.label
            font.pixelSize: root.labelSize
            font.weight: Theme.fontWeightMedium
            color: card.selected ? Theme.primary : Theme.surfaceText
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignHCenter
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

        Card {}
    }
}
