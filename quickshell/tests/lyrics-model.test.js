// node quickshell/tests/lyrics-model.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/LyricsModel.js"), "utf8").replace(".pragma library", "");
const L = new Function(source + "; return { buildItems, centreItem, isBackstep, layoutRows, fillEdge, smoothEdge, isRtl, partLayouts, rowHeight, plainItems };")();

const line = (t, e, x = "words", background = false) => ({ t, e, move: 0.5, parts: [{ x, background, w: [] }] });
const kinds = items => items.map(item => item.kind).join(" ");

// buildItems
assert.strictEqual(kinds(L.buildItems([line(6, 8)], 5)), "break line", "a 6 s intro is a break");
assert.strictEqual(kinds(L.buildItems([line(4, 8)], 5)), "line", "a 4 s intro is not");
assert.strictEqual(kinds(L.buildItems([line(0, 2), line(8, 9)], 5)), "line break line", "a 6 s gap is a break");
assert.strictEqual(kinds(L.buildItems([line(0, 2), line(6, 9)], 5)), "line line", "a 4 s gap is not");
const blank = L.buildItems([line(0, 3), line(3, 20, " "), line(20, 22)], 5);
assert.strictEqual(kinds(blank), "line break line", "a blank LRC line opens a break, not a row");
assert.deepStrictEqual([blank[1].t, blank[1].e], [3, 20], "the break spans the blank line");
assert.strictEqual(kinds(L.buildItems([line(0, 3), line(3, 4, ""), line(4, 6)], 5)), "line line", "a short blank line leaves no row");
const notes = L.buildItems([line(0, 9, "♪"), line(9, 14), line(14, 22, "♫ ♪"), line(22, 24)], 5);
assert.strictEqual(kinds(notes), "break line break line", "a line of notes is a break");
const vocals = [{ t: 0, e: 2, move: 0.5, parts: [{ x: "lead", background: false }, { x: "ooh", background: true }] }, line(2, 3, "ooh", true)];
assert.deepStrictEqual(L.buildItems(vocals, 5).map(item => item.text), ["lead\nooh", "ooh"], "background vocals stay in their line and as a line of their own");

// centreItem: a break from 2 to 8 between lines 0 and 1
const items = L.buildItems([line(0, 2), line(8, 10)], 5);
assert.strictEqual(L.centreItem(items, 1, 0), 0, "the line being sung");
assert.strictEqual(L.centreItem(items, 3, 0), 1, "the break wins once it starts");
assert.strictEqual(L.centreItem(items, 7.75, 1), 2, "the next line wins before it starts, once the controller moved on");
assert.strictEqual(L.centreItem(items, 7.75, 0), 1, "not before the controller moved on");

// isBackstep: the row moved on at 10 s
assert.strictEqual(L.isBackstep(3, 10, 2, 9.4, 1.5), true, "a small correction keeps the row");
assert.strictEqual(L.isBackstep(3, 10, 2, 8, 1.5), false, "a seek back doesn't");
assert.strictEqual(L.isBackstep(3, 10, 4, 10.5, 1.5), false, "forward is no step back");
assert.strictEqual(L.isBackstep(3, 10, 1, 9.4, 1.5), true, "two short lines back within the slack are a correction too");

// fillEdge
const segments = [{ x0: 0, x1: 100, t: 10, e: 12 }, { x0: 100, x1: 200, t: 12, e: 13 }];
assert.strictEqual(L.fillEdge(segments, 9, true, 20), -20, "the lead waits behind the row before the first cue");
assert.strictEqual(L.fillEdge(segments, 11, true, 0), 50, "linear inside a cue");
assert.strictEqual(L.fillEdge(segments, 11, true, 20) + 10, 50, "the soft lead is centred on the sung position");
assert.strictEqual(L.fillEdge(segments, 12, true, 20) + 10, 100, "the second cue starts where the first ended");
assert.strictEqual(L.fillEdge(segments, 13, true, 20), 200, "the row's last cue lights the row's end");
assert.strictEqual(L.fillEdge(segments, 20, true, 0), 200, "full after the last cue");
assert.strictEqual(L.fillEdge(segments, Infinity, true, 0), 200, "a line behind the centre is full");
assert.strictEqual(L.fillEdge(segments, 10.1, false, 0), 100, "without the sweep a started cue fills at once");
assert.strictEqual(L.smoothEdge(segments, 9, 20, 0.24), -20, "smoothing starts no earlier than half a window");
const instant = [{ x0: 0, x1: 100, t: 10, e: 10 }];
assert.ok(L.smoothEdge(instant, 10, 0, 0.24) > 0 && L.smoothEdge(instant, 10, 0, 0.24) < 100, "a cue with no length glides");

assert.strictEqual(L.isRtl("123 שלום"), true, "digits don't decide");
assert.strictEqual(L.isRtl("hello שלום"), false);

