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

// whether an item is a blocked song or by a blocked artist
function hides(blocked, kind, item) {
    return kind === "track" && hasSong(blocked, item) || Recommend.hides(blocked.artists, Suggestions.artistOf(kind, item));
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

// Moves the songs an earlier version kept in the window's state file ([{library, id, name, artist}]) to the daemon.
// send(songs, done) asks it and reports done(true) once they are stored; only then does clear() drop the list.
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
    send(songs, ok => {
        if (ok)
            clear();
        done();
    });
}
