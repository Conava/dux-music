pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// M3 navigation rail that morphs between collapsed (labels under the icons) and expanded (icon and label side by side
// in a full-width pill) with `expansion`, 0 to 1. Same model and signals as DNavigationBar ([{text, icon}],
// currentIndex, activated).
FocusScope {
    id: root

    property var model: []
    property int currentIndex: -1
    // 0 collapsed, 1 expanded; animate it from outside, the rail follows every frame
    property real expansion: 1
    // the state expansion heads for. The labels under the icons fade out as soon as it flips to wide, so hold expansion
    // back for expressiveFastEffects on the way there
    property bool expanded: expansion >= 0.5

    // false: the arrows stop at the first and last entry and emit `edged` (-1 or 1) instead of wrapping around
    property bool wrapping: true

    signal activated(int index)
    signal edged(int direction)

    // room around the destinations so the clipped view doesn't cut their focus ring
    readonly property real ringRoom: Style.focusRingOffset + Style.focusRingWidth
    // false: collapsed, the icons stand alone, with tooltips
    property bool collapsedLabels: true
    // what stands on the surface behind the rail; the owner sets them when that surface asks for more contrast
    property color mutedColor: Style.onSurfaceVariant
    property color selectedLabelColor: Style.secondary
    property color pillColor: Style.selectedContainer
    // An entry keeps its height and its icon's place while the rail widens. The icon is centred in the first
    // navigationHeight of it, which the expanded pill fills; a label under the icon makes the entry higher.
    readonly property real plainHeight: Style.navigationHeight
    readonly property real labelledHeight: Math.max(plainHeight, (plainHeight + Style.navigationIndicatorHeight) / 2 + Style.spacingXS + Math.ceil(underMetrics.height))
    readonly property real entryHeight: collapsedLabels ? labelledHeight : plainHeight
    readonly property real entrySpacing: Style.spacingXS
    // the icons stay on the collapsed rail's centre line, so a button above them lines up in both states
    readonly property real iconStart: (Style.navigationRailWidth - Style.iconSize) / 2
    // the labels under the icons show only in the narrow rail at rest
    readonly property bool underLabelsShown: collapsedLabels && !expanded && expansion <= 0
    // the labels beside the icons stay at their place and width in the wide rail; the widening edge uncovers them,
    // from where they start to the wide rail's edge
    readonly property real sideLabelStart: iconStart + Style.iconSize + Style.spacingM
    readonly property real sideLabelWidth: Style.navigationRailWidth * 2 - Style.spacingM * 2 - Style.spacingL - iconStart - Style.iconSize
    readonly property real sideLabelReveal: Math.min(sideLabelWidth, (Style.navigationRailWidth * 2 - sideLabelStart) * expansion)

    function mix(from, to) {
        return from + (to - from) * expansion;
    }

    FontMetrics {
        id: underMetrics
        font.family: Style.fontFor("ui")
        font.pixelSize: Style.fontSizeSmall
        font.weight: Style.fontWeightMedium
    }

    component LabelFade: Behavior {
        id: fade
        readonly property bool leaving: root.expanded
        // a rail shown or set up at its width lands at once
        enabled: !Style.reduceMotion && root.visible
        NumberAnimation {
            duration: fade.leaving ? Style.expressiveDurations.expressiveFastEffects : Style.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: fade.leaving ? Style.expressiveCurves.emphasizedAccel : Style.expressiveCurves.expressiveEffects
        }
    }

    implicitWidth: Style.navigationRailWidth * (1 + expansion)
    activeFocusOnTab: true
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true
    Accessible.role: Accessible.PageTabList

    Keys.onPressed: event => {
        const count = model.length;
        if (count === 0)
            return;
        switch (event.key) {
        case Qt.Key_Return:
        case Qt.Key_Enter:
        case Qt.Key_Space:
            // a one-entry rail with nothing selected has no other way to be activated
            if (event.isAutoRepeat || currentIndex >= 0 || count !== 1)
                return;
            activated(0);
            break;
        case Qt.Key_Down:
            if (!wrapping) {
                // a rail whose entry isn't selected (currentIndex -1) enters at its first entry, or hands over when it has one
                if (count === 1 || currentIndex >= count - 1)
                    edged(1);
                else
                    activated(currentIndex + 1);
                break;
            }
            activated((Math.max(0, currentIndex) + 1) % count);
            break;
        case Qt.Key_Up:
            if (!wrapping && currentIndex <= 0) {
                edged(-1);
                break;
            }
            activated((Math.max(0, currentIndex) - 1 + count) % count);
            break;
        case Qt.Key_Home:
            activated(0);
            break;
        case Qt.Key_End:
            activated(count - 1);
            break;
        default:
            return;
        }
        event.accepted = true;
    }

    DFlickable {
        anchors.fill: parent
        contentWidth: width
        contentHeight: column.height + column.y * 2
        fadeEdges: false
        clip: true

        Column {
            id: column
            x: root.mix(0, Style.spacingM)
            y: root.ringRoom
            width: parent.width - x * 2
            spacing: root.entrySpacing

            Repeater {
                model: root.model

                StyledButton {
                    id: destination
                    required property var modelData
                    required property int index
                    readonly property bool selected: root.currentIndex === index

                    width: column.width
                    height: root.entryHeight
                    radius: Style.fullRadius(width, height)
                    color: "transparent"
                    focusPolicy: Qt.NoFocus
                    Accessible.role: Accessible.PageTab
                    Accessible.name: modelData?.text ?? ""
                    Accessible.selected: selected
                    onClicked: root.activated(index)

                    DPressFeedback {
                        control: destination
                        depth: 0
                    }

                    // the indicator collapsed, the whole destination expanded; a press shows the state layer only
                    Item {
                        id: pill
                        x: root.mix((destination.width - Style.navigationIndicatorWidth) / 2, 0)
                        y: (root.plainHeight - height) / 2
                        width: root.mix(Style.navigationIndicatorWidth, destination.width)
                        height: root.mix(Style.navigationIndicatorHeight, root.plainHeight)

                        Rectangle {
                            anchors.fill: parent
                            radius: Style.fullRadius(width, height)
                            color: destination.selected ? root.pillColor : "transparent"

                            StateLayer {
                                control: destination
                                stateColor: destination.selected ? Style.onSelectedContainer : Style.onSurface
                                tooltipText: root.expansion > 0 || root.collapsedLabels && !under.truncated ? null : destination.modelData?.text ?? null
                                tooltipSide: I18n.isRtl ? "left" : "right"
                            }
                        }

                        // the destinations take no focus; the rail shows where the keyboard is
                        FocusRing {
                            visible: root.activeFocus && (destination.selected || (root.currentIndex < 0 && root.model.length === 1))
                            radius: Style.fullRadius(width, height)
                        }

                        DBrandIcon {
                            id: icon
                            objectName: root.objectName + "Icon"
                            readonly property real start: root.iconStart - column.x - pill.x
                            x: I18n.isRtl ? pill.width - width - start : start
                            anchors.verticalCenter: parent.verticalCenter
                            name: destination.modelData?.icon ?? ""
                            brand: destination.modelData?.brand ?? ""
                            size: Style.iconSize
                            filled: destination.selected
                            color: destination.selected ? Style.onSelectedContainer : root.mutedColor
                        }

                        // the uncovered part of the label; it clips only while the rail moves
                        Item {
                            objectName: root.objectName + "Reveal"
                            anchors.left: icon.right
                            anchors.leftMargin: Style.spacingM
                            anchors.verticalCenter: parent.verticalCenter
                            width: root.sideLabelReveal
                            height: side.implicitHeight
                            visible: width > 0
                            clip: width < root.sideLabelWidth

                            StyledText {
                                id: side
                                objectName: root.objectName + "Label"
                                anchors.left: parent.left
                                width: root.sideLabelWidth
                                text: destination.modelData?.text ?? ""
                                font.pixelSize: Style.fontSizeMedium
                                font.weight: Style.fontWeightMedium
                                color: destination.selected ? Style.onSelectedContainer : root.mutedColor
                                elide: Text.ElideRight
                                wrapMode: Text.NoWrap
                            }
                        }
                    }

                    Item {
                        // centred on the icon, so it doesn't drift while it fades out
                        readonly property real start: (Style.navigationRailWidth - width) / 2 - column.x
                        x: I18n.isRtl ? destination.width - width - start : start
                        // under the indicator's place, so the pill growing over it doesn't push it down
                        y: (root.plainHeight + Style.navigationIndicatorHeight) / 2 + Style.spacingXS
                        width: Style.navigationRailWidth - Style.spacingXS * 2
                        height: under.implicitHeight
                        visible: opacity > 0
                        opacity: root.underLabelsShown ? 1 : 0

                        LabelFade on opacity {}

                        StyledText {
                            id: under
                            width: parent.width
                            text: destination.modelData?.text ?? ""
                            font.pixelSize: Style.fontSizeSmall
                            font.weight: Style.fontWeightMedium
                            horizontalAlignment: Text.AlignHCenter
                            elide: Text.ElideRight
                            wrapMode: Text.NoWrap
                            color: destination.selected ? root.selectedLabelColor : root.mutedColor
                        }
                    }
                }
            }
        }
    }
}
