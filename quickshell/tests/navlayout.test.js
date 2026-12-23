// node quickshell/tests/navlayout.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "");
const N = new Function(read("NavLayout.js") + "; return { format, upgrade, navState, navLabelMode, foldIntoLibrary };")();
const Layouts = new Function(read("Layouts.js") + "; return { effective, defaultSurface, parseImport, sanitize, setNowPlaying, setSurface, setList, resetAll, pageOptions, version, looksFormat, maxZone, maxOverrides, playerLooks, groups, dict, kinds, isObject, copy, inst, cleanZone, cleanSurface, cleanListOptions, builtinOptions, diff };")();
const M = new Function("Layouts", read("LayoutMigrations.js").replace(/^\.import .*$/m, "") + "; return { migrate, needsMigration, extraTop };")(Layouts);
const L = Object.assign({}, Layouts, M);

const homeDefault = L.defaultSurface("home").zones.shelves;
const page = (target, extra) => Object.assign({ "key": "page:" + target, "kind": "page", "target": target, "label": "" }, extra);
const hidden = { "hidden": true };
const hiddenOff = { "hidden": false };
const layoutOf = (navigation, shelves) => Object.assign({ "version": 2, "navigation": navigation }, shelves ? { "surfaces": { "home": { "zones": { "shelves": shelves } } } } : {});
const up = (layout, old) => N.upgrade(layout, old ?? {}, homeDefault);
const shownOf = layout => layout.navigation.filter(e => e.hidden !== true).map(e => e.target);
const shelvesOf = layout => layout.surfaces?.home?.zones.shelves;
const typesOf = layout => shelvesOf(layout).map(s => s.type + (s.hidden ? "-" : ""));
const same = assert.deepStrictEqual;

let ran = 0;
const test = (name, fn) => {
    try {
        fn();
    } catch (e) {
        e.message = name + ": " + e.message;
        throw e;
    }
    ran++;
};

test("an untouched layout gets the new defaults", () => {
    for (const layout of [{ "version": 2 }, { "version": 2, "navigation": [] }])
        same(up(layout), Object.assign({}, layout, { "navigationFormat": 2 }));
});

test("the four list pages become Library in the place of the last one", () => {
    const layout = layoutOf(["home", "playlists", "favorites", "tracks", "albums", "artists", "history", "explore"].map(t => page(t)));
    const before = JSON.stringify(layout);
    const out = up(layout);
    same(shownOf(out), ["home", "favorites", "collection", "explore"]);
    same(out.navigation.length, 4);
    same(typesOf(out), homeDefault.map(s => s.type).concat("recentTracks"));
    same(L.effective(out).navigation.map(e => e.key), ["page:home", "page:favorites", "page:collection", "page:explore"]);
    same(JSON.stringify(layout), before, "the stored layout isn't changed in place");
    // the place is the last one's, wherever the others stand, and a hidden History adds nothing
    same(shownOf(up(layoutOf([page("artists"), page("tracks"), page("home"), page("albums"), page("favorites"), page("playlists"), page("explore"), page("history", hidden)]))), ["home", "favorites", "collection", "explore"]);
});

test("a hidden, renamed or missing one of the four keeps all four", () => {
    const four = ["tracks", "albums", "artists", "playlists"];
    const rows = [
        ["hidden", list => list.map(e => e.target === "albums" ? Object.assign({}, e, hidden) : e)],
        ["renamed", list => list.map(e => e.target === "playlists" ? Object.assign({}, e, { "label": "Lists" }) : e)],
        ["missing", list => list.filter(e => e.target !== "artists")],
        ["missing its key, so it never showed", list => list.map(e => e.target === "tracks" ? { "kind": "page", "target": "tracks" } : e)]
    ];
    for (const [name, change] of rows) {
        const list = change([page("home")].concat(four.map(t => page(t)), page("favorites")));
        same(up(layoutOf(list)).navigation, list, name);
        const off = list.concat(page("collection", hidden));
        same(up(layoutOf(off)).navigation, off, name + ", with Library turned off");
    }
});

