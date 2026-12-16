// node quickshell/tests/transfer.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Services", file), "utf8").replace(".pragma library", "");
const T = new Function(read("Transfer.js") + "; return { signature, hasId, reserveMarks, alreadyKind, markSlots, emptyModel, wanted, reply, applyEvent, pruneModel, settleModel, limited, isSkipCode, baseName, itemRef, itemKey, trackKey, asks, merge, prune, phase, skipped, fraction, skipCode, marks, heldBy, keepCounts, saveRows };")();

let ran = 0;
const test = (name, fn) => {
    fn();
    ran++;
};

test("an item's ref comes from its page id, a local playlist has no library", () => {
    assert.deepStrictEqual(T.itemRef("album", "lib1:al-7"), {library: "lib1", kind: "album", id: "al-7"});
    assert.deepStrictEqual(T.itemRef("playlist", ":p9"), {library: "", kind: "playlist", id: "p9"});
    // a raw id may hold colons
    assert.strictEqual(T.itemRef("album", "yt:a:b").id, "a:b");
    assert.strictEqual(T.itemRef("album", "noid"), null);
    assert.strictEqual(T.itemRef("album", "lib:"), null);
    assert.strictEqual(T.itemRef("album", undefined), null);
});

test("a folder is named by its last part", () => {
    assert.strictEqual(T.baseName("/home/me/Music/Discover"), "Discover");
    assert.strictEqual(T.baseName("/home/me/Downloads/"), "Downloads");
    assert.strictEqual(T.baseName("/"), "/");
    assert.strictEqual(T.baseName(""), "");
});

test("requests carry at most 2000 items and tracks", () => {
    const items = Array.from({length: 4500}, (_, i) => ({library: "l", kind: "album", id: "a" + i}));
    const tracks = Array.from({length: 10}, (_, i) => "l:t" + i);
    const out = T.asks(items, tracks);
    assert.deepStrictEqual(out.map(a => a.items.length), [2000, 2000, 500]);
    assert.deepStrictEqual(out.map(a => a.tracks.length), [10, 0, 0]);
    assert.deepStrictEqual(T.asks([], []), []);
});

const wantedOf = (items, tracks) => ({
    items: items.reduce((o, i) => Object.assign(o, {[T.itemKey(i)]: true}), {}),
    tracks: tracks.reduce((o, t) => Object.assign(o, {[t]: true}), {})
});

test("an event updates what is watched and nothing else", () => {
    const a = {library: "l", kind: "album", id: "1"};
    const b = {library: "l", kind: "album", id: "2"};
    const wanted = wantedOf([a], ["l:t1"]);
    let maps = {items: {}, tracks: {}};
    maps = T.merge(maps, {items: [Object.assign({state: "active", done: 1, total: 4}, a), Object.assign({state: "done"}, b)], tracks: [{library: "l", id: "t1", state: "done"}, {library: "l", id: "t2", state: "done"}]}, wanted);
    assert.deepStrictEqual(Object.keys(maps.items), ["l|album|1"]);
    assert.deepStrictEqual(Object.keys(maps.tracks), ["l:t1"]);
    maps = T.merge(maps, {items: [Object.assign({state: "done", done: 4, total: 4}, a)], tracks: []}, wanted);
    assert.strictEqual(maps.items["l|album|1"].state, "done");
    assert.strictEqual(maps.tracks["l:t1"].state, "done");
});

test("what nobody watches any more is dropped", () => {
    const a = {library: "l", kind: "album", id: "1"};
    const b = {library: "l", kind: "album", id: "2"};
    const maps = {items: {"l|album|1": {state: "done"}, "l|album|2": {state: "done"}}, tracks: {"l:t": {state: "done"}}};
    const out = T.prune(maps, wantedOf([a], []));
    assert.deepStrictEqual(Object.keys(out.items), ["l|album|1"]);
    assert.deepStrictEqual(Object.keys(out.tracks), []);
    assert.ok(b);
});

test("an item's phase and progress", () => {
    assert.strictEqual(T.phase(undefined), "off");
    assert.strictEqual(T.phase({state: "idle"}), "off");
    assert.strictEqual(T.phase({state: "active"}), "run");
    assert.strictEqual(T.phase({state: "waiting", code: "botCheck"}), "waiting");
    assert.strictEqual(T.phase({state: "done"}), "done");
    assert.strictEqual(T.phase({state: "failed", code: "notFound"}), "failed");
    assert.strictEqual(T.fraction({done: 3, total: 12}), 0.25);
    // listing: the total is not known yet
    assert.strictEqual(T.fraction({done: 0, total: 0}), -1);
    assert.strictEqual(T.fraction({done: 5, total: 4}), 1);
});

