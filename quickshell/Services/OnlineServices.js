.pragma library

// The services the app asks or tells things besides the libraries' own servers, and the one switch for all of them.
// state: {settings, providers: [{id, enabled}], scrobble: {listenbrainz, lastfm}} as the daemon reports them. What was
// on is {settings: [key], providers: [id], accounts: [id]}.

const switches = ["artistInfoOnline", "similarArtistsOnline", "onlineSearch", "checkNewReleases", "discordPresence", "reportPlays"];
const accounts = ["listenbrainz", "lastfm"];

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

// memory is what the switch turned off, null when it wasn't used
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
        return {
            "settings": setTo(was.settings, false),
            "providers": was.providers.length > 0 ? setTo(was.providers, false) : null,
            "accounts": setTo(was.accounts, false),
            "memory": was
        };
    }
    const providers = state.providers.filter(p => askable(p) && listed(memory, "providers").indexOf(p.id) >= 0).map(p => p.id);
    return {
        "settings": setTo(switches.filter(key => key in state.settings && listed(memory, "settings").indexOf(key) >= 0), true),
        "providers": providers.length > 0 ? setTo(providers, true) : null,
        "accounts": setTo(accounts.filter(id => state.scrobble[id]?.connected === true && listed(memory, "accounts").indexOf(id) >= 0), true),
        "memory": null
    };
}
