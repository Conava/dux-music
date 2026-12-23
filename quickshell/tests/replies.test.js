// node quickshell/tests/replies.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Replies.js"), "utf8").replace(".pragma library", "");
const R = new Function(source + "; return { tickets, issue, isLatest, apply, lookups, ask, keep, retry };")();

// tickets: replies of requests for one key arrive in any order. [ask order answered, reply is whole, copy held is
// whole] -> applied
const cases = {
    "replies in order both apply": [[1, true, false, true], [2, true, true, true]],
    "an older reply doesn't overwrite a newer one": [[2, true, false, true], [1, true, true, false]],
    "an older whole list completes a newer first page": [[2, false, false, true], [1, true, false, true]],
    "an older first page changes nothing after a newer one": [[2, false, false, true], [1, false, false, false]]
};
for (const [name, steps] of Object.entries(cases)) {
    const t = R.tickets();
    const issued = [R.issue(t, "p"), R.issue(t, "p")];
    for (const [n, whole, held, wanted] of steps)
        assert.strictEqual(R.apply(t, "p", issued[n - 1], whole, held), wanted, `${name}: reply ${n}`);
}
{
    const t = R.tickets();
    const first = R.issue(t, "p");
    const other = R.issue(t, "q");
    assert.strictEqual(R.isLatest(t, "p", first), true, "another key's request doesn't replace it");
    const second = R.issue(t, "p");
    assert.strictEqual(R.isLatest(t, "p", first), false);
    assert.strictEqual(R.isLatest(t, "p", second), true);
    assert.strictEqual(R.apply(t, "q", other, false, false), true, "keys don't order each other");
}

// lookups: an answer is kept, a failure isn't and is asked again only when its library is retried
{
    const l = R.lookups();
    const a = { "id": "a:1", "library": "a" };
    const b = { "id": "b:1", "library": "b" };
    assert.strictEqual(R.ask(l, a.id), true);
    assert.strictEqual(R.ask(l, a.id), false, "asked once");
    R.ask(l, b.id);
    assert.strictEqual(R.keep(l, a, true), false, "a failure isn't cached");
    R.keep(l, b, true);
    assert.strictEqual(R.ask(l, a.id), false, "a failure isn't asked again by the next binding");
    assert.deepStrictEqual(R.retry(l, "a"), [a]);
    assert.deepStrictEqual(R.retry(l, "a"), [], "retried once");
    assert.strictEqual(R.keep(l, a, false), true, "an answer is cached");
    assert.deepStrictEqual(R.retry(l, "b"), [b], "another library keeps its own");
}
console.log("replies ok");
