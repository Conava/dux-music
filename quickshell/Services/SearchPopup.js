.pragma library

// What the popup under a search field offers for a pasted link.
// a text that is one web address: it is opened, not searched for
function isLink(text) {
    return /^https?:\/\/\S+$/i.test((text ?? "").trim());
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
