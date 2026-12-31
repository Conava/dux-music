pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "../Common/LyricsModel.js" as LyricsModel
import "Catalog.js" as Catalog
import "PickGate.js" as PickGate
import "PositionClock.js" as PositionClock

// Playback: transport, queue, what plays from where, lyrics and the sleep timer. The catalog, playlists,
// outputs, settings and history live in their own services; the forwards at the end keep the older views
// working until they use those directly.
Singleton {
    id: root

    readonly property var log: Log.scoped("PlayerService")
    // why a control for a feature the core doesn't have yet is disabled
    readonly property string unavailableText: I18n.tr("Not available yet", "reason shown on controls for features still missing in the daemon")

    // tracks plus a qid that stays the same while the entry moves
    property var queue: []
    // what the queue came from, and whether play next, reordering or removing changed it since
    property var playContext: ({
            "type": "tracks"
        })
    property bool queueEdited: false
    property int queueIndex: -1
    // counts what was picked to play, so a Play still waiting for its list can give way
    property int picks: 0
    // the player's own track wins: player and queue events can arrive in either order
    readonly property var current: CatalogService.track(_placeholder ?? _statusTrack ?? queue[queueIndex] ?? null)
    readonly property string currentKey: current && _placeholder === null ? Catalog.key(current) : ""
    // seconds left in the queue from the current track's start; subtract position for what's left
    readonly property real queueLeft: _queueSums[Math.max(0, queueIndex)] ?? 0
    property bool playing: false
    // the daemon has said what plays, if anything
    property bool statusKnown: false
    // a track is loaded, playing or paused: a stopped player keeps its current track and takes seeks, which play then starts from
    readonly property bool active: _state !== "stopped"
    // a stream URL is still being looked up; the position stands until it plays
    property bool loading: false
    // the running position, refreshed a few times a second while a view holds watchPosition; a view that
    // animates the position reads livePosition() per frame instead
    property real position: 0
    // the position moves: playing, and the daemon has reported the track running
    readonly property bool positionRunning: _clock.running
    readonly property real positionRate: _clock.rate
    property real duration: 0
    property real volume: 0.7
    // false while the current track is a stream the server converts as it plays
    property bool seekable: true
    // the speed that plays: the built-in player only plays at 1×
    readonly property real effectiveSpeed: SettingsService.canChangeSpeed ? (SettingsService.settings.speed ?? 1) : 1
    property bool muted: false
    property bool shuffle: false
    // "off" | "all" | "one"
    property string repeat: "off"
    // the queue is filled when it runs out, by the setting or its own choice
    property bool continuing: false
    // the queue played out to its end and nothing plays; the queue keeps its origin
    property bool ended: false
    // no queue was ever loaded, so an empty queue is a new install's and not an emptied one
    property bool fresh: false
    // nothing was ever played on this device (the history is empty and has been read)
    readonly property bool neverPlayed: StatsService.recentLoaded && StatsService.recentTracks.length === 0

    // "idle" | "loading" | "ready" | "none" | "instrumental" | "error"
    readonly property string lyricsState: _lyricsKey === "" || _lyricsKey === currentKey || _lyricsState === "idle" ? _lyricsState : "loading"
    // why the current track shows no lyrics; "" with lyrics, and while they load
    readonly property string lyricsMessage: _lyricsMessage(lyricsState)
    // dux-go lyrics Result JSON for the current track, or null
    readonly property var lyrics: _lyricsKey === "" || _lyricsKey === currentKey ? _lyrics : null
    // some line has both a time and words
    readonly property bool lyricsSynced: lyricsState === "ready" && Array.isArray(lyrics?.synced) && lyrics.synced.some(line => Number.isFinite(line.t) && typeof line.x === "string" && !LyricsModel.isBlank(line.x))
    // the user picked these lyrics for this track
    readonly property bool lyricsChosen: _lyricsChosen && lyrics !== null
    // the user's timing nudge for this track in seconds, later when positive; lyrics already has it
    readonly property real lyricsOffset: lyrics !== null ? _lyricsOffset : 0

    // "off" | "minutes" | "endOfTrack" | "afterEntry"
    property string sleepMode: "off"
    property real sleepAt: 0
    // the queue entry (qid) playback stops after, in mode "afterEntry"
    property real sleepEntry: 0
    property real sleepRemaining: 0

    signal seeked(real position)
    // a position report moved the clock by more than drift; timed views (lyrics) schedule again
    signal clockCorrected
    // a result worth a snackbar: a command failed, or part of a selection was skipped
    signal notice(string text)

    // Playback

    function _command(method, params) {
        DaemonBridge.request(method, params, null, null, (error, reply) => {
            if (error !== "end of queue" && error !== "nothing is playing")
                notice(_namedFailure(reply.code) ? Phrases.reason(reply.code, error) : I18n.tr("Couldn't change playback", "snackbar when play, pause, skip or seek fails"));
        });
    }

    // Playback, queue and sleep commands show their result at once. `want` (state, index, sleep) names what
    // the shown state expects; the gate (PickGate.js) holds back the events older than the commands and says what
    // to read again once the last one is answered. track: the key of the entry a command moves to, "" if unknown.
    function _expect(want, method, params, failText, track) {
        const id = PickGate.command(_gate, want, track);
        DaemonBridge.request(method, params, null, () => root._finish(id, false), (error, reply) => {
            if (error !== "end of queue" && error !== "nothing is playing")
                root.notice(root._namedFailure(reply.code) ? Phrases.reason(reply.code, error) : failText);
            root._finish(id, true);
        });
    }

    // A command or pick answered: what the gate says is stale is read again.
    function _finish(id, failed) {
        const out = PickGate.end(_gate, id, failed);
        if (out === null)
            return;
        // a start that never saw the daemon load its track shows what it plays now, once that is read
        const shown = _placeholder;
        const unsure = shown !== null;
        if (out.status || unsure)
            _refreshStatus(shown);
        if (out.queue || unsure)
            _refreshQueue();
    }

    function _sleepModeOf(sleep) {
        const mode = sleep?.mode;
        return mode === "timer" ? "minutes" : mode === "endOfTrack" || mode === "afterEntry" ? mode : "off";
    }

    function _showState(state) {
        _state = state;
        playing = state === "playing";
    }

    // Shows the entry at `index` as the current track, from its start.
    function _showEntry(index) {
        queueIndex = index;
        _statusTrack = queue[index];
        duration = queue[index].duration ?? duration;
        _syncClock({
            "position": 0
        }, true);
    }

    readonly property var _namedFailures: ["ageRestricted", "needsYtDlp", "botCheck", "tooManyRequests", "trackUnavailable", "noConnection", "timedOut", "fileMissing", "libraryEmpty"]
    function _namedFailure(code) {
        return _namedFailures.indexOf(code) >= 0;
    }

    // the toast for a refused play; a track that can't play for a known reason says why
    function startFailText(result) {
        if (_namedFailure(result.code))
            return Phrases.reason(result.code, result.error);
        return I18n.tr("Couldn't start playback", "toast when the daemon refuses to play");
    }

    // Starting something (an album, a playlist, a track, a shuffle) shows it at once: its context, its track when
    // known (else the item itself, with no heart or menu), loading, position 0. Events older than the start wait
    // (PickGate.js), a second start replaces the first and the first's answer changes nothing.
    // spec: context {type, id?, name?}, track (null when the daemon picks it), item (what to show until the
    // track is known), list and at (the tracks it plays), method, params, play (false: left paused), done (runs
    // once answered, with or without a result)
    function _start(spec) {
        const id = _beginPick(spec.context, spec.track ?? null, spec.list ?? null, spec.at ?? 0, spec.item ?? null, spec.play !== false);
        if (id === 0) {
            spec.done?.();
            return;
        }
        _sendPick(id, spec.method, spec.params, spec.done);
    }

    // Returns the pick's id, 0 when the daemon isn't there to start it.
    function _beginPick(context, track, list, at, item, play) {
        if (!DaemonBridge.connected) {
            notice(startFailText({}));
            return 0;
        }
        const id = PickGate.pick(_gate, {
            "type": context.type,
            "id": context.id ?? ""
        }, track ? Catalog.key(track) : "");
        picks++;
        playContext = context;
        queueEdited = false;
        ended = false;
        loading = true;
        _showState(play ? "playing" : "paused");
        _syncClock({
            "position": 0
        }, true);
        if (track === null) {
            _placeholder = _placeholderOf(item, context);
            duration = 0;
            _setQueue([]);
            queueIndex = -1;
            return id;
        }
        _placeholder = null;
        // a picked row can carry its list's date, which the queue must not
        track = Catalog.libraryDated(track);
        _statusTrack = track;
        duration = track.duration ?? 0;
        const around = list ? _windowAround(list, at) : null;
        const entries = around ? around.items.map(t => CatalogService.track(t)) : [];
        const shown = entries.length > 0 && entries.every(t => t !== null) ? entries : [track];
        _setQueue(shown.map(t => Object.assign({}, t, {
                "qid": -(++_placeholderQid),
                "byHand": false,
                "auto": false
            })));
        queueIndex = shown.length === 1 ? 0 : around.index;
        return id;
    }

    // the track a start with no known track shows: the picked item, which has no id, so nothing acts on it
    function _placeholderOf(item, context) {
        return Object.assign(Catalog.track({
            "library": item?.library ?? "",
            "id": "",
            "title": item?.title ?? item?.name ?? UiConfig.contextLabel(context),
            "artist": item?.artist ?? "",
            "album": item?.title ?? "",
            "coverId": item?.coverId ?? ""
        }), {
            "pending": true
        });
    }

    function _sendPick(id, method, params, done) {
        PickGate.sent(_gate, id);
        DaemonBridge.request(method, params, r => PickGate.isCurrent(root._gate, id) ? root.startFailText(r) : "", () => {
            done?.();
            root._endPick(id, false);
        }, () => {
            done?.();
            root._endPick(id, true);
        });
    }

    // A pick answered, or one that never reached the daemon (its tracks couldn't be loaded). The one a newer
    // start replaced changes nothing; the current one failing goes back to what is true.
    function _endPick(id, failed) {
        _finish(id, failed);
    }

    function play() {
        if (_state === "stopped") {
            DaemonBridge.request("player.resume", null, root.startFailText);
            return;
        }
        _showState("playing");
        _expect({
            "state": "playing"
        }, "player.toggle", null, I18n.tr("Couldn't start playback", "toast when the daemon refuses to play"));
    }

    function pause() {
        if (_state !== "stopped")
            _showState("paused");
        _expect(_state === "stopped" ? {} : {
            "state": "paused"
        }, "player.pause", null, I18n.tr("Couldn't change playback", "snackbar when play, pause, skip or seek fails"));
    }

    // the queue another device left on a server, {library, track, ...}
    property var remoteQueue: null

    function refreshRemoteQueue() {
        DaemonBridge.call("queue.remote", null, reply => {
            if (!reply.error)
                root.remoteQueue = reply.offer ?? null;
        }, undefined, true);
    }

    function takeRemoteQueue(library) {
        remoteQueue = null;
        DaemonBridge.request("queue.takeRemote", {
            "library": library
        }, I18n.tr("Couldn't load the queue", "toast when taking over another device's play queue fails"), () => {});
    }

    function toggle() {
        if (playing)
            return pause();
        play();
    }

    function next() {
        const to = queueIndex + 1;
        const want = {};
        let track;
        // shuffle picks the next entry in the daemon, so only the play order can be shown ahead
        if (active && !shuffle && queueIndex >= 0 && to < queue.length) {
            _showEntry(to);
            want.index = to;
            track = Catalog.key(queue[to]);
        } else if (PickGate.picking(_gate)) {
            track = "";
        }
        _expect(want, "player.next", null, I18n.tr("Couldn't change playback", "snackbar when play, pause, skip or seek fails"), track);
    }

    // matches the daemon: past 3 s the track restarts instead
    readonly property real previousThreshold: 3
    function previous() {
        const to = queueIndex - 1;
        const want = {};
        let track;
        if (active && !shuffle && queueIndex >= 0 && to >= 0 && livePosition() <= previousThreshold) {
            _showEntry(to);
            want.index = to;
            track = Catalog.key(queue[to]);
        } else if (PickGate.picking(_gate)) {
            track = "";
        }
        _expect(want, "player.previous", null, I18n.tr("Couldn't change playback", "snackbar when play, pause, skip or seek fails"), track);
    }

    function seek(seconds) {
        _syncClock({
            "position": Math.max(0, Math.min(duration, seconds))
        }, true);
        seeked(position);
        _command("player.seek", {
            "position": position
        });
    }

    // A slider sends one step per round trip; the latest waits and the daemon's events don't pull it back.
    function setVolume(value) {
        volume = Math.max(0, Math.min(SettingsService.volumeMax, value));
        if (muted && volume > 0)
            setMuted(false);
        _sendVolume();
    }

    function setMuted(value) {
        muted = value;
        DaemonBridge.request("player.mute", {
            "muted": value
        }, I18n.tr("Couldn't change the volume", "toast when the volume or mute command fails"), null, () => root._refreshStatus());
    }

    function setShuffle(on) {
        shuffle = _shuffleOn(on);
        DaemonBridge.request("player.shuffle", {
            "on": shuffle
        }, I18n.tr("Couldn't change shuffle", "toast when the shuffle command fails"), null, () => root._refreshStatus());
    }

    function toggleShuffle() {
        setShuffle(!shuffle);
    }

    function setKeepPlaying(on) {
        DaemonBridge.request("queue.keepPlaying", {
            "on": on
        }, I18n.tr("Couldn't change Keep playing", "toast when the keep playing switch fails"), null, () => root._refreshStatus());
    }

    function setRepeat(mode) {
        repeat = mode;
        DaemonBridge.request("player.repeat", {
            "mode": mode
        }, I18n.tr("Couldn't change repeat", "toast when the repeat command fails"), null, () => root._refreshStatus());
    }

    function cycleRepeat() {
        setRepeat(repeat === "off" ? "all" : repeat === "all" ? "one" : "off");
    }

    // Queue

    // Plays `list` (tracks or refs) from the row `index` the user chose; without one from the top, which the daemon
    // starts past a blocked track. context: what it was started from, {type, id?} with type
    // album | playlist | favorites | library | genre | view | artist | tracks | history | search; it labels
    // "Continue listening". A whole album or playlist goes by id; any other list goes whole as refs, and the
    // daemon starts once the entry and the next few resolve.
    function playTracks(list, index, context) {
        if (list.length === 0)
            return;
        const ctx = context ?? {
            "type": "tracks"
        };
        const chosen = index !== undefined;
        const at = chosen ? Math.max(0, Math.min(index, list.length - 1)) : Math.max(0, list.findIndex(t => !BlockService.songBlocked(t)));
        const row = chosen ? at : undefined;
        if (ctx.type === "album" && list.length === (CatalogService.album(ctx.id)?.trackCount ?? -1)) {
            playAlbum(ctx.id, false, row, CatalogService.track(list[at]), ctx.shelf);
            return;
        }
        const p = ctx.type === "playlist" ? PlaylistService.playlist(ctx.id) : null;
        // only the playlist in its own order (a sorted or searched view plays as shown)
        if (p?.loaded && list.length === p.items.length && list.every((t, i) => t.position === undefined || t.position === i)) {
            if (p.kind === "local")
                _playLocalPlaylist(p, row, false, CatalogService.track(list[at]), ctx.shelf);
            else
                _playServerPlaylist(p, row, CatalogService.track(list[at]), ctx.shelf);
            return;
        }
        const w = _refsAround(list, at);
        _start({
            "context": ctx,
            "track": CatalogService.track(list[at]),
            "list": list,
            "at": at,
            "method": "player.play",
            "params": {
                "tracks": w.refs,
                "index": chosen ? w.index : undefined,
                "origin": _originOf(ctx)
            }
        });
    }

    // the list as refs; past the daemon's bound per request, the part around the entry
    function _refsAround(list, at) {
        const w = _windowAround(list, at);
        return {
            "refs": Catalog.refsOf(w.items),
            "index": w.index
        };
    }

    function _windowAround(list, at) {
        const max = PlayerMetrics.queueRefsMax;
        const start = Math.max(0, Math.min(at - Math.floor(max / 2), list.length - max));
        return {
            "items": list.slice(start, start + max),
            "index": at - start
        };
    }

    function _playServerPlaylist(p, index, track, shelf) {
        const context = {
            "type": "playlist",
            "id": p.id,
            "shelf": shelf
        };
        _start({
            "context": context,
            "track": track ?? null,
            "item": p,
            "method": "player.play",
            "params": {
                "playlist": p.id,
                "index": index,
                "origin": _originOf(context)
            }
        });
    }

    // Shuffles what a view shows. Unfiltered favorites, libraries, all tracks and playlists shuffle in the
    // daemon, over everything they hold; anything else shuffles a sample of the list here.
    // queueOnly (true, or "stage" to load nothing) and done apply only to a shuffle the daemon does (tracks, library, favorites, playlist): queueOnly
    // fills the queue and leaves it paused, done runs once the daemon has answered, with or without a result.
    // The other branches ignore both.
    function shuffleTracks(list, context, filtered, queueOnly, done) {
        const ctx = context ?? {
            "type": "tracks"
        };
        const from = filtered ? "" : _shuffleSource(ctx);
        if (from === "album") {
            playAlbum(ctx.id, true, 0, null, ctx.shelf);
            return;
        }
        if (from === "localPlaylist") {
            _playLocalPlaylist(PlaylistService.playlist(ctx.id), 0, true, null, ctx.shelf);
            return;
        }
        if (from !== "") {
            const params = {
                "from": from
            };
            if (from === "library")
                params.name = ctx.id;
            else if (from === "playlist")
                params.name = PlaylistService.playlist(ctx.id).rawId;
            // "stage" fills the queue and loads nothing, so no stream is looked up before Play
            if (queueOnly === "stage")
                params.stage = true;
            else if (queueOnly === true)
                params.play = false;
            if (ctx.albums === true)
                params.albums = true;
            shelfParams(params, ctx);
            // nobody started a staged queue, so it shows once the daemon has it
            if (queueOnly === "stage") {
                DaemonBridge.request("player.shuffleFrom", params, root.startFailText, done, done);
                return;
            }
            _start({
                "context": ctx,
                "item": ctx.type === "playlist" ? PlaylistService.playlist(ctx.id) : null,
                "play": queueOnly !== true,
                "method": "player.shuffleFrom",
                "params": params,
                "done": done
            });
            return;
        }
        if (list.length === 0)
            return;
        // in list order, so turning shuffle off restores it; a longer list only has room for a sample, whole
        // albums drawn at random for an album list
        const tooLong = list.length > PlayerMetrics.queueRefsMax;
        const tracks = !tooLong ? list : ctx.albums === true ? Catalog.albumSample(list, PlayerMetrics.queueRefsMax) : Catalog.shuffled(list).slice(0, PlayerMetrics.queueRefsMax);
        _start({
            "context": ctx,
            "method": "player.play",
            "params": {
                "tracks": Catalog.refsOf(tracks),
                "index": ctx.albums === true ? _randomAlbumStart(tracks) : Math.floor(Math.random() * tracks.length),
                "shuffle": true,
                "origin": _originOf(ctx)
            }
        });
    }

    // the index of the first track of a random album in a list that holds its albums one after another
    function _randomAlbumStart(tracks) {
        const starts = tracks.map((t, i) => i).filter(i => i === 0 || tracks[i].albumId !== tracks[i - 1].albumId || (tracks[i].albumId ?? "") === "");
        return starts[Math.floor(Math.random() * starts.length)];
    }

    // every track of an artist, album by album, as the daemon lists them
    function playArtist(artist, shuffleFirst, shelf) {
        const context = {
            "type": "artist",
            "id": artist.id,
            "name": artist.name,
            "shelf": shelf
        };
        _start({
            "context": context,
            "item": {
                "library": artist.library,
                "title": artist.name
            },
            "method": "player.play",
            "params": {
                "shuffle": shuffleFirst === true,
                "library": artist.library,
                "artist": artist.rawId,
                "origin": _originOf(context)
            }
        });
    }

    // album ids are "library:albumId", the ref form the daemon takes
    function playAlbum(albumId, shuffleFirst, index, track, shelf) {
        const context = {
            "type": "album",
            "id": albumId,
            "shelf": shelf
        };
        _start({
            "context": context,
            "track": shuffleFirst === true ? null : (track ?? null),
            "item": CatalogService.album(albumId),
            "method": "player.play",
            "params": shelfParams({
                "shuffle": shuffleFirst === true,
                "album": albumId,
                "index": index
            }, context)
        });
    }

    // Plays the radio of a track, the track first: it shows at once and a newer start replaces it while the radio loads.
    function playRadio(track, shelf) {
        const ctx = {
            "type": "radio",
            "id": track.id,
            "name": track.title,
            "shelf": shelf
        };
        const id = _beginPick(ctx, track, null, 0, null, true);
        if (id === 0)
            return;
        OnlineCatalogService.radio(track, tracks => {
            if (!PickGate.isCurrent(root._gate, id)) {
                root._endPick(id, false);
                return;
            }
            if (tracks.error || tracks.length === 0) {
                root.notice(I18n.tr("Couldn't start the radio", "toast when a song's radio can't be played"));
                root._endPick(id, true);
                return;
            }
            root._sendPick(id, "player.play", {
                "tracks": Catalog.refsOf(tracks),
                "index": 0,
                "origin": {
                    "kind": "radio",
                    "library": track.library,
                    "id": track.id,
                    "name": track.title,
                    "shelf": ctx.shelf ?? ""
                }
            });
        });
    }

    // plays a live album or playlist (one the catalog doesn't hold) with the tracks its library lists; startAt is the
    // row to start from; view (plain data, see PlaylistService.arrangeView) plays the whole list as that view shows it
    function playLive(kind, item, shuffleFirst, startAt, view, startId, shelf) {
        const ctx = {
            "type": kind,
            "id": item.id,
            "name": item.title ?? item.name ?? "",
            "shelf": shelf
        };
        // shown now; the tracks come from the library first
        const id = _beginPick(ctx, null, null, 0, item, true);
        if (id === 0)
            return;
        OnlineCatalogService.itemTracks(kind, item, tracks => root._startTracks(id, tracks, ctx, shuffleFirst, I18n.tr("Couldn't load the tracks", "toast when the tracks of an album or playlist can't be loaded"), startAt, view, startId), () => root._endPick(id, true));
    }

    // The tracks of a start that waited for them are in: a newer start meanwhile ends this one quietly.
    function _startTracks(id, tracks, ctx, shuffleFirst, emptyText, startAt, view, startId) {
        if (!PickGate.isCurrent(_gate, id)) {
            _endPick(id, false);
            return;
        }
        if (tracks.length === 0) {
            notice(emptyText);
            _endPick(id, true);
            return;
        }
        const plan = view ? PlaylistService.viewPlan(tracks, view) : {
            "tracks": tracks,
            "at": startAt === undefined ? undefined : Catalog.nearestWithId(tracks, startAt, startId)
        };
        if (shuffleFirst)
            shuffleTracks(plan.tracks, ctx, true);
        else
            playTracks(plan.tracks, view && view.position === undefined ? undefined : plan.at, ctx);
        // nothing newer started: playTracks refused it
        _endPick(id, PickGate.isCurrent(_gate, id));
    }

    // startAt: the row to start from, startId the track it should hold (the nearest one with that id if the list changed); view (plain data, see PlaylistService.arrangeView) plays the whole list as that view shows it
    // (each track carries its item position)
    function playPlaylist(id, shuffleFirst, startAt, view, startId, shelf) {
        const p = PlaylistService.playlist(id);
        if (!p)
            return;
        if (shuffleFirst && !view) {
            shuffleTracks([], {
                "type": "playlist",
                "id": id,
                "shelf": shelf
            });
            return;
        }
        if (p.kind === "local") {
            _playLocalPlaylist(p, startAt, false, null, shelf);
            return;
        }
        const ctx = {
            "type": "playlist",
            "id": id,
            "shelf": shelf
        };
        const pick = _beginPick(ctx, null, null, 0, p, true);
        if (pick === 0)
            return;
        PlaylistService.loadPlaylist(id, () => root._startTracks(pick, view ? PlaylistService.positionedTracks(id) : PlaylistService.playlistTracks(id), ctx, false, I18n.tr("This playlist is empty", "toast when playing a playlist with no tracks"), startAt === undefined ? undefined : PlaylistService.resolvedIndex(id, startAt), view, startId), () => root._endPick(pick, true));
    }

    // from: the context they were taken from a shelf with, see Catalog.queuedFrom
    function enqueue(refs, playNext, from) {
        if (refs.length === 0)
            return;
        const params = shelfParams({
            "tracks": Catalog.refsOf(refs),
            "next": playNext === true
        }, from);
        const failText = I18n.tr("Couldn't add to the queue", "toast when adding tracks to the play queue fails");
        const tracks = refs.map(r => CatalogService.track(r));
        if (queue.length === 0 || tracks.some(t => t === null)) {
            DaemonBridge.request("queue.add", params, failText);
            return;
        }
        // placeholder qids until the daemon's queue replaces them
        const added = tracks.map(t => Object.assign({}, t, {
                "qid": -(++_placeholderQid),
                "byHand": true,
                "auto": false
            }));
        const at = playNext === true ? queueIndex + 1 : queue.length;
        const list = queue.slice();
        list.splice(at, 0, ...added);
        _editQueue(list, queueIndex, "queue.add", params, failText);
    }

    property int _placeholderQid: 0
    // the item a start shows as playing while its track isn't known yet (a live album, a shuffle)
    property var _placeholder: null

    function queueJump(index) {
        const want = {};
        let track;
        if (queue[index]) {
            _showEntry(index);
            want.index = index;
            track = Catalog.key(queue[index]);
        }
        _expect(want, "queue.jump", {
            "index": index
        }, I18n.tr("Couldn't change playback", "snackbar when play, pause, skip or seek fails"), track);
    }

    // the queue entry with that qid, wherever it sits now
    function queueItem(qid) {
        return _queueByQid[qid] ?? null;
    }

    // failed() runs when the daemon refuses, e.g. to put back a dragged row (the row moving back says it)
    function queueMove(from, to, failed) {
        if (from === to || from < 0 || to < 0 || from >= queue.length || to >= queue.length) {
            failed?.();
            return;
        }
        const list = queue.slice();
        list.splice(to, 0, list.splice(from, 1)[0]);
        const at = from === queueIndex ? to : from < queueIndex && to >= queueIndex ? queueIndex - 1 : from > queueIndex && to <= queueIndex ? queueIndex + 1 : queueIndex;
        _editQueue(list, at, "queue.move", {
            "from": from,
            "to": to
        }, I18n.tr("Couldn't move the track", "toast when moving a queue entry fails"), failed);
    }

    function queueRemove(index) {
        const params = {
            "index": index
        };
        const failText = I18n.tr("Couldn't remove from the queue", "toast when removing a queue entry fails");
        // the daemon decides what plays after the current entry goes
        if (!queue[index] || index === queueIndex) {
            DaemonBridge.request("queue.remove", params, failText);
            return;
        }
        _editQueue(queue.filter((t, i) => i !== index), index < queueIndex ? queueIndex - 1 : queueIndex, "queue.remove", params, failText);
    }

    // keeps the current track playing
    function queueClear() {
        const keep = queue.filter((t, i) => i === queueIndex);
        _editQueue(keep, keep.length > 0 ? 0 : -1, "queue.clear", {
            "keepCurrent": true
        }, I18n.tr("Couldn't clear the queue", "toast when clearing the play queue fails"));
    }

    // What Clear removes: the entries around the one that keeps playing, to put back with queueRestore().
    function queueSnapshot() {
        const ref = t => ({
                    "library": t.library,
                    "id": t.id
                });
        const cur = queue[queueIndex] ?? null;
        return {
            "qid": cur ? cur.qid : null,
            "before": queue.filter((t, i) => i < queueIndex).map(ref),
            "after": queue.filter((t, i) => i > queueIndex).map(ref)
        };
    }

    // Puts a snapshot's entries back around the entry that kept playing; appended in order when it is gone.
    // The second add places "after" by where the first reply puts the kept entry, so a ref that no longer
    // resolves doesn't shift it.
    function queueRestore(snap) {
        const failText = I18n.tr("Couldn't add to the queue", "toast when adding tracks to the play queue fails");
        const add = (refs, at) => {
            if (refs.length === 0)
                return;
            const params = {
                "tracks": refs
            };
            if (at >= 0)
                params.at = at;
            DaemonBridge.request("queue.add", params, failText);
        };
        // right after the kept entry in the given queue items, or in the queue as shown
        const afterKept = items => {
            const i = items ? items.findIndex(t => t.uid === snap.qid) : root.queue.findIndex(t => t.qid === snap.qid);
            return i < 0 ? -1 : i + 1;
        };
        const kept = afterKept(null);
        if (snap.qid === null || kept < 0) {
            add(snap.before.concat(snap.after), -1);
            return;
        }
        if (snap.before.length === 0) {
            add(snap.after, kept);
            return;
        }
        // "after" goes in also when none of "before" resolves any more (a library removed meanwhile)
        DaemonBridge.call("queue.add", {
            "tracks": snap.before,
            "at": 0
        }, r => {
            if (r.error) {
                DaemonBridge.notice(failText);
                if (snap.after.length === 0)
                    return;
            }
            add(snap.after, afterKept(r.error ? null : (r.items ?? [])));
        });
    }

    // Shows the edited queue at once; the daemon's queue events wait until it answered, then replace it.
    function _editQueue(list, index, method, params, failText, failed) {
        _setQueue(list);
        queueEdited = true;
        const want = {};
        if (queueIndex >= 0 && index >= 0) {
            queueIndex = index;
            want.index = index;
        }
        const id = PickGate.command(_gate, want);
        DaemonBridge.request(method, params, failText, () => root._finish(id, false), () => {
            root._finish(id, true);
            failed?.();
        });
    }

    // list: entries with a qid
    function _setQueue(list) {
        queue = list;
        _queueKeys = list.map(t => t.qid);
        const byQid = {};
        list.forEach(t => byQid[t.qid] = t);
        _queueByQid = byQid;
        _queueSums = Catalog.suffixDurations(list, t => t.duration);
    }

    // Sleep timer

    function _setSleep(mode, params, failText, at, entry) {
        sleepMode = mode;
        sleepAt = at ?? 0;
        sleepEntry = entry ?? 0;
        sleepRemaining = mode === "minutes" ? Math.max(0, sleepAt - Date.now() / 1000) : 0;
        _expect({
            "sleep": mode
        }, "player.sleep", params, failText);
    }

    function setSleepTimer(minutes) {
        _setSleep("minutes", {
            "minutes": minutes
        }, I18n.tr("Couldn't set the sleep timer", "toast when setting the sleep timer fails"), Date.now() / 1000 + minutes * 60);
    }

    function setSleepAtEndOfTrack() {
        _setSleep("endOfTrack", {
            "endOfTrack": true
        }, I18n.tr("Couldn't set the sleep timer", "toast when setting the sleep timer fails"));
    }

    function setSleepAfter(index) {
        _setSleep("afterEntry", {
            "mode": "afterEntry",
            "index": index
        }, I18n.tr("Couldn't set the stop point", "toast when setting where playback stops fails"), 0, queue[index]?.qid);
    }

    function cancelSleepTimer() {
        _setSleep("off", {
            "off": true
        }, I18n.tr("Couldn't cancel the sleep timer", "toast when cancelling the sleep timer fails"));
    }

    // the views that need lyrics hold this while they show; the daemon looks lyrics up only then
    function watchLyrics(on) {
        if (on && (DaemonBridge.watchers.lyrics ?? 0) === 0) {
            _lyrics = null;
            _lyricsKey = "";
            _lyricsState = current ? "loading" : "idle";
        }
        DaemonBridge.watchTopic("lyrics", on);
    }

    // A view showing the running position holds this while visible; between the daemon's events (about one a
    // second) the position then moves on locally.
    function watchPosition(on) {
        _positionHolds = Math.max(0, _positionHolds + (on ? 1 : -1));
        if (on)
            position = livePosition();
    }

    // the position without the eased-out correction: for timing (lyrics), where being right beats being smooth
    function exactPosition() {
        return Math.max(0, Math.min(duration || Infinity, PositionClock.predict(Object.assign({}, _clock, {
            "offset": 0
        }), Date.now(), PlayerMetrics.positionEase)));
    }

    function livePosition() {
        return Math.max(0, Math.min(duration || Infinity, PositionClock.predict(_clock, Date.now(), PlayerMetrics.positionEase)));
    }

    // Daemon link

    property string _state: "stopped"
    property var _statusTrack: null
    property var _clock: PositionClock.create(0)
    // after a track change the clock runs only a little ahead until the daemon's first position report: the
    // new track may still be loading, and running far ahead of it would jump back
    property string _clockTrack: ""
    property bool _clockUnconfirmed: false
    property int _positionHolds: 0
    property var _queueKeys: []
    property var _queueByQid: ({})
    property var _queueSums: [0]
    property var _lyrics: null
    property string _lyricsState: "idle"
    property bool _lyricsChosen: false
    property real _lyricsOffset: 0
    // the track the lyrics belong to ("" when the daemon didn't say)
    property string _lyricsKey: ""
    property bool _volumeBusy: false
    property bool _volumeDirty: false
    // commands in flight, what their shown result expects, and whether an event was held back meanwhile
    property var _gate: PickGate.create()

    function _sendVolume() {
        if (_volumeBusy) {
            _volumeDirty = true;
            return;
        }
        _volumeBusy = true;
        _volumeDirty = false;
        DaemonBridge.call("player.volume", {
            "level": Math.round(volume * 100)
        }, r => {
            root._volumeBusy = false;
            if (root._volumeDirty)
                root._sendVolume();
            else if (r.error) {
                root.log.warn("player.volume", r.error);
                root.notice(I18n.tr("Couldn't change the volume", "toast when the volume or mute command fails"));
                root._refreshStatus();
            } else
                root._applyStatus(r);
        });
    }

    // placeholder: the start's item to drop once the answer is in, unless a newer start shows its own by then
    function _refreshStatus(placeholder) {
        const drop = () => {
            if (placeholder && root._placeholder === placeholder)
                root._placeholder = null;
        };
        DaemonBridge.request("player.status", null, null, s => {
            root._applyStatus(s);
            drop();
        }, drop);
    }

    function _refreshQueue() {
        DaemonBridge.request("queue.list", null, null, q => root._applyQueue(q));
    }

    // p: a status or position report; jump: no easing (a seek, a new track)
    function _syncClock(p, jump) {
        const rate = p.speed ?? effectiveSpeed;
        _clock = PositionClock.sync(_clock, {
            "position": p.position ?? 0,
            "at": p.at ?? 0,
            "rate": rate > 0 ? rate : 1,
            "running": (p.playing ?? playing) && !loading,
            "lead": _clockUnconfirmed ? PlayerMetrics.positionLead : 0
        }, Date.now(), {
            "jump": jump,
            "jumpAt": PlayerMetrics.seekDetectThreshold,
            "easeMs": PlayerMetrics.positionEase
        });
        position = livePosition();
    }

    function _applyStatus(s) {
        if (PickGate.staleStatus(_gate, s, _sleepModeOf))
            return;
        if (s.track)
            _placeholder = null;
        _state = s.state ?? "stopped";
        playing = _state === "playing";
        loading = s.loading === true;
        if (!_volumeBusy)
            volume = (s.volume ?? 0) / 100;
        muted = s.muted === true;
        duration = s.duration || (s.track?.duration ?? 0);
        shuffle = _shuffleOn(s.shuffle);
        repeat = s.repeat ?? "off";
        continuing = s.continuing === true;
        ended = s.ended === true;
        fresh = s.fresh === true;
        if (s.systemVolume !== undefined)
            SettingsService.systemVolume = s.systemVolume === true;
        if (s.canFade !== undefined)
            SettingsService.canFade = s.canFade === true;
        if (s.canCrossfade !== undefined)
            SettingsService.canCrossfade = s.canCrossfade === true;
        if (s.canChangeSpeed !== undefined)
            SettingsService.canChangeSpeed = s.canChangeSpeed === true;
        if (s.canRoute !== undefined)
            SettingsService.canRoute = s.canRoute === true;
        seekable = s.seekable !== false;
        queueIndex = s.index ?? -1;
        const t = s.track ? Catalog.track(s.track) : null;
        if (!t || !_statusTrack || Catalog.key(t) !== Catalog.key(_statusTrack))
            _statusTrack = t;
        const sleep = s.sleep ?? {};
        sleepMode = _sleepModeOf(sleep);
        sleepEntry = sleep.entry ?? 0;
        sleepAt = sleep.at ?? 0;
        sleepRemaining = sleepMode === "minutes" ? Math.max(0, sleepAt - Date.now() / 1000) : 0;
        _applyPosition(s, false);
        statusKnown = true;
        if (s.error)
            log.warn("player:", s.error);
    }

    // Events come about once a second; the position runs on locally in between. reported: a position event,
    // which only comes while the track really plays.
    function _applyPosition(p, reported) {
        // a report from the sound that was stopped for the start shown ahead
        if (reported && loading && PickGate.picking(_gate))
            return;
        const target = p.position ?? 0;
        const track = currentKey;
        const changed = track !== _clockTrack;
        _clockTrack = track;
        if (changed || reported)
            _clockUnconfirmed = !reported;
        const drift = Math.abs(target - livePosition());
        _syncClock(p, changed);
        if (p.duration)
            duration = p.duration;
        if (!changed && drift > PlayerMetrics.seekDetectThreshold)
            seeked(target);
        else if (!changed && drift > PlayerMetrics.lyricsResyncDrift)
            clockCorrected();
    }

    // the daemon used to send a mode ("off" | "tracks" | "albums"); now a bool
    function _shuffleOn(value) {
        return value === true || typeof value === "string" && value !== "" && value !== "off";
    }

    // An advance only moves the index: the list stays the same object, so the queue view keeps its rows.
    function _applyQueue(q) {
        if (!PickGate.acceptQueue(_gate, q, Catalog.contextOf))
            return;
        const items = q.items ?? [];
        const keys = items.map(item => item.uid);
        if (!Catalog.sameKeys(keys, _queueKeys)) {
            _setQueue(items.map(item => Object.assign(Catalog.track(item.track), {
                    "qid": item.uid,
                    "byHand": item.added === true,
                    "auto": item.auto === true
                })));
        }
        queueIndex = q.index ?? -1;
        playContext = Catalog.contextOf(q.origin ?? {});
        queueEdited = q.origin?.modified === true;
        if (q.shuffle !== undefined)
            shuffle = _shuffleOn(q.shuffle);
        repeat = q.repeat ?? repeat;
    }

    function _lyricsMessage(state) {
        switch (state) {
        case "instrumental":
            return I18n.tr("Instrumental", "track has no lyrics because it is instrumental");
        case "error":
            return I18n.tr("Lyrics unavailable", "lyrics lookup failed");
        case "none":
            return I18n.tr("No lyrics available", "lyrics lookup found nothing");
        }
        return "";
    }

    function _applyLyrics(e) {
        const r = e.result ?? null;
        _lyricsKey = e.library && e.id ? e.library + ":" + e.id : "";
        _lyricsChosen = e.chosen === true;
        _lyricsOffset = typeof e.offset === "number" ? e.offset : 0;
        switch (e.state) {
        case "loading":
            _lyrics = null;
            _lyricsState = "loading";
            return;
        case "ready":
            // the daemon's reading of each line in Latin letters travels with its lines
            _lyrics = r?.found ? (Array.isArray(e.latin) ? Object.assign({}, r, {
                    "latin": e.latin
                }) : r) : null;
            _lyricsState = !r?.found ? "none" : r.instrumental ? "instrumental" : "ready";
            return;
        case "error":
            _lyrics = null;
            _lyricsState = "error";
            return;
        }
        _lyrics = null;
        _lyricsState = "idle";
    }

    // then gets {choices, auto}: what each source has, and what the automatic pick used and did (null without lyrics).
    // quiet: a background prefetch fails without a toast
    function lyricsChoices(then, failed, quiet) {
        if (current)
            DaemonBridge.request("lyrics.choices", {
                "library": current.library,
                "id": current.id
            }, quiet ? "" : I18n.tr("Couldn't list the lyrics providers", "toast when the lyrics providers can't be read"), then, failed);
    }

    // an empty source goes back to automatic
    // The menu's check moves at once; the lyrics themselves follow with the daemon's lyrics event.
    function chooseLyrics(source) {
        if (!current)
            return;
        const key = Catalog.key(current);
        const before = {
            "lyrics": _lyrics,
            "chosen": _lyricsChosen
        };
        _lyricsChosen = source !== "";
        if (source !== "" && _lyrics)
            _lyrics = Object.assign({}, _lyrics, {
                "source": source
            });
        DaemonBridge.request("lyrics.choose", {
            "library": current.library,
            "id": current.id,
            "source": source
        }, I18n.tr("Couldn't change the lyrics", "toast when a lyrics source can't be kept for a track"), null, () => {
            if (!root.current || Catalog.key(root.current) !== key)
                return;
            root._lyrics = before.lyrics;
            root._lyricsChosen = before.chosen;
        });
    }

    // sets the playing track's lyrics timing in seconds, later when positive; 0 resets
    // done runs once the daemon answered, on success and on failure
    function setLyricsOffset(seconds, done) {
        DaemonBridge.request("lyrics.setOffset", {
            "to": seconds
        }, I18n.tr("Couldn't change the lyrics timing", "toast when the lyrics timing of a track can't be changed"), done, done);
    }

    // the seekbar was used on a track that can't seek
    function explainNoSeek() {
        notice(I18n.tr("Can't seek while the server is converting this track", "snackbar when the seekbar is used on a stream that can't seek"));
    }

    function _onPlayerError(e) {
        log.warn("playback:", e.message);
        if (e.dropped > 0) {
            notice(I18n.tr("Skipped %1 that no longer exist", "snackbar when tracks of a played list no longer exist, %1 is a track count").arg(Phrases.tracks(e.dropped)));
            return;
        }
        if (e.code === "noOutput") {
            notice(I18n.tr("Couldn't use the audio output", "snackbar when playback pauses because the sound output failed"));
            return;
        }
        if (e.code === "outputGone") {
            notice(I18n.tr("Paused because the output disconnected", "snackbar when the playing output goes away"));
            return;
        }
        // the daemon sends one per library until a song of it moves on again
        if (e.code === "notResponding") {
            notice(I18n.tr("%1 isn't responding", "snackbar when a server stops sending a song, %1 is the library").arg(CatalogService.libraryName(e.library)));
            return;
        }
        // goesOn: songs of other libraries, or ones kept on this device, play while the refusal lasts
        if (e.goesOn && (e.code === "botCheck" || e.code === "tooManyRequests")) {
            notice(I18n.tr("YouTube is blocking this connection. Playing other available songs for now.", "snackbar when YouTube refuses the connection and the queue goes on with other songs"));
            return;
        }
        if (_namedFailure(e.code)) {
            notice(Phrases.reason(e.code, e.message, e.library ? CatalogService.libraryName(e.library) : ""));
            return;
        }
        if (e.code === "needsMpv") {
            notice(I18n.tr("Skipped tracks that require mpv", "snackbar when the queue passes over tracks the built-in player can't play"));
            return;
        }
        // the daemon sends one per library until that library plays again
        if (e.code === "trackFailed") {
            notice(I18n.tr("Skipped a track that couldn't play", "toast when one track fails to play and the queue moves on"));
            return;
        }
        if (e.library)
            notice(I18n.tr("Skipped tracks from %1 because it's unavailable", "snackbar when the queue passes over a library's tracks, %1 is the library").arg(CatalogService.libraryName(e.library)));
        else
            notice(I18n.tr("Playback stopped because of an error", "toast when the player itself fails"));
    }

    // "" when the daemon can't shuffle this context as a whole
    function _shuffleSource(ctx) {
        switch (ctx.type) {
        case "favorites":
            return "favorites";
        case "album":
            return ctx.id ? "album" : "";
        case "library":
            return CatalogService.hasCapability(ctx.id, "randomTracks") ? "library" : "";
        case "tracks":
            return CatalogService.libraries.some(l => l.enabled && CatalogService.hasCapability(l.id, "randomTracks")) ? "tracks" : "";
        case "playlist":
            {
                const p = PlaylistService.playlist(ctx.id);
                return !p ? "" : p.kind === "local" ? "localPlaylist" : "playlist";
            }
        }
        return "";
    }

    function _playLocalPlaylist(p, index, shuffleFirst, track, shelf) {
        const context = {
            "type": "playlist",
            "id": p.id,
            "shelf": shelf
        };
        _start({
            "context": context,
            "track": shuffleFirst ? null : (track ?? null),
            "item": p,
            "method": "localPlaylists.play",
            "params": shelfParams({
                "id": p.rawId,
                "index": index,
                "shuffle": shuffleFirst
            }, context)
        });
    }

    function _originOf(context) {
        return Catalog.originOf(context, {
            "album": id => CatalogService.album(id),
            "playlist": id => PlaylistService.playlist(id),
            "artist": id => CatalogService.artist(id),
            "libraryName": id => CatalogService.libraryName(id),
            "genreName": id => CatalogService.genre(id)?.name ?? "",
            "searchQuery": CatalogService.searchQuery
        });
    }

    // the origin param of a play whose origin the daemon works out itself: only sent to name the shelf
    function shelfParams(params, context) {
        if (context?.shelf)
            params.origin = _originOf(context);
        return params;
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("player", s => root._applyStatus(s));
        DaemonBridge.subscribeTopic("position", p => root._applyPosition(p, true));
        DaemonBridge.subscribeTopic("queue", q => root._applyQueue(q));
        DaemonBridge.subscribeTopic("playerError", e => root._onPlayerError(e));
        DaemonBridge.subscribeTopic("lyrics", e => root._applyLyrics(e), true);
        DaemonBridge.start();
    }

    Connections {
        target: DaemonBridge

        function onNotice(text) {
            root.notice(text);
        }

        // nothing plays for the UI while the link is down; the next subscribe sends the state again
        function onConnectedChanged() {
            if (!DaemonBridge.connected) {
                root.playing = false;
                root._syncClock({
                    "position": root.livePosition()
                }, true);
            }
        }
    }

    Timer {
        interval: PlayerMetrics.positionTick
        repeat: true
        running: root.positionRunning && root._positionHolds > 0
        onTriggered: root.position = root.livePosition()
    }

    Timer {
        interval: 1000
        repeat: true
        running: root.sleepMode === "minutes"
        onTriggered: root.sleepRemaining = Math.max(0, root.sleepAt - Date.now() / 1000)
    }

    // Forwards for views that predate the split. New code uses CatalogService, PlaylistService,
    // OutputService, SettingsService and StatsService directly.

    readonly property var libraries: CatalogService.libraries
    readonly property var libraryKinds: CatalogService.libraryKinds
    readonly property var scanProgress: CatalogService.scanProgress
    readonly property var albums: CatalogService.albums
    readonly property var artists: CatalogService.artists
    readonly property var tracks: CatalogService.tracks
    readonly property bool tracksLoading: CatalogService.tracksLoading
    readonly property var cachedKeys: CatalogService.cachedKeys
    readonly property string searchQuery: CatalogService.searchQuery
    readonly property var searchResults: CatalogService.searchResults
    readonly property bool searchResultsCurrent: CatalogService.searchResultsCurrent
    readonly property bool searchDone: CatalogService.searchDone
    readonly property var playlists: PlaylistService.playlists
    readonly property var history: StatsService.history
    readonly property bool historyEnd: StatsService.historyEnd
    readonly property var recentTracks: StatsService.recentTracks
    readonly property var recentAlbums: StatsService.recentAlbums
    readonly property var settings: SettingsService.settings
    readonly property var eqBands: SettingsService.eqBands
    readonly property var eqPresetIds: SettingsService.eqPresetIds
    readonly property var eqOwnPresets: SettingsService.eqOwnPresets
    readonly property var eqSound: SettingsService.eqSound
    readonly property real volumeMax: SettingsService.volumeMax
    readonly property var lyricsProviders: SettingsService.lyricsProviders
    readonly property var scrobble: SettingsService.scrobble
    readonly property bool colorSchemeAvailable: SettingsService.colorSchemeAvailable
    readonly property int colorScheme: SettingsService.colorScheme
    readonly property var outputDevices: OutputService.outputDevices
    readonly property var selectedOutputs: OutputService.selectedOutputs
    readonly property var outputDelays: OutputService.outputDelays
    readonly property bool canMultiOutput: OutputService.canMultiOutput
    readonly property bool testTonePlaying: OutputService.testTonePlaying
    readonly property var currentOutput: OutputService.currentOutput
    readonly property bool multiOutput: OutputService.multiOutput
    readonly property string equalizerState: OutputService.equalizerState
    readonly property string devicesError: OutputService.devicesError
    readonly property var castStatus: OutputService.castStatus
    readonly property bool casting: OutputService.casting
    readonly property string castDeviceName: OutputService.castDeviceName

    signal serverTestFinished(bool ok, string message, int ticket, string code, string detail)

    Connections {
        target: CatalogService

        function onServerTestFinished(ok, message, ticket, code, detail) {
            root.serverTestFinished(ok, message, ticket, code, detail);
        }
    }

    // Browse query: the catalog's lists, playlists, and most played (base "mostPlayed").
    function query(type, options) {
        if (type === "playlists")
            return CatalogService.refine(PlaylistService.listed(options.filters?.library ?? ""), type, options);
        if (type === "tracks" && options.base === "mostPlayed")
            return CatalogService.refine(StatsService.mostPlayed(), type, options);
        return CatalogService.query(type, options);
    }

    function key(ref) {
        return Catalog.key(ref);
    }
    function refsOf(list) {
        return Catalog.refsOf(list);
    }
    function track(ref) {
        return CatalogService.track(ref);
    }
    function genre(id) {
        return CatalogService.genre(id);
    }
    function album(id) {
        return CatalogService.album(id);
    }
    function albumMissing(id) {
        return CatalogService.albumMissing(id);
    }
    function artist(id) {
        return CatalogService.artist(id);
    }
    function library(id) {
        return CatalogService.library(id);
    }
    function libraryName(id) {
        return CatalogService.libraryName(id);
    }
    function hasCapability(libraryId, capability) {
        return CatalogService.hasCapability(libraryId, capability);
    }
    function isRemote(libraryId) {
        return CatalogService.isRemote(libraryId);
    }
    function kindLabel(kind) {
        return CatalogService.kindLabel(kind);
    }
    function featureSummary(libraryId) {
        return CatalogService.featureSummary(libraryId);
    }
    function enabledLibrary(id) {
        return CatalogService.enabledLibrary(id);
    }
    function isCached(t) {
        return CatalogService.isCached(t);
    }
    function unavailableReason(t) {
        return CatalogService.unavailableReason(t);
    }
    function whyNot(action, item, target) {
        return CatalogService.whyNot(action, item, target);
    }
    function allows(action, item, target) {
        return CatalogService.allows(action, item, target);
    }
    function partition(action, items, target) {
        return CatalogService.partition(action, items, target);
    }
    function reportSkipped(count) {
        CatalogService.reportSkipped(count);
    }
    function albumTracks(albumId) {
        return CatalogService.albumTracks(albumId);
    }
    function artistAlbums(artistId) {
        return CatalogService.artistAlbums(artistId);
    }
    function visibleAlbums() {
        return CatalogService.visibleAlbums();
    }
    function favoriteTracks() {
        return CatalogService.favoriteTracks();
    }
    function coverUrl(item) {
        return CatalogService.coverUrl(item);
    }
    function coverColor(item) {
        return CatalogService.coverColor(item);
    }
    function setFavorite(kind, ref, value) {
        CatalogService.setFavorite(kind, ref, value);
    }
    function setRating(kind, ref, stars) {
        CatalogService.setRating(kind, ref, stars);
    }
    function search(text) {
        CatalogService.search(text);
    }
    function testServer(kind, url, user, password, ticket, fingerprint, connection) {
        CatalogService.testServer(kind, url, user, password, ticket, fingerprint, connection);
    }
    function probeServer(kind, url, done, fingerprint, connection) {
        CatalogService.probeServer(kind, url, done, fingerprint, connection);
    }
    function updateLibrary(id, patch, done) {
        CatalogService.updateLibrary(id, patch, done);
    }
    function setLibraryEnabled(id, enabled) {
        CatalogService.setLibraryEnabled(id, enabled);
    }
    function retryLibrary(id) {
        CatalogService.retryLibrary(id);
    }
    function openedLibrary(id) {
        CatalogService.openedLibrary(id);
    }
    function rescanLibrary(id, confirmed) {
        CatalogService.rescanLibrary(id, confirmed);
    }
    function removeLibrary(id) {
        CatalogService.removeLibrary(id);
    }
    function loadAlbum(id) {
        CatalogService.loadAlbum(id);
    }
    function playlist(id) {
        return PlaylistService.playlist(id);
    }
    function playlistMissing(id) {
        return PlaylistService.missing(id);
    }
    function playlistTracks(id) {
        return PlaylistService.playlistTracks(id);
    }
    function loadPlaylist(id, then) {
        PlaylistService.loadPlaylist(id, then);
    }
    function createPlaylist(name, libraryId, done) {
        PlaylistService.createPlaylist(name, libraryId, done);
    }
    function addToPlaylist(id, refs, failed, reason) {
        return PlaylistService.addToPlaylist(id, refs, failed, reason);
    }
    function renamePlaylist(id, name) {
        PlaylistService.renamePlaylist(id, name);
    }
    function setPlaylistCover(id, cover) {
        PlaylistService.setPlaylistCover(id, cover);
    }
    function reorderPlaylist(id, order) {
        PlaylistService.reorderPlaylist(id, order);
    }
    function duplicatePlaylist(id, done) {
        PlaylistService.duplicatePlaylist(id, done);
    }
    function removeFromPlaylist(id, indexes, failed) {
        PlaylistService.removeFromPlaylist(id, indexes, failed);
    }
    function deletePlaylist(id) {
        PlaylistService.deletePlaylist(id);
    }
    function exportPlaylist(id, path) {
        PlaylistService.exportPlaylist(id, path);
    }
    function loadHistory(more) {
        StatsService.loadHistory(more);
    }
    function clearHistory() {
        StatsService.clearHistory();
    }
    function mostPlayed() {
        return StatsService.mostPlayed();
    }
    function setSetting(name, value) {
        SettingsService.setSetting(name, value);
    }
    function setEqualizerPreset(preset) {
        SettingsService.setEqualizerPreset(preset);
    }
    function setEqualizerBand(index, gain) {
        SettingsService.setEqualizerBand(index, gain);
    }

    function changeEqualizer(change) {
        SettingsService.changeEqualizer(change);
    }

    function importCorrection(path) {
        SettingsService.importCorrection(path);
    }
    function setLyricsProviderEnabled(id, enabled) {
        SettingsService.setLyricsProviderEnabled(id, enabled);
    }
    function moveLyricsProviders(order) {
        SettingsService.moveLyricsProviders(order);
    }
    function scrobbleConnect(service, params, done) {
        SettingsService.scrobbleConnect(service, params, done);
    }
    function scrobbleFinishAuth() {
        SettingsService.scrobbleFinishAuth();
    }
    function scrobbleDisconnect(service) {
        SettingsService.scrobbleDisconnect(service);
    }
    function scrobbleTest(service) {
        SettingsService.scrobbleTest(service);
    }
    function setScrobbleEnabled(service, enabled) {
        SettingsService.setScrobbleEnabled(service, enabled);
    }
    function setScrobbleHearts(enabled) {
        SettingsService.setScrobbleHearts(enabled);
    }
    function setScrobbleLibraryAccounts(libraryId, enabled) {
        SettingsService.setScrobbleLibraryAccounts(libraryId, enabled);
    }
    function setScrobbleLibraryServer(libraryId, enabled) {
        SettingsService.setScrobbleLibraryServer(libraryId, enabled);
    }
    function output(id) {
        return OutputService.output(id);
    }
    function selectOutput(id) {
        OutputService.selectOutput(id);
    }
    function toggleOutput(id) {
        OutputService.toggleOutput(id);
    }
    function setOutputDelay(id, ms) {
        OutputService.setOutputDelay(id, ms);
    }
    function playTestTone() {
        OutputService.playTestTone();
    }
    function watchCastDevices(on) {
        OutputService.watchCastDevices(on);
    }
}
