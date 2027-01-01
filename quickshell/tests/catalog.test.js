// node quickshell/tests/catalog.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Catalog.js"), "utf8").replace(".pragma library", "");
const C = new Function(source + "; return { library, otherServer, trackPositions, notHeld, sortBy, sortSteps, sortsAnew, queueSort, runSorts, numberedRows, resort, patchRows, patchArtists, mergeItems, itemsMax, libraryFacts, artist, suffixDurations, diff, applyDiff, singleMove, moveOrder, navEntries, forceNav, pageTargets, setPinned, track, album, filterText, browsable, sortSignature, shape, groupLabel, byPlace, contextOf, originOf, queuedFrom, shelfId, ownHistoryFeed, fold, naturalCompare, searchScore, notIn, orderSearchGroups, mergeRanked, genreKeys, genreList, lruGet, lruPut, lruTouch, endsRemember, endsFind, holdsWhole, playlist, nearestWithId, viewStart, liveTrack, liveAlbum, liveArtist, livePlaylist, liveShelves, feedShelves, rememberFeeds, rememberedFeeds, offeredFeeds, pruneFeeds, feedKinds, feedRef, findFeed, upgradeFeeds, feedHeading, feedPending, anyPending, asksAgain, sameItems, sectionFeed, sectionSource, heldFeeds, homeSections, sectionsEmpty, homeFeeds, shownFeedShelf, sectionLook, newestFirst, heartedHere, onlyFromService, liveExplore, liveSearch, liveSearchPage, markIds, patchMarked, unmarkFavorites, unfavoriteResults, coverKind, coverSheets, releaseSections, subscribedArtists, withFollowed, albumSample, curatedSections, pageFeeds, libraryTiles, exploreEntries, coverParams, listDated, libraryDated, putIn, marked, playlistRows };")();

// the Discord preview asks with the album's id inside its library, as the card does
assert.strictEqual(C.coverParams(C.track({ "library": "a", "id": "1", "albumId": "al:1" }), true).albumId, "al:1");
assert.strictEqual(C.coverParams({}, false).albumId, "");

// how a server is reached, for the library page
{
    const plain = C.library({ "id": "a", "config": { "url": "https://home" } });
    assert.deepStrictEqual([plain.secondUrl, plain.clientCert, plain.headers, plain.trust, plain.certificate, plain.usesConnection], ["", "", [], [], null, false]);
    const cert = { "address": "home:443", "fingerprint": "ab", "changed": true };
    const set = C.library({
        "id": "a",
        "config": { "url": "https://home", "secondUrl": "https://away", "clientCert": "/c.p12", "headers": ["X-Key"], "trust": { "home:443": "cd" } },
        "certificate": cert
    });
    assert.deepStrictEqual([set.secondUrl, set.clientCert, set.headers, set.trust, set.certificate, set.usesConnection],
        ["https://away", "/c.p12", ["X-Key"], [{ "address": "home:443", "fingerprint": "cd" }], cert, true]);
}

// an edit to another server asks for that server's headers and certificate
for (const [typed, other] of [
    ["https://home", false],
    ["https://HOME:443/music", false],
    ["https://home:8443", true],
    ["https://other", true],
    ["http://home", true],
    ["https://me@home/", false]
])
    assert.strictEqual(C.otherServer("https://home", typed), other, typed);
assert.strictEqual(C.otherServer("http://home", "https://home"), false);

function apply(list, edit) {
    const out = list.slice();
    if (!edit)
        return out;
    if (edit.move) {
        const [from, to] = edit.move;
        out.splice(to, 0, out.splice(from, 1)[0]);
        return out;
    }
    out.splice(edit.at, edit.remove, ...edit.insert);
    return out;
}

// diff: every edit reproduces the target; single moves come out as moves
const cases = [
    [["a", "b", "c"], ["a", "b", "c"], null],
    [["a", "b", "c", "d"], ["a", "c", "d", "b"], "move"],
    [["a", "b", "c", "d"], ["d", "a", "b", "c"], "move"],
    [["a", "b", "c"], ["a", "c"], "replace"],
    [["a", "c"], ["a", "b", "c"], "replace"],
    [["a", "b", "c"], ["c", "b", "a"], "replace"],
    [[], ["a", "b"], "replace"],
    [["a", "b"], [], "replace"],
    [["a", "b"], ["b", "a"], "move"]
];
for (const [from, to, kind] of cases) {
    const edit = C.diff(from, to);
    assert.deepStrictEqual(apply(from, edit), to, JSON.stringify([from, to]));
    assert.strictEqual(edit === null ? null : edit.move ? "move" : "replace", kind, JSON.stringify([from, to]));
}

// applyDiff: the same edit done to a list model, so a view on it keeps its place
for (const [from, to] of cases) {
    const list = from.map(qid => ({ "qid": qid }));
    const model = {
        move: (at, onto, n) => list.splice(onto, 0, ...list.splice(at, n)),
        remove: (at, n) => list.splice(at, n),
        insert: (at, entries) => list.splice(at, 0, ...entries)
    };
    C.applyDiff(model, C.diff(from, to));
    assert.deepStrictEqual(list.map(e => e.qid), to, JSON.stringify([from, to]));
}


// sortBy: numbers numerically, strings naturally, ties by label (naturally, and not flipped by descending)
const items = [{
        "n": 10,
        "s": "b"
    }, {
        "n": 9,
        "s": "a"
    }, {
        "n": 10,
        "s": "a"
    }];
assert.deepStrictEqual(C.sortBy(items, i => i.n, i => i.s, false).map(i => i.n + i.s), ["9a", "10a", "10b"]);
assert.deepStrictEqual(C.sortBy(items, i => i.s, i => String(i.n), true).map(i => i.n + i.s), ["10b", "9a", "10a"]);

assert.deepStrictEqual(C.suffixDurations([{
        "d": 1
    }, {
        "d": 2
    }, {}], i => i.d), [3, 2, 0, 0]);
assert.deepStrictEqual(C.singleMove([0, 2, 3, 1]), {
    "from": 1,
    "to": 3
});
// moveOrder: the order a move of one entry sends, as old indexes; singleMove reads the same move back
for (const [count, from, to] of [[5, 0, 4], [5, 4, 0], [5, 1, 2], [5, 3, 1], [2, 0, 1], [2, 1, 0]]) {
    const order = C.moveOrder(count, from, to);
    assert.deepStrictEqual(order.slice().sort((a, b) => a - b), [0, 1, 2, 3, 4].slice(0, count));
    assert.strictEqual(order[to], from);
    const back = C.singleMove(order);
    const items = ["a", "b", "c", "d", "e"].slice(0, count);
    const moved = items.slice();
    moved.splice(back.to, 0, moved.splice(back.from, 1)[0]);
    assert.deepStrictEqual(order.map(i => items[i]), moved);
}
assert.strictEqual(C.moveOrder(5, 2, 2), null);
assert.strictEqual(C.moveOrder(5, -1, 2), null);
assert.strictEqual(C.moveOrder(5, 2, 5), null);
// navigation: every page gets a place; unpin and pin again keeps the entry's place
const nav = C.navEntries([], ["home", "albums", "genres"], ["home", "albums"]);
assert.deepStrictEqual(nav.map(e => e.target + (e.hidden ? "-" : "")), ["home", "albums", "genres-"]);
let pinned = C.setPinned(C.setPinned(nav, "playlist", "p1", true), "page", "genres", true);
pinned = C.setPinned(pinned, "page", "home", false);
assert.strictEqual(pinned[0].hidden, true);
pinned = C.setPinned(pinned, "page", "home", true);
assert.deepStrictEqual(pinned.map(e => e.target + (e.hidden ? "-" : "")), ["home", "albums", "genres", "p1"]);
assert.deepStrictEqual(C.navEntries([{"kind": "page", "target": "albums"}], ["home", "albums"], ["home"]).map(e => e.target + (e.hidden ? "-" : "")), ["albums", "home-"]);
// a new navigation opens with the libraries it is given, after the pages; a stored list never gains them
assert.deepStrictEqual(C.navEntries([], ["home", "explore"], ["home"], ["yt"]).map(e => e.kind + ":" + e.target + (e.hidden ? "-" : "")), ["page:home", "library:yt", "page:explore-"]);
assert.deepStrictEqual(C.navEntries([{"kind": "page", "target": "home"}], ["home"], ["home"], ["yt"]).map(e => e.kind + ":" + e.target), ["page:home"]);
// a stored list from before the Search page gets it appended, hidden
const upgraded = C.navEntries([{"kind": "page", "target": "home"}], C.pageTargets, ["home"]);
assert.deepStrictEqual(upgraded.filter(e => e.target === "search").map(e => e.hidden), [true]);
// a stored list without the Library entry gets it hidden
assert.deepStrictEqual(upgraded.filter(e => e.target === "collection").map(e => e.hidden), [true]);
// pages without an entry of their own don't join a stored list
assert.deepStrictEqual(upgraded.filter(e => ["libraries", "history", "stats", "genres"].indexOf(e.target) >= 0), []);
// Search shows when the window says so, whatever is stored, and Settings closes the list; the stored list is untouched
const stored = C.navEntries([{"kind": "page", "target": "home"}, {"kind": "page", "target": "search", "hidden": true}], ["home", "search"], ["home"]);
const shownOf = list => list.filter(e => !e.hidden).map(e => e.kind + ":" + e.target);
for (const hidden of [true, false]) {
    const list = [stored[0], Object.assign({}, stored[1], {"hidden": hidden, "label": "Find"})];
    const before = JSON.stringify(list);
    assert.deepStrictEqual(shownOf(C.forceNav(list, false, false)), ["page:home"]);
    assert.deepStrictEqual(shownOf(C.forceNav(list, true, false)), ["page:home", "page:search"]);
    assert.deepStrictEqual(shownOf(C.forceNav(list, false, true)), ["page:home", "settings:"]);
    assert.deepStrictEqual(shownOf(C.forceNav(list, true, true)), ["page:home", "page:search", "settings:"]);
    assert.strictEqual(C.forceNav(list, true, true)[1].label, "Find");
    assert.strictEqual(JSON.stringify(list), before);
}
// Search stands last whatever place the stored list gives it, before the Settings entry
const searchFirst = [{"kind": "page", "target": "search"}, {"kind": "page", "target": "home"}, {"kind": "page", "target": "albums"}];
assert.deepStrictEqual(C.forceNav(searchFirst, true, true).map(e => e.target), ["home", "albums", "search", ""]);
assert.deepStrictEqual(C.forceNav(searchFirst, true, false).map(e => e.target), ["home", "albums", "search"]);
assert.strictEqual(searchFirst[0].target, "search");
// artists: the daemon's list with library-scoped ids, else the single artist; no page without an id
const artistsOf = t => C.track(Object.assign({"library": "l", "id": "t"}, t)).artists;
assert.deepStrictEqual(artistsOf({"artist": "A • B", "artistId": "a", "artists": [{"id": "a", "name": "A"}, {"id": "", "name": "B"}]}), [{"id": "l:a", "name": "A"}, {"id": "", "name": "B"}]);
assert.deepStrictEqual(artistsOf({"artist": "A", "artistId": "a"}), [{"id": "l:a", "name": "A"}]);
assert.deepStrictEqual(artistsOf({"artist": "A"}), [{"id": "", "name": "A"}]);
assert.deepStrictEqual(artistsOf({}), []);
// filterText: every word must match some name, in any case; an empty text keeps everything
const rows = [
    {"title": "Blue Monday", "artist": "New Order", "album": "Substance"},
    {"name": "Road trip"},
    {"title": "Ceremony", "artists": [{"id": "", "name": "Joy Division"}]}
];
const titles = (text) => C.filterText(rows, text).map(r => r.title ?? r.name);
assert.deepStrictEqual(titles(""), ["Blue Monday", "Road trip", "Ceremony"]);
assert.deepStrictEqual(titles("  "), ["Blue Monday", "Road trip", "Ceremony"]);
assert.deepStrictEqual(titles("blue order"), ["Blue Monday"]);
assert.deepStrictEqual(titles("SUBSTANCE"), ["Blue Monday"]);
assert.deepStrictEqual(titles("trip"), ["Road trip"]);
assert.deepStrictEqual(titles("joy"), ["Ceremony"]);
assert.deepStrictEqual(titles("blue joy"), []);
// trackPositions: every copy of a track, and the same id in another library is another track
assert.deepStrictEqual(C.trackPositions([
    { "library": "a", "id": "1" },
    { "library": "b", "id": "1" },
    { "library": "a", "id": "2" },
    { "library": "a", "id": "1" }
], [{ "library": "a", "id": "1" }]), [0, 3]);

