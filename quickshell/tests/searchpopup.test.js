const assert = require("node:assert");
const fs = require("fs");
const path = require("path");

const src = fs.readFileSync(path.join(__dirname, "../Services/SearchPopup.js"), "utf8").replace(".pragma library", "");
const P = new Function(src + "; return { isLink, rows, step, keeps, openRow };")();

// what counts as a pasted link
for (const t of ["https://youtu.be/dQw4w9WgXcQ", "  HTTP://music.youtube.com/playlist?list=PL1 \n", "https://example.com/x"])
    assert.strictEqual(P.isLink(t), true, t);
for (const t of ["", "https://", "daft punk", "what is https://x", "youtu.be"])
    assert.strictEqual(P.isLink(t), false, t);

const texts = rows => rows.map(r => r.kind + ":" + r.text);

// an empty field offers the last searches, typing offers suggestions, the libraries' first, each once
assert.deepStrictEqual(texts(P.rows("", ["a", "b"], ["x"], ["y"])), ["recent:a", "recent:b"]);
assert.deepStrictEqual(texts(P.rows("daf", ["a"], ["Daft Punk", "Daft Live"], ["daft punk", "daf", "daft tour"])), ["own:Daft Punk", "own:Daft Live", "online:daft tour"]);
assert.strictEqual(P.rows("qq", [], ["1q", "2q", "3q", "4q", "5q", "6q"], ["7q", "8q", "9q"]).length, 8);
// one letter suggests nothing, and a link neither
assert.deepStrictEqual(texts(P.rows("d", ["a"], ["Daft"], [])), []);
assert.deepStrictEqual(texts(P.rows("https://youtu.be/x", ["a"], ["b"], ["c"])), []);

// Down goes into the list and stops at its end; Up from the first row goes back to the field
assert.strictEqual(P.step(-1, 1, 3), 0);
assert.strictEqual(P.step(2, 1, 3), 2);
assert.strictEqual(P.step(0, -1, 3), -1);
assert.strictEqual(P.step(-1, -1, 3), -1);
assert.strictEqual(P.step(-1, 1, 0), -1);
assert.strictEqual(P.step(5, -1, 3), 1);

// which texts are kept as searches
assert.strictEqual(P.keeps(" daft "), true);
for (const t of ["d", "  ", "https://youtu.be/x"])
    assert.strictEqual(P.keeps(t), false, t);

// the row a link offers, by what it resolved to
assert.deepStrictEqual(P.openRow(null), { kind: "link", icon: "link", state: "loading" });
assert.strictEqual(P.openRow({ code: "linkNoLibrary" }).state, "linkNoLibrary");
assert.strictEqual(P.openRow({ error: "boom" }).state, "failed");
assert.strictEqual(P.openRow({ kind: "track", title: "T" }).icon, "music_note");
assert.strictEqual(P.openRow({ kind: "album", title: "T" }).state, "ready");

console.log("searchpopup ok");
