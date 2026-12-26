// node quickshell/tests/customtheme.test.js
// Imported theme files are untrusted.
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = f => fs.readFileSync(path.join(__dirname, f), "utf8").replace(".pragma library", "");
const T = new Function(read("../Common/CustomTheme.js") + "; return { parse, palette, serialize };")();

for (const [text, error] of [
    ["", "empty"], [" ".repeat(262145), "tooLarge"], ["{", "notTheme"], ["[]", "notTheme"],
    ['{"primary":"red"}', "notTheme"], ['{"name":"x","unknown":"#112233"}', "noColors"],
])
    assert.strictEqual(T.parse(text).error, error, text.slice(0, 40));

// one palette serves both modes; unknown keys and unfit names don't survive
const flat = T.parse('{"name":"a\\u0001b","primary":"#112233","evil":"x"}').theme;
assert.deepStrictEqual(flat.dark, { primary: "#112233" });
assert.deepStrictEqual(flat.light, flat.dark);
assert.strictEqual(flat.name, "");

// only the default variant is kept, merged over the base
const varied = T.parse(JSON.stringify({ name: "v", dark: { primary: "#000000", surface: "#010101" },
    variants: { default: "b", options: [{ id: "a", dark: { primary: "#aaaaaa" } }, { id: "b", dark: { primary: "#bbbbbb" } }] } })).theme;
assert.deepStrictEqual(varied.dark, { primary: "#bbbbbb", surface: "#010101" });
assert.strictEqual(T.palette(varied, false), varied.dark);
assert.deepStrictEqual(T.palette(null, true), {});

// what is exported imports again
const back = T.parse(T.serialize("Mine", { primary: "#111111", other: 1 }, { primary: "#222222" })).theme;
assert.deepStrictEqual([back.dark.primary, back.light.primary, back.dark.other], ["#111111", "#222222", undefined]);

const H = new Function(read("../Modules/Settings/HideAIText.js") + "; return { html, plain };")();
assert.strictEqual(H.html("<a> & %1"), '&lt;a> &amp; <a href="https://github.com/Override92/AiSList">AiSList</a>');
assert.strictEqual(H.plain("See %1"), "See AiSList");

console.log("customtheme: ok");
