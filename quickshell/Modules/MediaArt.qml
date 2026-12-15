pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Services/Catalog.js" as Catalog

// Art for any browse item: album and track covers, round artist images, playlist covers, genre tiles. Albums
// and playlists show two sheets behind the cover, a single one, a track none. The sheets peek out of the
// cover's box into the room around it (the tile's inset above, the row's gap beside), so the cover keeps its size.
Item {
    id: root

    property string kind: "album"
    property var item: null
    property real radius: Theme.cornerRadiusM
    // where the sheets peek out: "top" for a tile, "end" for a row, "none" for a plain cover
    property string stack: "none"

    // an online catalog's stored rows hold only the songs saved from an album, so their count says nothing
    readonly property bool countCounts: kind !== "album" || !!item?.releaseType || !CatalogService.hasCapability(item?.library, "onlineCatalog")
    readonly property string coverKind: Catalog.coverKind(kind, item, countCounts)
    readonly property int sheets: stack === "none" ? 0 : Catalog.coverSheets(coverKind)

    // a length on a whole device pixel, so a sheet's edge stays crisp at a fractional display scale
    function snap(length) {
        return Math.round(length * Screen.devicePixelRatio) / Screen.devicePixelRatio;
    }

    // one step of the stack: a tile's sheets fill its stack room, a row's follow its cover
    readonly property real step: sheets === 0 ? 0 : snap(stack === "top" ? PlayerMetrics.tileStackRoom / 2 : Math.min(PlayerMetrics.sheetMaxStep, Math.max(PlayerMetrics.sheetMinStep, width / PlayerMetrics.sheetStepDivisor)))
    // how far the visible stack reaches above (top) or beside (end) the cover
    readonly property real stackHeight: step * sheets

    // rear sheet first, so the front one draws over it; a cover without sheets builds none of this
    Repeater {
        model: root.sheets

        Rectangle {
            id: sheet
            required property int index
            readonly property real step: root.step
            // 1 is the sheet next to the cover
            readonly property int depth: root.sheets - index
            readonly property real peek: step * depth
            readonly property real inset: root.snap(peek * PlayerMetrics.sheetInsetRatio)
            readonly property bool atTop: root.stack === "top"
            readonly property string accent: root.item?.accent ?? root.item?.cover?.accent ?? ""

            anchors.left: root.left
            anchors.leftMargin: inset
            anchors.right: root.right
            anchors.rightMargin: atTop ? inset : -peek
            anchors.top: root.top
            anchors.topMargin: atTop ? -peek : peek
            height: atTop ? Math.max(root.radius * 2, step * 4) : root.height - peek * 2
            radius: atTop ? Math.max(0, root.radius - step) : root.radius
            color: Qt.tint(Theme.accent(accent)?.container ?? Theme.secondaryContainer, Qt.alpha(Theme.surfaceVariantText, PlayerMetrics.sheetMix))
            opacity: depth === 1 ? PlayerMetrics.sheetFrontOpacity : PlayerMetrics.sheetRearOpacity
        }
    }

    Loader {
        anchors.fill: parent
        sourceComponent: root.kind === "playlist" ? playlistCover : albumArt
    }

    Component {
        id: albumArt

        AlbumArt {
            id: art
            radius: root.kind === "artist" ? Theme.fullRadius(art.width, art.height) : root.radius
            item: root.item
            // the same image chain as the artist page, for every artist tile and row
            imageUrl: root.kind === "artist" ? CatalogService.artistImageUrl(root.item) : ""
            placeholderIcon: root.kind === "artist" ? "person" : root.kind === "genre" ? "category" : "album"
        }
    }

    Component {
        id: playlistCover

        PlaylistCover {
            playlist: root.item
            radius: root.radius
        }
    }
}
