.pragma library

// Pure catalog helpers: daemon shapes to the UI's, sorting, play windows, the queue diff and navigation
// entries. No QML here, so tests/catalog.test.js runs them under node.

function key(ref) {
    return ref.library + ":" + ref.id;
}

function refsOf(list) {
    return list.map(t => ({
                "library": t.library,
                "id": t.id
            }));
}

// the positions in a playlist's items of any of these tracks
function trackPositions(items, tracks) {
    const wanted = {};
    for (const t of tracks)
        wanted[t.library + "\n" + t.id] = true;
    const out = [];
    items.forEach((item, i) => {
        if (wanted[item.library + "\n" + item.id])
            out.push(i);
    });
    return out;
}

// the tracks items doesn't hold, in their order
function notHeld(items, tracks) {
    const held = {};
    for (const t of items)
        held[t.library + "\n" + t.id] = true;
    return tracks.filter(t => !held[t.library + "\n" + t.id]);
}

function shuffled(list) {
    const out = list.slice();
    for (let i = out.length - 1; i > 0; i--) {
        const j = Math.floor(Math.random() * (i + 1));
        const tmp = out[i];
        out[i] = out[j];
        out[j] = tmp;
    }
    return out;
}

// At most max tracks of a list that holds its albums one after another: whole albums drawn at random from all of
// them, kept in list order. An album that doesn't fit in what is left is skipped.
function albumSample(list, max) {
    if (list.length <= max)
        return list;
    const albums = [];
    for (const t of list) {
        const last = albums[albums.length - 1];
        if (last && t.albumId !== "" && last[0].albumId === t.albumId)
            last.push(t);
        else
            albums.push([t]);
    }
    const order = albums.map((_, i) => i);
    const picked = [];
    let room = max;
    for (const i of shuffled(order)) {
        if (albums[i].length > room)
            continue;
        picked.push(i);
        room -= albums[i].length;
    }
    return [].concat(...picked.sort((a, b) => a - b).map(i => albums[i]));
}

// Sorts a copy by one value; ties go by label. Strings sort naturally (naturalCompare). Values are read once per
// item, not once per comparison.
function sortBy(list, valueOf, labelOf, descending) {
    return sortSteps(list, valueOf, labelOf, descending)(Infinity);
}

// sortBy in parts, for a list too long to sort in one go: each call of the returned function does about `count` items'
// work and answers null until the sorted list is done.
function sortSteps(list, valueOf, labelOf, descending) {
    const rows = [];
    let merge = null;
    return count => {
        while (rows.length < list.length && count > 0) {
            rows.push(sortRow(list[rows.length], valueOf, labelOf));
            count--;
        }
        if (rows.length < list.length)
            return null;
        merge = merge ?? merging(rows, rowOrder(descending));
        const done = merge(count);
        return done ? done.map(r => r.i) : null;
    };
}

function sortRow(item, valueOf, labelOf) {
    const v = valueOf(item);
    const label = labelOf(item);
    const key = typeof v === "number" ? v : naturalKey(String(v ?? ""));
    return {
        "v": key,
        // a sort by name has the name twice
        "l": label === v ? key : naturalKey(label),
        "i": item
    };
}

function rowOrder(descending) {
    const dir = descending ? -1 : 1;
    return (a, b) => {
        const order = typeof a.v === "number" && typeof b.v === "number" ? a.v - b.v : compareKeys(typeof a.v === "number" ? naturalKey(String(a.v)) : a.v, typeof b.v === "number" ? naturalKey(String(b.v)) : b.v);
        return dir * order || compareKeys(a.l, b.l);
    };
}

// Whether everything a Home shelf holds comes from the online service; online(library) says a library is its own.
// New from followed artists does: only that service lists releases.
function onlyFromService(shelf, online) {
    const source = shelf.options?.source ?? "";
    switch (shelf.type) {
    case "serviceShelf":
    case "recommendation":
        return true;
    case "suggested":
        return shelf.options?.shelf === "newReleases";
    case "library":
        return online(source);
    case "playlist":
    case "artist":
        return online(source.split(":")[0]);
    }
    return false;
}

// Favorites of all sources by the date of their heart, newest first; one without a date yet counts as newest. A
// shared date keeps the service's order, where position 1 is the newest.
function newestFirst(tracks) {
    const at = t => t.favoritedAt > 0 ? t.favoritedAt : Number.MAX_SAFE_INTEGER;
    const position = t => t.favoritePosition || Number.MAX_SAFE_INTEGER;
    return mergeSort(tracks, (a, b) => at(b) - at(a) || position(a) - position(b));
}

// A value made once per object and kept on it, unseen by Object.assign, so asking again gives the same objects and
// nothing is copied or sorted anew. Not a WeakMap: Qt's crashes under garbage collection.
function keptOn(object, name, make) {
    if (!object[name])
        Object.defineProperty(object, name, {
            "value": make()
        });
    return object[name];
}

// The track for a list that dates it by when it joined (a heart, a playlist). The library's own date stays
// in libraryAdded.
function listDated(t, at) {
    if (!(at > 0) || at === t.added)
        return t;
    const dated = keptOn(t, "datedCopies", () => ({}));
    return dated[at] ?? (dated[at] = Object.assign({}, t, {
        "added": at,
        "libraryAdded": t.added
    }));
}

// back to the library's date, for whatever isn't that list
function libraryDated(t) {
    if (t?.libraryAdded === undefined)
        return t;
    return keptOn(t, "libraryCopy", () => {
        const copy = Object.assign({}, t, {
            "added": t.libraryAdded
        });
        delete copy.libraryAdded;
        return copy;
    });
}

// The track with the marks set since it was loaded. `marks` is replaced on each change, so until then this is one copy.
function marked(t, marks) {
    const held = keptOn(t, "marked", () => ({}));
    if (held.marks !== marks) {
        held.marks = marks;
        held.copy = Object.assign({}, t, marks);
    }
    return held.copy;
}

// a track as put into a playlist at `now`, to show until the daemon's own entry replaces it
function putIn(t, now) {
    return Object.assign({}, libraryDated(t), {
        "playlistAddedAt": now
    });
}

// The rows of a playlist: each with its place in it (items that don't resolve count) and dated by when it was put in.
// A row is kept on its item by place, so every view of the playlist hands out the same ones until something changes.
function playlistRows(items, resolve) {
    const rows = [];
    items.forEach((item, i) => {
        const t = resolve(item);
        if (!t)
            return;
        const dated = listDated(t, item.playlistAddedAt);
        const kept = keptOn(item, "rows", () => ({}));
        if (kept[i]?.of !== dated)
            kept[i] = {
                "of": dated,
                "row": Object.assign({}, dated, {
                    "position": i
                })
            };
        rows.push(kept[i].row);
    });
    return rows;
}

// Stable. Qt's Array.sort needs n² comparisons for a sorted list with an item added at its end.
function mergeSort(list, compare) {
    return merging(list, compare)(Infinity);
}

// The merge sort in parts: each call of the returned function places about `count` items and answers null until done.
function merging(list, compare) {
    let from = list;
    let to = [];
    let width = 1;
    // the two runs being merged, from[i..mid] and from[j..end]
    let i = 0;
    let mid = 0;
    let j = 0;
    let end = 0;
    let ordered = false;
    return count => {
        while (width < list.length) {
            while (i < mid || j < end) {
                if (count <= 0)
                    return null;
                if (j >= end || i < mid && (ordered || compare(from[i], from[j]) <= 0))
                    to.push(from[i++]);
                else
                    to.push(from[j++]);
                count--;
            }
            if (end >= list.length) {
                from = to;
                to = [];
                width *= 2;
                end = 0;
                if (width >= list.length)
                    break;
            }
            i = end;
            mid = Math.min(i + width, list.length);
            j = mid;
            end = Math.min(mid + width, list.length);
            // runs already in order are copied without another comparison
            ordered = mid >= end || compare(from[mid - 1], from[mid]) <= 0;
        }
        return from === list ? list.slice() : from;
    };
}

// past this many changes sorting anew is about as fast
const resortMax = 64;

// Long sorts wait in `queue`, one per kept order: a list that changed meanwhile is asked for again once it is done.
function queueSort(queue, memo, list, step) {
    if (memo.sorting)
        return false;
    memo.sorting = true;
    queue.push({
        "memo": memo,
        "list": list,
        "step": step
    });
    return true;
}

// Works on the oldest sorts until the time `until` and answers how many finished; one whose order `kept` no longer
// holds is dropped.
function runSorts(queue, kept, items, until) {
    let done = 0;
    while (queue.length > 0 && Date.now() < until) {
        const job = queue[0];
        if (!kept.some(e => e.value === job.memo)) {
            queue.shift();
            continue;
        }
        const sorted = job.step(items);
        if (!sorted)
            continue;
        queue.shift();
        job.memo.list = job.list;
        job.memo.sorted = sorted;
        job.memo.sorting = false;
        done++;
    }
    return done;
}

