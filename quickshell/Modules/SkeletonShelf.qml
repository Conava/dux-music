pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// A stand-in for a carousel that waits: its title and a row of tiles at the real size.
Column {
    id: root

    property int count: 8
    property real tileSize: PlayerMetrics.tileSizeS
    // block sizes as fractions of the width or text size they stand in for
    readonly property real titleShare: 0.2
    readonly property real nameShare: 0.75
    readonly property real subtitleShare: 0.5
    readonly property real captionLead: 0.2
    readonly property real nameLines: 1.3

    width: parent?.width ?? 0
    spacing: Theme.spacingS

    SkeletonBlock {
        width: root.width * root.titleShare
        height: Theme.fontSizeLarge
    }

    Row {
        spacing: Theme.spacingXS
        clip: true
        width: root.width

        Repeater {
            model: root.count

            Item {
                readonly property real art: root.tileSize
                width: art + PlayerMetrics.tileInset * 2
                height: art + PlayerMetrics.tileInset * 2 + PlayerMetrics.gridCaptionHeight

                SkeletonBlock {
                    x: PlayerMetrics.tileInset
                    y: PlayerMetrics.tileInset
                    width: parent.art
                    height: width
                    radius: Theme.cornerRadiusL
                }

                SkeletonBlock {
                    x: PlayerMetrics.tileInset
                    y: PlayerMetrics.tileInset * 2 + parent.art + Theme.fontSizeMedium * root.captionLead
                    width: parent.art * root.nameShare
                    height: Theme.fontSizeMedium
                }

                SkeletonBlock {
                    x: PlayerMetrics.tileInset
                    y: PlayerMetrics.tileInset * 2 + parent.art + Theme.fontSizeMedium * root.nameLines + Theme.spacingXXS + Theme.fontSizeSmall * root.captionLead
                    width: parent.art * root.subtitleShare
                    height: Theme.fontSizeSmall
                }
            }
        }
    }
}
