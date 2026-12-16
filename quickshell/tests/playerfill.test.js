// node quickshell/tests/playerfill.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/PlayerFill.js"), "utf8").replace(".pragma library", "");
const F = new Function(source + "; return { fillWidth, ratioOf, fillX };")();

// a 720 px player, 64 px high: the circle is 64, the track 656
const W = 720, H = 64;
const cases = [
    ["0:00 is the circle around the cover", 0, 64],
    ["halfway", 0.5, 392],
    ["the end covers the player", 1, 720],
    ["past the end clamps", 2, 720],
    ["before the start clamps", -1, 64]
];
for (const [name, ratio, width] of cases)
    assert.strictEqual(F.fillWidth(ratio, W, H), width, name);

assert.strictEqual(F.fillWidth(0.5, 64, H), 64, "no track when the player is as wide as it is high");
assert.strictEqual(F.fillWidth(0.5, 40, H), 64, "a player narrower than its height keeps the circle");

assert.strictEqual(F.ratioOf(75, 150), 0.5, "halfway");
assert.strictEqual(F.ratioOf(10, 0), 0, "an unknown length is 0");
assert.strictEqual(F.ratioOf(200, 150), 1, "past the end clamps");

assert.strictEqual(F.fillX(0.5, W, H, false), 0, "the fill starts at the left edge");
assert.strictEqual(F.fillX(0.5, W, H, true), W - 392, "right to left: it ends at the right edge");
assert.strictEqual(F.fillX(1, W, H, true), 0, "right to left: the end covers the player");

console.log("playerfill ok");