// notHeld: what an add would bring new, in the order given; the same id in another library is another track
const held = [{ "library": "a", "id": "1" }, { "library": "a", "id": "2" }];
assert.deepStrictEqual(C.notHeld(held, [{ "library": "a", "id": "3" }, { "library": "a", "id": "2" }, { "library": "b", "id": "1" }]),
    [{ "library": "a", "id": "3" }, { "library": "b", "id": "1" }]);
assert.deepStrictEqual(C.notHeld(held, [{ "library": "a", "id": "1" }]), []);
assert.deepStrictEqual(C.notHeld([], held), held);

console.log("catalog.test.js: ok");

// browsable: a library loads when it can be listed, not when it first shows up
{
    const caps = ["browse"];
    assert.strictEqual(C.browsable({ "enabled": true, "available": true, "capabilities": [] }), false, "a build still running has no capabilities yet");
    assert.strictEqual(C.browsable({ "enabled": true, "available": true, "capabilities": caps }), true);
    assert.strictEqual(C.browsable({ "enabled": true, "available": false, "capabilities": caps }), false, "unreachable without a sync");
    assert.strictEqual(C.browsable({ "enabled": true, "available": false, "synced": true, "capabilities": caps }), true, "unreachable with a sync");
    assert.strictEqual(C.browsable({ "enabled": false, "available": true, "synced": true, "capabilities": caps }), false);
}

// a kept order: a library rename changes a sort that can show its name only
{
    const opts = { filters: {}, descending: false };
    const a = [{ id: "l1", name: "Old" }];
    const b = [{ id: "l1", name: "New" }];
    assert.notStrictEqual(C.sortSignature("tracks", opts, "library", a), C.sortSignature("tracks", opts, "library", b));
    assert.strictEqual(C.sortSignature("tracks", opts, "name", a), C.sortSignature("tracks", opts, "name", b));
}

// two lists under one sort keep their own orders: one kept order would show one list's rows as the other's while it sorts
{
    const opts = (more) => Object.assign({ sort: "title", descending: false }, more);
    const signature = o => C.sortSignature("tracks", o, "title", []);
    const lists = [opts({}), opts({ listId: "playlist:a" }), opts({ listId: "playlist:b" }), opts({ base: "mostPlayed" })];
    assert.strictEqual(new Set(lists.map(signature)).size, lists.length);
    assert.strictEqual(signature(opts({ listId: "playlist:a" })), signature(opts({ listId: "playlist:a" })));
}

// shape: random order holds for a seed, the limit cuts after the order, groups run A to Z and the unnamed last
{
    const tracks = [["Bee", 2001], ["Ant", 1999], ["Cat", 0], ["Ape", 1999], ["dog", 2001]].map(([artist, year], i) => ({ "library": "l", "id": String(i), "title": "t" + i, "artist": artist, "year": year }));
    const ids = list => list.map(t => t.id).join("");
    assert.strictEqual(ids(C.shape(tracks, {}, 1, "")), "01234", "no options leave the order");
    assert.strictEqual(ids(C.shape(tracks, { "limit": 2 }, 1, "")), "01");
    const random = C.shape(tracks, { "sort": "random" }, 7, "");
    assert.strictEqual(ids(random), ids(C.shape(tracks, { "sort": "random" }, 7, "")), "same seed, same order");
    assert.strictEqual(ids(random.slice().sort((a, b) => a.id - b.id)), "01234");
    assert.ok([1, 2, 3, 4, 5, 6].some(s => ids(C.shape(tracks, { "sort": "random" }, s, "")) !== ids(random)), "another seed can differ");
    assert.strictEqual(ids(C.shape(tracks, { "limit": 3 }, 1, "artist")), "102", "limit first, then group A to Z");
    assert.strictEqual(ids(C.shape(tracks, {}, 1, "year")), "13042", "years ascending, no year last, ties keep the order");
    assert.strictEqual(C.groupLabel("initial", { "title": "dog" }), "D");
    assert.strictEqual(C.groupLabel("initial", { "name": "9 Lives" }), "#");
    assert.strictEqual(C.groupLabel("year", { "year": 0 }), "");
}

// the page filter finds Björk with bjork and BJÖRK
{
    const list = [{ "name": "Björk" }, { "name": "Bjarne" }, { "title": "Jóga", "artists": [{ "id": "", "name": "Björk" }] }];
    const found = text => C.filterText(list, text).map(i => i.title ?? i.name);
    assert.deepStrictEqual(found("bjork"), ["Björk", "Jóga"]);
    assert.deepStrictEqual(found("BJÖRK"), ["Björk", "Jóga"]);
    assert.deepStrictEqual(found("joga bjork"), ["Jóga"]);
}

// albums sort Hit 1, Hit 2, Hit 10 and rock next to Rock
{
    const names = ["Hit 10", "rock", "Hit 2", "Soundtrack", "Hit 1", "Rock", "Ärger"];
    const sorted = C.sortBy(names.map(n => ({ "title": n })), i => i.title, i => i.title, false).map(i => i.title);
    assert.deepStrictEqual(sorted, ["Ärger", "Hit 1", "Hit 2", "Hit 10", "Rock", "rock", "Soundtrack"]);
}

// naturalCompare: the hard edges
{
    const cmp = (a, b) => Math.sign(C.naturalCompare(a, b));
    assert.strictEqual(cmp("", ""), 0);
    assert.strictEqual(cmp("", "a"), -1, "empty first");
    assert.strictEqual(cmp("9", "10"), -1, "digits only, as numbers");
    assert.strictEqual(cmp("2", "02"), 1, "leading zeros: equal numbers, then the plain strings");
    assert.strictEqual(cmp("02", "3"), -1);
    assert.strictEqual(cmp("Vol. 99999999999999999999", "Vol. 100000000000000000000"), -1, "runs too long for a number");
    assert.strictEqual(cmp("Track 1b", "Track 1a"), 1);
    assert.strictEqual(cmp("Abc", "abc"), -1, "case only breaks a tie");
}

// fold: accents and case go, the rest stays
{
    assert.strictEqual(C.fold("  Björk  "), "bjork");
    assert.strictEqual(C.fold("CRÈME Brûlée"), "creme brulee");
    assert.strictEqual(C.fold(""), "");
    assert.strictEqual(C.fold(undefined), "");
    assert.strictEqual(C.fold("Straße"), "straße", "lower-casing, not case folding, like the daemon");
}

// a title match from the second library ranks above an album-name match from the first
{
    const libs = ["first", "second"];
    const at = lib => libs.indexOf(lib);
    const t = (library, id, title, album, artist) => C.track({ "library": library, "id": id, "title": title, "album": album, "artist": artist });
    let merged = C.mergeRanked([], [t("first", "1", "Intro", "Summer Hits", "X"), t("first", "2", "Morning", "Summer", "Y")], "tracks", "summer", at);
    merged = C.mergeRanked(merged, [t("second", "3", "Summer", "Other", "Z"), t("second", "4", "Endless Summer", "Other", "Z")], "tracks", "summer", at);
    assert.deepStrictEqual(merged.map(i => i.id), ["3", "4", "2", "1"]);
    // equal ranks keep the library order, then each library's own order
    const a = (library, id, name) => C.album({ "library": library, "id": id, "name": name, "artist": "A" });
    const albums = C.mergeRanked(C.mergeRanked([], [a("second", "s1", "Summer B"), a("second", "s2", "Summer A")], "albums", "summer", at), [a("first", "f1", "Summer C")], "albums", "summer", at);
    assert.deepStrictEqual(albums.map(i => i.rawId), ["f1", "s1", "s2"]);
}

// searchScore: the daemon's tiers
{
    const tr = (title, artist, album, year) => C.track({ "library": "l", "id": "t", "title": title, "artist": artist, "album": album, "year": year });
    const score = (item, q, kind) => C.searchScore(item, kind ?? "tracks", q);
    assert.strictEqual(score(tr("Summer", "", ""), "summer"), 8, "exact title");
    assert.strictEqual(score(tr("Summertime", "", ""), "summer"), 7, "title prefix");
    assert.strictEqual(score(tr("Endless-Summer", "", ""), "summer"), 6, "title word start");
    assert.strictEqual(score(tr("Midsummer", "", ""), "summer"), 5, "title substring");
    assert.strictEqual(score(tr("Intro", "", "Summer"), "summer"), 4, "exact album");
    assert.strictEqual(score(tr("Intro", "Summer Band", ""), "summer"), 3, "artist prefix");
    assert.strictEqual(score(tr("Lose Yourself Tonight", "Daft Robots feat. X", ""), "daft lose"), 0, "words found apart");
    assert.strictEqual(score(tr("Lose", "", ""), "daft lose"), -1, "a word missing");
    assert.strictEqual(score(tr("Hit", "", "", 2003), "2003"), 4, "the year as the whole query");
    assert.strictEqual(score(tr("Hit", "", "", 2003), "hit 2003"), 0, "the year as a word, found apart from the title");
    assert.strictEqual(score(C.album({ "library": "l", "id": "a", "name": "Homogenic", "artist": "Björk" }), "bjork", "albums"), 4);
    assert.strictEqual(score({ "name": "Björk" }, "BJÖRK", "artists"), 8);
}