test("a Library entry that was already shown keeps its place and name", () => {
    const four = ["tracks", "albums", "artists", "playlists"].map(t => page(t));
    const mine = page("collection", { "label": "Music", "color": "x" });
    same(up(layoutOf([page("home"), mine].concat(four, page("favorites")))).navigation, [page("home"), mine, page("favorites")]);
    const off = Object.assign({}, mine, hidden);
    same(up(layoutOf([page("home"), off].concat(four, page("favorites")))).navigation, [page("home"), Object.assign({}, mine, { "hidden": false }), page("favorites")]);
    same(up(layoutOf([page("home")].concat(four, page("favorites"), off))).navigation.map(e => e.target), ["home", "collection", "favorites"]);
});

test("History, Statistics and Genres move to Home only when they were shown", () => {
    const shelf = (type, extra) => Object.assign({ "id": type.toLowerCase(), "type": type, "options": {} }, extra);
    const home = [shelf("search"), shelf("playlists")];
    const rows = [
        ["all shown, in the list's order", [page("genres"), page("home"), page("stats"), page("history")], home, ["search", "playlists", "genreChips", "statistics", "recentTracks"]],
        ["hidden ones add nothing", [page("home"), page("genres", hidden), page("stats", hidden), page("history", hidden)], home, ["search", "playlists"]],
        ["not in the list", [page("home")], home, ["search", "playlists"]],
        ["the shelf is there", [page("home"), page("history")], [shelf("recentTracks"), shelf("search")], ["recentTracks", "search"]],
        ["the shelf is there, hidden", [page("home"), page("history")], [shelf("recentTracks", hidden), shelf("search")], ["recentTracks", "search"]],
        ["one of two is shown", [page("home"), page("history")], [shelf("recentTracks", hidden), shelf("recentTracks", { "id": "b" })], ["recentTracks-", "recentTracks"]],
        ["a shelf with a source is another one", [page("home"), page("genres")], [shelf("genreChips", { "options": { "source": "lib" } })], ["genreChips", "genreChips"]],
        ["a Home without shelves", [page("home"), page("stats")], [], ["statistics"]],
        ["no stored Home", [page("home"), page("stats")], undefined, homeDefault.map(s => s.type).concat("statistics")]
    ];
    for (const [name, navigation, shelves, wanted] of rows) {
        const out = up(layoutOf(navigation, shelves));
        same(typesOf(out), wanted, name);
        same(out.navigation.filter(e => ["history", "stats", "genres"].indexOf(e.target) >= 0), [], name);
        same(L.effective(out).surfaces.home.zones.shelves.map(s => s.type + (s.hidden ? "-" : "")), wanted, name + ", as Home reads it");
    }
    // nothing to add leaves a Home nobody changed on the defaults
    same(shelvesOf(up(layoutOf([page("home"), page("history", hidden)]))), undefined);
    // a pinned genre called like a page isn't that page
    same(up(layoutOf([page("home"), { "key": "genre:history", "kind": "genre", "target": "history" }])).navigation.length, 2);
});

test("Home is shown where the first moved page stood when it was hidden or missing", () => {
    const off = page("home", { "hidden": true, "label": "Start", "note": 1 });
    const on = Object.assign({}, off, { "hidden": false });
    const rows = [
        ["hidden, the start page stays", [off, page("favorites"), page("history")], [page("favorites"), on]],
        ["the first of several", [page("stats"), page("favorites"), off, page("history")], [on, page("favorites")]],
        ["a hidden one before it doesn't count", [page("stats", hidden), page("favorites"), page("genres"), page("explore"), off], [page("favorites"), on, page("explore")]],
        ["missing", [page("favorites"), page("genres")], [page("favorites"), page("home", { "hidden": false })]],
        ["shown, so it stays", [page("favorites"), page("history"), page("home")], [page("favorites"), page("home")]],
        ["nothing moved", [off, page("favorites"), page("history", hidden)], [off, page("favorites")]],
        ["only Search was shown, which the window decides about", [page("search"), off], [page("search"), on]]
    ];
    for (const [name, navigation, wanted] of rows)
        same(up(layoutOf(navigation)).navigation, wanted, name);
});

