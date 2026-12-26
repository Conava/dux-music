.pragma library

// What the popup under a search field offers, and how the keyboard moves through it.

const maxRows = 8;

// a text that is one web address: it is opened, not searched for
function isLink(text) {
    return /^https?:\/\/\S+$/i.test((text ?? "").trim());
}

// recent, own and online are lists of texts; an empty field shows the recent ones, typing the suggestions
function rows(text, recent, own, online) {
    const query = (text ?? "").trim();
    if (query === "")
        return recent.map(t => ({
                    "kind": "recent",
                    "text": t,
                    "icon": "history"
                }));
    if (query.length < 2 || isLink(query))
        return [];
    const seen = {};
    seen[query.toLowerCase()] = true;
    const out = [];
    for (const [kind, list] of [["own", own], ["online", online]]) {
        for (const t of list) {
            const key = t.toLowerCase();
            if (seen[key] || out.length >= maxRows)
                continue;
            seen[key] = true;
            out.push({
                "kind": kind,
                "text": t,
                "icon": "search"
            });
        }
    }
    return out;
}

// the highlighted row after delta; -1 is the field itself
function step(index, delta, count) {
    return Math.max(-1, Math.min(count - 1, Math.min(index, count - 1) + delta));
}

function keeps(text) {
    const query = (text ?? "").trim();
    return query.length >= 2 && !isLink(query);
}

// the one row for a pasted link; reply is the daemon's answer, null while it is out
function openRow(reply) {
    const icons = {
        "track": "music_note",
        "album": "album",
        "artist": "artist",
        "playlist": "queue_music"
    };
    const state = reply === null ? "loading" : reply.code ? reply.code : reply.error ? "failed" : "ready";
    const row = {
        "kind": "link",
        "icon": icons[reply?.kind] ?? "link",
        "state": state
    };
    if (state === "ready") {
        row.type = reply.kind;
        row.title = reply.title ?? "";
        row.artist = reply.artist ?? "";
    }
    return row;
}
