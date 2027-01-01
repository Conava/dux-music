// node quickshell/tests/serviceoffer.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "").replace(/^\.import .*$/m, "");
const L = new Function(read("Layouts.js") + "; return { effective, serviceShelf, suggestedShelf, inst, defaultSurface };")();
const O = new Function("Layouts", read("ServiceOffer.js") + "; return { mainly, rows, pick, touch, adopt, entry, apply, holdsService };")(L);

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
const setup = { "setup": true };
const touched = (patch, key, on) => {
    const list = O.rows(cfg(patch));
    return O.rows(cfg(Object.assign({}, patch, O.touch(list, { "picks": null, "off": {} }, key, on))));
};
{
    // after adding the source: what Home shows already stays, with its style and place
    const styled = home.map(s => s.options.shelf === "mixes" ? Object.assign({}, s, { "options": Object.assign({}, s.options, { "layout": "grid" }) }) : s);
    const kept = O.apply(styled, O.rows(cfg({})), "yt");
    assert.deepStrictEqual(kept.filter(s => s.options.shelf !== "feed"), styled, "an existing install's shelves stay");
    assert.deepStrictEqual(kept.map(name).slice(0, 3), ["search", "continue", "feed"], "under Continue listening");

    // the setup may leave out what the feed shelf holds, and brings it back
    const on = O.apply(home, O.rows(cfg({})), "yt", setup);
    assert.ok(on.map(name).includes("!mixes") && on.map(name).includes("!newReleases"), "what it holds is hidden");
    const own = O.apply(home.filter(s => s.options.shelf !== "mixes"), O.rows(cfg({ "feed": false })), "yt", setup);
    const added = own.filter(s => s.options.shelf === "mixes").map(s => s.id);
    assert.ok(!O.apply(own, O.rows(cfg({})), "yt", Object.assign({ "own": added }, setup)).some(s => s.options.shelf === "mixes"), "one the setup added goes");
    const off = O.apply(on, touched({}, "feed", false), "yt", setup);
    assert.deepStrictEqual(off.map(name), home.map(name), "switched off, Home is as before");
    const grid = home.map(s => s.options.shelf === "mixes" ? Object.assign({}, s, { "options": Object.assign({}, s.options, { "layout": "grid" }) }) : s);
    const held = O.apply(grid, O.rows(cfg({})), "yt", setup);
    assert.deepStrictEqual(O.apply(held, touched({}, "feed", false), "yt", setup).filter(s => s.options.shelf !== "feed"), grid, "with its style");

    const hidden = home.concat([Object.assign(L.serviceShelf("service-feed", "feed"), { "hidden": true })]);
    assert.deepStrictEqual(O.apply(hidden, O.rows(cfg({ "before": "hidden" })), "yt"), hidden, "a hidden one isn't shown again");
}
{
    const on = O.apply(home, O.rows(cfg({ "account": false })), "yt");
    assert.deepStrictEqual(on.map(name).slice(0, 7), ["search", "continue", "new-releases", "trending", "song-mixes", "today-s-biggest-hits", "throwback"]);
    assert.deepStrictEqual(on.slice(2, 5).map(s => s.options.source), ["yt", "yt", "yt"]);
    assert.ok(on.map(name).includes("mixes"), "shelves not offered are left alone");

    // off because of the counts only: nothing of the user's goes
    const many = O.rows(cfg({ "account": false, "mainly": false }));
    assert.deepStrictEqual(O.apply(on, many, "yt"), on, "an untouched switch removes nothing");
    assert.deepStrictEqual(O.apply(on, many, "yt", setup), on);
    // the setup takes back what it added itself
    const added = on.filter(s => !home.some(h => h.id === s.id)).map(s => s.id);
    assert.deepStrictEqual(O.apply(on, many, "yt", { "setup": true, "own": added }), home);
    // turned off by hand
    const off = O.apply(on, touched({ "account": false }, "trending", false), "yt");
    assert.deepStrictEqual(on.map(name).filter(n => off.map(name).indexOf(n) < 0), ["trending"]);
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

// a shelf removed or added by hand moves its switch
{
    const list = O.rows(cfg({ "account": false }));
    const on = O.apply(home, list, "yt");
    const trimmed = on.filter(s => name(s) !== "throwback");
    const got = O.adopt(list, trimmed, "yt");
    assert.deepStrictEqual([got.feed, got.picks.throwback, got.picks["feed:throwback"], got.picks["new-releases"]], [false, undefined, false, true]);
    const held = O.rows(cfg({ "account": false, "feed": true }));
    assert.strictEqual(O.adopt(held, O.apply(on, held, "yt", setup), "yt").picks.trending, true, "a greyed switch keeps its state");
}

console.log("serviceoffer: ok");