// The rows of a newest-first list, oldest first, with their place as `position`. The same copies while it holds the same
// items, as a long sort of new ones would start over each time.
function numberedRows(memo, list) {
    if (!memo.of || memo.of.length !== list.length || list.some((t, i) => t !== memo.of[i])) {
        memo.of = list;
        memo.rows = list.slice().reverse().map((t, i) => Object.assign({}, t, {
                "position": i
            }));
    }
    return memo.rows;
}

// whether resort would have to sort `list` anew
function sortsAnew(memo, list) {
    return !memo.list || changedItems(memo.list, list, resortMax) === null;
}

// sortBy for a list that is asked for again after small changes. `memo` ({} at first) holds the last list and its
// order; items that came or went since move in that order, told by identity. An unchanged list gets the same array
// again, which a binding doesn't signal, so callers must not edit the result.
function resort(memo, list, valueOf, labelOf, descending) {
    const edit = memo.list ? changedItems(memo.list, list, resortMax) : null;
    if (!edit) {
        memo.sorted = sortBy(list, valueOf, labelOf, descending);
    } else if (edit.gone.length > 0 || edit.fresh.length > 0) {
        // once per entry, as a list can hold an item twice
        const gone = edit.gone.slice();
        const next = memo.sorted.filter(i => {
            const at = gone.indexOf(i);
            if (at >= 0)
                gone.splice(at, 1);
            return at < 0;
        });
        const order = rowOrder(descending);
        for (const item of edit.fresh) {
            const row = sortRow(item, valueOf, labelOf);
            let low = 0;
            let high = next.length;
            while (low < high) {
                const mid = (low + high) >> 1;
                if (order(sortRow(next[mid], valueOf, labelOf), row) <= 0)
                    low = mid + 1;
                else
                    high = mid;
            }
            next.splice(low, 0, item);
        }
        memo.sorted = next;
    }
    memo.list = list;
    return memo.sorted;
}

// How many items of each list to skip to where both go on together (their ends count), at most max of either; null when
// they don't
function nextShared(from, i, to, j, max) {
    const same = (a, b) => i + a <= from.length && j + b <= to.length && from[i + a] === to[j + b];
    for (let far = 1; far <= max; far++) {
        for (let near = far; near >= 0; near--) {
            if (same(far, near))
                return [far, near];
            if (same(near, far))
                return [near, far];
        }
    }
    return null;
}

// {gone, fresh}: the items only `from` has and those only `to` has; null when too many differ to follow
function changedItems(from, to, max) {
    const gone = [];
    const fresh = [];
    let i = 0;
    let j = 0;
    while (i < from.length || j < to.length) {
        if (i < from.length && from[i] === to[j]) {
            i++;
            j++;
            continue;
        }
        const skip = nextShared(from, i, to, j, max);
        if (!skip)
            return null;
        const [removed, added] = skip;
        gone.push(...from.slice(i, i + removed));
        fresh.push(...to.slice(j, j + added));
        if (gone.length + fresh.length > 2 * max)
            return null;
        i += removed;
        j += added;
    }
    return {
        "gone": gone,
        "fresh": fresh
    };
}

// What the daemon's search and genres compare: NFKD with the Latin accents dropped, lower case, trimmed.
// Qt's JS engine misses matches of /\p{Mn}/gu, so only U+0300-U+036F go.
// Lower-casing, not case folding: "ß" stays.
function fold(text) {
    const s = String(text ?? "").trim();
    // most names are ASCII, and normalize() is the costly part
    if (!/[^\x00-\x7f]/.test(s))
        return s.toLowerCase();
    return s.normalize("NFKD").replace(/[\u0300-\u036f]/g, "").toLowerCase();
}

// [text, digits, text, digits, …], always starting with a text run; text runs folded, digit runs without
// their leading zeros. `raw` breaks ties.
function naturalKey(text) {
    const s = String(text ?? "");
    const runs = fold(s).split(/(\d+)/);
    for (let n = 1; n < runs.length; n += 2)
        runs[n] = runs[n].replace(/^0+(?=\d)/, "");
    return {
        "runs": runs,
        "raw": s
    };
}

function compareKeys(a, b) {
    const count = Math.min(a.runs.length, b.runs.length);
    for (let n = 0; n < count; n++) {
        const x = a.runs[n];
        const y = b.runs[n];
        if (x === y)
            continue;
        // digit runs too long for a number compare by length first
        if (n % 2 === 1)
            return x.length - y.length || (x < y ? -1 : 1);
        return x.localeCompare(y) || (x < y ? -1 : 1);
    }
    return a.runs.length - b.runs.length || (a.raw < b.raw ? -1 : a.raw > b.raw ? 1 : 0);
}

// Digit runs compare as numbers ("Hit 2" before "Hit 10"), text runs folded ("rock" next to "Rock"), then the
// plain strings break a tie.
function naturalCompare(a, b) {
    return compareKeys(naturalKey(a), naturalKey(b));
}

// list -> {key: [items]}
function groupBy(list, keyOf) {
    const out = {};
    for (const i of list) {
        const k = keyOf(i);
        (out[k] ?? (out[k] = [])).push(i);
    }
    return out;
}

// Playlists in the order of the shown places ("local", "server") and one library after the other; those of a
// place that isn't in the list are left out. Within a library they keep their order.
function byPlace(list, places, libraryIds) {
    const groups = groupBy(list, p => p.kind === "server" ? "server:" + p.library : "local");
    const keys = [];
    for (const place of places) {
        if (place === "local")
            keys.push("local");
        else if (place === "server")
            keys.push(...libraryIds.map(id => "server:" + id), ...Object.keys(groups).filter(k => k !== "local"));
    }
    return Array.from(new Set(keys)).reduce((out, k) => out.concat(groups[k] ?? []), []);
}

// sums[i] = duration of items[i..]; sums[items.length] = 0
function suffixDurations(items, durationOf) {
    const sums = new Array(items.length + 1);
    sums[items.length] = 0;
    for (let i = items.length - 1; i >= 0; i--)
        sums[i] = sums[i + 1] + (durationOf(items[i]) || 0);
    return sums;
}

function sameKeys(a, b) {
    if (a.length !== b.length)
        return false;
    for (let i = 0; i < a.length; i++) {
        if (a[i] !== b[i])
            return false;
    }
    return true;
}

// The edit that turns list `from` into `to` (arrays of unique keys): {move: [from, to]} when one entry moved,
// else {at, remove, insert: [keys]} for the changed middle, or null when they are equal. A full reorder
// comes out as one big replace.
function diff(from, to) {
    let head = 0;
    while (head < from.length && head < to.length && from[head] === to[head])
        head++;
    if (head === from.length && head === to.length)
        return null;
    let tail = 0;
    while (tail < from.length - head && tail < to.length - head && from[from.length - 1 - tail] === to[to.length - 1 - tail])
        tail++;
    const a = from.slice(head, from.length - tail);
    const b = to.slice(head, to.length - tail);
    if (a.length === b.length && a.length > 1) {
        if (a[0] === b[b.length - 1] && sameKeys(a.slice(1), b.slice(0, -1)))
            return {
                "move": [head, head + a.length - 1]
            };
        if (a[a.length - 1] === b[0] && sameKeys(a.slice(0, -1), b.slice(1)))
            return {
                "move": [head + a.length - 1, head]
            };
    }
    return {
        "at": head,
        "remove": a.length,
        "insert": b
    };
}

// Makes a ListModel of {qid} rows follow a diff, so a view on it keeps its place.
function applyDiff(rows, edit) {
    if (!edit)
        return;
    if (edit.move) {
        rows.move(edit.move[0], edit.move[1], 1);
        return;
    }
    if (edit.remove > 0)
        rows.remove(edit.at, edit.remove);
    if (edit.insert.length > 0)
        rows.insert(edit.at, edit.insert.map(qid => ({
                    "qid": qid
                })));
}

// The order, as old indexes, after the entry at `from` moves to index `to`; null when either is out of range or
// nothing moves.
function moveOrder(count, from, to) {
    if (from === to || from < 0 || to < 0 || from >= count || to >= count)
        return null;
    const order = Array.from({
        length: count
    }, (_, i) => i);
    order.splice(from, 1);
    order.splice(to, 0, from);
    return order;
}

// The {from, to} of a reorder that moved one entry, from the new order as old indexes; null if none moved.
function singleMove(order) {
    const moved = order.map((from, to) => from !== to ? to : -1).filter(i => i >= 0);
    if (moved.length === 0)
        return null;
    const first = moved[0];
    const last = moved[moved.length - 1];
    const down = order[last] === first;
    return {
        "from": down ? first : last,
        "to": down ? last : first
    };
}

