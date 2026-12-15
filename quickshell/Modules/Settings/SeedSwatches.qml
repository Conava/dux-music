pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../../Common/StockTheme.js" as StockTheme
import "../../DCommon/Common/Accents.js" as Accents

// The base color choices. A pick sets SettingsData.seedColor.
Flow {
    id: root

    readonly property var seedChoices: ["red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"]
    readonly property var seedNames: [I18n.tr("Red", "color palette name"), I18n.tr("Orange", "color palette name"), I18n.tr("Yellow", "color palette name"), I18n.tr("Green", "color palette name"), I18n.tr("Teal", "color palette name"), I18n.tr("Blue", "color palette name"), I18n.tr("Purple", "color palette name"), I18n.tr("Pink", "color palette name")]
    // The accents follow the picked color, so a swatch's own color would drift away from the stored seed; these come
    // from a fixed key and stay put.
    readonly property var seedAccents: Accents.derive(Qt.color(StockTheme.getPreset("purple", true).primary), true, null)

    spacing: Theme.spacingS

    Repeater {
        model: root.seedChoices

        StyledButton {
            id: seedSwatch
            objectName: "swatch"
            required property string modelData
            required property int index
            readonly property bool chosen: Qt.colorEqual(Qt.color(SettingsData.seedColor), swatch)
            readonly property var accent: root.seedAccents[modelData]
            readonly property color swatch: accent?.container ?? Theme.primary
            width: Theme.minimumTouchTargetSize
            height: width
            radius: chosen ? Theme.cornerRadiusL : Theme.fullRadius(width, height)
            color: swatch
            Accessible.role: Accessible.RadioButton
            Accessible.name: root.seedNames[index]
            Accessible.checked: chosen
            onClicked: SettingsData.seedColor = swatch.toString()

            Behavior on radius {
                enabled: Theme.animationsEnabled
                NumberAnimation {
                    duration: Theme.expressiveDurations.expressiveEffects
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.standard
                }
            }

            DIcon {
                anchors.centerIn: parent
                name: "check"
                size: Theme.iconSize
                color: seedSwatch.accent?.onContainer ?? Theme.primaryText
                opacity: seedSwatch.chosen ? 1 : 0
                scale: seedSwatch.chosen ? 1 : 0

                Behavior on opacity {
                    enabled: Theme.animationsEnabled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.expressiveFastEffects
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                    }
                }

                Behavior on scale {
                    enabled: Theme.animationsEnabled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.expressiveFastEffects
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                    }
                }
            }

            StateLayer {
                control: seedSwatch
                stateColor: Theme.onSurface
            }

            FocusRing {
                visible: seedSwatch.visualFocus
            }
        }
    }
}
