// node quickshell/tests/serviceoffer.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "").replace(/^\.import .*$/m, "");
const L = new Function(read("Layouts.js") + "; return { effective, serviceShelf, suggestedShelf, inst, defaultSurface };")();
const O = new Function("Layouts", read("ServiceOffer.js") + "; return { mainly, rows, pick, touch, entry, apply, holdsService, setupShelves, setupKeys, pageShown, touches };")(L);

const source = (kind, trackCount, patch) => Object.assign({ "kind": kind, "enabled": true, "capabilities": ["scan"], "scanning": false, "lastScan": 1, "trackCount": trackCount }, patch);
const yt = source("ytmusic", 5000);

// whether the service is where the music is
for (const [name, others, want] of [
    ["no other source", [], true],
    ["99 tracks", [source("local", 99)], true],
    ["100 tracks", [source("local", 100)], false],
    ["two small sources", [source("local", 60), source("subsonic", 40)], false],
    ["still scanning", [source("local", 3, { "scanning": true })], false],
    ["never synced", [source("jellyfin", 0, { "lastScan": 0 })], false],
    ["turned off", [source("local", 900, { "enabled": false })], true]
])
    assert.strictEqual(O.mainly([yt].concat(others), "ytmusic"), want, name);

const cfg = patch => Object.assign({ "account": true, "feedOffered": true, "mainly": true, "feed": null, "before": "absent", "picks": null }, patch);
const state = list => list.map(r => (r.included ? "~" : r.on ? "+" : "-") + r.key);
const signedOut = ["new-releases", "trending", "feed:song-mixes", "feed:today-s-biggest-hits", "feed:throwback"];

for (const [name, patch, want] of [
    ["mainly the service", {}, ["+feed", "~mixes", "~releases"]],
    ["other music", { "mainly": false }, ["-feed", "+mixes", "+releases"]],
    ["switched on by hand", { "mainly": false, "feed": true }, ["+feed", "~mixes", "~releases"]],
    ["switched off by hand", { "feed": false }, ["-feed", "+mixes", "+releases"]],
    ["on Home already", { "mainly": false, "before": "shown" }, ["+feed", "~mixes", "~releases"]],
    ["hidden on Home", { "before": "hidden" }, ["-feed", "+mixes", "+releases"]],
    ["signed out, mainly the service", { "account": false }, ["-feed"].concat(signedOut.map(k => "+" + k))],
    ["signed out, other music", { "account": false, "mainly": false }, ["-feed"].concat(signedOut.map(k => "-" + k))],
    ["signed out with the feed asked for", { "account": false, "feed": true }, ["+feed"].concat(signedOut.map(k => "~" + k))]
])
    assert.deepStrictEqual(state(O.rows(cfg(patch))), want, name);

// a touched switch holds the others where they are, and the feed switch brings them back as they were
{
    const first = O.rows(cfg({ "account": false }));
    const picks = O.pick(first, null, "trending", false);
    assert.deepStrictEqual(state(O.rows(cfg({ "account": false, "picks": picks, "mainly": false }))), ["-feed", "+new-releases", "-trending", "+feed:song-mixes", "+feed:today-s-biggest-hits", "+feed:throwback"]);
    const held = O.rows(cfg({ "account": false, "picks": picks, "feed": true }));
    assert.deepStrictEqual(O.pick(held, picks, "trending", false), picks, "greyed switches keep their own state");
}

// the source's page
for (const [name, args, want] of [
    ["without the feed shelf", [false, true, null], { "on": true, "pin": true }],
    ["off by default with it, and nothing is unpinned", [true, true, null], { "on": false, "pin": null }],
    ["asked for", [true, true, true], { "on": true, "pin": true }],
    ["switched off by hand", [true, true, false], { "on": false, "pin": false }],
    ["a choice made while it was on is kept", [false, true, false], { "on": false, "pin": false }],
    ["own choice comes back", [false, false, null], { "on": false, "pin": false }]
])
    assert.deepStrictEqual(O.entry(...args), want, name);

// a touch on any switch holds the feed switch where it stands, whatever a scan finds afterwards
{
    const first = O.rows(cfg({ "mainly": false }));
    const choice = O.touch(first, { "picks": null, "off": {} }, "mixes", false);
    assert.deepStrictEqual(state(O.rows(cfg(Object.assign({}, choice, { "mainly": true })))), ["-feed", "-mixes", "+releases"]);
    assert.deepStrictEqual(O.touch(O.rows(cfg(choice)), choice, "mixes", true).off, {}, "on again is not turned off");
}

