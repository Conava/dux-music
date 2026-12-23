.pragma library

// What a late or failed reply may still change. No QML here, so tests/replies.test.js runs it under node.

// Requests for one key can be answered out of order: each takes a ticket and hands it back with its reply.
function tickets() {
    return {
        "issued": {},
        "applied": {}
    };
}

function issue(t, key) {
    t.issued[key] = (t.issued[key] ?? 0) + 1;
    return t.issued[key];
}

function isLatest(t, key, ticket) {
    return t.issued[key] === ticket;
}

// Whether a reply is to be shown: not when a newer one already is, unless this one holds everything (whole) and
// the copy shown doesn't (heldWhole).
function apply(t, key, ticket, whole, heldWhole) {
    if (ticket > (t.applied[key] ?? 0)) {
        t.applied[key] = ticket;
        return true;
    }
    return whole && !heldWhole;
}

// Lookups asked once per id and cached, except failures: those wait until their library is retried.
function lookups() {
    return {
        "asked": {},
        "failed": {}
    };
}

// true the first time an id is asked for
function ask(l, id) {
    if (l.asked[id])
        return false;
    l.asked[id] = true;
    return true;
}

// whether the answer for item ({id, library}) is to be cached
function keep(l, item, failed) {
    if (failed)
        l.failed[item.id] = item;
    return !failed;
}

// the items of a library whose lookup failed, to be asked again
function retry(l, libraryId) {
    const out = Object.values(l.failed).filter(i => i.library === libraryId);
    for (const i of out)
        delete l.failed[i.id];
    return out;
}
