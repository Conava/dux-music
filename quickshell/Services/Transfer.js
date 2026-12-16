.pragma library

// What the daemon says about kept copies and saved files, as the UI reads it: item and track keys, the states
// the topics carry, what a button, a menu or a row shows for them. No QML here, so tests/transfer.test.js runs
// them under node. An item is {library, kind, id}; a track is "library:id".

const maxAsk = 2000;

// A track that can be asked about: a pending pick has an empty id, and one such ref makes the daemon refuse a whole
// batch. Every watch, keep and save goes through this filter.
function hasId(t) {
    return !!t && (t.library ?? "") !== "" && (t.id ?? "") !== "";
}

// the item a page or menu holds, from its "library:id" id; local playlists are ":id"
function itemRef(kind, id) {
    const cut = (id ?? "").indexOf(":");
    if (cut < 0 || cut === id.length - 1)
        return null;
    return {
        "library": id.slice(0, cut),
        "kind": kind,
        "id": id.slice(cut + 1)
    };
}

function itemKey(ref) {
    return ref.library + "|" + ref.kind + "|" + ref.id;
}

function trackKey(ref) {
    return ref.library + ":" + ref.id;
}

// the last part of a folder's path, the whole path for the root
function baseName(folder) {
    const parts = (folder ?? "").split("/").filter(p => p !== "");
    return parts.length > 0 ? parts[parts.length - 1] : folder ?? "";
}

// the requests that ask for these items and tracks, at most maxAsk of each to a request
function asks(items, tracks) {
    const out = [];
    const n = Math.max(Math.ceil(items.length / maxAsk), Math.ceil(tracks.length / maxAsk));
    for (let i = 0; i < n; i++)
        out.push({
            "items": items.slice(i * maxAsk, (i + 1) * maxAsk),
            "tracks": tracks.slice(i * maxAsk, (i + 1) * maxAsk)
        });
    return out;
}

// maps: {items, tracks} by key. Returns new maps with what `state` ({items, tracks}) says about the keys in
// `wanted` ({items: {key: true}, tracks: {key: true}}); what nobody watches is left out.
function merge(maps, state, wanted) {
    const items = Object.assign({}, maps.items);
    const tracks = Object.assign({}, maps.tracks);
    for (const it of state.items ?? []) {
        const k = itemKey(it);
        if (wanted.items[k])
            items[k] = it;
    }
    for (const t of state.tracks ?? []) {
        const k = trackKey(t);
        if (wanted.tracks[k])
            tracks[k] = t;
    }
    return {
        "items": items,
        "tracks": tracks
    };
}

// maps without the keys nobody watches
function prune(maps, wanted) {
    const keep = (map, want) => {
        const out = {};
        for (const k of Object.keys(map)) {
            if (want[k])
                out[k] = map[k];
        }
        return out;
    };
    return {
        "items": keep(maps.items, wanted.items),
        "tracks": keep(maps.tracks, wanted.tracks)
    };
}

// "off" | "run" | "waiting" | "done" | "failed"
function phase(item) {
    switch (item?.state) {
    case "active":
        return "run";
    case "waiting":
        return "waiting";
    case "done":
        return "done";
    case "failed":
        return "failed";
    }
    return "off";
}

// the tracks of an item left out
function skipped(item) {
    return (item?.skipped ?? []).reduce((n, s) => n + s.count, 0);
}

// the service lists only some of the item's songs (an artist)
function limited(item) {
    return item?.limited === true;
}

// 0..1, -1 while the item's tracks are still being listed
function fraction(item) {
    return (item?.total ?? 0) > 0 ? Math.min(1, item.done / item.total) : -1;
}

// the codes of tracks that were left out; a failure event with one of them shows on the track and in the summary
const skipCodes = ["ageRestricted", "ageNotConfirmed", "trackUnavailable", "needsYtDlp", "needsJsRuntime", "saveFailed", "keepFailed"];

function isSkipCode(code) {
    return skipCodes.indexOf(code) >= 0;
}

// the first reason a track was left out, by how many it holds
function skipCode(item) {
    const list = (item?.skipped ?? []).slice().sort((a, b) => b.count - a.count);
    return list[0]?.code ?? "";
}

// What a track shows in a list: one mark per action that has anything to say, keep first.
// Each is {kind: "keep"|"save", state: "done"|"active"|"queued"|"waiting"|"skipped", code, folder}.
function marks(keep, save) {
    const out = [];
    for (const [kind, t] of [["keep", keep], ["save", save]]) {
        const mark = trackMark(kind, t);
        if (mark)
            out.push(mark);
    }
    return out;
}

