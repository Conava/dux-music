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

// Lookups asked once per id and cached, except failures: those are asked again when a view asks for them a while
// later, or when their library is retried.
const askAgainAfter = 60000;

function lookups() {
    return {
        "asked": {},
        "failed": {}
    };
}

// true the first time an id is asked for, and again a while after it failed; now is in ms
function ask(l, id, now) {
    const failed = l.failed[id];
    if (l.asked[id] && !(failed && now - failed.at >= askAgainAfter))
        return false;
    l.asked[id] = true;
    delete l.failed[id];
    return true;
}

// whether the answer for item ({id, library}) is to be cached
function keep(l, item, failed, now) {
    if (failed)
        l.failed[item.id] = {
            "item": item,
            "at": now
        };
    return !failed;
}

// The answers without the empty ones, whose ids may be asked again; answers itself when none is empty.
function forgetEmpty(l, answers) {
    const empty = Object.keys(answers).filter(id => answers[id] === "");
    if (empty.length === 0)
        return answers;
    const out = Object.assign({}, answers);
    for (const id of empty) {
        delete out[id];
        delete l.asked[id];
    }
    return out;
}

// the items of a library whose lookup failed, to be asked again
function retry(l, libraryId) {
    const out = Object.values(l.failed).map(f => f.item).filter(i => i.library === libraryId);
    for (const i of out)
        delete l.failed[i.id];
    return out;
}
