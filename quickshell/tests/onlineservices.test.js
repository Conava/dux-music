// node quickshell/tests/onlineservices.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/OnlineServices.js"), "utf8").replace(".pragma library", "");
const O = new Function(source + "; return { running, isOff, changes, anyRunning };")();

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
    for (const memory of [{}, { "settings": "all", "providers": 3, "accounts": null }, { "settings": ["gapless", "__proto__"], "providers": ["nope", "server"], "accounts": ["lastfm", "constructor"] }]) {
        const on = O.changes(quiet, true, memory);
        assert.deepStrictEqual(Object.keys(on.settings), [], JSON.stringify(memory));
        assert.deepStrictEqual(Object.keys(on.accounts), [], JSON.stringify(memory));
        assert.deepStrictEqual(Object.keys(on.providers ?? {}), [], JSON.stringify(memory));
    }
}

console.log("onlineservices.test.js: ok");
