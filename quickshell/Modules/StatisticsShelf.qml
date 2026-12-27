pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// Home shelf: the last week's plays per day and the three most played artists, side by side or one under the other.
// The title opens the Statistics page. Without a play in that time the cards hold outlines.
Column {
    id: root

    required property string title
    // Home is on screen; the shelf asks the daemon for its week only then
    property bool pageShown: false
    readonly property int days: 7
    readonly property int artistCount: 3
    readonly property var stats: StatsService.statsAnswers[days] ?? null
    readonly property bool hasContent: true
    readonly property bool empty: (stats?.plays ?? 0) === 0
    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property bool sideBySide: countWidth.width >= PlayerMetrics.listColumnMinWidth * 1.5
    readonly property real cardGap: Theme.spacingM
    // the chart takes three parts of the width and the artists two
    readonly property real chartWidth: sideBySide ? Math.floor((width - cardGap) * 3 / 5) : width

    readonly property StatsWatch _watch: StatsWatch {
        days: root.days
        active: root.pageShown
        quiet: true
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingS

    ShelfHeader {
        title: root.title
        seeAll: ["stats", ""]
    }

    Flow {
        width: parent.width
        spacing: root.cardGap
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        StatsCard {
            id: chartCard
            width: root.chartWidth
            height: root.sideBySide ? Math.max(implicitHeight, artistsCard.implicitHeight) : implicitHeight
            title: I18n.tr("Plays per day", "statistics card: a bar per day")
            iconName: "trending_up"

            PlaysChart {
                id: plays
                objectName: "statsShelfPlays"
                visible: !root.empty
                width: parent.width
                stats: root.stats
                bodyHeight: root.sideBySide ? Math.max(minBodyHeight, artistsCard.implicitHeight - chartCard.padding * 2 - chartCard.headerHeight - Theme.spacingM * 2 - labelsHeight) : minBodyHeight
            }

            Column {
                objectName: "statsShelfEmpty"
                visible: root.empty
                width: parent.width
                spacing: Theme.spacingM

                Row {
                    id: emptyBars
                    width: parent.width
                    height: plays.minBodyHeight
                    spacing: plays.barGap

                    Repeater {
                        model: root.days

                        Rectangle {
                            width: (emptyBars.width - emptyBars.spacing * (root.days - 1)) / root.days
                            height: emptyBars.height
                            radius: Theme.cornerRadiusXS
                            color: "transparent"
                            border.width: Theme.outlineWidth
                            border.color: Theme.outlineVariant
                        }
                    }
                }

                StyledText {
                    width: parent.width
                    text: UiConfig.shelfEmptyHint({
                        "type": "statistics"
                    })
                    font.pixelSize: Theme.fontSizeSmall
                    color: Theme.surfaceVariantText
                    horizontalAlignment: Text.AlignHCenter
                }
            }
        }

        StatsCard {
            id: artistsCard
            width: root.sideBySide ? root.width - root.chartWidth - root.cardGap : root.width
            height: root.sideBySide ? Math.max(implicitHeight, chartCard.implicitHeight) : implicitHeight
            title: I18n.tr("Top artists", "statistics card: the most played artists")

            Column {
                visible: root.empty
                width: parent.width
                spacing: Theme.groupedListGap

                Repeater {
                    model: root.artistCount

                    Rectangle {
                        width: parent.width
                        height: PlayerMetrics.listRowHeight
                        radius: Theme.cornerRadiusM
                        color: "transparent"
                        border.width: Theme.outlineWidth
                        border.color: Theme.outlineVariant
                    }
                }
            }

            TopArtists {
                shelfId: "statistics"
                visible: !root.empty
                width: parent.width
                list: (root.stats?.topArtists ?? []).slice(0, root.artistCount)
            }
        }
    }
}
