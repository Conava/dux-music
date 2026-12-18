import QtQuick
import qs.Common

// A stand-in for content on its way: a surface-colored block that pulses while it is on screen.
Rectangle {
    id: root

    readonly property bool windowShown: Window.window !== null && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden

    color: Theme.chipSurface
    radius: Theme.cornerRadiusXS

    SequentialAnimation on opacity {
        running: root.visible && root.windowShown && Theme.animationsEnabled
        loops: Animation.Infinite

        NumberAnimation {
            to: 0.6
            duration: Theme.expressiveDurations.extraLarge
            easing.type: Easing.InOutSine
        }
        NumberAnimation {
            to: 1
            duration: Theme.expressiveDurations.extraLarge
            easing.type: Easing.InOutSine
        }
    }
}
