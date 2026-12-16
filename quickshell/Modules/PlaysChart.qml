pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// One bar per day of a statistics answer, with a label every few days under them and the day's plays in a tooltip.
Item {
    id: root

    // a shaped statistics answer ({plays, perDay: [{date, plays}]}) or null
    property var stats: null
    readonly property real minBodyHeight: 132
    // the bars' room above the labels
    property real bodyHeight: minBodyHeight
    // 0 to 1: the bars rise to their height, staggered over riseTime
    property real rise: 1
    property real riseTime: 0
    readonly property real barGap: Theme.spacingXS
    readonly property real barMaxWidth: 48
    readonly property real barMinHeight: Theme.spacingXS
    // the room one day's label needs under the bars: a weekday, or a day and month
    readonly property real weekdayLabelWidth: Theme.fontSizeSmall * 2.5
    readonly property real dateLabelWidth: Theme.fontSizeSmall * 4.5
    // what the total reads, for scenarios
    readonly property string text: String(stats?.plays ?? 0)

    readonly property real labelsHeight: dayLabels.height

    implicitHeight: bodyHeight + Theme.spacingM + labelsHeight

    function dateOf(date) {
        const p = date.split("-");
        return new Date(Number(p[0]), Number(p[1]) - 1, Number(p[2]));
    }

    function dayLabel(date) {
        return Phrases.shortDate(dateOf(date));
    }

    // how far bar `index` has risen, 0 to 1; each starts a stagger step after the one before it
    function barRise(index) {
        if (rise >= 1)
            return 1;
        const delay = Math.min(PlayerMetrics.listStaggerMax, PlayerMetrics.listStaggerStep * index);
        return Math.max(0, Math.min(1, (rise * riseTime - delay) / Theme.expressiveDurations.normal));
    }

    Row {
        id: bars

        readonly property var perDay: root.stats?.perDay ?? []
        readonly property int most: perDay.reduce((m, d) => Math.max(m, d.plays), 0)
        readonly property var busiest: perDay.reduce((b, d) => d.plays > (b?.plays ?? 0) ? d : b, null)
        readonly property real barWidth: perDay.length > 0 ? Math.min(root.barMaxWidth, (parent.width - spacing * (perDay.length - 1)) / perDay.length) : 0
        readonly property int hovered: chartHover.containsMouse && barWidth > 0 ? Math.min(perDay.length - 1, Math.floor((I18n.isRtl ? width - chartHover.mouseX : chartHover.mouseX) / (barWidth + spacing))) : -1

        objectName: "statsDays"
        anchors.horizontalCenter: parent.horizontalCenter
        height: root.bodyHeight
        spacing: root.barGap
        Accessible.role: Accessible.Chart
        Accessible.name: Phrases.named(Phrases.plays(root.stats?.plays ?? 0), busiest ? I18n.tr("Most on %1", "statistics chart: the day with the most plays").arg(root.dayLabel(busiest.date)) : "")

        Repeater {
            id: barRepeater
            model: bars.perDay

            Item {
                id: slot
                required property var modelData
                required property int index
                objectName: "statsBar"
                width: bars.barWidth
                height: bars.height

                Rectangle {
                    anchors.bottom: parent.bottom
                    width: parent.width
                    height: Math.max(root.barMinHeight, bars.most > 0 ? parent.height * slot.modelData.plays / bars.most * root.barRise(slot.index) : 0)
                    color: slot.modelData.plays > 0 ? Theme.primary : Theme.outlineVariant
                    topLeftRadius: Theme.cornerRadiusXS
                    topRightRadius: Theme.cornerRadiusXS
                    bottomLeftRadius: Theme.cornerRadiusXXS
                    bottomRightRadius: Theme.cornerRadiusXXS
                }
            }
        }
    }

    // a label every few days, counted back from today so today always has one
    Row {
        id: dayLabels
        readonly property bool weekdays: bars.perDay.length <= 7
        readonly property int step: Math.max(1, Math.ceil((weekdays ? root.weekdayLabelWidth : root.dateLabelWidth) / Math.max(1, bars.barWidth + bars.spacing)))
        readonly property string format: weekdays ? "ddd" : "d MMM"
        x: bars.x
        y: root.bodyHeight + Theme.spacingM
        spacing: bars.spacing
        Accessible.ignored: true

        Repeater {
            model: bars.perDay

            Item {
                id: dayLabel
                required property var modelData
                required property int index
                width: bars.barWidth
                height: dayText.height

                StyledText {
                    id: dayText
                    anchors.horizontalCenter: parent.horizontalCenter
                    visible: (bars.perDay.length - 1 - dayLabel.index) % dayLabels.step === 0
                    text: root.dateOf(dayLabel.modelData.date).toLocaleDateString(I18n.locale, dayLabels.format)
                    font.pixelSize: Theme.fontSizeSmall
                    color: Theme.surfaceVariantText
                    wrapMode: Text.NoWrap
                }
            }
        }
    }

    MouseArea {
        id: chartHover
        anchors.fill: bars
        hoverEnabled: true
        acceptedButtons: Qt.NoButton
    }

    DTooltipHost {
        hoverArea: chartHover
        target: bars.hovered >= 0 ? barRepeater.itemAt(bars.hovered) : null
        text: bars.hovered >= 0 ? Phrases.join(root.dayLabel(bars.perDay[bars.hovered].date), Phrases.plays(bars.perDay[bars.hovered].plays)) : ""
    }
}
