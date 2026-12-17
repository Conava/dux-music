// node quickshell/tests/floatingfit.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = f => fs.readFileSync(path.join(__dirname, "../Common/" + f), "utf8").replace(".pragma library", "");
const F = new Function(read("Overflow.js") + read("FloatingFit.js") + "; return { fit, floatingDropOrder };")();

const m = { titleMin: 72, pad: 8, gap: 12, cover: 48, title: 168, titleNarrow: 104, heart: 40, freePart: 112, button: 40, play: 72, step: 4, groupGap: 12, narrowAt: 518, sideAt: 480, shuffleAt: 440, nextAt: 340, previousAt: 400 };
const item = type => ({ id: type, type });
const extras = ["details", "speed", "sleep", "device", "addToPlaylist", "volume", "sidePanel"];
const transport = ["shuffle", "previous", "playPause", "next", "repeat"];
const base = {
    cover: true, title: true, heart: true, casting: false, m,
    items: extras.concat(transport).map(item),
    dropOrder: F.floatingDropOrder
};
const run = (width, over) => F.fit(Object.assign({}, base, { width }, over));
const shown = r => new Set(r.keep);

// the thresholds: play always, next from 340, previous above 400, shuffle from 440, the side panel button from 480,
// all of them from 518
const thresholds = [[238, false, false, false, false], [339, false, false, false, false], [340, false, true, false, false], [400, false, true, false, false], [401, true, true, false, false], [439, true, true, false, false], [440, true, true, true, false], [479, true, true, true, false], [480, true, true, true, true], [517, true, true, true, true], [518, true, true, true, true], [640, true, true, true, true], [720, true, true, true, true]];
for (const [width, previous, next, shuffle, side] of thresholds) {
    const r = run(width);
    assert.ok(shown(r).has("playPause"), "play at " + width);
    assert.deepStrictEqual([shown(r).has("previous"), shown(r).has("next"), shown(r).has("shuffle"), shown(r).has("sidePanel")], [previous, next, shuffle, side], "buttons at " + width);
}

// from narrowAt on the side panel button, shuffle, previous, play and next always stay, with and without casting
for (const casting of [false, true]) {
    for (let width = 518; width <= 1000; width++) {
        const kept = shown(run(width, { casting }));
        for (const id of ["sidePanel", "shuffle", "previous", "playPause", "next"])
            assert.ok(kept.has(id), `${id} at ${width} (casting ${casting})`);
        assert.ok(run(width, { casting }).titleRoom >= m.titleMin, `the title keeps its minimum at ${width}`);
    }
}

// narrow: no heart; wide: the heart
assert.deepStrictEqual([run(517).heart, run(518).heart], [false, true]);
assert.strictEqual(run(700).times, undefined, "the pill has no times");
assert.strictEqual(run(700, { heart: false }).heart, false);

// repeat only when everything fits, and it leaves first
assert.ok(!shown(run(518)).has("repeat") && !shown(run(640)).has("repeat"));
const roomy = run(1400, { width: 1400 });
assert.ok(shown(roomy).has("repeat") && roomy.menu.length === 0, "everything fits when it can");

// a wider pill never shows fewer controls than a narrower one, with and without casting
for (const casting of [false, true]) {
    let before = 0;
    for (let width = 238; width <= 1000; width += 2) {
        const count = run(width, { casting }).keep.length;
        assert.ok(count >= before, `fewer controls at ${width} than before (casting ${casting}): ${count} < ${before}`);
        before = count;
    }
}

// from narrowAt on, 112 px between title and buttons stay free: the buttons that fit with it are the ones that stay
const reserved = run(680);
const noReserve = F.fit(Object.assign({}, base, { width: 680, m: Object.assign({}, m, { freePart: m.gap }) }));
assert.ok(noReserve.keep.length > reserved.keep.length, "without the free part more buttons stay in the row");

// shuffle stands apart from the controls, and the side panel button apart from the controls before it: both gaps
// are part of the row's width
const noGap = F.fit(Object.assign({}, base, { width: 600, m: Object.assign({}, m, { groupGap: m.step }) }));
assert.strictEqual(noGap.titleRoom - run(600).titleRoom, 2 * (m.groupGap - m.step), "the gaps after shuffle and before the side panel button take room from the title");
const controlsOnly = transport.filter(t => t !== "repeat").map(item);
const noSide = run(600, { items: controlsOnly });
const noSideNoGap = F.fit(Object.assign({}, base, { width: 600, items: controlsOnly, m: Object.assign({}, m, { groupGap: m.step }) }));
assert.strictEqual(noSideNoGap.titleRoom - noSide.titleRoom, m.groupGap - m.step, "without the side panel button only the gap after shuffle counts");

// buttons leave in the drawing's order and the menu holds what left
const mid = run(640);
assert.deepStrictEqual(mid.keep.concat(mid.menu).sort(), base.items.map(i => i.id).sort(), "every element is in the row or the menu");
const order = F.floatingDropOrder;
const rank = id => order.indexOf(id);
const leftFirst = mid.menu.filter(id => rank(id) >= 0).sort((a, b) => rank(a) - rank(b));
const keptRanks = mid.keep.filter(id => rank(id) >= 0 && !["previous", "next", "shuffle", "sidePanel"].includes(id)).map(rank);
assert.ok(leftFirst.every(id => keptRanks.every(k => rank(id) < k) || id === "repeat"), "the least important leave first");

// casting: the device stays and takes room from the extras, then previous, then next
for (const width of [238, 300, 340, 420, 520, 640]) {
    const r = run(width, { casting: true });
    assert.ok(shown(r).has("device"), "device at " + width);
    assert.ok(!r.menu.includes("device"), "device not in the menu at " + width);
}
const tight = run(420, { casting: true });
assert.ok(shown(tight).has("next") || !shown(tight).has("previous"), "previous goes before next");
assert.ok(shown(run(420, { casting: true })).has("playPause"));
assert.ok(!shown(run(238, { casting: true })).has("next"));

// nothing runs under a button: the title keeps room above the cover and buttons, or its room is 0
for (const casting of [false, true]) {
    for (let width = 238; width <= 760; width += 1) {
        const r = run(width, { casting });
        assert.ok(r.titleRoom >= 0, `title room at ${width}`);
        if (!casting && width >= 280)
            assert.ok(r.titleRoom >= 40, `title room ${r.titleRoom} at ${width}`);
    }
}

// no cover, no title, no buttons beyond play
const bare = F.fit({ width: 300, cover: false, title: false, heart: false, casting: false, m, items: [item("playPause")], dropOrder: F.floatingDropOrder });
assert.deepStrictEqual([bare.keep, bare.menu], [["playPause"], []]);

console.log("floatingfit ok");
