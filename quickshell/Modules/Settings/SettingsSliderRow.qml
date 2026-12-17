import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

SettingsRow {
    id: root

    property string text: ""
    property string description: ""
    property string minimumLabel: ""
    property real value: 0
    property alias minimum: slider.minimum
    property alias maximum: slider.maximum
    property alias step: slider.step
    property alias showStops: slider.showStops
    property alias unit: slider.unit
    property alias decimals: slider.decimals

    // uneven values: the slider then moves over their positions, 0 to stops.length - 1
    property var stops: []

    function positionOf(v) {
        return stops?.length > 0 ? Math.max(0, stops.indexOf(Math.round(v))) : Math.round(v);
    }

    function valueAt(position) {
        return stops?.length > 0 ? stops[position] : position;
    }

    function shown(position) {
        return stops?.length > 0 ? stops[position] + slider.unit : slider.formatValue(position);
    }

    readonly property bool atMinimum: minimumLabel !== "" && slider.value === slider.minimum
    readonly property int stepAmount: Math.max(1, step)

    signal sliderValueChanged(int newValue)
    signal sliderDragFinished(int finalValue)

    function nudge(direction) {
        const next = Math.max(minimum, Math.min(maximum, slider.value + direction * stepAmount));
        if (next === slider.value)
            return;
        slider.value = next;
        sliderValueChanged(valueAt(next));
        sliderDragFinished(valueAt(next));
    }

    title: text
    subtitle: description
    onValueChanged: slider.value = positionOf(value)
    onStopsChanged: slider.value = positionOf(value)

    // as wide as the widest value, so the title doesn't move while dragging
    NumericText {
        width: Math.ceil(reservedWidth)
        anchors.verticalCenter: parent.verticalCenter
        isMonospace: false
        text: root.atMinimum ? root.minimumLabel : root.shown(slider.value)
        reserveText: [root.shown(slider.minimum), root.shown(slider.maximum), root.minimumLabel].reduce((widest, t) => t.length > widest.length ? t : widest, "")
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        opacity: root.enabled ? 1 : Theme.disabledOpacity
        horizontalAlignment: Text.AlignRight
    }

    body: Row {
        width: parent.width
        spacing: Theme.spacingS

        DActionButton {
            buttonSize: Theme.iconButtonSize
            iconName: "remove"
            Accessible.name: I18n.tr("Decrease", "slider row step down button")
            iconSize: Theme.iconSizeMedium
            iconColor: Theme.surfaceVariantText
            enabled: root.enabled && slider.value > slider.minimum
            anchors.verticalCenter: parent.verticalCenter
            onClicked: root.nudge(-1)
        }

        DSlider {
            id: slider
            Accessible.name: root.text
            Accessible.description: root.description
            size: "s"
            width: parent.width - (Theme.iconButtonSize + parent.spacing) * 2
            anchors.verticalCenter: parent.verticalCenter
            enabled: root.enabled
            wheelEnabled: false
            showValue: false
            Component.onCompleted: value = root.positionOf(root.value)
            onSliderValueChanged: newValue => root.sliderValueChanged(root.valueAt(newValue))
            onSliderDragFinished: finalValue => root.sliderDragFinished(root.valueAt(finalValue))
        }

        DActionButton {
            buttonSize: Theme.iconButtonSize
            iconName: "add"
            Accessible.name: I18n.tr("Increase", "slider row step up button")
            iconSize: Theme.iconSizeMedium
            iconColor: Theme.surfaceVariantText
            enabled: root.enabled && slider.value < slider.maximum
            anchors.verticalCenter: parent.verticalCenter
            onClicked: root.nudge(1)
        }
    }
}
