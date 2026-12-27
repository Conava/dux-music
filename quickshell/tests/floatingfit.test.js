// node quickshell/tests/floatingfit.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/FloatingFit.js"), "utf8").replace(".pragma library", "");
const F = new Function(source + "; return { fit };")();

// fixed with cover and title: 2*8 pad + 48 cover + (4 + 40) ⋮ + 160 transport (40 + 4 + 72 + 4 + 40) + 2*12 gaps = 292;
// shuffle adds 40 + 12, the heart 40, and the title wants 200
const m = { pad: 8, gap: 12, cover: 48, heart: 40, button: 40, play: 72, step: 4, groupGap: 12, titleMin: 200 };
const run = width => F.fit({ width, m });

// width, then what shows (shuffle, heart)
const cases = [
    ["both fit", 700, true, true],
    ["both fit, just", 584, true, true],
    ["shuffle goes first", 583, false, true],
    ["the heart stays while the title keeps its minimum", 532, false, true],
    ["the heart goes next", 531, false, false],
    ["the title ellipsizes with nothing left to drop", 300, false, false]
];
for (const [name, width, shuffle, heart] of cases)
    assert.deepStrictEqual(run(width), { "shuffle": shuffle, "heart": heart }, name);

// nothing reappears at a narrower width
let before = run(1000);
for (let width = 999; width >= 0; width--) {
    const r = run(width);
    assert.ok((before.shuffle || !r.shuffle) && (before.heart || !r.heart), `something came back at ${width}`);
    before = r;
}

console.log("floatingfit ok");
