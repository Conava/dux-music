// node quickshell/tests/format.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/Format.js"), "utf8").replace(".pragma library", "");
const F = new Function(source + "; return { compactCount };")();

// an online service's count, rounded to its unit: one decimal below 10, a rounding up to 1000 moves to the next unit
const table = [
    [0, null],
    [-5, null],
    [NaN, null],
    [Infinity, null],
    [1, { "value": 1, "unit": 0 }],
    [999, { "value": 999, "unit": 0 }],
    [999.5, { "value": 1, "unit": 1 }],
    [1000, { "value": 1, "unit": 1 }],
    [1049, { "value": 1, "unit": 1 }],
    [1250, { "value": 1.3, "unit": 1 }],
    [9950, { "value": 10, "unit": 1 }],
    [12345, { "value": 12, "unit": 1 }],
    [999950, { "value": 1, "unit": 2 }],
    [7.2e6, { "value": 7.2, "unit": 2 }],
    [1.2e9, { "value": 1.2, "unit": 3 }],
    [1e12, { "value": 1000, "unit": 3 }]
];
for (const [n, want] of table)
    assert.deepStrictEqual(F.compactCount(n), want, String(n));

console.log("format.test.js: ok");
