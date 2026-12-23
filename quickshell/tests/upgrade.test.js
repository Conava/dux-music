// node quickshell/tests/upgrade.test.js
// Whole ui-settings.json files of older versions through the upgrade the app runs when it loads one.
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "").replace(/^\.import .*$/gm, "");
const L = new Function(read("Layouts.js") + "; return { dict, kinds, isObject, copy, inst, defaultSurface, cleanSurface, cleanZone, cleanListOptions, builtinOptions, diff, version, looksFormat, playerLooks, maxZone, maxOverrides, groups };")();
const M = new Function("Layouts", read("LayoutMigrations.js") + "; return { migrate, needsMigration, migrateLooks, artColorMode };")(L);
const N = new Function(read("NavLayout.js") + "; return { upgrade, navState, navLabelMode };")();
const T = new Function(read("StockTheme.js") + "; return { migratedPreset };")();
const U = new Function("Migrations", "Layouts", "NavLayout", "StockTheme", read("Upgrade.js") + "; return { settingsFile };")(M, L, N, T);

const same = assert.deepStrictEqual;
const entry = (target, hidden) => ({ "key": "page:" + target, "kind": "page", "target": target, "label": "", "hidden": hidden });
const shown = layout => layout.navigation.filter(e => e.hidden !== true).map(e => e.target);
const shelfTypes = layout => layout.surfaces.home.zones.shelves.map(s => s.type);
const shelf = (id, type, hidden) => ({ "id": id, "type": type, "hidden": hidden, "placement": "auto", "options": {} });

// an old file with the four list pages or one of them turned off, History and more shown
function oldFile(navStyle, titleBars, off) {
    const pages = ["home", "playlists", "favorites", "tracks", "albums", "artists", "history", "explore"];
    const extra = ["genres", "stats"].map(t => entry(t, navStyle !== "bar"));
    return {
        "navStyle": navStyle,
        "windowTitleBars": titleBars,
        "albumLayout": navStyle === "railLabels" ? "sideBySide" : "stacked",
        "someFutureKey": { "a": [1, 2] },
        "layout": {
            "version": 2,
            "futurePart": { "b": 1 },
            "navigation": pages.map(t => entry(t, t === off)).concat(["collection", "mostPlayed", "search"].map(t => entry(t, true)), extra),
            "nowPlaying": { "style": "m3e", "background": "blur", "openPane": "queue" },
            "surfaces": { "home": { "zones": { "shelves": [shelf("added", "recentlyAdded", false), shelf("fromthefuture", "weather", false), shelf("favorites", "favoriteAlbums", true)] } }, "side": { "zones": {} }, "fullM3e": { "zones": {} } }
        }
    };
}

// the rail with labels and the four list pages
{
    const raw = oldFile("railLabels", true, "none");
    const got = U.settingsFile(raw);
    same(got.set, { "artColorMode": "off", "navStyle": "rail" });
    same(got.railExpanded, true);
    same(shown(got.layout), ["home", "favorites", "collection", "explore"]);
    same(shelfTypes(got.layout).slice(-1), ["recentTracks"]);
    same(got.layout.lists.defaults.album.detailLayout, "sideBySide");
    same(got.layout.futurePart, { "b": 1 });
    // the app gives the layout this version's player looks next
    const looks = M.migrateLooks(got.layout);
    same([looks.nowPlaying.ambient, looks.nowPlaying.playerLook, looks.nowPlaying.style, looks.nowPlaying.background], [true, "card", undefined, undefined]);
    same(Object.keys(looks.surfaces), ["home"]);
    same(raw, oldFile("railLabels", true, "none"), "the file's object is not changed in place");
}
// the old bar with Albums turned off: the four pages stay, the bar was at the top
{
    const got = U.settingsFile(oldFile("bar", false, "albums"));
    same(got.set, { "artColorMode": "off", "navBarPosition": "top" });
    same(got.railExpanded, null);
    same(shown(got.layout), ["home", "playlists", "favorites", "tracks", "artists", "explore"]);
    same(shelfTypes(got.layout).slice(-3), ["recentTracks", "genreChips", "statistics"]);
    same(got.layout.lists, undefined);
}
// an upgraded file is returned as it is, so loading it writes nothing
{
    const first = U.settingsFile(oldFile("rail", true, "none"));
    const written = Object.assign(oldFile("rail", true, "none"), { "layout": first.layout });
    const got = U.settingsFile(written);
    assert.strictEqual(got.layout, written.layout);
    same(got.set, { "artColorMode": "off" });
    same(got.railExpanded, null);
    // the older version ran again on it: its style counts, the entries aren't upgraded again
    const again = U.settingsFile(Object.assign({}, written, { "navStyle": "railLabels" }));
    same(again.set, { "artColorMode": "off", "navStyle": "rail" });
    same(again.railExpanded, true);
    assert.strictEqual(again.layout, written.layout);
}
// the retired art color switches and themes, and the old labels switch
{
    const got = U.settingsFile({ "artColors": true, "artColorsApp": true, "presetTheme": "blue", "navLabels": true });
    same([got.set.artColorMode, got.set.presetTheme, got.set.navLabelMode], ["app", "dux", "labels"]);
    same(U.settingsFile({ "navLabels": true, "navLabelMode": "icons" }).set.navLabelMode, undefined);
}
console.log("upgrade.test.js: ok");
