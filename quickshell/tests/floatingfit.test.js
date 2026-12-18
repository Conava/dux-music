// node quickshell/tests/floatingfit.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/FloatingFit.js"), "utf8").replace(".pragma library", "");
const F = new Function(source + "; return { fit };")();

// fixed with cover and title: 2*8 pad + 48 cover + (4 + 40) ⋮ + 160 transport (40 + 4 + 72 + 4 + 40) + 2*12 gaps = 292;
// shuffle adds 40 + 12, the heart 40, and the title wants 200
const m = { pad: 8, gap: 12, cover: 48, heart: 40, button: 40, play: 72, step: 4, groupGap: 12, titleMin: 200 };
const run = (width, over) => F.fit(Object.assign({ width, cover: true, title: true, heart: true, shuffle: true, m }, over));

// width, asked for (shuffle, heart), then what shows (shuffle, heart)
const cases = [
    ["both fit", 700, true, true, true, true],
    ["both fit, just", 584, true, true, true, true],
    ["shuffle goes first", 583, true, true, false, true],
    ["the heart stays while the title keeps its minimum", 532, true, true, false, true],
    ["the heart goes next", 531, true, true, false, false],
    ["the title ellipsizes with nothing left to drop", 300, true, true, false, false],
    ["without a heart shuffle stays longer", 544, true, false, true, false],
    ["without a heart shuffle still goes", 543, true, false, false, false],
    ["shuffle hidden in the surface stays hidden", 700, false, true, false, true],
    ["no title means no heart and nothing drops", 250, true, true, true, false, { "title": false }],
    ["no cover gives the title its room", 532, true, true, true, true, { "cover": false }]
];
for (const [name, width, shuffle, heart, wantShuffle, wantHeart, over] of cases)
    assert.deepStrictEqual(run(width, Object.assign({ shuffle, heart }, over)), { "shuffle": wantShuffle, "heart": wantHeart }, name);

// the order never flips and nothing reappears at a narrower width
for (const asked of [[true, true], [true, false], [false, true]]) {
    let before = run(1000, { shuffle: asked[0], heart: asked[1] });
    for (let width = 999; width >= 0; width--) {
        const r = run(width, { shuffle: asked[0], heart: asked[1] });
        assert.ok(!r.shuffle || r.heart || !asked[1], `shuffle without the heart at ${width}`);
        assert.ok((before.shuffle || !r.shuffle) && (before.heart || !r.heart), `something came back at ${width}`);
        before = r;
    }
}

console.log("floatingfit ok");
