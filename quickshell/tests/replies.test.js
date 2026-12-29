// node quickshell/tests/replies.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Services/Replies.js"), "utf8").replace(".pragma library", "");
const R = new Function(source + "; return { tickets, issue, isLatest, apply, lookups, ask, keep, retry, forgetEmpty };")();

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

// lookups: an answer is kept, a failure isn't and is asked again when a view asks a minute later or its library is
// retried
{
    const l = R.lookups();
    const a = { "id": "a:1", "library": "a" };
    const b = { "id": "b:1", "library": "b" };
    assert.strictEqual(R.ask(l, a.id, 0), true);
    assert.strictEqual(R.ask(l, a.id, 90000), false, "asked once while the answer is out");
    R.ask(l, b.id, 0);
    assert.strictEqual(R.keep(l, a, true, 1000), false, "a failure isn't cached");
    R.keep(l, b, true, 1000);
    assert.strictEqual(R.ask(l, a.id, 60999), false, "a failure isn't asked again by the next binding");
    assert.deepStrictEqual(R.retry(l, "a"), [a]);
    assert.deepStrictEqual(R.retry(l, "a"), [], "retried once");
    assert.strictEqual(R.keep(l, a, false, 2000), true, "an answer is cached");
    assert.strictEqual(R.ask(l, a.id, 900000), false, "and never asked again");

    assert.strictEqual(R.ask(l, b.id, 61000), true, "a minute after the failure a view asks again");
    assert.strictEqual(R.ask(l, b.id, 200000), false, "once, while that is out");
    assert.deepStrictEqual(R.retry(l, "b"), [], "it is out already");
    R.keep(l, b, true, 70000);
    assert.strictEqual(R.ask(l, b.id, 129999), false);
    assert.strictEqual(R.ask(l, b.id, 130000), true);
}
// artists found to have no picture are asked again once that may have changed
{
    const l = R.lookups();
    R.ask(l, "a:1", 0);
    R.ask(l, "a:2", 0);
    const held = { "a:1": "file:///one.jpg", "a:2": "" };
    const left = R.forgetEmpty(l, held);
    assert.deepStrictEqual(left, { "a:1": "file:///one.jpg" });
    assert.strictEqual(R.ask(l, "a:2", 1), true);
    assert.strictEqual(R.ask(l, "a:1", 1), false, "a picture stays");
    assert.strictEqual(R.forgetEmpty(l, left), left, "nothing to forget changes nothing");
}
console.log("replies ok");
