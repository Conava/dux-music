.pragma library
.import "Recommend.js" as Recommend
.import "Suggestions.js" as Suggestions

// The blocked songs ([{library, id}]) and artists ([{library, artistId, artist}]) as suggestions from a service are
// cut by them.

function key(library, id) {
    return library + "\n" + id;
}

function index(songs, artists) {
    const keys = {};
    for (const s of songs ?? [])
        keys[key(s.library, s.id)] = true;
    return {
        "songs": keys,
        "artists": Recommend.hiddenIndex(artists ?? [])
    };
}

// track: a converted track
function hasSong(blocked, track, library) {
    return !!track && blocked.songs[key(track.library ?? library ?? "", track.id)] === true;
}

// whether an item is a blocked song or credits a blocked artist, in any place
function hides(blocked, kind, item) {
    if (kind === "track" && hasSong(blocked, item) || Recommend.hides(blocked.artists, Suggestions.artistOf(kind, item)))
        return true;
    return kind !== "artist" && (item?.artists ?? []).some(a => Recommend.hides(blocked.artists, Suggestions.artistOf("artist", {
                "library": item.library,
                "id": a.id,
                "name": a.name
            })));
}

// whether two lists of blocks show and hide the same, in the same order
function sameSongs(a, b) {
    const shown = list => JSON.stringify(list.map(s => [s.library, s.id, s.title, s.artist]));
    return shown(a) === shown(b);
}

function sameArtists(a, b) {
    const shown = list => JSON.stringify(list.map(x => JSON.stringify([x.library, x.artistId, x.artist])).sort());
    return shown(a) === shown(b);
}

// [{type, item}] or [{type, track|album|playlist|artist}] without what is blocked
function entries(blocked, list) {
    return list.filter(e => !hides(blocked, e.type, e.item ?? e[e.type]));
}

function shelves(blocked, list) {
    return list.map(s => Object.assign({}, s, {
            "items": entries(blocked, s.items)
        }));
}

// a radio keeps the song it was started from
function radio(blocked, tracks, seedId) {
    return tracks.filter(t => t.id === seedId || !hides(blocked, "track", t));
}

// How many songs of the old list go in one request, which the daemon limits in size.
var movePart = 500;

// Moves the songs an earlier version kept in the window's state file ([{library, id, name, artist}]) to the daemon.
// send(songs, done) asks it and reports done(true) once they are stored; only when all are does clear() drop the list.
function move(list, send, clear, done) {
    const songs = [];
    for (let i = 0; i < (list?.length ?? 0); i++) {
        const s = list[i];
        songs.push({
            "library": s.library,
            "id": s.id,
            "name": s.name,
            "artist": s.artist
        });
    }
    const next = from => send(songs.slice(from, from + movePart), ok => {
            if (ok && from + movePart < songs.length) {
                next(from + movePart);
                return;
            }
            if (ok)
                clear();
            done();
        });
    next(0);
}
