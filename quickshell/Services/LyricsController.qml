pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import "../Common/LyricsModel.js" as LyricsModel

// Turns the daemon's lyrics result into timed line groups, timed by PlayerService's position clock.
// Line preparation follows the shell's LyricsController so both views time and group lines alike.
QtObject {
    id: root

    property bool enabled: true
    readonly property var result: PlayerService.lyrics
    readonly property string serviceState: PlayerService.lyricsState
    readonly property bool playing: PlayerService.positionRunning
    readonly property real duration: PlayerService.duration
    readonly property string trackKey: PlayerService.currentKey
    readonly property real rate: PlayerService.positionRate
    readonly property bool canSeekLines: synced && duration > 0

    property var lines: []
    property var plainLines: []
    // the reading in Latin letters of each plain line, empty while that is off
    property var plainLatin: []
    property bool synced: false
    property int activeIndex: -1
    // moves to the next line a little before it starts, so the line is centred when it is sung
    property int followIndex: -1
    // the share of a line's move that runs before the line starts
    property real leadIn: PlayerMetrics.lyricsLineLeadIn
    onLeadInChanged: resync()
    // set while a seek, a clock correction or a return from hidden moves the clock, so views can tell a jump from playback
    property bool jumping: false
    // the jump is a seek or other lyrics arrive, which may take a view back up
    property bool seeking: false
    property real sampleTime: 0
    // the position at which something changes next
    property real _due: Infinity
    property var cueTimes: []
    readonly property string state: serviceState === "ready" && !synced && plainLines.length === 0 ? "none" : serviceState
    readonly property bool pending: serviceState === "loading"
    readonly property string shownResult: result ? JSON.stringify([trackKey, result.source ?? ""]) : ""

    // the daemon looks lyrics up only while a view holds them; held only changes on a real transition, so a
    // view created hidden never gives back a hold it didn't take
    property bool held: false

    readonly property bool latinShown: UiConfig.lyricsLatin
    // the rows are about to change height, so a view can note where it is
    signal latinSwitching
    onLatinShownChanged: {
        if (result?.latin?.length > 0)
            latinSwitching();
        load();
    }
    onResultChanged: load()
    onPlayingChanged: resync()
    onRateChanged: resync()
    onEnabledChanged: {
        hold(enabled);
        // the clock ran on meanwhile, so views are as far behind as after a seek
        if (enabled)
            jump();
        else
            stop();
    }
    Component.onCompleted: {
        hold(enabled);
        load();
    }
    Component.onDestruction: hold(false)

    function hold(on) {
        if (held === on)
            return;
        held = on;
        PlayerService.watchLyrics(on);
    }

    property Connections seekWatch: Connections {
        target: PlayerService
        function onSeeked() {
            root.seeking = true;
            root.jump();
            root.seeking = false;
        }
        // the line was scheduled from a clock sample a later report corrected (a track still starting or
        // loading when the lyrics arrived); without this the line stays late until the next cue
        function onClockCorrected() {
            root.jump();
        }
    }

    // what the lines were made from; the daemon sends the same lyrics again on play, pause and seek, and the views build
    // all their rows anew for a new array
    property string _loaded: ""

    function load() {
        const r = result;
        const latin = latinShown && Array.isArray(r?.latin) ? r.latin : [];
        const content = r ? JSON.stringify([trackKey, duration, r.synced, r.voices, r.plain, latin]) : "";
        if (content === _loaded && content !== "") {
            resync();
            return;
        }
        _loaded = content;
        // the lines change before the row and the time that belong to them
        seeking = true;
        stop();
        lines = r && Array.isArray(r.synced) ? prepareLines(r.synced, r.voices ?? {}, latin) : [];
        synced = lines.length > 0;
        // the daemon's readings go by the synced lines, or without any by the plain ones
        plainLatin = Array.isArray(r?.synced) && r.synced.length > 0 ? [] : latin;
        plainLines = r && typeof r.plain === "string" && r.plain.trim() !== "" ? r.plain.trim().split("\n") : [];
        activeIndex = -1;
        followIndex = -1;
        resync();
        seeking = false;
    }

    function prepareLines(source, voices, latin) {
        const read = source.map((line, i) => Object.assign({}, line, {
                "latin": typeof latin[i] === "string" ? latin[i] : ""
            }));
        const parts = read.filter(line => Number.isFinite(line.t) && line.t >= 0 && typeof line.x === "string").map(line => ({
                    latin: line.latin,
                    t: line.t,
                    e: Number.isFinite(line.e) && line.e > line.t ? line.e : 0,
                    x: line.x,
                    w: wordsFor(line),
                    voice: typeof line.voice === "string" ? line.voice : "",
                    background: line.background === true,
                    group: Number.isInteger(line.group) && line.group > 0 ? line.group : 0
                })).sort((a, b) => a.t - b.t);
        const singers = [...new Set(parts.filter(part => part.voice && !part.background && voices[part.voice]?.type !== "group").map(part => part.voice))];
        const nextStarts = new Map();
        const events = new Set();
        for (let i = parts.length - 1; i >= 0; i--) {
            const part = parts[i];
            const lane = part.voice + "\u0000" + part.background;
            const following = nextStarts.get(lane);
            const upcoming = following?.t === part.t ? following.next : following;
            const next = upcoming?.t ?? Infinity;
            const cues = part.w.slice().sort((a, b) => a.t - b.t);
            const last = cues[cues.length - 1];
            // an end the source didn't give is only the next start of the same voice or the track's end
            part.open = false;
            if (part.e <= part.t) {
                part.open = !(last?.e > last?.t);
                const trackEnd = duration > part.t ? duration : Infinity;
                part.e = last?.e > last?.t ? Math.max(...cues.map(word => word.e)) : next > part.t ? Math.min(next, trackEnd) : trackEnd;
            }
            if (last && part.e <= last.t) {
                part.open = true;
                part.e = next > last.t ? next : Infinity;
            }
            // a line can run on into the next one of its voice, but an end past the line after that is a wrong one
            part.e = Math.min(part.e, part.open ? next : upcoming?.next?.t ?? Infinity);
            nextStarts.set(lane, {
                t: part.t,
                next: upcoming
            });
            const voice = voices[part.voice];
            const singerIndex = singers.indexOf(part.voice);
            part.voiceIndex = Math.max(0, singerIndex);
            part.chorus = singers.length > 1 && singerIndex < 0 && voice?.type === "group";
            part.side = singers.length > 1 && singerIndex >= 0 ? (singerIndex % 2 === 0 ? -1 : 1) : 0;
            part.voiceName = typeof voice?.name === "string" ? voice.name : "";
            events.add(part.t);
            if (cues.length === 0)
                events.add(LyricsModel.fadeCue(part.t, Theme.expressiveDurations.expressiveFastEffects / 1000));
            if (Number.isFinite(part.e))
                events.add(part.e);
            for (const word of cues)
                events.add(word.t);
            if (cues.length > 0) {
                events.add(LyricsModel.sweepStart(part, PlayerMetrics.lyricsSweepWindow));
                if (Number.isFinite(part.e))
                    events.add(LyricsModel.sweepEnd(part, PlayerMetrics.lyricsSweepWindow));
            }
        }
        const groups = new Map();
        for (const part of parts) {
            const groupKey = part.group ? "group:" + part.group : "time:" + part.t;
            let group = groups.get(groupKey);
            if (!group) {
                group = {
                    t: part.t,
                    e: part.e,
                    parts: [],
                    x: ""
                };
                groups.set(groupKey, group);
            }
            group.t = Math.min(group.t, part.t);
            group.e = Math.max(group.e, part.e);
            group.parts.push(part);
        }
        const prepared = [...groups.values()].sort((a, b) => a.t - b.t);
        for (let i = 0; i < prepared.length; i++) {
            const group = prepared[i];
            group.parts.sort((a, b) => Number(a.background) - Number(b.background) || a.t - b.t);
            group.x = group.parts.map(part => part.x).join("\n");
            // the view paces itself to the song instead of a global animation speed
            const since = i > 0 ? group.t - prepared[i - 1].t : Infinity;
            group.move = Math.min(PlayerMetrics.lyricsMoveMax, Math.max(PlayerMetrics.lyricsMoveMin, since * PlayerMetrics.lyricsMoveShare));
        }
        cueTimes = [...events].sort((a, b) => a - b).map(t => ({
                    t
                }));
        return prepared;
    }

    function wordsFor(line) {
        if (!Array.isArray(line.w) || !line.w.every(word => Number.isFinite(word.t) && word.t >= line.t && typeof word.x === "string"))
            return [];
        if (line.w.map(word => word.x).join("") !== line.x)
            return [];
        return line.w.map(word => ({
                    t: word.t,
                    e: Number.isFinite(word.e) && word.e > word.t ? word.e : word.t,
                    x: word.x
                }));
    }

    function seekToTime(time) {
        if (!canSeekLines || !Number.isFinite(time))
            return;
        PlayerService.seek(time);
    }

    function seekToLine(index) {
        seekToTime(lines[index]?.t);
    }

    function currentTime() {
        return PlayerService.exactPosition();
    }

    function jump() {
        jumping = true;
        resync();
        jumping = false;
    }

    function stop() {
        tick.stop();
        nearing.stop();
        _due = Infinity;
    }

    function resync() {
        stop();
        if (!enabled || !synced)
            return;
        const at = currentTime();
        sampleTime = at;
        const nextIndex = indexFor(at, lines);
        activeIndex = nextIndex;
        const upcoming = lines[nextIndex + 1];
        const leadIn = upcoming ? upcoming.t - upcoming.move * root.leadIn : Infinity;
        followIndex = at >= leadIn ? nextIndex + 1 : nextIndex;
        const next = Math.min(cueTimes[indexFor(at, cueTimes) + 1]?.t ?? Infinity, leadIn > at ? leadIn : Infinity);
        _due = playing && rate > 0 ? next : Infinity;
        schedule();
    }

    // A timer or an animation started while others run fires about 0.2 s late, more on a busy machine, which shows as a line
    // that lights after it is sung. So a wait is split, each part measured against the position again, and its last stretch is watched frame by
    // frame. A view whose own clock runs calls arrive() from it, which needs no start.
    function schedule() {
        tick.stop();
        const wait = (_due - currentTime()) * 1000 / rate;
        nearing.running = wait <= PlayerMetrics.lyricsWaitNear;
        if (nearing.running || !Number.isFinite(wait))
            return;
        tick.interval = Math.min(2147483647, wait / 3);
        tick.start();
    }

    function arrive() {
        if (currentTime() >= _due)
            resync();
        else if (!nearing.running && !tick.running)
            schedule();
    }

    function indexFor(at, timeline) {
        let low = 0;
        let high = timeline.length - 1;
        let found = -1;
        while (low <= high) {
            const mid = (low + high) >> 1;
            if (timeline[mid].t <= at) {
                found = mid;
                low = mid + 1;
                continue;
            }
            high = mid - 1;
        }
        return found;
    }

    property Timer tick: Timer {
        onTriggered: root.arrive()
    }

    property FrameAnimation nearing: FrameAnimation {
        onTriggered: root.arrive()
    }
}
