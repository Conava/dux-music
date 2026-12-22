// node quickshell/tests/signin.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/SignIn.js"), "utf8").replace(".pragma library", "");
const S = new Function(source + "; return { next, polls, words, command };")();

const waiting = { phase: "waiting", open: false, ticket: "", account: "", code: "" };
const at = patch => Object.assign({}, waiting, patch);
const signed = at({ phase: "signedIn", open: true, ticket: "t1", account: "Mara" });

// next: what a state reply turns the sign-in into
for (const [name, before, reply, want] of [
    ["the window is open", waiting, { state: "waiting", windowOpen: true }, at({ open: true })],
    ["closed after the login while the service can't answer", at({ open: true }), { state: "waiting", windowOpen: false }, waiting],
    ["signed in with the window still open", at({ open: true }), { state: "signedIn", windowOpen: true, ticket: "t1", account: "Mara" }, signed],
    ["the window closed afterwards, its ticket already taken", signed, { state: "signedIn", windowOpen: false, account: "Mara" }, Object.assign({}, signed, { open: false })],
    ["signed in too long ago to have a ticket", waiting, { state: "signedIn", windowOpen: false, account: "Mara" }, at({ phase: "failed", code: "signInExpired" })],
    ["closed without signing in", at({ open: true }), { state: "closed", windowOpen: false }, at({ phase: "closed" })],
    ["timed out", at({ open: true }), { state: "timedOut", windowOpen: false }, at({ phase: "timedOut" })],
    ["unreadable cookies", at({ open: true }), { state: "failed", windowOpen: false, errorCode: "browserUnreadable" }, at({ phase: "failed", code: "browserUnreadable" })],
    ["a sign-in the player no longer knows", at({ open: true }), { error: "gone", code: "sessionNotFound" }, at({ phase: "failed", code: "signInExpired" })],
    ["a reply that didn't come", at({ open: true }), { error: "slow", code: "daemonTimeout" }, at({ open: true })],
    ["the player forgot a finished sign-in", signed, { error: "gone", code: "sessionNotFound" }, Object.assign({}, signed, { open: false })]
])
    assert.deepStrictEqual(S.next(before, reply), want, name);

// polls: asked while something can still change
for (const [name, state, want] of [
    ["waiting", waiting, true],
    ["signed in, window open", signed, true],
    ["signed in, window closed", Object.assign({}, signed, { open: false }), false],
    ["timed out", at({ phase: "timedOut" }), false],
    ["failed", at({ phase: "failed" }), false]
])
    assert.strictEqual(S.polls(state), want, name);

// words: a shell line split between its arguments, each as written
for (const [line, want] of [
    ["zen-browser --no-remote --profile /a/b", ["zen-browser", "--no-remote", "--profile", "/a/b"]],
    ["firefox --profile '/home/a b/p' x", ["firefox", "--profile", "'/home/a b/p'", "x"]],
    ["chromium '--user-data-dir=/a/it'\\''s here' u", ["chromium", "'--user-data-dir=/a/it'\\''s here'", "u"]],
    ["run \\\\'a b' ''", ["run", "\\\\'a b'", "''"]],
    ["", []]
])
    assert.deepStrictEqual(S.words(line), want, line);

// command: the chosen browser's, else the default's, else the first
const commands = [
    { browser: "firefox", source: "system", command: "a", default: false },
    { browser: "zen", source: "system", command: "b", default: true },
    { browser: "zen", source: "flathub", command: "c", default: false }
];
for (const [name, list, key, want] of [
    ["chosen", commands, "zen\nflathub", "c"],
    ["nothing chosen", commands, "", "b"],
    ["chosen one gone", commands, "opera\nsystem", "b"],
    ["no default", [commands[0], commands[2]], "", "a"],
    ["none yet", [], "", null]
])
    assert.strictEqual(S.command(list, key)?.command ?? null, want, name);

console.log("signin ok");
