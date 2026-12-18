// node quickshell/tests/hidden.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Hidden.js"), "utf8").replace(".pragma library", "");
const H = new Function(source + "; return { index, hides, shelves, search, searchPage };")();

const hidden = H.index([{ library: "yt", id: "t1", name: "Song", artist: "Artist" }]);
const track = (id, library = "yt") => ({ id, library, artistId: "UC1" });

assert.strictEqual(H.hides(hidden, track("t1")), true);
assert.strictEqual(H.hides(hidden, track("t2")), false, "another song by the same artist stays");
assert.strictEqual(H.hides(hidden, track("t1", "other")), false, "the same id in another library stays");

const shelf = { id: "s", items: [{ type: "track", track: track("t1") }, { type: "track", track: track("t2") }, { type: "album", album: { id: "t1", library: "yt" } }] };
assert.deepStrictEqual(H.shelves(hidden, [shelf])[0].items.map(e => e.type + ":" + (e.track ?? e.album).id), ["track:t2", "album:t1"], "only songs leave a shelf");

const found = H.search(hidden, [{ library: "yt", artists: [{ id: "UC1" }], albums: [], tracks: [track("t1"), track("t2")], playlists: [] }, { library: "x", error: "down" }]);
assert.deepStrictEqual([found[0].artists.length, found[0].tracks.map(t => t.id)], [1, ["t2"]], "search answers");
assert.strictEqual(found[1].error, "down", "a failed library stays as it is");

const page = H.searchPage(hidden, { type: "tracks", cursor: "c", items: [track("t1"), track("t2")] }, "yt");
assert.deepStrictEqual(page.items.map(t => t.id), ["t2"]);
assert.strictEqual(page.cursor, "c");
assert.strictEqual(H.searchPage(hidden, { type: "albums", items: [{ id: "t1" }] }, "yt").items.length, 1, "other kinds are untouched");
console.log("hidden: ok");
