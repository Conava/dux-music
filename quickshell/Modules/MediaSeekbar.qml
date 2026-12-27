pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Common as DC
import qs.DCommon.Widgets
import "../Common/SeekTrack.js" as SeekTrack

// The seekbar on the player's position clock. Its wave moves only while shown and playing, and lies flat while paused.
// Styled (the full view and the docked bar): the look picked in Settings > Now playing. Otherwise the shell's wavy line.
Item {
    id: root

    readonly property real length: PlayerService.duration
    // false: a progress bar only (no seeking, no focus)
    property bool interactive: true
    property bool styled: false
    // the docked bar's height
    property bool thin: false
    readonly property bool slider: styled && UiConfig.seekSlider
    readonly property bool solid: styled && !slider
    readonly property bool dot: slider && UiConfig.seekDot
    // false: the bar stays straight whatever the style says
    property bool waves: true
    readonly property bool wavy: waves && (!styled || slider && UiConfig.seekWavy)
    // the wave still has amplitude left to ease out
    property bool waveMoving: false
    property color fillColor: ArtColors.accent
    property color trackColor: ArtColors.accentTrack
    // the handle keeps half its width from the ends, so the track maps onto the span between them
    readonly property real handleInset: !slider ? 0 : (dot ? PlayerMetrics.seekDotSize : Theme.sliderHandleWidth) / 2
    readonly property real handleGap: dot ? Theme.spacingXS : Theme.sliderHandleGap
    property real handleWidth: dot ? PlayerMetrics.seekDotSize : isSeeking ? Theme.sliderHandleWidthPressed : Theme.sliderHandleWidth
    property real handleHeight: dot ? PlayerMetrics.seekDotSize : PlayerMetrics.seekHandleHeight
    readonly property bool usable: interactive && enabled && length > 0
    readonly property bool canSeek: usable && PlayerService.seekable
    // a track that can't seek dims the bar and says why when it is used
    readonly property bool explains: usable && !PlayerService.seekable
    // a minimized window still counts as visible to its items
    readonly property bool shown: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    readonly property bool playing: PlayerService.playing && !PlayerService.loading
    readonly property bool waving: playing && wavy
    // in a settings preview: the wave stands, and the position moves only on the player's own ticks
    readonly property bool still: {
        for (let p = root.parent; p; p = p.parent) {
            if (p.objectName === "stillPicture")
                return true;
        }
        return false;
    }
    // unstyled: M3WaveProgress's own defaults
    readonly property real waveAmplitude: styled ? PlayerMetrics.seekWaveAmplitude : 1.6
    readonly property real wavelength: styled ? PlayerMetrics.seekWavelength : 20
    readonly property real waveSpeed: styled ? PlayerMetrics.seekWaveSpeed : 1.8
    readonly property real lineWidth: styled ? PlayerMetrics.seekLineWidth : 2
    property real playerValue: 0
    property real seekPreviewRatio: -1
    // 0–1, the preview while seeking
    readonly property real value: seekPreviewRatio >= 0 ? seekPreviewRatio : playerValue
    property bool isSeeking: false
    property real committedSeekRatio: -1
    property int settleChecks: 0

    function clampRatio(ratio) {
        return Math.max(0, Math.min(1, ratio));
    }

    function ratioOf(seconds) {
        return length > 0 ? clampRatio(seconds / length) : 0;
    }

    function seekTo(seconds) {
        if (explains)
            PlayerService.explainNoSeek();
        if (!canSeek)
            return;
        const clamped = Math.max(0, Math.min(seconds, length * 0.99));
        PlayerService.seek(clamped);
        seekPreviewRatio = ratioOf(clamped);
        committedSeekRatio = seekPreviewRatio;
        settleChecks = 15;
        settle.restart();
    }

    function clearPreview() {
        settle.stop();
        committedSeekRatio = -1;
        if (!isSeeking)
            seekPreviewRatio = -1;
    }

    objectName: "mediaSeekbar"
    implicitHeight: styled && !thin ? Theme.sliderHandleHeight : PlayerMetrics.mediaSeekbarHeight
    activeFocusOnTab: usable
    LayoutMirroring.enabled: false
    LayoutMirroring.childrenInherit: true
    Accessible.role: interactive ? Accessible.Slider : Accessible.ProgressBar
    Accessible.name: I18n.tr("Position", "seekbar accessible name")
    Accessible.focusable: usable
    Accessible.onIncreaseAction: seekTo(value * length + 5)
    Accessible.onDecreaseAction: seekTo(value * length - 5)

    Keys.onPressed: event => {
        if (!usable)
            return;
        switch (event.key) {
        case Qt.Key_Left:
            seekTo(value * length - 5);
            break;
        case Qt.Key_Right:
            seekTo(value * length + 5);
            break;
        case Qt.Key_PageUp:
            seekTo(value * length + length / 10);
            break;
        case Qt.Key_PageDown:
            seekTo(value * length - length / 10);
            break;
        case Qt.Key_Home:
            seekTo(0);
            break;
        case Qt.Key_End:
            seekTo(length);
            break;
        default:
            return;
        }
        event.accepted = true;
    }

    Binding on playerValue {
        value: root.ratioOf(PlayerService.position)
        when: !frames.running
        restoreMode: Binding.RestoreNone
    }

    // follows the running position where the bar moves far enough between two of the position's own ticks to show
    PacedMotion {
        id: frames
        running: !root.still && root.shown && PlayerService.positionRunning && root.length > 0 && root.width / root.length * PlayerService.positionRate * PlayerMetrics.positionTick / 1000 >= 1
        onTriggered: root.playerValue = root.ratioOf(PlayerService.livePosition())
    }

    PacedMotion {
        running: wave.isPlaying && wave.visible && Theme.animationsEnabled
        onTriggered: seconds => wave.phase = (wave.phase + wave.phaseSpeed * seconds) % (2 * Math.PI)
    }

    PositionHold {
        active: root.shown
    }

    readonly property int settlePollInterval: 80

    // after a seek the preview holds until the reported position catches up
    Timer {
        id: settle
        interval: root.settlePollInterval
        repeat: true
        onTriggered: {
            if (root.isSeeking || root.committedSeekRatio < 0 || Math.abs(root.playerValue - root.committedSeekRatio) <= 0.0015 || root.settleChecks <= 0) {
                root.clearPreview();
                return;
            }
            root.settleChecks -= 1;
        }
    }

    FocusRing {
        readonly property real clearance: -Theme.focusRingOffset - (root.slider ? Math.max(0, root.handleHeight - root.height) / 2 : 0)
        // around the handle where that is taller than the seekbar
        anchors.topMargin: clearance
        anchors.bottomMargin: clearance
        radius: Theme.cornerRadiusXS + Theme.focusRingOffset
        visible: root.activeFocus
    }

    Behavior on handleWidth {
        enabled: Theme.animationsEnabled && root.shown
        DC.DAnim {
            duration: Theme.expressiveDurations.expressiveEffects
            easing.bezierCurve: Theme.expressiveCurves.standard
        }
    }

    Behavior on handleHeight {
        enabled: Theme.animationsEnabled && root.shown
        DC.DAnim {
            duration: Theme.expressiveDurations.expressiveEffects
            easing.bezierCurve: Theme.expressiveCurves.standard
        }
    }

    M3WaveProgress {
        id: wave
        anchors.fill: parent
        // the slider's played part ends at the handle's gap; shorter than its own round ends it isn't drawn
        readonly property real playedEnd: handle.x - root.handleGap
        visible: root.length > 0 && !root.solid && (!root.slider || playedEnd >= lineWidth)
        opacity: root.explains ? Theme.disabledOpacity : 1
        value: root.slider ? playedEnd / Math.max(1, width) : root.value
        fillColor: root.fillColor
        playheadColor: root.fillColor
        trackColor: root.slider ? "transparent" : root.trackColor
        lineWidth: root.lineWidth
        wavelength: root.wavelength
        phaseSpeed: root.waveSpeed
        // its own timer would repaint between the shared ticks that move the phase above
        tickInterval: 2147483647
        roundEnds: root.slider
        showPlayhead: !root.slider
        // M3WaveProgress eases its amplitude itself; when the wave ends it keeps moving until it is flat. currentAmp
        // depends on isPlaying, so it is read later: set at once, it loops when the amplitude doesn't animate
        isPlaying: !root.still && root.shown && (root.waving || root.waveMoving)
        // the seekbar can be gone by then, with its page
        onCurrentAmpChanged: Qt.callLater(() => {
            if (wave)
                root.waveMoving = wave.currentAmp > 0;
        })
        amp: root.waving ? root.waveAmplitude : 0

        Binding on currentAmp {
            when: root.still && root.wavy
            value: root.waveAmplitude
        }
    }

    // the slider's handle and unplayed part; the wave draws the played one
    Item {
        anchors.fill: parent
        visible: root.slider && root.length > 0
        opacity: root.explains ? Theme.disabledOpacity : 1

        Rectangle {
            id: handle
            x: SeekTrack.handleCenter(root.value, root.width, root.handleInset) - width / 2
            anchors.verticalCenter: parent.verticalCenter
            width: root.handleWidth
            height: root.handleHeight
            radius: Theme.fullRadius(width, height)
            color: root.fillColor
        }

        Rectangle {
            x: handle.x + handle.width + root.handleGap
            anchors.verticalCenter: parent.verticalCenter
            width: Math.max(0, parent.width - x)
            height: root.lineWidth
            visible: width >= height
            radius: Theme.fullRadius(width, height)
            color: root.trackColor
        }
    }

    // the bar: the played part is at least as long as it is thick, so its ends stay round
    Rectangle {
        anchors.verticalCenter: parent.verticalCenter
        width: parent.width
        height: PlayerMetrics.seekBarThickness
        visible: root.solid && root.length > 0
        opacity: root.explains ? Theme.disabledOpacity : 1
        radius: Theme.fullRadius(width, height)
        color: root.trackColor

        Rectangle {
            width: Math.max(height, parent.width * root.value)
            height: parent.height
            visible: root.value > 0
            radius: parent.radius
            color: root.fillColor
        }
    }

    MouseArea {
        id: mouse
        anchors.fill: parent
        cursorShape: root.canSeek ? Qt.PointingHandCursor : Qt.ArrowCursor
        enabled: root.usable

        function preview(x) {
            root.seekPreviewRatio = SeekTrack.ratioAt(x, root.width, root.handleInset);
        }

        onPressed: event => {
            if (root.explains) {
                PlayerService.explainNoSeek();
                return;
            }
            root.clearPreview();
            root.isSeeking = true;
            preview(event.x);
        }
        onPositionChanged: event => {
            if (pressed && root.isSeeking)
                preview(event.x);
        }
        onReleased: {
            if (!root.isSeeking)
                return;
            root.isSeeking = false;
            root.seekTo(root.seekPreviewRatio * root.length);
        }
        onCanceled: {
            root.isSeeking = false;
            root.clearPreview();
        }
    }
}
