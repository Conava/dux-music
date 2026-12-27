.pragma library
.import "../DCommon/Common/Contrast.js" as Contrast
.import "../DCommon/Common/Hct.js" as Hct
.import "LyricsModel.js" as LyricsModel

// What the karaoke view shows of LyricsModel's items, where, and in which colors.

// The least contrast of each kind of text with every part of the background: the words still to be sung, the lines to
// come, and the lines gone by. Sung words are told by their color: at least `sung`, and `apart` from the unsung ones in
// CIE Lab.
var LEVELS = {
    ready: 13.5,
    waiting: 7.3,
    past: 3.05,
    sung: {
        dark: 6,
        light: 5
    },
    sungLeast: 4.6,
    apart: 45
};
// how much of a voice's color its side takes, and how much more while the voice sings; more of either leaves the text
// less room above the background
var ONE_VOICE = {
    tint: 0.04,
    singing: 0.02
};
var DUET = {
    tint: 0.07,
    singing: 0.05
};
// below this HCT chroma a color is a grey and its hue means nothing
var USABLE_CHROMA = 16;
var SIDE_CHROMA = 48;
var PAST_CHROMA = 24;
// voices this close in hue are taken for one another
var VOICE_HUES_APART = 60;

// the singers of a duet in the order of their colors, none when one voice sings alone
function voices(items) {
    const found = [];
    for (const item of items)
        for (const part of item.parts ?? [])
            if (part.side !== 0 && !found.some(voice => voice.index === part.voiceIndex))
                found.push({
                    index: part.voiceIndex,
                    name: part.voiceName,
                    side: part.side
                });
    return found.sort((a, b) => a.index - b.index);
}

// The lane an item belongs to: -1 the start side, 1 the end side, 0 for a break and for a line sung together or by
// both sides. Background parts don't decide it.
function laneOf(item) {
    if (item.kind !== "line")
        return 0;
    const lead = item.parts.filter(part => !part.background);
    const sides = new Set((lead.length > 0 ? lead : item.parts).map(part => part.side));
    return sides.size === 1 ? sides.values().next().value : 0;
}

function started(item, at, follow) {
    return item.t <= at || item.kind === "line" && item.line <= follow;
}

// Whether a line is being sung, background vocals included.
function isSung(items, i, at) {
    return items[i]?.kind === "line" && items[i].t <= at && LyricsModel.sungUntil(items, i) > at;
}

// The item of a sequence the view is at: the last one that started. The controller's lead moves a line in early, but
// never over one still being sung; that one stays until the next starts, and then goes on in the place above. To and
// from a line for both lanes it waits for either. The song's first item is current from the start.
function cursorIn(items, sequence, at, follow) {
    let cursor = -1;
    for (const i of sequence) {
        const item = items[i];
        if (!started(item, at, follow) && i !== 0)
            break;
        const forBoth = laneOf(item) === 0 || cursor >= 0 && laneOf(items[cursor]) === 0;
        if (item.t > at && items.some((_, other) => other < i && (forBoth || sequence.includes(other)) && isSung(items, other, at)))
            break;
        cursor = i;
    }
    return cursor;
}

// Where the view is: one entry per lane, one lane for one voice and the start and end side for a duet. The cursor is
// the lane's current item, -1 for none yet; the boundary splits the items into those before it, which are past, and
// after it, which are upcoming.
function cursors(items, at, follow, duet) {
    const lanes = (duet ? [-1, 1] : [0]).map(lane => {
        const sequence = [];
        items.forEach((item, i) => {
            if (lane === 0 || laneOf(item) === 0 || laneOf(item) === lane)
                sequence.push(i);
        });
        const cursor = cursorIn(items, sequence, at, follow);
        return {
            lane,
            cursor,
            boundary: cursor
        };
    });
    // a line sung together or a break one lane has left stays behind in the other, which has nothing to show until its
    // own next line starts
    if (lanes.length > 1 && lanes[0].cursor !== lanes[1].cursor)
        for (const lane of lanes)
            if (lane.cursor >= 0 && laneOf(items[lane.cursor]) === 0)
                lane.cursor = -1;
    return lanes;
}

// Whether the lanes stay as they are for these new cursors: the same, or a lane that a clock correction just now set
// back a moment after it moved on.
function keepsLanes(lanes, tracked, movedAt, at, slack) {
    if (tracked.length !== lanes.length)
        return false;
    return tracked.every((now, i) => now.cursor === lanes[i].cursor && now.boundary === lanes[i].boundary || now.cursor >= 0 && now.cursor < lanes[i].cursor && at < movedAt && movedAt - at < slack);
}