test("an item the service lists in part says so", () => {
    assert.strictEqual(T.limited({state: "done", limited: true}), true);
    assert.strictEqual(T.limited({state: "done"}), false);
    assert.strictEqual(T.limited(undefined), false);
});

test("skipped tracks are counted and the main reason is the commonest", () => {
    const item = {skipped: [{code: "ageRestricted", count: 1}, {code: "trackUnavailable", count: 3}]};
    assert.strictEqual(T.skipped(item), 4);
    assert.strictEqual(T.skipCode(item), "trackUnavailable");
    assert.strictEqual(T.skipped({}), 0);
    assert.strictEqual(T.skipCode({}), "");
});

test("a failure with a code of a skipped track is not told twice", () => {
    for (const code of ["ageRestricted", "ageNotConfirmed", "trackUnavailable", "needsYtDlp", "needsJsRuntime", "saveFailed", "keepFailed"])
        assert.strictEqual(T.isSkipCode(code), true, code);
    for (const code of ["notFound", "saveFolderGone", ""])
        assert.strictEqual(T.isSkipCode(code), false, code);
});

test("a track shows a mark per action, with the keep mark first", () => {
    const m = T.marks({state: "done", by: ["album"]}, {state: "active"});
    assert.deepStrictEqual(m.map(x => [x.kind, x.state]), [["keep", "done"], ["save", "active"]]);
    assert.deepStrictEqual(T.marks({state: "idle"}, {state: "idle"}), []);
    assert.deepStrictEqual(T.marks(undefined, undefined), []);
    assert.strictEqual(T.marks({state: "pending", code: ""}, null)[0].state, "queued");
    const waiting = T.marks({state: "pending", code: "botCheck"}, null)[0];
    assert.deepStrictEqual([waiting.state, waiting.code], ["waiting", "botCheck"]);
    const skipped = T.marks(null, {state: "skipped", code: "ageRestricted"})[0];
    assert.deepStrictEqual([skipped.kind, skipped.state, skipped.code], ["save", "skipped", "ageRestricted"]);
    assert.strictEqual(T.marks(null, {state: "done", folder: "/m/x"})[0].folder, "/m/x");
});

test("a copy held by a rule says what holds it", () => {
    assert.strictEqual(T.heldBy([{by: ["track", "album"]}]), "album");
    assert.strictEqual(T.heldBy([{by: ["artist"]}, {by: ["playlist"]}]), "playlist");
    assert.strictEqual(T.heldBy([{by: ["favorites"]}]), "rule");
    assert.strictEqual(T.heldBy([{by: ["track"]}]), "");
    assert.strictEqual(T.heldBy([{}]), "");
});

test("tracks kept by hand are told from those a rule holds", () => {
    const list = [{state: "done", by: ["track"]}, {state: "pending", by: ["track", "album"]}, {state: "done", by: ["album"]}, {state: "idle"}, undefined];
    assert.deepStrictEqual(T.keepCounts(list), {kept: 2, held: 1});
});

const ids = rows => rows.map(r => r.id);
const idle = {item: {state: "idle"}, mode: "ask", folder: "", blocker: ""};

test("save entries while the location asks", () => {
    assert.deepStrictEqual(ids(T.saveRows(idle)), ["saveAsk"]);
    assert.strictEqual(T.saveRows(idle)[0].another, false);
    // a selection of tracks has no item
    assert.deepStrictEqual(ids(T.saveRows(Object.assign({}, idle, {item: null}))), ["saveAsk"]);
});

test("save entries with a fixed folder", () => {
    const rows = T.saveRows(Object.assign({}, idle, {mode: "folder", folder: "/home/me/Downloads"}));
    assert.deepStrictEqual(ids(rows), ["saveHere", "saveAsk"]);
    assert.strictEqual(rows[1].another, true);
});

