// node quickshell/tests/releases.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Releases.js"), "utf8").replace(".pragma library", "");
const R = new Function(source + "; return { compose, haveKeys, albumOfTrack, has, join };")();

const fold = s => String(s ?? "").trim().toLowerCase();
const album = (id, artist, year) => ({ type: "album", item: { library: "yt", id: "yt:" + id, rawId: id, title: "T" + id, artist, artists: [{ name: artist }], year } });
const base = { names: { "held": true, "mine": true }, fold, listened: () => false, year: 2026, seed: 7, limit: 50 };
const ids = list => list.map(e => e.item.id);

// the service's new releases lead, but only by artists a library holds
{
    const out = R.compose(Object.assign({}, base, {
        followed: [album("f1", "Mine", 2026)],
        explore: [album("x1", "Stranger", 2026), album("x2", "Held", 2026)]
    }));
    assert.ok(!ids(out).includes("yt:x1"), "an artist nobody holds is left out");
    assert.ok(ids(out).includes("yt:x2") && ids(out).includes("yt:f1"));
}

// a release in both lists shows once; played ones go; the limit holds
{
    const followed = [];
    for (let i = 0; i < 30; i++)
        followed.push(album("f" + i, "Mine", i % 2 ? 2026 : 2025));
    const have = R.haveKeys([
        { library: "yt", id: "f3", name: "other", artist: "Mine" },
        { library: "yt", id: "", name: "T5", artist: "Mine" },
        R.albumOfTrack({ library: "yt", albumId: "yt:f6", album: "x", artist: "Mine" })
    ], fold);
    const out = R.compose(Object.assign({}, base, {
        followed,
        explore: [album("f1", "Mine", 2026)],
        listened: a => R.has(have, a, fold),
        limit: 10
    }));
    assert.strictEqual(out.length, 10);
    assert.strictEqual(new Set(ids(out)).size, 10, "no repeats");
    assert.ok(!ids(out).some(id => ["yt:f3", "yt:f5", "yt:f6"].includes(id)), "albums played, kept or on a playlist go, by id and by title");
}

// this year's releases come before last year's on most runs, and the order differs between seeds
{
    const followed = [];
    for (let i = 0; i < 20; i++)
        followed.push(album("n" + i, "Mine", 2026), album("o" + i, "Mine", 2025));
    let leaning = 0;
    const orders = new Set();
    for (let seed = 1; seed <= 40; seed++) {
        const out = R.compose(Object.assign({}, base, { followed, explore: [], seed, limit: 40 }));
        const firstHalf = out.slice(0, 20).filter(e => e.item.year === 2026).length;
        leaning += firstHalf >= 14 ? 1 : 0;
        orders.add(ids(out).join());
    }
    assert.ok(leaning >= 36, "the first half is mostly this year's: " + leaning + " of 40");
    assert.ok(orders.size > 30, "the order isn't fixed");
}
// the app's shelf leads with its own and takes the service's releases it lacks, one album once
{
    const own = [album("a", "Mine", 2026)];
    const elsewhere = { type: "album", item: { library: "srv", id: "srv:z", rawId: "z", title: "Tb", artist: "Mine" } };
    const service = [album("a", "Mine", 2026), album("b", "Mine", 2026), album("c", "Mine", 2025)];
    assert.deepStrictEqual(ids(R.join(own.concat(elsewhere), service, fold, 10)), ["yt:a", "srv:z", "yt:c"]);
    assert.deepStrictEqual(ids(R.join([], service, fold, 2)), ["yt:a", "yt:b"]);
}
console.log("releases: ok");
