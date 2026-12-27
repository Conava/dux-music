.pragma library

// What the floating player shows at a width. The row is the cover, the title block, the ⋮, the heart, shuffle, then
// previous, play and next. The ⋮ and the three buttons always stay. When the title would get less than titleMin, shuffle moves into the ⋮ menu first, then the heart.
//
// Widths come from the metrics m: pad (the inset at both ends), gap (between the cover, the title block and the
// buttons), cover, heart, button, play, step (between buttons), groupGap (between shuffle and previous) and titleMin.

// the row without its title block and without shuffle
function fixedWidth(m) {
    const menu = m.step + m.button;
    const transport = 2 * m.button + m.play + 2 * m.step;
    return 2 * m.pad + m.cover + menu + transport + 2 * m.gap;
}

// p: {width, m}. Returns {shuffle, heart}.
function fit(p) {
    const m = p.m;
    const room = p.width - fixedWidth(m);
    const shuffle = room - m.heart - m.button - m.groupGap >= m.titleMin;
    return {
        "shuffle": shuffle,
        "heart": shuffle || room - m.heart >= m.titleMin
    };
}