// Navigation entries {key, kind, target, label, hidden}. Every page has a place (pages missing from `stored`
// are appended, hidden); an unpinned item stays in the list hidden, so pinning it again keeps its place.
function navEntry(kind, target) {
    return {
        "key": kind + ":" + target,
        "kind": kind,
        "target": target,
        "label": ""
    };
}

// every page the navigation can hold; one added in an update joins a stored list hidden
var pageTargets = ["home", "favorites", "collection", "search", "explore", "tracks", "albums", "artists", "playlists", "mostPlayed"];

// libraries: ids of the libraries a new navigation opens with an entry of their own, after the pages
function navEntries(stored, pages, shownByDefault, libraries) {
    const list = stored.length > 0 ? stored.slice() : shownByDefault.map(p => navEntry("page", p)).concat((libraries ?? []).map(id => navEntry("library", id)));
    for (const p of pages) {
        if (!list.some(e => e.kind === "page" && e.target === p))
            list.push(Object.assign(navEntry("page", p), {
                "hidden": true
            }));
    }
    return list;
}

// The entries as the window needs them: Search shows only while the header has no search field, always as the last
// page entry whatever place the stored list gives it, and a Settings entry closes the list when nothing else offers
// Settings. Derived, so the stored list is never touched.
function forceNav(list, searchShown, settingsShown) {
    const isSearch = e => e.kind === "page" && e.target === "search";
    const search = list.filter(isSearch).map(e => Object.assign({}, e, {
            "hidden": !searchShown
        }));
    const out = list.filter(e => !isSearch(e)).concat(search);
    return settingsShown ? out.concat([navEntry("settings", "")]) : out;
}

// name: kept on a new entry for targets the catalog may not list (an artist without albums)
function setPinned(list, kind, target, on, name) {
    const at = list.findIndex(e => e.kind === kind && e.target === target);
    if (at < 0)
        return on ? list.concat([Object.assign(navEntry(kind, target), name ? {
                "name": name
            } : {})]) : list;
    return list.map((e, i) => i === at ? Object.assign({}, e, {
            "hidden": !on
        }) : e);
}

// Daemon shapes to the UI's. Album, artist and playlist ids become "library:id" so they stay unique across
// libraries; rawId keeps the daemon's.

// [{id, name}] from the daemon's `artists`, or the single artist when a library sends no list; an id is ""
// when the library has no artist page for that name
function artistRefs(library, list, name, id) {
    if (Array.isArray(list) && list.length > 0)
        return list.map(a => ({
                    "id": a.id ? library + ":" + a.id : "",
                    "name": a.name ?? ""
                }));
    return name ? [
        {
            "id": id ? library + ":" + id : "",
            "name": name
        }
    ] : [];
}

// What a cover shows an item to be: "track", "single", "album", "playlist", "artist" or "genre". A release type the
// source knows decides. Without one, an album of exactly one track is a single, unless countCounts is false (an
// online catalog, whose stored rows hold only the songs saved from an album): then it is an album.
function coverKind(kind, item, countCounts) {
    if (kind !== "album")
        return kind;
    switch (item?.releaseType) {
    case "single":
    case "ep":
        return "single";
    case "album":
    case "live":
    case "compilation":
        return "album";
    }
    return countCounts !== false && item?.trackCount === 1 ? "single" : "album";
}

// The artist page's sections of releases, in their order, the empty ones left out. An album of unknown type is a
// single with one track.
function releaseSections(albums) {
    const sections = {
        "albums": [],
        "singles": [],
        "live": [],
        "compilations": []
    };
    for (const a of albums) {
        switch (a.releaseType) {
        case "live":
            sections.live.push(a);
            break;
        case "compilation":
            sections.compilations.push(a);
            break;
        default:
            sections[coverKind("album", a) === "single" ? "singles" : "albums"].push(a);
        }
    }
    return Object.keys(sections).filter(id => sections[id].length > 0).map(id => ({
                "id": id,
                "albums": sections[id]
            }));
}

// How many sheets a cover of that kind shows behind it
function coverSheets(coverKind) {
    switch (coverKind) {
    case "album":
    case "playlist":
        return 2;
    case "single":
        return 1;
    }
    return 0;
}

function track(t) {
    return {
        "library": t.library,
        "id": t.id,
        "title": t.title ?? "",
        "artist": t.artist ?? "",
        "artistId": t.artistId ? t.library + ":" + t.artistId : "",
        "artists": artistRefs(t.library, t.artists, t.artist, t.artistId),
        "album": t.album ?? "",
        "albumId": t.albumId ? t.library + ":" + t.albumId : "",
        "number": t.trackNo ?? 0,
        "disc": t.discNo ?? 1,
        "discTag": t.discNo ?? 0,
        "discTitle": t.discTitle ?? "",
        "duration": t.duration ?? 0,
        "year": t.originalYear || (t.year ?? 0),
        "genre": t.genre ?? "",
        "genres": genresOf(t.genre),
        "coverId": t.coverId ?? "",
        "favorite": t.favorite === true,
        "rating": t.rating ?? 0,
        "playCount": t.playCount ?? 0,
        // plays on the service itself; playCount counts this device's
        "plays": t.plays ?? 0,
        "lastPlayed": t.lastPlayed ?? 0,
        "albumArtist": t.albumArtist ?? "",
        "composer": t.composer ?? "",
        "format": t.format ?? "",
        "bitrate": t.bitrate ?? 0,
        "added": t.added ?? 0,
        "favoritedAt": t.favoritedAt ?? 0,
        "favoritePosition": t.favoritePosition ?? 0,
        "playlistAddedAt": t.playlistAddedAt ?? 0,
        "unavailable": t.unavailable ?? "",
        "unavailableCode": t.unavailableCode ?? ""
    };
}

// What discord.cover asks with for a track. The daemon knows an album by its id inside the library.
function coverParams(t, fromServer) {
    const albumId = t.albumId ?? "";
    return {
        "albumArtist": t.albumArtist ?? "",
        "artist": t.artist ?? "",
        "album": t.album ?? "",
        "fromServer": fromServer,
        "library": t.library ?? "",
        "albumId": albumId.slice(albumId.indexOf(":") + 1),
        "coverId": t.coverId ?? ""
    };
}

function album(a) {
    return {
        "library": a.library,
        "id": a.library + ":" + a.id,
        "rawId": a.id,
        "title": a.name ?? "",
        "name": a.name ?? "",
        "artist": a.artist ?? "",
        "artistId": a.artistId ? a.library + ":" + a.artistId : "",
        "artists": artistRefs(a.library, a.artists, a.artist, a.artistId),
        // shown and sorted by when the music first came out
        "year": a.originalYear || (a.year ?? 0),
        "genre": a.genre ?? "",
        "genres": genresOf(a.genre),
        "trackCount": a.trackCount ?? 0,
        "duration": a.duration ?? 0,
        "coverId": a.coverId ?? "",
        "added": a.added ?? 0,
        "addedPosition": a.addedPosition ?? 0,
        "favorite": a.favorite === true,
        "rating": a.rating ?? 0,
        "playCount": a.playCount ?? 0,
        "lastPlayed": a.lastPlayed ?? 0,
        "releaseType": a.releaseType ?? ""
    };
}

// Genres. A genre field holds one or more genres joined with ";"; each is known by its folded key, so "Rock",
// "rock" and "Rock; Pop" make two genres.

function genreKeys(text) {
    return genresOf(text).map(g => g.id);
}

// genre field -> [{id, name}], parsed once per distinct field and shared, so items must not edit it
var _genreCache = ({});
var _genreCacheSize = 0;
const genreCacheMax = 5000;

function genresOf(text) {
    const field = String(text ?? "");
    const known = _genreCache[field];
    if (known !== undefined)
        return known;
    const out = [];
    for (const part of field.split(";")) {
        const name = part.trim();
        const id = fold(name);
        if (id !== "" && !out.some(g => g.id === id))
            out.push({
                "id": id,
                "name": name
            });
    }
    if (_genreCacheSize < genreCacheMax) {
        _genreCache[field] = out;
        _genreCacheSize++;
    }
    return out;
}

// whether an item is in the genre with this key; items from elsewhere may carry only the field
function hasGenre(item, key) {
    const list = Array.isArray(item.genres) ? item.genres : genresOf(item.genre);
    for (let n = 0; n < list.length; n++) {
        if (list[n].id === key)
            return true;
    }
    return false;
}