// Rock, rock and Rock; Pop make two genres, Rock and Pop, with Rock's spelling
{
    const albums = [["a1", "rock"], ["a2", "Rock"], ["a3", "Rock; Pop"], ["a4", ""]].map(([id, genre]) => C.album({ "library": "l", "id": id, "name": id, "genre": genre, "trackCount": 2 }));
    const genres = C.genreList(albums, [], () => true);
    assert.deepStrictEqual(genres.map(g => [g.id, g.name, g.albumCount, g.trackCount]).sort(), [["pop", "Pop", 1, 2], ["rock", "Rock", 3, 6]]);
    assert.deepStrictEqual(albums[2].genres, [{ "id": "rock", "name": "Rock" }, { "id": "pop", "name": "Pop" }]);
    assert.strictEqual(albums[2].genres[0].id, "rock");
    assert.deepStrictEqual(C.genreKeys(" Rock ;; róck; Pop ;"), ["rock", "pop"]);
    // a track off its album's genres counts for its own; one inside them doesn't count twice
    const tracks = [["t1", "a3", "Pop"], ["t2", "a1", "Jazz"]].map(([id, albumId, genre]) => C.track({ "library": "l", "id": id, "albumId": albumId, "genre": genre }));
    const withTracks = C.genreList(albums, tracks, () => true);
    assert.deepStrictEqual(withTracks.map(g => [g.id, g.albumCount, g.trackCount]).sort(), [["jazz", 0, 1], ["pop", 1, 2], ["rock", 3, 6]]);
    assert.deepStrictEqual(C.genreList(albums, tracks, lib => lib !== "l"), [], "disabled libraries count for nothing");
}

// a queue started from an ad hoc list keeps its name
assert.deepStrictEqual(C.contextOf({ "kind": "adhoc", "name": "Picked" }), { "type": "adhoc", "name": "Picked" });

// Back/Forward cache of live pages: the newest entries stay, a read renews an entry
{
    let cache = [];
    for (let i = 0; i < 25; i++)
        cache = C.lruPut(cache, "k" + i, i, 20);
    assert.strictEqual(cache.length, 20);
    assert.strictEqual(C.lruGet(cache, "k4"), undefined);
    assert.strictEqual(C.lruGet(cache, "k5"), 5);
    cache = C.lruTouch(cache, "k5");
    cache = C.lruPut(cache, "new", 1, 20);
    assert.strictEqual(C.lruGet(cache, "k5"), 5, "a read entry outlives older ones");
    assert.strictEqual(C.lruGet(cache, "k6"), undefined);
    assert.strictEqual(C.lruPut(cache, "new", 2, 20).filter(e => e.key === "new").length, 1, "one entry per key");
}

// live catalog replies become the UI's objects and say they are live
{
    const album = C.liveAlbum({ "id": "MPREb_1", "name": "A", "artist": "X", "tracks": [{ "id": "v1", "title": "T", "library": "yt" }] }, "yt");
    assert.strictEqual(album.id, "yt:MPREb_1");
    assert.strictEqual(album.live, true);
    assert.deepStrictEqual(album.tracks.map(t => [t.library, t.id, t.live]), [["yt", "v1", true]]);
    const artist = C.liveArtist({ "artist": { "id": "UC1", "name": "X" }, "topTracks": [{ "id": "v1" }], "sections": [{ "id": "albums", "title": "Albums", "albums": [{ "id": "MPREb_1", "name": "A" }], "more": true }], "related": [{ "id": "UC2", "name": "Y" }] }, "yt");
    assert.strictEqual(artist.artist.id, "yt:UC1");
    assert.deepStrictEqual(artist.sections.map(s => [s.id, s.more, s.albums[0].id]), [["albums", true, "yt:MPREb_1"]]);
    assert.deepStrictEqual([artist.topTracks[0].library, artist.related[0].id], ["yt", "yt:UC2"]);
    const list = C.livePlaylist({ "id": "PL1", "name": "P", "readOnly": true, "tracks": [{ "id": "v1" }, { "id": "v2" }] }, "yt");
    assert.deepStrictEqual([list.id, list.loaded, list.trackCount, list.items.length, list.readOnly, list.live], ["yt:PL1", true, 2, 2, true, true]);
    assert.deepStrictEqual([list.partial, C.livePlaylist({ "id": "PL1", "partial": true }, "yt").partial], [false, true], "a list the service cut short says so");
    const shelves = C.liveShelves([{ "id": "s", "title": "Mixed", "items": [{ "type": "album", "album": { "id": "a" } }, { "type": "track", "track": { "id": "t" } }, { "type": "mystery" }] }], "yt");
    assert.deepStrictEqual(shelves[0].items.map(i => i.type), ["album", "track"], "an unknown item type is skipped");
    assert.strictEqual(shelves[0].items[0].album.id, "yt:a");
    assert.strictEqual(shelves[0].library, "yt");
    assert.deepStrictEqual([shelves[0].cursor, C.liveShelves([{ "id": "d", "cursor": "next", "items": [] }], "yt")[0].cursor], ["", "next"], "a shelf that has more pages keeps its cursor");
    assert.deepStrictEqual([C.liveShelves([{ "id": "d", "unchecked": true, "items": [] }], "yt")[0].unchecked, shelves[0].unchecked], [true, false], "a shelf that left with unchecked tracks says so");
}

// a track's play count and an album's release type survive the live converters; absent ones read as 0 and ""
{
    assert.strictEqual(C.liveAlbum({ "id": "a", "releaseType": "Single" }, "yt").releaseType, "Single");
    assert.strictEqual(C.liveAlbum({ "id": "b" }, "yt").releaseType, "");
    assert.deepStrictEqual([C.liveTrack({ "id": "t", "plays": 1200000000 }, "yt").plays, C.liveTrack({ "id": "u" }, "yt").plays], [1200000000, 0]);
    const artist = C.liveArtist({ "artist": { "id": "UC1", "subscribers": 7240000 }, "related": [{ "id": "UC2" }] }, "yt");
    assert.deepStrictEqual([artist.artist.subscribers, artist.related[0].subscribers], [7240000, 0]);
    assert.strictEqual(C.liveSearch([{ "library": "yt", "artists": [{ "id": "UC3", "subscribers": 17400 }] }])[0].artists[0].subscribers, 17400);
}

// one page of a catalog search: items converted by the page's type, an unknown type gives no items
{
    const page = C.liveSearchPage({ "type": "artists", "cursor": "c2", "items": [{ "id": "UC1", "name": "X" }] }, "yt");
    assert.deepStrictEqual([page.type, page.cursor, page.items[0].id, page.items[0].live], ["artists", "c2", "yt:UC1", true]);
    assert.strictEqual(C.liveSearchPage({ "type": "playlists", "items": [{ "id": "PL1" }] }, "yt").items[0].id, "yt:PL1");
    assert.strictEqual(C.liveSearchPage({ "type": "tracks", "items": [{ "id": "v1" }] }, "yt").items[0].library, "yt");
    assert.deepStrictEqual(C.liveSearchPage({ "type": "mystery", "items": [{ "id": "x" }] }, "yt"), { "type": "mystery", "cursor": "", "items": [] });
}

// the Explore page is a navigation target, and a radio queue keeps its seed's name
assert.ok(C.pageTargets.indexOf("explore") >= 0);
assert.deepStrictEqual(C.contextOf({ "kind": "radio", "id": "v1", "name": "Song" }), { "type": "radio", "id": "v1", "name": "Song" });

// Explore colours and a failing library in a search
{
    const explore = C.liveExplore({ "moods": [{ "id": "m", "name": "Chill", "color": "#12ab34" }, { "id": "n", "name": "Bad", "color": "red; x" }, { "name": "no id" }], "genres": [], "charts": [], "newReleases": [] }, "yt");
    assert.deepStrictEqual(explore.moods.map(m => m.color), ["#12ab34", ""]);
    const found = C.liveSearch([{ "library": "a", "albums": [{ "id": "x" }] }, { "library": "b", "error": "down", "code": "serverUnreachable" }]);
    assert.deepStrictEqual([found[0].albums[0].id, found[1].code, found[1].albums], ["a:x", "serverUnreachable", undefined]);
}

// a marks event names one item ("id") or a sync's batch ("ids"); a batch patches every hit in one new list
{
    assert.deepStrictEqual(C.markIds({ "id": "a" }), ["a"]);
    assert.deepStrictEqual(C.markIds({ "ids": ["a", "b"] }), ["a", "b"]);
    assert.deepStrictEqual(C.markIds({ "library": "l", "reset": true }), []);
    const list = [{ "library": "l", "rawId": "a" }, { "library": "m", "rawId": "b" }, { "library": "l", "rawId": "b" }, { "library": "l", "rawId": "c" }];
    const next = C.patchMarked(list, "l", ["a", "b"], { "favorite": false });
    assert.deepStrictEqual(next.map(a => a.favorite), [false, undefined, false, undefined]);
    assert.strictEqual(next[1], list[1], "an item of another library stays as it was");
    assert.strictEqual(list[0].favorite, undefined, "the old list isn't changed");
    assert.strictEqual(C.patchMarked(list, "l", ["x"], { "favorite": true }), null, "no hit, no new list");
}

// Sync favorites off clears a library's hearts: its marks keep their ratings, and search lists that weren't there stay away
{
    const marks = { "l:a": { "favorite": true, "rating": 4 }, "album|l:b": { "favorite": true }, "artist|l:c": { "rating": 2 }, "m:a": { "favorite": true }, "lx:a": { "favorite": true } };
    const next = C.unmarkFavorites(marks, "l");
    assert.deepStrictEqual(next, { "l:a": { "favorite": false, "rating": 4 }, "album|l:b": { "favorite": false }, "artist|l:c": { "favorite": false, "rating": 2 }, "m:a": { "favorite": true }, "lx:a": { "favorite": true } });
    assert.strictEqual(marks["l:a"].favorite, true, "the old marks aren't changed");
    const results = { "albums": [{ "library": "l", "favorite": true }, { "library": "m", "favorite": true }], "tracks": [{ "library": "l", "favorite": true }, { "library": "m", "favorite": true }] };
    const fresh = C.unfavoriteResults(results, "l");
    assert.deepStrictEqual(fresh.albums.map(a => a.favorite), [false, true]);
    assert.deepStrictEqual(fresh.tracks.map(t => t.favorite), [false, true], "a liked track found by search loses its heart too");
    assert.ok(!("artists" in fresh), "no artists list where none was");
    const kept = C.unmarkFavorites({ "artist|l:c": { "favorite": true }, "album|l:b": { "favorite": true } }, "l", true);
    assert.deepStrictEqual(kept, { "artist|l:c": { "favorite": true }, "album|l:b": { "favorite": false } }, "follows stay marked");
    const follows = C.unfavoriteResults({ "artists": [{ "library": "l", "favorite": true }], "albums": [{ "library": "l", "favorite": true }] }, "l", true);
    assert.deepStrictEqual([follows.artists[0].favorite, follows.albums[0].favorite], [true, false]);
}

// subscribed artists: the hearted artists of an enabled library that can subscribe, with Sync favorites on or off
{
    const lib = (id, extra) => Object.assign({ "id": id, "enabled": true, "capabilities": ["favorites", "subscribe"] }, extra);
    const artists = [["yt", "a", true], ["yt", "b", false], ["off", "c", true], ["anon", "d", true], ["nosync", "e", true], ["srv", "f", true], ["yt2", "g", true]]
        .map(([library, id, favorite]) => ({ library, id, favorite }));
    const libraries = [lib("yt"), lib("yt2", { "syncFavorites": true }), lib("off", { "enabled": false }), lib("anon", { "capabilities": ["favorites"] }),
        lib("nosync", { "syncFavorites": false }), lib("srv", { "capabilities": ["favorites"] })];
    assert.deepStrictEqual(C.subscribedArtists(artists, libraries).map(a => a.id), ["a", "e", "g"]);
    assert.deepStrictEqual(C.subscribedArtists(artists, []).map(a => a.id), []);
}

