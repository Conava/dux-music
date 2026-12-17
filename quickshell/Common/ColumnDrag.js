.pragma library

// Dragging the border between two track list columns, as pure arithmetic.
// A column is { fill, base, size, px, min }: fill columns share the leftover width by weight base * size, the
// others are base * size pixels wide. px is the width on screen now, min the narrowest it may get.

const sizeRange = [0.4, 3];

function weight(c) {
    return c.base * c.size;
}

// a size as stored: fine enough that a released border stays under the pointer on the widest list
function stored(size) {
    return Math.round(size * 10000) / 10000;
}

// the new sizes of columns i and j (after i) when i gets dx pixels wider and j as much narrower; no other column
// changes its width
function sizesAt(cols, i, j, dx) {
    const a = cols[i];
    const b = cols[j];
    const fillPx = cols.filter(c => c.fill).reduce((n, c) => n + c.px, 0);
    const fillWeight = cols.filter(c => c.fill).reduce((n, c) => n + weight(c), 0);
    // the size a fill column needs to be `px` wide while the leftover shrinks by what the fixed column gained
    const fillSize = (c, px) => {
        const rest = fillPx - c.px;
        return rest < 1 ? c.size : Math.max(0, px) * (fillWeight - weight(c)) / rest / c.base;
    };
    if (a.fill && b.fill) {
        const total = weight(a) + weight(b);
        const left = total * (a.px + dx) / (a.px + b.px);
        return [left / a.base, (total - left) / b.base];
    }
    if (!a.fill && !b.fill)
        return [(a.px + dx) / a.base, (b.px - dx) / b.base];
    if (!a.fill)
        return [(a.px + dx) / a.base, fillSize(b, b.px - dx)];
    return [fillSize(a, a.px + dx), (b.px - dx) / b.base];
}

function fits(cols, i, j, dx) {
    const a = cols[i];
    const b = cols[j];
    if (a.px + dx < a.min || b.px - dx < b.min)
        return false;
    const s = sizesAt(cols, i, j, dx);
    return s.every(v => isFinite(v) && v >= sizeRange[0] - 1e-9 && v <= sizeRange[1] + 1e-9);
}

// { left, right, dx }: the sizes of the pair after moving the border dx pixels, held at the farthest the sizes
// and minimum widths allow
function resize(cols, i, dx, j = i + 1) {
    let t = 1;
    if (!fits(cols, i, j, dx)) {
        let lo = 0;
        let hi = 1;
        for (let n = 0; n < 24; n++) {
            const mid = (lo + hi) / 2;
            if (fits(cols, i, j, dx * mid))
                lo = mid;
            else
                hi = mid;
        }
        t = lo;
    }
    const s = sizesAt(cols, i, j, dx * t);
    const clamp = v => Math.min(sizeRange[1], Math.max(sizeRange[0], v));
    return {
        "left": clamp(s[0]),
        "right": clamp(s[1]),
        "dx": dx * t
    };
}

// Moves the border after column i by dx. The column it moves away from grows; once the one on the other side is at
// its limit, the next one along gives up width instead. Returns the changed sizes by column index.
function push(cols, i, dx) {
    const work = cols.map(c => Object.assign({}, c));
    const step = dx > 0 ? 1 : -1;
    const grower = dx > 0 ? i : i + 1;
    const sizes = {};
    let rest = Math.abs(dx);
    for (let donor = grower + step; rest > 0.5 && donor >= 0 && donor < work.length; donor += step) {
        const a = Math.min(grower, donor);
        const b = Math.max(grower, donor);
        const r = resize(work, a, step * rest, b);
        work[a].size = sizes[a] = r.left;
        work[b].size = sizes[b] = r.right;
        work[a].px += r.dx;
        work[b].px -= r.dx;
        rest -= Math.abs(r.dx);
    }
    return sizes;
}
