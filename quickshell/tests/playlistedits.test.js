// node quickshell/tests/playlistedits.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/PlaylistEdits.js"), "utf8").replace(".pragma library", "");
const E = new Function(source + "; return { entriesAt, without, moved, expectRemoval, expectMove, removal, settle, requestUndo, undoPlan, shown, rollback, addQueues };")();

const list = ids => ids.split("").map(id => ({ "id": id, "duration": 10 }));
const ids = items => items.map(t => t.id).join("");

// what the daemon does with an edit: refuses it unless every expected row is there, then applies it
function server(start) {
    let rows = start;
    const check = expect => expect.every(e => {
        const at = e.indexOf(":");
        return (rows[Number(e.slice(0, at))] ?? "") === e.slice(at + 1);
    });
    const edit = (expect, change) => {
        if (!check(expect))
            return false;
        rows = change(rows.split("")).join("");
        return true;
    };
    return {
        "rows": () => rows,
        "elsewhere": next => rows = next,
        "remove": (positions, expect) => edit(expect, r => r.filter((t, i) => positions.indexOf(i) < 0)),
        "add": (tracks, expect) => edit(expect, r => r.concat(tracks)),
        "move": m => edit(m.expect, r => {
                r.splice(m.to, 0, r.splice(m.from, 1)[0]);
                return r;
            })
    };
}

// entriesAt: lowest position first, with the tracks the view named or else the playlist's own
assert.deepStrictEqual(E.entriesAt(list("abc"), [2, 0, 7]).map(e => e.position + e.track.id), ["0a", "2c"]);
assert.deepStrictEqual(E.entriesAt(list("abc"), [2, 0], list("xy")).map(e => e.position + e.track.id), ["0y", "2x"]);

// the rows an edit names: the ones it touches, every other copy of their tracks, and the one it lands at
assert.deepStrictEqual(E.expectRemoval(list("abcda"), E.entriesAt(list("abcda"), [0, 2])), ["0:a", "2:c", "4:a"]);
assert.deepStrictEqual(E.expectRemoval(list("abc"), E.entriesAt(list("abc"), [1], list("x"))), ["1:x"], "the track the view showed");
assert.deepStrictEqual(E.expectMove(list("abcda"), 2, 0), ["2:c", "0:a"]);
assert.deepStrictEqual(E.expectMove(list("abcda"), 0, 1), ["0:a", "4:a", "1:b"]);

// the daemon appends the tracks and then moves them one by one; a refused move stops there
function undo(daemon, plan) {
    daemon.add(plan.add, plan.expect ?? []);
    plan.moves.every(m => daemon.move(m));
    return daemon.rows();
}
const remove = (daemon, items, positions) => {
    const r = E.removal("p", items, E.entriesAt(items, positions));
    assert.strictEqual(daemon.remove(positions, E.expectRemoval(items, r.entries)), true);
    E.settle(r, true);
    return r;
};

// Undo: [name, playlist, removed positions, result]
for (const [name, start, positions, wanted] of [
    ["one track", "abcd", [1], "abcd"],
    ["several, apart", "abcdef", [1, 2, 4], "abcdef"],
    ["the last ones need no move", "abcd", [2, 3], "abcd"],
    ["everything", "abc", [0, 1, 2], "abc"],
    ["one of two copies", "abca", [3], "abca"],
    ["the first of two copies", "abca", [0], "abca"]
]) {
    const daemon = server(start);
    const r = remove(daemon, list(start), positions);
    assert.strictEqual(undo(daemon, E.undoPlan(r, r.left, true)), wanted, name);
}

// Undo after a change: [name, playlist, removed positions, the list now, what the window shows of it, result]. A change
// on another device that the window hasn't heard of leaves it showing the list of the removal.
for (const [name, start, positions, now, shows, wanted] of [
    ["a move of one's own", "abcd", [2], "bda", "bda", "bdac"],
    ["a move that keeps the neighbours", "abcdef", [1], "acdfe", "acdfe", "abcdfe"],
    ["a later removal elsewhere", "abcde", [1], "acd", "acd", "abcd"],
    ["a later removal of a neighbour", "abcd", [2], "ad", "ad", "adc"],
    ["a later removal before the place", "abcde", [3], "bce", "bce", "bced"],
    ["one of several places lost its neighbour", "abcdef", [1, 4], "acd", "acd", "acdbe"],
    ["a track added at the top", "abcd", [1], "nacd", "acd", "nacdb"],
    ["a track added at the end", "abcd", [1], "acdn", "acd", "acdnb"],
    ["a neighbour gone", "abcd", [1], "ad", "acd", "adb"],
    ["the list reordered", "abcd", [1], "cad", "acd", "cadb"],
    ["the removed track added again", "abc", [1], "acb", "ac", "acbb"]
]) {
    const daemon = server(start);
    const r = remove(daemon, list(start), positions);
    daemon.elsewhere(now);
    assert.strictEqual(undo(daemon, E.undoPlan(r, list(shows), true)), wanted, name);
}

