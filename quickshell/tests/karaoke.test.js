// node quickshell/tests/karaoke.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = f => fs.readFileSync(path.join(__dirname, f), "utf8").replace(".pragma library", "").replace(/\.import .*\n/g, "");
const hex = h => ({ r: parseInt(h.slice(1, 3), 16) / 255, g: parseInt(h.slice(3, 5), 16) / 255, b: parseInt(h.slice(5, 7), 16) / 255, a: 1 });
const Qt = { color: hex, rgba: (r, g, b, a) => ({ r, g, b, a, toString: () => "#" + [r, g, b].map(v => Math.round(v * 255).toString(16).padStart(2, "0")).join("") }) };
const Hct = new Function("Qt", read("../DCommon/Common/Hct.js") + "; return { fromHct, toHct, differenceDegrees };")(Qt);
const Contrast = new Function("Qt", read("../DCommon/Common/Contrast.js") + "; return { ratio, mix, worstRatio };")(Qt);
const Scheme = new Function("Qt", "Hct", read("../Common/Scheme.js") + "; return { fromSeed };")(Qt, Hct);
const LyricsModel = new Function(read("../Common/LyricsModel.js") + "; return { sungUntil };")();
const K = new Function("Contrast", "Hct", "LyricsModel", "\"use strict\";" + read("../Common/Karaoke.js") + "; return { voices, laneOf, isSung, cursors, windowOf, keepsLanes, place, litSides, palette };")(Contrast, Hct, LyricsModel);

const part = (side, t, e, extra = {}) => ({ side, t, e, voiceIndex: side > 0 ? 1 : 0, voiceName: "", chorus: false, background: false, x: "x", ...extra });
const line = (...parts) => ({ kind: "line", t: parts[0].t, e: parts[0].e, parts });
const pause = (t, e) => ({ kind: "break", t, e });

// voices
assert.deepStrictEqual(K.voices([pause(0, 6), line(part(1, 6, 8, { voiceName: "Bea" })), line(part(-1, 8, 9)), line(part(0, 9, 10, { chorus: true }))]), [{ index: 0, name: "", side: -1 }, { index: 1, name: "Bea", side: 1 }], "each singer once, in order, the chorus left out");
assert.deepStrictEqual(K.voices([line(part(0, 0, 1))]), [], "one voice has no legend");

const numbered = items => items.map((item, i) => Object.assign(item, { line: i }));
const shownRoles = (items, lanes) => K.windowOf(items, lanes).map(r => `${r.index}:${r.role}`).join(" ");

// windowOf: the line before, the current item, the next lines past a break, and one hidden row at each end
const one = centre => [{ lane: 0, cursor: centre, boundary: centre }];
const song = [line(part(0, 0, 2)), line(part(0, 2, 4)), line(part(0, 4, 6)), pause(6, 20), line(part(0, 20, 22)), line(part(0, 22, 24)), line(part(0, 24, 26))];
assert.strictEqual(shownRoles(song, one(2)), "0:-2 1:-1 2:0 3:0.5 4:1 5:2 6:3", "a break ahead is no upcoming line, but has its row ready");
assert.strictEqual(shownRoles(song, one(4)), "1:-2 2:-1 3:-0.5 4:0 5:1 6:2", "the break just left keeps its row to fade out");
assert.strictEqual(shownRoles(song, one(3)), "1:-2 2:-1 3:0 4:1 5:2 6:3", "a break shows while it plays");
assert.strictEqual(shownRoles(song, one(6)), "4:-2 5:-1 6:0", "nothing after the last line");
assert.deepStrictEqual(K.windowOf([], one(-1)), [], "no lines");

