// node quickshell/tests/floatingfit.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = f => fs.readFileSync(path.join(__dirname, "../Common/" + f), "utf8").replace(".pragma library", "");
const F = new Function(read("Overflow.js") + read("FloatingFit.js") + "; return { fit, floatingDropOrder };")();

const m = { titleMin: 72, pad: 8, gap: 12, cover: 48, title: 168, titleNarrow: 104, heart: 40, free: 112, button: 40, play: 56, step: 4, narrowAt: 510, nextAt: 340, previousAt: 400 };
const item = type => ({ id: type, type });
const extras = ["details", "speed", "sleep", "device", "addToPlaylist", "volume", "queue", "lyrics"];
const transport = ["shuffle", "previous", "playPause", "next", "repeat"];
const base = {
    cover: true, title: true, heart: true, timesWidth: 80, casting: false, m,
    items: extras.concat(transport).map(item),
    dropOrder: F.floatingDropOrder
};
const run = (width, over) => F.fit(Object.assign({}, base, { width }, over));
const shown = r => new Set(r.keep);

// the drawing's thresholds: play always, next from 340, previous above 400, all three from 510
const thresholds = [[238, false, false], [339, false, false], [340, false, true], [400, false, true], [401, true, true], [509, true, true], [510, true, true], [640, true, true], [720, true, true]];
for (const [width, previous, next] of thresholds) {
    const r = run(width);
    assert.ok(shown(r).has("playPause"), "play at " + width);
    assert.strictEqual(shown(r).has("previous"), previous, "previous at " + width);
    assert.strictEqual(shown(r).has("next"), next, "next at " + width);
}

// narrow: no times, no heart; wide: both
assert.deepStrictEqual([run(509).times, run(509).heart, run(510).times, run(510).heart], [false, false, true, true]);
assert.strictEqual(run(700, { timesWidth: 0 }).times, false, "no times element, no times");
assert.strictEqual(run(700, { heart: false }).heart, false);

// shuffle and repeat only when everything fits, and they leave first
assert.ok(!shown(run(510)).has("shuffle") && !shown(run(640)).has("repeat"));
const roomy = run(1400, { width: 1400 });
assert.ok(shown(roomy).has("shuffle") && shown(roomy).has("repeat") && roomy.menu.length === 0, "everything fits when it can");

// a wider pill never shows fewer controls than a narrower one, with and without casting and times
for (const casting of [false, true]) {
    for (const timesWidth of [0, 80, 130]) {
        let before = 0;
        for (let width = 238; width <= 1000; width += 2) {
            const count = run(width, { casting, timesWidth }).keep.length;
            assert.ok(count >= before, `fewer controls at ${width} than before (casting ${casting}, times ${timesWidth}): ${count} < ${before}`);
            before = count;
        }
    }
}

// buttons leave in the drawing's order and the menu holds what left
const mid = run(640);
assert.deepStrictEqual(mid.keep.concat(mid.menu).sort(), base.items.map(i => i.id).sort(), "every element is in the row or the menu");
const order = F.floatingDropOrder;
const rank = id => order.indexOf(id);
const leftFirst = mid.menu.filter(id => rank(id) >= 0).sort((a, b) => rank(a) - rank(b));
const keptRanks = mid.keep.filter(id => rank(id) >= 0 && id !== "previous" && id !== "next").map(rank);
assert.ok(leftFirst.every(id => keptRanks.every(k => rank(id) < k) || id === "shuffle" || id === "repeat"), "the least important leave first");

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
    for (const timesWidth of [0, 80, 200]) {
        for (let width = 238; width <= 760; width += 1) {
            const r = run(width, { casting, timesWidth });
            assert.ok(r.titleRoom >= 0, `title room at ${width}`);
            if (!casting && timesWidth <= 80 && width >= 280)
                assert.ok(r.titleRoom >= 40, `title room ${r.titleRoom} at ${width}`);
        }
    }
}

// long labels: a wide times text takes room from the buttons, not from the title below its minimum
const longTimes = run(640, { timesWidth: 190 });
const shortTimes = run(640, { timesWidth: 60 });
assert.ok(longTimes.keep.length <= shortTimes.keep.length, "a long times text leaves fewer buttons");
assert.ok(longTimes.titleRoom >= 100);

// no cover, no title, no buttons beyond play
const bare = F.fit({ width: 300, cover: false, title: false, heart: false, timesWidth: 0, casting: false, m, items: [item("playPause")], dropOrder: F.floatingDropOrder });
assert.deepStrictEqual([bare.keep, bare.menu], [["playPause"], []]);

console.log("floatingfit ok");
