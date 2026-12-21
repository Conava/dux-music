pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The full view's lyrics or queue, whichever `current` names, fading with `open`. Built while it shows; the last one
// stays while it fades out.
Item {
    id: root

    property bool open: false
    property string current: ""
    property bool animated: false
    // a card behind the pane, transparent for none
    property color surfaceColor: "transparent"

    enabled: open
    opacity: open ? 1 : 0
    visible: open || opacity > 0

    Behavior on opacity {
        enabled: root.animated
        NumberAnimation {
            duration: Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: root.open ? Theme.expressiveCurves.emphasizedDecel : Theme.expressiveCurves.emphasizedAccel
        }
    }

    Rectangle {
        anchors.fill: parent
        visible: color.a > 0
        radius: Theme.cornerRadiusXL
        color: root.surfaceColor
    }

    Loader {
        anchors.fill: parent
        active: root.visible
        sourceComponent: PaneSwap {
            current: root.current
            order: ["lyrics", "queue"]
            sources: ({
                    "lyrics": lyricsPane,
                    "queue": queuePane
                })
        }
    }

    Component {
        id: lyricsPane
        LyricsView {
            artScheme: ArtColors.nowPlaying
        }
    }

    Component {
        id: queuePane
        QueueList {}
    }
}