// cursors, one voice: a line being sung isn't led away from; the next one's start moves the view on
const overlapping = numbered([line(part(0, 10, 14)), line(part(0, 12, 16)), line(part(0, 16.5, 18))]);
const solo = (items, at, follow = -1) => K.cursors(items, at, follow, false)[0].cursor;
assert.deepStrictEqual([9, 11.9, 12, 16.4, 16.5].map(at => solo(overlapping, at)), [0, 0, 1, 1, 2]);
assert.strictEqual(solo(overlapping, 11.8, 1), 0, "the controller's lead doesn't move a line while it is sung");
assert.strictEqual(solo(overlapping, 16.2, 2), 2, "once it has been sung, the lead moves the next one in early");
const backToBack = numbered([line(part(0, 0, 2)), line(part(0, 2, 4))]);
assert.deepStrictEqual([[1.8, 1], [1.99, 1], [2, 1]].map(([at, follow]) => solo(backToBack, at, follow)), [0, 0, 1], "a line that ends where the next starts keeps its place to its last word");
const backed = numbered([line(part(0, 0, 2), part(0, 1, 3, { background: true })), line(part(0, 3.5, 5))]);
assert.deepStrictEqual([2.5, 3.1].map(at => solo(backed, at, 1)), [0, 1], "background vocals are singing too");
const openEnded = numbered([line(part(0, 0, 90, { open: true })), line(part(0, 4, 90, { open: true }))]);
assert.deepStrictEqual([K.isSung(openEnded, 0, 3.9), K.isSung(openEnded, 0, 4)], [true, false], "without an end a line is sung until the next one starts");

// a long line under short ones: it holds the place above, lit, and the short ones pass below it
const long = numbered([line(part(0, 0, 10)), line(part(0, 1, 2)), line(part(0, 3, 4)), line(part(0, 5, 6)), line(part(0, 11, 12)), line(part(0, 13, 14))]);
const longAt = at => shownRoles(long, K.cursors(long, at, -1, false));
assert.deepStrictEqual([1, 3, 5, 11].map(longAt), ["0:-1 1:0 2:1 3:2 4:3", "0:-1 1:-0.5 2:0 3:1 4:2 5:3", "0:-1 2:-0.5 3:0 4:1 5:2", "2:-2 3:-1 4:0 5:1"]);

// laneOf: the side a line is sung at, 0 for a break and for lines sung together
assert.deepStrictEqual([line(part(-1, 0, 1)), line(part(1, 0, 1)), line(part(0, 0, 1)), pause(0, 1), line(part(-1, 0, 1), part(1, 0, 1)), line(part(1, 0, 1), part(0, 0, 1, { background: true }))].map(K.laneOf), [-1, 1, 0, 0, 0, 1], "background parts don't decide");

// Sweet Child O' Mine from 4:38: the voices' lines overlap for seconds
const sweet = numbered([
    line(part(-1, 284.6, 287.8)),
    line(part(1, 286.0, 287.4)),
    line(part(1, 287.8, 289.6)),
    line(part(-1, 288.9, 291.7)),
    line(part(1, 289.7, 291.3)),
]);
const lanes = at => K.cursors(sweet, at, -1, true).map(l => l.cursor);
assert.deepStrictEqual([285, 286.5, 287.6, 287.9, 289.0, 289.8, 291.5].map(lanes), [
    [0, -1], [0, 1], [0, 1], [0, 2], [3, 2], [3, 4], [3, 4],
], "each lane holds its line until that voice's next one starts");
const roles = at => shownRoles(sweet, K.cursors(sweet, at, -1, true));
assert.strictEqual(roles(286.5), "0:0 1:0 2:1 3:1 4:2", "both lanes show their own line, each with its own next ones");
assert.strictEqual(roles(285), "0:0 1:1 2:2 3:1", "a lane that hasn't started has no current line");
assert.strictEqual(roles(289.8), "0:-1 1:-2 2:-1 3:0 4:0", "the lines before stay in their lanes");

// a line sung together takes both lanes as it starts; one still being sung goes on in the place above
const trio = numbered([line(part(-1, 0, 4)), line(part(1, 3, 6.5)), line(part(0, 6, 8, { chorus: true })), line(part(-1, 8, 10)), line(part(1, 9, 11))]);
const trioAt = (at, follow = -1) => K.cursors(trio, at, follow, true).map(l => l.cursor);
assert.deepStrictEqual([3.5, 6.5, 7.9, 8.5, 9.5].map(at => trioAt(at)), [[0, 1], [2, 2], [2, 2], [3, -1], [3, 4]], "after it, a lane waits empty for its own next line");
assert.deepStrictEqual(trioAt(5.8, 2), [0, 1], "it comes early only when neither voice sings");
assert.strictEqual(shownRoles(trio, K.cursors(trio, 6.1, -1, true)), "0:-1 1:-1 2:0 3:1 4:1");
assert.strictEqual(shownRoles(trio, K.cursors(trio, 8.5, -1, true)), "0:-2 1:-2 2:-1 3:0 4:1");

