// node quickshell/tests/blocked.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = name => fs.readFileSync(path.join(__dirname, "../Services", name), "utf8").replace(".pragma library", "").replace(/^\.import.*$/mg, "");
const R = new Function("Catalog", read("Recommend.js") + "; return { hiddenIndex, hides };")({});
const S = new Function(read("Suggestions.js") + "; return { artistOf };")();
const B = new Function("Recommend", "Suggestions", read("Blocked.js") + "; return { index, hasSong, hides, shelves, move, sameSongs, sameArtists, movePart };")(R, S);

const blocked = B.index([
    {
        library: "yt",
        id: "t1"
    }
], [
    {
        library: "yt",
        artistId: "UC9",
        artist: "Nine"
    }
]);
// qmlformat off
const track = (id, library = "yt", artist = "One") => ({ id, library, artist, artistId: "", artists: [] });
// qmlformat on

assert.strictEqual(B.hasSong(blocked, track("t1")), true);
assert.strictEqual(B.hasSong(blocked, track("t2")), false, "another song by the same artist stays");
assert.strictEqual(B.hasSong(blocked, track("t1", "other")), false, "the same id in another library stays");

const shelf = {
    id: "s",
    items: [
        {
            type: "track",
            track: track("t1")
        },
        {
            type: "track",
            track: track("t2")
        },
        {
            type: "album",
            album: {
                id: "t1",
                library: "yt"
            }
        },
        {
            type: "track",
            track: track("t3", "local", "Nine")
        },
        {
            type: "artist",
            artist: {
                id: "yt:UC9",
                library: "yt",
                name: "Nine"
            }
        }
    ]
};
assert.deepStrictEqual(B.shelves(blocked, [shelf])[0].items.map(e => e.type + ":" + (e.track ?? e.album).id), ["track:t2", "album:t1"], "a blocked song and a blocked artist leave a suggestion shelf");

const featured = Object.assign(track("t5", "yt", "One"), {
    artists: [
        {
            id: "UC1",
            name: "One"
        },
        {
            id: "yt:UC9",
            name: "Nine"
        }
    ]
});
assert.strictEqual(B.hides(blocked, "track", featured), true, "a blocked artist counts in any place of the credits");
assert.strictEqual(B.hides(blocked, "album", featured), true);
assert.strictEqual(B.hides(blocked, "track", Object.assign({}, featured, {
    artists: [
        {
            id: "UC1",
            name: "One"
        },
        {
            id: "UC2",
            name: "Two"
        }
    ]
})), false);

const songs = [
    {
        library: "yt",
        id: "t1",
        title: "Song",
        artist: "A"
    },
    {
        library: "yt",
        id: "t2",
        title: "B",
        artist: "A"
    }
];
assert.strictEqual(B.sameSongs(songs, songs.map(s => Object.assign({
        at: 5
    }, s))), true, "when it was stored changes nothing shown");
assert.strictEqual(B.sameSongs(songs, songs.slice(1)), false);
const artists = [
    {
        library: "yt",
        artistId: "1",
        artist: "A"
    },
    {
        library: "yt",
        artistId: "2",
        artist: "B"
    }
];
assert.strictEqual(B.sameArtists(artists, artists.slice().reverse()), true);
assert.strictEqual(B.sameArtists(artists, artists.slice(1)), false);

// a long list goes in parts and is dropped only once all of them are stored
const long = Array.from({
    length: 2 * B.movePart + 1
}, (_, i) => ({
            library: "yt",
            id: "t" + i
        }));
for (const fail of [0, 2, 3]) {
    let cleared = false, moved = 0, parts = 0, over = 0;
    B.move(long, (songs, done) => {
        const ok = ++parts !== fail;
        moved += ok ? songs.length : 0;
        done(ok);
    }, () => cleared = true, () => over++);
    assert.deepStrictEqual([cleared, moved === long.length, over], [fail === 0, fail === 0, 1], "failing part " + fail);
}

// the old hidden list is dropped only once the daemon has it
const old = [
    {
        library: "yt",
        id: "t1",
        name: "Song",
        artist: "A"
    }
];
for (const [stored, want] of [[true, []], [false, old]]) {
    let kept = old, sent = null, over = false;
    B.move(old, (songs, done) => {
        sent = songs;
        done(stored);
    }, () => kept = [], () => over = true);
    assert.deepStrictEqual([sent, kept, over], [old, want, true], "stored: " + stored);
}
console.log("blocked: ok");
