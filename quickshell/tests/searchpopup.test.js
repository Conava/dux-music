const assert = require("node:assert");
const fs = require("fs");
const path = require("path");

const src = fs.readFileSync(path.join(__dirname, "../Services/SearchPopup.js"), "utf8").replace(".pragma library", "");
const P = new Function(src + "; return { isLink, openRow };")();

// what counts as a pasted link
for (const t of ["https://youtu.be/dQw4w9WgXcQ", "  HTTP://music.youtube.com/playlist?list=PL1 \n", "https://example.com/x"])
    assert.strictEqual(P.isLink(t), true, t);
for (const t of ["", "https://", "daft punk", "what is https://x", "youtu.be"])
    assert.strictEqual(P.isLink(t), false, t);

// the row a link offers, by what it resolved to
assert.deepStrictEqual(P.openRow(null), { kind: "link", icon: "link", state: "loading" });
assert.strictEqual(P.openRow({ code: "linkNoLibrary" }).state, "linkNoLibrary");
assert.strictEqual(P.openRow({ error: "boom" }).state, "failed");
assert.strictEqual(P.openRow({ kind: "track", title: "T" }).icon, "music_note");
assert.strictEqual(P.openRow({ kind: "album", title: "T" }).state, "ready");

console.log("searchpopup ok");