test("a saved item offers its folder and another one", () => {
    const item = {state: "done", folder: "/home/me/Music", done: 3, total: 3};
    const asking = T.saveRows(Object.assign({}, idle, {item}));
    assert.deepStrictEqual(ids(asking), ["saveAsk", "openFolder"]);
    assert.strictEqual(asking[0].another, true);
    // saved into the fixed folder: nothing is left to save there
    const here = T.saveRows({item: Object.assign({}, item, {folder: "/d"}), mode: "folder", folder: "/d", blocker: ""});
    assert.deepStrictEqual(ids(here), ["saveAsk", "openFolder"]);
    // files deleted since: saving there again is offered
    const gone = T.saveRows({item: Object.assign({}, item, {folder: "/d", missing: 1}), mode: "folder", folder: "/d", blocker: ""});
    assert.deepStrictEqual(ids(gone), ["saveHere", "saveAsk", "openFolder"]);
    // saved elsewhere than the fixed folder
    const elsewhere = T.saveRows({item, mode: "folder", folder: "/d", blocker: ""});
    assert.deepStrictEqual(ids(elsewhere), ["saveHere", "saveAsk", "openFolder"]);
});

test("a saved item whose folder isn't there now can't be opened", () => {
    const item = {state: "done", folder: "/mnt/share/Music", code: "saveFolderGone", done: 3, total: 3};
    const rows = T.saveRows(Object.assign({}, idle, {item}));
    assert.deepStrictEqual(rows.map(r => [r.id, r.enabled]), [["saveAsk", true], ["openFolder", false]]);
    const track = T.marks(null, {state: "done", folder: "/mnt/share", code: "saveFolderGone"})[0];
    assert.deepStrictEqual([track.state, track.code], ["done", "saveFolderGone"]);
});

test("while saving the menu shows the progress and Stop", () => {
    for (const state of ["active", "waiting"]) {
        const rows = T.saveRows(Object.assign({}, idle, {item: {state, folder: "/x"}, mode: "folder", folder: "/d"}));
        assert.deepStrictEqual(rows, [{id: "saveProgress", enabled: false}, {id: "saveStop", enabled: true}]);
    }
});

test("a blocked save is disabled, not hidden", () => {
    const rows = T.saveRows(Object.assign({}, idle, {blocker: "Log in for age-restricted tracks."}));
    assert.deepStrictEqual(rows.map(r => [r.id, r.enabled]), [["saveAsk", false]]);
    const fixed = T.saveRows(Object.assign({}, idle, {mode: "folder", folder: "/d", blocker: "x"}));
    assert.deepStrictEqual(fixed.map(r => [r.id, r.enabled]), [["saveHere", false], ["saveAsk", false]]);
});

// ---- the model: event orders

const album = {library: "l", kind: "album", id: "1"};
const watching = () => T.wanted([{items: [album], tracks: [{library: "l", id: "t1"}]}]);
const keepItem = (state, done, total, extra) => Object.assign({}, album, {state, done, total}, extra);
const tell = (model, which, e, w) => T.applyEvent(model, which, e, w ?? watching(), false);
// runs the events in order, collecting the toasts
const play = events => {
    let model = T.emptyModel();
    const toasts = [];
    for (const e of events) {
        const r = tell(model, "keep", {items: [e], tracks: []});
        model = r.model;
        toasts.push(...r.toasts);
    }
    return {model, toasts};
};

test("a run that is seen finishing says how many tracks it kept, once", () => {
    const out = play([keepItem("active", 0, 12), keepItem("active", 7, 12), keepItem("done", 12, 12), keepItem("done", 12, 12)]);
    assert.deepStrictEqual(out.toasts, [{type: "kept", count: 12}]);
});

test("a run joined half way counts what it saw kept, not the item's total", () => {
    const out = play([keepItem("active", 8, 12), keepItem("done", 12, 12)]);
    assert.deepStrictEqual(out.toasts, [{type: "kept", count: 4}]);
});

test("an item first seen finished says nothing", () => {
    assert.deepStrictEqual(play([keepItem("done", 12, 12), keepItem("done", 12, 12)]).toasts, []);
});

test("a run that kept nothing says nothing", () => {
    assert.deepStrictEqual(play([keepItem("active", 3, 3), keepItem("done", 3, 3)]).toasts, []);
});

test("a wait is told once, and again after it went on", () => {
    const wait = keepItem("waiting", 2, 12, {code: "botCheck"});
    const out = play([wait, wait, keepItem("active", 2, 12), wait]);
    assert.deepStrictEqual(out.toasts.map(t => t.type), ["waiting", "waiting"]);
    assert.strictEqual(out.toasts[0].code, "botCheck");
});

