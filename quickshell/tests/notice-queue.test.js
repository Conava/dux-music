// node quickshell/tests/notice-queue.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/NoticeQueue.js"), "utf8").replace(".pragma library", "");
const Q = new Function(source + "; return { waits, add, next };")();

// [text on screen, new text, still being read, Undo offered] -> waits
const waiting = {
    "a second message waits for the first to be read": ["a", "b", true, false, true],
    "a read one is replaced": ["a", "b", false, false, false],
    "the same text again doesn't wait": ["a", "a", true, false, false],
    "nothing on screen": ["", "b", false, false, false],
    "anything waits for an Undo": ["a", "b", false, true, true]
};
for (const [name, [shown, text, reading, undo, wanted]] of Object.entries(waiting))
    assert.strictEqual(!!Q.waits(shown, text, reading, undo), wanted, name);

const entry = (text, at) => ({ text, at });
const texts = list => list.map(e => e.text);
let line = [];
for (const [i, t] of ["a", "b", "a", "c"].entries())
    line = Q.add(line, entry(t, i));
assert.deepStrictEqual(texts(line), ["a", "c"], "short, without repeats");

const first = Q.next([entry("a", 0), entry("b", 1)], 5, 10);
assert.deepStrictEqual([first.entry.text, texts(first.rest)], ["a", ["b"]], "in the order they came");
assert.deepStrictEqual(Q.next([entry("old", 0), entry("new", 8)], 15, 10).entry.text, "new", "outdated ones are dropped");
assert.strictEqual(Q.next([entry("old", 0)], 15, 10).entry, null);

const queued = [entry("later", 0)];
for (const [name, reading, undo] of [["a message being read stays", true, false], ["an offered Undo stays", false, true]]) {
    const held = Q.next(queued, 5, 10, reading, undo);
    assert.deepStrictEqual([held.entry, texts(held.rest)], [null, ["later"]], name);
}

const button = (text, at) => ({ text, at, label: "Open folder" });
let mixed = [];
for (const e of [entry("a", 0), entry("b", 0), button("saved", 0), entry("c", 0), button("cached", 0), entry("d", 0)])
    mixed = Q.add(mixed, e);
assert.deepStrictEqual(texts(mixed), ["saved", "cached", "c", "d"], "a button waits only for the one on screen and is never pushed out");
assert.strictEqual(Q.next([button("saved", 0)], 60, 10).entry.text, "saved", "nor does it go out of date");

console.log("notice queue: ok");
