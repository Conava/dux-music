.pragma library
.import "../DCommon/Common/Contrast.js" as Contrast
.import "../DCommon/Common/Hct.js" as Hct
.import "LyricsModel.js" as LyricsModel

// What the karaoke view shows of LyricsModel's items, where, and in which colors.

// The least contrast of each kind of text with every part of the background: sung words, the words the current line still
// has to go, lines to come and lines gone by. The steps between them tell the kinds apart from across a room, also over a
// grey cover, whose voices have no hue. A duet's sung text stops short of white and black, where the voices' colors would
// look the same.
var ONE_VOICE = {
    dark: {
        sung: 13.5,
        ready: 6.2,
        waiting: 4.6,
        past: 3.05
    },
    light: {
        sung: 14,
        ready: 6.6,
        waiting: 4.6,
        past: 3.05
    },
    tint: 0.04,
    singing: 0.02
};
var DUET = {
    dark: {
        sung: 11,
        ready: 5.9,
        waiting: 4.6,
        past: 3.05
    },
    light: {
        sung: 13,
        ready: 6.6,
        waiting: 4.6,
        past: 3.05
    },
    // how much of a voice's color its side takes, and how much more while the voice sings; more of either leaves the
    // text less room above the background
    tint: 0.07,
    singing: 0.05
};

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

// The second voice's accent: the theme's own, unless that is a grey or the first voice's hue, as some themes have it.
// Then it takes the first voice's strength on a hue a sixth of the way round. A grey first voice stays grey.
function secondAccent(first, second) {
    const a = Hct.toHct(first);
    const b = Hct.toHct(second);
    if (a.chroma < 16 || b.chroma >= a.chroma / 2 && Hct.differenceDegrees(a.hue, b.hue) >= 30)
        return second;
    return Hct.fromHct((a.hue + 60) % 360, a.chroma, b.tone);
}

function towards(from, to, grounds, target) {
    for (let percent = 0; percent < 100; percent += 0.5) {
        const color = Contrast.mix(from, to, percent / 100);
        if (Contrast.worstRatio(color, grounds) >= target)
            return color;
    }
    return Contrast.mix(from, to, 1);
}

// A voice's color, lighter or darker until it reaches the target. The tone changes alone, so it keeps the most of its hue.
function strengthen(accent, pole, grounds, target) {
    const { hue, chroma, tone } = Hct.toHct(accent);
    for (let step = tone; step > 0 && step < 100; step += pole.r > 0 ? 1 : -1) {
        const color = Hct.fromHct(hue, chroma, step);
        if (Contrast.worstRatio(color, grounds) >= target)
            return color;
    }
    return pole;
}

// Every color of the view from an opaque surface, its text color and the voices' accents. Any line can sit on any
// part of the background, so each text color is measured against all of it.
function palette(surface, text, accents, duet) {
    const levels = duet ? DUET : ONE_VOICE;
    const sides = accents.map(accent => Contrast.mix(surface, accent, levels.tint));
    const singing = accents.map((accent, i) => Contrast.mix(sides[i], accent, levels.singing));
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
    const pole = Contrast.worstRatio(white, grounds) >= Contrast.worstRatio(black, grounds) ? white : black;
    const least = pole === white ? levels.dark : levels.light;
    const sung = accents.map(accent => strengthen(accent, pole, grounds, least.sung));
    const bright = towards(text, pole, grounds, least.sung);
    return {
        grounds,
        sides,
        singing,
        sung,
        past: sung.map(color => towards(surface, color, grounds, least.past)),
        together: bright,
        pastTogether: towards(surface, bright, grounds, least.past),
        ready: towards(surface, bright, grounds, least.ready),
        waiting: towards(surface, bright, grounds, least.waiting)
    };
}
