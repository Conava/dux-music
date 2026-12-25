.pragma library

// no words, only space or notes
function isBlank(text) {
    return /^[\s♩♪♫♬]*$/.test(text);
}

// A gap longer than breakGap seconds before a line, also before the first one, is an instrumental break.
// LRC marks a gap with a blank timed line and no end time, so blank lines only end the line before them. Some sources,
// YouTube Music among them, write a line of notes there instead.
function buildItems(lines, breakGap) {
    const items = [];
    let previousEnd = 0;
    for (let i = 0; i < lines.length; i++) {
        const line = lines[i];
        const parts = line.parts;
        if (parts.every(part => isBlank(part.x)))
            continue;
        if (line.t - previousEnd > breakGap)
            items.push({
                kind: "break",
                line: i,
                t: previousEnd,
                e: line.t,
                move: line.move
            });
        items.push({
            kind: "line",
            line: i,
            t: line.t,
            e: line.e,
            move: line.move,
            parts,
            text: parts.map(part => part.x).join("\n")
        });
        if (Number.isFinite(line.e))
            previousEnd = Math.max(previousEnd, line.e);
    }
    return items;
}

function plainItems(lines, latin) {
    return lines.map((text, i) => ({
                kind: "plain",
                line: i,
                text,
                latin: latin?.[i] ?? ""
            }));
}

// The break being played wins over the line before it, and the line moving in early wins over the break.
function centreItem(items, at, followIndex) {
    let centre = 0;
    for (let i = 0; i < items.length; i++) {
        const item = items[i];
        if (item.t > at && item.line > followIndex)
            break;
        if (item.t <= at || (item.kind === "line" && item.line <= followIndex))
            centre = i;
    }
    return centre;
}

// A corrected clock can step back a moment right after the view moved on.
function isBackstep(centre, centredAt, tracked, at, slack) {
    return tracked >= 0 && tracked < centre && at < centredAt && centredAt - at < slack;
}

// Cues in text order, each with its character range and an end that never runs past the next cue.
function cueSpans(part) {
    const cues = part.w ?? [];
    const byTime = cues.map(cue => cue.t).sort((a, b) => a - b);
    const spans = [];
    let offset = 0;
    for (const cue of cues) {
        const next = byTime.find(t => t > cue.t) ?? Infinity;
        spans.push({
            start: offset,
            end: offset + cue.x.length,
            t: cue.t,
            e: Math.min(part.e, next, cue.e > cue.t ? cue.e : Infinity)
        });
        offset += cue.x.length;
    }
    return spans;
}

// Character ranges of the rows the text wraps into. Text without spaces breaks between cues, and
// a token wider than a row breaks between characters.
function layoutRows(text, spans, maxWidth, measure) {
    const tokens = [];
    if (/\s/.test(text.trim())) {
        const pattern = /\S+/g;
        let match;
        while ((match = pattern.exec(text)) !== null)
            tokens.push([match.index, match.index + match[0].length]);
    } else if (spans.length > 0) {
        for (const span of spans)
            tokens.push([span.start, span.end]);
    } else {
        tokens.push([0, text.length]);
    }
    const rows = [];
    let row = null;
    for (const [start, end] of tokens) {
        if (row && measure(text.slice(row.start, end)) <= maxWidth) {
            row.end = end;
            continue;
        }
        if (row)
            rows.push(row);
        row = {
            start,
            end
        };
        while (row.end - row.start > 1 && measure(text.slice(row.start, row.end)) > maxWidth) {
            let cut = row.start + 1;
            while (cut + 1 < row.end && measure(text.slice(row.start, cut + 1)) <= maxWidth)
                cut++;
            rows.push({
                start: row.start,
                end: cut
            });
            row = {
                start: cut,
                end: row.end
            };
        }
    }
    if (row)
        rows.push(row);
    return rows.map(range => {
        const rowText = text.slice(range.start, range.end);
        return {
            text: rowText,
            width: measure(rowText),
            segments: rowSegments(text, range, spans, measure)
        };
    });
}

