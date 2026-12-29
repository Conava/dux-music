pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// Drags a playlist's tile or row onto a folder. It is a child of what is dragged and exists only while there are
// folders to drop on.
Item {
    id: root

    required property var playlist
    anchors.fill: parent

    DragHandler {
        id: handler
        parent: root.parent
        target: null
        onActiveChanged: {
            if (active) {
                Router.dragPlaylist = root.playlist.id;
                ghost.active = true;
                Router.dragged = ghost.item as Item;
                return;
            }
            Router.dragged = null;
            (ghost.item as Rectangle)?.Drag.drop();
            ghost.active = false;
        }
    }

    // the drag image: a chip with the name, built only while dragging
    Loader {
        id: ghost
        parent: root.Window.window?.contentItem ?? root
        active: false
        z: Theme.zDrag

        // positioned itself: Drag follows its own item's geometry, not the loader's
        sourceComponent: Rectangle {
            x: handler.active ? handler.parent.mapToItem(ghost, handler.centroid.position.x, handler.centroid.position.y).x : 0
            y: handler.active ? handler.parent.mapToItem(ghost, handler.centroid.position.x, handler.centroid.position.y).y : 0
            width: label.implicitWidth + Theme.spacingL * 2
            height: Theme.buttonHeightXS
            radius: Theme.fullRadius(width, height)
            color: Theme.secondaryContainer
            Drag.active: true
            Drag.keys: ["dmusic/playlist"]
            Drag.hotSpot.x: 0
            Drag.hotSpot.y: 0

            StyledText {
                id: label
                anchors.centerIn: parent
                text: root.playlist?.name ?? ""
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.onSecondaryContainer
            }
        }
    }
}