// all artists of a following library: the listed ones, then the followed ones the list lacks
{
    const listed = [{ "library": "yt", "id": "a", "albumCount": 2 }, { "library": "yt", "id": "b", "albumCount": 1 }];
    const followed = [{ "library": "yt", "id": "b" }, { "library": "yt", "id": "c" }, { "library": "yt2", "id": "a" }];
    assert.deepStrictEqual(C.withFollowed(listed, followed).map(a => a.library + ":" + a.id), ["yt:a", "yt:b", "yt:c", "yt2:a"]);
    assert.strictEqual(C.withFollowed(listed, followed)[1].albumCount, 1, "the listed row wins over the followed one");
    assert.deepStrictEqual(C.withFollowed([], followed).length, 3);
}

// playlists grouped by place: each library once, in the libraries' order, names keeping their order inside
{
    const list = [["Rock", "server", "nav"], ["Mine", "local", ""], ["Liked", "server", "yt"], ["Old", "server", "gone"], ["Party", "server", "nav"]]
        .map(([name, kind, library]) => ({ name, kind, library }));
    const names = places => C.byPlace(list, places, ["yt", "nav"]).map(p => p.name);
    assert.deepStrictEqual(names(["local", "server"]), ["Mine", "Liked", "Rock", "Party", "Old"]);
    assert.deepStrictEqual(names(["server", "local"]), ["Liked", "Rock", "Party", "Old", "Mine"]);
    assert.deepStrictEqual(names(["local"]), ["Mine"]);
}

// a cover's sheets tell a track, a single and a collection apart; a known release type decides, and an album of
// unknown length is a full album
{
    const kinds = [
        ["track", {}, true, "track", 0],
        ["album", { "releaseType": "single" }, true, "single", 1],
        ["album", { "releaseType": "single", "trackCount": 9 }, true, "single", 1],
        ["album", { "releaseType": "album", "trackCount": 1 }, true, "album", 2],
        ["album", { "trackCount": 1 }, true, "single", 1],
        ["album", { "trackCount": 1 }, undefined, "single", 1],
        ["album", { "trackCount": 1 }, false, "album", 2],
        ["album", { "releaseType": "single", "trackCount": 1 }, false, "single", 1],
        ["album", { "releaseType": "album", "trackCount": 9 }, true, "album", 2],
        ["album", { "trackCount": 0 }, true, "album", 2],
        ["album", null, true, "album", 2],
        ["playlist", { "trackCount": 1 }, true, "playlist", 2],
        ["artist", {}, true, "artist", 0],
        ["genre", {}, true, "genre", 0]
    ];
    for (const [kind, item, counts, want, sheets] of kinds) {
        const got = C.coverKind(kind, item, counts);
        assert.strictEqual(got, want, kind + " " + JSON.stringify(item) + " " + counts);
        assert.strictEqual(C.coverSheets(got), sheets, want);
    }
}

// A list of albums too long for the queue keeps whole albums, drawn at random from all of them
{
    const list = [];
    for (let a = 0; a < 100; a++)
        for (let n = 1; n <= 10; n++)
            list.push({ id: "a" + a + "-" + n, albumId: "l:a" + a, trackNo: n });
    const reached = new Set();
    for (let round = 0; round < 30; round++) {
        const got = C.albumSample(list, 250);
        assert.strictEqual(got.length, 250, "fills the cap with whole albums");
        const byAlbum = {};
        for (const t of got)
            (byAlbum[t.albumId] = byAlbum[t.albumId] ?? []).push(t.trackNo);
        for (const nos of Object.values(byAlbum))
            assert.deepStrictEqual(nos, [1, 2, 3, 4, 5, 6, 7, 8, 9, 10], "an album is whole and in order");
        assert.deepStrictEqual(got.map(t => list.indexOf(t)), got.map(t => list.indexOf(t)).sort((x, y) => x - y), "list order");
        Object.keys(byAlbum).forEach(k => reached.add(k));
    }
    assert.ok(reached.size > 50, "the later albums are reached too: " + reached.size);
    assert.strictEqual(C.albumSample(list.slice(0, 20), 250).length, 20, "a short list stays whole");
}

// orderSearchGroups: [what, query, kind of the top result, {group id: names found}, the groups in order]
const own = (kind, name) => kind === "tracks" ? { "title": name, "artist": "" } : { "name": name, "artist": "" };
const by = artist => ({ "title": "Song", "name": "Song", "artist": artist });
for (const [what, query, top, found, want] of [
    ["an artist the library has", "toza", "artists", { "tracks": [by("TOZA, Lil Texas")], "tracks@yt": [by("TOZA")], "artists": [own("artists", "TOZA")], "artists@yt": [own("artists", "Lil Toza")] },
        ["tracks", "tracks@yt", "artists", "artists@yt"]],
    ["an artist only the service has", "toza", "artists", { "tracks": [own("tracks", "Antozan")], "tracks@yt": [by("TOZA")], "artists@yt": [own("artists", "TOZA")] },
        ["tracks@yt", "tracks", "artists@yt"]],
    ["a better fitting kind first", "night garden", "albums", { "tracks": [own("tracks", "A Night Garden Song")], "artists": [own("artists", "Night Garden")] },
        ["artists", "tracks"]],
    ["the service's playlists close the list", "roadtrip", "playlists", { "tracks": [own("tracks", "My Roadtrip")], "playlists": [own("playlists", "Roadtrip")], "playlists@yt": [own("playlists", "Roadtrip")] },
        ["playlists", "tracks", "playlists@yt"]],
    ["empty groups are left out", "x", "", { "tracks": [], "albums": [own("albums", "X")] }, ["albums"]],
]) {
    const groups = Object.keys(found).map(id => ({ "id": id, "kind": id.split("@")[0], "online": id.includes("@"), "items": found[id] }));
    assert.deepStrictEqual(C.orderSearchGroups(groups, query, top), want, what);
}
assert.deepStrictEqual(C.notIn([{ "library": "a", "id": "1" }, { "library": "b", "id": "1" }], [{ "library": "a", "id": "1" }]), [{ "library": "b", "id": "1" }], "by library and id");

// which shelves of a library's start page show: counts are videos of all items, as one real start page held them
{
    const song = { "type": "track", "track": {} };
    const clip = duration => ({ "type": "track", "track": { "video": true, "duration": duration } });
    const album = { "type": "album", "album": {} };
    const mix = (videos, all, duration, other) => Array.from({ "length": all }, (_, i) => i < videos ? clip(duration ?? 0) : other ?? song);
    const cases = [
        ["listen-again", "", mix(9, 17), true, "Listen again"],
        ["covers-and-remixes", "", mix(5, 19), true, "Covers and remixes"],
        ["forgotten-favorites", "", mix(3, 4).concat(album, { "type": "playlist", "playlist": {} }), true, "Forgotten favorites"],
        ["long-listens", "", mix(17, 20, 2400), true, "Long listens"],
        ["listen-together", "", mix(5, 6), false, "Listen together"],
        ["music-videos-for-you", "", mix(10, 10, 200), false, "music videos, whatever their length"],
        ["live-performances", "", [song], false, "live performances"],
        ["throwback", "", mix(4, 4), true, "a known kind is never dropped"],
        ["", "Listen again", mix(4, 4), true, "no kind yet: the id is it"],
        ["", "Music videos for you", [song], false, "no kind yet, dropped by id"],
        ["new-kind", "", mix(3, 4), true, "one song keeps an unknown kind"],
        ["new-kind", "", mix(4, 4), false, "videos only, unknown kind"],
        ["", "Clips", mix(4, 4), false, "videos only, no kind"],
        ["", "Sets", mix(4, 4, 900), true, "videos with a length"]
    ];
    for (const [kind, title, items, shown, why] of cases) {
        const id = (title || kind).toLowerCase().replace(/ /g, "-");
        assert.strictEqual(C.feedShelves([{ "id": id, "kind": kind, "title": title || "Title", "items": items }]).length, shown ? 1 : 0, why);
    }
    assert.strictEqual(C.feedShelves([{ "id": "a", "title": "", "items": [song] }, { "id": "b", "title": "B", "items": [] }]).length, 0, "no title or nothing in it");
    // the length the daemon sends reaches the filter through the UI's tracks
    const live = C.liveShelves([{ "id": "f", "title": "Sets", "kind": "k", "strapline": "Similar to", "items": [{ "type": "track", "track": { "id": "1", "video": true, "duration": 2400 } }] }], "yt");
    assert.deepStrictEqual([C.feedShelves(live).length, live[0].kind, live[0].strapline], [1, "k", "Similar to"]);
}

// a Home shelf names a feed by its kind, else by its id
{
    const sent = (id, kind, items) => ({ "id": id, "kind": kind, "title": id, "items": items ?? [{ "type": "track", "track": {} }] });
    const answer = [sent("similar-to-a", "similar", []), sent("similar-to-b", "similar"), sent("similar-to-c", "similar"), sent("song-mixes", "song-mixes"), sent("plain", "")];
    assert.strictEqual(C.findFeed(answer, "similar").id, "similar-to-b", "the first of a kind that holds something");
    assert.strictEqual(C.findFeed(answer, "song-mixes").id, "song-mixes");
    assert.strictEqual(C.findFeed(answer, "plain").id, "plain", "no kind");
    assert.strictEqual(C.findFeed(answer, "gone"), undefined);
    assert.deepStrictEqual([C.feedRef(answer[1]), C.feedRef(answer[4])], ["similar", "plain"]);
    assert.deepStrictEqual(C.pageFeeds(answer, ["similar"]).map(f => f.id), ["similar-to-c", "song-mixes", "plain"], "only the one Home shows is left out");

    const single = (source, feed, extra) => Object.assign({ "type": "recommendation", "id": feed, "options": { "source": source, "feed": feed, "layout": "list" } }, extra);
    const home = [{ "type": "search", "options": {} }, single("yt", "similar-to-b"), single("other", "similar-to-b"), single("yt", "song-mixes"), single("yt", "plain")];
    const next = C.upgradeFeeds(home, "yt", answer);
    assert.deepStrictEqual(next.map(s => s.options.feed), [undefined, "similar", "similar-to-b", "song-mixes", "plain"], "a stored id moves to the kind");
    assert.deepStrictEqual([next[1].id, next[1].options.layout], ["similar-to-b", "list"], "same place and look");
    assert.strictEqual(C.upgradeFeeds(next, "yt", answer), null, "once");
    assert.strictEqual(C.upgradeFeeds([single("yt", "song-mixes")], "yt", [sent("schnellauswahl", "quick-picks")]), null, "nothing to move it to");
    assert.deepStrictEqual(C.upgradeFeeds([single("yt", "schnellauswahl")], "yt", [sent("schnellauswahl", "quick-picks")])[0].options.feed, "quick-picks", "a translated id");
    assert.deepStrictEqual(C.findFeed([sent("similar-to-z", "similar")], "similar").id, "similar-to-z", "another subject next time");

    // ids that named their subject move by their prefix, sent or not
    const old = ["because-you-listened-to-x", "because-you-liked-y", "similar-to-z", "more-from-w"];
    assert.deepStrictEqual(C.upgradeFeeds(old.map(id => single("yt", id)), "yt", []).map(s => s.options.feed), ["because", "similar", "more-from"]);
    const twins = (a, b) => (C.upgradeFeeds([single("yt", "similar", { "hidden": a }), single("yt", "similar-to-z", { "hidden": b })], "yt", []) ?? []).map(s => [s.options.feed, s.hidden]);
    assert.deepStrictEqual(twins(false, false), [["similar", false]], "no twin");
    assert.deepStrictEqual(twins(false, true), [["similar", false]]);
    assert.deepStrictEqual(twins(true, true), [["similar", true]]);
    assert.deepStrictEqual(twins(true, false), [["similar", true], ["similar", false]], "what was visible stays visible");

    const join = (a, b) => a + " | " + b;
    assert.strictEqual(C.feedHeading({ "title": "Toza", "strapline": "Similar to" }, join), "Similar to | Toza");
    assert.strictEqual(C.feedHeading({ "title": "Similar to Toza", "strapline": "SIMILAR TO" }, join), "Similar to Toza");
    assert.strictEqual(C.feedHeading({ "title": "Toza" }, join), "Toza");
}

