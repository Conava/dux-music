.pragma library
.import "Layouts.js" as Layouts

// Brings ui-settings.json files of older versions to the current layout: the keys from before version 2, then
// the player looks, the custom columns and the two element editors.

// the old full view's styles; only migrateLooks still reads the stored one
const oldStyles = ["bento", "m3e"];
const transport = ["shuffle", "previous", "playPause", "next", "repeat"];
const oldViewIds = ["favorite", "rating", "shuffle", "previous", "playPause", "next", "repeat", "elapsed", "seekbar", "duration", "volume", "queue", "lyrics", "device", "sleep", "speed"];
const oldBarIds = ["art", "info", "expand"].concat(oldViewIds);
// The player as its element editor had it by default
function oldDefaultBar() {
    const insts = list => list.map(t => typeof t === "string" ? Layouts.inst(t) : t);
    const off = type => Layouts.inst(type, {
            "hidden": true
        });
    return {
        "zones": {
            "across": [],
            "left": insts(["cover", Layouts.inst("title", {
                    "options": {
                        "favorite": true
                    }
                }), "artists", off("album"), off("libraryBadge"), "castTarget"]),
            "seekAbove": [],
            "seek": insts(["elapsed", "seekbar", "duration"]),
            "seekBelow": [],
            "controls": insts(transport),
            "right": insts([Layouts.inst("addToPlaylist", {
                    "placement": "keep"
                }), "lyrics", "queue", "device", "volume"])
        }
    };
}

// A stored bar's elements, a zone the file leaves out at its default
function barElements(bar) {
    const zones = Layouts.isObject(bar?.zones) ? bar.zones : {};
    const defaults = oldDefaultBar().zones;
    return Object.keys(defaults).map(z => (Array.isArray(zones[z]) ? zones[z] : defaults[z]).filter(i => Layouts.isObject(i) && i.type !== "dock"));
}

function needsMigration(raw) {
    return !Layouts.isObject(raw) || !Layouts.isObject(raw.layout) || typeof raw.layout.version !== "number";
}

// Top-level keys of files from before the layout object; migrate() folds them into it.
const oldTopKeys = ["nowPlaying", "nowPlayingBar", "homeShelves", "trackQuickActions", "viewOptions", "artistView", "navigation", "savedViews"];

// What a write must carry over besides the adapter's own keys: the file's other top-level keys.
// A file still in the old format loses the keys migrate() consumed.
function extraTop(raw) {
    if (!Layouts.isObject(raw))
        return {};
    const drop = needsMigration(raw) ? oldTopKeys : [];
    const out = {};
    for (const k of Object.keys(raw)) {
        if (drop.indexOf(k) < 0)
            out[k] = raw[k];
    }
    return out;
}

// The cover color choice: the stored one, else mapped from the old artColors and artColorsApp toggles.
function artColorMode(raw) {
    if (!Layouts.isObject(raw))
        return "off";
    if (["off", "nowPlaying", "app"].indexOf(raw.artColorMode) >= 0)
        return raw.artColorMode;
    if (raw.artColors !== true)
        return "off";
    return raw.artColorsApp === true ? "app" : "nowPlaying";
}

// the old cleanup: known ids, each once
function oldZones(stored, zoneIds, ids) {
    const seen = [];
    const out = {};
    for (const z of zoneIds) {
        out[z] = (Array.isArray(stored[z]) ? stored[z] : []).filter((id, at, all) => ids.indexOf(id) >= 0 && seen.indexOf(id) < 0 && all.indexOf(id) === at);
        seen.push(...out[z]);
    }
    return out;
}

function setHidden(surface, zoneIds, type, hidden) {
    for (const z of zoneIds) {
        for (const i of surface.zones[z] ?? []) {
            if (i.type === type)
                i.hidden = hidden;
        }
    }
}

