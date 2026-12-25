pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// A titled carousel of tiles; entries are [{type, item}] of mixed kinds. Search shows it under the local results, Explore for its charts.
Column {
    id: tiles

    required property string title
    required property var entries
    // titles like the local sections of Search; Explore keeps the shelf header with its arrows
    property bool plainTitle: false
    // [page, id] the title opens, as for a shelf; null makes it plain text
    property var seeAll: null
    property string shelfId: ""
    readonly property real tileWidth: PlayerMetrics.shelfArtSize

    // a track tile plays the tracks of its row
    function play(entry) {
        SuggestionService.act("played", shelfId, "track", entry.item);
        const tracks = entries.filter(e => e.type === "track").map(e => e.item);
        SuggestionService.queued(shelfId, tracks);
        PlayerService.playTracks(PlayerService.refsOf(tracks), tracks.indexOf(entry.item), {
            "type": "tracks",
            "shelf": tiles.shelfId
        });
    }

    readonly property SeenArea _seen: SeenArea {
        area: tiles
        shelfId: tiles.shelfId
        entries: tiles.entries
        view: tiles.shelfId !== "" ? tileList : null
    }

    width: parent?.width ?? 0
    visible: entries.length > 0
    spacing: Theme.spacingS

    StyledText {
        width: parent.width
        visible: tiles.plainTitle
        text: tiles.title
        font.pixelSize: Theme.fontSizeLarge
        font.weight: Theme.fontWeightMedium
        color: Theme.surfaceText
        horizontalAlignment: Text.AlignLeft
    }

    ShelfHeader {
        visible: !tiles.plainTitle
        title: tiles.title
        seeAll: tiles.seeAll
        carousel: tileList
        tileStep: tiles.tileWidth + PlayerMetrics.tileInset * 2 + tileList.spacing
    }

    DHorizontalList {
        id: tileList
        x: -PlayerMetrics.tileInset
        width: parent.width + PlayerMetrics.tileInset * 2
        height: tiles.tileWidth + PlayerMetrics.tileInset * 2 + PlayerMetrics.gridCaptionHeight
        spacing: Theme.spacingXS
        model: tiles.entries

        delegate: MediaTile {
            id: tile
            required property var modelData
            readonly property var options: UiConfig.pageOptions(modelData.type + "s", "")
            width: tiles.tileWidth + PlayerMetrics.tileInset * 2
            kind: modelData.type
            item: modelData.item
            lines: options.lines
            lineOptions: options.lineOptions ?? ({})
            shelfId: tiles.shelfId
            onActivated: tiles.play(modelData)
        }
    }
}
