pragma ComponentBehavior: Bound

import QtQuick
import Quickshell.Widgets
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets
import "../../DCommon/Common/WheelInput.js" as WheelInput

// One card per named theme, each painted in its own colors for the current color mode: a swatch, a strip of the
// theme's key colors, its name and the mode's variant. A radio group with one Tab stop: the arrows move and pick.
// The cards share the width evenly in a grid that wraps below their minimum width, or sit in one row that scrolls
// sideways.
FocusScope {
    id: root

    // the picked theme id; one that isn't offered shows as the first
    property string preset: ""
    // one row that scrolls sideways, for a narrow place
    property bool singleRow: false

    signal picked(string id)

    // the method a scrolling ancestor takes a forwarded wheel with
    readonly property string forwardName: "forwardWheel"
    // the page that has the wheel until it stops
    property var wheelPage: null

    readonly property var names: Theme.presetNames()
    readonly property string current: names.indexOf(preset) >= 0 ? preset : names[0]
    readonly property int columns: Math.max(1, Math.floor((width + Theme.spacingM) / (PlayerMetrics.themeCardMinWidth + Theme.spacingM)))
    readonly property real cardWidth: singleRow ? PlayerMetrics.themeCardMinWidth : Math.floor((width - Theme.spacingM * (columns - 1)) / columns)
    readonly property real cardSpacing: Theme.spacingM

    implicitHeight: singleRow ? row.implicitHeight : grid.implicitHeight
    height: implicitHeight

    // The nearest scrolling ancestor that takes a forwarded wheel, beyond this item.
    function pageBehind(): var {
        for (let item = parent; item; item = item.parent) {
            if (typeof item[forwardName] === "function")
                return item;
        }
        return null;
    }

    // DHorizontalList hands a vertical wheel to the nearest item that has this function, so this item decides:
    // the page keeps the wheel while it can scroll, else the row scrolls sideways. Down moves on to the next
    // cards, which is leftwards in RTL.
    function forwardWheel(event: var): void {
        const page = pageBehind();
        if (page && page.contentHeight > page.height) {
            page[forwardName](event);
            wheelPage = page;
            return;
        }
        wheelPage = null;
        const delta = WheelInput.sidewaysDelta(event, row.mouseWheelSpeed) * (I18n.isRtl ? -1 : 1);
        const maxX = Math.max(row.originX, row.contentWidth - row.width + row.originX);
        row.contentX = Math.max(row.originX, Math.min(maxX, row.contentX - delta));
    }

    function forwardWheelEnd(): void {
        if (wheelPage)
            wheelPage[forwardName + "End"]?.();
        wheelPage = null;
    }

    function cardAt(i: int): var {
        return singleRow ? row.itemAtIndex(i) : cards.itemAt(i);
    }

    function pick(next: int): void {
        if (singleRow)
            row.positionViewAtIndex(next, ListView.Contain);
        // the focus moves first: a card that stops being a Tab stop can't keep it
        cardAt(next)?.forceActiveFocus();
        picked(names[next]);
    }

    // The card a key moves to, -1 for none. Up and Down move by a row in the grid and are none at its first and
    // last row, so the page takes them; a card with no card below it goes to the last one.
    function target(key: int): int {
        const i = Math.max(0, names.indexOf(current));
        const last = names.length - 1;
        switch (key) {
        case Qt.Key_Home:
            return 0;
        case Qt.Key_End:
            return last;
        case Qt.Key_Left:
        case Qt.Key_Right:
            // Left and Right mean the screen side, so RTL flips the logical step
            return Math.max(0, Math.min(last, i + ((key === Qt.Key_Right) !== I18n.isRtl ? 1 : -1)));
        case Qt.Key_Up:
            return singleRow || i < columns ? -1 : i - columns;
        case Qt.Key_Down:
            return singleRow || Math.floor(i / columns) >= Math.floor(last / columns) ? -1 : Math.min(last, i + columns);
        }
        return -1;
    }

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true
    Accessible.role: Accessible.Grouping
    Accessible.name: I18n.tr("Preset", "appearance setting")

    Keys.onPressed: event => {
        const next = target(event.key);
        // the ends of a row stop the key instead of wrapping
        const edge = event.key === Qt.Key_Left || event.key === Qt.Key_Right || event.key === Qt.Key_Home || event.key === Qt.Key_End;
        if (next < 0 && !edge)
            return;
        event.accepted = true;
        if (next !== Math.max(0, names.indexOf(current)))
            pick(next);
    }

    component ThemeCard: StyledButton {
        id: card

        required property string modelData
        readonly property bool selected: modelData === root.current
        // the theme's own colors for the mode in use, whatever the app shows
        readonly property var colors: Theme.presetColors(modelData)
        readonly property string variant: Theme.presetVariant(modelData)

        // tighter in the single row, which has less height to spare
        readonly property real gap: root.singleRow ? Theme.spacingXS : Theme.spacingS

        objectName: "themeCard-" + modelData
        width: root.cardWidth
        implicitHeight: swatch.height + stripBar.height + label.height + card.gap * 4
        // only the picked card is a Tab stop
        focusPolicy: selected ? Qt.StrongFocus : Qt.ClickFocus
        radius: selected ? Theme.cornerRadiusXL : Theme.cornerRadiusL
        color: selected ? Theme.primaryContainer : Theme.surfaceContainerHigh
        border.width: Theme.outlineWidthFocused
        border.color: selected ? Theme.primary : Theme.outlineVariant
        Accessible.role: Accessible.RadioButton
        Accessible.name: Theme.presetLabel(modelData) + (variant !== "" ? " " + variant : "")
        Accessible.checked: selected
        onClicked: root.picked(modelData)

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

        Behavior on radius {
            enabled: Theme.animationsEnabled
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.standard
            }
        }

        Rectangle {
            id: swatch
            x: Theme.spacingS
            y: card.gap
            width: card.width - Theme.spacingS * 2
            height: root.singleRow ? PlayerMetrics.themeRowSwatchHeight : PlayerMetrics.themeSwatchHeight
            radius: card.selected ? Theme.cornerRadiusL : Theme.cornerRadiusM
            color: card.colors.surfaceContainer
            Accessible.ignored: true

            StyledText {
                anchors.left: parent.left
                anchors.leftMargin: Theme.spacingS
                anchors.top: root.singleRow ? undefined : parent.top
                anchors.topMargin: Theme.spacingS
                anchors.verticalCenter: root.singleRow ? parent.verticalCenter : undefined
                text: "Aa"
                font.pixelSize: root.singleRow ? Theme.fontSizeMedium : Theme.fontSizeLarge
                font.weight: Theme.fontWeightMedium
                color: card.colors.surfaceText
            }

            Rectangle {
                anchors.right: parent.right
                anchors.rightMargin: Theme.spacingS
                anchors.bottom: root.singleRow ? undefined : parent.bottom
                anchors.bottomMargin: Theme.spacingS
                anchors.verticalCenter: root.singleRow ? parent.verticalCenter : undefined
                width: PlayerMetrics.themePillWidth
                height: PlayerMetrics.themePillHeight
                radius: Theme.fullRadius(width, height)
                color: card.colors.primary

                DIcon {
                    anchors.centerIn: parent
                    name: "play_arrow"
                    size: Theme.iconSizeSmall
                    color: card.colors.primaryText
                }
            }
        }

        ClippingRectangle {
            id: stripBar
            anchors.top: swatch.bottom
            anchors.topMargin: card.gap
            x: Theme.spacingS
            width: swatch.width
            height: root.singleRow ? PlayerMetrics.themeRowStripHeight : PlayerMetrics.themeStripHeight
            radius: Theme.fullRadius(width, height)
            color: "transparent"
            Accessible.ignored: true

            Row {
                anchors.fill: parent

                Repeater {
                    model: Theme.presetStrip(card.modelData)

                    Rectangle {
                        required property string modelData
                        width: stripBar.width / 5
                        height: stripBar.height
                        color: modelData
                    }
                }
            }
        }

        Row {
            id: label
            anchors.top: stripBar.bottom
            anchors.topMargin: card.gap
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingM
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingM
            spacing: Theme.spacingS

            Column {
                anchors.verticalCenter: parent.verticalCenter
                width: parent.width - Theme.iconSize - parent.spacing

                StyledText {
                    width: parent.width
                    text: Theme.presetLabel(card.modelData)
                    wrapMode: Text.NoWrap
                    font.pixelSize: Theme.fontSizeMedium
                    font.weight: Theme.fontWeightMedium
                    color: card.selected ? Theme.onPrimaryContainer : Theme.surfaceText
                    elide: Text.ElideRight
                    horizontalAlignment: Text.AlignLeft
                }

                // a no-break space keeps every card as tall as one with a variant
                StyledText {
                    width: parent.width
                    text: card.variant !== "" ? card.variant : "\u00a0"
                    font.pixelSize: Theme.fontSizeSmall
                    color: card.selected ? Theme.onPrimaryContainer : Theme.surfaceVariantText
                    elide: Text.ElideRight
                    horizontalAlignment: Text.AlignLeft
                }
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

    Flow {
        id: grid
        width: root.width
        visible: !root.singleRow
        spacing: root.cardSpacing

        Repeater {
            id: cards
            model: root.singleRow ? [] : root.names

            ThemeCard {}
        }
    }

    DHorizontalList {
        id: row
        objectName: "themeRow"
        width: root.width
        implicitHeight: contentItem.childrenRect.height
        visible: root.singleRow
        spacing: root.cardSpacing
        model: root.singleRow ? root.names : []
        reuseItems: false
        keyNavigationEnabled: false
        // the picked card is in view when the row opens
        onModelChanged: if (root.singleRow)
            positionViewAtIndex(Math.max(0, root.names.indexOf(root.current)), ListView.Center)

        delegate: ThemeCard {}
    }
}
