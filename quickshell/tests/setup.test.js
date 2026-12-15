// node quickshell/tests/setup.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/Setup.js"), "utf8").replace(".pragma library", "");
const S = new Function(source + "; return { steps, wanted, reachable, styleOf, stylePatch, pageCap, shownPages, pagesLeft, shelfLook, syncList };")();

assert.deepStrictEqual(S.steps, ["libraries", "pages", "appearance", "dependencies", "playback"]);

// wanted: only a loaded, empty list opens the setup
for (const [loaded, count, want] of [[false, 0, false], [false, 3, false], [true, 0, true], [true, 1, false]])
    assert.strictEqual(S.wanted(loaded, count), want, `wanted ${loaded} ${count}`);

// reachable: Back always, forward only with a library, never the current step or out of range
for (const [from, to, count, want] of [
    [0, 1, 0, false], [0, 1, 1, true], [0, 4, 2, true], [0, 4, 0, false],
    [3, 1, 0, true], [4, 0, 0, true], [2, 2, 5, false],
    [-1, 1, 1, false], [0, 5, 1, false], [2, -1, 1, false], [5, 0, 1, false]
])
    assert.strictEqual(S.reachable(from, to, count), want, `reachable ${from} ${to} ${count}`);

// styleOf: the stored shapes
const none = {};
for (const [args, want] of [
    [[false, true, none, "dark"], { style: "custom", mode: "dark" }],
    [[false, false, { colors: "shell" }, "light"], { style: "custom", mode: "light" }],
    [[false, true, none, "bogus"], { style: "custom", mode: "auto" }],
    [[true, true, none, "dark"], { style: "shell", mode: "auto" }],
    [[true, true, { colors: "custom", mode: "custom" }, "light"], { style: "shell", mode: "auto" }],
    [[true, false, { colors: "shell", mode: "shell" }, "light"], { style: "shell", mode: "auto" }],
    [[true, false, { colors: "shell", mode: "custom" }, "light"], { style: "shell", mode: "light" }],
    [[true, false, { colors: "custom", mode: "custom" }, "dark"], { style: "custom", mode: "dark" }],
    [[true, false, none, "dark"], { style: "custom", mode: "dark" }],
    [[true, false, { colors: "shell", mode: "custom" }, "bogus"], { style: "shell", mode: "auto" }]
])
    assert.deepStrictEqual(S.styleOf(...args), want, JSON.stringify(args));

// stylePatch
const groupsOf = colors => ({ colors, mode: "custom", font: "shell", transparency: "shell", motion: "shell" });
for (const [args, want] of [
    [[false, "custom", "light", "stock"], { themeMode: "light" }],
    [[true, "shell", "auto", "stock"], { followShell: true }],
    [[true, "shell", "dark", ""], { followShell: false, styleGroups: groupsOf("shell"), themeMode: "dark" }],
    [[true, "custom", "light", "seed"], { followShell: false, styleGroups: groupsOf("custom"), themeMode: "light" }],
    [[true, "custom", "auto", ""], { followShell: false, styleGroups: groupsOf("custom"), themeMode: "auto", colorScheme: "stock" }]
])
    assert.deepStrictEqual(S.stylePatch(...args), want, JSON.stringify(args));

// round trip: what a choice writes reads back as the same choice
for (const detected of [true, false])
    for (const style of ["shell", "custom"])
        for (const mode of ["auto", "light", "dark"]) {
            if (!detected && style === "shell")
                continue;
            const patch = S.stylePatch(detected, style, mode, "seed");
            const follow = patch.followShell !== undefined ? patch.followShell : true;
            const back = S.styleOf(detected, follow, patch.styleGroups || {}, patch.themeMode || "auto");
            assert.deepStrictEqual(back, { style, mode }, JSON.stringify([detected, style, mode]));
        }

