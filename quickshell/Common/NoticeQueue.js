.pragma library

// Toasts that wait for the one on screen, so that a second message doesn't
// take the first away unread. No QML here, so tests/notice-queue.test.js runs
// it under node.

var max = 2;

// Whether a new message waits: an Undo is offered, or another text is still
// being read.
function waits(shown, text, reading, undoOffered) {
    return undoOffered || reading && text !== shown;
}

// waiting with entry added: the same text once, the newest kept. One with a
// button goes before those without, so it waits only for the message on screen,
// and is never pushed out or outdated: its button is the only way to what it offers.
function add(waiting, entry) {
    const all = waiting.filter(w => w.text !== entry.text).concat([entry]);
    return all.filter(w => w.label).concat(all.filter(w => !w.label).slice(-max));
}

// {entry, rest}: the next message to show, without those that waited longer
// than maxAge and are out of date. None while the one on screen is being read
// or offers an Undo, which, replaced, would let a held-back deletion through.
function next(waiting, now, maxAge, reading, undoOffered) {
    if (reading || undoOffered)
        return {
            "entry": null,
            "rest": waiting
        };
    const fresh = waiting.filter(w => w.label || now - w.at <= maxAge);
    return {
        "entry": fresh[0] ?? null,
        "rest": fresh.slice(1)
    };
}
