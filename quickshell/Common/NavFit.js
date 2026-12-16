.pragma library

// How the navigation shows in the room it has: every entry or the list folded into Library, with labels or without.
// Labels stay as chosen while the entries fit, folding comes next, then the labels go, and then the row scrolls.
// `full` and `folded` hold each entry's width with its label beside the icon, whatever shows. So the answer depends on
// the room alone and can't flip back and forth. A folded list that isn't shorter counts as none.

function rowWidth(widths, spacing) {
    return widths.reduce((sum, w) => sum + w, 0) + spacing * Math.max(0, widths.length - 1);
}

function iconRow(widths, fixed) {
    return rowWidth(widths.map(() => fixed.icon), fixed.spacing);
}

// {folded, labels}. fits(widths, labels): whether that list has its room
function pick(full, folded, labels, fits) {
    if (fits(full, labels))
        return {
            "folded": false,
            "labels": labels
        };
    const shorter = folded.length < full.length;
    return {
        "folded": shorter,
        "labels": labels && shorter && fits(folded, true)
    };
}

// The entries in the header. fixed: `start` and `end`, the room kept free at both ends (the window's buttons at the
// end), `title` the app name's width with `titleGap` behind it, `icon` an entry's width without its label, `spacing`
// between entries. Adds where the row starts (from the window's start), how wide its view is, and whether the app name
// still shows beside it.
function top(full, folded, labels, window, fixed) {
    const room = Math.max(0, window - fixed.start - fixed.end);
    const rowOf = (widths, labelled) => labelled ? rowWidth(widths, fixed.spacing) : iconRow(widths, fixed);
    const fit = pick(full, folded, labels, (widths, labelled) => rowOf(widths, labelled) <= room);
    const width = Math.min(rowOf(fit.folded ? folded : full, fit.labels), room);
    const x = Math.round(Math.max(fixed.start, Math.min((window - width) / 2, window - fixed.end - width)));
    return Object.assign(fit, {
        "x": x,
        "width": width,
        "title": x >= fixed.start + fixed.title + fixed.titleGap
    });
}

// The bar at the window's bottom, its form "inline" (label beside the icon) from `wide` on while every entry fits
// between the margins, "stacked" (label under it) while each entry has `minEntry` of its own, else "stackedIcons",
// where each needs `icon`.
function bottom(full, folded, labels, window, fixed) {
    const inline = widths => window >= fixed.wide && rowWidth(widths, fixed.spacing) <= window - fixed.margin * 2;
    const stacked = widths => widths.length * fixed.minEntry <= window;
    const fit = pick(full, folded, labels, (widths, labelled) => labelled ? inline(widths) || stacked(widths) : widths.length * fixed.icon <= window - fixed.margin * 2);
    return {
        "folded": fit.folded,
        "form": !fit.labels ? "stackedIcons" : inline(fit.folded ? folded : full) ? "inline" : "stacked"
    };
}

// The rail beside the page, its entries in `height`. fixed: an `entry`'s height, that of one `labelled` under its icon,
// the `spacing` between them and the room at both `ends` together.
function rail(full, folded, labels, height, fixed) {
    return pick(full, folded, labels, (entries, labelled) => rowWidth(entries.map(() => labelled ? fixed.labelled : fixed.entry), fixed.spacing) + fixed.ends <= height);
}
