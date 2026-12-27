// node quickshell/tests/suggestions.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Suggestions.js"), "utf8").replace(".pragma library", "");
const S = new Function(source + "; return { halfVisible, itemEntry, positionOf, newLog, shown, acted, visit, settle, take, pending, shelvesOf, rowOf, moved, takesUp, queued };")();

const rect = (x, y, w, h) => ({ "x": x, "y": y, "w": w, "h": h });

// at least half of an item inside the window and every view that clips it
{
    const window = rect(0, 0, 1000, 800);
    const list = rect(100, 100, 600, 200);
    for (const [name, item, clips, want] of [
        ["inside", rect(10, 10, 100, 100), [window], true],
        ["exactly half below the window", rect(10, 750, 100, 100), [window], true],
        ["less than half below the window", rect(10, 751, 100, 100), [window], false],
        ["past the end of a carousel", rect(690, 100, 100, 200), [window, list], false],
        ["half past the end of a carousel", rect(650, 100, 100, 200), [window, list], true],
        ["a quarter of it in a corner", rect(-50, -50, 100, 100), [window], false],
        ["not laid out", rect(10, 10, 0, 0), [window], false]
    ])
        assert.strictEqual(S.halfVisible(item, clips), want, name);
}

// what is stored about an item: raw ids, and the first artist
{
    const entry = (kind, item) => S.itemEntry("discover", kind, item);
    const base = { "shelf": "discover", "library": "yt" };
    assert.deepStrictEqual(entry("track", { "library": "yt", "id": "v1", "artist": "A, B", "artistId": "yt:UCa", "artists": [{ "id": "yt:UCa", "name": "A" }, { "id": "yt:UCb", "name": "B" }] }),
        Object.assign({ "kind": "track", "id": "v1", "artistId": "UCa", "artist": "A" }, base));
    assert.deepStrictEqual(entry("album", { "library": "yt", "id": "yt:MP", "rawId": "MP", "artist": "A", "artistId": "", "artists": [] }),
        Object.assign({ "kind": "album", "id": "MP", "artistId": "", "artist": "A" }, base));
    assert.deepStrictEqual(entry("artist", { "library": "yt", "id": "yt:UC", "rawId": "UC", "name": "N" }),
        Object.assign({ "kind": "artist", "id": "UC", "artistId": "UC", "artist": "N" }, base));
    assert.deepStrictEqual(entry("playlist", { "library": "yt", "id": "yt:PL", "rawId": "PL", "owner": "O" }),
        Object.assign({ "kind": "playlist", "id": "PL", "artistId": "", "artist": "" }, base));
    for (const [kind, item] of [["genre", { "library": "yt", "id": "rock" }], ["track", null], ["track", {}], ["album", { "library": "", "id": "x" }]])
        assert.strictEqual(entry(kind, item), null, kind + " " + JSON.stringify(item));
    assert.strictEqual(S.itemEntry("", "track", { "library": "yt", "id": "v1" }), null, "no shelf, no suggestion");

    const items = [{ "id": "a" }, { "type": "album", "item": { "id": "b" } }];
    assert.deepStrictEqual(["a", "b", "c"].map(id => S.positionOf(items, { "id": id })), [0, 1, -1]);
}

const item = (id, shelf) => ({ "shelf": shelf ?? "discover", "library": "yt", "kind": "track", "id": id, "artistId": "UC", "artist": "A" });
const sent = (id, more, shelf) => Object.assign(item(id, shelf), more);

// shown once per shelf and visit, whatever the view did meanwhile
{
    const log = S.newLog();
    assert.deepStrictEqual([S.shown(log, item("a"), 2, 1), S.shown(log, item("a"), 0, 1), S.shown(log, item("a", "mixes"), 1, 3)], [true, false, true]);
    assert.strictEqual(S.pending(log), 2);
    assert.deepStrictEqual(S.take(log, 200), [sent("a", { "shown": true, "position": 2, "row": 1 }), sent("a", { "shown": true, "position": 1, "row": 3 }, "mixes")]);
    assert.strictEqual(S.pending(log), 0);
    assert.strictEqual(S.shown(log, item("a"), 2), false, "sent, and still the same visit");
    S.visit(log);
    assert.strictEqual(S.shown(log, item("a"), 2), true, "a new visit counts again");
}

// what was done joins what is still to be sent, and a batch holds no more than asked
{
    const log = S.newLog();
    S.shown(log, item("a"), 0, 0);
    S.acted(log, item("a"), "opened");
    S.shown(log, item("b"), 1, 0);
    S.acted(log, item("b"), "played");
    S.acted(log, item("c"), "rejected", 2, 0);
    assert.deepStrictEqual(S.take(log, 2), [sent("a", { "shown": true, "position": 0, "row": 0, "opened": true }), sent("b", { "shown": true, "position": 1, "row": 0, "played": true })]);
    assert.deepStrictEqual(S.take(log, 2), [sent("c", { "shown": true, "position": 2, "row": 0, "rejected": true })]);
    assert.deepStrictEqual(S.take(log, 2), []);
}

// an item taken up or hidden before it stood for a second was shown too, once
{
    const log = S.newLog();
    for (const [id, what] of [["a", "opened"], ["b", "played"], ["c", "rejected"]])
        S.acted(log, item(id), what, 3, 1);
    S.acted(log, item("d"), "opened");
    assert.strictEqual(S.shown(log, item("a"), 0, 1), false, "counted already");
    assert.deepStrictEqual(S.take(log, 200), [sent("a", { "shown": true, "position": 3, "row": 1, "opened": true }), sent("b", { "shown": true, "position": 3, "row": 1, "played": true }), sent("c", { "shown": true, "position": 3, "row": 1, "rejected": true }), sent("d", { "shown": true, "row": 0, "opened": true })], "an unknown position is left out");
}