// a break holds both lanes
const gap = numbered([line(part(-1, 0, 4)), line(part(1, 1, 5)), pause(5, 20), line(part(-1, 20, 24)), line(part(1, 22, 26))]);
assert.deepStrictEqual(K.cursors(gap, 6, -1, true).map(l => l.cursor), [2, 2]);
assert.strictEqual(shownRoles(gap, K.cursors(gap, 6, -1, true)), "0:-1 1:-1 2:0 3:1 4:1");

// alternating voices: each lane shows its own next lines
const alt = numbered([-1, 1, -1, 1, -1, 1, -1, 1].map((side, i) => line(part(side, i * 2, i * 2 + 2))));
assert.strictEqual(shownRoles(alt, K.cursors(alt, 0.5, -1, true)), "0:0 1:1 2:1 3:2 4:2 6:3", "a lane with no line yet shows only the first three to come, the other its own three");
assert.strictEqual(shownRoles(alt, K.cursors(alt, 3.5, -1, true)), "0:0 1:0 2:1 3:1 4:2 5:2 6:3 7:3", "both lanes show their own three");

// keepsLanes: a clock correction right after a lane moved on doesn't bring it back, however far its line was
const was = [{ lane: -1, cursor: 5, boundary: 5 }, { lane: 1, cursor: 4, boundary: 4 }];
const back = [{ lane: -1, cursor: 3, boundary: 3 }, { lane: 1, cursor: 4, boundary: 4 }];
assert.strictEqual(K.keepsLanes(was, back, 10, 9.8, 1.5), true, "two lines back within the slack");
assert.strictEqual(K.keepsLanes(was, back, 10, 7, 1.5), false, "a real seek back");
assert.strictEqual(K.keepsLanes(was, was, 10, 11, 1.5), true, "nothing moved");
assert.strictEqual(K.keepsLanes(was, [{ lane: -1, cursor: 6, boundary: 6 }, was[1]], 10, 9.8, 1.5), false, "forward moves on");

// a break after a line sung together, with the second voice silent before it: the clock stepping through the break and
// the overlapping lines after it never reorders or moves the rows
const after = [line(part(-1, 0, 4)), line(part(1, 3, 6)), line(part(0, 6, 8, { chorus: true })), line(part(-1, 8, 10)), line(part(-1, 10.5, 13)), pause(13, 40),
    line(part(1, 40, 42)), line(part(1, 42.4, 44.2)), line(part(-1, 43.5, 46.5)), line(part(1, 44, 45))].map((item, i) => Object.assign(item, { line: i }));
const seen = new Set();
for (let at = 13.1; at < 39; at += 0.25)
    seen.add(JSON.stringify(K.windowOf(after, K.cursors(after, at, -1, true))));
assert.strictEqual(seen.size, 1, "the rows hold their levels through the break");
assert.strictEqual(shownRoles(after, K.cursors(after, 20, -1, true)), "1:-2 2:-2 3:-2 4:-1 5:0 6:1 7:2 8:1 9:3", "each lane's next lines stand on their own levels");

// duet horizon: the second voice sings only after a long break, minutes from the verses before it
const verses = [line(part(-1, 0, 4)), line(part(-1, 5, 9)), line(part(-1, 10, 14)), pause(14, 60), line(part(1, 60, 62)), line(part(1, 62.4, 64)), line(part(-1, 63, 66)), line(part(1, 63.5, 65))].map((item, i) => Object.assign(item, { line: i }));
const shownAt = at => K.windowOf(verses, K.cursors(verses, at, -1, true)).map(r => r.index);
assert.ok([1, 6, 11].every(at => shownAt(at).every(i => i < 4)), "no line of the voice that comes after the break shows during the verses");
assert.deepStrictEqual(shownAt(20).filter(i => i > 3).sort(), [4, 5, 6, 7], "during the break the lines after it show, each lane its own");

