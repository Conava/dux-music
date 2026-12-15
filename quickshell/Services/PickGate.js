.pragma library

// What the window may believe while commands are on their way. Every command owns its expectation (a pick: what
// it starts; pause, next and sleep: the state, index or sleep mode they ask for). A newer command replaces the
// older one's expectation per kind, and a pick replaces all of them. Status and queue events that disagree with
// what is expected are older than the commands and wait; once the last command has answered the caller reads the
// status and queue again when an event was held back or a command failed.
//
// A gate is {seq, cmds, pick, refresh, droppedStatus, droppedQueue}; cmds are {id, want, pick,
// superseded}. A pick is {id, ctx: {type, id?}, track: key or "" while the daemon chooses, sent}.

function create() {
    return {
        "seq": 0,
        "cmds": [],
        "pick": null,
        "refresh": false,
        "droppedStatus": false,
        "droppedQueue": false
    };
}

function _live(g) {
    return g.cmds.filter(c => !c.superseded);
}

function _keyOf(t) {
    return t ? t.library + ":" + t.id : "";
}

// Starts a command expecting `want` ({state, index, sleep}, all optional); returns its id. A command that moves
// to another queue entry says its key in track ("" when unknown): a pick still on its way then starts that one.
function command(g, want, track) {
    const id = ++g.seq;
    if (track !== undefined && picking(g))
        g.pick.track = track;
    g.cmds.push({
        "id": id,
        "want": want ?? {},
        "pick": false,
        "superseded": false
    });
    return id;
}

// Starts a pick of ctx ({type, id?}); track is the key of the track it starts, "" when the daemon chooses it.
// Everything started before is replaced.
function pick(g, ctx, track) {
    for (const c of g.cmds)
        c.superseded = true;
    const id = ++g.seq;
    g.cmds.push({
        "id": id,
        "want": {},
        "pick": true,
        "superseded": false
    });
    g.pick = {
        "id": id,
        "ctx": ctx,
        "track": track,
        "sent": false
    };
    return id;
}

// a pick is on its way
function picking(g) {
    return g.pick !== null && g.cmds.some(c => c.id === g.pick.id);
}

// the id is the newest pick, not yet answered
function isCurrent(g, id) {
    return g.pick !== null && g.pick.id === id && g.cmds.some(c => c.id === id);
}

// the pick's request has gone to the daemon
function sent(g, id) {
    if (isCurrent(g, id))
        g.pick.sent = true;
}

function _wanted(g) {
    const want = {};
    for (const c of _live(g))
        Object.assign(want, c.want);
    return want;
}

// true when a status event is older than the commands on their way. sleepOf(sleep) names a sleep mode as the
// commands do. A pick that doesn't know its track yet takes the first status that loads one: what played
// before reports itself as loaded.
function staleStatus(g, s, sleepOf) {
    const key = _keyOf(s.track);
    const want = _wanted(g);
    let stale = want.state !== undefined && s.state !== want.state || want.index !== undefined && s.index !== want.index || want.sleep !== undefined && sleepOf(s.sleep) !== want.sleep;
    const p = picking(g) ? g.pick : null;
    if (!stale && p !== null) {
        if (p.track !== "")
            stale = key !== p.track;
        else if (!p.sent || s.loading !== true || key === "")
            stale = true;
        else
            p.track = key;
    }
    if (stale)
        g.droppedStatus = true;
    return stale;
}

// true when a queue event may be shown now. While commands are on their way it is older than them, except the
// pick's own: the queue of the context it started (once sent, and from the track it started when that is known).
// contextOf turns a queue origin into a context.
function acceptQueue(g, q, contextOf) {
    const live = _live(g);
    let ok = live.length === 0;
    if (!ok && live.length === 1 && live[0].pick) {
        const c = contextOf(q.origin ?? {});
        const p = g.pick;
        const here = (q.items ?? [])[q.index ?? -1];
        ok = p.sent && c.type === p.ctx.type && (p.ctx.id ?? "") === (c.id ?? "") && (p.track === "" || here !== undefined && _keyOf(here.track) === p.track);
    }
    if (!ok)
        g.droppedQueue = true;
    return ok;
}

// A command answered. Returns what to read again once nothing current is left on its way, else null:
// {status, queue}. A failure counts unless it is a pick that a newer start replaced.
function end(g, id, failed) {
    const i = g.cmds.findIndex(c => c.id === id);
    if (i < 0)
        return null;
    const c = g.cmds[i];
    g.cmds.splice(i, 1);
    if (failed && !(c.pick && c.superseded))
        g.refresh = true;
    // replaced commands left over don't hold it back: they change nothing
    if (_live(g).length > 0)
        return null;
    const out = {
        "status": g.refresh || g.droppedStatus,
        "queue": g.refresh || g.droppedQueue
    };
    g.refresh = false;
    g.droppedStatus = false;
    g.droppedQueue = false;
    g.pick = null;
    return out;
}
