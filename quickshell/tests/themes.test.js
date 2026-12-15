// node quickshell/tests/themes.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/StockTheme.js"), "utf8").replace(".pragma library", "");
const T = new Function(source + "; return { getPreset, presetNames, presetLabel, variantName, strip, migratedPreset };")();

const channel = v => {
    v /= 255;
    return v <= 0.03928 ? v / 12.92 : Math.pow((v + 0.055) / 1.055, 2.4);
};
const luminance = hex => {
    const [r, g, b] = [1, 3, 5].map(i => channel(parseInt(hex.slice(i, i + 2), 16)));
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
};
const contrast = (a, b) => {
    const [x, y] = [luminance(a), luminance(b)];
    return (Math.max(x, y) + 0.05) / (Math.min(x, y) + 0.05);
};

const KEYS = ["primary", "primaryText", "primaryContainer", "secondary", "surface", "surfaceText", "surfaceVariant", "surfaceVariantText", "surfaceTint", "background", "backgroundText", "outline", "surfaceContainer", "surfaceContainerHigh", "surfaceContainerHighest"];
const PAIRS = [
    ["primaryText", "primary"],
    ["surfaceText", "surface"],
    ["surfaceText", "surfaceContainer"],
    ["surfaceText", "surfaceContainerHigh"],
    ["surfaceText", "surfaceContainerHighest"],
    ["surfaceVariantText", "surfaceContainerHigh"]
];

const ids = T.presetNames();
assert.deepStrictEqual(ids, ["dux", "catppuccin", "gruvbox", "nord", "tokyonight", "dracula", "rosepine", "everforest", "solarized", "onedark", "kanagawa"]);

// every theme in both modes keeps WCAG AA (4.5:1) for its text pairs
const failures = [];
for (const id of ids) {
    for (const light of [false, true]) {
        const p = T.getPreset(id, light);
        for (const key of KEYS)
            assert.ok(/^#[0-9a-fA-F]{6}$/.test(p[key]), `${id} ${light ? "light" : "dark"} ${key} is not a hex color: ${p[key]}`);
        for (const [text, bg] of PAIRS) {
            const ratio = contrast(p[text], p[bg]);
            if (ratio < 4.5)
                failures.push(`${id} ${light ? "light" : "dark"}: ${text} on ${bg} is ${ratio.toFixed(2)}`);
        }
    }
}
assert.deepStrictEqual(failures, []);

// the semantic colors stay the shared ones
for (const id of ids) {
    assert.strictEqual(T.getPreset(id, false).error, "#F2B8B5");
    assert.strictEqual(T.getPreset(id, true).success, "#2E7D32");
}

// Dux is the old stock purple, exactly
assert.strictEqual(T.getPreset("dux", false).surface, "#141218");
assert.strictEqual(T.getPreset("dux", true).primary, "#6750A4");

// Dracula's light variant uses the official Alucard values
const alucard = T.getPreset("dracula", true);
assert.strictEqual(alucard.surface.toLowerCase(), "#fffbeb");
assert.strictEqual(alucard.surfaceText.toLowerCase(), "#1f1f1f");
assert.strictEqual(alucard.surfaceVariant.toLowerCase(), "#cfcfde");

// the mode picks the variant
assert.strictEqual(T.variantName("catppuccin", true), "Latte");
assert.strictEqual(T.variantName("catppuccin", false), "Mocha");
assert.strictEqual(T.variantName("kanagawa", false), "Wave");
assert.strictEqual(T.variantName("dux", false), "");
// a variant that repeats the theme's name shows no variant
assert.strictEqual(T.variantName("onedark", false), "");
assert.strictEqual(T.variantName("onedark", true), "One Light");
for (const id of ids)
    for (const light of [false, true])
        assert.notStrictEqual(T.variantName(id, light), T.presetLabel(id));
for (const id of ids)
    assert.strictEqual(T.strip(id, false).length, 5);

// an unknown id shows Dux without being rewritten; a retired color preset becomes Dux
assert.strictEqual(T.getPreset("nope", false).surface, "#141218");
assert.strictEqual(T.presetLabel("tokyonight"), "Tokyo Night");
for (const old of ["purple", "blue", "green", "orange", "red", "cyan", "pink", "amber", "coral", "monochrome"])
    assert.strictEqual(T.migratedPreset(old), "dux", old);
for (const id of ids.concat(["from-a-newer-version", ""]))
    assert.strictEqual(T.migratedPreset(id), id);