// place
const room = { height: 400, gap: 10, line: 40, small: 0.5 };
const placedAt = (items, lanes, room, height = () => 40) => K.place(K.windowOf(items, lanes).map(row => Object.assign(row, { height: height(row.index) })), lanes, room);
const visible = placed => placed.filter(p => p.shown).map(p => [p.role, p.y, p.scale]);
const plain = numbered(Array.from({ length: 8 }, (_, i) => line(part(0, i * 3, i * 3 + 3))));
assert.deepStrictEqual(visible(placedAt(plain, one(3), room)), [[-1, 115, 1], [0, 165, 1], [1, 215, 1], [2, 265, 0.5]], "three lines at full size around the middle, the one after them small");
assert.deepStrictEqual(visible(placedAt(plain, one(0), room)).map(r => r[1]), [165, 215, 265], "the current line has its place from the first line on");
assert.deepStrictEqual(visible(placedAt(plain, one(3), { ...room, height: 165 })).map(r => r[0]), [-1, 0, 1], "the small line gives way first");
assert.deepStrictEqual(visible(placedAt(plain, one(3), { ...room, height: 120 })).map(r => r[0]), [0, 1], "then the line before");
const tall = visible(placedAt(plain, one(3), { ...room, height: 60 }));
assert.deepStrictEqual(tall.map(r => r[0]), [0, 1], "then everything shrinks");
assert.ok(tall[0][1] >= 0 && tall[1][1] + tall[1][2] * 40 <= 60.01);
assert.deepStrictEqual(visible(placedAt(long, K.cursors(long, 3, -1, false), { ...room, height: 140 })).map(r => r[0]), [-1, 0, 1], "a line still being sung doesn't give way");
const withBreak = placedAt(song, one(2), room);
assert.deepStrictEqual(withBreak.filter(p => p.role > 0 && p.role <= 1).map(p => [p.shown, p.y]), [[false, 190], [true, 215]], "a hidden break sits in the gap and takes no room");
const both = placedAt(sweet, K.cursors(sweet, 286.5, -1, true), room, i => i === 0 ? 80 : 40);
assert.deepStrictEqual([0, 1, 2, 3].map(i => both.find(p => p.index === i).y), [165, 165, 215, 255], "two lanes share the current line's place, and each stacks its own lines below");

// through whole songs, in steps as fine as frames: a line being sung is always there at full size, no line ever moves
// back down, a lane moves only as its own current line changes, and rows never overlap
const random = seed => () => (seed = (seed * 16807) % 2147483647) / 2147483647;
for (let seed = 1; seed <= 40; seed++) {
    const next = random(seed);
    const duet = seed % 2 === 0;
    let t = next() * 3;
    const lines = [];
    const ends = { "-1": 0, 0: 0, 1: 0 };
    for (let i = 0; i < 24; i++) {
        const side = !duet || next() < 0.15 ? 0 : next() < 0.5 ? -1 : 1;
        const e = t + 1 + next() * 4;
        lines.push(line(part(side, t, e)));
        ends[side] = Math.max(ends[side], e);
        // half of the lines start before the one before them ends
        t = next() < 0.5 ? t + 0.5 + next() * (e - t) : e + next() * 2;
    }
    const items = numbered(lines);
    const heights = items.map(() => 40 * (1 + Math.floor(next() * 3)));
    let before = null;
    for (let at = 0; at < t + 3; at += 0.05) {
        const started = items.filter(item => item.t <= at).length - 1;
        const follow = at >= (items[started + 1]?.t ?? Infinity) - 0.6 ? started + 1 : started;
        const lanes = K.cursors(items, at, follow, duet);
        const placed = placedAt(items, lanes, { height: 5000, gap: 10, line: 40, small: 0.5 }, i => heights[i]);
        const where = new Map(placed.filter(p => p.shown).map(p => [p.index, p]));
        items.forEach((_, i) => {
            if (K.isSung(items, i, at))
                assert.strictEqual(where.get(i)?.scale, 1, `song ${seed} at ${at.toFixed(2)}: line ${i} is sung, big and in view`);
        });
        for (const [i, now] of where) {
            const was = before?.where.get(i);
            if (!was)
                continue;
            assert.ok(now.y <= was.y + 0.01, `song ${seed} at ${at.toFixed(2)}: line ${i} never goes back`);
            if (lanes.every((lane, n) => lane.cursor === before.lanes[n].cursor))
                assert.strictEqual(now.y, was.y, `song ${seed}: nothing moves between line changes`);
        }
        const shown = [...where.values()];
        for (const a of shown)
            for (const b of shown)
                if (a.index < b.index && (K.laneOf(items[a.index]) === K.laneOf(items[b.index]) || K.laneOf(items[a.index]) * K.laneOf(items[b.index]) === 0))
                    assert.ok(a.y + a.scale * heights[a.index] <= b.y + 0.01, `song ${seed} at ${at.toFixed(2)}: ${a.index} over ${b.index}`);
        before = { where, lanes };
    }
}