// The old bar's zones; the info block becomes its parts.
function barFromOld(zones, albumShown, badgeShown) {
    const b = oldZones(zones, ["left", "controls", "seek", "right"], oldBarIds);
    const expand = list => list.reduce((all, id) => {
            if (id === "art")
                return all.concat([Layouts.inst("cover")]);
            if (id === "info")
                return all.concat([Layouts.inst("title"), Layouts.inst("artists"), Layouts.inst("album", {
                        "hidden": !albumShown
                    }), Layouts.inst("libraryBadge", {
                        "hidden": !badgeShown
                    }), Layouts.inst("castTarget")]);
            return all.concat([Layouts.inst(id)]);
        }, []);
    return {
        "zones": {
            "left": expand(b.left),
            "controls": expand(b.controls),
            "seek": expand(b.seek),
            "right": expand(b.right)
        }
    };
}

// The oldest bar: art and info, the transport, a seekbar style and a list of right-hand buttons with a shown
// flag. Its cast button was the playback device button. It never stored the badge, so the new default applies.
function barFromButtons(old, albumShown) {
    const seek = old.seekbar === "hidden" ? [] : old.seekbar === "times" ? ["elapsed", "seekbar", "duration"] : ["seekbar"];
    const bar = barFromOld({
        "left": ["art", "info"],
        "controls": transport,
        "seek": seek
    }, albumShown, false);
    const right = [];
    for (const b of (Array.isArray(old.buttons) ? old.buttons : []).slice(0, Layouts.maxZone)) {
        const type = Layouts.isObject(b) && b.id === "cast" ? "device" : Layouts.isObject(b) ? b.id : "";
        if (oldBarIds.indexOf(type) < 0 || ["art", "info"].indexOf(type) >= 0 || right.some(i => i.type === type))
            continue;
        right.push(Layouts.inst(type, {
            "hidden": b.shown === false
        }));
    }
    bar.zones.right = right.concat(bar.zones.right);
    return bar;
}

function migrateShelf(s) {
    if (!Layouts.isObject(s) || !Layouts.isObject(s.source) || typeof s.source.type !== "string")
        return null;
    const options = {};
    if (s.source.id !== undefined)
        options.source = s.source.id;
    if (s.layout !== undefined)
        options.layout = s.layout;
    if (s.size !== undefined)
        options.size = s.size;
    return Layouts.inst(s.source.type, {
        "id": s.id,
        "options": options
    });
}

function migrate(raw) {
    const old = Layouts.isObject(raw) ? raw : {};
    const out = {
        "version": Layouts.version
    };
    const np = Layouts.isObject(old.nowPlaying) ? old.nowPlaying : {};
    const oldBar = Layouts.isObject(old.nowPlayingBar) ? old.nowPlayingBar : {};

    // the old full view's own layout is gone; its style still decides the player's look in migrateLooks
    if (oldStyles.indexOf(np.style) >= 0)
        out.nowPlaying = {
            "style": np.style
        };

    const surfaces = {};
    if (Layouts.isObject(oldBar.zones)) {
        surfaces.bar = barFromOld(oldBar.zones, np.showAlbumInBar === true, true);
    } else if (Array.isArray(oldBar.buttons) || typeof oldBar.seekbar === "string") {
        surfaces.bar = barFromButtons(oldBar, np.showAlbumInBar === true);
    } else if (np.showAlbumInBar === true) {
        surfaces.bar = oldDefaultBar();
        setHidden(surfaces.bar, ["left", "controls", "seek", "right"], "album", false);
    }
    if (Array.isArray(old.homeShelves)) {
        const shelves = old.homeShelves.slice(0, Layouts.maxZone - 1).map(migrateShelf).filter(s => s !== null);
        // the old Home showed its defaults for an empty list
        if (shelves.length > 0)
            surfaces.home = {
                "zones": {
                    "shelves": [Layouts.inst("search")].concat(shelves)
                }
            };
    }
    if (Object.keys(surfaces).length > 0)
        out.surfaces = surfaces;

    const lists = {
        "defaults": {},
        "overrides": {}
    };
    const viewOptions = Layouts.isObject(old.viewOptions) ? old.viewOptions : {};
    for (const key of Object.keys(viewOptions).slice(0, Layouts.maxOverrides)) {
        const record = viewOptions[key];
        if (!Layouts.isObject(record))
            continue;
        // one record served every playlist, and the Albums page's served the genre and library pages
        if (key === "playlist") {
            lists.defaults.playlist = Layouts.diff(Layouts.builtinOptions("playlist"), Layouts.cleanListOptions("playlist", record));
        } else if (Layouts.kinds[key] && !Layouts.kinds[key].multi) {
            lists.overrides[key] = Layouts.diff(Layouts.builtinOptions(key), Layouts.cleanListOptions(key, record));
            if (key === "albums") {
                lists.defaults.genre = Layouts.diff(Layouts.builtinOptions("genre"), Layouts.cleanListOptions("genre", record));
                lists.defaults.library = Layouts.diff(Layouts.builtinOptions("library"), Layouts.cleanListOptions("library", record));
            }
        }
    }
    if (old.artistView === "tracks")
        lists.defaults.artist = {
            "sections": [Layouts.inst("tracks"), Layouts.inst("albums")]
        };
    if (Object.keys(lists.defaults).length > 0 || Object.keys(lists.overrides).length > 0)
        out.lists = lists;

    if (Array.isArray(old.navigation) && old.navigation.length > 0)
        out.navigation = Layouts.copy(old.navigation);
    if (Array.isArray(old.savedViews) && old.savedViews.length > 0)
        out.savedViews = Layouts.copy(old.savedViews);
    // a layout written without a version (by a build between the two) wins over the old keys
    return Object.assign(out, Layouts.isObject(old.layout) ? Layouts.copy(old.layout) : {}, {
        "version": Layouts.version
    });
}

