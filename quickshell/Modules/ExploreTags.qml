pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The moods and genres of Explore as chips; a chip opens its shelves on the Explore page.
Column {
    id: root

    required property string libraryId
    // the library's Explore overview, null until it is known
    property var overview: null
    readonly property bool hasContent: (overview?.moods?.length ?? 0) > 0 || (overview?.genres?.length ?? 0) > 0

    width: parent?.width ?? 0
    spacing: PlayerMetrics.shelfSpacing

    TagSection {
        title: I18n.tr("Moods", "explore section of moods to browse")
        list: root.overview?.moods ?? []
        onPicked: tag => Router.go("explore", root.libraryId + "/" + tag.id)
    }

    TagSection {
        title: UiConfig.typeLabel("genres")
        list: root.overview?.genres ?? []
        onPicked: tag => Router.go("explore", root.libraryId + "/" + tag.id)
    }
}
