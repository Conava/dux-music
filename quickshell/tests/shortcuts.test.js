// node quickshell/tests/shortcuts.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/Shortcuts.js"), "utf8").replace(".pragma library", "");
const S = new Function(source + "; return { actions, resolve, problem, change, clear, isPlain, isCursorKey, editsText };")();

const defaults = S.resolve({});
assert.deepStrictEqual(defaults, {
    playPause: "Space", seekBack: "Left", seekForward: "Right", previous: "Ctrl+Left", next: "Ctrl+Right",
    volumeUp: "", volumeDown: "", shuffle: "", repeat: "", favorite: "",
    fullView: "F", miniPlayer: "Ctrl+M", settings: "Ctrl+,", back: "Alt+Left", forward: "Alt+Right",
    searchPage: "Ctrl+F", searchAll: "Ctrl+Shift+F"
});
const bound = stored => S.resolve(stored);
const over = changes => Object.assign({}, defaults, changes);

// stored map, what differs from the defaults
const reading = [
    ["the two keys changed by an earlier version", { searchPage: "Ctrl+K", searchAll: "F3" }, { searchPage: "Ctrl+K", searchAll: "F3" }],
    ["removed", { playPause: "" }, { playPause: "" }],
    ["not a string", { playPause: 7, next: null }, {}],
    ["not a combination", { playPause: "Hyper+X", next: "Ctrl+K, Ctrl+B", previous: "Ctrl+Nothing", fullView: "Ctrl+\u0007" }, {}],
    ["too long", { playPause: "Ctrl+".repeat(20) + "A" }, {}],
    ["plain key for a search", { searchPage: "G", searchAll: "Shift+G" }, {}],
    ["a fixed key", { playPause: "Ctrl+Space", next: "Del", fullView: "Ctrl+A", previous: "Escape" }, {}],
    ["two equal ones keep the first", { volumeUp: "K", volumeDown: "K" }, { volumeUp: "K" }],
    ["equal whatever the order and case", { volumeUp: "Ctrl+Shift+k", volumeDown: "Shift+Ctrl+K" }, { volumeUp: "Ctrl+Shift+k" }],
    ["a changed key beats another action's default", { searchPage: "Ctrl+M" }, { searchPage: "Ctrl+M", miniPlayer: "" }],
    ["a default taken over is free for its old owner to lose", { playPause: "F" }, { playPause: "F", fullView: "" }],
    ["the second of two equal ones falls back to its default", { playPause: "K", seekBack: "K" }, { playPause: "K" }],
    ["umlauts and the eszett", { volumeUp: "Ä", volumeDown: "ß", shuffle: "Ctrl+Ö" }, { volumeUp: "Ä", volumeDown: "ß", shuffle: "Ctrl+Ö" }],
    ["Ctrl+F stays with the searches", { searchPage: "F3", volumeUp: "Ctrl+F" }, { searchPage: "F3" }],
    ["plus as the key", { volumeUp: "Ctrl++" }, { volumeUp: "Ctrl++" }]
];
for (const [name, stored, changes] of reading)
    assert.deepStrictEqual(bound(stored), over(changes), name);
for (const damaged of [null, undefined, "Ctrl+K", ["Ctrl+K"]])
    assert.deepStrictEqual(bound(damaged), defaults, "a damaged map");

// id, sequence, stored before, the refusal or null
const refusals = [
    ["playPause", "K", {}, null],
    ["searchPage", "F5", {}, null],
    ["next", "Ctrl+Left", {}, { why: "used", other: "previous" }],
    ["volumeUp", "f", {}, { why: "used", other: "fullView" }],
    ["volumeUp", "Shift+Ctrl+f", {}, { why: "used", other: "searchAll" }],
    ["volumeUp", "F", { fullView: "" }, null],
    ["fullView", "F", {}, null],
    ["searchAll", "G", {}, { why: "modifier", other: "" }],
    ["volumeUp", "nonsense", {}, { why: "invalid", other: "" }],
    ["volumeUp", "Ctrl+Space", {}, { why: "used", other: "playPause" }],
    ["volumeUp", "Ctrl+A", {}, { why: "used", other: "" }],
    ["volumeUp", "Del", {}, { why: "used", other: "" }],
    ["volumeUp", "Escape", {}, { why: "used", other: "" }],
    ["volumeUp", "", {}, null],
    // reset into a collision
    ["miniPlayer", "Ctrl+M", { miniPlayer: "", volumeUp: "Ctrl+M" }, { why: "used", other: "volumeUp" }]
];
for (const [id, sequence, stored, want] of refusals)
    assert.deepStrictEqual(S.problem(stored, id, sequence), want, id + " " + sequence);

// Ctrl+F is a search's even once both have moved away, as inline settings search with it
const moved = { searchPage: "F3", searchAll: "F4" };
assert.deepStrictEqual(S.problem(moved, "volumeUp", "Ctrl+F"), { why: "used", other: "searchPage" });
assert.strictEqual(S.problem(moved, "searchAll", "Ctrl+F"), null);

// a field leaves these to the window although they edit its text
for (const [sequence, edits] of [["Ctrl+Del", true], ["Ctrl+U", true], ["Ctrl+K", true], ["Ctrl+Shift+Left", true], ["Ctrl+M", false], ["Alt+Left", false], ["F5", false], ["K", false]])
    assert.strictEqual(S.editsText(sequence), edits, sequence);

// the platform's Preferences key stays the settings'
assert.deepStrictEqual(S.problem({}, "volumeUp", "Ctrl+Shift+,", "Ctrl+Shift+,"), { why: "used", other: "settings" });
assert.strictEqual(S.problem({}, "settings", "Ctrl+,", "Ctrl+,"), null);
assert.deepStrictEqual(S.resolve({ volumeUp: "Ctrl+Shift+," }, "Ctrl+Shift+,"), defaults);

// only what differs is stored, and what this version doesn't know stays
const stored = { future: "Ctrl+J" };
assert.deepStrictEqual(S.change(stored, "playPause", "K"), { future: "Ctrl+J", playPause: "K" });
assert.deepStrictEqual(S.change({ playPause: "K" }, "playPause", "Space"), {});
assert.deepStrictEqual(S.change({}, "playPause", ""), { playPause: "" });
assert.deepStrictEqual(S.change({ volumeUp: "K" }, "volumeUp", ""), {});
assert.deepStrictEqual(S.clear({ future: "Ctrl+J", playPause: "K", searchAll: "F3" }), { future: "Ctrl+J" });
assert.deepStrictEqual(stored, { future: "Ctrl+J" }, "the input is left alone");

// a plain key types text in a field, so it leaves fields and focused controls alone
for (const [sequence, plain] of [["K", true], ["Shift+K", true], ["Space", true], ["Left", true], ["F", true], ["F5", false], ["Shift+F5", false], ["Ctrl+K", false], ["Alt+K", false], ["Meta+K", false], ["", false]])
    assert.strictEqual(S.isPlain(sequence), plain, sequence);
for (const [sequence, cursor] of [["Left", true], ["Shift+Down", true], ["PgUp", true], ["Ctrl+Left", false], ["K", false]])
    assert.strictEqual(S.isCursorKey(sequence), cursor, sequence);

// no two defaults are the same
const keys = S.actions.map(a => a.key).filter(k => k !== "");
assert.strictEqual(new Set(keys.map(k => k.toLowerCase())).size, keys.length);

console.log("ok shortcuts");