// layoutRows: one pixel per character
const measure = text => text.length;
const rows = L.layoutRows("aaa bbb", [{ start: 0, end: 4, t: 0, e: 2 }, { start: 4, end: 7, t: 2, e: 4 }], 4, measure);
assert.deepStrictEqual(rows.map(row => row.text), ["aaa", "bbb"], "wraps at the space");
assert.deepStrictEqual(rows[1].segments, [{ x0: 0, x1: 3, t: 2, e: 4 }], "a row's cues count from its own start");
assert.deepStrictEqual(L.layoutRows("aaaaaa", [], 4, measure).map(row => row.text), ["aaaa", "aa"], "a word wider than the row breaks");

console.log("lyrics-model ok");

// lines sung together
const V = new Function(source + "; return { leadEnd, sungRows, followOffset, followRows, sungUntil, sweeping };")();
const voice = (t, e, extra = {}) => ({ kind: "line", t, e, parts: [{ t, e, background: false, ...extra }] });
const sungAt = (list, centre, at) => V.sungRows(list, centre, at, 0.3);

// Sweet Child O' Mine from 4:44, two voices whose lines overlap for seconds
const sweet = [voice(284.6, 287.8), voice(286.0, 287.4), voice(287.8, 289.6), voice(288.9, 291.7), voice(289.7, 291.3)];
assert.deepStrictEqual(sungAt(sweet, 0, 285), [0]);
assert.deepStrictEqual(sungAt(sweet, 1, 286.5), [0, 1], "both voices at once");
assert.deepStrictEqual(sungAt(sweet, 1, 287.5), [0], "the finished voice leaves, the other stays");
assert.deepStrictEqual(sungAt(sweet, 2, 288.0), [2], "a line ending where the next starts is no overlap");
assert.deepStrictEqual(sungAt(sweet, 3, 289.1), [2, 3]);
assert.deepStrictEqual(sungAt(sweet, 4, 289.8), [3, 4]);
assert.deepStrictEqual(sungAt(sweet, 4, 291.5), [3]);
assert.deepStrictEqual(sungAt(sweet, 4, 295), [3], "after all of them the last to end stays current");

const long = [voice(0, 10), voice(1, 2), voice(3, 4), voice(5, 6)];
assert.deepStrictEqual([sungAt(long, 1, 1.5), sungAt(long, 1, 2.5), sungAt(long, 2, 3.5), sungAt(long, 3, 7)], [[0, 1], [0], [0, 2], [0]], "a long line stays while short ones pass below it");

const plainly = [voice(0, 2), voice(2, 4), voice(4, 6)];
assert.deepStrictEqual([sungAt(plainly, 1, 1.8), sungAt(plainly, 1, 3), sungAt(plainly, 1, 5)], [[1], [1], [1]], "without overlap only the centre line, early and after its end too");
assert.deepStrictEqual(sungAt([voice(0, 2.2), voice(2, 4)], 1, 2.1), [1], "a breath of overlap doesn't move the view");

assert.deepStrictEqual(sungAt([voice(0, Infinity), voice(2, 4)], 1, 3), [1], "an endless line isn't held");
assert.deepStrictEqual(sungAt([voice(0, 120, { open: true }), voice(2, 4)], 1, 3), [1], "nor one whose end was guessed");
assert.deepStrictEqual(sungAt([voice(0, 9), voice(2, Infinity)], 1, 20), [1]);
const backing = { kind: "line", t: 0, e: 9, parts: [{ t: 0, e: 9, background: true }] };
assert.deepStrictEqual(sungAt([backing, voice(2, 4)], 1, 3), [1], "background vocals alone don't hold a line");
assert.deepStrictEqual(sungAt([voice(0, 2), { kind: "break", t: 2, e: 9 }], 1, 3), [1]);
assert.deepStrictEqual(sungAt([], -1, 3), []);
assert.strictEqual(V.leadEnd({ kind: "line", parts: [{ e: 4, background: false }, { e: 9, background: true }] }), 4);

// followOffset: a 400 px view with 50 px faded edges
assert.strictEqual(V.followOffset(500, 500, 560, 400, 50), 330, "one line is centred");
assert.strictEqual(V.followOffset(400, 500, 560, 400, 50), 280, "lines sung together are centred as a block");
assert.strictEqual(V.followOffset(100, 500, 560, 400, 50), 210, "a tall block keeps its newest line clear of the edge");
assert.strictEqual(V.followOffset(0, 100, 500, 400, 50), 100, "a line taller than the view is centred by itself");

