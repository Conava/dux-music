pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../DCommon/Common/Hct.js" as Hct

// This device's plays over the last days: totals, plays per day, top artists and genres.
Item {
    id: root

    readonly property int days: UiConfig.statsDays
    // the answer of the chosen range; until it has one, the last answer stays on screen
    readonly property var answer: StatsService.statsAnswers[days] ?? null
    property var stats: null
    readonly property bool empty: stats !== null && stats.plays === 0
    readonly property bool notRecording: SettingsService.settings.recordHistory === false
    readonly property bool shown: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    readonly property string title: UiConfig.pageLabel("stats")
    readonly property CountWidth columnWidth: CountWidth {
        item: column
    }
    readonly property bool rangeInHeader: columnWidth.width >= titleMetrics.advanceWidth + (Router.canGoBack ? Theme.iconButtonSize + Theme.spacingS : 0) + Theme.spacingM + rangeGroup.naturalWidth
    readonly property bool twoColumns: columnWidth.width >= PlayerMetrics.listColumnMinWidth * 2 + PlayerMetrics.sectionSpacing
    readonly property real donutMinSize: 120
    readonly property real donutMaxSize: 200
    // beside Top artists the ring grows into the card's height
    readonly property real donutSize: twoColumns ? Math.max(donutMinSize, Math.min(donutMaxSize, topArtists.implicitHeight - topArtists.padding * 2 - genresCard.headerHeight - Theme.spacingM)) : donutMinSize
    readonly property real donutStroke: Theme.spacingM
    readonly property real donutGap: Theme.spacingXS
    readonly property real legendDotSize: Theme.spacingM
    readonly property real legendMaxWidth: 280
    // outline rather than outlineVariant: the last share stays visible on the card in light mode
    // without a shell palette tertiary equals secondary; the primary turned by a sixth of the wheel either way stays as
    // readable and tells the genres apart, as M3 derives its tertiary
    readonly property var genreColors: Qt.colorEqual(Theme.tertiary, Theme.secondary) ? [Theme.primary, turnedPrimary(genreHueTurn), turnedPrimary(-genreHueTurn), Theme.outline] : [Theme.primary, Theme.tertiary, Theme.secondary, Theme.outline]
    readonly property real genreHueTurn: 60

    function turnedPrimary(degrees) {
        const key = Hct.toHct(Theme.primary);
        return Hct.fromHct((key.hue + degrees + 360) % 360, key.chroma, key.tone);
    }
    // the bars rise and the rings sweep with this, on first show and when the range changes
    property real rise: 1
    readonly property int shownDays: stats?.days ?? 0
    readonly property real riseStaggerTotal: Math.min(PlayerMetrics.listStaggerMax, PlayerMetrics.listStaggerStep * Math.max(0, (stats?.perDay?.length ?? 0) - 1))
    readonly property real riseTime: Theme.expressiveDurations.normal + riseStaggerTotal

    onShownDaysChanged: {
        if (shownDays > 0 && shown && Theme.animationsEnabled) {
            riseAnim.restart();
            return;
        }
        riseAnim.stop();
        rise = 1;
    }

    function percent(n, total) {
        return I18n.tr("%1%", "percentage, %1 is a whole number").arg(total > 0 ? Math.round(n / total * 100) : 0);
    }

    NumberAnimation {
        id: riseAnim
        target: root
        property: "rise"
        from: 0
        to: 1
        duration: root.riseTime
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
    }

    Binding {
        target: root
        property: "stats"
        value: root.answer
        when: root.answer !== null
        restoreMode: Binding.RestoreNone
    }

    // a failed request leaves the numbers of the last answer, so the choice goes back to their range; picking the failed
    // one again is then a change and asks again
    Connections {
        target: StatsService

        function onStatsFailed(failedDays) {
            if (failedDays !== root.days || root.stats === null)
                return;
            SettingsData.statsDays = root.stats.days;
            rangeGroup.currentIndex = UiConfig.statsRanges.indexOf(root.stats.days);
        }
    }

    // the service fetches only the ranges that show
    readonly property StatsWatch _watch: StatsWatch {
        days: root.days
        active: root.shown
    }

    StyledTextMetrics {
        id: titleMetrics
        font.pixelSize: Theme.fontSizeXXLarge
        text: root.title
    }

    component LegendRow: Row {
        property real natural: 0
    }

    component StatCard: StatsCard {
        id: statCard

        centred: true
        property int value: 0
        property string label: ""
        // what the number reads, for scenarios
        readonly property string text: String(value)

        Accessible.role: Accessible.StaticText
        Accessible.name: Phrases.named(text, label)

        Column {
            width: parent.width

            StyledText {
                width: parent.width
                text: statCard.text
                font.pixelSize: Theme.fontSizeDisplayLarge
                color: Theme.surfaceText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                width: parent.width
                text: statCard.label
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }
    }

    Column {
        id: pageTop
        anchors.top: parent.top
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.leftMargin: PlayerMetrics.pagePadding
        anchors.rightMargin: PlayerMetrics.pagePadding
        spacing: PlayerMetrics.sectionSpacing
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        PageHeader {
            title: root.title

            Item {
                id: headerSlot
                anchors.verticalCenter: parent.verticalCenter
                visible: root.rangeInHeader
                implicitWidth: rangeGroup.width
                implicitHeight: rangeGroup.height
            }
        }

        Item {
            id: underSlot
            width: parent.width
            visible: !root.rangeInHeader
            implicitHeight: rangeGroup.height
        }
    }

    DButtonGroup {
        id: rangeGroup
        objectName: "statsRange"
        parent: root.rangeInHeader ? headerSlot : underSlot
        size: "small"
        model: UiConfig.statsRanges.map(n => I18n.tr("%1 days", "statistics range").arg(n))
        onSelectionChanged: (index, selected) => {
            if (selected)
                SettingsData.statsDays = UiConfig.statsRanges[index];
        }
    }

    Binding {
        target: rangeGroup
        property: "currentIndex"
        value: UiConfig.statsRanges.indexOf(root.stats?.days ?? root.days)
    }

    DFlickable {
        id: flick
        readonly property PageScroll _scroll: PageScroll {
            view: flick
        }
        anchors.top: pageTop.bottom
        anchors.topMargin: PlayerMetrics.sectionSpacing
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        contentHeight: column.height + PlayerMetrics.pagePadding + Router.pageEndInset
        contentWidth: width
        clip: true

        Column {
            id: column
            x: PlayerMetrics.pagePadding
            width: root.width - PlayerMetrics.pagePadding * 2
            spacing: PlayerMetrics.sectionSpacing
            LayoutMirroring.enabled: I18n.isRtl
            LayoutMirroring.childrenInherit: true

            RecordingOff {
                width: parent.width
                visible: root.notRecording
                iconName: root.empty ? "insights" : ""
            }

            EmptyState {
                width: parent.width
                visible: root.empty && !root.notRecording
                iconName: "insights"
                text: I18n.tr("No plays in the last %1 days.", "statistics empty state").arg(root.stats?.days ?? root.days)
            }

            Column {
                width: parent.width
                spacing: PlayerMetrics.sectionSpacing
                visible: root.stats !== null && !root.empty

                // the chart with the two totals beside it, or under them on narrow windows
                Item {
                    id: summary
                    readonly property real side: root.twoColumns ? Math.round((width - PlayerMetrics.sectionSpacing) / 3) : width
                    width: parent.width
                    height: root.twoColumns ? chartCard.height : totals.height + PlayerMetrics.sectionSpacing + chartCard.height

                    Grid {
                        id: totals
                        x: root.twoColumns && !I18n.isRtl ? chartCard.width + PlayerMetrics.sectionSpacing : 0
                        width: summary.side
                        columns: root.twoColumns ? 1 : 2
                        spacing: PlayerMetrics.sectionSpacing

                        StatCard {
                            id: playsCard
                            objectName: "statsPlays"
                            width: root.twoColumns ? totals.width : (totals.width - totals.spacing) / 2
                            height: root.twoColumns ? (chartCard.height - totals.spacing) / 2 : implicitHeight
                            value: root.stats?.plays ?? 0
                            label: I18n.tr("Total plays", "statistics: label under the number of plays in the range")
                        }

                        StatCard {
                            objectName: "statsArtists"
                            width: playsCard.width
                            height: playsCard.height
                            value: root.stats?.artists ?? 0
                            label: value === 1 ? I18n.tr("Artist", "track list column") : I18n.tr("Artists", "navigation destination")
                        }
                    }

                    StatsCard {
                        id: chartCard
                        // as tall as the two totals stacked beside it
                        readonly property real bodyHeight: root.twoColumns ? Math.max(plays.minBodyHeight, playsCard.implicitHeight * 2 + totals.spacing - padding * 2 - headerHeight - Theme.spacingM * 2 - plays.labelsHeight) : plays.minBodyHeight
                        x: root.twoColumns && I18n.isRtl ? summary.side + PlayerMetrics.sectionSpacing : 0
                        y: root.twoColumns ? 0 : totals.height + PlayerMetrics.sectionSpacing
                        width: root.twoColumns ? summary.width - summary.side - PlayerMetrics.sectionSpacing : summary.width
                        title: I18n.tr("Plays per day", "statistics card: a bar per day")
                        iconName: "trending_up"

                        PlaysChart {
                            id: plays
                            width: parent.width
                            stats: root.stats
                            bodyHeight: chartCard.bodyHeight
                            rise: root.rise
                            riseTime: root.riseTime
                        }
                    }
                }

                Flow {
                    width: parent.width
                    spacing: PlayerMetrics.sectionSpacing

                    StatsCard {
                        id: topArtists
                        objectName: "statsTopArtists"
                        width: root.twoColumns ? (parent.width - parent.spacing) / 2 : parent.width
                        height: root.twoColumns ? Math.max(implicitHeight, genresCard.implicitHeight) : implicitHeight
                        title: I18n.tr("Top artists", "statistics card: the most played artists")

                        TopArtists {
                            width: parent.width
                            list: root.stats?.topArtists ?? []
                            rise: root.rise
                        }
                    }

                    StatsCard {
                        id: genresCard
                        objectName: "statsGenres"

                        readonly property var genres: root.stats?.genres ?? []
                        readonly property int other: root.stats?.otherGenres ?? 0
                        readonly property int total: genres.reduce((n, g) => n + g.count, other)
                        // [{name, count, color, start, span}], angles in degrees from the top, clockwise
                        readonly property var segments: {
                            const list = genres.map((g, i) => ({
                                        "name": g.name,
                                        "count": g.count,
                                        "color": root.genreColors[i]
                                    }));
                            if (other > 0)
                                list.push({
                                    "name": I18n.tr("Other", "custom page group of the items that have no value to group by"),
                                    "count": other,
                                    "color": root.genreColors[3]
                                });
                            // round caps reach half a stroke past each end
                            const radius = (root.donutSize - root.donutStroke) / 2;
                            const gap = list.length > 1 ? (root.donutStroke + root.donutGap) / radius * 180 / Math.PI : 0;
                            let at = -90;
                            return list.map(s => {
                                const share = total > 0 ? s.count / total * 360 : 0;
                                const seg = Object.assign(s, {
                                    "start": at + gap / 2,
                                    "span": Math.max(0, share - gap)
                                });
                                at += share;
                                return seg;
                            });
                        }

                        width: root.twoColumns ? (parent.width - parent.spacing) / 2 : parent.width
                        height: root.twoColumns ? Math.max(implicitHeight, topArtists.implicitHeight) : implicitHeight
                        title: I18n.tr("Genres", "navigation destination")

                        StyledText {
                            width: parent.width
                            visible: genresCard.segments.length === 0
                            text: I18n.tr("No genres in these plays.", "statistics genres card when no played track has a genre")
                            font.pixelSize: Theme.fontSizeMedium
                            color: Theme.surfaceVariantText
                            wrapMode: Text.WordWrap
                            horizontalAlignment: Text.AlignLeft
                        }

                        Row {
                            width: parent.width
                            visible: genresCard.segments.length > 0
                            spacing: Theme.spacingL

                            Item {
                                anchors.verticalCenter: parent.verticalCenter
                                width: root.donutSize
                                height: width
                                Accessible.role: Accessible.Chart
                                Accessible.name: genresCard.segments.map(s => Phrases.named(s.name, root.percent(s.count, genresCard.total))).join(", ")

                                Repeater {
                                    model: genresCard.segments

                                    DRingGauge {
                                        required property var modelData
                                        anchors.fill: parent
                                        value: 1
                                        startAngle: modelData.start
                                        // one sweep from the top round the whole ring
                                        spanAngle: Math.max(0, Math.min(modelData.span, root.rise * 360 - modelData.start - 90))
                                        strokeWidth: root.donutStroke
                                        ringColor: modelData.color
                                        trackColor: "transparent"
                                        animated: false
                                    }
                                }

                                Column {
                                    anchors.centerIn: parent
                                    width: parent.width - root.donutStroke * 2 - Theme.spacingS * 2

                                    StyledText {
                                        width: parent.width
                                        text: genresCard.segments.length > 0 ? root.percent(genresCard.segments[0].count, genresCard.total) : ""
                                        font.pixelSize: Theme.fontSizeXLarge
                                        color: Theme.surfaceText
                                        horizontalAlignment: Text.AlignHCenter
                                        wrapMode: Text.NoWrap
                                    }

                                    StyledText {
                                        width: parent.width
                                        text: genresCard.segments[0]?.name ?? ""
                                        font.pixelSize: Theme.fontSizeSmall
                                        color: Theme.surfaceVariantText
                                        horizontalAlignment: Text.AlignHCenter
                                        elide: Text.ElideRight
                                        wrapMode: Text.NoWrap
                                    }
                                }
                            }

                            Column {
                                id: legend
                                // as wide as the widest row needs, so a percent stays near its name on a wide card
                                readonly property real natural: {
                                    let w = 0;
                                    for (const row of children)
                                        w = Math.max(w, (row as LegendRow)?.natural ?? 0);
                                    return w;
                                }
                                anchors.verticalCenter: parent.verticalCenter
                                width: Math.min(root.legendMaxWidth, natural, parent.width - root.donutSize - parent.spacing)
                                spacing: Theme.spacingS

                                Repeater {
                                    model: genresCard.segments

                                    LegendRow {
                                        id: legendRow
                                        required property var modelData
                                        natural: root.legendDotSize + legendName.implicitWidth + legendPercent.implicitWidth + spacing * 2
                                        width: legend.width
                                        spacing: Theme.spacingS

                                        Rectangle {
                                            anchors.verticalCenter: parent.verticalCenter
                                            width: root.legendDotSize
                                            height: width
                                            radius: Theme.cornerRadiusXS
                                            color: legendRow.modelData.color
                                        }

                                        StyledText {
                                            id: legendName
                                            anchors.verticalCenter: parent.verticalCenter
                                            width: parent.width - root.legendDotSize - legendPercent.width - parent.spacing * 2
                                            text: legendRow.modelData.name
                                            font.pixelSize: Theme.fontSizeMedium
                                            color: Theme.surfaceText
                                            elide: Text.ElideRight
                                            wrapMode: Text.NoWrap
                                            horizontalAlignment: Text.AlignLeft
                                        }

                                        StyledText {
                                            id: legendPercent
                                            anchors.verticalCenter: parent.verticalCenter
                                            text: root.percent(legendRow.modelData.count, genresCard.total)
                                            font.pixelSize: Theme.fontSizeMedium
                                            font.weight: Theme.fontWeightMedium
                                            color: Theme.surfaceText
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            DButton {
                objectName: "statsDelete"
                text: I18n.tr("Delete local data", "button on the statistics page that deletes plays and history")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: deleteDialog.opened = true
            }
        }
    }

    ListeningDataDialog {
        id: deleteDialog
        host: root
    }
}
