// node quickshell/tests/pickgate.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/PickGate.js"), "utf8").replace(".pragma library", "");
const G = new Function(source + "; return { create, command, pick, picking, isCurrent, sent, staleStatus, acceptQueue, end };")();

const sleepOf = s => s?.mode ?? "off";
const contextOf = o => ({ "type": o.kind, "id": o.id === undefined ? "" : o.library + ":" + o.id });
const t = id => ({ "library": "L", "id": id });
const status = (id, over) => Object.assign({ "state": "playing", "track": id ? t(id) : null, "index": 0, "loading": false }, over);
const queue = (kind, id, ids, index) => ({ "origin": { "kind": kind, "library": "L", "id": id }, "items": ids.map(i => ({ "track": t(i) })), "index": index });

// Each case is a list of steps over named commands:
//   ["pick", name, ctx, trackKey]  ["cmd", name, want, trackKey?]  ["sent", name]
//   ["status", status, staleWanted]  ["queue", queue, acceptedWanted]
//   ["end", name, failed, wanted]: wanted is null or {status, queue}   ["current", name, wanted]
const cases = {
    "a pick of a known track holds back the old track's status and takes its own": [
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"], ["sent", "a"],
        ["status", status("o1"), true],
        ["status", status("a1", { "loading": true }), false],
        ["end", "a", false, { "status": true, "queue": false }]
    ],
    "the pick's own queue is shown once sent, another context's never": [
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"],
        ["queue", queue("album", "A", ["a1", "a2"], 0), false],
        ["sent", "a"],
        ["queue", queue("album", "A", ["a1", "a2"], 0), true],
        ["queue", queue("album", "O", ["o1", "o2"], 0), false],
        ["end", "a", false, { "status": false, "queue": true }]
    ],
    "replaying the album whose first track plays still shows its queue": [
        ["pick", "a", { "type": "album", "id": "L:O" }, "L:o1"], ["sent", "a"],
        ["queue", queue("album", "O", ["o1", "o2"], 0), true],
        ["queue", queue("album", "O", ["o1", "o2"], 1), false],
        ["status", status("o1", { "loading": true }), false]
    ],
    "a pick that doesn't know its track waits for the daemon to load another": [
        ["pick", "a", { "type": "playlist", "id": "L:P" }, ""],
        ["status", status("o2", { "loading": true }), true],
        ["sent", "a"],
        ["status", status("o1"), true],
        ["status", status("o2"), true],
        ["queue", queue("playlist", "P", ["x1", "x2"], 1), true],
        ["status", status("x2", { "loading": true, "index": 1 }), false],
        ["status", status("o2", { "index": 1 }), true]
    ],
    "a second pick of an unknown track keeps the old track out": [
        ["pick", "a", { "type": "album", "id": "L:A" }, ""], ["sent", "a"],
        ["pick", "b", { "type": "album", "id": "L:B" }, ""], ["sent", "b"],
        ["status", status("o1"), true],
        ["status", status("b1", { "loading": true }), false],
        ["end", "a", false, null],
        ["end", "b", false, { "status": true, "queue": false }]
    ],
    "a late answer of a replaced pick is not current": [
        ["pick", "a", { "type": "album", "id": "L:A" }, ""],
        ["current", "a", true],
        ["pick", "b", { "type": "album", "id": "L:B" }, ""],
        ["current", "a", false], ["current", "b", true],
        ["end", "a", true, null],
        ["current", "b", true],
        ["end", "b", false, { "status": false, "queue": false }]
    ],
    "next before a pick doesn't keep expecting its index": [
        ["cmd", "next", { "index": 1 }],
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"], ["sent", "a"],
        ["status", status("a1", { "index": 0, "loading": true }), false],
        ["end", "next", false, null],
        ["end", "a", false, { "status": false, "queue": false }]
    ],
    "next while a pick loads expects the next entry's track, not the pick's": [
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"], ["sent", "a"],
        ["cmd", "next", { "index": 1 }, "L:a2"],
        ["status", status("a1", { "index": 0, "loading": true }), true],
        ["status", status("a2", { "index": 1, "loading": true }), false]
    ],
    "pause before a pick doesn't keep expecting paused": [
        ["cmd", "pause", { "state": "paused" }],
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"], ["sent", "a"],
        ["status", status("a1", { "state": "playing", "loading": true }), false]
    ],
    "pause and next after a pick are expected next to it": [
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"], ["sent", "a"],
        ["cmd", "pause", { "state": "paused" }],
        ["status", status("a1", { "state": "playing" }), true],
        ["status", status("a1", { "state": "paused" }), false],
        ["cmd", "next", { "index": 1 }],
        ["queue", queue("album", "A", ["a1", "a2"], 0), false]
    ],
    "a failure is remembered while another command is on its way": [
        ["cmd", "seek", {}], ["cmd", "pause", { "state": "paused" }],
        ["end", "pause", true, null],
        ["end", "seek", false, { "status": true, "queue": true }],
        ["end", "seek", false, null]
    ],
    "a replaced pick's failure doesn't ask for a re-read": [
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"],
        ["pick", "b", { "type": "album", "id": "L:B" }, "L:b1"],
        ["end", "a", true, null],
        ["end", "b", false, { "status": false, "queue": false }]
    ],
    "a newer pick failing reads everything again while an older lookup is still open": [
        ["pick", "a", { "type": "album", "id": "L:A" }, ""],
        ["pick", "b", { "type": "album", "id": "L:B" }, "L:b1"], ["sent", "b"],
        ["end", "b", true, { "status": true, "queue": true }],
        ["end", "a", false, { "status": false, "queue": false }]
    ],
    "an unknown-track pick takes its own album's queue and refuses another's": [
        ["pick", "a", { "type": "album", "id": "L:A" }, ""], ["sent", "a"],
        ["queue", queue("album", "B", ["b1", "b2"], 0), false],
        ["queue", queue("album", "A", ["a1", "a2"], 0), true]
    ],
    "the last pick failing reads everything again": [
        ["pick", "a", { "type": "album", "id": "L:A" }, "L:a1"], ["sent", "a"],
        ["end", "a", true, { "status": true, "queue": true }]
    ],
    "events wait for a queue edit and nothing else holds them afterwards": [
        ["cmd", "move", { "index": 1 }],
        ["queue", queue("album", "O", ["o1", "o2"], 1), false],
        ["status", status("o1", { "index": 0 }), true],
        ["end", "move", false, { "status": true, "queue": true }],
        ["queue", queue("album", "O", ["o1", "o2"], 1), true]
    ],
    "replaying what plays shows the track once the daemon loads it": [
        ["pick", "a", { "type": "album", "id": "L:O" }, ""], ["sent", "a"],
        ["status", status("o1", { "position": 50 }), true],
        ["status", status("o1", { "loading": true }), false]
    ]
};

for (const [name, steps] of Object.entries(cases)) {
    const g = G.create();
    const ids = {};
    steps.forEach((step, n) => {
        const at = name + " (step " + (n + 1) + ": " + step[0] + ")";
        switch (step[0]) {
        case "pick":
            ids[step[1]] = G.pick(g, step[2], step[3]);
            break;
        case "cmd":
            ids[step[1]] = G.command(g, step[2], step[3]);
            break;
        case "sent":
            G.sent(g, ids[step[1]]);
            break;
        case "status":
            assert.strictEqual(G.staleStatus(g, step[1], sleepOf), step[2], at);
            break;
        case "queue":
            assert.strictEqual(G.acceptQueue(g, step[1], contextOf), !step[2] ? false : true, at);
            break;
        case "end":
            assert.deepStrictEqual(G.end(g, ids[step[1]], step[2]), step[3], at);
            break;
        case "current":
            assert.strictEqual(G.isCurrent(g, ids[step[1]]), step[2], at);
            break;
        }
    });
}

console.log("pickgate: ok (" + Object.keys(cases).length + " cases)");
