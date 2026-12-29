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
    "forgotten": "forgotten",
    "newReleases": "new",
    "timeOfDay": "time"
};

// quiet: the reason isn't shown, because it only repeats the shelf's title or the shelf is Discover, which shows none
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
    if (shelf === "discover" || out.reason === said[shelf])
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

// [{id, seed, first, items: [{type, item}]}] of recs.home, without empty shelves. known: {track, album, artist, playlist}, each
// (id, library) => the catalog's item or null, and online(library), whether it has an online catalog. usable(library) is
// false for one that is turned off.
function shelves(answer, known, usable) {
    const list = Array.isArray(answer?.shelves) ? answer.shelves : [];
    return list.map(s => ({
                "id": text(s?.id),
                "seed": text(s?.seed?.name),
                // how many Home shows of a shelf that has a page of its own, 0 for one without
                "first": Number.isInteger(s?.first) ? s.first : 0,
                "items": (Array.isArray(s?.items) ? s.items : []).filter(i => stands(i, known, usable)).map(i => ({
                            "type": i.kind,
                            "item": itemOf(i, known, s.id)
                        }))
            })).filter(s => s.id !== "" && s.items.length > 0);
}

function shelfOf(list, id) {
    return list.find(s => s.id === id) ?? null;
}

// NameKey of core/internal/source, whose testdata/names.json holds both to it. Qt's JS engine has no \p{…}, so the
// format characters (Cf) and dashes (Pd) are listed.
const unseen = /[\u00ad\u0600-\u0605\u061c\u06dd\u070f\u0890\u0891\u08e2\u180e\u200b-\u200f\u202a-\u202e\u2060-\u2064\u2066-\u206f\ufe00-\ufe0f\ufeff\ufff9-\ufffb'`\u2018\u2019\u201b\u02bc\u2032]|\ud804[\udcbd\udccd]|\ud80d[\udc30-\udc3f]|\ud82f[\udca0-\udca3]|\ud834[\udd73-\udd7a]|\udb40[\udc01\udc20-\udc7f]/g;
const dashes = /[\u058a\u05be\u1400\u1806\u2010-\u2015\u2212\u2e17\u2e1a\u2e3a\u2e3b\u2e40\u2e5d\u301c\u3030\u30a0\ufe31\ufe32\ufe58\ufe63\uff0d]|\ud803\udead/g;
const titles = ["dr", "mr", "mrs", "ms", "st", "jr", "sr"];

function undotted(word) {
    const stem = word.slice(0, -1);
    if (!word.endsWith(".") || stem.endsWith("."))
        return word;
    // one letter, told from a sign by having a capital ("SS" isn't one)
    const capital = stem.toUpperCase();
    return stem.includes(".") || stem.length === 1 && capital !== stem && capital.length === 1 || titles.indexOf(stem) >= 0 ? stem : word;
}

function nameKey(name) {
    const text = String(name).replace(/\u00b4/g, "'").normalize("NFKD");
    // Go's white space; \s would take U+FEFF with it
    const words = s => s.split(/[\t-\r \u0085\u00a0\u1680\u2000-\u200a\u2028\u2029\u202f\u205f\u3000]+/).filter(w => w !== "");
    // an accent of a Latin letter goes; on others it makes another letter
    const bare = text.replace(unseen, "").replace(dashes, "-").replace(/([\u0000-\u02ff])[\u0300-\u036f]+/g, "$1").replace(/^[\u0300-\u036f]+/, "");
    const kept = words(bare.toLowerCase().replace(/ς/g, "σ"));
    return kept.length > 0 ? kept.map(undotted).join(" ") : words(text.toLowerCase()).join(" ");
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
