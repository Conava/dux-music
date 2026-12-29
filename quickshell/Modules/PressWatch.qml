import QtQuick
import qs.Common

// Lies over the whole window and only listens: it hears of a press before the item under the pointer does, and takes
// nothing from it.
Item {
    id: root

    anchors.fill: parent
    z: Theme.zToast + 1

    function release() {
        Router.pointerDown = watch.active;
    }

    PointHandler {
        id: watch
        acceptedButtons: Qt.AllButtons
        // released later, after the click the release makes
        onActiveChanged: active ? Router.pointerDown = true : Qt.callLater(root.release)
    }
}
