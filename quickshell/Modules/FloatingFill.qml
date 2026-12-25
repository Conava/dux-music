import QtQuick
import qs.Common
import "../Common/PlayerFill.js" as Fill

// The floating player's filled part: a smaller player of the same height and corners that starts as the circle
// around the cover and grows to the full width, so its round end is the playing position. A rectangle with the
// player's radius rather than a clip, which would leave a light fringe at the start.
Rectangle {
    id: root

    // 0–1 of the track played
    property real ratio: 0
    property bool rtl: false

    // the art scheme holds strings, which blend can't read
    readonly property color base: ArtColors.nowPlaying?.surfaceContainerHighest ?? Theme.surfaceContainerHighest

    x: Fill.fillX(ratio, parent.width, parent.height, rtl)
    width: Fill.fillWidth(ratio, parent.width, parent.height)
    height: parent.height
    radius: Theme.fullRadius(parent.width, parent.height)
    color: Theme.blend(base, ArtColors.accent, Theme.isLightMode ? PlayerMetrics.floatingFillMixLight : PlayerMetrics.floatingFillMixDark)
}
