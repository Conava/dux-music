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

// The picked rows still in the list once its keys changed. Where a key now comes more or less often, its turns may name
// other copies, so none of them stays picked.
function kept(picked, before, after) {
    const was = counts(before);
    const now = counts(after);
    const stays = {};
    rows(after).forEach((row, i) => stays[row] = was[after[i]] === now[after[i]]);
    return picked.filter(row => stays[row] === true);
}

function counts(keys) {
    const out = {};
    for (const key of keys)
        out[key] = (out[key] ?? 0) + 1;
    return out;
}