// The items with a row: role 0 for a lane's current item, 1 and 2 for the lines after it, -1 for the line before it. A
// line still being sung as the current one started keeps the place above for as long as that one is current, and takes it
// from shorter ones in between. A row at 3 or -2 is hidden: it is where a line enters from and leaves to. So are the ones
// at 0.5 and -0.5, which fade beside the current item: a break, and a line that gave its place up. `lanes` has the places
// in the lanes list a row stands in; each lane counts its own rows, and a line of both takes the outer role.
function windowOf(items, lanes) {
    if (lanes.some(lane => lane.cursor >= items.length || lane.boundary >= items.length))
        return [];
    const rows = new Map();
    const member = (lane, i) => lane.lane === 0 || laneOf(items[i]) === 0 || laneOf(items[i]) === lane.lane;
    const put = (index, role, among) => {
        const row = rows.get(index);
        if (!row) {
            rows.set(index, {
                index,
                role,
                lanes: among
            });
            return;
        }
        row.role = Math.min(row.role, role);
        row.lanes = row.lanes.concat(among);
    };
    lanes.forEach((lane, n) => {
        if (lane.cursor >= 0)
            put(lane.cursor, 0, [n]);
    });
    const levels = lanes.map(() => 0);
    // a lane shows its own next three lines; one with no line yet only the first three to come, or its far-off first
    // line would stand there from the start
    let overall = 0;
    // in a duet the lines to come reach only to the next break: a voice that sings again after minutes isn't shown until
    // the break before it plays
    let horizon = items.length;
    if (lanes.length > 1) {
        const at = Math.max(...lanes.map(lane => Math.max(lane.cursor, lane.boundary)));
        const breakAhead = items.findIndex((item, i) => i > at && item.kind === "break");
        if (breakAhead >= 0)
            horizon = breakAhead;
    }
    for (let i = Math.min(...lanes.map(lane => lane.boundary)) + 1; i < horizon; i++) {
        if (items[i].kind !== "line")
            continue;
        const among = lanes.map((lane, n) => n).filter(n => member(lanes[n], i) && i > lanes[n].boundary);
        if (among.length === 0)
            continue;
        if (among.some(n => lanes[n].cursor >= 0 ? levels[n] >= 3 : overall >= 3))
            continue;
        const level = Math.max(...among.map(n => levels[n])) + 1;
        among.forEach(n => levels[n] = level);
        put(i, level, among);
        overall++;
    }
    // each lane's lines gone by, the newest first
    const gone = lanes.map(lane => {
        const past = [];
        for (let i = lane.cursor >= 0 ? lane.boundary - 1 : lane.boundary; i >= 0; i--)
            if (items[i].kind === "line" && member(lane, i))
                past.push(i);
        return past;
    });
    // whether a line was still sung as its lane moved on from it; one without a line of its own moved with the other
    const newest = Math.max(...lanes.map(lane => lane.cursor));
    const sungOn = (i, lane) => newest >= 0 && LyricsModel.sungUntil(items, i) > items[lane.cursor >= 0 ? lane.cursor : newest].t;
    lanes.forEach((lane, n) => {
        const past = gone[n];
        const oldest = past.filter(i => sungOn(i, lane)).pop();
        // one that stood between a line held above and the current one keeps its place, or the one above would come down
        const stay = oldest === undefined ? past.slice(0, 1) : past.filter((i, back) => {
            const next = back > 0 ? past[back - 1] : lane.cursor;
            return i === oldest || i > oldest && (next < 0 || LyricsModel.sungUntil(items, i) > items[next].t);
        });
        stay.forEach(i => {
            // a line of both lanes leaves with the first of them that has a newer one to show, and takes those above along
            const left = stay.some(shared => shared >= i && gone.some((others, m) => others.includes(shared) && others[0] > shared && !sungOn(i, lanes[m])));
            put(i, left ? -2 : -1, [n]);
            rows.get(i).held = rows.get(i).held || sungOn(i, lane);
        });
        const leaving = past[past.indexOf(stay[stay.length - 1]) + 1];
        if (leaving !== undefined)
            put(leaving, -2, [n]);
        if (past.length > 0 && !stay.includes(past[0]))
            put(past[0], -0.5, [n]);
        if (lane.cursor < 0)
            return;
        for (const [i, role] of [[lane.cursor + 1, 0.5], [lane.cursor - 1, -0.5]])
            if (items[i]?.kind === "break")
                put(i, role, [n]);
    });
    return [...rows.values()].sort((a, b) => a.index - b.index);
}