test("events of items nobody watches tell nothing and are not kept", () => {
    const other = Object.assign({}, album, {id: "2", state: "active", done: 0, total: 3});
    const r = tell(T.emptyModel(), "keep", {items: [other, Object.assign({}, other, {state: "done", done: 3})], tracks: []});
    assert.deepStrictEqual(r.toasts, []);
    assert.deepStrictEqual(Object.keys(r.model.keep.items), []);
});

test("an answer that left before an event is dropped and asked again", () => {
    let model = T.emptyModel();
    const seen = model.events;
    model = tell(model, "keep", {items: [keepItem("done", 12, 12)], tracks: []}).model;
    const old = T.reply(model, "keep", {items: [keepItem("active", 3, 12)], tracks: []}, seen, watching());
    assert.strictEqual(old.reask, true);
    assert.strictEqual(old.model.keep.items["l|album|1"].state, "done");
    const fresh = T.reply(model, "keep", {items: [keepItem("done", 12, 12)], tracks: []}, model.events, watching());
    assert.strictEqual(fresh.reask, false);
});

test("an answer tells nothing, whatever it says", () => {
    const r = T.reply(T.emptyModel(), "keep", {items: [keepItem("done", 12, 12)], tracks: []}, 0, watching());
    assert.strictEqual(r.model.keep.items["l|album|1"].state, "done");
    assert.strictEqual(Object.keys(r.model.runs).length, 0);
});

test("rows in view ask again after an item's event, a stale event asks for everything", () => {
    const e = {items: [keepItem("active", 1, 3)], tracks: []};
    assert.strictEqual(T.applyEvent(T.emptyModel(), "keep", e, watching(), true).reask, true);
    assert.strictEqual(T.applyEvent(T.emptyModel(), "keep", e, watching(), false).reask, false);
    assert.strictEqual(T.applyEvent(T.emptyModel(), "keep", {items: [], tracks: [], stale: true}, watching(), false).reask, true);
});

test("when the last watch goes the maps and the runs go with it", () => {
    let model = play([keepItem("active", 1, 12)]).model;
    assert.strictEqual(Object.keys(model.runs).length, 1);
    model = T.pruneModel(model, T.wanted([]));
    assert.deepStrictEqual([Object.keys(model.keep.items).length, Object.keys(model.runs).length], [0, 0]);
    // another view's run isn't told from the first half of an old one
    const out = tell(model, "keep", {items: [keepItem("done", 12, 12)], tracks: []});
    assert.deepStrictEqual(out.toasts, []);
});

test("what a menu holds stays wanted while a watch holds it", () => {
    const w = T.wanted([{items: [], tracks: [{library: "l", id: "t9"}]}, {items: [album], tracks: []}]);
    assert.deepStrictEqual(w.tracks, ["l:t9"]);
    const model = T.reply(T.emptyModel(), "keep", {items: [], tracks: [{library: "l", id: "t9", state: "done", by: ["track"]}]}, 0, w).model;
    assert.strictEqual(T.pruneModel(model, w).keep.tracks["l:t9"].state, "done");
    assert.strictEqual(Object.keys(T.pruneModel(model, T.wanted([{items: [album], tracks: []}])).keep.tracks).length, 0);
});

// ---- a menu's rows while an answer comes in

const rowsOf = (...ids) => ids.map(id => ({id: id, text: id}));

test("a menu's first rows come as they are", () => {
    assert.deepStrictEqual(T.settleModel([], rowsOf("a", "b"), ""), rowsOf("a", "b"));
});

test("a late answer changes the rows the pointer isn't on and keeps the one it is on", () => {
    const shown = [{id: "play", text: "Play"}, {id: "keepTrack", text: "Keep on this device"}, {id: "saveAsk", text: "Save to folder…"}];
    const fresh = [{id: "play", text: "Play"}, {id: "keepTrack", text: "Remove from this device"}, {id: "saveAsk", text: "Save to another folder…"}];
    const out = T.settleModel(shown, fresh, "keepTrack");
    assert.strictEqual(out[1].text, "Keep on this device");
    assert.strictEqual(out[2].text, "Save to another folder…");
    assert.deepStrictEqual(T.settleModel(shown, fresh, ""), fresh);
});

