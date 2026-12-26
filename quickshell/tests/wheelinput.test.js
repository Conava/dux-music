// node quickshell/tests/wheelinput.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = f => fs.readFileSync(path.join(__dirname, f), "utf8").replace(".pragma library", "");
const Qt = { NoScrollPhase: 0, ShiftModifier: 1 };
const W = new Function("Qt", read("../Common/WheelInput.js") + "; return { verticalKind, anyAxisDelta, isHorizontal, sidewaysDelta, verticalNotchSteps, flingVelocity };")(Qt);
const wheel = (angle, pixel, phase, modifiers) => ({ angleDelta: { x: 0, y: angle }, pixelDelta: { x: 0, y: pixel || 0 }, phase: phase || 0, modifiers: modifiers || 0 });

// a wheel that reports pixels is still a wheel; only a scroll phase makes a touchpad
for (const [w, kind] of [[wheel(120, 30), "wheel"], [wheel(30), "highResWheel"], [wheel(0), "none"], [wheel(30, 8, 1), "touchpad"]])
    assert.strictEqual(W.verticalKind(w), kind);
assert.strictEqual(W.anyAxisDelta(wheel(120, 8, 1)), 8);
assert.strictEqual(W.isHorizontal(wheel(120, 0, 0, Qt.ShiftModifier)), true);
assert.strictEqual(W.isHorizontal(wheel(120)), false);
assert.strictEqual(W.sidewaysDelta(wheel(240), 50), 100);

// small deltas add up to a step, and turning around starts over
let got = W.verticalNotchSteps(wheel(80), 0);
assert.deepStrictEqual(got, { steps: 0, distance: 80 });
assert.deepStrictEqual(W.verticalNotchSteps(wheel(80), got.distance), { steps: 1, distance: 40 });
assert.deepStrictEqual(W.verticalNotchSteps(wheel(-30), got.distance), { steps: 0, distance: -30 });

// only the last samples of a gesture give the fling, within its limit
const samples = [{ time: 0, delta: 999 }, { time: 90, delta: 10 }, { time: 100, delta: 10 }];
assert.strictEqual(W.flingVelocity(samples, 110, 50, 5000), 1000);
assert.strictEqual(W.flingVelocity(samples, 110, 50, 400), 400);
assert.strictEqual(W.flingVelocity(samples, 300, 50, 5000), 0);

console.log("wheelinput: ok");