// Places windowOf's rows, each with its `height` at full size. The current line's top has a fixed place, the lines after
// it stack below and the ones before it above, each lane for itself, so a line change moves its lane up in one step and
// nothing else. room: {height, gap, line, small}, with the height of a row of one line and the share the line after the
// next one is drawn at. What doesn't fit gives way: first the line after the next, then the line before unless it is
// still sung on; then the block moves off its place, and only then everything shrinks.
function place(rows, lanes, room) {
    const gap = room.gap;
    // the block as it is with lines of one row stands in the middle
    const slots = [3 + room.small, 3, 2].map(share => room.line * share + gap * (Math.ceil(share) - 1));
    const fits = slots.findIndex(height => height <= room.height);
    const top = fits < 0 ? 0 : (room.height - slots[fits]) / 2 + (fits < 2 ? room.line + gap : 0);
    const placed = rows.map(row => ({
                index: row.index,
                role: row.role,
                scale: row.role >= 2 ? room.small : 1,
                y: top,
                shown: false
            }));
    const drawn = i => rows[i].height * placed[i].scale;
    // a lane without a line keeps the current place free
    const below = lanes.map(lane => lane.cursor >= 0 ? top - gap : top + room.line);
    const above = lanes.map(() => top);
    for (let i = 0; i < rows.length; i++) {
        if (rows[i].role < 0 || !Number.isInteger(rows[i].role))
            continue;
        placed[i].y = Math.max(...rows[i].lanes.map(n => below[n])) + gap;
        rows[i].lanes.forEach(n => below[n] = placed[i].y + drawn(i));
    }
    for (let i = rows.length - 1; i >= 0; i--) {
        if (rows[i].role >= 0 || !Number.isInteger(rows[i].role))
            continue;
        placed[i].y = Math.min(...rows[i].lanes.map(n => above[n])) - gap - drawn(i);
        rows[i].lanes.forEach(n => above[n] = placed[i].y);
    }
    // the hidden ones beside a current item take no room: they stand in the middle of the gap
    for (let i = 0; i < rows.length; i++) {
        if (Number.isInteger(rows[i].role))
            continue;
        const current = rows.findIndex(row => row.role === 0 && row.lanes.includes(rows[i].lanes[0]));
        const edge = rows[i].role < 0 || current < 0 ? top - gap : top + rows[current].height;
        placed[i].y = edge + (gap - rows[i].height) / 2;
    }
    const kept = placed.filter((row, i) => row.role === 0 || row.role === 1 || rows[i].held && row.role === -1);
    if (kept.length === 0)
        return placed;
    const bottomOf = row => row.y + drawn(placed.indexOf(row));
    const first = Math.min(...kept.map(row => row.y));
    const last = Math.max(...kept.map(bottomOf));
    const fit = Math.min(1, room.height / (last - first));
    const shift = fit < 1 ? 0 : Math.max(0, -first) - Math.max(0, last - room.height);
    for (const row of placed) {
        row.y = fit < 1 ? (row.y - first) * fit : row.y + shift;
        row.scale *= fit;
    }
    for (const row of placed)
        row.shown = kept.includes(row) || (row.role === -1 || row.role === 2) && row.y >= -0.5 && bottomOf(row) <= room.height + 0.5;
    return placed;
}

// The voice that lights each side of the background, -1 for none. The light follows who sings and stays through the
// gaps between lines, so it changes only when the singer does: the voices singing now, else the one that sang last,
// before the first line the one that starts. A line sung together lights both. Background vocals don't count. One voice
// lights the start side all along, whichever side its parts say.
function litSides(items, at, duet) {
    if (!duet)
        return {
            start: 0,
            end: -1
        };
    const sides = {
        start: -1,
        end: -1
    };
    const light = part => {
        if (part.side <= 0)
            sides.start = part.side === 0 ? 0 : part.voiceIndex;
        if (part.side >= 0)
            sides.end = part.side === 0 ? 1 : part.voiceIndex;
    };
    let last = null;
    let singing = false;
    for (const item of items) {
        for (const part of item.parts ?? []) {
            if (part.background)
                continue;
            if (last === null)
                last = part;
            if (part.t > at)
                continue;
            last = part;
            if (at < part.e) {
                light(part);
                singing = true;
            }
        }
        if (item.t > at)
            break;
    }
    if (!singing && last)
        light(last);
    return sides;
}

function towards(from, to, grounds, target) {
    for (let percent = 0; percent < 100; percent += 0.5) {
        const color = Contrast.mix(from, to, percent / 100);
        if (Contrast.worstRatio(color, grounds) >= target)
            return color;
    }
    return Contrast.mix(from, to, 1);
}

