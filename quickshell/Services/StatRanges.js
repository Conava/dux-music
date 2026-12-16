.pragma library

// Who watches which statistics range (in days), and the answer held for each. A reply counts only for the newest
// ask of its own range.
//
// A ledger is {wants: {days: watchers}, answers: {days: answer}, stale: {days: true}, asked: {days: token}}.

function create() {
    return {
        "wants": {},
        "answers": {},
        "stale": {},
        "asked": {}
    };
}

// a range with a held answer is asked again when it is watched anew: the days have moved on, plays may have come in
function watch(l, days) {
    if (!(l.wants[days] > 0) && l.answers[days] !== undefined)
        l.stale[days] = true;
    l.wants[days] = (l.wants[days] ?? 0) + 1;
}

function unwatch(l, days) {
    if (!(l.wants[days] > 0))
        return;
    if (--l.wants[days] === 0)
        delete l.wants[days];
}

// the watched ranges, ascending
function wanted(l) {
    return Object.keys(l.wants).map(Number).sort((a, b) => a - b);
}

// the watched ranges that need a request now: no answer yet, or a stale one, and none already on its way
function due(l) {
    return wanted(l).filter(d => (l.answers[d] === undefined || l.stale[d] === true) && l.asked[d] === undefined);
}

function ask(l, days, token) {
    l.asked[days] = token;
}

// true when the reply is kept
function accept(l, days, token, answer) {
    if (l.asked[days] !== token)
        return false;
    delete l.asked[days];
    delete l.stale[days];
    l.answers[days] = answer;
    return true;
}

// a request that failed: the range can be asked again; a failure of an older ask changes nothing
function fail(l, days, token) {
    if (l.asked[days] === token)
        delete l.asked[days];
}

// a play came in: every held answer is out of date, and what is on its way started before it
function invalidate(l) {
    for (const d of Object.keys(l.answers))
        l.stale[d] = true;
    l.asked = {};
}

// the history is gone: every held answer and watched range shows `empty(days)` at once and is asked again
function clear(l, empty) {
    const ranges = new Set(Object.keys(l.answers).map(Number).concat(wanted(l)));
    for (const d of ranges) {
        l.answers[d] = empty(d);
        l.stale[d] = true;
    }
    l.asked = {};
}