// litSides: the voice that lights each side of the background, steady between lines
const duet = [line(part(-1, 0, 4)), line(part(1, 3, 6)), line(part(0, 6, 8, { chorus: true })), line(part(-1, 10, 12))];
const lit = at => K.litSides(duet, at, true);
assert.deepStrictEqual(lit(-5), { start: 0, end: -1 }, "before the first line, its singer");
assert.deepStrictEqual(lit(1), { start: 0, end: -1 });
assert.deepStrictEqual(lit(3.5), { start: 0, end: 1 }, "two voices at once");
assert.deepStrictEqual(lit(5), { start: -1, end: 1 }, "the other voice sings on alone");
assert.deepStrictEqual(lit(7), { start: 0, end: 1 }, "a line sung together");
assert.deepStrictEqual(lit(9), { start: 0, end: 1 }, "the gap after it keeps the light");
assert.deepStrictEqual(lit(10.5), { start: 0, end: -1 });
assert.deepStrictEqual(lit(13), { start: 0, end: -1 }, "the gap after the last line keeps it too");
assert.deepStrictEqual(K.litSides([line(part(-1, 0, 4)), line(part(1, 6, 9))], 5, true), { start: 0, end: -1 }, "a gap between two voices keeps the first");
assert.deepStrictEqual(K.litSides([line(part(-1, 0, 4, { voiceIndex: 2 }))], 1, true), { start: 2, end: -1 }, "a third voice in its own color");
const echoed = [line(part(-1, 0, 4), part(-1, 1, 6, { background: true }), part(1, 2, 5, { background: true }))];
assert.deepStrictEqual(K.litSides(echoed, 5, true), { start: 0, end: -1 }, "background vocals don't count");
const alone = [line(part(0, 0, 2)), line(part(0, 5, 7))];
assert.deepStrictEqual([-1, 1, 3, 6, 9].map(at => K.litSides(alone, at, false).start), [0, 0, 0, 0, 0], "one voice never changes");
assert.deepStrictEqual(K.litSides([line(part(1, 0, 2)), line(part(1, 5, 7))], 3, false), { start: 0, end: -1 }, "one voice on the end side still lights the start");

