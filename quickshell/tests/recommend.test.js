// node quickshell/tests/recommend.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Services", file), "utf8").replace(".pragma library", "");
const C = new Function(read("Catalog.js").replace(/^\.import.*$/mg, "") + "; return { track, album, artist, playlist, fold, liveShelves, shelfId };")();
const R = new Function("Catalog", read("Recommend.js").replace(/^\.import.*$/mg, "") + "; return { shelves, hiddenIndex, hides, shelfOf, nameKey };")(C);
const S = new Function(read("Suggestions.js") + "; return { itemEntry, artistOf };")();

const reason = { "code": "similar", "seedKind": "artist", "seedId": "UCs", "seedLibrary": "yt", "seedName": "Seed" };
const known = { "track": () => null, "album": id => id === "local:al1" ? { "library": "local", "id": "local:al1", "rawId": "al1", "title": "Mine", "favorite": true } : null, "artist": () => null, "playlist": () => null, "online": id => id === "yt" };

// the daemon's shelves become {type, item} like a service's, each item with why it is there
{
    const answer = { "day": "2026-12-26", "shelves": [
        { "id": "because", "seed": { "kind": "artist", "library": "yt", "id": "UCs", "name": "Seed" }, "items": [
            { "kind": "album", "library": "yt", "id": "MP", "title": "New", "artist": "A", "artistId": "UCa", "coverId": "c", "reason": reason, "policy": 3 },
            { "kind": "album", "library": "local", "id": "al1", "title": "Mine", "artist": "B", "artistId": "ar", "reason": { "code": "because" } },
            { "kind": "artist", "library": "yt", "id": "UCx", "title": "Someone", "reason": reason },
            { "kind": "track", "library": "yt", "id": "v1", "title": "Song", "artist": "A", "artistId": "UCa", "duration": 100, "reason": reason },
            { "kind": "album", "library": "local", "id": "gone", "title": "Not loaded", "artist": "B" },
            { "kind": "video", "library": "yt", "id": "z" },
            { "kind": "album", "library": "", "id": "q" },
            null
        ] },
        { "id": "weekly", "items": [] },
        { "id": 7, "items": "no" }
    ] };
    const shelves = R.shelves(answer, known, () => true);
    assert.deepStrictEqual(shelves.map(s => [s.id, s.items.length]), [["because", 5]], "an empty or damaged shelf isn't there");
    assert.strictEqual(shelves[0].seed, "Seed");
    const paged = { "shelves": [{ "id": "discover", "first": 20, "items": answer.shelves[0].items }] };
    assert.deepStrictEqual([R.shelves(paged, known, () => true)[0].first, shelves[0].first], [20, 0], "a shelf with a page says how much of it Home shows");
    const [album, mine, artist, track, gone] = shelves[0].items;
    assert.deepStrictEqual([gone.item.id, gone.item.live], ["local:gone", undefined], "only an online catalog's items open and play from there");
    assert.deepStrictEqual([album.type, album.item.id, album.item.rawId, album.item.title, album.item.artistId, album.item.coverId, album.item.live], ["album", "yt:MP", "MP", "New", "yt:UCa", "c", true]);
    assert.deepStrictEqual(album.item.suggestion, { "reason": "similar", "seedKind": "artist", "seedId": "UCs", "seedLibrary": "yt", "seedName": "Seed", "policy": 3 });
    assert.strictEqual(mine.item.favorite, true, "the catalog's own copy, with its marks");
    assert.strictEqual(mine.item.suggestion.reason, "because");
    assert.deepStrictEqual([artist.item.name, artist.item.id], ["Someone", "yt:UCx"]);
    assert.deepStrictEqual([track.item.id, track.item.library, track.item.duration], ["v1", "yt", 100]);
    assert.deepStrictEqual(R.shelves(answer, known, id => id !== "yt")[0].items.map(e => e.item.id), ["local:al1", "local:gone"], "a library turned off since suggests nothing");
    assert.deepStrictEqual(R.shelves(null, known, () => true), []);

    // what is counted names the reason, the seed and the policy
    const entry = S.itemEntry("because", "album", album.item);
    assert.deepStrictEqual([entry.reason, entry.seedKind, entry.seedId, entry.seedLibrary, entry.policy], ["similar", "artist", "UCs", "yt", 3]);
    assert.strictEqual("seedName" in entry, false, "names stay out of the counts");
    assert.strictEqual("reason" in S.itemEntry("discover", "album", { "library": "yt", "id": "yt:q", "rawId": "q" }), false);
}

