pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Effects
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// One line under a title: the track's artists or its album, each name a link. Hidden when the track has none.
// With `scrolls`, a line too long for its width runs round as a marquee while `active`, at the title's pace, and
// elides at rest.
Item {
    id: root

    property var track: null
    // "artists" | "album"
    property string line: "artists"
    property bool centered: true
    property real fontSize: Theme.fontSizeSmall
    // a changed line slides out and in; only now-playing shows these lines
    property bool slide: true
    property bool scrolls: false
    // the owner's say on whether the line may move now, e.g. shown and playing
    property bool active: false

    readonly property Item content: line === "album" ? album : artists
    readonly property string text: line === "album" ? track?.album ?? "" : (track?.artists ?? []).map(a => a.name).join(", ")
    readonly property bool shown: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    readonly property bool running: scrolls && active && shown && content.implicitWidth > width && Theme.animationsEnabled
    // one lap: the line, then the gap before its copy comes round
    readonly property real lap: content.implicitWidth + PlayerMetrics.mediaTextScrollGap
    property real offset: 0
    property real holdMs: 0
    property double lastStepAt: 0

    function alignedX(itemWidth) {
        if (running)
            return LayoutMirroring.enabled ? width - itemWidth + offset : -offset;
        if (centered)
            return (width - itemWidth) / 2;
        return LayoutMirroring.enabled ? width - itemWidth : 0;
    }

    function restart() {
        offset = 0;
        holdMs = PlayerMetrics.mediaTextScrollHold;
        lastStepAt = Date.now();
    }

    visible: line === "album" ? (track?.album ?? "") !== "" : (track?.artists ?? []).length > 0
    implicitWidth: content.implicitWidth
    implicitHeight: content.implicitHeight
    clip: running
    opacity: change.fade
    transform: Translate {
        x: change.shift
    }
    onRunningChanged: restart()
    onTextChanged: restart()

    layer.enabled: running
    layer.effect: MultiEffect {
        maskEnabled: true
        maskSource: edgeMask
        // the defaults cut at any alpha above zero; these follow the mask's gradient
        maskThresholdMin: 0.5
        maskSpreadAtMin: 1
    }

    TextSlide {
        id: change
        owner: root
        text: root.text
        font: album.font
        color: ArtColors.textVariant
        horizontalAlignment: root.centered ? Text.AlignHCenter : LayoutMirroring.enabled ? Text.AlignRight : Text.AlignLeft
        active: root.slide
    }

    ArtistLinks {
        id: artists
        x: root.alignedX(width)
        visible: root.line === "artists"
        width: root.running ? implicitWidth : Math.min(implicitWidth, root.width)
        artists: root.track?.artists ?? []
        fontSize: root.fontSize
        color: ArtColors.textVariant
    }

    LinkText {
        id: album
        x: root.alignedX(width)
        visible: root.line === "album"
        width: root.running ? implicitWidth : Math.min(implicitWidth, root.width)
        text: root.track?.album ?? ""
        linked: (root.track?.albumId ?? "") !== ""
        font.pixelSize: root.fontSize
        color: ArtColors.textVariant
        onActivated: Router.go("album", root.track.albumId)
    }

    // the copy that follows the line round: it links like the line but stays out of the Tab chain
    Loader {
        x: root.content.x + (LayoutMirroring.enabled ? -root.lap : root.lap)
        active: root.running
        sourceComponent: root.line === "album" ? albumCopy : artistsCopy
    }

    Component {
        id: artistsCopy
        ArtistLinks {
            artists: root.track?.artists ?? []
            fontSize: root.fontSize
            color: ArtColors.textVariant
            focusable: false
            Accessible.ignored: true
        }
    }

    Component {
        id: albumCopy
        LinkText {
            text: root.track?.album ?? ""
            linked: (root.track?.albumId ?? "") !== ""
            activeFocusOnTab: false
            font.pixelSize: root.fontSize
            color: ArtColors.textVariant
            Accessible.ignored: true
            onActivated: Router.go("album", root.track.albumId)
        }
    }

    // both ends fade while the line moves
    Rectangle {
        id: edgeMask
        readonly property real edge: Math.min(0.5, Theme.spacingL / Math.max(1, root.width))
        // the start fades in as the text leaves its resting place, so a line at rest starts crisp
        readonly property real startEdge: Math.min(edge, root.offset / Math.max(1, root.width))
        readonly property real leftEdge: root.LayoutMirroring.enabled ? edge : startEdge
        readonly property real rightEdge: root.LayoutMirroring.enabled ? startEdge : edge
        anchors.fill: parent
        visible: false
        layer.enabled: root.running
        gradient: Gradient {
            orientation: Gradient.Horizontal
            GradientStop {
                position: 0
                color: edgeMask.leftEdge > 0 ? "transparent" : "white"
            }
            GradientStop {
                position: edgeMask.leftEdge
                color: "white"
            }
            GradientStop {
                position: 1 - edgeMask.rightEdge
                color: "white"
            }
            GradientStop {
                position: 1
                color: edgeMask.rightEdge > 0 ? "transparent" : "white"
            }
        }
    }

    // a timer instead of an animation: a running animation commits a frame every vsync
    Timer {
        interval: PlayerMetrics.mediaTextScrollStep
        repeat: true
        running: root.running
        onTriggered: {
            const now = Date.now();
            const elapsed = Math.min(now - root.lastStepAt, interval * 4);
            root.lastStepAt = now;
            if (root.holdMs > 0) {
                root.holdMs -= elapsed;
                return;
            }
            root.offset = (root.offset + elapsed * PlayerMetrics.mediaTextScrollSpeed / 1000) % root.lap;
        }
    }
}
