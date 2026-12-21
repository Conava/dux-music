pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Widgets

// The full view's cover, a rounded square the cover flight lands on.
DArtShape {
    id: root

    property var item: null
    // the cover travelling over the window stands in for this one
    property bool held: false

    radius: Theme.cornerRadiusXL
    visible: width > 0

    AlbumArt {
        anchors.fill: parent
        visible: !root.held
        radius: 0
        item: root.item
        handoff: true
    }
}