// Every genre of the enabled libraries: an album counts for each of its genres, and a track for a genre its
// album doesn't have. A genre's name is its most common spelling.
function genreList(albums, tracks, enabled) {
    const byId = {};
    const order = [];
    const add = (g, library, albumCount, trackCount) => {
        let e = byId[g.id];
        if (!e) {
            e = byId[g.id] = {
                "id": g.id,
                "name": g.name,
                "albumCount": 0,
                "trackCount": 0,
                "libraries": [],
                "spellings": {}
            };
            order.push(e);
        }
        e.albumCount += albumCount;
        e.trackCount += trackCount;
        if (e.libraries.indexOf(library) < 0)
            e.libraries.push(library);
        const seen = (e.spellings[g.name] ?? 0) + 1;
        e.spellings[g.name] = seen;
        if (seen > e.spellings[e.name])
            e.name = g.name;
    };
    const albumGenres = {};
    for (const a of albums) {
        albumGenres[a.id] = a.genres;
        if (!enabled(a.library))
            continue;
        for (const g of a.genres)
            add(g, a.library, 1, a.trackCount);
    }
    for (const t of tracks) {
        const own = albumGenres[t.albumId] ?? [];
        // genresOf shares one array per field, so most tracks end here
        if (t.genres === own || t.genres.length === 0 || !enabled(t.library))
            continue;
        for (const g of t.genres) {
            if (!own.some(o => o.id === g.id))
                add(g, t.library, 0, 1);
        }
    }
    return order.map(e => ({
                "id": e.id,
                "name": e.name,
                "albumCount": e.albumCount,
                "trackCount": e.trackCount,
                "libraries": e.libraries
            }));
}

// Search ranking, the daemon's: the tier of the whole query in a field is exact 4, prefix 3, word start 2,
// anywhere 1; a title match ranks 4 + its tier, else the best other field's tier, 0 when the words were only
// found apart and -1 when a word is missing. Lists from several libraries interleave by it.

// a letter or digit; scripts without case count as letters, an approximation of Unicode's classes
function wordChar(c) {
    return c >= "0" && c <= "9" || c.toLowerCase() !== c.toUpperCase() || c.charCodeAt(0) >= 0x3040;
}

function tier(field, q) {
    if (field === q)
        return 4;
    if (field.startsWith(q))
        return 3;
    let found = 0;
    for (let i = field.indexOf(q); i > 0; i = field.indexOf(q, i + 1)) {
        if (!wordChar(field.charAt(i - 1)))
            return 2;
        found = 1;
    }
    return found;
}

function searchScore(item, kind, query) {
    const whole = fold(query);
    const words = whole.split(/\s+/).filter(w => w !== "");
    const title = fold(kind === "tracks" ? item.title : item.name);
    const a = kind === "artists" ? "" : fold(item.artist);
    const b = kind === "tracks" ? fold(item.album) : "";
    const year = kind !== "artists" && item.year > 0 ? String(item.year) : "";
    for (const w of words) {
        if (w !== year && title.indexOf(w) < 0 && a.indexOf(w) < 0 && b.indexOf(w) < 0)
            return -1;
    }
    if (whole === "")
        return 0;
    const t = tier(title, whole);
    if (t > 0)
        return 4 + t;
    return whole === year ? 4 : Math.max(tier(a, whole), tier(b, whole));
}

// the items of `list` that `known` doesn't hold, by library and id
function notIn(list, known) {
    const held = {};
    for (const item of known)
        held[item.library + ":" + item.id] = true;
    return list.filter(item => !held[item.library + ":" + item.id]);
}

// The search summary's groups, best fit first. groups: [{id, kind, online, items}] in the page's order, where online
// is a service's group. A kind ranks by its best match, the artist's name counting like the title; the kind of the
// top result comes after its equals, as the card already shows it. Within a kind the library comes first, unless
// the service fits clearly better. A service's playlists close the list.
function orderSearchGroups(groups, query, topKind) {
    const fit = (item, kind) => {
        const score = searchScore(item, kind, query);
        return score > 4 ? score - 4 : score;
    };
    const rows = groups.filter(g => g.items.length > 0).map((g, i) => ({
                "id": g.id,
                "kind": g.kind,
                "fit": Math.max(...g.items.map(item => fit(item, g.kind))),
                "behind": g.online ? 1.5 : 0,
                "last": g.online && g.kind === "playlists" ? 1 : 0,
                "i": i
            }));
    const ofKind = kind => rows.filter(r => r.kind === kind && !r.last);
    const kindFit = kind => Math.max(...ofKind(kind).map(r => r.fit));
    const isTop = kind => kind === topKind ? 1 : 0;
    const order = (x, y) => {
        if (x.last || y.last)
            return x.last - y.last || x.i - y.i;
        if (x.kind === y.kind)
            return (y.fit - y.behind) - (x.fit - x.behind) || x.i - y.i;
        return kindFit(y.kind) - kindFit(x.kind) || isTop(x.kind) - isTop(y.kind) || ofKind(x.kind)[0].i - ofKind(y.kind)[0].i;
    };
    return rows.slice().sort(order).map(r => r.id);
}

// One kind's results with a library's reply added: best score first, then library order, then each library's
// own order. kind: "tracks" | "albums" | "artists"; libraryIndex(id) gives the library's place.
function mergeRanked(current, incoming, kind, query, libraryIndex) {
    const rows = current.concat(incoming).map((item, i) => ({
                "s": searchScore(item, kind, query),
                "l": libraryIndex(item.library),
                "i": i,
                "item": item
            }));
    rows.sort((x, y) => y.s - x.s || x.l - y.l || x.i - y.i);
    return rows.map(r => r.item);
}

// own: the artist's albums when known, for the counts and a fallback cover
function artist(a, own) {
    return withAlbums({
        "library": a.library,
        "id": a.library + ":" + a.id,
        "rawId": a.id,
        "name": a.name ?? "",
        "albumCount": a.albumCount ?? (own ?? []).length,
        "trackCount": 0,
        // the artist's own; coverId may stand in for it
        "ownCoverId": a.coverId ?? "",
        "coverId": "",
        "libraries": [a.library],
        "favorite": a.favorite === true,
        "rating": a.rating ?? 0,
        "subscribers": a.subscribers ?? 0
    }, own ?? []);
}

function withAlbums(artist, albums) {
    return Object.assign({}, artist, {
        // 0 is unknown: some of the artist's albums belong to another one
        "trackCount": albums.length < artist.albumCount ? 0 : albums.reduce((sum, al) => sum + al.trackCount, 0),
        "coverId": artist.ownCoverId || (albums.find(al => al.coverId)?.coverId ?? "")
    });
}

// Small changes to a loaded library. The daemon names the items its lists show differently, {tracks, albums, artists} with its
// ids, and browse.items answers with the rows of those that are left.

// more than this is loaded anew
const itemsMax = 1000;

// What two events name together. undefined is nothing yet; null, from an event that names nothing or from too many, is unknown.
function mergeItems(a, b) {
    if (a === null || !b || !["tracks", "albums", "artists"].every(k => Array.isArray(b[k])))
        return null;
    const out = {};
    let count = 0;
    for (const k of ["tracks", "albums", "artists"]) {
        out[k] = Object.keys(idSet((a?.[k] ?? []).concat(b[k])));
        count += out[k].length;
    }
    return count > itemsMax ? null : out;
}

// Qt's Set searches its entries one by one, so many ids go into an object
function idSet(ids) {
    const out = {};
    for (const id of ids)
        out[id] = true;
    return out;
}

// The list with the library's rows of these ids replaced by the ones given: in place, dropped when none is given, new ones at the
// end. The other rows stay the same objects, and the list the same array when nothing changes.
function patchRows(list, library, ids, rows) {
    const named = idSet(ids);
    const fresh = {};
    for (const r of rows)
        fresh[r.rawId] = r;
    let changed = false;
    const out = [];
    for (const row of list) {
        if (row.library !== library || named[row.rawId] !== true) {
            out.push(row);
            continue;
        }
        changed = true;
        if (fresh[row.rawId])
            out.push(fresh[row.rawId]);
        delete fresh[row.rawId];
    }
    const added = rows.filter(r => fresh[r.rawId] === r);
    return changed || added.length > 0 ? out.concat(added) : list;
}

// patchRows for artists, from the daemon's rows. The counts and covers that come from their albums change with those, so the artists
// of the named albums, before and after, are worked out again too.
function patchArtists(artists, library, named, rows, oldAlbums, albums) {
    const ids = idSet(named.albums);
    const moved = {};
    for (const al of oldAlbums.concat(albums)) {
        if (al.library === library && ids[al.rawId] === true)
            moved[al.artistId] = true;
    }
    for (const r of rows)
        moved[library + ":" + r.id] = true;
    const own = groupBy(albums.filter(al => moved[al.artistId] === true), al => al.artistId);
    const patched = patchRows(artists, library, named.artists, rows.map(r => artist(r, own[library + ":" + r.id])));
    const read = idSet(named.artists);
    let changed = false;
    const out = patched.map(a => {
        if (a.library !== library || moved[a.id] !== true || read[a.rawId] === true)
            return a;
        changed = true;
        return withAlbums(a, own[a.id] ?? []);
    });
    return changed ? out : patched;
}