// while the daemon is still working out kinds, a kind that isn't there may only be unnamed so far
{
    const sent = (id, kind) => ({ "id": id, "kind": kind, "title": id, "items": [{ "type": "track", "track": {} }] });
    const partial = [sent("schnellauswahl", ""), sent("mix", "song-mixes")];
    assert.strictEqual(C.feedPending(partial, "quick-picks"), false, "a shelf without a kind is not one still being worked out");
    const working = [Object.assign(sent("schnellauswahl", ""), { "kindPending": true }), sent("mix", "song-mixes")];
    assert.strictEqual(C.feedPending(working, "quick-picks"), true);
    assert.strictEqual(C.feedPending([Object.assign(sent("x", ""), { "kindPending": true, "title": "" })], "quick-picks"), false, "no title, never shown");
    assert.strictEqual(C.liveShelves([{ "id": "a", "title": "A", "kindPending": true }], "yt")[0].kindPending, true);
    assert.strictEqual(C.feedPending(partial, "song-mixes"), false, "it is there");
    assert.strictEqual(C.feedPending(partial, "schnellauswahl"), false, "saved by id, and there");
    assert.strictEqual(C.feedPending([sent("mix", "song-mixes")], "quick-picks"), false, "every shelf has its kind: really not sent");
    assert.strictEqual(C.feedPending([], "quick-picks"), false);
}

// a kind never looked up leaves the answer incomplete too, without asking again
{
    const live = C.liveShelves([{ "id": "x", "title": "X", "kindUnknown": true, "items": [{ "type": "track", "track": { "id": "1" } }] }], "yt");
    assert.strictEqual(live[0].kindUnknown, true);
    assert.strictEqual(C.feedPending(live, "quick-picks"), true);
    assert.strictEqual(C.feedPending(live, "x"), false, "it is there");
    assert.strictEqual(C.feedPending([Object.assign({}, live[0], { "title": "" })], "quick-picks"), false);
    assert.strictEqual(C.anyPending(live), false, "nothing is being read");
    assert.strictEqual(C.rememberFeeds({}, "yt", live), null);
}

// an answer with a kind still worked out is asked for again, twice at most and only while it shows
{
    for (const [pending, attempts, visible, want] of [[true, 0, true, true], [true, 1, true, true], [true, 2, true, false], [true, 0, false, false], [false, 0, true, false]])
        assert.strictEqual(C.asksAgain(pending, attempts, visible), want, [pending, attempts, visible].join(" "));
    const list = (...ids) => ids.map(id => ({ "type": "album", "item": { "id": id } }));
    assert.strictEqual(C.sameItems(list("a", "b"), list("a", "b")), true, "nothing to draw anew");
    assert.strictEqual(C.sameItems(list("a", "b"), list("b", "a")), false);
    assert.strictEqual(C.sameItems(list("a"), list("a", "b")), false);
}

// Add shelf lists the kinds of the table, then what was sent of others
{
    const song = { "type": "track", "track": {} };
    const sent = (id, title, kind, items) => ({ "id": id, "title": title, "kind": kind ?? "", "items": items ?? [song] });
    const ids = list => list.map(f => f.id);
    const table = C.feedKinds.map(k => k.kind);
    assert.strictEqual(table.length, 19);
    assert.deepStrictEqual(ids(C.offeredFeeds({}, "yt", false, [])), table, "before any answer");
    assert.deepStrictEqual(ids(C.offeredFeeds({}, "yt", true, [])), ["song-mixes", "FEmusic_new_releases_albums", "today-s-biggest-hits", "throwback"]);

    const answer = [sent("quick-picks", "Quick picks", "quick-picks"), sent("FEmusic_mixed_for_you", "Mixed", "FEmusic_mixed_for_you"), sent("a", "A", "a"), sent("schnellauswahl", "Schnellauswahl"), sent("neu", "B", "new-kind"), sent("v", "Videos", "", [{ "type": "track", "track": { "video": true } }])];
    const first = C.rememberFeeds({}, "yt", answer);
    assert.deepStrictEqual(C.rememberedFeeds(first, "yt"), [{ "id": "a", "title": "A" }, { "id": "new-kind", "title": "B" }], "only kinds the table lacks");
    assert.strictEqual(C.rememberFeeds(first, "yt", [sent("a", "A", "a")]), null, "nothing new, nothing to write");
    const second = C.rememberFeeds(first, "yt", [sent("c", "C", "c"), sent("a", "A2", "a")]);
    assert.deepStrictEqual(C.rememberedFeeds(second, "yt").map(f => f.title), ["A2", "B", "C"], "a later answer updates a title, keeps the place and appends");
    assert.deepStrictEqual(ids(C.rememberedFeeds(C.rememberFeeds(second, "yt", [sent("c", "C", "kind-c")]), "yt")), ["a", "new-kind", "kind-c"], "once it has a kind, the id goes");
    assert.deepStrictEqual(C.rememberedFeeds(second, "constructor"), []);

    const all = ids(C.offeredFeeds(second, "yt", false, [{ "id": "held", "title": "Held" }, { "id": "similar", "title": "" }, { "id": "a", "title": "A" }]));
    assert.deepStrictEqual(all, table.concat(["a", "new-kind", "c", "held"]));

    // what the state file holds is not trusted
    const bad = { "yt": [null, 3, { "id": 5, "title": "x" }, { "id": "a", "title": 7 }, { "id": "b", "title": "line\nbreak" }, { "id": "c\u0000", "title": "C" }, { "id": "x".repeat(257), "title": "long id" }, { "id": "d", "title": "t".repeat(300) }, { "id": "d", "title": "twice" }, { "id": "similar", "title": "of the table" }, { "id": "ok", "title": "Fine" }], "no": "list" };
    assert.deepStrictEqual(C.rememberedFeeds(bad, "yt").map(f => [f.id, f.title.length]), [["d", 200], ["ok", 4]]);
    assert.deepStrictEqual(C.rememberedFeeds(bad, "no"), []);
    assert.deepStrictEqual(C.rememberedFeeds(null, "yt"), []);

    // capped, and what is no longer sent goes first
    let many = {};
    for (let i = 0; i < 7; i++)
        many = C.rememberFeeds(many, "yt", Array.from({ "length": 10 }, (_, j) => sent("s" + (i * 10 + j), "S", "s" + (i * 10 + j)))) ?? many;
    const kept = ids(C.rememberedFeeds(many, "yt"));
    assert.deepStrictEqual([kept.length, kept[0], kept[63]], [64, "s6", "s69"]);

    assert.deepStrictEqual(Object.keys(C.pruneFeeds(Object.assign({ "gone": [] }, second), ["yt"])), ["yt"]);
    assert.strictEqual(C.pruneFeeds(second, ["yt"]), null);
}

// an online library's own page: fixed sections in a fixed order, signed out only what needs no account
{
    assert.deepStrictEqual(C.curatedSections(false), ["library", "mixes", "feed", "new-from-artists", "new-releases", "trending", "discover", "moods"]);
    assert.deepStrictEqual(C.curatedSections(true), ["signIn", "new-releases", "trending", "feed", "moods"]);

    const song = { "type": "track", "track": {} };
    const album = { "type": "album", "album": {} };
    const feed = [
        { "id": "quick-picks", "title": "Quick picks", "items": [song, song] },
        { "id": "UCx", "title": "An artist", "items": [song, album] },
        { "id": "FEmusic_mixed_for_you", "title": "Mixed for you", "items": [album] },
        { "id": "FEmusic_new_releases_albums", "title": "New releases", "items": [album] }
    ];
    assert.deepStrictEqual(C.pageFeeds(feed), [{ "id": "quick-picks", "songs": true }, { "id": "UCx", "songs": false }], "the two with a section of their own stand there");
}

// "YouTube Music home" holds the library page's sections, without what Home shows as a shelf of its own
{
    const shelf = (type, options, hidden) => ({ "type": type, "options": options, "hidden": hidden === true });
    const mixes = shelf("serviceShelf", { "shelf": "mixes" });
    const releases = shelf("suggested", { "shelf": "newReleases" });
    const all = ["library", "mixes", "feed", "new-from-artists", "new-releases", "trending", "discover", "moods"];
    assert.deepStrictEqual(C.homeSections(false, []), all);
    assert.deepStrictEqual(C.homeSections(true, []), ["new-releases", "trending", "feed", "moods"], "no sign-in card");
    assert.deepStrictEqual(C.homeSections(false, [mixes, releases, shelf("suggested", { "shelf": "discover" })]), all.filter(t => t !== "new-from-artists"), "YouTube's Mixed for you stays; the app's own Discover is another one");
    assert.deepStrictEqual(C.homeSections(false, [shelf("suggested", { "shelf": "newReleases" }, true)]), all, "a hidden shelf shows nothing");

    const explore = (which, source, hidden) => shelf("serviceShelf", { "shelf": which, "source": source }, hidden);
    const out = (signedOut, shelves) => C.homeSections(signedOut, shelves, "yt");
    assert.deepStrictEqual(out(true, [explore("new-releases", "yt"), explore("trending", "yt")]), ["feed", "moods"], "shown on their own");
    assert.deepStrictEqual(out(true, [explore("new-releases", "other"), explore("trending", "yt", true)]), ["new-releases", "trending", "feed", "moods"]);
    assert.deepStrictEqual(out(true, [explore("trending", "")]), ["new-releases", "trending", "feed", "moods"], "without an account \"\" shows nothing");
    assert.ok(!out(false, [explore("trending", "")]).includes("trending"));

    // nothing to show only when every section is known to be empty
    const types = ["library", "mixes", "feed", "trending"];
    const empty = (start, known) => C.sectionsEmpty(types, start, [], type => known.indexOf(type) >= 0);
    assert.strictEqual(empty([], ["library", "mixes", "trending"]), true);
    assert.strictEqual(empty([], ["library", "mixes"]), false, "trending may hold something");
    assert.strictEqual(empty(null, ["library", "mixes", "trending"]), false, "the start page may hold something");
    assert.strictEqual(empty(null, types), true);
    const start = [{ "id": "a", "title": "A", "items": [{ "type": "album", "album": {} }] }];
    assert.strictEqual(empty(start, ["library", "mixes", "trending"]), false);

    // Mixed for you and New releases are the start page's own rows where it has them
    const row = (id, items) => ({ "id": id, "title": "Row", "items": items ?? [{ "type": "album", "album": {} }] });
    const page = [row("FEmusic_mixed_for_you"), row("FEmusic_new_releases_albums")];
    const source = (type, answer, skipped, home) => C.sectionSource(type, answer, skipped ?? [], home ?? []);
    assert.deepStrictEqual([C.sectionFeed("mixes"), C.sectionFeed("new-releases"), C.sectionFeed("trending")], ["FEmusic_mixed_for_you", "FEmusic_new_releases_albums", ""]);
    assert.strictEqual(source("mixes", page), "feed");
    assert.strictEqual(source("new-releases", page), "feed");
    assert.strictEqual(source("mixes", page, [], [mixes]), "feed", "also beside the app's Mixes for you");
    assert.strictEqual(source("mixes", []), "section", "not sent: the section stands in");
    assert.strictEqual(source("new-releases", [row("FEmusic_new_releases_albums", [])]), "section", "nothing of it to show");
    assert.strictEqual(source("mixes", [], [], [mixes]), "none", "the stand-in would show twice");
    assert.strictEqual(source("mixes", [], [], [shelf("serviceShelf", { "shelf": "mixes" }, true)]), "section");
    assert.strictEqual(source("new-releases", page, ["FEmusic_new_releases_albums"]), "none", "on Home as a shelf of its own");
    assert.strictEqual(source("new-releases", [], ["FEmusic_new_releases_albums"]), "section", "that shelf shows nothing today");

    const single = (source, feed, hidden) => shelf("recommendation", { "source": source, "feed": feed }, hidden);
    assert.deepStrictEqual(C.homeFeeds([single("yt", "a"), single("yt", "b", true), single("other", "c")], "yt"), ["a"]);
    assert.deepStrictEqual(C.heldFeeds([single("yt", "a"), single("yt", "b", true), single("other", "c")], "yt"), ["a", "b"]);

    const combined = shelf("serviceShelf", { "shelf": "feed" });
    assert.strictEqual(C.shownFeedShelf([mixes, combined]), combined);
    assert.strictEqual(C.shownFeedShelf([shelf("serviceShelf", { "shelf": "feed" }, true)]), null);
}

