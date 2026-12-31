.pragma library

// What a refresh changes of what the shelves show.

// a service's shelf that fits a row has nothing else to show
const rowLimit = 12;

// FNV-1a with a last mix, so that near ids don't stand together
function hash(seed, text) {
    let h = (0x811c9dc5 ^ seed) >>> 0;
    for (let i = 0; i < text.length; i++)
        h = Math.imul(h ^ text.charCodeAt(i), 0x01000193);
    h = Math.imul(h ^ (h >>> 16), 0x85ebca6b);
    h = Math.imul(h ^ (h >>> 13), 0xc2b2ae35);
    return (h ^ (h >>> 16)) >>> 0;
}

function shuffled(list, seed, keyOf) {
    return list.map((v, i) => [hash(seed, keyOf(v)), i, v]).sort((a, b) => a[0] - b[0] || a[1] - b[1]).map(r => r[2]);
}

// The favorites in the order of a draw {seed, at}. Each keeps its place whatever else comes or goes; one hearted
// here after the draw comes last. hereAt(item) is when that was in unix seconds, 0 if not: a sync's likes take
// part whatever their date.
function sample(items, draw, hereAt) {
    const late = t => hereAt(t) * 1000 > draw.at;
    return shuffled(items.filter(t => !late(t)), draw.seed, t => t.library + "\n" + t.id).concat(items.filter(late));
}

// The entries [{type, item}] of a service's shelf after a refresh drew seed; 0 is none.
function vary(entries, shelf, seed) {
    // a chart is ranked
    if (!seed || shelf === "trending")
        return entries;
    if (shelf === "mixes" || shelf === "discover")
        return shuffled(entries, seed, e => e.item.id);
    if (entries.length <= rowLimit)
        return entries;
    const from = 1 + hash(seed, shelf) % (entries.length - 1);
    return entries.slice(from).concat(entries.slice(0, from));
}

// What a press of a page's button waits for, by page. A run is its own object, so a hold released late counts
// down no later run.
const holdLimit = 20000;

function newRuns() {
    return {};
}

function begin(runs, page, now) {
    const run = {
        "pending": 0,
        "failed": false,
        "until": now + holdLimit
    };
    runs[page] = run;
    return run;
}

// done(ok), counting once; true when it ended the run with something failed
function hold(runs, page, run) {
    run.pending++;
    let held = true;
    return ok => {
        if (!held || runs[page] !== run)
            return false;
        held = false;
        run.failed = run.failed || ok === false;
        if (--run.pending > 0)
            return false;
        delete runs[page];
        return run.failed;
    };
}

// gives up on the runs past their limit; true when one of them had something failed
function expire(runs, now) {
    let failed = false;
    for (const page in runs) {
        if (runs[page].until > now)
            continue;
        failed = failed || runs[page].failed;
        delete runs[page];
    }
    return failed;
}

// when the next run is given up on, 0 with none
function deadline(runs) {
    let next = 0;
    for (const page in runs)
        next = next === 0 ? runs[page].until : Math.min(next, runs[page].until);
    return next;
}
