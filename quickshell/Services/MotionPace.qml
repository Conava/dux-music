pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common

// One tick of about 60 a second for motion too slow or soft to need more. Every step repaints much of the window, so
// at 240 Hz these would cost four times as much, and with a tick each they would repaint apart from each other.
Singleton {
    id: root

    property int users: 0

    signal tick(real seconds)

    function hold(on: bool): void {
        users = Math.max(0, users + (on ? 1 : -1));
    }

    FrameAnimation {
        property real elapsed: 0
        running: root.users > 0
        onRunningChanged: elapsed = 0
        onTriggered: {
            elapsed += frameTime;
            // up to about 100 Hz that is every frame
            if (PlayerMetrics.motionPace - elapsed > frameTime * 0.7)
                return;
            const seconds = elapsed;
            elapsed = 0;
            root.tick(seconds);
        }
    }
}