// palette: what is to be sung, what has been and what comes next are told apart over any cover
const lab = c => {
    const linear = v => v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
    const [r, g, b] = [c.r, c.g, c.b].map(linear);
    const f = t => t > 216 / 24389 ? Math.cbrt(t) : (24389 / 27 * t + 16) / 116;
    const x = f((0.4124 * r + 0.3576 * g + 0.1805 * b) / 0.95047), y = f(0.2126 * r + 0.7152 * g + 0.0722 * b), z = f((0.0193 * r + 0.1192 * g + 0.9505 * b) / 1.08883);
    return [116 * y - 16, 500 * (x - y), 200 * (y - z)];
};
const distance = (a, b) => Math.hypot(...lab(a).map((v, i) => v - lab(b)[i]));
const seeds = ["#d03a2c", "#ffd400", "#00c853", "#0047ff", "#7a1fa2", "#00bcd4", "#ff6f00", "#e91e63", "#808080", "#000000", "#101418", "#ffffff", "#f4f1ea", "#5b4636"];
const themeAccent = isLight => hex(Scheme.fromSeed("#6750a4", isLight).primary.toString());
const covers = isLight => {
    const found = [];
    for (const seed of seeds) {
        const s = Scheme.fromSeed(seed, isLight);
        for (const greyed of [false, true]) {
            const of = role => {
                const c = Hct.toHct(hex(s[role].toString()));
                return hex(Hct.fromHct(c.hue, greyed ? 0 : c.chroma, c.tone).toString());
            };
            found.push({ name: `${seed}${greyed ? " greyed" : ""}`, surface: of("surface"), text: of("surfaceText"), accents: [of("primary"), of("tertiary"), of("secondary")] });
        }
        // a cover's own color as every accent, not toned by a scheme
        found.push({ name: `${seed} raw`, surface: hex(s.surface.toString()), text: hex(s.surfaceText.toString()), accents: [hex(seed), hex(seed), hex(seed)] });
    }
    return found;
};
for (const duet of [false, true]) for (const isLight of [false, true]) {
    const least = {}, most = {};
    const note = (name, value) => {
        least[name] = Math.min(least[name] ?? 999, value);
        most[name] = Math.max(most[name] ?? 0, value);
    };
    for (const cover of covers(isLight)) {
        const p = K.palette(cover.surface, cover.text, cover.accents, duet, themeAccent(isLight));
        const on = color => Contrast.worstRatio(color, p.grounds);
        const voices = duet ? 3 : 1;
        const sung = p.sung.slice(0, voices).concat(duet ? [p.together] : []);
        note("ready", on(p.ready));
        note("waiting", on(p.waiting));
        note("ready to waiting", Contrast.ratio(p.ready, p.waiting));
        note("ready chroma", Math.hypot(...lab(p.ready).slice(1)));
        note("text", on(p.text));
        for (const [i, color] of sung.entries()) {
            note("sung", on(color));
            note("sung from ready", distance(color, p.ready));
            note("sung from waiting", distance(color, p.waiting));
            for (const other of sung.slice(i + 1))
                note("voices apart", distance(color, other));
        }
        for (const color of p.past.slice(0, voices).concat([p.gone])) {
            note("past", on(color));
            note("waiting to past", Contrast.ratio(p.waiting, color));
        }
    }
    const mode = `${duet ? "duet" : "one voice"}, ${isLight ? "light" : "dark"}`;
    console.log(`${mode}: ${Object.entries(least).map(([name, value]) => `${name} ${value.toFixed(2)}`).join(", ")}`);
    for (const [name, value] of Object.entries({ ready: 10, waiting: 7, "ready to waiting": 1.3, text: 10, sung: 4.5, "sung from ready": 40, "sung from waiting": 25, past: 3, "waiting to past": 2, ...(duet ? { "voices apart": 25 } : {}) }))
        assert.ok(least[name] >= value, `${mode} ${name}: ${least[name]}`);
    assert.ok(most.past <= 3.4, `${mode} past lines stay dim: ${most.past}`);
    assert.ok(most["ready chroma"] <= 20, `${mode} unsung text is neutral: ${most["ready chroma"]}`);
}
// a cover without a usable color takes the theme's accent
const flat = covers(false).find(cover => cover.name === "#808080 greyed");
const hueOf = color => Hct.toHct(color).hue;
assert.ok(Hct.differenceDegrees(hueOf(K.palette(flat.surface, flat.text, flat.accents, false, themeAccent(false)).sung[0]), hueOf(themeAccent(false))) < 8, "a grey cover takes the theme's hue");
const red = hex("#ffb4a8");
assert.ok(Hct.differenceDegrees(hueOf(K.palette(flat.surface, flat.text, [red, red, red], false, themeAccent(false)).sung[0]), hueOf(red)) < 8, "a cover's color is kept");

console.log("karaoke ok");
