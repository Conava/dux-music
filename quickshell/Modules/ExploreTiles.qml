pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// What Explore offers as tiles: the new releases and every chart, one carousel each. The titles open the Explore page.
Column {
    id: root

    required property string libraryId
    // the library's Explore overview, null until it is known
    property var overview: null
    readonly property bool hasContent: (overview?.newReleases?.length ?? 0) > 0 || (overview?.charts?.length ?? 0) > 0

    function entriesOf(shelf) {
        return shelf.items.map(i => ({
                    "type": i.type,
                    "item": i[i.type]
                }));
    }

    width: parent?.width ?? 0
    spacing: PlayerMetrics.shelfSpacing

    TileRow {
        title: I18n.tr("New releases", "explore section of recently released albums")
        seeAll: ["explore", root.libraryId]
        entries: (root.overview?.newReleases ?? []).map(a => ({
                    "type": "album",
                    "item": a
                }))
    }

    Repeater {
        model: root.overview?.charts ?? []

        TileRow {
            id: chart
            required property var modelData
            title: chart.modelData.title
            seeAll: ["explore", root.libraryId]
            entries: root.entriesOf(chart.modelData)
        }
    }
}