test("a late answer that adds or moves rows waits while the pointer is in the menu", () => {
    const shown = rowsOf("a", "b");
    assert.deepStrictEqual(T.settleModel(shown, rowsOf("a", "b", "c"), "a"), shown);
    assert.deepStrictEqual(T.settleModel(shown, rowsOf("b", "a"), "a"), shown);
});

test("rows keep room for the most marks any row in view has", () => {
    let model = T.emptyModel();
    assert.strictEqual(T.markSlots(model), 0);
    model = T.reply(model, "keep", {items: [], tracks: [{library: "l", id: "t1", state: "idle"}]}, 0, watching()).model;
    assert.strictEqual(T.markSlots(model), 0);
    model = T.reply(model, "save", {items: [], tracks: [{library: "l", id: "t1", state: "done", folder: "/m"}]}, 0, watching()).model;
    assert.strictEqual(T.markSlots(model), 1);
    model = T.reply(model, "keep", {items: [], tracks: [{library: "l", id: "t1", state: "done", by: ["track"]}]}, 0, watching()).model;
    assert.strictEqual(T.markSlots(model), 2);
});

test("a pending pick or a track without an id never reaches a watch", () => {
    const w = T.wanted([{items: [{library: "l", kind: "album", id: ""}, album], tracks: [{library: "l", id: ""}, {library: "", id: "x"}, undefined, {library: "l", id: "ok"}]}]);
    assert.deepStrictEqual(w.tracks, ["l:ok"]);
    assert.deepStrictEqual(w.items.map(i => i.id), ["1"]);
    assert.strictEqual(T.hasId({library: "l", id: ""}), false);
    assert.strictEqual(T.hasId(null), false);
    assert.strictEqual(T.hasId({library: "l", id: "t"}), true);
});

test("rows keep room for marks once anything is kept, saved or running, and not before", () => {
    const none = {rules: 0, copies: 0, saveRules: 0, running: false, seen: false};
    assert.strictEqual(T.reserveMarks(none), false);
    for (const k of [{rules: 1}, {copies: 3}, {saveRules: 1}, {running: true}, {seen: true}])
        assert.strictEqual(T.reserveMarks(Object.assign({}, none, k)), true, JSON.stringify(k));
});

test("a save that queued nothing says what is true", () => {
    assert.strictEqual(T.alreadyKind([{state: "done"}, {state: "done"}]), "saved");
    assert.strictEqual(T.alreadyKind([{state: "done"}, {state: "active"}]), "saving");
    assert.strictEqual(T.alreadyKind([{state: "pending", code: "botCheck"}]), "saving");
    assert.strictEqual(T.alreadyKind([{state: "skipped", code: "ageRestricted"}]), "nothing");
    assert.strictEqual(T.alreadyKind([{state: "done"}, {state: "idle"}]), "nothing");
    assert.strictEqual(T.alreadyKind([]), "nothing");
});

test("an answer held back lands when the pointer moves to another row or leaves", () => {
    const shown = [{id: "a", text: "Keep"}, {id: "b", text: "Save"}];
    const fresh = [{id: "a", text: "Remove"}, {id: "b", text: "Save again"}];
    // pointer on a: only b changes
    const first = T.settleModel(shown, fresh, "a");
    assert.deepStrictEqual(first.map(e => e.text), ["Keep", "Save again"]);
    // pointer moves to b: a lands, b stays as it is
    const second = T.settleModel(first, fresh, "b");
    assert.deepStrictEqual(second.map(e => e.text), ["Remove", "Save again"]);
    // pointer leaves: everything lands
    assert.deepStrictEqual(T.settleModel(first, fresh, ""), fresh);
    // and so do rows that were added or moved meanwhile
    assert.deepStrictEqual(T.settleModel(shown, rowsOf("b", "a", "c"), ""), rowsOf("b", "a", "c"));
});

test("a watch's signature ignores what can't be asked about and tells different refs apart", () => {
    const a = {items: [album], tracks: [{library: "l", id: "t1"}, {library: "l", id: ""}]};
    const b = {items: [album], tracks: [{library: "l", id: "t1"}]};
    assert.strictEqual(T.signature(a), T.signature(b));
    assert.notStrictEqual(T.signature(b), T.signature({items: [album], tracks: [{library: "l", id: "t2"}]}));
    assert.notStrictEqual(T.signature(b), T.signature({items: [], tracks: [{library: "l", id: "t1"}]}));
});

console.log("transfer.test.js: " + ran + " passed");
