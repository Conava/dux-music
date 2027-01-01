// node quickshell/tests/shelfdrag.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/ShelfDrag.js"), "utf8").replace(".pragma library", "");
const D = new Function(source + "; return { clamp, slot, shift };")();

// a search field, a small bar and a tall shelf, 10 apart: they stand at 0, 110 and 180
const heights = [100, 60, 300];
const slot = (from, current, top) => D.slot(heights, 10, from, current, top);

// a tall shelf going up passes a bar as soon as its top is above the bar's middle
assert.strictEqual(slot(2, 2, 180), 2);
assert.strictEqual(slot(2, 2, 141), 2);
assert.strictEqual(slot(2, 2, 139), 1);
// and stays there until it is a gap further down again, so it can't flicker
assert.strictEqual(slot(2, 1, 149), 1);
assert.strictEqual(slot(2, 1, 151), 2);
assert.strictEqual(slot(2, 2, 0), 0);
// a small one going down passes a tall one with its bottom edge
assert.strictEqual(slot(1, 1, 270), 1);
assert.strictEqual(slot(1, 1, 271), 2);

// the drag stops where the first and the last shelf stand
assert.strictEqual(D.clamp(heights, 10, 2, -500), -180);
assert.strictEqual(D.clamp(heights, 10, 2, 500), 0);
assert.strictEqual(D.clamp(heights, 10, 0, 500), 380);
assert.strictEqual(D.clamp(heights, 10, 0, 40), 40);

// those between the old and the new place give way by the dragged one's height and the gap
const shifts = (from, to) => heights.map((h, i) => D.shift(heights, 10, from, to, i));
assert.deepStrictEqual(shifts(2, 2), [0, 0, 0]);
assert.deepStrictEqual(shifts(2, 0), [310, 310, 0]);
assert.deepStrictEqual(shifts(0, 2), [0, -110, -110]);
assert.deepStrictEqual(shifts(1, 2), [0, 0, -70]);