// a chosen style goes to every shelf; automatic leaves each its own
{
    assert.deepStrictEqual(C.sectionLook(null, "lead"), { "layout": "lead", "size": "m", "columns": "auto" });
    assert.deepStrictEqual(C.sectionLook({ "layout": "auto", "size": "l", "columns": "one" }, "list"), { "layout": "list", "size": "l", "columns": "auto" });
    assert.deepStrictEqual(C.sectionLook({ "layout": "list", "size": "s", "columns": "one" }, "carousel"), { "layout": "list", "size": "s", "columns": "one" });
}

// the library row shows the lists that hold something, in a fixed order
{
    assert.deepStrictEqual(C.libraryTiles({ "favorites": 3, "albums": 2, "playlists": 1, "artists": 4 }), ["favorites", "albums", "playlists", "artists"]);
    assert.deepStrictEqual(C.libraryTiles({ "favorites": 0, "albums": 0, "playlists": 1, "artists": 0 }), ["playlists"], "a single playlist still has its tile");
    assert.deepStrictEqual(C.libraryTiles({ "favorites": 0, "albums": 2, "playlists": 0, "artists": 0 }), ["albums"]);
    assert.deepStrictEqual(C.libraryTiles({}), [], "nothing saved, no row");
}

// a library without Home shelves takes New releases and Trending from its Explore answer
{
    const song = id => ({ "type": "track", "track": { "id": id } });
    const page = {
        "newReleases": [{ "id": "a1" }],
        "charts": [{ "title": "Videos", "items": [song("v1"), { "type": "playlist", "playlist": { "id": "p" } }] }, { "title": "Trending", "items": [song("t1"), song("t2")] }]
    };
    assert.deepStrictEqual(C.exploreEntries("new-releases", page), [{ "type": "album", "item": { "id": "a1" } }]);
    assert.deepStrictEqual(C.exploreEntries("trending", page).map(e => e.item.id), ["t1", "t2"], "the first chart of only songs");
    assert.deepStrictEqual(C.exploreEntries("trending", { "charts": [] }), []);
    assert.strictEqual(C.exploreEntries("mixes", page), null);
}

{
    const ends = C.endsRemember(C.endsRemember([], "yt:a", true, 1000, 5000, 2), "yt:b", false, 2000, 5000, 2);
    assert.strictEqual(C.endsFind(ends, "yt:a", 3000, 5000)?.ok, true, "an end that came first is found");
    assert.strictEqual(C.endsFind(ends, "yt:b", 3000, 5000)?.ok, false, "a failed end keeps its outcome");
    assert.strictEqual(C.endsFind(ends, "yt:a", 7000, 5000), undefined, "an old end no longer counts");
    assert.strictEqual(C.endsFind(ends, "yt:c", 3000, 5000), undefined, "another playlist is unaffected");
    const more = C.endsRemember(ends, "yt:c", true, 3000, 5000, 2);
    assert.deepStrictEqual(more.map(e => e.key), ["yt:b", "yt:c"], "only the newest few stay");
    assert.strictEqual(C.endsRemember(ends, "yt:a", false, 3000, 5000, 5).filter(e => e.key === "yt:a").length, 1, "one entry per playlist");
}

assert.strictEqual(C.holdsWhole({ loaded: true }), true, "a loaded copy is whole");
assert.strictEqual(C.holdsWhole({ loaded: true, partial: true }), false, "the first page is not whole");
assert.strictEqual(C.holdsWhole({ loaded: true, cut: true }), false, "a cut copy is not whole");
assert.strictEqual(C.holdsWhole({ loaded: false }), false, "an unloaded copy is not whole");
assert.strictEqual(C.holdsWhole(null), false, "no copy is not whole");

{
    const old = { loaded: true, partial: false, cut: true, items: [1, 2] };
    const fresh = C.playlist({ id: "p", library: "yt", name: "Mix" }, old);
    assert.strictEqual(fresh.cut, true, "a playlist refresh keeps a cut-short copy cut");
    assert.strictEqual(C.holdsWhole(fresh), false, "a refreshed cut copy is still not whole");
    assert.strictEqual(C.playlist({ id: "p", library: "yt" }, undefined).cut, false, "a new copy is not cut");
}

{
    const list = [{ id: "a" }, { id: "b" }, { id: "c" }, { id: "b" }];
    assert.strictEqual(C.nearestWithId(list, 1, "b"), 1, "the row at the position keeps the start when it holds the track");
    assert.strictEqual(C.nearestWithId(list, 2, "b"), 1, "a changed list starts at the nearest row of the clicked track");
    assert.strictEqual(C.nearestWithId(list, 0, "z"), 0, "a track that is gone keeps the position");
    assert.strictEqual(C.nearestWithId(list, 2, undefined), 2, "no clicked track keeps the position");
    const shown = [{ id: "c", position: 2 }, { id: "a", position: 0 }, { id: "b", position: 3 }];
    assert.strictEqual(C.viewStart(shown, { id: "a", position: 0 }), 1, "the clicked row of a sorted view");
    assert.strictEqual(C.viewStart(shown, { id: "b", position: 1 }), 2, "a row that moved starts at the clicked track");
    assert.strictEqual(C.viewStart(shown, { id: "z", position: 1 }), 0, "a row that is gone starts at the first");
    assert.strictEqual(C.viewStart(shown, {}), 0, "no clicked row starts at the first");
}

// sortBy: a sorted list with new items at its end costs little more than a sorted one; Qt's own sort goes quadratic there
{
    let reads = 0;
    const list = Array.from({ length: 4000 }, (_, i) => ({ "n": i })).concat([{ "n": 5 }, { "n": 7 }]);
    const native = Array.prototype.sort;
    Array.prototype.sort = () => assert.fail("Array.sort");
    const sorted = C.sortBy(list, i => (reads++, i.n), i => "", false).map(i => i.n);
    Array.prototype.sort = native;
    assert.strictEqual(reads, 4002, "each value is read once");
    assert.deepStrictEqual(sorted.slice(4, 10), [4, 5, 5, 6, 7, 7]);
    assert.strictEqual(sorted.length, 4002);
}

// resort: the order of sortBy, by moving only what changed
{
    const item = (id, title) => ({ id, title });
    let read = 0;
    const by = i => (read++, i.title);
    const memo = {};
    const resort = list => C.resort(memo, list, by, i => i.id, false);
    const full = list => C.sortBy(list, i => i.title, i => i.id, false);
    let list = Array.from({ length: 300 }, (_, i) => item("i" + i, "T " + (i * 7 % 300)));
    const first = resort(list);
    assert.deepStrictEqual(first, full(list));
    read = 0;
    assert.strictEqual(resort(list.slice()), first, "nothing changed: the same array, so a binding stays quiet");
    assert.strictEqual(read, 0);

    const edits = [
        ["one renamed", l => l.map((x, i) => i === 40 ? item(x.id, "T 299 b") : x)],
        ["an album's tracks removed", l => l.filter((_, i) => i < 100 || i >= 112)],
        ["one added at the end", l => l.concat([item("new", "T 5")])],
        ["one added inside", l => l.slice(0, 7).concat([item("in", "A")], l.slice(7))],
        ["the last removed", l => l.slice(0, -1)],
        ["some of each", l => [item("x", "Zz")].concat(l.slice(3).map((x, i) => i % 90 === 0 ? item(x.id, "T " + i) : x))],
        ["a second row of the same item", l => l.concat([l[9]])],
        ["one of the two gone", l => l.slice(0, 9).concat(l.slice(10))],
        ["order only", l => l.slice(0, 5).concat([l[6], l[5]], l.slice(7))]
    ];
    for (const [name, edit] of edits) {
        const before = resort(list).slice();
        const held = resort(list);
        list = edit(list);
        read = 0;
        assert.deepStrictEqual(resort(list), full(list), name);
        assert.ok(read < 100, name + ": values read " + read);
        assert.deepStrictEqual(held, before, name + ": the array given out before is left alone");
    }
    assert.deepStrictEqual(resort(list.slice().reverse()), full(list), "too different: sorted anew");
    assert.deepStrictEqual(resort([]), []);
    assert.deepStrictEqual(resort(list), full(list));
}

// patchRows: rows a change named are replaced in place, dropped when the reply lacks them, or added; the others stay the same objects
{
    const row = (library, rawId, n) => ({ library, rawId, n });
    const list = [row("a", "1", 0), row("b", "1", 0), row("a", "2", 0), row("a", "3", 0)];
    const next = C.patchRows(list, "a", ["1", "2", "4", "5"], [row("a", "4", 1), row("a", "1", 1)]);
    assert.deepStrictEqual(next.map(r => r.library + r.rawId + r.n), ["a11", "b10", "a30", "a41"]);
    assert.strictEqual(next[1], list[1]);
    assert.strictEqual(next[2], list[3]);
    assert.strictEqual(C.patchRows(list, "a", [], []), list, "nothing named, the same list");
    assert.strictEqual(C.patchRows(list, "a", ["9"], []), list, "gone before it was known");
}

