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
// after the draw comes last.
function sample(items, draw, dateOf) {
    const late = t => (dateOf ? dateOf(t) : t.favoritedAt ?? 0) * 1000 > draw.at;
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

// What a press of the button waits for. A hold belongs to its generation, so one released late doesn't count down
// the next run.
function newRun() {
    return {
        "generation": 0,
        "pending": 0,
        "failed": false
    };
}

// done(ok), counting once; true when it ended the run with something failed
function hold(run) {
    const generation = run.generation;
    run.pending++;
    let held = true;
    return ok => {
        if (!held || generation !== run.generation)
            return false;
        held = false;
        run.failed = run.failed || ok === false;
        return --run.pending === 0 && run.failed;
    };
}

// gives up on everything waited for
function drop(run) {
    run.generation++;
    run.pending = 0;
    run.failed = false;
}
