import QtQuick
import qs.Common

// The top of a DetailLayout's list: the room for the page top or the edit block, the hero while it is stacked, then
// the page's own parts.
Item {
    id: root

    required property DetailLayout layout
    // the view this is the top of
    required property Flickable view
    default property alias content: column.data
    readonly property bool inUse: layout.view === view

    width: parent?.width ?? 0
    implicitHeight: column.y + (column.implicitHeight > 0 ? column.implicitHeight + PlayerMetrics.sectionSpacing : 0)

    // also runs at creation when this is the view in use
    onInUseChanged: {
        if (inUse)
            layout.heroSlot = slot;
    }

    Column {
        id: column
        y: root.layout.room
        width: root.width
        spacing: PlayerMetrics.sectionSpacing

        Item {
            id: slot
            width: parent.width
            height: root.layout.hero.implicitHeight
            visible: root.layout.heroShown && !root.layout.beside
        }
    }
}
