// node quickshell/tests/autopanel.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const src = fs.readFileSync(path.join(__dirname, "../Common/AutoPanel.js"), "utf8").replace(".pragma library", "");
const { move } = new Function(src + "; return { move };")();

// a wide window with a song playing and the panel closed
const base = {
    "ready": true,
    "panel": "",
    "auto": false,
    "closed": false,
    "returns": false,
    "blocked": false,
    "loaded": true,
    "playing": true,
    "width": 1500,
    "minWidth": 1152,
    "slack": 24
};
const own = { "panel": "queue", "auto": true };
const user = { "panel": "queue", "auto": false };

const table = [
    ["opens with a song playing in a wide window", {}, "open"],
    ["opens at exactly the comfortable width", { "width": 1152 }, "open"],
    ["stays closed one pixel under it", { "width": 1151 }, ""],
    ["waits until the window and the player are known", { "ready": false }, ""],
    ["stays closed after the user closed it", { "closed": true }, ""],
    ["stays closed while paused", { "playing": false }, ""],
    ["stays closed with nothing loaded", { "loaded": false, "playing": false }, ""],
    ["stays closed under the full view", { "blocked": true }, ""],
    ["closes its own panel when the window gets too narrow", Object.assign({ "width": 1151 }, own), "close"],
    ["keeps its own panel while paused", Object.assign({ "playing": false }, own), ""],
    ["keeps its own panel under the full view", Object.assign({ "blocked": true }, own), ""],
    ["closes its own panel under the full view when too narrow", Object.assign({ "blocked": true, "width": 700 }, own), "close"],
    ["closes its own panel once nothing is loaded", Object.assign({ "loaded": false, "playing": false }, own), "close"],
    ["leaves a panel the user opened when narrow", Object.assign({ "width": 700 }, user), ""],
    ["leaves a panel the user opened with nothing loaded", Object.assign({ "loaded": false }, user), ""],
    ["brings a panel back only clear of the limit", { "returns": true, "auto": true, "width": 1175 }, ""],
    ["brings it back clear of the limit", { "returns": true, "auto": true, "width": 1176 }, "open"],
    ["brings it back while paused", { "returns": true, "auto": true, "playing": false }, "open"],
    ["doesn't bring it back with nothing loaded", { "returns": true, "auto": true, "loaded": false }, ""],
    ["doesn't bring it back after the user closed one", { "returns": true, "closed": true }, ""]
];

for (const [name, change, want] of table)
    assert.strictEqual(move(Object.assign({}, base, change)), want, name);

console.log("autopanel: all tests passed");
