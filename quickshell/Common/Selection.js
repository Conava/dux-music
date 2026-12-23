.pragma library

// Rows are named by their key; a key that comes again (a track twice in a playlist) is told apart by its turn.
function rows(keys) {
    const seen = {};
    return keys.map(key => {
        const turn = seen[key] ?? 0;
        seen[key] = turn + 1;
        return turn === 0 ? String(key) : key + "\n" + turn;
    });
}

// the indexes of the picked rows, ascending
function indexes(rows, picked) {
    const set = {};
    for (const row of picked)
        set[row] = true;
    const out = [];
    for (let i = 0; i < rows.length; i++) {
        if (set[rows[i]])
            out.push(i);
    }
    return out;
}

function toggle(picked, row) {
    return picked.indexOf(row) >= 0 ? picked.filter(p => p !== row) : picked.concat([row]);
}

// picked plus every row from the anchor to index; null when the anchor is not in the list
function extend(picked, rows, anchor, index) {
    const from = rows.indexOf(anchor);
    if (from < 0)
        return null;
    const range = rows.slice(Math.min(from, index), Math.max(from, index) + 1);
    return picked.filter(p => range.indexOf(p) < 0).concat(range);
}

// The picked rows still in the list once it changed. With the keys in the same order every row stays. Otherwise the turns
// of a key that comes more than once may name other copies, so only keys that come once before and after stay picked.
// moved: the same keys stand for entries that changed places.
function kept(picked, before, after, moved) {
    if (!moved && before.length === after.length && before.every((key, i) => key === after[i]))
        return picked;
    const was = counts(before);
    const now = counts(after);
    const stays = {};
    after.forEach(key => stays[key] = was[key] === 1 && now[key] === 1);
    return picked.filter(row => stays[row] === true);
}

function counts(keys) {
    const out = {};
    for (const key of keys)
        out[key] = (out[key] ?? 0) + 1;
    return out;
}
