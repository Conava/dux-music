// node quickshell/tests/statranges.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/StatRanges.js"), "utf8").replace(".pragma library", "");
const R = new Function(source + "; return { create, watch, unwatch, wanted, due, ask, accept, invalidate, clear, fail };")();

const answer = (days, plays) => ({ "days": days, "plays": plays });

// each case is a list of steps over one ledger; ["due", wanted ranges] checks what needs asking now
const cases = {
    "nothing is asked while nobody watches": [
        ["due", []],
        ["invalidate"],
        ["due", []]
    ],
    "a watched range is asked once, however many watch it": [
        ["watch", 7], ["watch", 7], ["due", [7]],
        ["ask", 7, "a"], ["due", []]
    ],
    "an answer is held while watched and not asked for again": [
        ["watch", 7], ["watch", 7], ["ask", 7, "a"], ["accept", 7, "a", 3, true],
        ["due", []], ["unwatch", 7], ["due", []]
    ],
    "a range watched again shows its held answer and is asked again": [
        ["watch", 7], ["ask", 7, "a"], ["accept", 7, "a", 3, true],
        ["unwatch", 7], ["due", []], ["wanted", []],
        ["watch", 7], ["held", 7, 3], ["due", [7]]
    ],
    "a play makes every watched range asked again, with the held answer shown meanwhile": [
        ["watch", 7], ["watch", 30],
        ["ask", 7, "a"], ["accept", 7, "a", 3, true],
        ["ask", 30, "b"], ["accept", 30, "b", 9, true],
        ["invalidate"], ["due", [7, 30]], ["held", 7, 3], ["held", 30, 9]
    ],
    "a late answer for an older ask of the same range is dropped": [
        ["watch", 7], ["ask", 7, "old"], ["invalidate"], ["ask", 7, "new"],
        ["accept", 7, "old", 1, false], ["held", 7, undefined],
        ["accept", 7, "new", 5, true], ["held", 7, 5]
    ],
    "an answer for another range never replaces the shown one": [
        ["watch", 7], ["watch", 30],
        ["ask", 7, "a"], ["ask", 30, "b"],
        ["accept", 30, "b", 9, true], ["held", 7, undefined], ["held", 30, 9],
        ["accept", 7, "a", 3, true], ["held", 7, 3], ["held", 30, 9]
    ],
    "an answer for a range nobody watches any more is still kept": [
        ["watch", 30], ["ask", 30, "b"], ["unwatch", 30], ["accept", 30, "b", 9, true], ["held", 30, 9]
    ],
    "clearing empties every held answer at once and asks the watched ranges again": [
        ["watch", 7], ["ask", 7, "a"], ["accept", 7, "a", 3, true],
        ["clear"], ["held", 7, 0], ["due", [7]]
    ],
    "a failed ask makes the range due again": [
        ["watch", 7], ["ask", 7, "a"], ["due", []], ["fail", 7, "a"], ["due", [7]]
    ],
    "a late failure of an old ask leaves the newer ask in place": [
        ["watch", 7], ["ask", 7, "old"], ["invalidate"], ["ask", 7, "new"],
        ["fail", 7, "old"], ["due", []], ["accept", 7, "new", 5, true], ["held", 7, 5]
    ],
    "unwatching more often than watching keeps the count at zero": [
        ["unwatch", 7], ["watch", 7], ["due", [7]], ["unwatch", 7], ["due", []]
    ]
};

for (const [name, steps] of Object.entries(cases)) {
    const l = R.create();
    for (const [op, ...args] of steps) {
        switch (op) {
        case "watch": R.watch(l, args[0]); break;
        case "unwatch": R.unwatch(l, args[0]); break;
        case "ask": R.ask(l, args[0], args[1]); break;
        case "accept": assert.strictEqual(R.accept(l, args[0], args[1], answer(args[0], args[2])), args[3], name + ": accept"); break;
        case "fail": R.fail(l, args[0], args[1]); break;
        case "invalidate": R.invalidate(l); break;
        case "clear": R.clear(l, d => answer(d, 0)); break;
        case "due": assert.deepStrictEqual(R.due(l), args[0], name + ": due"); break;
        case "wanted": assert.deepStrictEqual(R.wanted(l), args[0], name + ": wanted"); break;
        case "held": assert.strictEqual(l.answers[args[0]]?.plays, args[1], name + ": held " + args[0]); break;
        }
    }
}
console.log("statranges: ok");