// The ids of the libraries whose server has its music again. Its sync may find
// the catalog as it was, so what was read meanwhile has to be read again.
function refilled(before, now) {
    const empty = l => (l.noticeCodes ?? []).some(n => n.code === "libraryEmpty");
    const was = before.filter(empty).map(l => l.id);
    return now.filter(l => was.indexOf(l.id) >= 0 && l.available && !empty(l)).map(l => l.id);
}

// old: the UI's earlier copy, whose loaded tracks are kept
function playlist(p, old) {
    return {
        "library": p.library,
        "id": p.library + ":" + p.id,
        "rawId": p.id,
        "name": p.name ?? "",
        "kind": "server",
        "owner": p.owner ?? "",
        "readOnly": p.readOnly === true,
        "coverId": p.coverId ?? "",
        "trackCount": p.trackCount ?? 0,
        "duration": p.duration ?? 0,
        "items": old?.items ?? [],
        "loaded": old?.loaded ?? false,
        // only the first page of the tracks is in; the daemon says when the rest is
        "partial": old?.partial === true,
        "cut": old?.cut === true,
        "mosaic": [],
        "cover": {
            "type": "auto"
        }
    };
}

function localPlaylist(p, old) {
    return {
        "library": "",
        "id": ":" + p.id,
        "rawId": p.id,
        "name": p.name ?? "",
        "kind": "local",
        "readOnly": false,
        "coverId": "",
        "trackCount": p.trackCount ?? 0,
        "duration": p.duration ?? 0,
        "items": old?.items ?? [],
        "loaded": old?.loaded ?? false,
        "mosaic": p.mosaic ?? [],
        "cover": p.cover ?? {
            "type": "auto"
        }
    };
}