// a reason that only repeats its shelf's title isn't shown, and Discover shows none, though they are still counted
{
    const item = code => ({ "kind": "album", "library": "yt", "id": code, "reason": { "code": code, "seedName": code === "similar" ? "Seed" : "" } });
    const repeats = { "because": "because", "keepListening": "continue", "discover": "fresh", "forgotten": "forgotten", "newReleases": "new", "timeOfDay": "time" };
    const codes = ["similar", "because", "new", "forgotten", "continue", "time", "fresh"];
    const shelves = R.shelves({ "shelves": Object.keys(repeats).concat("weekly").map(id => ({ "id": id, "items": codes.map(item) })) }, known, () => true);
    for (const shelf of shelves)
        assert.deepStrictEqual(shelf.items.filter(e => e.item.suggestion.quiet).map(e => e.item.suggestion.reason), shelf.id === "discover" ? codes : repeats[shelf.id] ? [repeats[shelf.id]] : [], shelf.id);
    assert.strictEqual(S.itemEntry("discover", "album", shelves.find(s => s.id === "discover").items.find(e => e.item.suggestion.reason === "fresh").item).reason, "fresh");
}

// a playlist of this device belongs to no library: it shows while it exists, and isn't an online one
{
    const answer = { "shelves": [{ "id": "keepListening", "items": [
        { "kind": "playlist", "library": "", "id": "p1", "title": "Road", "reason": { "code": "continue" }, "policy": 4 },
        { "kind": "playlist", "library": "", "id": "p2", "title": "Deleted" }
    ] }] };
    const local = { "library": "", "id": ":p1", "rawId": "p1", "name": "Road trip", "kind": "local" };
    const [shelf] = R.shelves(answer, Object.assign({}, known, { "playlist": id => id === ":p1" ? local : null }), () => false);
    assert.deepStrictEqual(shelf.items.map(e => [e.type, e.item.id, e.item.name, e.item.suggestion.policy]), [["playlist", ":p1", "Road trip", 4]]);
}

// whose suggestions a menu entry is about: the first artist, the artist itself, nobody for a playlist
{
    const track = { "library": "yt", "id": "v", "artist": "A, B", "artistId": "yt:UCa", "artists": [{ "id": "yt:UCa", "name": "A" }, { "id": "yt:UCb", "name": "B" }] };
    assert.deepStrictEqual(S.artistOf("track", track), { "library": "yt", "artistId": "UCa", "artist": "A", "several": true });
    assert.deepStrictEqual(S.artistOf("artist", { "library": "yt", "id": "yt:UCx", "rawId": "UCx", "name": "N" }), { "library": "yt", "artistId": "UCx", "artist": "N" });
    for (const [kind, item] of [["playlist", { "library": "yt", "id": "yt:PL", "name": "P" }], ["album", { "library": "yt", "id": "yt:x", "artist": "" }], ["album", null]])
        assert.strictEqual(S.artistOf(kind, item), null, kind);
}

// a hidden artist is hidden in every library, by id or else by name
{
    const index = R.hiddenIndex([{ "library": "yt", "artistId": "UCa", "artist": "Beyoncé" }, { "library": "yt", "artistId": "UCq", "artist": "" }]);
    const of = (library, artistId, artist) => R.hides(index, { "library": library, "artistId": artistId, "artist": artist });
    assert.deepStrictEqual([of("yt", "UCa", "x"), of("local", "7", "beyonce"), of("yt", "UCb", "Other"), of("yt", "UCz", ""), of("local", "UCq", "Q")], [true, true, false, false, false]);
    assert.strictEqual(R.hides(index, null), false);
    const spelled = R.hiddenIndex([{ "library": "yt", "artistId": "", "artist": "D-Block & Dr. K'o" }]);
    assert.strictEqual(R.hides(spelled, { "library": "local", "artistId": "1", "artist": "D\u2010Block &  Dr K\u2019o" }), true, "as the daemon matches names");
}

// the daemon's table of names and their keys
for (const row of require("../../core/internal/source/testdata/names.json"))
    assert.strictEqual(R.nameKey(row.name), row.key, JSON.stringify(row.name));

console.log("recommend.test.js: ok");
