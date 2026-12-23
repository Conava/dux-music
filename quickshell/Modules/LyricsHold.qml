import QtQuick
import qs.Services

// Holds PlayerService.watchLyrics while active, so the daemon looks lyrics up only while something needs them.
QtObject {
    id: root

    property bool active: false
    property bool _held: false

    // no helper function: while the object is torn down QML can no longer resolve its own functions
    onActiveChanged: {
        if (root._held === root.active)
            return;
        root._held = root.active;
        PlayerService.watchLyrics(root.active);
    }
    Component.onCompleted: {
        if (root._held === root.active)
            return;
        root._held = root.active;
        PlayerService.watchLyrics(root.active);
    }
    Component.onDestruction: {
        if (!root._held)
            return;
        root._held = false;
        PlayerService.watchLyrics(false);
    }
}