// Player looks

// what the old editor could change about a bar, to compare it with the default one
function barShape(bar) {
    const defaults = {
        "title": {
            "width": "m",
            "adaptive": false,
            "favorite": false
        },
        "playPause": {
            "label": false
        }
    };
    return JSON.stringify(barElements(bar).map(zone => zone.map(i => {
            const options = Object.assign({}, defaults[i.type], i.options);
            return [i.type, i.hidden === true, i.placement ?? "auto", Object.keys(options).sort().map(k => [k, options[k]])];
        })));
}

// whether the bar was arranged for a card: its elements or its style differ from the defaults
function barChanged(stored) {
    const np = Layouts.isObject(stored.nowPlaying) ? stored.nowPlaying : {};
    const style = oldStyles.indexOf(np.barStyle) >= 0 ? np.barStyle : oldStyles.indexOf(np.style) >= 0 ? np.style : "bento";
    const bar = Layouts.isObject(stored.surfaces) ? stored.surfaces.bar : null;
    return style !== "bento" || Layouts.isObject(bar) && barShape(bar) !== barShape(oldDefaultBar());
}

// Brings a layout to this version's player looks, marked so it happens once; a missing layout counts as an empty one.
// From before the looks were merged: a picked look stays. Without one: Card when the bar or the old style was
// arranged for a card, else Floating, written down so later edits don't change it.
// Any older layout loses the side player's layout, the two full view styles and their layouts; a blurred full view
// background turns Ambient mode on. A layout that carries the mark comes back as it is.
function migrateLooks(stored) {
    if (!Layouts.isObject(stored) || stored.looksFormat >= Layouts.looksFormat)
        return stored;
    const out = Layouts.copy(stored);
    out.version = Layouts.version;
    out.looksFormat = Layouts.looksFormat;
    if (!(stored.looksFormat >= 1)) {
        const np = Layouts.isObject(out.nowPlaying) ? out.nowPlaying : {};
        if (Layouts.playerLooks.indexOf(np.playerLook) < 0)
            np.playerLook = barChanged(stored) ? "card" : "floating";
        for (const key of ["barStyle", "sideStyle", "paneLook"])
            delete np[key];
        out.nowPlaying = np;
    }
    if (Layouts.isObject(out.nowPlaying)) {
        if (out.nowPlaying.background === "blur")
            out.nowPlaying.ambient = true;
        delete out.nowPlaying.style;
        delete out.nowPlaying.background;
    }
    if (Layouts.isObject(out.surfaces)) {
        for (const id of ["side", "fullBento", "fullM3e"])
            delete out.surfaces[id];
        if (Object.keys(out.surfaces).length === 0)
            delete out.surfaces;
    }
    return out;
}

// Custom columns

