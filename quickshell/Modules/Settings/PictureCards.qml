pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// Tiles with a small picture, a label and an optional description, one of them picked, in the look of the window layout tiles of the other Dux apps.
// A radio group with one Tab stop: the arrows move and pick. Cards are found as "<objectName>-<value>".
Grid {
    id: root

    // [{value, label, description (optional), picture: Component}]
    property var choices: []
    property string current: ""
    property string name: ""
    // 0 takes the height from the picture's width and `pictureRatio`
    property real pictureHeight: 0
    property real pictureRatio: SettingsMetrics.navPictureRatio
    property real cardWidth: 0
    // a group on a row of its own color needs a surface of its own
    property color cardColor: SettingsMetrics.rowColor
    property color cardOutline: Theme.outlineMedium
    property real cardOutlineWidth: Theme.layerOutlineWidth
    // off where the owner keeps the keyboard and calls step() itself, as in a menu
    property bool takesFocus: true
    // the tallest card, so that the cards of a row are as high as each other
    readonly property real cardHeight: {
        // itemAt() isn't observable, so the Repeater's arrivals and departures bump this
        const count = cardsChanged >= 0 ? cards.count : 0;
        let tallest = 0;
        for (let i = 0; i < count; i++)
            tallest = Math.max(tallest, (cards.itemAt(i) as Card)?.naturalHeight ?? 0);
        return tallest;
    }

    property int cardsChanged: 0

    signal picked(string value)

    function step(delta: int): void {
        const at = Math.max(0, choices.findIndex(c => c.value === current));
        const next = (at + delta + choices.length) % choices.length;
        // the focus moves first: a card that stops being a Tab stop can't keep it
        if (takesFocus)
            (cards.itemAt(next) as Card)?.forceActiveFocus();
        picked(choices[next].value);
    }

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true
    Accessible.role: Accessible.Grouping
    Accessible.name: name

    // the main window's seek shortcuts fire for the settings window's keys too
    Keys.onShortcutOverride: event => event.accepted = [Qt.Key_Left, Qt.Key_Right, Qt.Key_Up, Qt.Key_Down].includes(event.key) && event.modifiers === Qt.NoModifier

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
        readonly property real pad: Theme.spacingS
        readonly property real naturalHeight: content.implicitHeight + pad * 2

        height: Math.max(root.cardHeight, naturalHeight)
        implicitHeight: naturalHeight
        // only the picked card is a Tab stop
        focusPolicy: !root.takesFocus ? Qt.NoFocus : selected ? Qt.StrongFocus : Qt.ClickFocus
        radius: Theme.cornerRadiusM
        color: root.cardColor
        border.width: selected ? Theme.outlineWidthFocused : root.cardOutlineWidth
        border.color: selected ? Theme.primary : root.cardOutline
        Accessible.role: Accessible.RadioButton
        Accessible.name: modelData.label
        Accessible.description: modelData.description ?? ""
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

        Column {
            id: content
            x: card.pad
            y: card.pad
            width: card.width - card.pad * 2
            spacing: Theme.spacingXS

            Loader {
                id: picture
                width: parent.width
                height: root.pictureHeight > 0 ? root.pictureHeight : Math.round(width * root.pictureRatio)
                sourceComponent: card.modelData.picture
            }

            StyledText {
                width: parent.width
                topPadding: Theme.spacingXS
                text: card.modelData.label
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: card.selected ? Theme.primary : Theme.surfaceText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                width: parent.width
                visible: text !== ""
                text: card.modelData.description ?? ""
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.surfaceVariantText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        DPressFeedback {
            control: card
        }

        StateLayer {
            control: card
            stateColor: Theme.primary
        }

        FocusRing {
            visible: card.visualFocus
        }
    }

    Repeater {
        id: cards
        model: root.choices
        onItemAdded: root.cardsChanged++
        onItemRemoved: root.cardsChanged++

        Card {}
    }
}