function trackMark(kind, t) {
    switch (t?.state) {
    case "done":
        // a code on a done track: the file is there, its folder isn't right now
        return {
            "kind": kind,
            "state": "done",
            "code": t.code ?? "",
            "folder": t.folder ?? ""
        };
    case "active":
        return {
            "kind": kind,
            "state": "active",
            "code": "",
            "folder": ""
        };
    case "pending":
        return {
            "kind": kind,
            "state": (t.code ?? "") === "" ? "queued" : "waiting",
            "code": t.code ?? "",
            "folder": ""
        };
    case "skipped":
        return {
            "kind": kind,
            "state": "skipped",
            "code": t.code ?? "",
            "folder": ""
        };
    }
    return null;
}

// What keeps a copy that no hand of the user holds, in the words of the menu: "album", "playlist", "artist"
// or "rule" for the rest. The tracks' `by` lists are those of cache.state.
function heldBy(tracks) {
    const kinds = tracks.reduce((all, t) => all.concat(t?.by ?? []), []).filter(k => k !== "track");
    for (const k of ["album", "playlist", "artist"]) {
        if (kinds.indexOf(k) >= 0)
            return k;
    }
    return kinds.length > 0 ? "rule" : "";
}

// How many of the tracks (cache.state answers, one per track) are kept by hand and how many only a rule holds
function keepCounts(tracks) {
    let kept = 0, held = 0;
    for (const t of tracks) {
        if (!t || t.state === "idle")
            continue;
        if ((t.by ?? []).indexOf("track") >= 0)
            kept++;
        else
            held++;
    }
    return {
        "kept": kept,
        "held": held
    };
}

// The rows of an item's Save entries, in order; the caller names them. ctx:
//   item      the item's save state, null for a selection of tracks
//   mode      "ask" | "folder" (the save location)
//   folder    the fixed folder, when mode is "folder"
//   blocker   why nothing can be saved, "" when something can
// Each row is {id, enabled}: saveProgress (a line, never acted on), saveStop, saveHere (to the fixed folder),
// saveAsk (pick a folder; "another" when the item was saved before or a fixed folder exists), openFolder.
function saveRows(ctx) {
    const p = phase(ctx.item);
    if (p === "run" || p === "waiting")
        return [
            {
                "id": "saveProgress",
                "enabled": false
            },
            {
                "id": "saveStop",
                "enabled": true
            }
        ];
    const ok = ctx.blocker === "";
    const rows = [];
    const here = ctx.mode === "folder";
    const saved = p === "done" && (ctx.item.folder ?? "") !== "";
    // a fixed folder that already holds the item offers nothing more
    const complete = saved && (ctx.item.missing ?? 0) === 0 && ctx.item.folder === ctx.folder;
    if (here && (!complete || !ok))
        rows.push({
            "id": "saveHere",
            "enabled": ok
        });
    rows.push({
        "id": "saveAsk",
        "enabled": ok,
        "another": here || saved
    });
    if (saved)
        rows.push({
            "id": "openFolder",
            "enabled": ctx.item.code !== "saveFolderGone"
        });
    return rows;
}

// ---- what the service keeps: the maps of kept and saved state, and the toasts that follow events

function emptyMaps() {
    return {
        "items": {},
        "tracks": {}
    };
}

// events: how many have been applied; told: keep items that said they wait; runs: where each keep run started
function emptyModel() {
    return {
        "keep": emptyMaps(),
        "save": emptyMaps(),
        "events": 0,
        "told": {},
        "runs": {}
    };
}

// {key: true} for a list of keys (Object.fromEntries is newer than Qt's JS engine)
function flags(keys) {
    const out = {};
    for (const k of keys)
        out[k] = true;
    return out;
}

// What the watches want: refs and keys of everything in view. Each watch has items and tracks (refs).
function wanted(watches) {
    const items = {};
    const tracks = {};
    for (const w of watches) {
        for (const ref of w.items ?? []) {
            if (ref && (ref.id ?? "") !== "")
                items[itemKey(ref)] = ref;
        }
        for (const ref of w.tracks ?? []) {
            if (hasId(ref))
                tracks[trackKey(ref)] = true;
        }
    }
    return {
        "items": Object.keys(items).map(k => items[k]),
        "tracks": Object.keys(tracks),
        "keys": {
            "items": flags(Object.keys(items)),
            "tracks": tracks
        }
    };
}

function withMaps(model, which, maps) {
    const out = Object.assign({}, model);
    out[which] = maps;
    return out;
}