// Undo pressed before the removal is answered, with a second removal in between: the daemon takes both in the order
// sent, and by the first answer the window shows both.
for (const [name, first, second, wanted] of [
    ["elsewhere", [1], [2], "abce"],
    ["of a neighbour", [2], [1], "adec"]
]) {
    const daemon = server("abcde");
    const items = list("abcde");
    const one = E.removal("p", items, E.entriesAt(items, first));
    assert.strictEqual(E.requestUndo(one), false, name);
    assert.strictEqual(daemon.remove(first, E.expectRemoval(items, one.entries)), true, name);
    const two = E.removal("p", one.left, E.entriesAt(one.left, second));
    assert.strictEqual(daemon.remove(second, E.expectRemoval(one.left, two.entries)), true, name);
    assert.strictEqual(E.settle(one, true), true, name);
    assert.strictEqual(undo(daemon, E.undoPlan(one, two.left, true)), wanted, name);
}
{
    // the tracks are added once
    const r = E.removal("p", list("ab"), E.entriesAt(list("ab"), [0]));
    E.settle(r, true);
    assert.deepStrictEqual([E.requestUndo(r), E.requestUndo(r)], [true, false]);
}
assert.strictEqual(E.undoPlan(E.removal("p", list("abcd"), E.entriesAt(list("abcd"), [2, 3])), list("ab"), true).moves.length, 0, "no move to where a track is");
{
    // a playlist that can't be ordered takes its tracks back at the end, wherever that is
    const r = E.removal("p", list("abc"), E.entriesAt(list("abc"), [0]));
    assert.deepStrictEqual(E.undoPlan(r, r.left, false), { "add": ["a"], "moves": [] });
}

// Undo waits for the removal, and a refused removal has nothing to undo: [undo asked before the answer, removal
// worked] -> undo runs [when asked, when answered]
for (const [early, ok, wanted] of [[true, true, [false, true]], [true, false, [false, false]], [false, true, [true, false]], [false, false, [false, false]]]) {
    const r = E.removal("p", list("ab"), E.entriesAt(list("ab"), [0]));
    let asked, answered;
    if (early)
        asked = E.requestUndo(r);
    answered = E.settle(r, ok);
    if (!early)
        asked = E.requestUndo(r);
    assert.deepStrictEqual([asked, answered], wanted, `early ${early}, ok ${ok}`);
}

// A refused edit takes its rows back out of the window, and the reload brings what the server has. An answer that came
// in meanwhile is newer than what the window showed before, so it stays.
{
    const before = { "id": "p", "name": "Mix", "items": list("abcd"), "trackCount": 4, "duration": 40 };
    const daemon = server("nabcd");
    const patch = E.shown(before, E.without(before.items, [1]));
    let p = Object.assign({}, before, patch);
    assert.deepStrictEqual([ids(p.items), p.trackCount, p.duration], ["acd", 3, 30]);
    assert.strictEqual(daemon.remove([1], E.expectRemoval(before.items, E.entriesAt(before.items, [1]))), false);
    p = Object.assign({}, p, E.rollback(p, patch, before));
    assert.deepStrictEqual(p, before);
    assert.strictEqual(daemon.rows(), "nabcd");

    const reloaded = Object.assign({}, before, patch, { "items": list("nabcd") });
    assert.deepStrictEqual(E.rollback(reloaded, patch, before), {});
    assert.deepStrictEqual(E.rollback(null, patch, before), {}, "a playlist gone meanwhile");
}
assert.strictEqual(ids(E.moved(list("abcd"), 0, 2)), "bcad");

// adds by hand: in order per playlist, and a slow playlist holds up no other
{
    const q = E.addQueues();
    const started = [], finish = {};
    const job = name => done => {
        started.push(name);
        finish[name] = done;
    };
    q.push("a", job("a1"));
    q.push("a", job("a2"));
    q.push("b", job("b1"));
    assert.deepStrictEqual(started, ["a1", "b1"]);
    finish.a1();
    assert.deepStrictEqual(started, ["a1", "b1", "a2"]);
    finish.b1();
    finish.a2();
    q.push("a", job("a3"));
    assert.deepStrictEqual(started, ["a1", "b1", "a2", "a3"]);
}

// after a failed add the playlist is read again before the next one is checked
{
    const q = E.addQueues();
    assert.strictEqual(q.mustRead("a"), false);
    q.failed("a");
    assert.strictEqual(q.mustRead("a"), true);
    assert.strictEqual(q.mustRead("b"), false);
    q.read("a");
    assert.strictEqual(q.mustRead("a"), false);
}
