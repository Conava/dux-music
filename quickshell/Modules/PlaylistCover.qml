pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// A playlist's cover: its own pick, or a mosaic of its first tracks. Each picture rounds its own corners, as
// Quickshell's ClippingRectangle can stay undrawn in a pooled list row.
Item {
    id: root

    property var playlist: null

    readonly property var cover: playlist?.cover ?? {
        "type": "auto"
    }
    readonly property var tracks: playlist ? PlayerService.playlistTracks(playlist.id) : []
    readonly property var coverTrack: cover.type === "art" ? PlayerService.track(cover) : null
    // the daemon's first album covers until the tracks are loaded
    readonly property var mosaic: playlist?.loaded === false ? (playlist.mosaic ?? []) : tracks.filter((t, i, all) => all.findIndex(o => o.albumId === t.albumId) === i).slice(0, 4)

    // nothing to show but the placeholder icon
    readonly property bool bare: cover.type === "auto" && mosaic.length === 0 && (playlist?.coverId ?? "") === ""

    property real radius: Theme.cornerRadiusM
    readonly property color restColor: playlist?.kind === "server" ? Theme.tertiaryContainer : Theme.secondaryContainer
    Accessible.ignored: true

    Rectangle {
        anchors.fill: parent
        visible: !single.visible && !tiles.visible && !serverArt.visible
        radius: root.radius
        color: root.restColor
    }

    AlbumArt {
        id: single
        anchors.fill: parent
        visible: !serverArt.covers && (root.cover.type === "shape" || root.coverTrack !== null || (root.cover.type === "auto" && root.mosaic.length > 0 && root.mosaic.length < 4))
        radius: root.radius
        item: root.cover.type === "shape" ? null : root.coverTrack ?? root.mosaic[0] ?? null
        accent: root.cover.type === "shape" ? root.cover.accent : single.item?.accent ?? ""
        shape: root.cover.type === "shape" ? root.cover.shape : single.item?.shape ?? "circle"
    }

    Grid {
        id: tiles
        anchors.fill: parent
        visible: !serverArt.covers && root.cover.type === "auto" && root.mosaic.length === 4
        columns: 2

        Repeater {
            model: root.cover.type === "auto" && root.mosaic.length === 4 ? root.mosaic : []

            // by position, not index: a mirrored Grid fills from the right
            AlbumArt {
                required property var modelData
                readonly property bool atLeft: x === 0
                readonly property bool atTop: y === 0
                width: root.width / 2
                height: root.height / 2
                topLeftRadius: atLeft && atTop ? root.radius : 0
                topRightRadius: !atLeft && atTop ? root.radius : 0
                bottomLeftRadius: atLeft && !atTop ? root.radius : 0
                bottomRightRadius: !atLeft && !atTop ? root.radius : 0
                item: modelData
            }
        }
    }

    // the server's own playlist art, in place of the mosaic once it loads
    AlbumArt {
        id: serverArt
        readonly property bool covers: visible && showsCover
        anchors.fill: parent
        visible: (root.playlist?.coverId ?? "") !== "" && source !== ""
        radius: root.radius
        item: (root.playlist?.coverId ?? "") !== "" ? root.playlist : null
    }

    DIcon {
        anchors.centerIn: parent
        visible: root.bare
        name: root.playlist?.kind === "server" ? "cloud" : "queue_music"
        size: Math.round(parent.width * PlayerMetrics.artShapeRatio)
        color: root.playlist?.kind === "server" ? Theme.onTertiaryContainer : Theme.onSecondaryContainer
    }
}