test("a full Home keeps every shelf and gets the new one", () => {
    const full = Array.from({ "length": 32 }, (_, i) => ({ "id": "s" + i, "type": "playlist", "options": { "source": "p" + i } }));
    const shown = L.effective(up(layoutOf([page("home"), page("history"), page("stats"), page("genres")], full))).surfaces.home.zones.shelves;
    same(shown.map(s => s.options.source ?? s.type), full.map(s => s.options.source).concat("recentTracks", "statistics", "genreChips"));
});

test("the upgrade keeps what it doesn't understand", () => {
    const strange = [page("podcasts", { "badge": 3 }), { "key": "device:a", "kind": "device", "target": "a", "label": "Amp", "since": [1, 2] }, "text", null];
    const layout = {
        "version": 2,
        "futureKey": { "deep": [1, { "a": null }] },
        "nowPlaying": { "ambient": true, "openPane": "queue" },
        "surfaces": {
            "bar": { "zones": { "left": [{ "type": "cover" }] }, "extra": true },
            "home": { "tint": "x", "zones": { "shelves": [{ "id": "w", "type": "weather", "city": "Bonn" }, 7], "footer": [{ "type": "clock" }] } }
        },
        "items": { "track": { "zones": {} } },
        "lists": { "defaults": { "album": { "lines": ["year"] }, "podcast": {} }, "overrides": { "album:l:1": { "group": "" } }, "other": 1 },
        "savedViews": [{ "id": "v" }],
        "navigation": strange.concat(["tracks", "albums", "artists", "playlists"].map(t => page(t)), page("favorites", { "label": "Loved", "note": "n" }), page("genres"))
    };
    const before = JSON.parse(JSON.stringify(layout));
    const out = up(layout, { "albumLayout": "sideBySide" });
    same(layout, before);
    for (const key of ["version", "futureKey", "nowPlaying", "items", "savedViews"])
        same(out[key], before[key], key);
    same(out.surfaces.bar, before.surfaces.bar);
    same(out.surfaces.home.tint, "x");
    same(out.surfaces.home.zones.footer, before.surfaces.home.zones.footer);
    same(shelvesOf(out).slice(0, 2), before.surfaces.home.zones.shelves);
    same(out.navigation.slice(0, 4), strange);
    same(out.navigation[5], before.navigation[8]);
    same(out.lists, { "defaults": { "album": { "lines": ["year"], "detailLayout": "sideBySide" }, "podcast": {} }, "overrides": before.lists.overrides, "other": 1 });
});

test("the upgrade runs once", () => {
    const once = up(layoutOf([page("home"), page("history")].concat(["tracks", "albums", "artists", "playlists"].map(t => page(t)))));
    assert.strictEqual(up(once), once);
    const again = L.setList(once, "navigation", once.navigation.concat(["tracks", "albums", "artists", "playlists"].map(t => page(t))));
    assert.strictEqual(up(again, { "albumLayout": "sideBySide" }), again);
    same(shownOf(again), ["home", "collection", "tracks", "albums", "artists", "playlists"]);
    // every writer keeps the mark, the one that starts over included
    for (const layout of [L.setNowPlaying(once, { "ambient": true }), L.resetAll(once), L.sanitize(once)])
        assert.strictEqual(up(layout), layout);
    // a newer version's mark isn't lowered, except in an export, which is in this version's form
    const newer = Object.assign({}, once, { "navigationFormat": 5 });
    same([L.setNowPlaying(newer, {}), L.setList(newer, "navigation", []), L.resetAll(newer), L.sanitize(newer)].map(l => l.navigationFormat), [5, 5, 5, 2]);
});

