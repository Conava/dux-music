pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// The full view's lyrics or queue, whichever `current` names, fading with `open`. Built while it shows; the last one
// stays while it fades out, and an open one keeps its place under the karaoke view.
Item {
    id: root

    property bool open: false
    property string current: ""
    property bool animated: false
    // the owner is still moving: what has faded out stays built until it rests, as taking it apart costs a frame
    property bool moving: false
    // {lyrics, queue}: the settings preview's stand-ins
    property var samples: null
    // the panes stand on a card or a sheet of the card's colour, so their rows take the tone inside it
    property bool onCard: false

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

    Loader {
        anchors.fill: parent
        active: root.visible || root.moving || root.open && Router.nowPlayingOpen
        sourceComponent: PaneSwap {
            current: root.current
            order: ["lyrics", "queue"]
            sources: root.samples ?? ({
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
        QueueList {
            rowColor: root.onCard && ArtColors.lightSurfaces ? ArtColors.chipColor : PlayerMetrics.listRowColor
        }
    }
}
