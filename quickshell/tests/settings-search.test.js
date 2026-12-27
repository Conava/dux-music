// node quickshell/tests/settings-search.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const dir = path.join(__dirname, "../Modules/Settings");
const source = fs.readFileSync(path.join(dir, "SettingsSearch.js"), "utf8").replace(".pragma library", "");
const S = new Function(source + "; return { search, merge };")();

const entries = [
    { page: "playback", title: "Playback", isPage: true },
    { page: "playback", pageLabel: "Playback", section: "Transitions", title: "Crossfade duration", keywords: "fade" },
    { page: "playback", pageLabel: "Playback", section: "Transitions", title: "Crossfade", keywords: "fade" },
    { page: "playback", pageLabel: "Playback", section: "Volume", title: "Normalize volume", text: "Uses the ReplayGain values in the files. Off Track Album", keywords: "loudness" },
    { page: "appearance", pageLabel: "Appearance", section: "Font", title: "Text size", keywords: "font scale" },
    { page: "lyrics", pageLabel: "Lyrics", section: "Display", title: "Text size", keywords: "font" },
    { page: "general", pageLabel: "General", section: "Background", title: "Show tray icon", text: "Control playback from the system tray." }
];
const titles = (query) => S.search(entries, query).map(e => e.page + ":" + e.title);

// query, expected results in order
const cases = [
    ["", []],
    ["   ", []],
    ["CROSSFADE", ["playback:Crossfade", "playback:Crossfade duration"]],
    ["  cross  fade", ["playback:Crossfade duration", "playback:Crossfade"]],
    ["volume", ["playback:Normalize volume"]],
    ["loudness", ["playback:Normalize volume"]],
    ["lyrics size", ["lyrics:Text size"]],
    ["text size", ["appearance:Text size", "lyrics:Text size"]],
    ["transitions", ["playback:Crossfade duration", "playback:Crossfade"]],
    ["playback", ["playback:Playback", "playback:Crossfade duration", "playback:Crossfade", "playback:Normalize volume", "general:Show tray icon"]],
    // description and option labels, below title, keyword, section and page matches
    ["replaygain", ["playback:Normalize volume"]],
    ["album", ["playback:Normalize volume"]],
    ["system tray", ["general:Show tray icon"]],
    // forgiving: word endings and small typos
    ["crosfade", ["playback:Crossfade duration", "playback:Crossfade"]],
    ["normalizing", ["playback:Normalize volume"]],
    ["fonts", ["appearance:Text size", "lyrics:Text size"]],
    ["zzz", []],
    ["xq", []]
];
for (const [query, expected] of cases)
    assert.deepStrictEqual(titles(query), expected, JSON.stringify(query));

// a match through the section only
const sectioned = [
    { page: "playback", pageLabel: "Playback", section: "Speed and queue", title: "Speed and queue" },
    { page: "playback", pageLabel: "Playback", section: "Speed and queue", title: "Playback speed" },
    { page: "playback", pageLabel: "Playback", section: "Speed and queue", title: "Keep the queue" },
    { page: "playback", pageLabel: "Playback", section: "Transitions", title: "Gap length", text: "Pause between tracks" },
    { page: "playback", pageLabel: "Playback", section: "Transitions", title: "Crossfade" },
    { page: "playback", pageLabel: "Playback", section: "Pause", title: "Resume on start" },
    { page: "playback", pageLabel: "Playback", section: "Other", title: "Zebra", text: "pause when idle" }
];
const sectionTitles = (query) => S.search(sectioned, query).map(e => e.title);
assert.deepStrictEqual(sectionTitles("speed"), ["Speed and queue", "Playback speed"]);
assert.deepStrictEqual(sectionTitles("transitions"), ["Gap length", "Crossfade"]);
// below a description match
assert.deepStrictEqual(sectionTitles("pause"), ["Gap length", "Zebra", "Resume on start"]);

// merging what the pages showed into the index: query, live rows, expected results as page:title[:state]
const shown = (e) => e.page + ":" + e.title + (e.hidden ? ":hidden " + (e.reason ?? "") : "") + (e.subView ? ":" + e.subView : "");
const index = [
    { page: "appearance", pageLabel: "Appearance", section: "Dux Shell", title: "Follow Dux Shell", keywords: "theme" },
    { page: "libraries", pageLabel: "Libraries", title: "Clear downloads" }
];
const mergeCases = [
    // a hidden row replaces its index entry and keeps the entry's keywords
    ["theme", [{ page: "appearance", title: "Follow Dux Shell", hidden: true, reason: "Requires Dux Shell." }], ["appearance:Follow Dux Shell:hidden Requires Dux Shell."]],
    // a row the index lacks appears
    ["lrclib", [{ page: "lyrics", pageLabel: "Lyrics", title: "LRCLIB", hidden: false }], ["lyrics:LRCLIB"]],
    // a hidden copy of a shown row is dropped; each sub-view it is shown on is an entry
    ["clear downloads", [
        { page: "libraries", title: "Clear downloads", hidden: true, reason: "", subView: "" },
        { page: "libraries", title: "Clear downloads", hidden: false, subView: "nas" },
        { page: "libraries", title: "Clear downloads", hidden: false, subView: "home" }
    ], ["libraries:Clear downloads:nas", "libraries:Clear downloads:home"]],
    // hidden results sort after shown ones of the same score
    ["style", [
        { page: "appearance", title: "Title style", hidden: true, reason: "Requires Dux Shell." },
        { page: "nowplaying", pageLabel: "Now playing", title: "Style", hidden: false, subView: "look" }
    ], ["nowplaying:Style:look", "appearance:Title style:hidden Requires Dux Shell."]]
];
for (const [query, live, expected] of mergeCases)
    assert.deepStrictEqual(S.search(S.merge(index, live), query).map(shown), expected, JSON.stringify(query));

// the Sources page is still found by its old name
const generated = fs.readFileSync(path.join(dir, "SettingsSearchIndex.js"), "utf8").replace(".pragma library", "");
const real = new Function(generated + "; return entries;")().map(e => ({ page: e.page, pageLabel: "Sources", title: e.title[0], keywords: e.keywords ?? "" }));
assert(S.search(real, "library").some(e => e.page === "libraries" && e.title === "Preferred source"));

console.log("settings-search: ok");
