.pragma library

// What the floating player shows at a width: which buttons stay in the row and which go to the ⋮ menu, and whether
// the heart shows. Widths are the pill's real ones, from the metrics m: pad (the inset at both ends), gap (between
// the cover, title and buttons), cover, title and titleNarrow (the title block with its room), heart, freePart (the
// empty part kept between title and buttons from narrowAt on, gap included), button, play, step (between buttons),
// groupGap (between shuffle and the controls after it, and before the side panel button) and the widths narrowAt,
// sideAt, shuffleAt, nextAt and previousAt where the rules change.
//
// Under narrowAt the heart leaves, and only play stays always: next from nextAt, previous above previousAt, shuffle
// from shuffleAt, the side panel button from sideAt, so they leave in that order as the pill narrows. From narrowAt
// the side panel button, shuffle, previous, play and next always stay; the title gives way to them. The free part is
// kept against the extras only. Repeat shows only when everything fits, and the rest of the extras leave in dropOrder,
// least important first. A narrower pill never shows a control a wider one doesn't. While casting the device button
// stays: it takes its room from the extras first, then from previous, then from next.

const stays = ["sidePanel", "shuffle", "previous", "playPause", "next"];

function widthOf(item, m) {
    return item.type === "playPause" ? m.play : m.button;
}

// the row's buttons (not the ⋮, which stands behind the title); shuffle stands apart from the controls after it and
// the side panel button apart from what comes before it, by groupGap instead of step
function buttonsWidth(items, m) {
    if (items.length === 0)
        return 0;
    const has = types => items.some(i => types.indexOf(i.type) >= 0);
    const apart = (has(["shuffle"]) && has(["previous", "playPause", "next", "repeat"]) ? 1 : 0) + (has(["sidePanel"]) && items.length > 1 ? 1 : 0);
    return items.reduce((sum, i) => sum + widthOf(i, m), 0) + (items.length - 1) * m.step + apart * (m.groupGap - m.step);
}

// the pill's width without its title: both insets, the cover, the free part when `free`, the buttons and the gaps
// between blocks. The ⋮ stands directly behind the title, a step away; without a title it is a block of its own.
function usedWithoutTitle(p, free, items, hasMenu) {
    const m = p.m;
    const blocks = [p.cover ? m.cover : 0, free ? m.freePart - m.gap : 0, buttonsWidth(items, m), hasMenu && !p.title ? m.button : 0].filter(w => w > 0);
    const behindTitle = hasMenu && p.title ? m.step + m.button : 0;
    return m.pad * 2 + behindTitle + blocks.reduce((sum, w) => sum + w, 0) + Math.max(0, blocks.length + (p.title ? 1 : 0) - 1) * m.gap;
}

// p: {width, cover, title, heart, casting, items: [{id, type}] (the buttons, then the
// transport), dropOrder, m}. Returns {narrow, heart, keep: [id], menu: [id], titleRoom}: titleRoom is what
// is left for the title block, never below 0.
function fit(p) {
    const m = p.m;
    const narrow = p.width < m.narrowAt;
    const heart = p.heart && p.title && !narrow;
    const titleWidth = !p.title ? 0 : narrow ? m.titleNarrow : m.title + (heart ? m.heart : 0);
    const wideKeep = narrow ? fit(Object.assign({}, p, {
        "width": m.narrowAt
    })).keep : null;
    const isCore = i => stays.indexOf(i.type) >= 0;
    const transport = i => isCore(i) && i.type !== "sidePanel" || i.type === "repeat";
    const candidates = p.items.filter(i => {
        if (!narrow)
            return true;
        if (wideKeep.indexOf(i.id) < 0)
            return false;
        if (!transport(i) && i.type !== "sidePanel")
            return true;
        switch (i.type) {
        case "playPause":
            return true;
        case "next":
            return p.width >= m.nextAt;
        case "previous":
            return p.width > m.previousAt;
        case "shuffle":
            return p.width >= m.shuffleAt;
        case "sidePanel":
            return p.width >= m.sideAt;
        }
        return false;
    });
    const casting = p.casting && candidates.some(i => i.type === "device");
    const keep = candidates.slice();
    const rank = i => p.dropOrder.indexOf(i.type);
    const kept = i => keep.indexOf(i) >= 0;
    // the free part counts for the drops only: a long title may use it
    const used = (free = true) => usedWithoutTitle(p, free && !narrow, keep, keep.length < p.items.length);
    const drop = i => keep.splice(keep.indexOf(i), 1);
    const next = () => keep.filter(i => !isCore(i) && !(casting && i.type === "device") && rank(i) >= 0).sort((a, b) => rank(a) - rank(b) || keep.indexOf(b) - keep.indexOf(a))[0];
    for (let i = next(); i && used() + titleWidth > p.width; i = next())
        drop(i);
    if (casting && narrow) {
        for (const type of ["previous", "next"]) {
            const hit = keep.find(i => i.type === type);
            if (hit && used() + Math.min(titleWidth, m.titleMin) > p.width)
                drop(hit);
        }
    }
    return {
        "narrow": narrow,
        "heart": heart,
        "keep": p.items.filter(kept).map(i => i.id),
        "menu": p.items.filter(i => !kept(i)).map(i => i.id),
        "titleRoom": Math.max(0, p.width - used(false))
    };
}