test("the order of both player and navigation upgrades doesn't matter", () => {
    const layout = Object.assign(layoutOf([page("home"), page("history")]), { "version": 7, "looksFormat": 1, "otherFormat": 9 });
    const out = up(layout);
    same([out.version, out.looksFormat, out.otherFormat, out.navigationFormat], [7, 1, 9, 2]);
    same(shownOf(out), ["home"]);
});

test("the navigation style, the rail's state and the bar's position", () => {
    const state = (navStyle, railExpanded, navBarPosition) => ({ "navStyle": navStyle, "railExpanded": railExpanded, "navBarPosition": navBarPosition });
    // style, what an older file's means, what it means in an upgraded file
    const rows = [
        ["railLabels", state("rail", true, null), state("rail", true, null)],
        ["rail", state("rail", false, null), state("rail", null, null)],
        ["bar", state("bar", null, "top"), state("bar", null, null)],
        ["auto", state("auto", null, null), state("auto", null, null)],
        ["orbit", state("orbit", null, null), state("orbit", null, null)],
        [undefined, state(undefined, null, null), state(undefined, null, null)]
    ];
    for (const [style, old, upgraded] of rows) {
        same(N.navState({ "navStyle": style, "layout": { "version": 2 } }), old, String(style));
        same(N.navState({ "navStyle": style }), old, style + " without a layout");
        same(N.navState({ "navStyle": style, "layout": { "version": 2, "navigationFormat": 2 } }), upgraded, style + " in an upgraded file");
    }
});

test("the old labels switch becomes a choice only while the new one is unset", () => {
    // file, what to set (null leaves the stored choice)
    const rows = [
        [{ "navLabels": true }, "labels"],
        [{ "navLabels": false }, null],
        [{}, null],
        [{ "navLabels": "yes" }, null],
        [{ "navLabels": true, "navLabelMode": "icons" }, null],
        [{ "navLabels": true, "navLabelMode": "auto" }, null],
        [{ "navLabels": true, "navLabelMode": "other" }, "labels"]
    ];
    for (const [file, wanted] of rows)
        same(N.navLabelMode(file), wanted, JSON.stringify(file));
    same(N.navLabelMode(null), null, "no file");
});

test("entries fold into Library when they don't fit", () => {
    const all = ["tracks", "albums", "artists", "playlists"];
    const library = page("collection", { "label": "Music", "color": "x" });
    const added = page("collection", hiddenOff);
    const pinned = { "key": "playlist:l:1", "kind": "playlist", "target": "l:1", "label": "Mix" };
    const others = [page("search"), page("explore"), pinned, { "key": "library:l", "kind": "library", "target": "l", "label": "" }, { "key": "view:v", "kind": "view", "target": "v", "label": "" }, { "key": "genre:tracks", "kind": "genre", "target": "tracks", "label": "" }, { "key": "settings", "kind": "settings", "target": "" }];
    // name, entries, Library's shown tabs, what is left
    const rows = [
        ["Library is shown and keeps its place and name", [page("home"), page("tracks"), library, page("albums")], all, [page("home"), library]],
        ["one page is enough with Library shown", [page("home"), library, page("artists")], all, [page("home"), library]],
        ["Library is missing and takes the place of the first", [page("home"), page("albums"), page("favorites"), page("tracks")], all, [page("home"), added, page("favorites")]],
        ["Library is hidden and comes back with its name", [page("home"), page("albums"), page("tracks"), Object.assign({}, library, hidden)], all, [page("home"), Object.assign({}, library, hiddenOff)]],
        ["a renamed page leaves too", [page("tracks", { "label": "Songs" }), page("albums"), page("home")], all, [added, page("home")]],
        ["a page whose tab is hidden stays", [page("home"), page("tracks"), page("albums"), page("playlists")], ["playlists", "tracks"], [page("home"), added, page("albums")]],
        ["everything else stays in its order", [page("home"), page("tracks"), page("favorites")].concat(others, page("playlists")), all, [page("home"), added, page("favorites")].concat(others)]
    ];
    for (const [name, entries, tabs, wanted] of rows) {
        const before = JSON.stringify(entries);
        same(N.foldIntoLibrary(entries, tabs), wanted, name);
        same(JSON.stringify(entries), before, name + ", the input unchanged");
    }
    const unchanged = [
        ["one page without Library would only swap", [page("home"), page("tracks")], all],
        ["a hidden page doesn't count", [page("home"), page("tracks"), page("albums", hidden)], all],
        ["nothing to fold", [page("home"), library].concat(others), all],
        ["no tab is shown", [library, page("tracks"), pinned], [""]],
        ["no entries", [], all]
    ];
    for (const [name, entries, tabs] of unchanged)
        assert.strictEqual(N.foldIntoLibrary(entries, tabs), entries, name);
    const folded = N.foldIntoLibrary(rows[2][1], all);
    assert.strictEqual(N.foldIntoLibrary(folded, all), folded, "folding twice changes nothing more");
});

