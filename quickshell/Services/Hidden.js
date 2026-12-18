.pragma library

// Online songs the user hid: [{library, id, name, artist}]. They never come back from a service.

function key(library, id) {
    return library + "\n" + id;
}

// {key: true} of the list, for hides()
function index(list) {
    const out = {};
    for (const h of list ?? [])
        out[key(h.library, h.id)] = true;
    return out;
}

// track: a converted track
function hides(hidden, track, library) {
    return hidden[key(track.library ?? library ?? "", track.id)] === true;
}

// [{type, track|album|playlist|artist}] without the hidden tracks
function entries(hidden, list) {
    return list.filter(e => e.type !== "track" || !hides(hidden, e.track ?? e.item));
}

function shelves(hidden, list) {
    return list.map(s => Object.assign({}, s, {
            "items": entries(hidden, s.items)
        }));
}

// one library's answer of a catalog search; a failed one stays as it is
function search(hidden, results) {
    return results.map(r => r.error !== undefined ? r : Object.assign({}, r, {
        "tracks": (r.tracks ?? []).filter(t => !hides(hidden, t, r.library))
    }));
}

function searchPage(hidden, page, library) {
    return page.type === "tracks" ? Object.assign({}, page, {
        "items": page.items.filter(t => !hides(hidden, t, library))
    }) : page;
}
