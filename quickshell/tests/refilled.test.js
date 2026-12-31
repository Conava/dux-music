// node quickshell/tests/refilled.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Catalog.js"), "utf8").replace(".pragma library", "");
const C = new Function(source + "; return { refilled };")();

// qmlformat off
const lib = (empty, available = true) => ({ id: "nd", available, noticeCodes: empty ? [{ code: "libraryEmpty" }] : [] });
// qmlformat on
// [before, now] -> read again
const cases = {
    "the music is back": [lib(true), lib(false), ["nd"]],
    "still gone": [lib(true), lib(true), []],
    "never gone": [lib(false), lib(false), []],
    "gone just now": [lib(false), lib(true), []],
    "gone offline, which says nothing about its music": [lib(true), lib(false, false), []]
};
for (const [name, [before, now, wanted]] of Object.entries(cases))
    assert.deepStrictEqual(C.refilled([before], [now]), wanted, name);

console.log("refilled: ok");
