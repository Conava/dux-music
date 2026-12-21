import QtQuick
import qs.Common

// How far a pane of the full view is open, 0 to 1. Opening and closing slide it; the first placement and a resize between
// the wide and the narrow form put it in place at once.
QtObject {
    id: root

    property bool open: false
    property bool wide: false
    property bool animated: false
    property int duration: Theme.expressiveDurations.normal
    property var curve: Theme.expressiveCurves.emphasized

    property real value: 0

    property bool _ready: false
    // follows `wide` once everything else has: whichever of `open` and `wide` changes first in a resize, they differ
    property bool _settledWide: false

    // under a drag
    function hold(at: real): void {
        _slide.stop();
        value = at;
    }

    function settle(): void {
        const to = open ? 1 : 0;
        if (_ready && animated && wide === _settledWide) {
            _slide.to = to;
            _slide.restart();
        } else {
            hold(to);
        }
    }

    function _resized(): void {
        _settledWide = wide;
    }

    onOpenChanged: settle()
    onWideChanged: {
        hold(open ? 1 : 0);
        Qt.callLater(_resized);
    }
    Component.onCompleted: {
        _resized();
        settle();
        _ready = true;
    }

    readonly property NumberAnimation _slide: NumberAnimation {
        target: root
        property: "value"
        duration: root.duration
        easing.type: Easing.BezierSpline
        easing.bezierCurve: root.curve
    }
}
