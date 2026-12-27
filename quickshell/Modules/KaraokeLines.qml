pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "../Common/Karaoke.js" as Karaoke
import "../Common/LyricsModel.js" as LyricsModel

// The karaoke view's lines: the previous, the current and the next one at one size, and the one after them smaller below.
// The current line is told by its color, so nothing grows or shrinks around the line being sung. A duet has a lane per
// voice, each with its own lines, standing side by side. Every line is laid out at full size and drawn smaller, so it
// keeps its wraps while it grows.
Item {
    id: root

    required property LyricsController controller
    // Karaoke.palette's colors
    required property var colors
    property bool shown: false

    readonly property var items: LyricsModel.buildItems(controller.lines, PlayerMetrics.lyricsBreakGap)
    readonly property var voices: Karaoke.voices(items)
    readonly property bool duet: voices.length > 1
    readonly property var singing: Karaoke.litSides(items, controller.sampleTime, duet)
    // where each lane is now, and where it was placed last: Karaoke.cursors' lanes
    readonly property var tracked: items.length > 0 ? Karaoke.cursors(items, controller.sampleTime, controller.followIndex, duet) : []
    readonly property string trackedKey: tracked.map(lane => lane.cursor + ":" + lane.boundary).join(" ")
    property var lanes: []
    // the newest line of any lane
    readonly property int centreItem: Math.max(-1, ...lanes.map(lane => lane.cursor))
    property real centreTime: -Infinity
    property real now: 0
    readonly property bool needsClock: {
        const at = controller.sampleTime;
        return rows.some(index => {
            const item = items[index];
            if (item?.kind === "break")
                return lanes.some(lane => lane.cursor === index);
            return item && Theme.animationsEnabled && UiConfig.lyricsWordSync && LyricsModel.sweeping(item, at, PlayerMetrics.lyricsSweepWindow);
        });
    }

    readonly property bool narrow: width < PlayerMetrics.fullWideBreakpoint
    readonly property real leadFontSize: Math.round(Math.max(PlayerMetrics.karaokeLeadMin, Math.min(PlayerMetrics.karaokeLeadMax, height / PlayerMetrics.karaokeLeadHeightDivisor, width / PlayerMetrics.karaokeLeadWidthDivisor)))
    // a break takes the room of a line, so the lines after it keep their places as it begins and ends
    readonly property real breakSize: Math.ceil(leadMeasure.lineHeight)
    readonly property real markSpace: Theme.spacingS + Theme.spacingXS
    // a changed key arranges the rows again, without motion
    readonly property string frame: [width, height, leadMeasure.lineHeight, backgroundMeasure.lineHeight].join(" ")

    // place by item index: {y, scale, shown, role}
    property var places: ({})
    // the indexes of the items with a row
    property var rows: []
    // only a line change moves the rows; a resize puts them in place at once
    property bool moves: false
    // other lyrics arrive: their rows are placed at once, for the time the controller reads right after
    property bool switching: true
    // a text measures 0 until its component is complete
    property bool canMeasure: false

    function together(item): bool {
        return item.kind === "line" && item.parts.some(part => part.chorus);
    }

    function wrapWidth(item): real {
        const sided = item.kind === "line" && item.parts.some(part => part.side !== 0);
        if (duet && Karaoke.laneOf(item) !== 0)
            return Math.round(width * PlayerMetrics.karaokeLaneShare);
        if (narrow)
            return Math.round(width * (sided ? PlayerMetrics.karaokeNarrowSideShare : PlayerMetrics.karaokeNarrowCentreShare));
        return Math.round(width * (sided ? PlayerMetrics.karaokeSideShare : PlayerMetrics.karaokeCentreShare));
    }

    function heightOf(item): real {
        const layouts = item.kind === "line" ? LyricsModel.partLayouts(item.parts, wrapWidth(item), leadMeasure, backgroundMeasure, Theme.spacingXS) : [];
        return LyricsModel.rowHeight(item, layouts, breakSize, Theme.spacingS, Theme.spacingXS) + (together(item) ? markSpace : 0);
    }

    function arrange(moving: bool): void {
        if (!canMeasure || width <= 0 || height <= 0)
            return;
        moves = moving && shown && Theme.animationsEnabled;
        const window = Karaoke.windowOf(items, lanes).map(row => Object.assign(row, {
                "height": heightOf(items[row.index])
            }));
        const room = {
            "height": height,
            "gap": Theme.spacingM,
            "line": breakSize + Theme.spacingS * 2,
            "small": PlayerMetrics.karaokeAfterShare
        };
        const next = {};
        for (const place of Karaoke.place(window, lanes, room))
            next[place.index] = place;
        // a row about to go keeps its last place, or it would change its colors as it is torn down
        for (const index of rows)
            next[index] = next[index] ?? places[index];
        places = next;
        rows = window.map(row => row.index);
    }

    function settled(): void {
        switching = false;
    }

    // a clock that steps back a moment after a lane moved on doesn't bring it back
    onTrackedKeyChanged: {
        if (!controller.seeking && Karaoke.keepsLanes(lanes, tracked, centreTime, controller.sampleTime, PlayerMetrics.lyricsFollowBackstepSlack))
            return;
        centreTime = controller.sampleTime;
        lanes = tracked;
    }
    onLanesChanged: {
        arrange(!switching);
    }
    onItemsChanged: {
        centreTime = -Infinity;
        switching = true;
        lanes = tracked;
        arrange(false);
        Qt.callLater(settled);
    }
    onFrameChanged: arrange(false)
    Component.onCompleted: {
        canMeasure = true;
        now = controller.currentTime();
        lanes = tracked;
        arrange(false);
        Qt.callLater(settled);
    }

    readonly property real sampleTime: controller.sampleTime
    onSampleTimeChanged: {
        if (!clock.running)
            now = sampleTime;
    }

    FrameAnimation {
        id: clock
        running: root.shown && root.controller.enabled && root.controller.synced && root.controller.playing && root.needsClock
        onTriggered: {
            root.now = root.controller.currentTime();
            root.controller.arrive();
        }
        onRunningChanged: root.now = root.controller.currentTime()
    }

    LyricsMeasure {
        id: leadMeasure
        font.pixelSize: root.leadFontSize
        font.weight: Theme.fontWeightBold
    }

    LyricsMeasure {
        id: backgroundMeasure
        font.pixelSize: Math.round(root.leadFontSize * Theme.fontSizeLarge / Theme.fontSizeXLarge)
        font.weight: Theme.fontWeightMedium
    }

    Repeater {
        // keeps the rows that stay, so they move instead of being built again
        model: ScriptModel {
            values: root.rows
        }

        Item {
            id: row

            required property int modelData
            readonly property var item: root.items[modelData] ?? {
                "kind": "plain",
                "text": ""
            }
            readonly property var place: root.places[modelData] ?? null
            // 0.5 and -0.5 are roles too
            readonly property real role: place?.role ?? 0
            readonly property bool together: root.together(item)
            // -1 or 1 with every part at that singer's side, else 0
            readonly property int side: Karaoke.laneOf(item)
            // the current one, and any other line voices are still or already singing
            readonly property bool lit: role === 0 || Karaoke.isSung(root.items, modelData, root.sampleTime)
            readonly property bool past: role < 0 && !lit
            // the time a line takes to move, paced to the song by the controller
            readonly property int moveDuration: Math.round((root.items[root.centreItem]?.move ?? PlayerMetrics.lyricsMoveMin) * 1000)

            objectName: role === 0 ? "karaokeCurrent" : role === 1 ? "karaokeNext" : role === 2 ? "karaokeAfter" : "karaokeLine"
            width: root.width
            height: line.height + (together ? root.markSpace : 0)
            y: place?.y ?? 0
            scale: place?.scale ?? 1
            opacity: place?.shown ? 1 : 0
            visible: opacity > 0
            transformOrigin: side === 0 ? Item.Top : (side < 0) !== I18n.isRtl ? Item.TopLeft : Item.TopRight

            Behavior on y {
                enabled: root.moves
                NumberAnimation {
                    duration: row.moveDuration
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: PlayerMetrics.lyricsTrackCurve
                }
            }

            Behavior on scale {
                enabled: root.moves
                NumberAnimation {
                    duration: row.moveDuration
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: PlayerMetrics.lyricsTrackCurve
                }
            }

            Behavior on opacity {
                enabled: root.moves
                NumberAnimation {
                    duration: Theme.expressiveDurations.expressiveEffects
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
                }
            }

            LyricsLine {
                id: line
                width: parent.width
                wrapWidth: root.wrapWidth(row.item)
                index: row.modelData
                item: row.item
                controller: root.controller
                accents: row.past ? root.colors.past : root.colors.sung
                togetherColor: row.past ? root.colors.pastTogether : root.duet ? root.colors.together : root.colors.sung[0]
                unsungColor: row.lit ? root.colors.ready : row.past ? root.colors.gone : root.colors.waiting
                dimColor: root.colors.track
                sweepLead: PlayerMetrics.karaokeSweepLead
                markerWidth: PlayerMetrics.karaokeMarkerWidth
                mirrored: I18n.isRtl
                interactive: false
                // the next line too: without word timing its fade begins before it starts
                clock: row.lit || row.role === 1 ? root.now : row.role < 0 ? Infinity : -1
                promoted: row.lit
                following: false
                playing: root.shown && root.controller.playing
                animationsEnabled: Theme.animationsEnabled
                leadFontSize: root.leadFontSize
                leadMetrics: leadMeasure
                backgroundMetrics: backgroundMeasure
                breakSize: root.breakSize
            }

            // both voices' colors under a line they sing together
            Row {
                objectName: "karaokeMark"
                anchors.horizontalCenter: parent.horizontalCenter
                anchors.bottom: parent.bottom
                visible: row.together

                Repeater {
                    model: 2

                    Rectangle {
                        required property int index
                        width: PlayerMetrics.karaokeMarkWidth / 2
                        height: Theme.spacingXS
                        topLeftRadius: (index === 0) !== I18n.isRtl ? Theme.fullRadius(width, height) : 0
                        bottomLeftRadius: topLeftRadius
                        topRightRadius: (index === 1) !== I18n.isRtl ? Theme.fullRadius(width, height) : 0
                        bottomRightRadius: topRightRadius
                        color: root.colors.sung[index]
                    }
                }
            }
        }
    }
}
