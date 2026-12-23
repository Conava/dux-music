// node quickshell/tests/selection.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/Selection.js"), "utf8").replace(".pragma library", "");
const S = new Function(source + "; return { rows, indexes, toggle, extend, kept };")();

// the keys picked in `list` by a click on each index of `at`
const pick = (list, ...at) => at.reduce((picked, i) => S.toggle(picked, S.rows(list)[i]), []);
const at = (list, picked) => S.indexes(S.rows(list), picked);

const cases = {
    "a picked row is found again after it moved": () => {
        const picked = pick(["a", "b", "c", "d"], 1);
        assert.deepStrictEqual(at(["a", "c", "b", "d"], picked), [2]);
    },
    "a row replaced in the middle is not picked in its place": () => {
        const picked = pick(["a", "b", "c", "d"], 1);
        assert.deepStrictEqual(at(["a", "x", "c", "d"], picked), []);
    },
    "a track listed twice is picked one copy at a time": () => {
        const list = ["a", "b", "a"];
        assert.deepStrictEqual(at(list, pick(list, 2)), [2]);
        assert.deepStrictEqual(at(list, pick(list, 0, 2)), [0, 2]);
    },
    "a second click takes the row out": () => {
        assert.deepStrictEqual(at(["a", "b"], pick(["a", "b"], 0, 1, 0)), [1]);
    },
    "a range adds every row between the anchor and the click, either way": () => {
        const rows = S.rows(["a", "b", "c", "d", "e"]);
        const picked = pick(["a", "b", "c", "d", "e"], 0, 3);
        assert.deepStrictEqual(S.indexes(rows, S.extend(picked, rows, rows[3], 1)), [0, 1, 2, 3]);
        assert.deepStrictEqual(S.indexes(rows, S.extend([rows[1]], rows, rows[1], 4)), [1, 2, 3, 4]);
    },
    "a range without its anchor in the list is refused": () => {
        const rows = S.rows(["a", "b"]);
        assert.strictEqual(S.extend([], rows, "gone", 1), null);
    },
    "tracks that come, go or move leave the other marks alone": () => {
        const list = ["a", "b", "c", "d"];
        const picked = pick(list, 1, 3);
        const next = ["x", "d", "c", "a"];
        assert.deepStrictEqual(at(next, S.kept(picked, list, next)), [1]);
    },
    "a marked track that left and comes back is not marked": () => {
        const list = ["a", "b"];
        const without = S.kept(pick(list, 1), list, ["a"]);
        assert.deepStrictEqual(at(list, S.kept(without, ["a"], list)), []);
    },
    "a copy that takes the place of the marked one is not marked": () => {
        const list = ["a", "b", "a"];
        assert.deepStrictEqual(at(["b", "a"], S.kept(pick(list, 0, 1), list, ["b", "a"])), [0]);
        assert.deepStrictEqual(at(["a", "a", "b"], S.kept(pick(["a", "b"], 0, 1), ["a", "b"], ["a", "a", "b"])), [2]);
    }
};

// name, keys before, rows picked, keys after, rows still picked
const changes = [
    ["a flipped sort drops a repeated track", ["a", "b", "a", "c"], [0], ["c", "a", "b", "a"], []],
    ["a flipped sort keeps a track listed once", ["a", "b", "a", "c"], [1, 3], ["c", "a", "b", "a"], [0, 2]],
    ["a copy dragged past the other drops both marks", ["a", "a", "b"], [0], ["a", "b", "a"], []],
    ["a sync that reorders drops a repeated track", ["a", "a", "b", "c"], [1, 2], ["b", "a", "c", "a"], [0]],
    ["a sync that adds a track elsewhere drops a repeated one", ["a", "b", "a"], [0, 1], ["a", "b", "a", "c"], [1]],
    ["a filter that hides rows drops a repeated track", ["a", "b", "a"], [2], ["a", "a"], []],
    ["an unchanged order keeps every copy", ["a", "b", "a"], [0, 2], ["a", "b", "a"], [0, 2]]
];
for (const [name, before, rows, after, left] of changes)
    cases[name] = () => assert.deepStrictEqual(at(after, S.kept(pick(before, ...rows), before, after)), left);

// a list that reads the same both ways, flipped: the keys stand still, the playlist places don't
cases["copies that trade places are dropped"] = () => {
    const list = ["a", "b", "a"];
    assert.deepStrictEqual(at(list, S.kept(pick(list, 0, 1), list, list, true)), [1]);
};

let failed = 0;
for (const [name, run] of Object.entries(cases)) {
    try {
        run();
    } catch (e) {
        failed++;
        console.error("FAIL " + name + "\n" + e.message);
    }
}
if (failed)
    process.exit(1);
console.log("selection: " + Object.keys(cases).length + " cases ok");
