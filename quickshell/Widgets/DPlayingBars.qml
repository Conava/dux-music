pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Window
import qs.DCommon.Common

// The equalizer mark of a playing item: five rounded bars drawn on the 24-unit grid of Material Symbols'
// graphic_eq, at rest the same shape. While `playing` they rise and fall on slow, unrelated cycles. Decorative
// motion, no audio behind it. It draws only while it can be seen: with the item shown in a visible window, inside
// every clipping ancestor, and with motion on. Otherwise it keeps the resting shape and costs nothing.
Item {
    id: root
    objectName: "playingBars"

    property real size: Style.iconSize
    property color color: Style.surfaceText
    // whether the bars move; the caller says when the music plays
    property bool playing: false

    // the bars' heights in grid units, left to right
    readonly property var heights: {
        const units = [];
        for (let i = 0; i < restUnits.length; i++)
            units.push(unitsAt(i));
        return units;
    }
    // 0 at rest, 1 fully moving: eases in on play and out on pause
    property real level: 0
    readonly property bool moving: level > 0

    readonly property real cycle: Style.expressiveDurations.expressiveSlowSpatial
    readonly property real pixelRatio: Window.window?.devicePixelRatio ?? 1
    readonly property bool windowShown: Window.window !== null && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden
    readonly property bool canMove: !Style.reduceMotion && cycle > 0 && visible && windowShown && onScreen
    readonly property bool active: playing && canMove

    // the bar heights of the glyph at rest, the range a bar moves in, and each bar's two cycles in multiples of `cycle`
    // and their phase offsets
    readonly property var restUnits: [4, 12, 20, 12, 4]
    readonly property real lowUnits: 4
    readonly property real highUnits: 20
    readonly property var slowCycles: [3.1, 2.3, 3.7, 2.7, 3.3]
    readonly property var quickCycles: [1.7, 1.3, 1.9, 1.5, 1.1]
    readonly property var slowPhases: [0.4, 2.1, 4.0, 5.3, 1.2]
    readonly property var quickPhases: [3.3, 0.7, 2.6, 4.4, 5.9]
    // A repaint costs the whole window, so the bars step at this rate, not at the display's
    readonly property int frameInterval: 50
    property real clock: 0

    readonly property real unit: size / 24
    readonly property real stripeWidth: snap(2 * unit)

    implicitWidth: Math.round(size)
    implicitHeight: Math.round(size)

    // Whether the item is inside what every clipping ancestor and the window show. Reads each ancestor's geometry, so
    // a scroll or a relayout evaluates it again.
    readonly property bool onScreen: {
        let item = root;
        let x = 0;
        let y = 0;
        const w = root.width;
        const h = root.height;
        while (item) {
            if (item.clip && (x + w <= 0 || y + h <= 0 || x >= item.width || y >= item.height))
                return false;
            if (!item.parent)
                return item === Window.window?.contentItem && !(x + w <= 0 || y + h <= 0 || x >= item.width || y >= item.height);
            x += item.x;
            y += item.y;
            item = item.parent;
        }
        return false;
    }

    // a length rounded to whole device pixels
    function snap(value) {
        return Math.round(value * pixelRatio) / pixelRatio;
    }

    // Bar `index` in grid units: the resting height, then eased toward the two cycles' sum as `level` rises
    function unitsAt(index) {
        const rest = restUnits[index];
        if (level <= 0)
            return rest;
        const tau = Math.PI * 2;
        const wave = 0.6 * Math.sin(tau * clock / (cycle * slowCycles[index]) + slowPhases[index]) + 0.4 * Math.sin(tau * clock / (cycle * quickCycles[index]) + quickPhases[index]);
        const moving = lowUnits + (highUnits - lowUnits) * (0.5 + 0.5 * wave);
        return rest + (moving - rest) * level;
    }

    function retarget() {
        ramp.stop();
        if (!canMove) {
            level = 0;
            return;
        }
        ramp.to = playing ? 1 : 0;
        ramp.restart();
    }

    onActiveChanged: retarget()
    onCanMoveChanged: retarget()
    Component.onCompleted: retarget()

    NumberAnimation {
        id: ramp

        target: root
        property: "level"
        duration: Style.expressiveDurations.expressiveEffects
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Style.expressiveCurves.expressiveEffects
    }

    // whether the frame timer runs
    readonly property bool ticking: tick.running

    Timer {
        id: tick

        interval: root.frameInterval
        repeat: true
        running: root.moving
        onTriggered: root.clock += interval
    }

    Row {
        x: root.snap(3 * root.unit)
        y: 0
        height: root.height
        spacing: root.stripeWidth

        Repeater {
            model: root.restUnits.length

            Rectangle {
                id: bar

                required property int index

                width: root.stripeWidth
                height: Math.max(bar.width, 2 * Math.round(root.heights[bar.index] * root.unit * root.pixelRatio / 2) / root.pixelRatio)
                y: (root.height - bar.height) / 2
                radius: bar.width / 2
                color: root.color
            }
        }
    }
}
