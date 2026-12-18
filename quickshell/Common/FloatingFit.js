.pragma library

// What the floating player shows at a width. The row is the cover, the title block (the title with the heart glued
// to its end), the ⋮ a step behind it, shuffle, then previous, play and next. The ⋮ and the three buttons always
// stay. When the title would get less than titleMin, shuffle moves into the ⋮ menu first, then the heart.
//
// Widths come from the metrics m: pad (the inset at both ends), gap (between the cover, the title block and the
// buttons), cover, heart, button, play, step (between buttons), groupGap (between shuffle and previous) and titleMin.

// the row without its title block and without shuffle
function fixedWidth(p) {
    const m = p.m;
    const menu = p.title ? m.step + m.button : m.button;
    const transport = 2 * m.button + m.play + 2 * m.step;
    const blocks = (p.cover ? 1 : 0) + 2;
    return 2 * m.pad + (p.cover ? m.cover : 0) + menu + transport + (blocks - 1) * m.gap;
}

// p: {width, cover, title, heart, shuffle, m}. Returns {shuffle, heart}.
function fit(p) {
    const m = p.m;
    const fixed = fixedWidth(p);
    let shuffle = p.shuffle === true;
    let heart = p.heart === true && p.title === true;
    const room = () => p.width - fixed - (shuffle ? m.button + m.groupGap : 0);
    if (p.title) {
        if (shuffle && room() - (heart ? m.heart : 0) < m.titleMin)
            shuffle = false;
        if (heart && room() - m.heart < m.titleMin)
            heart = false;
    }
    return {
        "shuffle": shuffle,
        "heart": heart
    };
}