// patchArtists: an artist's track count and stand-in cover follow its albums, also when only an album changed
{
    const album = (id, artistId, trackCount, coverId) => C.album({ "library": "l", id, "name": id, artistId, trackCount, coverId });
    const daemon = (id, albumCount, coverId) => ({ "library": "l", id, "name": id, albumCount, coverId });
    const old = [album("a", "x", 2, "ca"), album("b", "y", 1, "cb"), album("c", "z", 1, "cc")];
    const own = id => old.filter(a => a.artistId === "l:" + id);
    const artists = [C.artist(daemon("x", 1, ""), own("x")), C.artist(daemon("y", 1, "own"), own("y")), C.artist(daemon("z", 1, ""), own("z"))];
    // "a" got a track and a cover, "b" went to the new artist "n"
    const albums = C.patchRows(old, "l", ["a", "b"], [album("a", "x", 3, "ca2"), album("b", "n", 1, "cb")]);
    const next = C.patchArtists(artists, "l", { "albums": ["a", "b"], "artists": ["y", "n"] }, [daemon("n", 1, "")], old, albums);
    assert.deepStrictEqual(next.map(a => [a.rawId, a.trackCount, a.coverId]), [["x", 3, "ca2"], ["z", 1, "cc"], ["n", 1, "cb"]]);
    assert.strictEqual(next[1], artists[2], "an artist with nothing changed is the same object");
    assert.strictEqual(C.patchArtists(artists, "l", { "albums": [], "artists": [] }, [], old, old), artists);
    const fresh = C.artist(daemon("x", 1, ""), [album("a", "x", 3, "ca2")]);
    assert.deepStrictEqual(next[0], fresh, "as a full load makes it");
}

// mergeItems: events that wait add up; one that names nothing, or too many, means a full load
{
    const some = (t, a, r) => ({ "tracks": t, "albums": a, "artists": r });
    assert.deepStrictEqual(C.mergeItems(undefined, some(["1"], [], [])), some(["1"], [], []));
    assert.deepStrictEqual(C.mergeItems(some(["1"], ["a"], []), some(["2", "1"], [], ["r"])), some(["1", "2"], ["a"], ["r"]));
    assert.strictEqual(C.mergeItems(null, some([], [], [])), null);
    assert.strictEqual(C.mergeItems(some([], [], []), undefined), null, "an event of an older daemon");
    assert.strictEqual(C.mergeItems(undefined, { "tracks": "1" }), null);
    assert.strictEqual(C.mergeItems(undefined, some(Array.from({ length: C.itemsMax + 1 }, (_, i) => "t" + i), [], [])), null);
}

// libraryFacts: a scan's flag, time, count and error change nothing lists and covers ask for
{
    const lib = Object.assign({ "id": "l", "name": "L", "enabled": true, "capabilities": ["browse"] }, {});
    const facts = l => JSON.stringify(C.libraryFacts([l]));
    assert.strictEqual(facts(lib), facts(Object.assign({}, lib, { "scanning": true, "lastScan": 9, "trackCount": 9, "error": "x", "errorCode": "x", "noticeCodes": [] })));
    for (const change of [{ "name": "M" }, { "enabled": false }, { "capabilities": [] }])
        assert.notStrictEqual(facts(lib), facts(Object.assign({}, lib, change)), JSON.stringify(change));
}

// a play's origin: the context's kind, id and name, plus the shelf it was started from
{
    const known = {
        "album": id => id === "l:A" ? { "library": "l", "rawId": "A", "title": "Alpha" } : null,
        "playlist": id => id === "local:p" ? { "library": "local", "rawId": "p", "name": "Mix" } : null,
        "artist": () => null,
        "libraryName": id => "Library " + id,
        "genreName": () => "Rock",
        "searchQuery": "words"
    };
    for (const [context, want] of [
        [undefined, { "kind": "tracks" }],
        [{ "type": "tracks", "shelf": "mostPlayed" }, { "kind": "tracks", "shelf": "mostPlayed" }],
        [{ "type": "album", "id": "l:A", "shelf": "recentlyAdded" }, { "kind": "album", "library": "l", "id": "A", "name": "Alpha", "shelf": "recentlyAdded" }],
        [{ "type": "album", "id": "yt:live", "name": "Live" }, { "kind": "album", "library": "yt", "id": "live", "name": "Live" }],
        [{ "type": "playlist", "id": "local:p", "shelf": "" }, { "kind": "playlist", "library": "local", "id": "p", "name": "Mix" }],
        [{ "type": "artist", "id": "yt:UC", "name": "Ann", "shelf": "speedDial" }, { "kind": "artist", "library": "yt", "id": "UC", "name": "Ann", "shelf": "speedDial" }],
        [{ "type": "library", "id": "l", "albums": true, "shelf": "library" }, { "kind": "library", "library": "l", "id": "l", "name": "Library l", "albums": true, "shelf": "library" }],
        [{ "type": "genre", "id": "rock" }, { "kind": "genre", "id": "rock", "name": "Rock" }],
        [{ "type": "view", "id": "v" }, { "kind": "view", "id": "v", "name": "" }],
        [{ "type": "search" }, { "kind": "search", "name": "words" }],
        [{ "type": "history", "shelf": "recentTracks" }, { "kind": "history", "shelf": "recentTracks" }],
        [{ "type": "genres" }, { "kind": "tracks" }]
    ])
        assert.deepStrictEqual(C.originOf(context, known), want, JSON.stringify(context));

    // what Play next, Add to queue and a drag send along with tracks taken from a shelf
    const queued = (tracks, shelf) => {
        const context = C.queuedFrom(tracks, shelf);
        return context && C.originOf(context, known);
    };
    const song = { "library": "l", "id": "t:1", "title": "Song" };
    assert.deepStrictEqual(queued([song], "discover"), { "kind": "track", "library": "l", "id": "t:1", "name": "Song", "shelf": "discover" });
    assert.deepStrictEqual(queued([song, song], "discover"), { "kind": "tracks", "shelf": "discover" });
    assert.strictEqual(queued([song], ""), null);
    assert.strictEqual(queued([], "discover"), null);

    // the shelf is only recorded: an album played from two shelves is one "Continue listening"
    const from = shelf => C.contextOf({ "kind": "album", "library": "l", "id": "A", "name": "Alpha", "shelf": shelf });
    assert.deepStrictEqual(from("mostPlayed"), from("recentlyAdded"));
    assert.deepStrictEqual(from("mostPlayed"), { "type": "album", "id": "l:A", "name": "Alpha" });

    assert.strictEqual(C.shelfId({ "type": "mostPlayed", "options": {} }), "mostPlayed");
    assert.strictEqual(C.shelfId({ "type": "serviceShelf", "options": { "source": "yt", "shelf": "discover" } }), "discover");
    assert.strictEqual(C.shelfId({ "type": "suggested", "options": { "shelf": "discover" } }), "recs-discover", "apart from the service's Discover");
    assert.strictEqual(C.shelfId({ "type": "playlist", "options": { "source": "local:p" } }), "playlist");

    // each recommendation feed has an id of its own, one the daemon takes, also when the feed's id is a title
    const feed = id => C.shelfId({ "type": "recommendation", "options": { "source": "yt", "feed": id } });
    assert.deepStrictEqual(["quick-picks", "FEmusic_new_releases_albums", "Today's biggest hits", "música nueva!"].map(feed),
        ["feed-quick-picks", "feed-FEmusic_new_releases_albums", "feed-Today-s-biggest-hits", "feed-m-sica-nueva"]);
    const hashed = ["おすすめ", "急上昇", ""].map(feed);
    assert.strictEqual(new Set(hashed).size, 3, hashed.join());
    for (const id of hashed.concat(feed("x".repeat(128))))
        assert.ok(/^feed-[A-Za-z0-9_-]{1,59}$/.test(id), id);
    assert.strictEqual(feed("おすすめ"), hashed[0], "the same every time");

    // "Listen again" is the user's own history, not a suggestion
    assert.deepStrictEqual([["listen-again", "Listen again"], ["FEmusic_listen_again", ""], ["UCabc", "Listen again"], ["quick-picks", "Quick picks"]].map(([id, title]) => C.ownHistoryFeed(id, title)), [true, true, true, false]);
}

// long sorts wait in turn: one per kept order, none for an order no longer kept, and a finished one answers without
// sorting again
{
    const title = t => t.title;
    const list = [];
    for (let i = 0; i < 200; i++)
        list.push({ "id": "i" + i, "title": "Track " + (i * 37 % 101) });
    const memo = {}, dropped = {}, queue = [];
    const steps = () => C.sortSteps(list, title, title, false);
    assert.strictEqual(C.queueSort(queue, dropped, list, steps()), true);
    assert.strictEqual(C.queueSort(queue, memo, list, steps()), true);
    assert.strictEqual(C.queueSort(queue, memo, list.slice(1), steps()), false, "one at a time for an order");
    assert.strictEqual(C.runSorts(queue, [{ "value": memo }], 50, Infinity), 1);
    assert.deepStrictEqual([queue.length, memo.sorting, dropped.sorted], [0, false, undefined]);
    assert.deepStrictEqual(memo.sorted, C.sortBy(list, title, title, false));
    assert.strictEqual(C.sortsAnew(memo, list), false);
}

// favorites are numbered from the oldest heart, on copies kept while the list holds the same tracks
{
    const list = [];
    for (let i = 199; i >= 0; i--)
        list.push({ "id": "i" + i, "title": "Track " + i });
    const memo = {}, order = {};
    const rows = C.numberedRows(memo, list);
    assert.deepStrictEqual(rows.map(t => [t.id, t.position]), list.map((_, i) => ["i" + i, i]), "the list is newest first");
    assert.strictEqual(list[0].position, undefined);
    C.resort(order, rows, t => t.title, t => t.title, false);
    assert.strictEqual(C.numberedRows(memo, list.slice()), rows, "a new array of the same tracks");
    assert.strictEqual(C.sortsAnew(order, C.numberedRows(memo, list.slice())), false);
    const hearted = C.numberedRows(memo, [{ "id": "new" }].concat(list));
    assert.deepStrictEqual([hearted[200].id, hearted[200].position, hearted[0].id], ["new", 200, "i0"]);
    const marked = C.numberedRows(memo, [{ "id": "new", "rating": 5 }].concat(list));
    assert.deepStrictEqual([marked === hearted, marked[200].rating], [false, 5]);
}

