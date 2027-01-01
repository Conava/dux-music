.pragma library

// Where a dragged Home shelf goes, for a column of shelves of different heights. No QML here, so
// tests/shelfdrag.test.js runs it under node.

// how far the shelf can be dragged: to the first and the last place of the column
function clamp(heights, spacing, from, dy) {
    const span = list => list.reduce((sum, h) => sum + h + spacing, 0);
    return Math.max(-span(heights.slice(0, from)), Math.min(span(heights.slice(from + 1)), dy));
}

// The place of the shelf whose top edge is at `top`: it passes another one when its leading edge passes that one's
// middle where it stands now. current: the place it has, kept within the gap between the two thresholds.
function slot(heights, spacing, from, current, top) {
    const middles = [];
    let y = 0;
    heights.forEach((h, i) => {
        if (i === from)
            return;
        middles.push(y + h / 2);
        y += h + spacing;
    });
    let to = current;
    while (to > 0 && top < middles[to - 1])
        to--;
    while (to < middles.length && top > middles[to] + spacing)
        to++;
    return to;
}

// how far shelf `index` moves to make room when `from` goes to `to`
function shift(heights, spacing, from, to, index) {
    const size = heights[from] + spacing;
    if (index > from && index <= to)
        return -size;
    return index >= to && index < from ? size : 0;
}
