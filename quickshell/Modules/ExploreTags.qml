pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The moods and genres of Explore as chips, as many rows as maxRows; a chip opens its shelves on the Explore page and
// the title opens Explore with all of them.
Column {
    id: root

    required property string title
    required property string libraryId
    // the library's Explore overview, null until it is known
    property var overview: null
    readonly property var tags: (overview?.moods ?? []).concat(overview?.genres ?? [])
    readonly property bool hasContent: tags.length > 0
    readonly property int maxRows: 2

    width: parent?.width ?? 0
    spacing: Theme.spacingS

    ShelfHeader {
        title: root.title
        seeAll: ["explore", root.libraryId]
    }

    // whole rows only: the chips past maxRows are cut off and can't be reached
    Item {
        width: parent.width
        height: Math.min(chips.implicitHeight, Theme.buttonHeightM * root.maxRows + Theme.spacingS * (root.maxRows - 1))
        clip: true

        Flow {
            id: chips
            width: parent.width
            spacing: Theme.spacingS

            Repeater {
                model: root.tags

                TagChip {
                    required property var modelData
                    readonly property bool shown: y < chips.parent.height
                    tag: modelData
                    enabled: shown
                    Accessible.ignored: !shown
                    onClicked: Router.go("explore", root.libraryId + "/" + modelData.id)
                }
            }
        }
    }
}
