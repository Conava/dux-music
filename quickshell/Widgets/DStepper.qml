pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Layouts
import qs.DCommon.Common
import qs.DCommon.Widgets

// Progress through numbered steps: dots joined by lines, a check on finished steps, the current one filled, a label
// under each dot. Reachable dots are buttons that emit activated(index).
Item {
    id: root

    // the step labels
    property var model: []
    property int currentIndex: 0
    // index -> bool; by default only earlier steps
    property var reachable: index => index < root.currentIndex
    // false shows only the current label
    property bool labelsShown: true

    signal activated(int index)

    readonly property real dotSize: Style.buttonHeightXXS
    // false until the first placement and the first bindings have landed, and while hidden, so nothing animates from step 0
    property bool settled: false
    readonly property bool animates: settled && !Style.reduceMotion

    onVisibleChanged: {
        if (!visible)
            settled = false;
        else
            Qt.callLater(() => root.settled = root.visible);
    }
    Component.onCompleted: Qt.callLater(() => root.settled = root.visible)

    implicitWidth: row.implicitWidth
    implicitHeight: row.implicitHeight
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    RowLayout {
        id: row

        anchors.fill: parent
        spacing: 0

        Repeater {
            model: root.model

            ColumnLayout {
                id: step

                required property int index
                required property string modelData
                readonly property bool isCurrent: index === root.currentIndex
                readonly property bool isDone: index < root.currentIndex
                readonly property bool isLast: index === root.model.length - 1
                readonly property bool canActivate: !isCurrent && root.reachable(index)

                Layout.fillWidth: !isLast
                Layout.preferredWidth: isLast ? -1 : 0
                Layout.minimumWidth: 0
                Layout.alignment: Qt.AlignTop
                spacing: Style.spacingS

                RowLayout {
                    Layout.fillWidth: true
                    spacing: Style.spacingS

                    StyledButton {
                        id: dot

                        // 1 once the step is done: the check scales in as the number fades out
                        property real doneness: step.isDone ? 1 : 0

                        Layout.preferredWidth: root.dotSize
                        Layout.preferredHeight: root.dotSize
                        enabled: step.canActivate
                        color: step.isCurrent ? Style.primary : step.isDone ? Style.primaryContainer : "transparent"
                        radius: width / 2
                        border.width: step.isCurrent || step.isDone ? 0 : Style.outlineWidthFocused
                        border.color: dot.enabled ? Style.outline : Style.outlineVariant
                        Accessible.name: (step.isCurrent ? I18n.tr("%1, step %2 of %3, current", "Accessible name of the current step in a progress indicator") : I18n.tr("%1, step %2 of %3", "Accessible name of a step in a progress indicator")).arg(step.modelData).arg(step.index + 1).arg(root.model.length)
                        onClicked: root.activated(step.index)

                        Behavior on color {
                            enabled: root.animates
                            DColorAnim {
                                duration: Style.expressiveDurations.expressiveFastEffects
                                easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
                            }
                        }

                        Behavior on doneness {
                            enabled: root.animates
                            DAnim {
                                duration: Style.expressiveDurations.expressiveFastEffects
                                easing.bezierCurve: Style.expressiveCurves.expressiveFastEffects
                            }
                        }

                        StyledText {
                            anchors.centerIn: parent
                            visible: opacity > 0
                            opacity: 1 - dot.doneness
                            text: String(step.index + 1)
                            color: step.isCurrent ? Style.onPrimary : dot.enabled ? Style.onSurfaceVariant : Style.onSurface_38
                            font.pixelSize: Style.fontSizeMedium
                            font.weight: Style.fontWeightMedium
                        }

                        DIcon {
                            anchors.centerIn: parent
                            name: "check"
                            size: Style.iconSizeSmall
                            color: Style.onPrimaryContainer
                            scale: dot.doneness
                            visible: scale > 0
                        }

                        StateLayer {
                            control: dot
                            disabled: !dot.enabled
                            stateColor: step.isCurrent ? Style.onPrimary : Style.onSurface
                            enabledCursorShape: Qt.PointingHandCursor
                        }

                        DPressFeedback {
                            control: dot
                            depth: 0
                        }

                        FocusRing {
                            visible: dot.visualFocus
                            radius: Style.fullRadius(width, height)
                        }
                    }

                    Rectangle {
                        id: track

                        visible: !step.isLast
                        Layout.fillWidth: true
                        Layout.preferredHeight: Style.outlineWidthFocused
                        radius: height / 2
                        color: Style.outlineVariant
                        clip: true
                        // the share of the line that is filled; animating it, not the width, keeps the fill on its track
                        // while the layout changes
                        property real fill: step.isDone ? 1 : 0

                        Behavior on fill {
                            enabled: root.animates
                            DAnim {
                                duration: Style.mediumDuration
                                easing.bezierCurve: Style.expressiveCurves.expressiveEffects
                            }
                        }

                        Rectangle {
                            // grows from the leading edge; the stepper's mirroring flips the anchor
                            anchors.left: parent.left
                            anchors.top: parent.top
                            anchors.bottom: parent.bottom
                            width: track.width * track.fill
                            color: Style.primary
                        }
                    }

                    Item {
                        visible: !step.isLast
                        Layout.preferredWidth: Style.spacingS
                    }
                }

                StyledText {
                    Layout.fillWidth: true
                    visible: root.labelsShown || step.isCurrent
                    text: step.modelData
                    horizontalAlignment: Text.AlignLeft
                    elide: Text.ElideRight
                    color: step.isCurrent ? Style.surfaceText : Style.onSurfaceVariant
                    font.pixelSize: Style.fontSizeMedium
                    font.weight: step.isCurrent ? Style.fontWeightBold : Style.fontWeightMedium
                }
            }
        }
    }
}
