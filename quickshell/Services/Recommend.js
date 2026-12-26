.pragma library
.import "Catalog.js" as Catalog

// The daemon's suggestions as the shelves show them, and the artists kept out of them.

const kinds = ["track", "album", "artist", "playlist"];

function text(v) {
    return typeof v === "string" ? v : "";
}

// the reason each shelf's title already states
const said = {
    "because": "because",
    "keepListening": "continue",
    "discover": "fresh",
    "forgotten": "forgotten",
    "newReleases": "new",
    "timeOfDay": "time"
};

// quiet: the reason only repeats the shelf's title, so it isn't shown
function suggestionOf(raw, shelf) {
    const reason = raw.reason ?? {};
    const out = {
        "reason": text(reason.code),
        "seedKind": text(reason.seedKind),
        "seedId": text(reason.seedId),
        "seedLibrary": text(reason.seedLibrary) || (text(reason.seedId) !== "" ? raw.library : ""),
        "seedName": text(reason.seedName),
        "policy": Number.isInteger(raw.policy) ? raw.policy : 0
    };
    if (out.reason === said[shelf])
        out.quiet = true;
    return out;
}

// The catalog's own copy where the library is synced; an online library's others are like its catalog's answers
function itemOf(raw, known, shelf) {
    const id = raw.kind === "track" ? raw.id : raw.library + ":" + raw.id;
    const convert = {
        "track": Catalog.track,
        "album": Catalog.album,
        "artist": Catalog.artist,
        "playlist": Catalog.playlist
    };
    const own = known[raw.kind](id, raw.library) ?? Object.assign(convert[raw.kind](Object.assign({}, raw, {
        "name": raw.name ?? raw.title
    })), known.online(raw.library) ? {
        "live": true
    } : {});
    return Object.assign({}, own, {
        "suggestion": suggestionOf(raw, shelf)
    });
}

// a playlist of this device has no library, and is there while its list is
function stands(raw, known, usable) {
    if (!raw || kinds.indexOf(raw.kind) < 0 || text(raw.id) === "")
        return false;
    if (text(raw.library) === "")
        return raw.kind === "playlist" && known.playlist(":" + raw.id, "") !== null;
    return usable(raw.library);
}

// [{id, seed, items: [{type, item}]}] of recs.home, without empty shelves. known: {track, album, artist, playlist}, each
// (id, library) => the catalog's item or null, and online(library), whether it has an online catalog. usable(library) is
// false for one that is turned off.
function shelves(answer, known, usable) {
    const list = Array.isArray(answer?.shelves) ? answer.shelves : [];
    return list.map(s => ({
                "id": text(s?.id),
                "seed": text(s?.seed?.name),
                "items": (Array.isArray(s?.items) ? s.items : []).filter(i => stands(i, known, usable)).map(i => ({
                            "type": i.kind,
                            "item": itemOf(i, known, s.id)
                        }))
            })).filter(s => s.id !== "" && s.items.length > 0);
}

function shelfOf(list, id) {
    return list.find(s => s.id === id) ?? null;
}

// a name as the daemon tells artists apart (foldName in core/internal/recommend)
function nameKey(name) {
    return Catalog.fold(String(name).replace(/\u00b4/g, "'")).replace(/[\u00ad\u200b-\u200f\u2060\ufeff'`\u2018\u2019\u201b\u02bc\u2032]/g, "").replace(/[\u2010-\u2015\u2212]/g, "-").replace(/([a-z\u00df-\u024f])\./g, "$1").replace(/\s+/g, " ").trim();
}

// {key: true} of the hidden artists for hides(); one artist has another id in each library, so names count too
function hiddenIndex(list) {
    const out = {};
    for (const a of list) {
        if (text(a.artistId) !== "")
            out["id\n" + a.library + "\n" + a.artistId] = true;
        if (text(a.artist) !== "")
            out["name\n" + nameKey(a.artist)] = true;
    }
    return out;
}

function hides(index, artist) {
    return artist !== null && (index["id\n" + artist.library + "\n" + artist.artistId] === true || artist.artist !== "" && index["name\n" + nameKey(artist.artist)] === true);
}