// An answer to a question that went out when `seen` events had been applied. An event that came since is newer
// than the answer, so the answer is dropped and the question asked again: {model, reask}.
function reply(model, which, state, seen, want) {
    if (seen !== model.events)
        return {
            "model": model,
            "reask": true
        };
    return {
        "model": withMaps(model, which, merge(model[which], state, want.keys)),
        "reask": false
    };
}

// An event of the cacheState ("keep") or saveState ("save") topic: {model, toasts, reask}. Toasts come from events
// only, for items in view: {type: "kept", count} for the tracks this run kept, {type: "waiting", code} once per wait.
// tracksInView says rows ask for track states, which an item's event doesn't carry.
function applyEvent(model, which, e, want, tracksInView) {
    const toasts = [];
    const told = Object.assign({}, model.told);
    const runs = Object.assign({}, model.runs);
    if (which === "keep") {
        for (const it of e.items ?? []) {
            const key = itemKey(it);
            if (!want.keys.items[key] || it.kind === "track")
                continue;
            const now = phase(it);
            if (now === "run" && !runs[key])
                runs[key] = {
                    "start": it.done ?? 0
                };
            if (now === "waiting" && !told[key]) {
                told[key] = true;
                toasts.push({
                    "type": "waiting",
                    "code": it.code ?? ""
                });
            } else if (now !== "waiting") {
                delete told[key];
            }
            if (now === "done" && runs[key]) {
                const count = (it.done ?? 0) - runs[key].start;
                if (count > 0)
                    toasts.push({
                        "type": "kept",
                        "count": count
                    });
            }
            if (now === "done" || now === "off" || now === "failed")
                delete runs[key];
        }
    }
    const next = withMaps(model, which, merge(model[which], e, want.keys));
    next.events = model.events + 1;
    next.told = told;
    next.runs = runs;
    return {
        "model": next,
        "toasts": toasts,
        "reask": e.stale === true || ((e.items ?? []).length > 0 && tracksInView)
    };
}

// Without a watch nothing is kept: the next view asks anew, and no run is told from half of it.
function pruneModel(model, want) {
    const out = Object.assign({}, model);
    out.keep = prune(model.keep, want.keys);
    out.save = prune(model.save, want.keys);
    if (want.items.length === 0 && want.tracks.length === 0) {
        out.told = {};
        out.runs = {};
    }
    return out;
}

// The rows of a menu as it should show: the first answer in full; later ones fill in around the entry the pointer or
// the keyboard is on, and never move rows (a changed order waits for the pointer to leave).
function settleModel(shown, fresh, highlighted) {
    if (shown.length === 0 || highlighted === "")
        return fresh;
    const same = shown.length === fresh.length && shown.every((e, i) => (e.id ?? "") === (fresh[i].id ?? ""));
    if (!same)
        return shown;
    return fresh.map((e, i) => (shown[i].id ?? "") === highlighted ? shown[i] : e);
}

// How many marks the widest row in view has (0 to 2): every remote row keeps that much room, so the columns line up
// and a list with no marks gives up none.
function markSlots(model) {
    let most = 0;
    for (const key of Object.keys(model.keep.tracks).concat(Object.keys(model.save.tracks))) {
        most = Math.max(most, marks(model.keep.tracks[key], model.save.tracks[key]).length);
        if (most === 2)
            break;
    }
    return most;
}

// Whether rows keep room for marks, so they don't shift as the first one shows up while scrolling: once something
// is kept or saved, or a run is going, or a mark was seen. flags: {rules, copies, saveRules, running, seen}.
function reserveMarks(flags) {
    return flags.rules > 0 || flags.copies > 0 || flags.saveRules > 0 || flags.running === true || flags.seen === true;
}

// What to say when a save of tracks queued none: "saved" when all of them are files already, "saving" when some are
// waiting or under way, "nothing" otherwise. states: the tracks' save states.
function alreadyKind(states) {
    if (states.length > 0 && states.every(t => t?.state === "done"))
        return "saved";
    if (states.some(t => t?.state === "pending" || t?.state === "active"))
        return "saving";
    return "nothing";
}

// What a watch shows, as one string to compare; no objects built, as every row has a watch.
function signature(w) {
    let out = "";
    for (const ref of w.items ?? []) {
        if (ref && (ref.id ?? "") !== "")
            out += itemKey(ref) + "\n";
    }
    out += "#";
    for (const ref of w.tracks ?? []) {
        if (hasId(ref))
            out += trackKey(ref) + "\n";
    }
    return out;
}