// passed over is what stood beside the item taken up: same shelf, same library, same row
{
    const log = S.newLog();
    const other = (id, more) => Object.assign(item(id), more);
    S.shown(log, item("chart1"), 0, 0);
    S.shown(log, item("chart1b"), 1, 0);
    S.shown(log, item("new1"), 0, 1);
    S.shown(log, other("x", { "library": "jf" }), 0, 0);
    S.take(log, 200);
    S.acted(log, item("chart1"), "opened", 0, 0);
    S.visit(log);
    assert.deepStrictEqual(S.take(log, 200), [sent("chart1", { "opened": true }), sent("chart1b", { "passed": true })]);
}

// a hidden item was turned down, not passed over, even beside one that was taken up
{
    const log = S.newLog();
    for (const id of ["a", "b", "c"])
        S.shown(log, item(id), 0, 0);
    S.take(log, 200);
    S.acted(log, item("b"), "rejected");
    S.acted(log, item("a"), "opened");
    S.visit(log);
    assert.deepStrictEqual(S.take(log, 200), [sent("b", { "rejected": true }), sent("a", { "opened": true }), sent("c", { "passed": true })]);
}

// what a click on a neighbour put into the queue is neither played nor passed over, also when it comes into view
// after the click
{
    const log = S.newLog();
    for (const id of ["a", "b"])
        S.shown(log, item(id), 0, 0);
    S.take(log, 200);
    S.acted(log, item("a"), "played", 0, 0);
    S.queued(log, [item("b"), item("c"), null]);
    S.shown(log, item("c"), 2, 0);
    S.shown(log, item("d"), 3, 0);
    S.take(log, 200);
    S.visit(log);
    assert.deepStrictEqual(S.take(log, 200), [sent("d", { "passed": true })]);
    // another visit, another queue
    for (const id of ["a", "b"])
        S.shown(log, item(id), 0, 0);
    S.acted(log, item("a"), "opened", 0, 0);
    S.take(log, 200);
    S.visit(log);
    assert.deepStrictEqual(S.take(log, 200), [sent("b", { "passed": true })]);
}

// the menu actions that take a suggestion up
assert.deepStrictEqual(["play", "shuffle", "playNext", "addToQueue", "startRadio", "addToPlaylist", "favorite", "hide", "details", "pin"].filter(S.takesUp), ["play", "shuffle", "playNext", "addToQueue", "startRadio"]);

// shown beside an item that was opened or played: passed over, told when the visit ends
{
    const log = S.newLog();
    for (const [id, shelf] of [["a"], ["b"], ["c"], ["d", "mixes"]])
        S.shown(log, item(id, shelf), 0, 0);
    S.take(log, 200);
    S.acted(log, item("a"), "opened");
    S.acted(log, item("b"), "played");
    S.acted(log, item("d", "mixes"), "rejected");
    S.visit(log);
    assert.deepStrictEqual(S.take(log, 200), [sent("a", { "opened": true }), sent("b", { "played": true }), sent("d", { "rejected": true }, "mixes"), sent("c", { "passed": true })]);
    S.visit(log);
    assert.strictEqual(S.pending(log), 0, "once per visit");
}

// the row is the number of blocks above the section, up to the view that scrolls them
{
    const view = { "contentY": 0 };
    const node = (parent, y, height, children) => {
        const n = { "parent": parent, "y": y, "height": height, "visible": true, "children": children ?? [] };
        parent?.children?.push(n);
        return n;
    };
    const content = { "parent": view, "children": [] };
    const column = node(content, 0, 900);
    node(column, 0, 100);
    node(column, 100, 0);
    const hidden = node(column, 100, 100);
    hidden.visible = false;
    const inner = node(column, 100, 300);
    node(inner, 0, 100);
    const second = node(inner, 100, 100);
    const beside = node(inner, 100, 100);
    assert.strictEqual(S.rowOf(second), 2);
    assert.strictEqual(S.rowOf(beside), 2);
    assert.strictEqual(S.rowOf(inner), 1);
}

// only a pointer that really moved is input: a still one that the scene moved under is not
assert.deepStrictEqual([[null, { "x": 1, "y": 1 }], [{ "x": 1, "y": 1 }, { "x": 1, "y": 1 }], [{ "x": 1, "y": 1 }, { "x": 4, "y": 1 }]].map(([a, b]) => S.moved(a, b)), [false, false, true]);

// a hidden track is put down to the shelves that showed it on this visit
{
    const log = S.newLog();
    S.shown(log, item("a"), 0, 0);
    S.shown(log, item("a", "mixes"), 0, 0);
    S.shown(log, item("b"), 1, 0);
    assert.deepStrictEqual(S.shelvesOf(log, "yt", "a").map(e => e.shelf), ["discover", "mixes"]);
    assert.deepStrictEqual(S.shelvesOf(log, "other", "a"), []);
    S.visit(log);
    assert.deepStrictEqual(S.shelvesOf(log, "yt", "a"), []);
}

// a refresh closes off what was shown: it isn't counted again, and what is taken up later doesn't pass it over
{
    const log = S.newLog();
    S.shown(log, item("old"), 0, 0);
    S.shown(log, item("beside"), 1, 0);
    S.acted(log, item("old"), "played", 0, 0);
    S.settle(log);
    S.take(log, 10);
    assert.strictEqual(S.shown(log, item("beside"), 1, 0), false);
    S.acted(log, item("new"), "played", 0, 0);
    S.visit(log);
    assert.deepStrictEqual(S.take(log, 10).map(e => [e.id, e.passed === true]), [["new", false]]);
}

console.log("suggestions.test.js: ok");