// Whether an address is another server than the saved one, as the daemon sees
// it: another host or port, or https given up. Headers and certificates are
// for one server.
function otherServer(saved, typed) {
    const parts = address => {
        const m = /^(?:([a-z]+):\/\/)?(?:[^\/@]*@)?(\[[^\]]*\]|[^\/:?#]*)(?::(\d+))?/i.exec(address) ?? [];
        const scheme = (m[1] ?? "").toLowerCase();
        const port = m[3] ?? "";
        const implied = scheme === "http" && port === "80" || scheme === "https" && port === "443";
        return [scheme, (m[2] ?? "").toLowerCase(), implied ? "" : port];
    };
    const a = parts(saved);
    const b = parts(typed);
    return a[1] !== b[1] || a[2] !== b[2] || a[0] === "https" && b[0] === "http";
}

// old: the UI's earlier copy; scanning is the UI's own flag (libraries.list has no scan state)
function library(l, old) {
    const config = l.config ?? {};
    // how a server is reached beside its address
    const connection = {
        "secondUrl": config.secondUrl ?? "",
        "clientCert": config.clientCert ?? "",
        "headers": config.headers ?? [],
        "trust": Object.keys(config.trust ?? {}).sort().map(address => ({
                    "address": address,
                    "fingerprint": config.trust[address]
                })),
        // one an address presented that could be accepted
        "certificate": l.certificate ?? null,
        // the plain first address is held back on this network
        "otherNetwork": l.otherNetwork ?? false
    };
    connection.usesConnection = connection.secondUrl !== "" || connection.clientCert !== "" || connection.headers.length > 0 || connection.trust.length > 0 || connection.certificate !== null;
    return Object.assign(connection, {
        "id": l.id,
        "name": l.name,
        "kind": l.kind,
        "enabled": l.enabled !== false,
        "available": l.available !== false,
        "folders": config.folders ?? [],
        // a local library reads the folders below its own unless the option is false
        "subfolders": config.subfolders !== false,
        "url": config.url ?? "",
        "user": config.account || (config.username ?? ""),
        // a session library used without an account
        "anonymous": config.anonymous === true,
        "auth": config.auth ?? "",
        "capabilities": l.capabilities ?? [],
        "noticeCodes": l.noticeCodes ?? [],
        "error": l.error ?? "",
        "errorCode": l.errorCode ?? "",
        "scanning": old?.scanning ?? false,
        "lastScan": l.lastScan ?? 0,
        "synced": l.synced === true,
        // the tracks its rows hold: what a shuffle over everything draws from
        "trackCount": l.trackCount ?? 0,
        "writeMarks": config.writeMarks === true,
        // only a server that keeps favorites reports it
        "syncFavorites": l.syncFavorites,
        // only a server that keeps a play queue reports it
        "syncQueue": l.syncQueue,
        // only a source that can filter reports it
        "hideAI": l.hideAI,
        "preferSongs": l.preferSongs
    });
}

// What lists and covers ask of the libraries, without the fields a scan moves
function libraryFacts(libraries) {
    return libraries.map(l => ({
                "id": l.id,
                "name": l.name,
                "kind": l.kind,
                "enabled": l.enabled,
                "capabilities": l.capabilities
            }));
}

// a library the daemon can list right now: a server with a complete sync can while it is unreachable, and
// one still being built can't until its capabilities arrive
function browsable(l) {
    return l.enabled && (l.available !== false || l.synced === true) && (l.capabilities ?? []).indexOf("browse") >= 0;
}

// a queue origin from the daemon to the UI's play context
function contextOf(origin) {
    switch (origin.kind) {
    case "album":
    case "playlist":
    case "artist":
    case "folder":
        return {
            "type": origin.kind,
            "id": (origin.library ?? "") + ":" + (origin.id ?? ""),
            "name": origin.name ?? ""
        };
    case "library":
        return {
            "type": "library",
            "id": origin.library || origin.id
        };
    case "adhoc":
        return {
            "type": "adhoc",
            "name": origin.name ?? ""
        };
    case "radio":
    case "genre":
    case "view":
        return {
            "type": origin.kind,
            "id": origin.id ?? "",
            "name": origin.name ?? ""
        };
    case "favorites":
    case "history":
    case "search":
        return {
            "type": origin.kind
        };
    }
    return {
        "type": "tracks"
    };
}

// the stable id of a Home shelf: a service's shelf and one of the app's suggestions by its own name, a recommendation feed by the feed, else the
// kind of source it shows
function shelfId(shelf) {
    if (shelf.type === "recommendation")
        return feedShelfId(shelf.options.feed ?? "");
    // both have a Discover, whose counts must not mix
    if (shelf.type === "suggested")
        return "recs-" + (shelf.options.shelf ?? "");
    return shelf.type === "serviceShelf" ? shelf.options.shelf ?? "" : shelf.type;
}

// A feed's id may be a title, and the daemon takes ASCII ids of at most 64 characters: the feed's ASCII letters, or
// a hash of it where it has none
function feedShelfId(feed) {
    const slug = feed.replace(/[^A-Za-z0-9_-]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 59);
    let hash = 0x811c9dc5;
    for (let i = 0; i < feed.length; i++)
        hash = Math.imul(hash ^ feed.charCodeAt(i), 0x01000193);
    return "feed-" + (slug || (hash >>> 0).toString(16));
}

// "Listen again" is the user's own history rather than a suggestion
function ownHistoryFeed(feed, title) {
    return /^(FEmusic_)?listen[-_]again$/.test(feed) || title === "Listen again";
}

// The context of tracks queued from a shelf, so their listens say so; null from anywhere else
function queuedFrom(tracks, shelf) {
    if (!shelf || tracks.length === 0)
        return null;
    if (tracks.length > 1)
        return {
            "type": "tracks",
            "shelf": shelf
        };
    const track = tracks[0];
    return {
        "type": "track",
        "id": track.library + ":" + track.id,
        "name": track.title ?? "",
        "shelf": shelf
    };
}

// The origin the daemon stores with a queue, from a play context {type, id?, name?, albums?, shelf?}. known is
// what the UI knows of the item: album(id), playlist(id), artist(id), libraryName(id), genreName(id), searchQuery.
function originOf(context, known) {
    const origin = kindOrigin(context ?? {}, known);
    if (context?.albums === true)
        origin.albums = true;
    if (context?.shelf)
        origin.shelf = context.shelf;
    return origin;
}

function kindOrigin(context, known) {
    const id = context.id ?? "";
    const at = id.indexOf(":");
    // an item the catalog doesn't hold (live, or an artist on tracks only) still says where it lives in its id
    const item = (found, name) => ({
                "kind": context.type,
                "library": found?.library ?? id.slice(0, Math.max(at, 0)),
                "id": found?.rawId ?? id.slice(at + 1),
                "name": name ?? context.name ?? ""
            });
    switch (context.type) {
    case "folder":
        {
            const folder = item();
            // the daemon refuses a longer id, so a very deep folder keeps only its name
            if (unescape(encodeURIComponent(folder.id)).length > 512)
                delete folder.id;
            return folder;
        }
    case "track":
        return item();
    case "album":
        {
            const a = known.album(id);
            return item(a, a?.title);
        }
    case "playlist":
        {
            const p = known.playlist(id);
            return item(p, p?.name);
        }
    case "artist":
        {
            const a = known.artist(id);
            return item(a, a?.name);
        }
    case "library":
        return {
            "kind": "library",
            "library": id,
            "id": id,
            "name": known.libraryName(id)
        };
    case "genre":
    case "view":
        return {
            "kind": context.type,
            "id": id,
            "name": context.type === "genre" ? known.genreName(id) : ""
        };
    case "search":
        return {
            "kind": "search",
            "name": known.searchQuery
        };
    case "favorites":
    case "history":
        return {
            "kind": context.type
        };
    }
    return {
        "kind": "tracks"
    };
}

// Which kept order (resort) a list sorts in: what the order depends on besides its items, and which list it is
// (base, listId), as a long list shows the kept order while it sorts. A sort by library can show a library's name,
// so a rename invalidates it.
function sortSignature(type, options, sortKey, libraries) {
    return JSON.stringify([type, options.base ?? "", options.listId ?? "", options.filters, options.rules, sortKey, options.descending === true, sortKey === "library" ? libraries.map(l => [l.id, l.name]) : null]);
}

// The group an item falls in for a custom page's Group by; "" when it has none
function groupLabel(group, item) {
    switch (group) {
    case "artist":
        return String(item.artist ?? "");
    case "album":
        return String(item.album ?? "");
    case "genre":
        return String(item.genre ?? "");
    case "year":
        return item.year > 0 ? String(item.year) : "";
    case "initial":
        {
            const c = String(item.title ?? item.name ?? "").trim().charAt(0);
            if (c === "")
                return "";
            return c.toLowerCase() !== c.toUpperCase() ? c.toUpperCase() : "#";
        }
    }
    return "";
}

// a number from the seed and the item, the same for the same pair
function seededRank(seed, item) {
    const text = seed + "/" + (item.library ?? "") + "/" + (item.id ?? item.name ?? "");
    let h = 2166136261;
    for (let i = 0; i < text.length; i++)
        h = Math.imul(h ^ text.charCodeAt(i), 16777619);
    return h >>> 0;
}

// What a custom page does to its sorted list: random order (sort "random", from `seed`, so the order holds
// while the list is rebuilt), the first `limit` items, then stable grouping, groups A to Z and the unnamed last.
function shape(list, options, seed, group) {
    let out = list;
    if (options.sort === "random")
        out = sortBy(out, i => seededRank(seed, i), i => "", false);
    if (options.limit > 0)
        out = out.slice(0, options.limit);
    if (group === "" || group === undefined)
        return out;
    const rows = out.map(item => ({
                "g": groupLabel(group, item),
                "item": item
            }));
    return mergeSort(rows, (a, b) => (a.g === "") - (b.g === "") || (a.g !== "" ? a.g.localeCompare(b.g) : 0)).map(r => r.item);
}

// The folded names of the last searched list, dropped with the text so a large library is not held twice.
var _searched = null;
var _names = null;

function namesOf(item) {
    let names = [item.title, item.name, item.artist, item.album, item.genre].filter(v => typeof v === "string").join("\n");
    for (const a of item.artists ?? []) {
        if (a.name !== item.artist)
            names += "\n" + a.name;
    }
    return fold(names);
}

// the items holding every word of `text` in their names (title, name, artists, album, genre), accents and case
// ignored
function filterText(list, text) {
    const words = fold(text).split(/\s+/).filter(w => w !== "");
    if (words.length === 0) {
        if (list === _searched)
            _searched = _names = null;
        return list;
    }
    if (list !== _searched) {
        _searched = list;
        _names = list.map(namesOf);
    }
    const names = _names;
    return list.filter((item, i) => words.every(w => names[i].indexOf(w) >= 0));
}

// the items a marks event names: a heart sends "id", a sync's batch "ids"
function markIds(m) {
    if (Array.isArray(m.ids))
        return m.ids;
    return typeof m.id === "string" ? [m.id] : [];
}

// Whether a marks event is a heart set in the app: a sync sends "ids", also for a single item.
function heartedHere(m) {
    return m.favorite === true && typeof m.id === "string";
}

// a copy of list with patch applied to the library's items among ids, or null when none is there
function patchMarked(list, library, ids, patch) {
    const wanted = idSet(ids);
    let hit = false;
    const next = list.map(a => {
        if (a.library !== library || wanted[a.rawId] !== true)
            return a;
        hit = true;
        return Object.assign({}, a, patch);
    });
    return hit ? next : null;
}

// a copy of marks with no favorite left on the library's tracks, albums and artists (those stay with keepArtists,
// where they are follows); ratings stay
function unmarkFavorites(marks, library, keepArtists) {
    const next = {};
    for (const k of Object.keys(marks)) {
        const own = k.startsWith(library + ":") || k.startsWith("album|" + library + ":") || !keepArtists && k.startsWith("artist|" + library + ":");
        next[k] = own ? Object.assign({}, marks[k], {
            "favorite": false
        }) : marks[k];
    }
    return next;
}

// The artists the user follows on a service: the hearted ones of a library that can subscribe. With Sync favorites
// off a follow made in the app isn't sent, but it counts here too.
function subscribedArtists(artists, libraries) {
    const follows = new Set(followingLibraries(libraries));
    return artists.filter(a => a.favorite && follows.has(a.library));
}

// `listed` with the followed artists it lacks added, each artist (library and id) once; a listed row wins
function withFollowed(listed, followed) {
    const seen = idSet(listed.map(a => a.library + "\n" + a.id));
    return listed.concat(followed.filter(a => seen[a.library + "\n" + a.id] !== true));
}

// the ids of the libraries whose artist hearts are follows; their artists list is what is followed
function followingLibraries(libraries) {
    return libraries.filter(l => l.enabled && (l.capabilities ?? []).indexOf("subscribe") >= 0).map(l => l.id);
}

// search results with the library's albums, tracks and, without keepArtists, artists unfavorited; a list the
// results lack stays absent
function unfavoriteResults(results, library, keepArtists) {
    const next = Object.assign({}, results);
    for (const list of keepArtists ? ["albums", "tracks"] : ["albums", "artists", "tracks"]) {
        if (Array.isArray(results[list]))
            next[list] = results[list].map(i => i.library === library && i.favorite ? Object.assign({}, i, {
                    "favorite": false
                }) : i);
    }
    return next;
}

// Live catalog items: what an online source answers for things outside the synced library. They are UI objects
// like the synced ones, marked live, with the library stamped on (the replies of one call share it).

function _stamp(item, library) {
    return Object.assign({}, item, {
        "library": library
    });
}

function liveTrack(t, library) {
    return Object.assign(track(_stamp(t, library)), {
        "live": true,
        "video": t.video === true
    });
}

function liveAlbum(a, library) {
    return Object.assign(album(_stamp(a, library)), {
        "live": true,
        "tracks": (a.tracks ?? []).map(t => liveTrack(t, library))
    });
}

function liveArtist(reply, library) {
    const a = reply.artist ?? reply;
    return {
        "artist": Object.assign(artist(_stamp(a, library)), {
            "live": true
        }),
        "topTracks": (reply.topTracks ?? []).map(t => liveTrack(t, library)),
        "sections": (reply.sections ?? []).map(s => ({
                    "id": s.id ?? "",
                    "title": s.title ?? "",
                    "more": s.more === true,
                    "albums": (s.albums ?? []).map(al => liveAlbum(al, library))
                })),
        "related": (reply.related ?? []).map(r => Object.assign(artist(_stamp(r, library)), {
                "live": true
            }))
    };
}

function livePlaylist(p, library) {
    const items = (p.tracks ?? []).map(t => liveTrack(t, library));
    return Object.assign(playlist(_stamp(p, library)), {
        "live": true,
        "items": items,
        "loaded": true,
        "partial": p.partial === true,
        "trackCount": items.length,
        "duration": items.reduce((sum, t) => sum + t.duration, 0)
    });
}

// [{id, title, cursor, items:[{type, track|album|playlist|artist}]}]: cursor is "" after the last page; an item of a type this version doesn't know is skipped
function liveShelves(shelves, library) {
    const convert = {
        "track": liveTrack,
        "album": liveAlbum,
        "playlist": livePlaylist,
        "artist": (a, lib) => liveArtist(a, lib).artist
    };
    return (shelves ?? []).map(s => ({
                "id": s.id ?? "",
                "title": s.title ?? "",
                "kind": s.kind ?? "",
                "strapline": s.strapline ?? "",
                "library": library,
                "cursor": s.cursor ?? "",
                "unchecked": s.unchecked === true,
                "kindPending": s.kindPending === true,
                "kindUnknown": s.kindUnknown === true,
                "items": (s.items ?? []).filter(i => Object.prototype.hasOwnProperty.call(convert, i.type) && i[i.type]).map(i => ({
                            "type": i.type,
                            [i.type]: convert[i.type](i[i.type], library)
                        }))
            }));
}

// The kinds of shelf a library's own start page is known to send, in the order Add shelf lists them. free: it also
// comes without an account.
const feedKinds = [["quick-picks", "bolt"], ["listen-again", "replay"], ["keep-listening", "resume"], ["song-mixes", "instant_mix", true], ["your-daily-discover", "explore"], ["trending-songs-for-you", "trending_up"], ["albums-for-you", "album"], ["FEmusic_new_releases_albums", "new_releases", true], ["forgotten-favorites", "favorite"], ["long-listens", "schedule"], ["covers-and-remixes", "queue_music"], ["from-the-community", "group"], ["recaps", "calendar_month"], ["today-s-biggest-hits", "star", true], ["throwback", "history", true], ["because", "headphones"], ["similar", "hub"], ["more-from", "library_music"], ["artist", "artist"]].map(([kind, icon, free]) => ({
            "kind": kind,
            "icon": icon,
            "free": free === true
        }));
// nothing but clips and live stations
const videoKinds = ["listen-together", "music-videos-for-you", "live-performances"];

function feedKind(ref) {
    return feedKinds.find(k => k.kind === ref) ?? null;
}

// what a Home shelf keeps of a start page's shelf
function feedRef(shelf) {
    return shelf.kind || shelf.id;
}

// the shelf a Home shelf names: of its kind the first that holds something, else the one with that id
function findFeed(shelves, ref) {
    return shelves.find(s => s.kind === ref && s.items.length > 0) ?? shelves.find(s => s.kind === ref) ?? shelves.find(s => s.id === ref);
}

// not there, but some shelves' kinds aren't known yet or couldn't be looked up, so it may be one of those
function feedPending(shelves, ref) {
    return !findFeed(shelves, ref) && (anyPending(shelves) || shelves.some(s => s.kindUnknown === true && (s.title ?? "") !== ""));
}

// one of no title never shows, so its kind isn't waited for
function anyPending(shelves) {
    return shelves.some(s => s.kindPending === true && (s.title ?? "") !== "");
}

// whether such an answer is asked for again; attempts: how often in a row it was
function asksAgain(pending, attempts, visible) {
    return pending && visible && attempts < 2;
}

// whether two lists of [{type, item}] draw the same tiles
function sameItems(a, b) {
    return a.length === b.length && a.every((e, i) => e.type === b[i].type && e.item.id === b[i].item.id);
}

// The shelves of a library's own start page worth showing: without those of videos only
function feedShelves(shelves) {
    return shelves.filter(s => {
        const items = s.items ?? [];
        const ref = feedRef(s);
        if ((s.title ?? "") === "" || items.length === 0 || videoKinds.indexOf(ref) >= 0)
            return false;
        return feedKind(ref) !== null || !items.every(i => i.type === "track" && i.track.video === true && !(i.track.duration > 0));
    });
}

// ids that carry their subject, so they name a kind even once the shelf is gone
const subjectIds = [[/^because-you-(listened|like|liked)-/, "because"], [/^similar-to-/, "similar"], [/^more-from-/, "more-from"]];

// Home's shelves with the feeds stored by id moved to their kind, null when none moves. One whose kind Home already
// has goes instead, unless that would take a shown shelf for a hidden one.
function upgradeFeeds(shelves, library, answer) {
    const single = s => s.type === "recommendation" && s.options.source === library;
    const target = s => {
        const feed = s.options.feed;
        if (answer.some(a => a.kind === feed))
            return "";
        const kind = answer.find(a => a.id === feed)?.kind || subjectIds.find(p => p[0].test(feed))?.[1] || "";
        return kind === feed ? "" : kind;
    };
    // the shelves that have a kind, as {feed, hidden}
    const held = shelves.filter(s => single(s) && target(s) === "").map(s => ({
                "feed": s.options.feed,
                "hidden": s.hidden === true
            }));
    let changed = false;
    const next = [];
    for (const s of shelves) {
        const kind = single(s) ? target(s) : "";
        if (kind === "") {
            next.push(s);
            continue;
        }
        changed = true;
        const twins = held.filter(h => h.feed === kind);
        if (twins.length > 0 && (s.hidden === true || twins.some(h => !h.hidden)))
            continue;
        held.push({
            "feed": kind,
            "hidden": s.hidden === true
        });
        next.push(Object.assign({}, s, {
            "options": Object.assign({}, s.options, {
                "feed": kind
            })
        }));
    }
    return changed ? next : null;
}

// a header's words: the title, behind its strapline unless it says that already
function feedHeading(shelf, join) {
    const strapline = shelf.strapline ?? "";
    return strapline === "" || shelf.title.toLowerCase().indexOf(strapline.toLowerCase()) >= 0 ? shelf.title : join(strapline, shelf.title);
}

// the sections of the library's page that show a row of the start page in place of their own
const sectionFeeds = {
    "mixes": "FEmusic_mixed_for_you",
    "new-releases": "FEmusic_new_releases_albums"
};

function sectionFeed(type) {
    return sectionFeeds[type] ?? "";
}

// kinds the table doesn't name, kept once sent so Add shelf keeps listing them: {library: [{id, title}]}, oldest
// first. Titles are the service's, so both they and the file are checked.
const maxRemembered = 64;

function rememberedFeeds(stored, library) {
    if (!stored || !Object.prototype.hasOwnProperty.call(stored, library) || !Array.isArray(stored[library]))
        return [];
    const text = v => typeof v === "string" && v !== "" && !/[\u0000-\u001f\u007f-\u009f]/.test(v);
    const seen = [];
    return stored[library].slice(0, maxRemembered).filter(f => {
        if (!f || !text(f.id) || f.id.length > 256 || !text(f.title) || seen.indexOf(f.id) >= 0 || feedKind(f.id))
            return false;
        seen.push(f.id);
        return true;
    }).map(f => ({
                "id": f.id,
                "title": f.title.slice(0, 200)
            }));
}

// stored with an answer's shelves taken in, null when that changes nothing
function rememberFeeds(stored, library, shelves) {
    // the start page's mixes are the app's Mixes for you in Add shelf
    // one without a kind yet may be a table entry under a translated id
    const offered = feedShelves(shelves).filter(s => s.kind && s.id !== sectionFeeds.mixes);
    const sent = rememberedFeeds({
        [library]: offered.map(s => ({
                    "id": feedRef(s),
                    "title": s.title
                }))
    }, library);
    const before = rememberedFeeds(stored, library);
    // an entry under the id of a shelf that has a kind by now
    const kept = before.filter(f => !offered.some(s => s.id === f.id && feedRef(s) !== f.id));
    const next = kept.map(f => sent.find(s => s.id === f.id) ?? f).concat(sent.filter(s => !kept.some(f => f.id === s.id)));
    while (next.length > maxRemembered) {
        const gone = next.findIndex(f => !sent.some(s => s.id === f.id));
        next.splice(Math.max(0, gone), 1);
    }
    return JSON.stringify(next) === JSON.stringify(before) ? null : Object.assign({}, stored, {
        [library]: next
    });
}

// What Add shelf lists of a library, [{id, title}], title "" for a kind of the table: the table, what was sent of
// other kinds, then the feeds `held` by Home that neither has
function offeredFeeds(stored, library, anonymous, held) {
    const out = feedKinds.filter(k => !anonymous || k.free).map(k => ({
                "id": k.kind,
                "title": ""
            })).concat(rememberedFeeds(stored, library));
    for (const f of held) {
        if (f.id !== sectionFeeds.mixes && !feedKind(f.id) && !out.some(o => o.id === f.id))
            out.push(f);
    }
    return out;
}

// stored without the libraries that are gone, null when all are there
function pruneFeeds(stored, libraryIds) {
    const keys = Object.keys(stored ?? {});
    const kept = keys.filter(k => libraryIds.indexOf(k) >= 0);
    if (kept.length === keys.length)
        return null;
    const next = {};
    for (const k of kept)
        next[k] = stored[k];
    return next;
}

// Playlist end events that came before the reply they end: [{key, ok, at}], newest last, each kept for maxAge ms
// and at most max of them.
function endsRemember(ends, key, ok, now, maxAge, max) {
    return (ends ?? []).filter(e => e.key !== key && now - e.at <= maxAge).concat([
        {
            "key": key,
            "ok": ok,
            "at": now
        }
    ]).slice(-max);
}

// Whether a playlist copy holds all its tracks: loaded, not in part and not cut short
function holdsWhole(p) {
    return p?.loaded === true && p.partial !== true && p.cut !== true;
}

// The index of the track with this id nearest to want; want itself when the track at want has that id or none has
function nearestWithId(list, want, id) {
    if (id === undefined || list[want]?.id === id)
        return want;
    let best = want, gap = Infinity;
    list.forEach((t, i) => {
        if (t.id === id && Math.abs(i - want) < gap) {
            best = i;
            gap = Math.abs(i - want);
        }
    });
    return best;
}

// The index in a view's shown tracks to start from: the clicked row (view.id at item position view.position), else the
// nearest shown row with that id (the playlist may have changed meanwhile), else the first row
function viewStart(shown, view) {
    if (view.id === undefined)
        return 0;
    let best = 0, gap = Infinity;
    shown.forEach((t, i) => {
        if (t.id === view.id && Math.abs(t.position - view.position) < gap) {
            best = i;
            gap = Math.abs(t.position - view.position);
        }
    });
    return best;
}

// The remembered end of key, or undefined when none is fresh
function endsFind(ends, key, now, maxAge) {
    return (ends ?? []).find(e => e.key === key && now - e.at <= maxAge);
}

// A small least-recently-used list: [{key, value}], oldest first, never above max entries.

function lruGet(list, key) {
    return list.find(e => e.key === key)?.value;
}

function lruTouch(list, key) {
    const at = list.findIndex(e => e.key === key);
    return at < 0 ? list : list.filter((e, i) => i !== at).concat([list[at]]);
}

function lruPut(list, key, value, max) {
    return list.filter(e => e.key !== key).concat([
        {
            "key": key,
            "value": value
        }
    ]).slice(-max);
}

function _cleanTags(list) {
    return (list ?? []).map(m => ({
                "id": String(m.id ?? ""),
                "name": String(m.name ?? ""),
                "color": /^#[0-9a-fA-F]{6}$/.test(m.color ?? "") ? m.color : ""
            })).filter(m => m.id !== "");
}

// {charts, newReleases, moods, genres}; a colour that isn't #rrggbb becomes "" so it can't reach a binding
function liveExplore(reply, library) {
    return {
        "library": library,
        "charts": liveShelves(reply.charts, library),
        "newReleases": (reply.newReleases ?? []).map(a => liveAlbum(a, library)),
        "moods": _cleanTags(reply.moods),
        "genres": _cleanTags(reply.genres)
    };
}

// one entry per library, or {library, error, code} for one that failed
function liveSearch(reply) {
    return (reply ?? []).map(r => r.error ? {
            "library": r.library,
            "error": r.error,
            "code": r.code ?? ""
        } : {
            "library": r.library,
            "artists": (r.artists ?? []).map(a => liveArtist(a, r.library).artist),
            "albums": (r.albums ?? []).map(a => liveAlbum(a, r.library)),
            "tracks": (r.tracks ?? []).map(t => liveTrack(t, r.library)),
            "playlists": (r.playlists ?? []).map(p => livePlaylist(p, r.library))
        });
}

// {type, cursor, items} of catalog.searchPage; the cursor is "" after the last page
function liveSearchPage(reply, library) {
    const convert = {
        "tracks": liveTrack,
        "albums": liveAlbum,
        "artists": (a, lib) => liveArtist(a, lib).artist,
        "playlists": livePlaylist
    };
    const type = reply.type ?? "";
    const toItem = Object.prototype.hasOwnProperty.call(convert, type) ? convert[type] : null;
    return {
        "type": type,
        "cursor": reply.cursor ?? "",
        "items": toItem ? (reply.items ?? []).map(i => toItem(i, library)) : []
    };
}

// The sections of an online library's own page, in order. Signed out leaves what needs an account: the library row,
// the mixes and the artists' releases.
function curatedSections(signedOut) {
    return signedOut ? ["signIn", "new-releases", "trending", "feed", "moods"] : ["library", "mixes", "feed", "new-from-artists", "new-releases", "trending", "discover", "moods"];
}

// The sections of Home's "YouTube Music home" shelf: the library page's without the sign-in card, and without what
// Home shows as a shelf of its own
function homeSections(signedOut, shelves, library) {
    const releases = shelves.some(s => !s.hidden && s.type === "suggested" && s.options.shelf === "newReleases");
    // "" follows the account, so it shows nothing without one
    const own = type => (type === "new-releases" || type === "trending") && shelves.some(s => !s.hidden && s.type === "serviceShelf" && s.options.shelf === type && (s.options.source === library || !signedOut && (s.options.source ?? "") === ""));
    return curatedSections(signedOut).filter(type => type !== "signIn" && !(releases && type === "new-from-artists") && !own(type));
}

// Whether none of those sections has anything. startPage: the start page's shelves, null when unknown; known(type):
// that section was empty at the last answer.
function sectionsEmpty(types, startPage, skipped, known) {
    return types.every(type => {
        if (type === "feed")
            return startPage !== null ? pageFeeds(startPage, skipped).length === 0 : known(type);
        const row = sectionFeeds[type];
        if (row && feedShelves((startPage ?? []).filter(s => s.id === row)).length > 0)
            return false;
        return known(type);
    });
}

// What a section with a row on the start page shows: "feed" that row, "section" the app's own shelf in its place,
// "none" nothing, as Home shows it already. answer: the start page's shelves; skipped: its feeds Home shows on their
// own; home: Home's shelves, [] on the library's page.
function sectionSource(type, answer, skipped, home) {
    const row = sectionFeeds[type];
    if (feedShelves(answer.filter(s => s.id === row)).length > 0)
        return skipped.indexOf(row) >= 0 ? "none" : "feed";
    return type === "mixes" && home.some(s => !s.hidden && s.type === "serviceShelf" && s.options.shelf === "mixes") ? "none" : "section";
}

// the feeds of a library that Home holds as shelves of their own
function heldFeeds(shelves, library) {
    return shelves.filter(s => s.type === "recommendation" && s.options.source === library).map(s => s.options.feed);
}

// those of them it shows
function homeFeeds(shelves, library) {
    return heldFeeds(shelves.filter(s => !s.hidden), library);
}

// Home's visible "YouTube Music home" shelf, null when there is none
function shownFeedShelf(shelves) {
    return shelves.find(s => s.type === "serviceShelf" && !s.hidden && s.options.shelf === "feed") ?? null;
}

// how one of its shelves looks: options as the user chose them (null on the library's page), usual the layout it has
// when that choice is automatic
function sectionLook(options, usual) {
    const chosen = (options?.layout ?? "auto") !== "auto";
    return {
        "layout": chosen ? options.layout : usual,
        "size": options?.size ?? "m",
        "columns": chosen ? options.columns : "auto"
    };
}

// The start page's shelves shown as a group, [{id, songs}]: without those that stand in a section of their own.
// songs: nothing but songs.
// skipped: the feeds that show elsewhere
function pageFeeds(shelves, skipped) {
    const sections = Object.keys(sectionFeeds).map(sectionFeed);
    const shown = (skipped ?? []).map(ref => findFeed(shelves, ref)?.id);
    return feedShelves(shelves).filter(s => sections.indexOf(s.id) < 0 && shown.indexOf(s.id) < 0).map(s => ({
                "id": s.id,
                "songs": s.items.every(i => i.type === "track")
            }));
}

// the lists of the library row that hold something; counts: {favorites, albums, playlists, artists}
function libraryTiles(counts) {
    return ["favorites", "albums", "playlists", "artists"].filter(k => (counts[k] ?? 0) > 0);
}

// a service shelf's entries from an Explore answer, for a library without Home shelves: its new releases, or as
// Trending the first chart of only songs; null for a shelf Explore doesn't hold
function exploreEntries(shelf, page) {
    switch (shelf) {
    case "new-releases":
        return (page?.newReleases ?? []).map(a => ({
                    "type": "album",
                    "item": a
                }));
    case "trending":
        {
            const chart = (page?.charts ?? []).find(c => c.items.length > 0 && c.items.every(i => i.type === "track"));
            return (chart?.items ?? []).map(i => ({
                        "type": i.type,
                        "item": i[i.type]
                    }));
        }
    }
    return null;
}