// The pixel stretch of each cue inside a row. A cue split over two rows splits its time in proportion.
function rowSegments(text, range, spans, measure) {
    const segments = [];
    for (const span of spans) {
        const from = Math.max(span.start, range.start);
        const to = Math.min(span.end, range.end);
        if (from >= to)
            continue;
        const length = Math.max(1, span.end - span.start);
        const duration = Number.isFinite(span.e) ? span.e - span.t : 0;
        segments.push({
            x0: measure(text.slice(range.start, from)),
            x1: measure(text.slice(range.start, to)),
            t: span.t + duration * (from - span.start) / length,
            e: span.t + duration * (to - span.start) / length
        });
    }
    return segments;
}

function partLayouts(parts, width, lead, background, gap) {
    let y = 0;
    return parts.map(part => {
        const metrics = part.background ? background : lead;
        const rows = layoutRows(part.x || " ", cueSpans(part), width, text => metrics.advanceWidth(text));
        const rowHeight = Math.ceil(metrics.lineHeight);
        // the reading in Latin letters, below in the smaller font
        const latin = part.latin ? layoutRows(part.latin, [], width, text => background.advanceWidth(text)).map(row => row.text) : [];
        const latinRowHeight = Math.ceil(background.lineHeight);
        const layout = {
            part,
            rows,
            rowHeight,
            font: metrics.font,
            latin,
            latinRowHeight,
            latinFont: background.font,
            y
        };
        y += partHeight(layout) + gap;
        return layout;
    });
}

function partHeight(layout) {
    return layout.rows.length * layout.rowHeight + layout.latin.length * layout.latinRowHeight;
}

function layoutsHeight(layouts, gap) {
    return layouts.reduce((sum, layout) => sum + partHeight(layout), 0) + Math.max(0, layouts.length - 1) * gap;
}

function rowHeight(item, layouts, breakSize, padding, gap) {
    return (item.kind === "break" ? breakSize : layoutsHeight(layouts, gap)) + padding * 2;
}

// How far into the row the fill reaches, in pixels from the row's reading start: each started cue
// sweeps across its own span over its own time, and without the sweep it fills at once.
function fillEdge(segments, at, sweep, lead) {
    // the soft lead reaches past the edge, so the edge runs behind the sung position by half its length and the
    // soft stretch is centred on it; only the row's last cue catches up, to light the row's end
    const end = segments.reduce((far, segment) => Math.max(far, segment.x1), 0);
    let edge = -lead;
    for (const segment of segments) {
        if (segment.t > at)
            continue;
        const progress = sweep && segment.e > segment.t ? Math.min(1, (at - segment.t) / (segment.e - segment.t)) : 1;
        const from = segment.x0 - lead / 2;
        const to = segment.x1 < end ? segment.x1 - lead / 2 : segment.x1;
        edge = Math.max(edge, from + (to - from) * progress);
    }
    return edge;
}

// The times outside which smoothEdge no longer changes for a row.
function sweepRange(segments, window) {
    if (segments.length === 0)
        return {
            from: 0,
            to: 0
        };
    return {
        from: Math.min(...segments.map(segment => segment.t)) - window,
        to: Math.max(...segments.map(segment => Math.max(segment.t, segment.e))) + window
    };
}

// The edge jumps across a word sung in a few frames and snaps to the end of one cut short. Averaging
// it over a window centred on the clock turns every jump into a glide of the window's length that
// starts half a window early, since the cue times are known ahead.
function smoothEdge(segments, at, lead, window) {
    const taps = 7;
    let edge = 0;
    let total = 0;
    for (let i = 0; i < taps; i++) {
        const weight = Math.min(i + 1, taps - i);
        edge += weight * fillEdge(segments, at + window * (i / (taps - 1) - 0.5), true, lead);
        total += weight;
    }
    return edge / total;
}

// Whether a part without word timing has begun its fade to the sung color, which is centred on its start.
function fadeBegun(start, fade, at) {
    return at + fade / 2 >= start;
}

// When to sample the position so the fade begins on time: just past the threshold, or rounding could miss it.
function fadeCue(start, fade) {
    return Math.max(0, start - fade / 2 + 0.001);
}

