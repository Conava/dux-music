pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// The full view's track: the title with its heart right after it, then the artists and the album, each on one line
// that runs round while it doesn't fit and `active` is set.
Column {
    id: root

    property real titleSize: Theme.fontSizeXXLarge
    property real artistSize: Theme.fontSizeLarge
    property real albumSize: Theme.fontSizeMedium
    property bool showAlbum: true
    // a track without an album keeps the line's room, so nothing sized by this block changes with the track
    property bool reserveAlbum: false
    // shown, playing and not minimized: the owner's say on whether the lines may move
    property bool active: false
    // the title text's objectName, for the scenarios to find the one that shows
    property string titleName: ""

    readonly property var track: PlayerService.current
    readonly property bool hasAlbum: (track?.album ?? "") !== ""

    spacing: Theme.spacingXS

    Item {
        width: parent.width
        height: Math.max(title.implicitHeight, heart.height)

        DScrollingText {
            id: title
            objectName: root.titleName
            x: LayoutMirroring.enabled ? parent.width - width : 0
            anchors.verticalCenter: parent.verticalCenter
            width: Math.min(implicitTextWidth, parent.width - heart.width - Theme.spacingXS)
            text: root.track?.title ?? ""
            font.pixelSize: root.titleSize
            font.weight: Theme.fontWeightMedium
            color: ArtColors.text
            active: root.active
            fadeEdges: true
            loop: true
            holdStartMs: PlayerMetrics.mediaTextScrollHold
            loopGap: PlayerMetrics.mediaTextScrollGap
            pxPerMs: PlayerMetrics.mediaTextScrollSpeed / 1000
            stepInterval: PlayerMetrics.mediaTextScrollStep
            opacity: titleSlide.fade
            transform: Translate {
                x: titleSlide.shift
            }

            TextSlide {
                id: titleSlide
                owner: title
                text: title.text
                font: title.font
                color: title.color
            }
        }

        FavoriteButton {
            id: heart
            x: LayoutMirroring.enabled ? title.x - width - Theme.spacingXS : title.x + title.width + Theme.spacingXS
            anchors.verticalCenter: parent.verticalCenter
            kind: "track"
            item: root.track
            buttonSize: Theme.buttonHeightS
            activeColor: ArtColors.accent
            inactiveColor: ArtColors.textVariant
        }
    }

    MediaSubtitle {
        width: parent.width
        track: root.track
        line: "artists"
        centered: false
        fontSize: root.artistSize
        scrolls: true
        active: root.active
    }

    MediaSubtitle {
        width: parent.width
        visible: root.showAlbum && (root.hasAlbum || root.reserveAlbum)
        enabled: root.hasAlbum
        track: root.track
        line: "album"
        centered: false
        fontSize: root.albumSize
        scrolls: true
        active: root.active
    }
}
