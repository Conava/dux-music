.pragma library

// The New from followed artists shelf: the followed artists' releases of this and last year, plus the service's
// new releases by any artist the libraries hold, minus what the user already has. The service's new releases lead in their own
// order, then this year's in random order, then last year's. One in five places then swaps with a random one, so the
// order leans that way without being fixed.

function rng(seed) {
    let a = seed >>> 0;
    return () => {
        a = (a + 0x6D2B79F5) >>> 0;
        let t = a;
        t = Math.imul(t ^ (t >>> 15), t | 1);
        t ^= t + Math.imul(t ^ (t >>> 7), t | 61);
        return ((t ^ (t >>> 14)) >>> 0) / 4294967296;
    };
}

// p: {followed, explore: [{type, item}] of albums, names: {foldedName: true} of every artist the libraries hold,
// fold(text), listened(album), year, seed, limit}
function compose(p) {
    const random = rng(p.seed);
    const shuffled = list => {
        const out = list.slice();
        for (let i = out.length - 1; i > 0; i--) {
            const j = Math.floor(random() * (i + 1));
            [out[i], out[j]] = [out[j], out[i]];
        }
        return out;
    };
    const taken = {};
    const fresh = e => {
        const a = e.item;
        const key = a.library + "\n" + a.id;
        if (taken[key] || p.listened(a))
            return false;
        taken[key] = true;
        return true;
    };
    const held = a => (a.artists ?? []).some(r => p.names[p.fold(r.name)] === true) || (a.artist ?? "") !== "" && p.names[p.fold(a.artist)] === true;
    const lead = p.explore.filter(e => held(e.item)).filter(fresh);
    const own = p.followed.filter(fresh);
    const ordered = lead.concat(shuffled(own.filter(e => e.item.year === p.year)), shuffled(own.filter(e => e.item.year !== p.year)));
    for (let i = 0; i < ordered.length; i++) {
        if (random() >= 0.2)
            continue;
        const j = Math.floor(random() * ordered.length);
        [ordered[i], ordered[j]] = [ordered[j], ordered[i]];
    }
    return ordered.slice(0, p.limit);
}

// The albums the user already has, by raw id and by title with artist: played, kept offline, or on a playlist.
// albums: [{library, id (raw), name, artist}]
function haveKeys(albums, fold) {
    const out = {};
    for (const a of albums) {
        if (a.id)
            out[a.library + "\n" + a.id] = true;
        if (a.name)
            out["name:" + fold(a.name) + "|" + fold(a.artist ?? "")] = true;
    }
    return out;
}

// the album of a track as haveKeys reads it; a converted track's album id carries its library
function albumOfTrack(t) {
    const prefix = t.library + ":";
    const id = t.albumId ?? "";
    return {
        "library": t.library,
        "id": id.startsWith(prefix) ? id.slice(prefix.length) : id,
        "name": t.album,
        "artist": t.albumArtist || t.artist
    };
}

function has(have, album, fold) {
    return have[album.library + "\n" + (album.rawId ?? album.id)] === true || have["name:" + fold(album.title ?? album.name ?? "") + "|" + fold(album.artist ?? "")] === true;
}

// the app's own releases, then the service's that aren't among them. own, service: [{type, item}] of albums
function join(own, service, fold, limit) {
    const have = haveKeys(own.map(e => ({
                    "library": e.item.library,
                    "id": e.item.rawId,
                    "name": e.item.title,
                    "artist": e.item.artist
                })), fold);
    return own.concat(service.filter(e => !has(have, e.item, fold))).slice(0, limit);
}
