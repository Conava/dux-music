pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Templates as T
import qs.Common

// The karaoke view over the full view. It fills it, up under the window's header; the owner opens and closes it.
Item {
    id: root

    property bool open: false
    property bool animated: false
    // the full view is on screen and not minimized
    property bool shown: false
    property real ambientReach: 0
    // why the track has no karaoke, "" when it has
    property string message: ""
    // takes the focus back when what opened the view is gone
    property Item home: null

    property real openness: 0
    // the full view is out of sight, and staying so
    readonly property bool covers: (open || held) && openness === 1
    // the full view closes with this over it: it stays up until the full view is gone, so the player doesn't flash
    property bool held: false
    readonly property KaraokeStage stage: loader.item as KaraokeStage
    readonly property real controlsHeight: stage?.controlsHeight ?? 0

    property Item _opener: null
    property int _openerReason: Qt.OtherFocusReason
    // read as the view opens: the opener loses it once the full view is disabled
    property bool _openerByKeys: false

    // by key to the play button, so Space plays and pauses at once
    function takeFocus(reason: int): void {
        const target = reason === Qt.TabFocusReason ? stage?.playButton() ?? stage?.closeButton : stage?.closeButton;
        target?.forceActiveFocus(reason);
    }

    function release(): void {
        if (!held)
            return;
        held = false;
        _reveal();
    }

    function _moveFocus(): void {
        if (open) {
            takeFocus(_openerByKeys ? Qt.TabFocusReason : Qt.PopupFocusReason);
            return;
        }
        const back = _opener?.visible && _opener.enabled ? _opener : home;
        back?.forceActiveFocus(_openerReason);
        _opener = null;
    }

    function _reveal(): void {
        reveal.stop();
        if (held)
            return;
        if (!animated || !Router.nowPlayingOpen) {
            openness = open ? 1 : 0;
            return;
        }
        reveal.to = open ? 1 : 0;
        reveal.start();
    }

    visible: open || openness > 0
    opacity: openness
    Accessible.role: Accessible.Dialog
    Accessible.name: I18n.tr("Karaoke", "full view button and the view it opens: large synced lyrics for singing along")

    onVisibleChanged: {
        if (!visible)
            release();
    }
    onOpenChanged: {
        held = !open && !Router.nowPlayingOpen && (parent?.visible ?? false);
        // when the full view closes with it, the window places the focus
        if (parent?.visible && Router.nowPlayingOpen) {
            if (open) {
                _opener = Window.activeFocusItem;
                _openerReason = (_opener as T.Control)?.focusReason ?? Qt.OtherFocusReason;
                _openerByKeys = (_opener as T.Control)?.visualFocus ?? false;
            }
            Qt.callLater(_moveFocus);
        }
        _reveal();
    }
    Component.onCompleted: _reveal()

    // the full view opened again before it was gone
    Connections {
        target: Router
        function onNowPlayingOpenChanged() {
            if (Router.nowPlayingOpen)
                root.release();
        }
    }

    NumberAnimation {
        id: reveal
        target: root
        property: "openness"
        duration: root.open ? Theme.expressiveDurations.normal : Theme.expressiveDurations.expressiveEffects
        easing.type: Easing.BezierSpline
        easing.bezierCurve: root.open ? Theme.expressiveCurves.emphasizedDecel : Theme.expressiveCurves.emphasizedAccel
    }

    // the full view underneath gets neither clicks nor the pointer's shape
    MouseArea {
        y: -root.ambientReach
        width: parent.width
        height: parent.height + root.ambientReach
        acceptedButtons: Qt.LeftButton | Qt.RightButton | Qt.MiddleButton
        hoverEnabled: true
        onWheel: wheel => wheel.accepted = true
    }

    Loader {
        id: loader
        anchors.fill: parent
        active: root.visible
        transform: Scale {
            origin.x: root.width / 2
            origin.y: root.height / 2
            xScale: root.open ? PlayerMetrics.pageEnterScale + (1 - PlayerMetrics.pageEnterScale) * root.openness : 1
            yScale: xScale
        }
        sourceComponent: KaraokeStage {
            shown: root.shown
            ambientReach: root.ambientReach
            message: root.message
        }
    }
}