function lab(c) {
    const linear = v => v <= 0.04045 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
    const r = linear(c.r);
    const g = linear(c.g);
    const b = linear(c.b);
    const f = t => t > 216 / 24389 ? Math.pow(t, 1 / 3) : (24389 / 27 * t + 16) / 116;
    const x = f((0.4124 * r + 0.3576 * g + 0.1805 * b) / 0.95047);
    const y = f(0.2126 * r + 0.7152 * g + 0.0722 * b);
    const z = f((0.0193 * r + 0.1192 * g + 0.9505 * b) / 1.08883);
    return [116 * y - 16, 500 * (x - y), 200 * (y - z)];
}

// The hues of the three voices and of "together": the cover's own where they stand apart, else spread round the circle.
function voiceHues(accents, fallback) {
    const usable = color => Hct.toHct(color).chroma >= USABLE_CHROMA;
    const hues = [Hct.toHct(usable(accents[0]) ? accents[0] : fallback).hue];
    const room = hue => Math.min(...hues.map(other => Hct.differenceDegrees(hue, other)));
    const widest = () => {
        let best = hues[0];
        for (let step = 15; step < 360; step += 15) {
            const hue = (hues[0] + step) % 360;
            if (room(hue) > room(best))
                best = hue;
        }
        return best;
    };
    for (const accent of accents.slice(1, 3)) {
        const own = Hct.toHct(accent).hue;
        const spread = [120, 240].map(step => (hues[0] + step) % 360).find(hue => room(hue) >= VOICE_HUES_APART);
        hues.push(usable(accent) && room(own) >= VOICE_HUES_APART ? own : spread ?? widest());
    }
    hues.push(widest());
    return hues;
}

// The strongest color of a hue that reads on the background and stands apart from the unsung words.
function vivid(hue, grounds, unsung, least, apart) {
    const reference = lab(unsung);
    let best = null;
    let strength = -1;
    for (let tone = 1; tone < 100; tone++) {
        const color = Hct.fromHct(hue, 120, tone);
        if (Contrast.worstRatio(color, grounds) < least)
            continue;
        const [l, a, b] = lab(color);
        const chroma = Math.hypot(a, b);
        if (chroma > strength && Math.hypot(l - reference[0], a - reference[1], b - reference[2]) >= apart) {
            best = color;
            strength = chroma;
        }
    }
    return best;
}

// Every color of the view from an opaque surface, its text color, the cover's accents and the theme's accent for a
// cover without a color. Any line can sit on any part of the background, so each text color is measured against all of it.
function palette(surface, text, accents, duet, fallback) {
    const levels = duet ? DUET : ONE_VOICE;
    const hues = voiceHues(accents, fallback);
    const grounded = accents.map((accent, i) => {
        const own = Hct.toHct(accent);
        return own.chroma >= USABLE_CHROMA && Hct.differenceDegrees(own.hue, hues[i]) < 1 ? accent : Hct.fromHct(hues[i], SIDE_CHROMA, own.tone);
    });
    const sides = grounded.map(accent => Contrast.mix(surface, accent, levels.tint));
    const singing = grounded.map((accent, i) => Contrast.mix(sides[i], accent, levels.singing));
    const grounds = duet ? [surface].concat(sides, singing) : [surface, sides[0], singing[0]];
    const white = {
        r: 1,
        g: 1,
        b: 1,
        a: 1
    };
    const black = {
        r: 0,
        g: 0,
        b: 0,
        a: 1
    };
    const dark = Contrast.worstRatio(white, grounds) >= Contrast.worstRatio(black, grounds);
    const pole = dark ? white : black;
    const ready = towards(text, pole, grounds, LEVELS.ready);
    const colors = hues.map(hue => vivid(hue, grounds, ready, dark ? LEVELS.sung.dark : LEVELS.sung.light, LEVELS.apart) ?? vivid(hue, grounds, ready, LEVELS.sungLeast, 0) ?? pole);
    const dimmed = color => towards(surface, color, grounds, LEVELS.past);
    const muted = color => {
        const own = Hct.toHct(color);
        return dimmed(Hct.fromHct(own.hue, PAST_CHROMA, own.tone));
    };
    return {
        grounds,
        sides,
        singing,
        sung: colors.slice(0, 3),
        together: colors[3],
        past: colors.slice(0, 3).map(muted),
        pastTogether: muted(colors[3]),
        text: ready,
        ready,
        waiting: towards(surface, ready, grounds, LEVELS.waiting),
        gone: dimmed(ready)
    };
}
