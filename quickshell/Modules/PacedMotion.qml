import QtQuick
import qs.Services

// Triggers on MotionPace's shared tick while running.
QtObject {
    id: root

    property bool running: false
    property bool _held: false

    signal triggered(real seconds)

    readonly property Connections _ticks: Connections {
        target: MotionPace
        enabled: root.running
        function onTick(seconds) {
            root.triggered(seconds);
        }
    }

    // no helper function: while the object is torn down QML can no longer resolve its own functions
    onRunningChanged: {
        if (root._held === root.running)
            return;
        root._held = root.running;
        MotionPace.hold(root.running);
    }
    Component.onCompleted: {
        if (root._held === root.running)
            return;
        root._held = root.running;
        MotionPace.hold(root.running);
    }
    Component.onDestruction: {
        if (!root._held)
            return;
        root._held = false;
        MotionPace.hold(false);
    }
}