// sortSteps: a long list sorted a few items at a time comes out as sorted at once; what changed while it ran (a mark, a
// removed library) is moved into the finished order
{
    const title = t => t.title;
    const list = [];
    for (let i = 0; i < 3000; i++)
        list.push({ "id": "i" + i, "library": i % 7 ? "a" : "b", "title": "Track " + (i * 941 % 613) + (i % 3 ? "" : " é") });
    for (const [count, descending] of [[1, false], [7, false], [500, true], [100000, false]]) {
        const step = C.sortSteps(list, title, title, descending);
        let out = null;
        for (let n = 0; !out; n++) {
            assert(n < 1000000, "the sort ends");
            out = step(count);
        }
        assert.deepStrictEqual(out, C.sortBy(list, title, title, descending), count + " a step");
    }
    for (const few of [[], list.slice(0, 1)]) {
        const step = C.sortSteps(few, title, title, false);
        let out = null;
        while (!out)
            out = step(1);
        assert.deepStrictEqual(out, few);
    }

    const memo = {};
    assert.strictEqual(C.sortsAnew(memo, list), true, "nothing kept yet");
    const step = C.sortSteps(list, title, title, false);
    step(1000);
    const now = list.slice();
    now[5] = Object.assign({}, now[5], { "favorite": true, "title": "Aaa" });
    now.splice(40, 2);
    let out = null;
    while (!out)
        out = step(1000);
    memo.list = list;
    memo.sorted = out;
    assert.strictEqual(C.sortsAnew(memo, now), false, "a few changes move within the kept order");
    assert.deepStrictEqual(C.resort(memo, now, title, title, false), C.sortBy(now, title, title, false));
    assert.strictEqual(C.sortsAnew(memo, now.filter(t => t.library === "a")), true, "a removed library sorts anew");
}

// filterText keeps each item's folded names, and a replaced item is read anew
{
    const rows = [{ "title": "Émigré" }, { "title": "Other", "artists": [{ "name": "Björk" }] }];
    assert.deepStrictEqual(C.filterText(rows, "emigre"), [rows[0]]);
    assert.deepStrictEqual(C.filterText(rows, "bjork"), [rows[1]]);
    assert.deepStrictEqual(C.filterText([Object.assign({}, rows[0], { "title": "Renamed" })], "emigre"), []);
}

// the artist page's sections of releases
{
    const cases = [
        ["nothing", [], []],
        ["typed", [["a", "album", 9], ["e", "ep", 4], ["s", "single", 1], ["l", "live", 12], ["c", "compilation", 20]],
            [["albums", ["a"]], ["singles", ["e", "s"]], ["live", ["l"]], ["compilations", ["c"]]]],
        ["untyped goes by its track count", [["one", "", 1], ["many", "", 2], ["unknown", "", 0]],
            [["albums", ["many", "unknown"]], ["singles", ["one"]]]],
        ["a type wins over the count", [["a", "album", 1], ["l", "live", 1]], [["albums", ["a"]], ["live", ["l"]]]]
    ];
    for (const [name, albums, want] of cases) {
        const got = C.releaseSections(albums.map(([id, releaseType, trackCount]) => ({ id, releaseType, trackCount })));
        assert.deepStrictEqual(got.map(s => [s.id, s.albums.map(a => a.id)]), want, name);
    }
    assert.strictEqual(C.coverKind("album", { "releaseType": "ep", "trackCount": 5 }), "single");
    assert.strictEqual(C.coverKind("album", { "releaseType": "live", "trackCount": 1 }), "album");
    assert.strictEqual(C.album({ "id": "a", "library": "l", "year": 2019, "originalYear": 1977 }).year, 1977);
    assert.strictEqual(C.album({ "id": "a", "library": "l", "year": 2019 }).year, 2019);
}

// a queue started from a folder keeps its path, unless the daemon would refuse its length
{
    const context = { "type": "folder", "id": "l:Music/a:b", "name": "a:b" };
    const origin = C.originOf(context, {});
    assert.deepStrictEqual(origin, { "kind": "folder", "library": "l", "id": "Music/a:b", "name": "a:b" });
    assert.deepStrictEqual(C.contextOf(origin), context);
    assert.strictEqual("id" in C.originOf({ "type": "folder", "id": "l:" + "é".repeat(300), "name": "x" }, {}), false);
}

// a remaster's tracks sort and filter under the year the music came out, as its album does
assert.strictEqual(C.track({ "id": "t", "year": 2019, "originalYear": 1971 }).year, 1971);
assert.strictEqual(C.track({ "id": "t", "year": 2019 }).year, 2019);

// in a list, "date added" is when the track joined it; the library's own date comes back everywhere else
{
    const song = C.track({ "library": "a", "id": "1", "title": "One", "added": 100 });
    const hearted = C.listDated(song, 300);
    assert.deepStrictEqual([hearted.added, hearted.title, song.added], [300, "One", 100]);
    assert.strictEqual(C.listDated(song, 300), hearted, "asked again, the same copy, so nothing is sorted anew");
    assert.notStrictEqual(C.listDated(song, 400), hearted);
    assert.strictEqual(C.listDated(song, 400).added, 400);
    for (const none of [0, undefined, 100])
        assert.strictEqual(C.listDated(song, none), song, "no date of its own: " + none);

    const plain = C.libraryDated(hearted);
    assert.deepStrictEqual(plain, song);
    assert.strictEqual(C.libraryDated(hearted), plain);
    assert.strictEqual(C.libraryDated(song), song);
    assert.strictEqual(C.libraryDated(null), null);
    // a row copy (place, marks) of a dated track still knows the library's date
    assert.strictEqual(C.libraryDated(Object.assign({}, hearted, { "position": 2 })).added, 100);
}

// a playlist's rows carry their place in it and the date they were put in, unresolved items counted
{
    const catalog = { "1": C.track({ "library": "a", "id": "1", "added": 100 }), "2": C.track({ "library": "a", "id": "2", "added": 200 }) };
    const items = [
        C.track({ "library": "a", "id": "2", "added": 1, "playlistAddedAt": 500 }),
        C.track({ "library": "a", "id": "gone" }),
        C.track({ "library": "a", "id": "1", "added": 1 }),
        C.track({ "library": "a", "id": "2", "added": 1, "playlistAddedAt": 600 })
    ];
    const rows = () => C.playlistRows(items, item => catalog[item.id] ?? null);
    assert.deepStrictEqual(rows().map(t => [t.id, t.position, t.added]), [["2", 0, 500], ["1", 2, 100], ["2", 3, 600]]);
    const byAdded = list => C.sortBy(list, t => t.added, t => t.id, true).map(t => t.position);
    assert.deepStrictEqual(byAdded(rows()), [3, 0, 2]);
    assert.strictEqual(catalog["2"].added, 200, "the catalog keeps its date");

    // shown at once when added to another playlist: dated now, not by the list it was picked from
    for (const from of [items[0], rows()[0], catalog["1"]]) {
        const put = C.putIn(from, 700);
        assert.deepStrictEqual([put.playlistAddedAt, put.added], [700, C.libraryDated(from).added]);
        assert.strictEqual(C.playlistRows([put], t => catalog[t.id])[0].added, 700);
    }
}

// an unchanged playlist hands out the same rows, so its order is kept
{
    const catalog = {};
    const items = [];
    for (let i = 0; i < 200; i++) {
        catalog["i" + i] = C.track({ "library": "a", "id": "i" + i, "title": "Track " + i, "added": i + 1 });
        items.push(C.track({ "library": "a", "id": "i" + i, "playlistAddedAt": i % 2 ? 1000 - i : 0 }));
    }
    items.push(items[1]);
    const marks = { "i2": { "favorite": true } };
    const resolve = item => marks[item.id] ? C.marked(catalog[item.id], marks[item.id]) : catalog[item.id];
    const rows = list => C.playlistRows(list, resolve);
    const same = (a, b) => a.length === b.length && a.every((t, i) => t === b[i]);
    const order = {};
    const sort = list => C.resort(order, list, t => t.added, t => t.title, false);
    const first = rows(items);
    const sorted = sort(first);
    assert.ok(same(rows(items), first));
    assert.strictEqual(sort(rows(items)), sorted);
    assert.deepStrictEqual([first[1].position, first[200].position, first[1] === first[200]], [1, 200, false], "a song standing twice");
    // the other rows stay when one is added, and when another song's heart changes
    assert.ok(same(rows(items.concat([C.track({ "library": "a", "id": "i0" })])).slice(0, 201), first));
    marks["i2"] = { "favorite": false };
    const unhearted = rows(items);
    assert.deepStrictEqual([unhearted[2] === first[2], unhearted[2].favorite, unhearted[3] === first[3]], [false, false, true]);
    assert.ok(same(rows(items), unhearted));
}

// favorites are dated by their heart: the same rows while nothing changed, so their order is kept
{
    const catalog = [];
    const hearts = [];
    for (let i = 0; i < 200; i++) {
        catalog.push(C.track({ "library": "a", "id": "i" + i, "title": "Track " + i, "added": i + 1 }));
        hearts.push(i % 2 ? 1000 - i : 0);
    }
    const favorites = () => catalog.map((t, i) => C.listDated(t, hearts[i]));
    const memo = {}, order = {};
    const sort = list => C.resort(order, list, t => t.added, t => t.title, false);
    const rows = C.numberedRows(memo, favorites());
    const sorted = sort(rows);
    assert.strictEqual(C.numberedRows(memo, favorites()), rows);
    assert.strictEqual(sort(C.numberedRows(memo, favorites())), sorted);
}

// favorites of all sources are one list by date, newest first; a shared date keeps the service's order
{
    const item = (name, favoritedAt, favoritePosition) => ({ name, favoritedAt, favoritePosition });
    const order = list => C.newestFirst(list).map(i => i.name);
    const nav = [item("n80", 80, 0), item("n90", 90, 0), item("n70", 70, 0)];
    const synced = [item("y2", 85, 2), item("y1", 85, 1), item("y3", 85, 3)];
    const cases = [
        ["dates order across sources", nav.concat(synced), ["n90", "y1", "y2", "y3", "n80", "n70"]],
        ["a later heart leads what a sync dated", synced.concat([item("new", 100, 0)]), ["new", "y1", "y2", "y3"]],
        ["a like not dated yet is newer than every dated one", nav.concat([item("u2", 0, 2), item("u1", 0, 1)]), ["u1", "u2", "n90", "n80", "n70"]],
        ["no place comes after the listed ones of its date", [item("set", 85, 0)].concat(synced), ["y1", "y2", "y3", "set"]],
    ];
    for (const [why, list, want] of cases)
        assert.deepStrictEqual(order(list), want, why);
}

// a heart set in the app is one event with an "id"; what a sync brings comes with "ids"
{
    const cases = [
        [{ kind: "track", id: "a", favorite: true }, true],
        [{ kind: "track", ids: ["a"], favorite: true }, false],
        [{ kind: "track", id: "a", favorite: false }, false],
        [{ kind: "track", id: "a", rating: 4 }, false],
    ];
    for (const [event, want] of cases)
        assert.strictEqual(C.heartedHere(event), want, JSON.stringify(event));
}

// the shelves whose content is all the online service's carry its badge
{
    const shelf = (type, options) => ({ type, options: options ?? {} });
    const online = id => id === "yt";
    const cases = [
        [shelf("serviceShelf", { shelf: "mixes", source: "" }), true],
        [shelf("recommendation", { source: "yt", feed: "f" }), true],
        [shelf("suggested", { shelf: "newReleases" }), true],
        [shelf("suggested", { shelf: "discover" }), false],
        [shelf("suggested", { shelf: "because" }), false],
        [shelf("library", { source: "yt" }), true],
        [shelf("library", { source: "nav" }), false],
        [shelf("playlist", { source: "yt:PL1" }), true],
        [shelf("playlist", { source: ":own" }), false],
        [shelf("artist", { source: "yt:UC1" }), true],
        [shelf("mostPlayed"), false],
    ];
    for (const [s, want] of cases)
        assert.strictEqual(C.onlyFromService(s, online), want, s.type + " " + JSON.stringify(s.options));
}