// the Interface step's cap counts the pages that are on, the locked Search among them, and never the unavailable
const page = (target, hidden) => ({ kind: "page", target, hidden });
const entries = [page("home", false), page("tracks", true), page("search", true), page("explore", false), { kind: "playlist", target: "p1", hidden: false }];
for (const [available, locked, want] of [
    [() => true, () => false, 2],
    [t => t !== "explore", () => false, 1],
    [() => true, t => t === "search", 3]
])
    assert.strictEqual(S.shownPages(entries, available, locked), want);
assert.strictEqual(S.pageCap, 7);
// at the cap or above it nothing more can be turned on, and the true count stays whole
for (const [shown, left] of [[0, 7], [6, 1], [7, 0], [8, 0], [12, 0]])
    assert.strictEqual(S.pagesLeft(shown), left, `pagesLeft ${shown}`);

// how a shelf draws in the miniature: from its layout and columns, the type only for the special shelves
const shelf = (type, layout, columns) => ({ type, options: { layout, columns } });
for (const [item, want] of [
    [shelf("search"), "search"], [shelf("continue", "carousel"), "card"], [shelf("genreChips", "grid"), "chips"], [shelf("speedDial", "grid"), "tiles"],
    [shelf("favoriteTracks", "list"), "rows"], [shelf("recentlyAdded", "list", "auto"), "rows2"], [shelf("recentlyAdded", "list", "one"), "rows"],
    [shelf("mostPlayed", "ranked"), "ranked"], [shelf("serviceShelf", "lead"), "lead"], [shelf("randomAlbums", "grid"), "grid"],
    [shelf("playlists", "carousel"), "tiles"], [shelf("serviceShelf", "carousel"), "tiles"], [{ type: "playlist" }, "tiles"], [shelf("nonsense", "nonsense"), "tiles"]
])
    assert.strictEqual(S.shelfLook(item), want, JSON.stringify(item));

// syncList turns a list model into the wanted keyed items with the fewest edits: kept rows stay, a switched on
// row goes to its place, a reorder moves instead of rebuilding
class FakeModel {
    constructor(items) { this.rows = items.slice(); this.log = []; }
    get count() { return this.rows.length; }
    get(i) { return this.rows[i]; }
    set(i, o) { this.rows[i] = o; this.log.push(["set", i]); }
    insert(i, o) { this.rows.splice(i, 0, o); this.log.push(["insert", o.key]); }
    remove(i) { this.log.push(["remove", this.rows[i].key]); this.rows.splice(i, 1); }
    move(from, to) { this.rows.splice(to, 0, this.rows.splice(from, 1)[0]); this.log.push(["move", this.rows[to].key]); }
}
const k = (...keys) => keys.map(key => ({ key, label: key }));
const keysOf = m => m.rows.map(r => r.key).join("");
for (const [from, to, edits] of [
    ["abc", "abc", []],
    ["abc", "ac", [["remove", "b"]]],
    ["ac", "abc", [["insert", "b"]]],
    ["abc", "bca", [["move", "b"], ["move", "c"]]],
    ["abc", "cba", [["move", "c"], ["move", "b"]]],
    ["aab", "ab", [["remove", "a"]]],
    ["abab", "ab", [["remove", "b"], ["remove", "a"]]],
    ["ab", "aab", [["insert", "a"]]],
    ["", "ab", [["insert", "a"], ["insert", "b"]]],
    ["ab", "", [["remove", "b"], ["remove", "a"]]],
    ["abc", "xbz", [["remove", "c"], ["remove", "a"], ["insert", "x"], ["insert", "z"]]]
]) {
    const m = new FakeModel(k(...from));
    S.syncList(m, k(...to));
    assert.strictEqual(keysOf(m), to, `syncList ${from} -> ${to}`);
    assert.deepStrictEqual(m.log.filter(e => e[0] !== "set"), edits, `syncList edits ${from} -> ${to}`);
}
// a changed field of a kept row is written
{
    const m = new FakeModel(k("a", "b"));
    S.syncList(m, [{ key: "a", label: "a" }, { key: "b", label: "B" }]);
    assert.strictEqual(m.rows[1].label, "B");
    assert.deepStrictEqual(m.log, [["set", 1]]);
}