// writing the switches to Home
const home = L.effective({}).surfaces.home.zones.shelves;
const name = s => (s.hidden ? "!" : "") + (s.options.feed ?? s.options.shelf ?? s.type);
const touched = (patch, key, on) => {
    const list = O.rows(cfg(patch));
    return O.rows(cfg(Object.assign({}, patch, O.touch(list, { "picks": null, "off": {} }, key, on))));
};
{
    // what Home holds stays as stored, with or without the feed shelf
    const on = O.apply(home, O.rows(cfg({})), "yt");
    assert.deepStrictEqual(on.filter(s => s.options.shelf !== "feed"), home);
    assert.deepStrictEqual(on.map(name).slice(0, 3), ["search", "continue", "feed"], "under Continue listening");
    assert.deepStrictEqual(O.apply(on, touched({}, "feed", false), "yt"), home);

    const hidden = home.concat([Object.assign(L.serviceShelf("service-feed", "feed"), { "hidden": true })]);
    assert.deepStrictEqual(O.apply(hidden, O.rows(cfg({ "before": "hidden" })), "yt"), hidden, "a hidden one isn't shown again");
}
{
    const on = O.apply(home, O.rows(cfg({ "account": false })), "yt");
    assert.deepStrictEqual(on.map(name).slice(0, 7), ["search", "continue", "new-releases", "trending", "song-mixes", "today-s-biggest-hits", "throwback"]);
    assert.deepStrictEqual(on.slice(2, 5).map(s => s.options.source), ["yt", "yt", "yt"]);
    assert.deepStrictEqual(O.apply(on, O.rows(cfg({ "account": false, "mainly": false })), "yt"), on, "an untouched switch removes nothing");
    const off = O.apply(on, touched({ "account": false }, "trending", false), "yt");
    assert.deepStrictEqual(on.map(name).filter(n => off.map(name).indexOf(n) < 0), ["trending"]);
}

// the setup writes its preselection as ordinary shelves and takes back only those
{
    const keys = (account, mainly) => O.setupKeys(account, true, mainly);
    const first = O.setupShelves(home, ["feed"], "yt", [], ["yt"]);
    assert.deepStrictEqual(first.shelves.map(name).slice(0, 3), ["search", "continue", "feed"]);
    assert.deepStrictEqual(first.shelves.filter(s => s.options.shelf !== "feed"), home, "nothing else changes");
    assert.deepStrictEqual(O.setupShelves(first.shelves, [], "yt", first.added, ["yt"]), { "shelves": home, "added": [] }, "more music turned up");
    assert.deepStrictEqual(O.setupShelves(first.shelves, [], "yt", [], ["yt"]).shelves, first.shelves, "one that was there stays");
    const hidden = home.concat([Object.assign(L.serviceShelf("service-feed", "feed"), { "hidden": true })]);
    assert.deepStrictEqual(O.setupShelves(hidden, ["feed"], "yt", [], ["yt"]).shelves, hidden, "a hidden one stays hidden");

    const out = O.setupShelves(home, keys(false, true), "yt", [], ["yt"]);
    assert.deepStrictEqual(out.shelves.map(name).slice(2, 7), ["new-releases", "trending", "song-mixes", "today-s-biggest-hits", "throwback"]);
    assert.strictEqual(out.added.length, 5);
    assert.deepStrictEqual([keys(true, true), keys(true, false), keys(false, false), O.setupKeys(true, false, true)], [["feed"], [], [], []]);
}

// the source's page in the setup: left out beside the feed shelf until it was added or removed by hand
for (const [feed, choice, want] of [[true, null, false], [false, null, true], [true, true, true], [false, false, false]])
    assert.strictEqual(O.pageShown(feed, choice), want, [feed, choice].join(" "));

// what counts as a change to the service's rows
{
    const yes = id => id.startsWith("y");
    const changed = (a, b) => O.touches(a.map(id => ({ "id": id })), b.map(id => ({ "id": id })), s => yes(s.id));
    assert.strictEqual(changed(["a", "y1", "b"], ["y1", "b"]), false, "another row removed");
    assert.strictEqual(changed(["a", "y1"], ["a", "y1", "b"]), false, "another row added");
    assert.strictEqual(changed(["a", "y1"], ["a"]), true, "removed");
    assert.strictEqual(changed(["a"], ["a", "y1"]), true, "added");
    assert.strictEqual(changed(["a", "y1", "b"], ["y1", "a", "b"]), true, "moved");
    assert.strictEqual(changed(["a", "b", "y1"], ["b", "a", "y1"]), false, "others moved among themselves");
}

// shelves of a source that is gone are taken over where they stand; another source's are its own
{
    const stale = (source, shelf) => {
        const s = L.serviceShelf("mine-" + shelf, shelf);
        s.options.source = source;
        s.options.layout = "grid";
        return s;
    };
    const signedOutRows = O.rows(cfg({ "account": false }));
    for (const source of ["gone", ""]) {
        const got = O.apply([home[0], stale(source, "trending")], signedOutRows, "yt", { "libraries": ["yt"] });
        const trending = got.filter(s => s.options.shelf === "trending");
        assert.deepStrictEqual(trending.map(s => [s.id, s.options.source, s.options.layout]), [["mine-trending", "yt", "grid"]], "source " + source);
    }
    const other = O.apply([stale("other", "trending")], signedOutRows, "yt", { "libraries": ["yt", "other"] });
    assert.deepStrictEqual(other.filter(s => s.options.shelf === "trending").map(s => s.options.source).sort(), ["other", "yt"]);

    assert.deepStrictEqual(["yt", "", "gone"].map(source => O.holdsService(stale(source, "trending"), "trending", "yt", true)), [true, false, false]);
    assert.strictEqual(O.holdsService(stale("", "mixes"), "mixes", "yt", false), true, "\"\" follows the account");
}

console.log("serviceoffer: ok");
