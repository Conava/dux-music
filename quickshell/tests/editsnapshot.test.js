// node quickshell/tests/editsnapshot.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const load = (file, names) => new Function(fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "") + "; return { " + names + " };")();
const S = load("EditSnapshot.js", "restore, changed");
const L = load("Layouts.js", "setPageOptions, setKindDefault, resetKindDefault, setItem, setSurface, setList, setNowPlaying, effective, kindDefault");

const options = (layout, kind, patch) => Object.assign({}, L.kindDefault(L.effective(layout), kind), patch);
const home = {
    "zones": {
        "shelves": [{
                "id": "a",
                "type": "recentlyAdded",
                "hidden": false,
                "options": {}
            }]
    }
};
const view = (name) => [{
        "id": "v1",
        "name": name,
        "type": "albums",
        "options": {}
    }];
const entry = (target) => [{
        "kind": "page",
        "target": target
    }];

// a layout that already holds something in every part
let full = L.setSurface({}, "home", home);
full = L.setPageOptions(full, "album", "lib:1", options(full, "album", { "lines": ["year"] }));
full = L.setKindDefault(full, "tracks", options(full, "tracks", { "layout": "compact" }));
full = L.setItem(full, "track", { "contextSameAsMenu": false });
full = L.setList(full, "savedViews", view("Mine"));
full = L.setList(full, "navigation", entry("home"));
full = L.setNowPlaying(full, { "background": "blur" });
full.ownKey = { "kept": true };

// Cancel puts back only what Edit page changes
const edits = [
    ["home", l => L.setSurface(l, "home", { "zones": { "shelves": [] } })],
    ["a page's own list options", l => L.setPageOptions(l, "album", "lib:1", options(l, "album", { "lines": ["genre"] }))],
    ["a kind's list options", l => L.setKindDefault(l, "tracks", options(l, "tracks", { "layout": "list", "rules": { "match": "all", "list": [{ "field": "title", "op": "contains", "value": "x" }] } }))],
    ["options back to the defaults", l => L.resetKindDefault(l, "tracks")],
    ["rows and menus", l => L.setItem(l, "track", { "zones": { "hover": [] } })],
    ["custom pages", l => L.setList(l, "savedViews", view("Renamed"))],
    ["no custom pages left", l => L.setList(l, "savedViews", [])],
    ["navigation", l => L.setList(l, "navigation", entry("albums"))]
];
for (const [name, before] of [["a full layout", full], ["a fresh layout", {}]]) {
    const frozen = JSON.stringify(before);
    for (const [what, edit] of edits) {
        const edited = edit(before);
        const back = S.restore(edited, before);
        for (const key of ["items", "lists", "savedViews", "navigation", "surfaces"])
            assert.deepStrictEqual(back[key], before[key], name + ": " + what + " restores " + key);
    }
    assert.strictEqual(JSON.stringify(before), frozen, name + " stays as it was");
}

// what was set meanwhile elsewhere stays
let mixed = L.setKindDefault(full, "tracks", options(full, "tracks", { "layout": "list" }));
mixed = L.setNowPlaying(mixed, { "background": "plain", "style": "m3e" });
mixed = L.setSurface(mixed, "bar", { "zones": { "right": [] } });
mixed.newKey = 1;
const back = S.restore(mixed, full);
assert.deepStrictEqual(back.lists, full.lists);
assert.deepStrictEqual(back.surfaces.home, full.surfaces.home);
assert.deepStrictEqual(back.surfaces.bar, mixed.surfaces.bar);
assert.deepStrictEqual(back.nowPlaying, mixed.nowPlaying);
assert.strictEqual(back.newKey, 1);
assert.deepStrictEqual(S.restore(L.setSurface(L.setSurface({}, "home", home), "bar", { "zones": { "right": [] } }), {}).surfaces.home, undefined);

// nothing to undo hands back the same object: untouched, or only things Edit page doesn't change
assert.strictEqual(S.restore(full, full), full);
const playing = L.setNowPlaying(full, { "background": "plain" });
assert.strictEqual(S.restore(playing, full), playing);
// an equal layout read again from the file is no change, whatever the order of its keys
const reversed = v => Array.isArray(v) ? v.map(reversed) : v && typeof v === "object" ? Object.fromEntries(Object.entries(v).reverse().map(([k, x]) => [k, reversed(x)])) : v;
const reread = reversed(full);
assert.strictEqual(S.changed(reread, full), false);
assert.strictEqual(S.changed(L.setList(reread, "navigation", entry("albums")), full), true);
// a change taken back by hand leaves empty containers behind, which is no difference
const tried = L.setKindDefault(L.setKindDefault({}, "tracks", options({}, "tracks", { "layout": "compact" })), "tracks", options({}, "tracks", {}));
assert.strictEqual(S.restore(tried, {}), tried);

console.log("editsnapshot: ok");
