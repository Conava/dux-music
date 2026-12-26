.pragma library

// What an edit of a playlist by position sends along, and how the window shows it, takes it back and undoes it. The
// daemon refuses an edit whose expected rows ("position:track id") the server's playlist doesn't have, so a list that
// changed on another device never loses or moves the wrong track. No QML here, so tests/playlistedits.test.js runs it under node.

// [{position, track}], lowest position first. tracks: the ones a view showed at these positions, if it says.
function entriesAt(items, positions, tracks) {
    return positions.map((position, i) => ({
                "position": position,
                "track": tracks?.[i] ?? items[position]
            })).filter(e => items[e.position] !== undefined).sort((a, b) => a.position - b.position);
}

// Qt's Set searches its entries one by one, so keys go into an object
function _keys(values) {
    const out = {};
    for (const v of values)
        out[v] = true;
    return out;
}

function without(items, positions) {
    const gone = _keys(positions);
    return items.filter((t, i) => !gone[i]);
}

function moved(items, from, to) {
    const next = items.slice();
    next.splice(to, 0, next.splice(from, 1)[0]);
    return next;
}

function _row(position, track) {
    return position + ":" + track.id;
}

// The rows of these entries and of every other copy of their tracks: with one copy gone elsewhere, the position of
// another could still hold the track.
function expectRemoval(items, entries) {
    const rows = entries.map(e => _row(e.position, e.track));
    const named = _keys(entries.map(e => e.position));
    const ids = _keys(entries.map(e => e.track.id));
    items.forEach((t, i) => {
        if (ids[t.id] && !named[i])
            rows.push(_row(i, t));
    });
    return rows;
}

function expectMove(items, from, to) {
    return expectRemoval(items, entriesAt(items, [from])).concat([_row(to, items[to])]);
}

// A removal on its way to the daemon, for settle, requestUndo and undoPlan.
function removal(id, items, entries) {
    return {
        "id": id,
        "entries": entries,
        "left": without(items, entries.map(e => e.position)),
        "state": "sent",
        "undo": false
    };
}

// The daemon answered; true when Undo was asked for before that and is to run now.
function settle(removal, ok) {
    removal.state = ok ? "done" : "failed";
    return ok && removal.undo;
}

// true when Undo can run now; before the answer it waits for settle, and a failed removal has nothing to undo. Only the
// first request counts, so the tracks are added once.
function requestUndo(removal) {
    if (removal.undo)
        return false;
    removal.undo = true;
    return removal.state === "done";
}

// Whether the rows around each removed entry are still the ones the removal left there.
function _inPlace(removal, items) {
    return removal.entries.every((e, i) => [e.position - i - 1, e.position - i].every(at => removal.left[at]?.id === items[at]?.id));
}

// {add, moves: [{from, to, expect}]}: the tracks go to the end of the playlist and from there into their places, one move
// after the other. items: the whole playlist as shown now. The addition expects nothing, so the tracks come back whatever
// changed. They stay at the end if their neighbours changed here, or if the server refuses a move.
function undoPlan(removal, items, reorder) {
    const plan = {
        "add": removal.entries.map(e => e.track.id),
        "moves": []
    };
    if (!reorder || !_inPlace(removal, items))
        return plan;
    let now = items.concat(removal.entries.map(e => e.track));
    removal.entries.forEach((e, i) => {
        const from = items.length + i;
        if (from === e.position)
            return;
        const expect = expectMove(now, from, e.position).concat([now.length + ":"]);
        if (e.position > 0)
            expect.push(_row(e.position - 1, now[e.position - 1]));
        plan.moves.push({
            "from": from,
            "to": e.position,
            "expect": expect
        });
        now = moved(now, from, e.position);
    });
    return plan;
}

// The patch that shows an edit before the daemon answers. The count of a playlist may differ from its rows.
function shown(p, items) {
    return {
        "items": items,
        "trackCount": Math.max(0, p.trackCount + items.length - (p.items ?? []).length),
        "duration": items.reduce((sum, t) => sum + (t.duration ?? 0), 0)
    };
}

// The patch that takes `patch` back after a failure, empty when a newer answer has replaced its rows.
function rollback(now, patch, before) {
    if (now?.items !== patch.items)
        return {};
    return {
        "items": before.items,
        "trackCount": before.trackCount,
        "duration": before.duration
    };
}

// Adds by hand, one queue per playlist, so that each is checked against what the one before it left. push(id, job):
// job(done) runs once the playlist's earlier jobs are done. A playlist an add failed on may hold the tracks all the
// same (a reply that came too late), so it mustRead until it was read again.
function addQueues() {
    const waiting = {};
    const busy = {};
    const unsure = {};
    function run(id) {
        if (busy[id] || !waiting[id] || waiting[id].length === 0)
            return;
        busy[id] = true;
        waiting[id].shift()(() => {
            busy[id] = false;
            run(id);
        });
    }
    return {
        "push": (id, job) => {
            waiting[id] = (waiting[id] || []).concat([job]);
            run(id);
        },
        "failed": id => {
            unsure[id] = true;
        },
        "read": id => {
            unsure[id] = false;
        },
        "mustRead": id => unsure[id] === true
    };
}
