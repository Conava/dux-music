// node quickshell/tests/refresh.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Refresh.js"), "utf8").replace(".pragma library", "");
const R = new Function(source + "; return { sample, vary, newRun, hold, drop };")();

const song = (n, favoritedAt) => ({ library: "l", id: "l:" + n, favoritedAt: favoritedAt ?? 0 });
const songs = count => Array.from({ length: count }, (_, i) => song(i));
const ids = list => list.map(t => t.id);
const draw = { seed: 7, at: 1000000 };

// a sample holds every favorite once, in an order of its own that another draw changes
{
    const out = R.sample(songs(100), draw);
    assert.deepStrictEqual(ids(out).slice().sort(), ids(songs(100)).sort());
    assert.notDeepStrictEqual(ids(out).slice(0, 12), ids(songs(12)));
    assert.notDeepStrictEqual(ids(R.sample(songs(100), { seed: 8, at: draw.at })).slice(0, 12), ids(out).slice(0, 12));
}

// whatever else changes, the order stays: a removed favorite goes, a new heart comes last, and the order the list
// arrives in says nothing
{
    const before = ids(R.sample(songs(40), draw));
    const gone = before[3];
    assert.deepStrictEqual(ids(R.sample(songs(40).filter(t => t.id !== gone), draw)), before.filter(id => id !== gone));
    assert.deepStrictEqual(ids(R.sample(songs(40).reverse(), draw)), before);
    assert.deepStrictEqual(ids(R.sample([song("new", 2000)].concat(songs(40)), draw)), before.concat(["l:new"]));
}

const entries = count => Array.from({ length: count }, (_, i) => ({ type: "track", item: { id: "e" + i } }));
const order = list => list.map(e => e.item.id);

// mixes and the Discover mix come in random order, other lists show another part in their order, charts stay
{
    const list = entries(30);
    for (const shelf of ["mixes", "discover"]) {
        const out = order(R.vary(list, shelf, 5));
        assert.deepStrictEqual(out.slice().sort(), order(list).sort(), shelf);
        assert.notDeepStrictEqual(out, order(list), shelf);
    }
    const turned = order(R.vary(list, "new-releases", 5));
    assert.notStrictEqual(turned[0], "e0");
    const at = order(list).indexOf(turned[0]);
    assert.deepStrictEqual(turned, order(list).slice(at).concat(order(list).slice(0, at)));
    assert.deepStrictEqual(order(R.vary(list, "trending", 5)), order(list));
    // nothing drawn yet, and a list that shows whole
    assert.deepStrictEqual(order(R.vary(list, "mixes", 0)), order(list));
    assert.deepStrictEqual(order(R.vary(entries(12), "new-releases", 5)), order(entries(12)));
}

// an album has no date of its own: one hearted after the draw comes last through the date given for it
{
    const albums = songs(40).map(a => ({ library: a.library, id: a.id }));
    const before = ids(R.sample(albums, draw));
    const out = R.sample([{ library: "l", id: "l:new" }].concat(albums), draw, a => a.id === "l:new" ? 2000 : 0);
    assert.deepStrictEqual(ids(out), before.concat(["l:new"]));
}

// the run ends with its last hold, and says once that something failed; a hold of a run given up on counts nothing
{
    const run = R.newRun();
    const first = R.hold(run), second = R.hold(run);
    assert.strictEqual(first(false), false);
    assert.strictEqual(first(true), false, "counted once");
    assert.strictEqual(run.pending, 1);
    assert.strictEqual(second(true), true);
    assert.strictEqual(run.pending, 0);

    const late = R.hold(run);
    R.drop(run);
    assert.strictEqual(run.pending, 0);
    const next = R.hold(run);
    assert.strictEqual(late(false), false);
    assert.strictEqual(run.pending, 1, "the next run still waits");
    assert.strictEqual(next(true), false, "and nothing of the one before failed");
}

console.log("refresh: ok");