// what the view follows in playback, in rows of the heights given: never back up, whichever voice ends first
const scrolled = (list, heights, view) => {
    const top = i => heights.slice(0, i).reduce((sum, h) => sum + h, 0);
    const offsets = [];
    let followed = null;
    for (let at = list[0].t; at < list[list.length - 1].e + 3; at += 0.05) {
        const centre = list.reduce((last, item, i) => item.t <= at ? i : last, 0);
        followed = V.followRows(sungAt(list, centre, at), followed);
        const { first, last } = followed;
        offsets.push(V.followOffset(top(first), top(last), top(last) + heights[last], view, 50));
    }
    return offsets;
};
for (const [name, list] of [["the second voice ends first", sweet], ["a long line over short ones", long], ["no overlap", plainly]])
    for (const heights of [list.map(() => 60), list.map((_, i) => 60 + i % 3 * 120)])
        for (const view of [400, 180]) {
            const offsets = scrolled(list, heights, view);
            assert.ok(offsets.every((y, i) => i === 0 || y >= offsets[i - 1]), `${name}: the view only goes down (${view} px)`);
            assert.ok(offsets[offsets.length - 1] > offsets[0]);
        }
assert.deepStrictEqual(V.followRows([3], { first: 3, last: 4 }), { first: 3, last: 4 }, "the voice above sings on alone: the view stays");
assert.deepStrictEqual(V.followRows([4], { first: 3, last: 4 }), { first: 4, last: 4 }, "the voice below sings on alone");
assert.deepStrictEqual(V.followRows([1, 2], null), { first: 1, last: 2 }, "after a seek it starts from what is sung");
assert.strictEqual(V.followRows([], null), null);

// sungUntil: when nothing of a line is sung any more
const ends = [voice(0, 4), { kind: "line", t: 4, e: 9, parts: [{ t: 4, e: 6, background: false }, { t: 5, e: 9, background: true }] }, voice(10, 60, { open: true }), voice(12, Infinity, { open: true, w: [{ t: 12 }, { t: 15 }] }), voice(14, Infinity, { open: true })];
assert.deepStrictEqual(ends.map((_, i) => V.sungUntil(ends, i)), [4, 9, 12, 15, Infinity], "background vocals count; an end nobody gave is the next line's start, or the last word's");

// sweeping: the clock runs per frame only while words fill, with the smoothing's half window around them
const worded = { kind: "line", t: 10, e: 14, parts: [{ t: 10, e: 14, w: [{ t: 10 }] }] };
assert.deepStrictEqual([9.8, 9.9, 12, 14.1, 14.2].map(at => V.sweeping(worded, at, 0.24)), [false, true, true, true, false]);
assert.strictEqual(V.sweeping({ kind: "line", t: 10, e: 14, parts: [{ t: 10, e: 14, w: [] }] }, 12, 0.24), false, "a line without words has nothing to sweep");
assert.strictEqual(V.sweeping({ kind: "break", t: 10, e: 20 }, 12, 0.24), true);

console.log("lyrics together ok");

// the fade of a line without word timing
const F = new Function(source + "; return { fadeBegun, fadeCue };")();
for (const fade of [0.075, 0.15, 0.3])
    for (let start = 0.2; start < 400; start += 0.37) {
        const cue = F.fadeCue(start, fade);
        assert.ok(F.fadeBegun(start, fade, cue), `the sample taken on time finds the fade of ${start} s begun`);
        assert.ok(!F.fadeBegun(start, fade, cue - 0.002), "and comes no later than it has to");
    }
assert.strictEqual(F.fadeCue(0, 0.15), 0, "a line at the start is sampled from 0");
assert.ok(F.fadeBegun(0, 0.15, 0));


// readings in Latin letters: below their line, counted into the row's height, and only where there is one
const metrics = { advanceWidth: text => text.length * 10, lineHeight: 20, font: "lead" };
const small = { advanceWidth: text => text.length * 8, lineHeight: 12, font: "small" };
const withReading = L.partLayouts([{ x: "привет мир", w: [], latin: "privet mir" }, { x: "oh", w: [], latin: "" }], 65, metrics, small, 4);
assert.deepStrictEqual(withReading[0].latin, ["privet", "mir"], "the reading wraps at the line's own width, in the smaller font");
assert.deepStrictEqual([withReading[0].latinRowHeight, withReading[0].latinFont], [12, "small"]);
assert.deepStrictEqual(withReading[1].latin, []);
assert.strictEqual(withReading[1].y, 2 * 20 + 2 * 12 + 4, "the next part starts below the reading");
assert.strictEqual(L.rowHeight({ kind: "line" }, withReading, 40, 8, 4), 2 * 20 + 2 * 12 + 4 + 20 + 16);
assert.deepStrictEqual(L.plainItems(["Γεια", "oh"], ["Geia", ""]).map(item => item.latin), ["Geia", ""]);
assert.deepStrictEqual(L.plainItems(["Γεια"]).map(item => item.latin), [""]);
console.log("lyrics fade ok");