// The first strong character decides, so digits and punctuation do not count.
function isRtl(text) {
    for (let i = 0; i < text.length; i++) {
        const code = text.charCodeAt(i);
        if ((code >= 0x0590 && code <= 0x08FF) || (code >= 0xFB1D && code <= 0xFDFF) || (code >= 0xFE70 && code <= 0xFEFF))
            return true;
        if ((code >= 0x41 && code <= 0x5A) || (code >= 0x61 && code <= 0x7A) || (code >= 0xC0 && code <= 0x58F) || (code >= 0x900 && code <= 0x1FFF) || (code >= 0x2E80 && code <= 0xA4CF) || (code >= 0xAC00 && code <= 0xD7AF))
            return false;
    }
    return false;
}

// when the singing of an item ends, background parts left out
function leadEnd(item) {
    if (item.kind !== "line")
        return item.e;
    const lead = item.parts.filter(part => !part.background);
    return Math.max(...(lead.length > 0 ? lead : item.parts).map(part => part.e));
}

// The end up to which a line stays lit after a later one took the centre. An endless or guessed end would hold it
// for the rest of the song, and background vocals keep their own size and color anyway.
function heldEnd(item) {
    if (item.kind !== "line")
        return -Infinity;
    const lead = item.parts.filter(part => !part.background);
    const end = leadEnd(item);
    return lead.length > 0 && !lead.some(part => part.open) && Number.isFinite(end) ? end : -Infinity;
}

// The items lit together: the centre one and the earlier lines it overlaps, as far as they are still sung. When all of
// them are done, the one that ended last.
function sungRows(items, centre, at, minOverlap) {
    const current = items[centre];
    if (!current)
        return [];
    if (current.kind !== "line")
        return [centre];
    const rows = [];
    for (let i = 0; i < centre; i++)
        if (heldEnd(items[i]) > current.t + minOverlap)
            rows.push(i);
    rows.push(centre);
    const sung = rows.filter(i => leadEnd(items[i]) > at);
    return sung.length > 0 ? sung : [rows.reduce((last, i) => leadEnd(items[i]) >= leadEnd(items[last]) ? i : last)];
}

// The rows the view follows, first and last of a block, from the ones lit together and the block before. In playback the
// block only grows or moves down: when the voice that began last ends first, the one above sings on where it stands.
// Without a block before, after a seek, it is what is lit.
function followRows(rows, before) {
    if (rows.length === 0)
        return null;
    return {
        first: Math.max(rows[0], before?.first ?? 0),
        last: Math.max(rows[rows.length - 1], before?.last ?? 0)
    };
}

// When nothing of an item is sung any more, background vocals included. An end the source didn't give counts up to the
// next item or its own last word.
function sungUntil(items, i) {
    const item = items[i];
    if (item.kind !== "line")
        return item.e;
    const next = items[i + 1]?.t ?? Infinity;
    return Math.max(...item.parts.map(part => part.open ? Math.max(Math.min(part.e, next), ...(part.w ?? []).map(cue => cue.t)) : part.e));
}

// Whether an item changes between the controller's samples: a break's ring, or words that fill. The smoothing spreads
// them half its window to either side.
function sweeping(item, at, window) {
    if (item.kind === "break")
        return true;
    return item.kind === "line" && item.parts.some(part => part.w.length > 0 && at >= sweepStart(part, window) && at < sweepEnd(part, window));
}

function sweepStart(part, window) {
    return Math.max(0, part.t - window / 2);
}

function sweepEnd(part, window) {
    return part.e + window / 2;
}

// The content position that centres the rows from firstTop to lastBottom. When they don't fit, the last one stays
// clear of the faded edges.
function followOffset(firstTop, lastTop, lastBottom, height, fade) {
    const low = lastBottom + fade - height;
    const high = lastTop - fade;
    if (low > high)
        return (lastTop + lastBottom - height) / 2;
    return Math.max(low, Math.min(high, (firstTop + lastBottom - height) / 2));
}
