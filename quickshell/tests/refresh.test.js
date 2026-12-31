// node quickshell/tests/refresh.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Refresh.js"), "utf8").replace(".pragma library", "");
const R = new Function(source + "; return { sample, vary, runs: newRuns, begin, hold, expire, deadline, holdLimit };")();

const song = (n, favoritedAt) => ({ library: "l", id: "l:" + n, favoritedAt: favoritedAt ?? 0 });
const songs = count => Array.from({ length: count }, (_, i) => song(i));
const ids = list => list.map(t => t.id);
// when each was hearted here, which the tests give as favoritedAt
const here = t => t.favoritedAt;
const draw = { seed: 7, at: 1000000 };

// a sample holds every favorite once, in an order of its own that another draw changes
{
    const out = R.sample(songs(100), draw, here);
    assert.deepStrictEqual(ids(out).slice().sort(), ids(songs(100)).sort());
    assert.notDeepStrictEqual(ids(out).slice(0, 12), ids(songs(12)));
    assert.notDeepStrictEqual(ids(R.sample(songs(100), { seed: 8, at: draw.at }, here)).slice(0, 12), ids(out).slice(0, 12));
}

// whatever else changes, the order stays: a removed favorite goes, a new heart comes last, and the order the list
// arrives in says nothing
{
    const before = ids(R.sample(songs(40), draw, here));
    const gone = before[3];
    assert.deepStrictEqual(ids(R.sample(songs(40).filter(t => t.id !== gone), draw, here)), before.filter(id => id !== gone));
    assert.deepStrictEqual(ids(R.sample(songs(40).reverse(), draw, here)), before);
    assert.deepStrictEqual(ids(R.sample([song("new", 2000)].concat(songs(40)), draw, here)), before.concat(["l:new"]));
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

// likes a sync brings or dates after the draw take part in the sample like any other
{
    const dated = songs(40).map((t, i) => i % 2 ? Object.assign({}, t, { favoritedAt: 2000 }) : t);
    assert.deepStrictEqual(ids(R.sample(dated, draw, () => 0)), ids(R.sample(songs(40), draw, () => 0)));
}

// an album is sampled the same way
{
    const albums = songs(40).map(a => ({ library: a.library, id: a.id }));
    const before = ids(R.sample(albums, draw, () => 0));
    const out = R.sample([{ library: "l", id: "l:new" }].concat(albums), draw, a => a.id === "l:new" ? 2000 : 0);
    assert.deepStrictEqual(ids(out), before.concat(["l:new"]));
}

// a page's run ends with its last hold, and says once that something failed; a hold of a run given up on counts nothing
{
    const runs = R.runs();
    const run = R.begin(runs, "", 0);
    const first = R.hold(runs, "", run), second = R.hold(runs, "", run);
    assert.strictEqual(first(false), false);
    assert.strictEqual(first(true), false, "counted once");
    assert.ok("" in runs);
    assert.strictEqual(second(true), true);
    assert.ok(!("" in runs));

    const late = R.hold(runs, "", R.begin(runs, "", 0));
    delete runs[""];
    const next = R.begin(runs, "", 0);
    const wait = R.hold(runs, "", next);
    assert.strictEqual(late(false), false);
    assert.ok("" in runs, "the next run still waits");
    assert.strictEqual(wait(true), false, "and nothing of the one before failed");
}

// a slow answer keeps only its own page's button busy, and that for 20 s at most; a failure known by then is said
{
    assert.strictEqual(R.holdLimit, 20000);
    const runs = R.runs();
    const home = R.begin(runs, "", 1000);
    const slow = R.hold(runs, "", home);
    const lib = R.begin(runs, "ytm", 3000);
    R.hold(runs, "ytm", lib)(true);
    assert.ok("" in runs, "Home waits");
    assert.ok(!("ytm" in runs), "the other page is free");

    R.hold(runs, "", home)(false);
    R.hold(runs, "ytm", R.begin(runs, "ytm", 5000));
    assert.strictEqual(R.deadline(runs), 21000);
    assert.strictEqual(R.expire(runs, 20999), false);
    assert.ok("" in runs);
    assert.strictEqual(R.expire(runs, 21000), true);
    assert.deepStrictEqual(Object.keys(runs), ["ytm"]);
    assert.strictEqual(slow(true), false, "a late answer counts for no run");
    assert.strictEqual(R.deadline(runs), 25000);
    assert.strictEqual(R.expire(runs, 25000), false);
    assert.strictEqual(R.deadline(runs), 0);
}

console.log("refresh: ok");
