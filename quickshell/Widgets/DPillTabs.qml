pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Widgets

// Tabs of equal width in a round track. A filled pill slides under the selected one, which alone shows its icon.
// model: [{text, icon}]. Left and Right, Home and End select while it has the focus.
Item {
    id: root

    property var model: []
    property int currentIndex: 0
    property color trackColor: Style.surfaceContainer
    property color selectedColor: Style.primaryContainer
    property color selectedContentColor: Style.onPrimaryContainer
    property color contentColor: Style.onSurfaceVariant

    readonly property int count: model.length
    readonly property real padding: Style.spacingXS
    readonly property real entryWidth: count > 0 ? (width - padding * 2) / count : 0
    readonly property bool animates: visible && !Style.reduceMotion && !Style.motionOff

    signal activated(int index)

    // the pill's place in entries: a resize moves it at once, only a selection slides it
    property real position: Math.max(0, currentIndex)
    Behavior on position {
        enabled: root.animates
        DAnim {
            duration: Style.expressiveDurations.expressiveFastSpatial
            easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
        }
    }

    // a start-based offset in the reading direction
    function startX(offset, itemWidth) {
        return I18n.isRtl ? width - offset - itemWidth : offset;
    }

    implicitWidth: Style.fieldDefaultWidth
    implicitHeight: Style.buttonHeightM + padding * 2
    activeFocusOnTab: true
    LayoutMirroring.enabled: false
    LayoutMirroring.childrenInherit: true
    Accessible.role: Accessible.PageTabList

    Keys.onPressed: event => {
        if (count === 0 || event.modifiers & (Qt.ControlModifier | Qt.AltModifier | Qt.MetaModifier))
            return;
        let next = currentIndex;
        switch (event.key) {
        case Qt.Key_Left:
        case Qt.Key_Right:
            next = (currentIndex + ((event.key === Qt.Key_Right) !== I18n.isRtl ? 1 : -1) + count) % count;
            break;
        case Qt.Key_Home:
            next = 0;
            break;
        case Qt.Key_End:
            next = count - 1;
            break;
        default:
            return;
        }
        event.accepted = true;
        if (next !== currentIndex)
            activated(next);
    }

    Rectangle {
        anchors.fill: parent
        radius: Style.fullRadius(width, height)
        color: root.trackColor
    }

    Rectangle {
        x: root.startX(root.padding + root.position * root.entryWidth, width)
        y: root.padding
        width: root.entryWidth
        height: root.height - root.padding * 2
        radius: Style.fullRadius(width, height)
        color: root.selectedColor
        visible: root.count > 0

        FocusRing {
            visible: root.activeFocus
        }
    }

    Repeater {
        model: root.model

        StyledButton {
            id: entry
            required property var modelData
            required property int index
            readonly property bool selected: root.currentIndex === index
            readonly property color contentColor: selected ? root.selectedContentColor : root.contentColor

            x: root.startX(root.padding + index * root.entryWidth, width)
            y: root.padding
            width: root.entryWidth
            height: root.height - root.padding * 2
            radius: Style.fullRadius(width, height)
            color: "transparent"
            focusPolicy: Qt.NoFocus
            Accessible.role: Accessible.PageTab
            Accessible.name: modelData.text
            Accessible.selected: selected
            onClicked: {
                if (!selected)
                    root.activated(index);
            }

            StateLayer {
                control: entry
                stateColor: entry.contentColor
            }

            DPressFeedback {
                control: entry
                depth: 0
                rippleColor: entry.contentColor
            }

            // 1 with the icon beside the label
            property real iconReveal: selected ? 1 : 0
            Behavior on iconReveal {
                enabled: root.animates
                DAnim {
                    duration: Style.expressiveDurations.expressiveEffects
                    easing.bezierCurve: Style.expressiveCurves.expressiveEffects
                }
            }

            Row {
                anchors.centerIn: parent

                Item {
                    anchors.verticalCenter: parent.verticalCenter
                    width: (icon.width + Style.spacingS) * entry.iconReveal
                    height: icon.height

                    DIcon {
                        id: icon
                        x: I18n.isRtl ? parent.width - width : 0
                        name: entry.modelData.icon ?? ""
                        size: Style.iconSize
                        filled: true
                        color: entry.contentColor
                        opacity: entry.iconReveal
                    }
                }

                StyledText {
                    anchors.verticalCenter: parent.verticalCenter
                    width: Math.min(implicitWidth, entry.width - icon.width - Style.spacingS - Style.spacingM * 2)
                    text: entry.modelData.text
                    font.pixelSize: Style.fontSizeLarge
                    font.weight: Style.fontWeightMedium
                    color: entry.contentColor
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                }
            }
        }
    }
}
