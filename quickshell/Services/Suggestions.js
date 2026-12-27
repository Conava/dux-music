.pragma library

// What was suggested and what was done with it, until it is sent to the daemon. Rects are {x, y, w, h}.

// whether at least half of item lies inside every rect of clips
function halfVisible(item, clips) {
    let left = item.x, top = item.y, right = item.x + item.w, bottom = item.y + item.h;
    for (const c of clips) {
        left = Math.max(left, c.x);
        top = Math.max(top, c.y);
        right = Math.min(right, c.x + c.w);
        bottom = Math.min(bottom, c.y + c.h);
    }
    const area = item.w * item.h;
    return area > 0 && right > left && bottom > top && (right - left) * (bottom - top) >= area / 2;
}

// The UI's ids are "library:id"; the daemon takes them without the library.
function rawId(library, id) {
    return (id ?? "").startsWith(library + ":") ? id.slice(library.length + 1) : id ?? "";
}

// {library, artistId, artist} of an item's first artist (several: true when it isn't the only one), null when nobody is named: a playlist, or no tag
function artistOf(kind, item) {
    const library = item?.library ?? "";
    if (library === "" || ["track", "album", "artist"].indexOf(kind) < 0)
        return null;
    const first = kind === "artist" ? item : item.artists?.[0];
    const artistId = rawId(library, first?.id ?? item.artistId);
    const artist = first?.name ?? item.artist ?? "";
    if (artistId === "" && artist === "")
        return null;
    const by = {
        "library": library,
        "artistId": artistId,
        "artist": artist
    };
    if (kind !== "artist" && item.artists?.length > 1)
        by.several = true;
    return by;
}

// The entry the daemon stores for a tile of this kind on this shelf, null for what isn't counted.
function itemEntry(shelf, kind, item) {
    const library = item?.library ?? "";
    const id = item?.rawId ?? item?.id ?? "";
    if (!shelf || library === "" || id === "" || ["track", "album", "artist", "playlist"].indexOf(kind) < 0)
        return null;
    const by = artistOf(kind, item);
    const entry = {
        "shelf": shelf,
        "library": library,
        "kind": kind,
        "id": id,
        "artistId": by?.artistId ?? "",
        "artist": by?.artist ?? ""
    };
    // why the app itself suggested it
    for (const key of ["reason", "seedKind", "seedId", "seedLibrary", "policy"]) {
        if (item.suggestion?.[key])
            entry[key] = item.suggestion[key];
    }
    return entry;
}

// where item is on the shelf that lists entries, either items or {type, item}; -1 when it isn't
function positionOf(entries, item) {
    return (entries ?? []).findIndex(e => (e.item ?? e).id === item.id);
}

// whether a pointer at to has moved since it was at from; a first position says nothing
function moved(from, to) {
    return from !== null && Math.abs(to.x - from.x) + Math.abs(to.y - from.y) >= 1;
}

// how many blocks stand above a section in the columns around it, up to the content of the view that scrolls them
function rowOf(section) {
    let row = 0;
    for (let item = section; item.parent && item.parent.parent?.contentY === undefined; item = item.parent)
        row += Array.from(item.parent.children).filter(c => c.visible && c.height > 0 && c.y + c.height <= item.y).length;
    return row;
}

// whether a menu action takes a suggestion up: it is played, queued or its radio started
function takesUp(action) {
    return ["play", "shuffle", "playNext", "addToQueue", "startRadio"].indexOf(action) >= 0;
}

// seen: what was shown on this visit and in which row, acted: the places something was taken up from, queued: what
// a click on a neighbour put into the queue, pending: what is still to be sent
function newLog() {
    return {
        "seen": new Map(),
        "acted": new Map(),
        "rejected": new Set(),
        "queued": new Set(),
        "pending": new Map()
    };
}

function keyOf(e) {
    return [e.shelf, e.library, e.kind, e.id].join("\n");
}

// one list of one library on a page: several rows may share a shelf id
function placeOf(e, row) {
    return [e.shelf, e.library, row].join("\n");
}

function waiting(log, entry) {
    const key = keyOf(entry);
    if (!log.pending.has(key))
        log.pending.set(key, Object.assign({}, entry));
    return log.pending.get(key);
}

// false when this visit has counted the item on this shelf already; position -1 is unknown
function shown(log, entry, position, row) {
    const key = keyOf(entry);
    if (log.seen.has(key))
        return false;
    log.seen.set(key, {
        "entry": entry,
        "row": row
    });
    Object.assign(waiting(log, entry), {
        "shown": true,
        "row": row
    }, position >= 0 ? {
        "position": position
    } : {});
    return true;
}

// what: "opened", "played" or "rejected"; position and row say where it stands, for an item not counted as shown yet
function acted(log, entry, what, position, row) {
    const key = keyOf(entry);
    shown(log, entry, position ?? -1, row ?? 0);
    waiting(log, entry)[what] = true;
    if (what === "rejected")
        log.rejected.add(key);
    else
        log.acted.set(key, placeOf(entry, log.seen.get(key).row));
}

// a click on one item of a row queues the others: they are neither played nor passed over
function queued(log, entries) {
    for (const entry of entries) {
        if (entry)
            log.queued.add(keyOf(entry));
    }
}

// What stood beside an opened or played item in its list was passed over. What was shown until now is done with: it
// stays counted for this visit, and nothing taken up later passes it over.
function settle(log) {
    const picked = new Set(log.acted.values());
    for (const [key, seen] of log.seen) {
        if (!seen.settled && picked.has(placeOf(seen.entry, seen.row)) && !log.acted.has(key) && !log.rejected.has(key) && !log.queued.has(key))
            waiting(log, seen.entry).passed = true;
        seen.settled = true;
    }
    log.acted.clear();
    log.rejected.clear();
    log.queued.clear();
}

// Ends the visit.
function visit(log) {
    settle(log);
    log.seen.clear();
}

function pending(log) {
    return log.pending.size;
}

// removes and returns at most max entries to send
function take(log, max) {
    const out = [];
    for (const [key, entry] of log.pending) {
        if (out.length === max)
            break;
        out.push(entry);
        log.pending.delete(key);
    }
    return out;
}

// the entries of the shelves that showed this track on this visit
function shelvesOf(log, library, id) {
    return Array.from(log.seen.values(), seen => seen.entry).filter(e => e.kind === "track" && e.library === library && e.id === id);
}
