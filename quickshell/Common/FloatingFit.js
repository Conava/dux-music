.pragma library

// What the floating player shows at a width: which buttons stay in the row and which go to the ⋮ menu, and whether
// the times and the heart show. Widths are the pill's real ones, from the metrics m: pad (the inset at both ends),
// gap (between the cover, title, times and buttons), cover, title and titleNarrow (the title block with its
// room), heart, free (the times block's least width, gap included), button, play, step (between buttons) and the
// widths narrowAt, nextAt and previousAt where the rules change.
//
// Under narrowAt the times and the heart leave, and only play stays always: next from nextAt, previous above
// previousAt. From narrowAt all three stay. Shuffle and repeat show only when everything fits. The rest leave in
// dropOrder, least important first. A narrower pill never shows a control a wider one doesn't. While casting the
// device button stays: it takes its room from the extras first, then from previous, then from next.

const core = ["previous", "playPause", "next"];

function widthOf(item, m) {
    return item.type === "playPause" ? m.play : m.button;
}

function buttonsWidth(items, hasMenu, m) {
    const count = items.length + (hasMenu ? 1 : 0);
    if (count === 0)
        return 0;
    return items.reduce((sum, i) => sum + widthOf(i, m), 0) + (hasMenu ? m.button : 0) + (count - 1) * m.step;
}

// the pill's width without its title: both insets, the cover, the times, the buttons and the gaps between blocks
function usedWithoutTitle(p, times, items, hasMenu) {
    const m = p.m;
    const blocks = [p.cover ? m.cover : 0, times ? Math.max(m.free - m.gap, p.timesWidth) : 0, buttonsWidth(items, hasMenu, m)].filter(w => w > 0);
    return m.pad * 2 + blocks.reduce((sum, w) => sum + w, 0) + Math.max(0, blocks.length + (p.title ? 1 : 0) - 1) * m.gap;
}

// p: {width, cover, title, heart, timesWidth (0 without times), casting, items: [{id, type}] (the buttons, then the
// transport), dropOrder, m}. Returns {narrow, heart, times, keep: [id], menu: [id], titleRoom}: titleRoom is what
// is left for the title block, never below 0.
function fit(p) {
    const m = p.m;
    const narrow = p.width < m.narrowAt;
    const heart = p.heart && p.title && !narrow;
    const times = p.timesWidth > 0 && !narrow;
    const titleWidth = !p.title ? 0 : narrow ? m.titleNarrow : m.title + (heart ? m.heart : 0);
    const wideKeep = narrow ? fit(Object.assign({}, p, {
        "width": m.narrowAt
    })).keep : null;
    const isCore = i => core.indexOf(i.type) >= 0;
    const transport = i => isCore(i) || i.type === "shuffle" || i.type === "repeat";
    const candidates = p.items.filter(i => {
        if (!narrow)
            return true;
        if (wideKeep.indexOf(i.id) < 0)
            return false;
        if (!transport(i))
            return true;
        return i.type === "playPause" || i.type === "next" && p.width >= m.nextAt || i.type === "previous" && p.width > m.previousAt;
    });
    const casting = p.casting && candidates.some(i => i.type === "device");
    const keep = candidates.slice();
    const rank = i => p.dropOrder.indexOf(i.type);
    const kept = i => keep.indexOf(i) >= 0;
    const used = () => usedWithoutTitle(p, times, keep, keep.length < p.items.length);
    const drop = i => keep.splice(keep.indexOf(i), 1);
    const next = () => keep.filter(i => !isCore(i) && !(casting && i.type === "device") && rank(i) >= 0).sort((a, b) => rank(a) - rank(b) || keep.indexOf(b) - keep.indexOf(a))[0];
    for (let i = next(); i && used() + titleWidth > p.width; i = next())
        drop(i);
    if (casting) {
        for (const type of ["previous", "next"]) {
            const hit = keep.find(i => i.type === type);
            if (hit && used() + Math.min(titleWidth, m.titleMin) > p.width)
                drop(hit);
        }
    }
    return {
        "narrow": narrow,
        "heart": heart,
        "times": times,
        "keep": p.items.filter(kept).map(i => i.id),
        "menu": p.items.filter(i => !kept(i)).map(i => i.id),
        "titleRoom": Math.max(0, p.width - used())
    };
}