// The page options without the custom columns older versions saved; the record itself when it has none.
function withoutColumns(record) {
    if (!Layouts.isObject(record))
        return record;
    const out = Layouts.copy(record);
    delete out.lineTemplate;
    delete out.lineTitle;
    for (const key of ["lines", "tileLines"]) {
        if (Array.isArray(out[key]))
            out[key] = out[key].filter(line => !Layouts.isCustomLine(line));
    }
    if (Layouts.isCustomLine(out.sort))
        delete out.sort;
    if (Layouts.isObject(out.lineOptions)) {
        for (const line of Object.keys(out.lineOptions)) {
            const entry = out.lineOptions[line];
            const custom = Layouts.isCustomLine(line);
            if (!custom && Layouts.isObject(entry) && Layouts.isCustomLine(entry.sort))
                delete entry.sort;
            if (custom || Layouts.isObject(entry) && Object.keys(entry).length === 0)
                delete out.lineOptions[line];
        }
    }
    return JSON.stringify(out) === JSON.stringify(record) ? record : out;
}

// Takes the custom columns out of every page's options; a layout without any comes back as it is.
function dropCustomColumns(stored) {
    if (!Layouts.isObject(stored))
        return stored;
    const out = Layouts.copy(stored);
    const lists = Layouts.isObject(out.lists) ? out.lists : {};
    for (const group of [lists.defaults, lists.overrides]) {
        if (!Layouts.isObject(group))
            continue;
        for (const key of Object.keys(group))
            group[key] = withoutColumns(group[key]);
    }
    for (const view of Array.isArray(out.savedViews) ? out.savedViews : []) {
        if (Layouts.isObject(view) && view.options !== undefined)
            view.options = withoutColumns(view.options);
    }
    return JSON.stringify(out) === JSON.stringify(stored) ? stored : out;
}

// The element editors

// The player's element editor and Buttons and menus are gone. A saved player keeps what maps to one of its
// options; the rest goes back to the default. A layout with neither comes back as it is.
function dropEditors(stored) {
    if (!Layouts.isObject(stored) || stored.items === undefined && !Layouts.isObject(stored.surfaces?.bar))
        return stored;
    const out = Layouts.copy(stored);
    delete out.items;
    const bar = out.surfaces?.bar;
    if (!Layouts.isObject(bar))
        return out;
    const shown = barElements(bar).reduce((all, zone) => all.concat(zone.filter(i => i.hidden !== true).map(i => i.type)), []);
    const options = Layouts.isObject(out.nowPlaying) ? out.nowPlaying : {};
    // [option, element, whether it is on by default]
    for (const [key, type, usual] of [["showAlbum", "album", false], ["showAddToPlaylist", "addToPlaylist", true], ["showDevice", "device", true], ["showVolume", "volume", true]]) {
        const on = shown.indexOf(type) >= 0;
        if (on !== usual)
            options[key] = on;
    }
    out.nowPlaying = options;
    delete out.surfaces.bar;
    if (Object.keys(out.surfaces).length === 0)
        delete out.surfaces;
    return out;
}

// The online library's start page is no default any more. A Home saved while it was one keeps it, written down where
// the Home was never edited. Its stored style was never a choice, so it turns automatic.
function keepHomeFeed(stored) {
    if (!Layouts.isObject(stored) || stored.homeFormat >= Layouts.homeFormat)
        return stored;
    const out = Layouts.copy(stored);
    out.homeFormat = Layouts.homeFormat;
    const shelves = out.surfaces?.home?.zones?.shelves;
    if (Array.isArray(shelves)) {
        for (const s of shelves) {
            if (s?.type === "serviceShelf" && s.options?.shelf === "feed")
                delete s.options.layout;
        }
    } else if (stored.homeFormat === 1) {
        const home = Layouts.defaultSurface("home");
        home.zones.shelves.splice(home.zones.shelves.findIndex(s => s.type === "continue") + 1, 0, Layouts.serviceShelf("service-feed", "feed"));
        const surfaces = Layouts.isObject(out.surfaces) ? out.surfaces : {};
        const zones = Layouts.isObject(surfaces.home?.zones) ? surfaces.home.zones : {};
        surfaces.home = {
            "zones": Object.assign(zones, home.zones)
        };
        out.surfaces = surfaces;
    }
    return out;
}

// Every step that brings a stored layout up to this version; the same object when there was nothing to do
function upgradeLayout(stored) {
    return keepHomeFeed(dropEditors(dropCustomColumns(migrateLooks(stored))));
}
