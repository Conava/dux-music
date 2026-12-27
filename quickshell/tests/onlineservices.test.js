// node quickshell/tests/onlineservices.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/OnlineServices.js"), "utf8").replace(".pragma library", "");
const O = new Function(source + "; return { running, isOff, changes, anyRunning, serviceNames };")();

const provider = (id, enabled) => ({ "id": id, "enabled": enabled });
const state = more => Object.assign({
    "settings": { "lyrics": true, "artistInfoOnline": true, "similarArtistsOnline": true, "onlineSearch": true, "discordPresence": false, "reportPlays": false, "gapless": true },
    "providers": [provider("server", true), provider("lrclib", true), provider("other", false)],
    "scrobble": { "listenbrainz": { "connected": true, "enabled": true }, "lastfm": { "connected": false, "enabled": true } }
}, more);

// only what this daemon has and what is on counts; a library's own lyrics and an account nobody signed in to don't
{
    assert.deepStrictEqual(O.running(state()), { "settings": ["artistInfoOnline", "similarArtistsOnline", "onlineSearch"], "providers": ["lrclib"], "accounts": ["listenbrainz"] });
    assert.deepStrictEqual(O.running(state({ "settings": {} })).settings, [], "an older daemon has none of the switches");
    assert.deepStrictEqual(O.running(state({ "settings": { "lyrics": false } })).providers, [], "lyrics off asks no provider");
}

// applies what changes() says, as the daemon would
function apply(s, c) {
    return {
        "settings": Object.assign({}, s.settings, c.settings),
        "providers": s.providers.map(p => c.providers === null ? p : provider(p.id, p.id in c.providers ? c.providers[p.id] : p.enabled)),
        "scrobble": Object.assign({}, s.scrobble, ...Object.keys(c.accounts).map(id => ({ [id]: Object.assign({}, s.scrobble[id], { "enabled": c.accounts[id] }) })))
    };
}

// one switch turns all of it off, and on again only what was on before
{
    const before = state();
    const off = O.changes(before, false, null);
    assert.deepStrictEqual(off.memory, O.running(before));
    const quiet = apply(before, off);
    assert.strictEqual(O.anyRunning(quiet), false);
    assert.strictEqual(quiet.settings.lyrics, true, "lyrics files still show");
    assert.strictEqual(quiet.providers[0].enabled, true, "a library's own lyrics stay");
    assert.strictEqual(O.isOff(quiet, off.memory), true);

    const on = O.changes(quiet, true, off.memory);
    assert.strictEqual(on.memory, null);
    assert.deepStrictEqual(apply(quiet, on), before);
}

// off twice keeps what the first time turned off, with what was turned on in between
{
    const before = state();
    const off = O.changes(before, false, null);
    const between = apply(before, off);
    between.settings.discordPresence = true;
    const again = O.changes(between, false, off.memory);
    const quiet = apply(between, again);
    assert.strictEqual(O.anyRunning(quiet), false);
    const on = apply(quiet, O.changes(quiet, true, again.memory));
    assert.deepStrictEqual(on, apply(before, { "settings": { "discordPresence": true }, "providers": null, "accounts": {} }));
}

// with nothing remembered, on turns the defaults on: and no account
{
    const fresh = state();
    fresh.settings.discoverAllSources = true;
    const quiet = apply(fresh, O.changes(fresh, false, null));
    assert.strictEqual(quiet.settings.discoverAllSources, false, "looking music up for all sources is online too");
    for (const memory of [null, {}, { "settings": [], "providers": [], "accounts": [] }, { "settings": "all", "providers": 3 }]) {
        const on = O.changes(quiet, true, memory);
        assert.deepStrictEqual(Object.keys(on.settings), ["artistInfoOnline", "similarArtistsOnline", "discoverAllSources", "onlineSearch", "discordPresence"], JSON.stringify(memory));
        assert.deepStrictEqual(on.providers, { "lrclib": true, "other": true }, JSON.stringify(memory));
        assert.deepStrictEqual(on.accounts, {}, JSON.stringify(memory));
    }
}

// the names in the artist info description, fanart.tv only with a key
{
    const info = hasKey => [{ "name": "MusicBrainz" }, { "name": "Wikidata, Wikipedia and Wikimedia Commons" }, { "name": "fanart.tv", "needsKey": true, "hasKey": hasKey }];
    assert.deepStrictEqual(O.serviceNames(info(false)), ["MusicBrainz", "Wikidata", "Wikipedia", "Wikimedia Commons"]);
    assert.deepStrictEqual(O.serviceNames(info(true)).slice(-2), ["Wikimedia Commons", "fanart.tv"]);
}

// the switch never says off while something still asks: a service turned on elsewhere brings it back
{
    const before = state();
    const off = O.changes(before, false, null);
    const again = apply(before, off);
    again.settings.discordPresence = true;
    assert.strictEqual(O.isOff(again, off.memory), false);
    // each turned off by hand: the rows stay usable
    assert.strictEqual(O.isOff(apply(before, off), null), false);
}

// a memory from a damaged state file turns on nothing it shouldn't
{
    const quiet = apply(state(), O.changes(state(), false, null));
    for (const memory of [{ "settings": ["gapless", "__proto__"], "providers": ["nope", "server"], "accounts": ["lastfm", "constructor"] }]) {
        const on = O.changes(quiet, true, memory);
        assert.deepStrictEqual(Object.keys(on.settings), [], JSON.stringify(memory));
        assert.deepStrictEqual(Object.keys(on.accounts), [], JSON.stringify(memory));
        assert.deepStrictEqual(Object.keys(on.providers ?? {}), [], JSON.stringify(memory));
    }
}

// skipping parts without music asks SponsorBlock: the switch for all turns it off and back, a fresh start leaves it off
{
    const before = state();
    before.settings.skipNonMusic = true;
    const off = O.changes(before, false, null);
    assert.strictEqual(off.settings.skipNonMusic, false);
    const quiet = apply(before, off);
    assert.strictEqual(O.changes(quiet, true, off.memory).settings.skipNonMusic, true);
    assert.strictEqual("skipNonMusic" in O.changes(quiet, true, null).settings, false);
}

// reporting plays goes off with the switch for all and comes back with it, never on by itself
{
    const before = state();
    before.settings.reportPlays = true;
    const off = O.changes(before, false, null);
    assert.strictEqual(off.settings.reportPlays, false);
    const quiet = apply(before, off);
    assert.strictEqual(O.changes(quiet, true, off.memory).settings.reportPlays, true);
    assert.strictEqual("reportPlays" in O.changes(quiet, true, null).settings, false);
}

console.log("onlineservices.test.js: ok");
