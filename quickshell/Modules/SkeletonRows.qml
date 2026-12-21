pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// Stand-ins for the rows of a list that waits for its answer, at the size of the real rows.
Column {
    id: root

    property int count: 6
    // the tracks have a number before the title
    property bool numbered: true
    // the title block's width share cycles through widthCycle steps from widthBase, shuffled by widthSkip
    readonly property real widthBase: 0.3
    readonly property real widthStep: 0.12
    readonly property int widthCycle: 4
    readonly property int widthSkip: 5

    width: parent?.width ?? 0
    spacing: Theme.groupedListGap

    Repeater {
        model: root.count

        Rectangle {
            id: row
            required property int index
            width: root.width
            height: PlayerMetrics.listRowHeight
            radius: Theme.cornerRadiusM
            color: Theme.chipSurface

            SkeletonBlock {
                id: lead
                visible: root.numbered
                x: Theme.spacingL
                anchors.verticalCenter: parent.verticalCenter
                width: Theme.iconSizeSmall
                height: Theme.fontSizeMedium
                color: Theme.chipSurfaceNested
            }

            SkeletonBlock {
                x: (root.numbered ? lead.x + lead.width : 0) + Theme.spacingL
                anchors.verticalCenter: parent.verticalCenter
                // varied, so the rows don't read as one block
                width: (row.width - x) * (root.widthBase + root.widthStep * ((row.index * root.widthSkip) % root.widthCycle))
                height: Theme.fontSizeMedium
                color: Theme.chipSurfaceNested
            }
        }
    }
}
