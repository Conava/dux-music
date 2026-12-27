import QtQuick
import qs.Common

// A page header's button row over a track list: the buttons at the start and, while the list has no column header,
// its sort button at the other end. The sort button drops below the buttons when the two don't fit.
Item {
    id: root

    property var list: null
    // space above the row, and the height of the buttons' line
    property real topPadding: 0
    property real buttonHeight: Theme.buttonHeightS
    default property alias content: holder.data

    readonly property Item lead: holder.children[0] ?? null
    readonly property real leadWidth: Math.min(lead?.implicitWidth ?? 0, width)
    readonly property bool inline: leadWidth + Theme.spacingM + sort.width <= width

    // the buttons' line when the sort button shares it: the taller of the two, the other centred in it
    readonly property real line: sort.visible && inline ? Math.max(buttonHeight, sort.height) : buttonHeight
    readonly property real leadOffset: (line - buttonHeight) / 2

    width: parent?.width ?? 0
    implicitHeight: topPadding + (sort.visible && !inline ? holder.height + Theme.spacingS + sort.height : Math.max(line, leadOffset + holder.height))

    Item {
        id: holder
        y: root.topPadding + root.leadOffset
        width: root.leadWidth
        height: childrenRect.height
    }

    TrackSortButton {
        id: sort
        list: root.list
        maximumWidth: root.width
        x: root.width - width
        y: root.inline ? root.topPadding + (root.line - height) / 2 : root.topPadding + holder.height + Theme.spacingS
    }
}
