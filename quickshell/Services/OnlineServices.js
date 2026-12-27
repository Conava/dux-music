.pragma library

// The services the app asks or tells things besides the libraries' own servers, and the one switch for all of them.
// state: {settings, providers: [{id, enabled}], scrobble: {listenbrainz, lastfm}} as the daemon reports them. What was
// on is {settings: [key], providers: [id], accounts: [id]}.

const switches = ["artistInfoOnline", "similarArtistsOnline", "discoverAllSources", "onlineSearch", "checkNewReleases", "discordPresence", "skipNonMusic", "reportPlays"];
const accounts = ["listenbrainz", "lastfm"];
// what a fresh installation has on, without Discord, which shows listening to others and is only switched on by
// itself or by the setup
const defaults = ["artistInfoOnline", "similarArtistsOnline", "discoverAllSources", "onlineSearch", "checkNewReleases"];

function askable(provider) {
    return provider.id !== "server";
}

function running(state) {
    return {
        "settings": switches.filter(key => state.settings[key] === true),
        "providers": state.settings.lyrics === false ? [] : state.providers.filter(p => askable(p) && p.enabled).map(p => p.id),
        "accounts": accounts.filter(id => state.scrobble[id]?.connected === true && state.scrobble[id].enabled === true)
    };
}

function anyRunning(state) {
    const on = running(state);
    return on.settings.length + on.providers.length + on.accounts.length > 0;
}

// the services artist info asks: a provider may name several, one that needs a key is asked only with it
function serviceNames(providers) {
    const names = [];
    for (const p of providers) {
        if (!p.needsKey || p.hasKey)
            names.push(...p.name.split(/, | and /));
    }
    return names;
}

// whether the switch turned everything off; memory is what it turned off, null when it wasn't used
function isOff(state, memory) {
    return memory !== null && !anyRunning(state);
}

function listed(memory, key) {
    return Array.isArray(memory?.[key]) ? memory[key] : [];
}

function setTo(ids, value) {
    const out = {};
    for (const id of ids)
        out[id] = value;
    return out;
}

// What to change for the switch: {settings: {key: value}, providers: {id: enabled} or null, accounts: {id: enabled},
// memory}
function changes(state, on, memory) {
    if (!on) {
        const was = running(state);
        // off twice keeps what the first time turned off
        const keep = key => was[key].concat(listed(memory, key).filter(id => was[key].indexOf(id) < 0));
        return {
            "settings": setTo(was.settings, false),
            "providers": was.providers.length > 0 ? setTo(was.providers, false) : null,
            "accounts": setTo(was.accounts, false),
            "memory": {
                "settings": keep("settings"),
                "providers": keep("providers"),
                "accounts": keep("accounts")
            }
        };
    }
    const fresh = ["settings", "providers", "accounts"].every(key => listed(memory, key).length === 0);
    const settings = fresh ? defaults : listed(memory, "settings");
    const providers = state.providers.filter(p => askable(p) && (fresh || listed(memory, "providers").indexOf(p.id) >= 0)).map(p => p.id);
    return {
        "settings": setTo(switches.filter(key => key in state.settings && settings.indexOf(key) >= 0), true),
        "providers": providers.length > 0 ? setTo(providers, true) : null,
        "accounts": setTo(accounts.filter(id => state.scrobble[id]?.connected === true && listed(memory, "accounts").indexOf(id) >= 0), true),
        "memory": null
    };
}
