// node quickshell/tests/blocked.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = name => fs.readFileSync(path.join(__dirname, "../Services", name), "utf8").replace(".pragma library", "").replace(/^\.import.*$/mg, "");
const R = new Function("Catalog", read("Recommend.js") + "; return { hiddenIndex, hides };")({});
const S = new Function(read("Suggestions.js") + "; return { artistOf };")();
const B = new Function("Recommend", "Suggestions", read("Blocked.js") + "; return { index, hasSong, hides, shelves, radio, move };")(R, S);

const blocked = B.index([{ library: "yt", id: "t1" }], [{ library: "yt", artistId: "UC9", artist: "Nine" }]);
const track = (id, library = "yt", artist = "One") => ({ id, library, artist, artistId: "", artists: [] });

assert.strictEqual(B.hasSong(blocked, track("t1")), true);
assert.strictEqual(B.hasSong(blocked, track("t2")), false, "another song by the same artist stays");
assert.strictEqual(B.hasSong(blocked, track("t1", "other")), false, "the same id in another library stays");

const shelf = { id: "s", items: [{ type: "track", track: track("t1") }, { type: "track", track: track("t2") }, { type: "album", album: { id: "t1", library: "yt" } },
        { type: "track", track: track("t3", "local", "Nine") }, { type: "artist", artist: { id: "yt:UC9", library: "yt", name: "Nine" } }] };
assert.deepStrictEqual(B.shelves(blocked, [shelf])[0].items.map(e => e.type + ":" + (e.track ?? e.album).id), ["track:t2", "album:t1"], "a blocked song and a blocked artist leave a suggestion shelf");

assert.deepStrictEqual(B.radio(blocked, [track("t1"), track("t4", "yt", "Nine"), track("t2")], "t1").map(t => t.id), ["t1", "t2"], "a radio keeps its seed");

// the old hidden list is dropped only once the daemon has it
const old = [{ library: "yt", id: "t1", name: "Song", artist: "A" }];
for (const [stored, want] of [[true, []], [false, old]]) {
    let kept = old, sent = null, over = false;
    B.move(old, (songs, done) => {
        sent = songs;
        done(stored);
    }, () => kept = [], () => over = true);
    assert.deepStrictEqual([sent, kept, over], [old, want, true], "stored: " + stored);
}
console.log("blocked: ok");
