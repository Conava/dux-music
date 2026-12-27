pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Window
import Quickshell
import "Suggestions.js" as Suggestions

// Counts which suggestions were seen, opened, taken up, hidden or passed over, and sends that to the daemon in
// batches. Nothing is looked at while a view moves: each move restarts a timer, and only what still shows a second
// later counts, and only once someone has used the pointer or keys on the page.
Singleton {
    id: root

    // the daemon takes no more in one call
    readonly property int batchMax: 200
    // another layer covers the pages
    property bool covered: false
    // the bottom of the window that the floating player covers
    property real bottomInset: 0
    // the sections and views to look at, SeenArea objects
    property var _areas: []
    property var _shelves: ({})
    property var _log: Suggestions.newLog()
    // input since the page came into view: a window parked on another screen shows nothing to anyone
    property bool touched: false
    property var _from: null
    // batches the daemon hasn't answered yet, and who waits for the last of them
    property int _sending: 0
    property var _answered: []
    // closing the window mustn't wait on a daemon that doesn't answer
    readonly property int closeLimit: 250

    onCoveredChanged: poke()
    onBottomInsetChanged: poke()

    // something moved, appeared or changed
    function poke() {
        settle.restart();
    }

    function watch(area) {
        _areas.push(area);
        register(area.shelfId);
    }

    function unwatch(area) {
        const at = _areas.indexOf(area);
        if (at >= 0)
            _areas.splice(at, 1);
    }

    // only plays and opens from a shelf of suggestions count
    function register(shelfId) {
        if (shelfId !== "")
            _shelves[shelfId] = true;
    }

    function suggests(shelfId) {
        return _shelves[shelfId] === true;
    }

    // another page shows, or none: what was seen on the last one counts again next time
    function newVisit() {
        Suggestions.visit(_log);
        flush();
        touched = false;
        _from = null;
        poke();
    }

    // the shelves are about to show other things
    function renewed() {
        Suggestions.settle(_log);
        _later();
    }

    function input() {
        if (touched)
            return;
        touched = true;
        poke();
    }

    // the pointer at this window point: the scene moving under a still pointer reports it too
    function pointerAt(point) {
        if (Suggestions.moved(_from, point))
            input();
        else if (_from === null)
            _from = Qt.point(point.x, point.y);
    }

    // what: "opened" or "played"; rejected() for a hidden track
    function act(what, shelfId, kind, item) {
        const entry = _shelves[shelfId] ? Suggestions.itemEntry(shelfId, kind, item) : null;
        if (!entry)
            return;
        const place = _placeOf(shelfId, item);
        Suggestions.acted(_log, entry, what, place.position, place.row);
        _later();
    }

    // the tracks of a row that a click on one of them put into the queue
    function queued(shelfId, tracks) {
        if (_shelves[shelfId])
            Suggestions.queued(_log, tracks.map(t => Suggestions.itemEntry(shelfId, "track", t)));
    }

    // the user hid a track: counted on the shelf it was hidden from and on those that showed it
    function rejected(track, shelfId) {
        for (const entry of Suggestions.shelvesOf(_log, track.library, track.id))
            Suggestions.acted(_log, entry, "rejected");
        act("rejected", shelfId, "track", track);
        _later();
    }

    // where the item stands on the shelf now, for one not counted as shown yet
    function _placeOf(shelfId, item) {
        for (const area of _areas) {
            const position = area.shelfId === shelfId && area.shown ? Suggestions.positionOf(area.entries, item) : -1;
            if (position >= 0)
                return {
                    "position": position,
                    "row": _rowOf(area)
                };
        }
        return {
            "position": -1,
            "row": 0
        };
    }

    function _rowOf(area) {
        return area.single ? 0 : Suggestions.rowOf(area.area);
    }

    function flush() {
        sendLater.stop();
        while (Suggestions.pending(_log) > 0) {
            _sending++;
            // a lost batch only misses some counts
            DaemonBridge.call("history.suggested", {
                "items": Suggestions.take(_log, batchMax)
            }, () => {
                if (--root._sending === 0)
                    root._done();
            });
        }
    }

    // Ends the visit before the window goes: done() once the daemon has it, or after closeLimit. The daemon drops
    // what a connection that closed was still asking for.
    function finish(done) {
        newVisit();
        _answered.push(done);
        if (_sending === 0)
            _done();
        else
            closeFallback.start();
    }

    function _done() {
        closeFallback.stop();
        const waiting = _answered;
        _answered = [];
        for (const done of waiting)
            done();
    }

    function _later() {
        if (Suggestions.pending(_log) > 0 && !sendLater.running)
            sendLater.start();
    }

    function _look() {
        if (covered || !touched)
            return;
        for (const area of _areas) {
            if (area.shelfId !== "" && area.shown)
                _walk(area.area, area, _rowOf(area));
        }
        _later();
    }

    function _walk(item, area, line) {
        if (!item.visible || item.opacity === 0)
            return;
        const row = item.shelfRow !== undefined && item.track !== undefined;
        if (row || item.item !== undefined && typeof item.kind === "string") {
            _see(item, area, line, row ? "track" : item.kind, row ? item.track : item.item);
            return;
        }
        for (const child of item.children)
            _walk(child, area, line);
    }

    function _see(tile, area, line, kind, thing) {
        const window = tile.Window.window;
        if (!window || !window.visible || window.visibility === Window.Minimized)
            return;
        const rect = i => {
            const r = i.mapToItem(null, 0, 0, i.width, i.height);
            return {
                "x": r.x,
                "y": r.y,
                "w": r.width,
                "h": r.height
            };
        };
        const clips = [
            {
                "x": 0,
                "y": 0,
                "w": window.width,
                "h": window.height - bottomInset
            }
        ];
        for (let p = tile.parent; p; p = p.parent) {
            if (p.clip || p.contentX !== undefined)
                clips.push(rect(p));
        }
        if (!Suggestions.halfVisible(rect(tile), clips))
            return;
        const entry = Suggestions.itemEntry(area.shelfId, kind, thing);
        if (entry)
            Suggestions.shown(_log, entry, Suggestions.positionOf(area.entries, thing), line);
    }

    Timer {
        id: settle
        interval: 1000
        onTriggered: root._look()
    }

    Timer {
        id: closeFallback
        interval: root.closeLimit
        onTriggered: root._done()
    }

    Timer {
        id: sendLater
        interval: 30000
        onTriggered: root.flush()
    }

    // deleting the listening data drops what hasn't been sent too
    Component.onCompleted: DaemonBridge.subscribeTopic("history", e => {
        if (e.type === "cleared")
            root._log = Suggestions.newLog();
    })
}