test("an album page side by side stays so", () => {
    const layoutAfter = (layout, albumLayout) => L.pageOptions(L.effective(up(layout, { "albumLayout": albumLayout })), "album", "l:1").detailLayout;
    const own = { "version": 2, "lists": { "defaults": { "album": { "detailLayout": "stacked" } } } };
    same([layoutAfter({ "version": 2 }, "sideBySide"), layoutAfter({ "version": 2 }, "stacked"), layoutAfter({ "version": 2 }, 3), layoutAfter(own, "sideBySide")], ["sideBySide", "stacked", "stacked", "stacked"]);
    assert.strictEqual(up({ "version": 2 }, { "albumLayout": "stacked" }).lists, undefined);
    same(L.pageOptions(L.effective(up({ "version": 2 }, { "albumLayout": "sideBySide" })), "playlist", "l:1").detailLayout, "stacked");
});

test("a file from before the layout object is upgraded too", () => {
    const raw = { "albumLayout": "sideBySide", "navStyle": "bar", "navigation": [page("home"), page("history")], "homeShelves": [{ "id": "a", "source": { "type": "recentlyAdded" } }] };
    assert.ok(L.needsMigration(raw));
    const out = up(L.migrate(raw), raw);
    same(shownOf(out), ["home"]);
    same(typesOf(out), ["search", "recentlyAdded", "recentTracks"]);
    same(L.extraTop(raw).albumLayout, "sideBySide", "the retired key stays in the file");
});

test("an imported old layout is upgraded, an exported one isn't upgraded again", () => {
    const prepare = raw => up(raw);
    const old = layoutOf([page("home"), page("history")].concat(["tracks", "albums", "artists", "playlists"].map(t => page(t))));
    const imported = L.parseImport(JSON.stringify(old), prepare).layout;
    same(shownOf(imported), ["home", "collection"]);
    same(typesOf(imported).pop(), "recentTracks");
    const again = L.setList(imported, "navigation", [page("tracks"), page("albums"), page("artists"), page("playlists")]);
    same(shownOf(L.parseImport(JSON.stringify(L.sanitize(again)), prepare).layout), ["tracks", "albums", "artists", "playlists"]);
    // nothing in a broken file stops the import
    for (const bad of [{ "version": 2, "navigation": 4, "surfaces": [], "lists": "x" }, { "version": 2, "navigation": [null, [], { "kind": "page" }, page("history")], "surfaces": { "home": { "zones": 3 } }, "lists": [] }])
        same(L.parseImport(JSON.stringify(bad), prepare).problem, "");
});

console.log("navlayout: " + ran + " ok");
