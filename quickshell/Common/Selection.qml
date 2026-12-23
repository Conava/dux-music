import QtQuick
import "Selection.js" as Rows

// The rows picked in a list, held by key, so the marks stay on the same entries when the list is edited or
// reordered. An entry that left the list is not picked.
QtObject {
    id: root

    property var items: []
    // item => the key that names it
    property var keyOf
    property var picked: []
    // the row a range extends from
    property var anchor: null

    readonly property var indexes: picked.length > 0 ? Rows.indexes(rows(), picked) : []
    // index => true
    readonly property var marked: {
        const out = {};
        for (const i of indexes)
            out[i] = true;
        return out;
    }
    readonly property bool active: indexes.length > 0

    function rows(): var {
        return Rows.rows(items.map(keyOf));
    }

    // range extends from the anchor to index, else the row is toggled and becomes the anchor
    function select(index: int, range: bool): void {
        const all = rows();
        if (index < 0 || index >= all.length)
            return;
        const extended = range ? Rows.extend(picked, all, anchor, index) : null;
        if (extended) {
            picked = extended;
            return;
        }
        anchor = all[index];
        picked = Rows.toggle(picked, all[index]);
    }

    function selectAll(): void {
        picked = rows();
    }

    // rows that left for good, by key, so an entry that comes back isn't picked
    function drop(keys: var): void {
        const gone = keys.map(String);
        picked = picked.filter(row => gone.indexOf(row) < 0);
    }

    // the list went from one set of items to another: only rows that are still there stay picked
    function follow(before: var, after: var): void {
        if (picked.length === 0)
            return;
        const was = before.map(keyOf);
        const now = after.map(keyOf);
        // a playlist that reads the same both ways keeps its keys when its sort flips
        const moved = before.some((item, i) => item.position !== after[i]?.position);
        picked = Rows.kept(picked, was, now, moved);
        anchor = Rows.kept([anchor], was, now, moved)[0] ?? null;
    }

    function clear(): void {
        picked = [];
        anchor = null;
    }
}
