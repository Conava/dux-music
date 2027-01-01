.pragma library

// The customization model stored as `layout` in ui-settings.json: catalogue, defaults, cleaning and checks;
// LayoutMigrations.js reads older files. Pure: labels and icons live in UiConfig. The stored form leaves out what is default
// (a missing surface, zone, item type or list change means the default), and everything read from the file
// goes through clean first.

const version = 2;
// set once migrateLooks has turned the old player looks into the current ones (1), dropped the side player (2) and
// turned the two full view styles into the one full view (3)
const looksFormat = 3;
// written into every layout: its navigation is in the form NavLayout.js upgrades older ones to
const navigationFormat = 2;
// 1: a saved Home was given the online library's start page by itself; 2: it is no default any more
const homeFormat = 2;
const maxZone = 32;
// Home takes more: a full one gets up to three shelves when its layout is upgraded
const maxShelves = 64;
const maxList = 200;
const maxOverrides = 2000;
const idPattern = /^[a-z0-9-]{1,32}$/;
const typePattern = /^[A-Za-z0-9]{1,32}$/;
const keyPattern = /^[A-Za-z-]{1,32}(:.{1,256})?$/;

const placements = ["auto", "keep", "overflow"];
const playerLooks = ["floating", "card"];
// the full view: lyrics and queue in panels beside the player, or every control in a bar at the bottom
const viewLayouts = ["side", "bar"];
// the bottom bar layout's controls: a raised card or a bar flush with the view
const controlForms = ["card", "integrated"];
// the seekbar of the full view and the docked bar, and the slider's handle
const seekbarStyles = ["slider", "bar"];
const seekHandles = ["bar", "dot"];

// catalogues looked up with keys from the file: no Object.prototype names ("constructor", "__proto__")
function dict(o) {
    return Object.assign(Object.create(null), o);
}

const shelfTypes = ["search", "continue", "favoriteTracks", "playlists", "recentTracks", "mostPlayed", "recentlyAdded", "favoriteAlbums", "speedDial", "genreChips", "statistics", "playlist", "library", "view", "artist", "recommendation", "serviceShelf", "suggested"];
// the Home shelves an online library offers; a serviceShelf names one, with its library as source ("" for the first that offers them)
const serviceShelves = ["feed", "mixes"];
// those an online service also answers without an account, from its Explore page
const exploreShelves = ["new-releases", "trending"];
// the app's own suggestions for Home, the `shelf` option of a "suggested" shelf
const suggestedShelves = ["keepListening", "because", "discover", "newReleases", "forgotten", "timeOfDay", "weekly"];
// service shelves Home had until the app's own took their place
const replacedShelves = dict({
    "new-from-artists": "newReleases",
    "discover": "discover"
});

// The zones a stored surface has, in the order they show; the player's zones come from its options (barZones)
const surfaceZones = dict({
    "home": ["shelves"]
});
const surfaceIds = ["home"];

// The rows and menus of each media type are fixed. trailing: the end of a row; hover: the buttons a hovered row
// adds; menu: the ⋮ menu and the right-click menu, with a divider between two groups
const fileActions = ["copyLink", "keepOffline", "saveProgress", "saveStop", "saveHere", "saveAsk", "openFolder"];
const trackFileActions = ["copyLink", "keepTrack", "saveProgress", "saveStop", "saveHere", "saveAsk", "openFolder"];
const aboutActions = ["suggestLess", "blockArtist", "unblockArtist"];
const goToActions = ["goToAlbum", "goToArtist", "details", "showInFolder"];
const itemCatalog = dict({
    "track": {
        "trailing": ["favorite", "cloud", "library", "duration", "more"],
        "hover": ["playNext", "addToQueue"],
        "menu": [["playNext", "addToQueue", "startRadio"], ["addToPlaylist", "favorite", "rate"], goToActions, trackFileActions, ["select"], aboutActions.concat("hide"), ["removeFromPlaylist"]]
    },
    "album": {
        "trailing": ["play", "more"],
        "menu": [["play", "shuffle", "playNext", "addToQueue"], ["addToPlaylist", "favorite"], ["goToArtist", "details"], fileActions, aboutActions]
    },
    "artist": {
        "trailing": ["more"],
        "menu": [["play", "shuffle"], ["favorite", "pin"], ["details"], fileActions, aboutActions]
    },
    "playlist": {
        "trailing": ["play", "more"],
        "menu": [["play", "shuffle", "playNext", "addToQueue"], ["rename", "cover", "duplicate", "export"], ["share", "moveToFolder", "removeFromFolder", "addToHome", "pin"], fileActions, ["delete"]]
    },
    "genre": {
        "trailing": ["more"],
        "menu": [["shuffle"], ["pin"]]
    },
    "queue": {
        "trailing": ["addedByYou", "remove", "more"],
        "menu": [["playAfter", "stopAfter", "addToQueue", "startRadio"], ["addToPlaylist", "favorite", "rate"], goToActions, trackFileActions, ["select"], aboutActions.concat("hide"), ["removeFromQueue"]]
    }
});

function rowSlots(type) {
    return (itemCatalog[type]?.trailing ?? []).slice();
}

function hoverActions(type) {
    return (itemCatalog[type]?.hover ?? []).slice();
}

function menuActions(type) {
    return (itemCatalog[type]?.menu ?? []).reduce((all, group) => all.concat(group), []);
}

// the entries a menu has ([{id, …}]) in their groups' order
function arrangeMenu(type, entries) {
    const out = [];
    for (const group of itemCatalog[type]?.menu ?? []) {
        const found = group.map(id => entries.find(e => e.id === id)).filter(e => e !== undefined);
        if (found.length > 0 && out.length > 0)
            out.push({
                "divider": true
            });
        out.push(...found);
    }
    return out;
}

// List options. type: the browse type whose lines and sorts apply; multi: one change per item (each playlist);
// sections: the page's own sections, in their default order
const typeDefaults = dict({
    "tracks": {
        "lines": ["artist", "album"],
        "sort": "title"
    },
    "albums": {
        "layout": "grid",
        "lines": ["artist"],
        "sort": "title"
    },
    "artists": {
        "lines": ["albumCount", "trackCount"]
    },
    "playlists": {
        "lines": ["trackCount", "duration", "libraries"],
        "group": "location"
    },
    "genres": {
        "layout": "grid",
        "lines": ["albumCount"]
    }
});
const kinds = dict({
    "tracks": {
        "type": "tracks"
    },
    "albums": {
        "type": "albums"
    },
    "artists": {
        "type": "artists"
    },
    "playlists": {
        "type": "playlists",
        "sections": ["local", "server"]
    },
    "genres": {
        "type": "genres"
    },
    // the Library page: its tabs, each with the options of its own page kind. A tab the user never set follows the
    // window, see libraryTabs
    "collection": {
        "type": "",
        "sections": ["tracks", "albums", "artists", "playlists", "sources"],
        "auto": true
    },
    // the folders of a local source, on the Library page's Sources tab
    "folders": {
        "type": "tracks",
        "defaults": {
            "lines": ["artist"]
        }
    },
    "favorites": {
        "type": "",
        "sections": ["tracks", "albums", "artists"]
    },
    // the Favorites page's tabs keep their own options
    "favorites-tracks": {
        "type": "tracks",
        "defaults": {
            "sort": "order"
        }
    },
    "favorites-albums": {
        "type": "albums"
    },
    "favorites-artists": {
        "type": "artists"
    },
    "mostPlayed": {
        "type": "tracks",
        "defaults": {
            "sort": "playCount",
            "descending": true,
            "lines": ["artist", "album", "playCount"]
        }
    },
    "history": {
        "type": "tracks"
    },
    "genre": {
        "type": "albums",
        "multi": true
    },
    "library": {
        "type": "albums",
        "multi": true
    },
    // a library's own page; its Albums list keeps the options of kind library. With every section hidden it shows
    // its empty state. A library with Home shelves and Explore has a fixed page without sections.
    "libraryPage": {
        "type": "",
        "multi": true,
        "emptyAllowed": true,
        "sections": ["albums", "artists", "tracks", "playlists", "favorites"],
        // the navigation rail already has these pages
        "hiddenSections": ["playlists", "favorites"]
    },
    "playlist": {
        "type": "tracks",
        "multi": true,
        "defaults": {
            "sort": "position",
            "detailLayout": "stacked"
        }
    },
    "album": {
        "type": "tracks",
        "multi": true,
        "defaults": {
            "lines": ["artist"],
            "group": "disc",
            "detailLayout": "stacked"
        }
    },
    "artist": {
        "type": "albums",
        "multi": true,
        "sections": ["albums", "tracks"],
        "defaults": {
            "lines": ["year"],
            "sort": "year",
            "descending": true
        }
    },
    "search": {
        "type": "",
        "sections": ["tracks", "albums", "artists", "playlists", "catalog"],
        "defaults": {
            "lines": ["artist", "album"]
        }
    },
    "queue": {
        "type": "tracks",
        "defaults": {
            "lines": ["artist"]
        }
    }
});
const kindIds = Object.keys(kinds);
const listLayouts = ["list", "grid", "compact"];
// an album or playlist page: the cover above its tracks, or beside them
const detailLayouts = ["stacked", "sideBySide"];
const sizes = ["s", "m", "l"];
// a custom page's limit presets, what a click on a track plays, and its icon names
const pageLimits = [10, 25, 50, 100, 200, 500];
const clickModes = ["list", "one"];
const iconPattern = /^[a-z0-9_]{1,48}$/;
// facts a track row shows at its end (End of row), never as info lines
const rowFacts = ["duration", "library"];

function isObject(v) {
    return v !== null && typeof v === "object" && !Array.isArray(v);
}

function copy(v) {
    return v === undefined ? undefined : JSON.parse(JSON.stringify(v));
}

function safeString(v, max) {
    return typeof v === "string" && v.length <= max && !/[\u0000-\u001f\u007f]/.test(v);
}

function safeScalar(v) {
    return safeString(v, 256) || typeof v === "boolean" || (typeof v === "number" && isFinite(v));
}

function inst(type, patch) {
    return Object.assign({
        "id": type.toLowerCase(),
        "type": type,
        "hidden": false,
        "placement": "auto",
        "options": {}
    }, patch ?? {});
}

function insts(list) {
    return list.map(t => typeof t === "string" ? inst(t) : t);
}

function shelf(id, type, layout, size, extra) {
    return inst(type, {
        "id": id,
        "options": Object.assign({
            "layout": layout,
            "size": size
        }, extra)
    });
}

function serviceShelf(id, which) {
    // the start page's shelf has no look of its own: each of its shelves picks one
    return inst("serviceShelf", {
        "id": id,
        "options": Object.assign({
            "source": "",
            "shelf": which
        }, which === "feed" ? {} : {
            "layout": "carousel",
            "size": "m"
        })
    });
}

function suggestedShelf(which) {
    return inst("suggested", {
        "id": "suggested-" + which.toLowerCase(),
        "options": {
            "shelf": which,
            // songs
            "layout": which === "discover" ? "lead" : "carousel",
            "size": "m"
        }
    });
}

// which of the shelves that share a type this one is, "" for a type with one shelf
function shelfWhich(shelf) {
    return shelf.type === "serviceShelf" || shelf.type === "suggested" ? shelf.options?.shelf ?? "" : "";
}

// What the setup starts Home with: these shelves, shown and in this order, each reusing the one Home has (or the default
// look when it has none); shelves it doesn't list follow unchanged. [type, which]
const setupHome = [["search", ""], ["continue", ""], ["suggested", "keepListening"], ["playlists", ""], ["suggested", "because"], ["suggested", "newReleases"], ["favoriteTracks", ""], ["recentlyAdded", ""], ["serviceShelf", "mixes"], ["mostPlayed", ""], ["suggested", "discover"], ["statistics", ""]];

function setupHomeShelves(shelves) {
    const isIt = (s, [type, which]) => s.type === type && (which !== "" ? shelfWhich(s) === which : !s.options?.source);
    const defaults = defaultSurface("home").zones.shelves;
    const made = ([type, which]) => type === "serviceShelf" ? serviceShelf("service-" + which, which) : type === "suggested" ? suggestedShelf(which) : inst(type);
    const wanted = setupHome.map(want => {
        const have = shelves.find(s => isIt(s, want)) ?? defaults.find(s => isIt(s, want)) ?? made(want);
        return have.hidden ? Object.assign({}, have, {
            "hidden": false
        }) : have;
    });
    return wanted.concat(shelves.filter(s => !setupHome.some(want => isIt(s, want))));
}

// A saved service shelf Home no longer offers becomes the app's own at its place with its look, or goes when that one
// is there; a shown one wins over a hidden own.
function withOwnShelves(shelves) {
    let out = shelves;
    for (const shelf of shelves) {
        const which = shelf.type === "serviceShelf" ? replacedShelves[shelf.options.shelf] : undefined;
        if (which === undefined)
            continue;
        const own = out.find(s => s.type === "suggested" && s.options.shelf === which);
        if (own && (shelf.hidden || !own.hidden)) {
            out = out.filter(s => s !== shelf);
            continue;
        }
        const options = Object.assign({}, shelf.options, {
            "shelf": which
        });
        delete options.source;
        const next = Object.assign({}, shelf, {
            "id": uniqueId("suggested-" + which.toLowerCase(), "suggested", out.filter(s => s !== own).map(s => s.id)),
            "type": "suggested",
            "options": options
        });
        out = out.filter(s => s !== own).map(s => s === shelf ? next : s);
    }
    return out;
}

// `list` with the entries `pick` takes replaced, in order, by `next`; the rest of `next` is appended
function replaceSlots(list, pick, next) {
    const rest = next.slice();
    const out = [];
    for (const item of list) {
        if (!pick(item))
            out.push(item);
        else if (rest.length > 0)
            out.push(rest.shift());
    }
    return out.concat(rest);
}

// the first row of a column when count rows are spread evenly, the first columns taking the extra ones
function columnStart(count, columns, index) {
    return index * Math.floor(count / columns) + Math.min(index, count % columns);
}

// not replaceSlots, which moves the shelves behind it past those a list doesn't show
function removeShelf(list, id) {
    return list.filter(s => s.id !== id);
}

// a lead tile, a ranked list and Statistics size themselves; each shelf of the combined one picks its own
function shelfHasSize(shelf) {
    if (shelf.type === "serviceShelf" && shelf.options.shelf === "feed")
        return false;
    return shelf.type !== "statistics" && ["lead", "ranked"].indexOf(shelf.options.layout) < 0;
}

// Catalogue

function isKnownType(type) {
    return shelfTypes.indexOf(type) >= 0;
}

function defaultTemplate() {
    return "%album%[ \u00b7 %year%]";
}

// the looks a Home shelf of this type offers; ranked numbers a ranking, so only Most played has it
function shelfLayouts(type, which) {
    if (type === "statistics" || which === "feed")
        return [];
    const all = ["carousel", "grid", "list", "lead"];
    return type === "mostPlayed" ? all.concat(["ranked"]) : all;
}

// {key: {values: [..] | null (any short text), default?}}
function optionSchema(id, type, which) {
    if (id !== "home" || type === "search" || type === "statistics")
        return {};
    const look = {
        "layout": {
            "values": shelfLayouts(type),
            "default": "carousel"
        },
        "size": {
            "values": sizes,
            "default": "m"
        }
    };
    if (type === "serviceShelf") {
        const service = {
            "source": {
                "values": null,
                "default": ""
            },
            "shelf": {
                "values": serviceShelves.concat(exploreShelves, Object.keys(replacedShelves)),
                "default": "mixes"
            }
        };
        if (which !== "feed")
            return Object.assign(service, look);
        // no value of these is valid, so a stored one is dropped
        const none = {
            "values": []
        };
        return Object.assign(service, {
            "layout": none,
            "size": none,
            "columns": none,
            // of each of its shelves: the usual number of a Home shelf, or all of them
            "entries": {
                "values": ["normal", "all"],
                "default": "normal"
            }
        });
    }
    if (type === "suggested")
        return Object.assign({
            "shelf": {
                "values": suggestedShelves,
                "default": "because"
            }
        }, look);
    return Object.assign({
        "source": {
            "values": null
        },
        "feed": {
            "values": null
        }
    }, look, {
        "columns": {
            "values": ["one", "auto"]
        }
    });
}

// Defaults

function defaultSurface(id) {
    if (id !== "home")
        return null;
    return {
        "zones": {
            "shelves": [inst("search"), shelf("continue", "continue", "carousel", "m"), shelf("favorites", "favoriteTracks", "list", "m"), shelf("added", "recentlyAdded", "list", "s", {
                    "columns": "auto"
                }), suggestedShelf("newReleases"), shelf("mostplayed", "mostPlayed", "ranked", "m"), serviceShelf("service-mixes", "mixes"), shelf("playlists", "playlists", "carousel", "m"), suggestedShelf("discover")]
        }
    };
}

// The player's zones, built from its options
function barZones(nowPlaying) {
    const left = ["cover", "title", "artists"].concat(nowPlaying.showAlbum ? ["album"] : [], "castTarget");
    const right = (nowPlaying.showAddToPlaylist ? [inst("addToPlaylist", {
                "placement": "keep"
            })] : []).concat("lyrics", "queue", nowPlaying.showDevice ? ["device"] : [], nowPlaying.showVolume ? ["volume"] : []);
    return {
        "left": insts(left),
        "seek": insts(["elapsed", "seekbar", "duration"]),
        "controls": insts(["shuffle", "previous", "playPause", "next", "repeat"]),
        "right": insts(right)
    };
}

// The look a new shelf of this type starts with: the one the default Home gives it, null when the default Home has
// none. `which` names a service shelf or a suggested one.
function defaultShelfLook(type, which) {
    if (type === "serviceShelf" && which === "feed")
        return {};
    const found = type === "suggested" ? suggestedShelf(which) : defaultSurface("home").zones.shelves.find(s => s.type === type && (type !== "serviceShelf" || s.options.shelf === which));
    if (!found)
        return null;
    const look = {
        "layout": found.options.layout,
        "size": found.options.size
    };
    if (found.options.columns !== undefined)
        look.columns = found.options.columns;
    return look;
}

// Cleaning

function cleanOptions(schema, stored) {
    const out = {};
    const given = isObject(stored) ? stored : {};
    for (const key of Object.keys(given).slice(0, 16)) {
        const v = given[key];
        if (!typePattern.test(key))
            continue;
        const spec = Object.prototype.hasOwnProperty.call(schema, key) ? schema[key] : undefined;
        if (spec ? (spec.values ? spec.values.indexOf(v) >= 0 : safeString(v, 256)) : safeScalar(v))
            out[key] = v;
    }
    for (const key of Object.keys(schema)) {
        if (out[key] === undefined && schema[key].default !== undefined)
            out[key] = schema[key].default;
    }
    return out;
}

function uniqueId(id, type, seen) {
    let candidate = typeof id === "string" && idPattern.test(id) ? id : "";
    if (candidate === "" || seen.indexOf(candidate) >= 0) {
        const base = type.toLowerCase().slice(0, 28);
        candidate = base;
        for (let n = 2; seen.indexOf(candidate) >= 0; n++)
            candidate = base + "-" + n;
    }
    seen.push(candidate);
    return candidate;
}

// null when stored isn't a list
function cleanZone(id, zoneId, stored, seen) {
    if (!Array.isArray(stored))
        return null;
    const out = [];
    const types = [];
    for (const x of stored.slice(0, zoneId === "shelves" ? maxShelves : maxZone)) {
        if (!isObject(x) || typeof x.type !== "string" || !typePattern.test(x.type))
            continue;
        // a page's section shows once
        if (zoneId === "sections" && types.indexOf(x.type) >= 0)
            continue;
        types.push(x.type);
        out.push({
            "id": uniqueId(x.id, x.type, seen),
            "type": x.type,
            "hidden": x.hidden === true,
            "placement": placements.indexOf(x.placement) >= 0 ? x.placement : "auto",
            "options": cleanOptions(optionSchema(id, x.type, x.options?.shelf), x.options)
        });
    }
    return out;
}

// The effective surface: every zone of the catalogue, a missing zone at its default. Zones this version
// doesn't know are left out here; setSurface keeps them in the stored form.
function cleanSurface(id, stored) {
    const zones = surfaceZones[id];
    if (!zones)
        return null;
    const given = isObject(stored) ? stored : {};
    const storedZones = isObject(given.zones) ? given.zones : {};
    const defaults = defaultSurface(id).zones;
    const seen = [];
    const out = {
        "zones": {}
    };
    for (const z of zones)
        out.zones[z] = cleanZone(id, z, storedZones[z], seen) ?? cleanZone(id, z, defaults[z], seen);
    if (id === "home")
        out.zones.shelves = withOwnShelves(out.zones.shelves);
    return out;
}

// The player's and the full view's options: what each can be, the first is the default
const nowPlayingOptions = dict({
    "playerLook": playerLooks,
    "layout": viewLayouts,
    "ambient": [false, true],
    "controls": controlForms,
    "seekbar": seekbarStyles,
    "seekHandle": seekHandles,
    "seekWavy": [true, false],
    "showAlbum": [false, true],
    "showAddToPlaylist": [true, false],
    "showDevice": [true, false],
    "showVolume": [true, false]
});

function cleanNowPlaying(stored) {
    const given = isObject(stored) ? stored : {};
    // the removed Attached look is a Card now
    const look = given.playerLook === "attached" ? "card" : given.playerLook;
    const out = {};
    for (const key of Object.keys(nowPlayingOptions)) {
        const value = key === "playerLook" ? look : given[key];
        out[key] = nowPlayingOptions[key].indexOf(value) >= 0 ? value : nowPlayingOptions[key][0];
    }
    return out;
}

function isTrackKind(kind) {
    return (kinds[kind] ?? {}).type === "tracks";
}

const maxRules = 32;
const ruleTypes = ["tracks", "albums", "artists"];
// a column's width multiplier: S, M, L as the Width row sets them; a drag writes any value between the bounds
const columnSizes = {
    "s": 0.7,
    "m": 1,
    "l": 1.5
};
const columnSizeRange = [0.4, 3];

// the text columns made from a template that older versions had: "custom" first, then "custom:<id>"
function isCustomLine(line) {
    return line === "custom" || typeof line === "string" && line.startsWith("custom:");
}

function cleanLines(kind, lines) {
    const out = [];
    for (const line of lines.slice(0, 16)) {
        if (!safeString(line, 32) || line === "" || isCustomLine(line) || out.indexOf(line) >= 0 || isTrackKind(kind) && rowFacts.indexOf(line) >= 0)
            continue;
        out.push(line);
    }
    return out;
}

function cleanLineOptions(stored) {
    const out = {};
    for (const key of Object.keys(stored).slice(0, 32)) {
        const e = stored[key];
        if (!isObject(e) || !typePattern.test(key))
            continue;
        const entry = {};
        if (safeString(e.sort, 32) && typePattern.test(e.sort) && !isCustomLine(e.sort))
            entry.sort = e.sort;
        if (typeof e.size === "number" && isFinite(e.size))
            entry.size = Math.min(columnSizeRange[1], Math.max(columnSizeRange[0], e.size));
        if (Object.keys(entry).length > 0)
            out[key] = entry;
    }
    return out;
}

// A filter rule's value: a scalar, or a list of them with null for a blank end of a range. Anything else is
// dropped and the rule stays, without a value.
function cleanRuleValue(v) {
    if (safeScalar(v))
        return v;
    if (Array.isArray(v) && v.length <= maxRules && v.every(e => e === null || safeScalar(e)))
        return v.slice();
    return undefined;
}

// What a rule means is checked in Rules.js against this version; a rule it doesn't know is kept here.
function cleanRules(stored) {
    const given = Array.isArray(stored.list) ? stored.list : [];
    return {
        "match": stored.match === "any" ? "any" : "all",
        "list": given.filter(r => isObject(r) && safeString(r.field, 32) && typePattern.test(r.field) && safeString(r.op, 32) && typePattern.test(r.op)).slice(0, maxRules).map(r => {
            const out = {
                "field": r.field,
                "op": r.op
            };
            const value = cleanRuleValue(r.value);
            if (value !== undefined)
                out.value = value;
            return out;
        })
    };
}

// Filters from before rules, and the locked filters of a page saved as a view. They hold on top of the rules,
// which a list matching any of two or more can't say, so there they stay filters.
function upgradeFilters(kind, stored) {
    const f = stored.filters;
    if (!isObject(f) || ruleTypes.indexOf(kinds[kind].type) < 0)
        return stored;
    const added = [];
    if (safeString(f.library, 256) && f.library !== "")
        added.push({
            "field": "library",
            "op": "isAny",
            "value": [f.library]
        });
    if (safeString(f.genre, 256) && f.genre !== "")
        added.push({
            "field": "genre",
            "op": "isAny",
            "value": [f.genre]
        });
    if (f.favorites === true)
        added.push({
            "field": "favorite",
            "op": "is",
            "value": true
        });
    const rules = cleanRules(isObject(stored.rules) ? stored.rules : {});
    if (added.length > 0 && rules.match === "any" && rules.list.length > 1)
        return stored;
    const out = Object.assign({}, stored);
    delete out.filters;
    if (added.length > 0)
        out.rules = {
            "match": "all",
            "list": added.concat(rules.list)
        };
    return out;
}

// what a click on a column's header sorts by: its own key unless Sort by says otherwise
function columnSort(o, line) {
    return o.lineOptions?.[line]?.sort ?? line;
}

// the keys the sort menu of a list without a header offers, once each: the number column's, then the built-in
// ones with the title column's own sort; the current key stays listed
function sortKeys(o, orderKey, builtin, current) {
    const keys = (orderKey !== "" ? [orderKey] : []).concat(builtin.map(key => key === "title" ? columnSort(o, "title") : key));
    if (current !== "")
        keys.push(current);
    return keys.filter((key, i) => keys.indexOf(key) === i);
}

function columnSize(o, line) {
    return o.lineOptions?.[line]?.size ?? 1;
}

// the options with these columns' widths set (1 removes the stored size, and an entry left empty goes with it)
function withColumnSizes(o, sizes) {
    const lineOptions = Object.assign({}, o.lineOptions);
    for (const line of Object.keys(sizes)) {
        const entry = Object.assign({}, lineOptions[line]);
        if (sizes[line] === 1)
            delete entry.size;
        else
            entry.size = sizes[line];
        if (Object.keys(entry).length > 0)
            lineOptions[line] = entry;
        else
            delete lineOptions[line];
    }
    return Object.assign({}, o, {
        "lineOptions": lineOptions
    });
}

// "s", "m" or "l" for a width the Width row sets, "" for a dragged one
function sizeName(size) {
    return Object.keys(columnSizes).find(k => columnSizes[k] === size) ?? "";
}

function sizeValue(name) {
    return columnSizes[name];
}

// a section the user set nothing of; in a kind with `auto` it follows the window
function newSection(kind, type) {
    return inst(type, kinds[kind].auto ? {
        "options": {
            "auto": true
        }
    } : {});
}

// Library's Folders tab became Sources. Left on it was nobody's choice, so it follows the window.
function withSources(section) {
    if (!isObject(section) || section.type !== "folders")
        return section;
    return inst("sources", section.hidden === true ? {
        "hidden": true
    } : {
        "options": {
            "auto": true
        }
    });
}

// Library's tabs as they show. A tab the user hasn't set follows the window: a page with its own entry in the
// navigation (navPages) isn't a tab as well, and Sources shows from two sources on, or for one with folders to browse.
function libraryTabs(sections, navPages, sources, folders) {
    const out = sections.map(s => s.options.auto !== true ? s : Object.assign({}, s, {
            "hidden": s.type === "sources" ? sources < 2 && !folders : navPages.indexOf(s.type) >= 0
        }));
    if (out.length > 0 && out.every(s => s.hidden))
        out[0] = Object.assign({}, out[0], {
            "hidden": false
        });
    return out;
}

// `sections` with one of them turned on or off by the user, which stops it following
function withTab(sections, type, hidden) {
    return sections.map(s => {
        if (s.type !== type)
            return s;
        const options = Object.assign({}, s.options);
        delete options.auto;
        return Object.assign({}, s, {
            "hidden": hidden,
            "options": options
        });
    });
}

function cleanSections(kind, stored) {
    const known = kinds[kind].sections;
    const current = kind === "collection" ? stored.map(withSources) : stored;
    const out = cleanZone("sections", "sections", current.filter(s => isObject(s) && known.indexOf(s.type) >= 0), []);
    for (const type of known) {
        if (!out.some(s => s.type === type))
            out.push(newSection(kind, type));
    }
    if (!kinds[kind].emptyAllowed && out.every(s => s.hidden))
        out[0].hidden = false;
    return out;
}

// A list options record, only the valid keys that are present. Unknown scalar keys are kept.
function cleanListOptions(kind, stored) {
    const out = {};
    if (!isObject(stored) || !kinds[kind])
        return out;
    stored = upgradeFilters(kind, stored);
    for (const key of Object.keys(stored).slice(0, 32)) {
        const v = stored[key];
        switch (key) {
        case "lineOptions":
            if (isObject(v))
                out.lineOptions = cleanLineOptions(v);
            break;
        case "rules":
            if (isObject(v))
                out.rules = cleanRules(v);
            break;
        case "layout":
            if (listLayouts.indexOf(v) >= 0)
                out.layout = v;
            break;
        case "tileSize":
            if (sizes.indexOf(v) >= 0)
                out.tileSize = v;
            break;
        case "lines":
        case "tileLines":
            if (Array.isArray(v))
                out[key] = cleanLines(kind, v);
            break;
        case "sort":
        case "group":
            if (safeString(v, 32) && !isCustomLine(v))
                out[key] = v;
            break;
        case "descending":
        case "shuffleButton":
        case "ranked":
        case "collectionTiles":
        case "subscriptions":
        case "allArtists":
            if (typeof v === "boolean")
                out[key] = v;
            break;
        case "limit":
            if (pageLimits.indexOf(v) >= 0)
                out.limit = v;
            break;
        case "detailLayout":
            if (detailLayouts.indexOf(v) >= 0)
                out.detailLayout = v;
            break;
        case "click":
            if (clickModes.indexOf(v) >= 0)
                out.click = v;
            break;
        case "filters":
            if (isObject(v)) {
                const f = {};
                if (safeString(v.library, 256))
                    f.library = v.library;
                if (safeString(v.genre, 256))
                    f.genre = v.genre;
                if (typeof v.favorites === "boolean")
                    f.favorites = v.favorites;
                out.filters = f;
            }
            break;
        case "sections":
            if (Array.isArray(v) && kinds[kind].sections)
                out.sections = cleanSections(kind, v);
            break;
        default:
            if (typePattern.test(key) && safeScalar(v))
                out[key] = v;
        }
    }
    return out;
}

// pages this version no longer has; their navigation entries are dropped
const retiredPages = ["libraries", "history", "stats", "genres"];

function retiredEntry(e) {
    return isObject(e) && e.kind === "page" && retiredPages.indexOf(e.target) >= 0;
}

function cleanNavigation(stored) {
    if (!Array.isArray(stored))
        return [];
    return stored.slice(0, maxList).filter(e => isObject(e) && safeString(e.key, 300) && safeString(e.kind, 32) && safeString(e.target, 256) && !retiredEntry(e)).map(e => {
        const out = {
            "key": e.key,
            "kind": e.kind,
            "target": e.target,
            "label": safeString(e.label, 256) ? e.label : "",
            "hidden": e.hidden === true
        };
        if (safeString(e.name, 256))
            out.name = e.name;
        return out;
    });
}

function cleanSavedViews(stored) {
    if (!Array.isArray(stored))
        return [];
    return stored.slice(0, maxList).filter(v => isObject(v) && safeString(v.id, 64) && safeString(v.name, 256) && typeDefaults[v.type] !== undefined).map(v => {
        const out = {
            "id": v.id,
            "name": v.name,
            "type": v.type,
            "options": cleanListOptions(v.type, v.options)
        };
        if (typeof v.icon === "string" && iconPattern.test(v.icon))
            out.icon = v.icon;
        return out;
    });
}

function overrideKind(key) {
    return key.split(":")[0];
}

function cleanLists(stored) {
    const given = isObject(stored) ? stored : {};
    const out = {
        "defaults": {},
        "overrides": {}
    };
    const defaults = isObject(given.defaults) ? given.defaults : {};
    for (const kind of kindIds) {
        if (isObject(defaults[kind]))
            out.defaults[kind] = cleanListOptions(kind, defaults[kind]);
    }
    const overrides = isObject(given.overrides) ? given.overrides : {};
    for (const key of Object.keys(overrides).slice(0, maxOverrides)) {
        const kind = overrideKind(key);
        if (keyPattern.test(key) && safeString(key, 300) && kinds[kind] && (kinds[kind].multi === true) === (key !== kind))
            out.overrides[key] = cleanListOptions(kind, overrides[key]);
    }
    return out;
}

// Effective layout

function effective(stored) {
    const given = isObject(stored) ? stored : {};
    const surfaces = isObject(given.surfaces) ? given.surfaces : {};
    const out = {
        "nowPlaying": cleanNowPlaying(given.nowPlaying),
        "surfaces": {},
        "lists": cleanLists(given.lists),
        "navigation": cleanNavigation(given.navigation),
        "savedViews": cleanSavedViews(given.savedViews)
    };
    for (const id of surfaceIds)
        out.surfaces[id] = cleanSurface(id, surfaces[id]);
    out.surfaces.bar = {
        "zones": barZones(out.nowPlaying)
    };
    return out;
}

// next with each part and surface that didn't change replaced by prev's object, so views built
// from them aren't rebuilt (a random shelf keeps its order)
function keepUnchanged(prev, next) {
    if (!isObject(prev))
        return next;
    const same = (a, b) => JSON.stringify(a) === JSON.stringify(b);
    const out = {};
    for (const key of Object.keys(next)) {
        if (same(prev[key], next[key])) {
            out[key] = prev[key];
        } else if (key === "surfaces") {
            out[key] = {};
            for (const id of Object.keys(next[key]))
                out[key][id] = isObject(prev[key]) && same(prev[key][id], next[key][id]) ? prev[key][id] : next[key][id];
        } else {
            out[key] = next[key];
        }
    }
    return out;
}

// Lists: a kind's default, and a page's options (the kind default with the page's change)

function mergeOptions(base, change) {
    const out = Object.assign({}, base, change);
    out.filters = Object.assign({}, base.filters, change.filters ?? {});
    return out;
}

function builtinOptions(kind) {
    const k = kinds[kind];
    const out = mergeOptions(mergeOptions({
        "layout": "list",
        "tileSize": "m",
        "lines": [],
        "lineOptions": {},
        "sort": "name",
        "descending": false,
        "rules": {
            "match": "all",
            "list": []
        },
        "filters": {
            "library": "",
            "genre": "",
            "favorites": false
        }
    }, typeDefaults[k.type] ?? {}), k.defaults ?? {});
    if (k.sections)
        out.sections = k.sections.map(s => (k.hiddenSections ?? []).indexOf(s) >= 0 ? inst(s, {
                "hidden": true
            }) : newSection(kind, s));
    return out;
}

function overrideKey(kind, itemId) {
    const k = kinds[kind];
    if (!k)
        return "";
    if (!k.multi)
        return kind;
    return itemId ? kind + ":" + itemId : "";
}

function kindDefault(eff, kind) {
    if (!kinds[kind])
        return null;
    return mergeOptions(builtinOptions(kind), eff.lists.defaults[kind] ?? {});
}

function savedViewOptions(eff, view) {
    return mergeOptions(kindDefault(eff, view.type), view.options ?? {});
}

function pageOptions(eff, kind, itemId) {
    const base = kindDefault(eff, kind);
    if (!base)
        return null;
    const key = overrideKey(kind, itemId);
    return key === "" ? base : mergeOptions(base, eff.lists.overrides[key] ?? {});
}

// the keys of o that differ from base, filters one by one
function diff(base, o) {
    const out = {};
    for (const key of Object.keys(o)) {
        const value = key === "filters" ? diff(base.filters ?? {}, o.filters) : o[key];
        if (key === "filters" ? Object.keys(value).length > 0 : JSON.stringify(value) !== JSON.stringify(base[key]))
            out[key] = value;
    }
    return out;
}

// Writing: each returns a new stored layout

function base(stored) {
    const out = isObject(stored) ? copy(stored) : {};
    out.version = version;
    if (!(out.navigationFormat > navigationFormat))
        out.navigationFormat = navigationFormat;
    if (Array.isArray(out.navigation))
        out.navigation = out.navigation.filter(e => !retiredEntry(e));
    return out;
}

function child(obj, key) {
    if (!isObject(obj[key]))
        obj[key] = {};
    return obj[key];
}

function setSurface(stored, id, value) {
    if (!surfaceZones[id])
        return base(stored);
    const out = base(stored);
    const surfaces = child(out, "surfaces");
    const next = cleanSurface(id, value);
    const old = isObject(surfaces[id]) && isObject(surfaces[id].zones) ? surfaces[id].zones : {};
    next.zones = Object.assign({}, old, next.zones);
    surfaces[id] = next;
    return out;
}

function resetSurface(stored, id) {
    const out = base(stored);
    if (isObject(out.surfaces))
        delete out.surfaces[id];
    return out;
}

function setPageOptions(stored, kind, itemId, options) {
    const out = base(stored);
    const key = overrideKey(kind, itemId);
    if (key === "")
        return out;
    const eff = effective(stored);
    const change = diff(kindDefault(eff, kind), cleanListOptions(kind, options));
    const overrides = child(child(out, "lists"), "overrides");
    if (Object.keys(change).length === 0)
        delete overrides[key];
    else
        overrides[key] = change;
    return out;
}

// patch over the options of a page, a kind's default (allScope) or a saved view ({kind, itemId, allScope, view}).
// A saved view that is gone changes nothing.
function setOptionsAt(stored, target, patch) {
    const eff = effective(stored);
    if (target.view) {
        return setList(stored, "savedViews", eff.savedViews.map(v => v.id === target.view ? Object.assign({}, v, {
                "options": Object.assign({}, savedViewOptions(eff, v), patch)
            }) : v));
    }
    if (target.allScope)
        return setKindDefault(stored, target.kind, Object.assign({}, kindDefault(eff, target.kind), patch));
    return setPageOptions(stored, target.kind, target.itemId, Object.assign({}, pageOptions(eff, target.kind, target.itemId), patch));
}

function resetPageOptions(stored, kind, itemId) {
    const out = base(stored);
    const key = overrideKey(kind, itemId);
    if (key !== "" && isObject(out.lists) && isObject(out.lists.overrides))
        delete out.lists.overrides[key];
    return out;
}

function setKindDefault(stored, kind, options) {
    const out = base(stored);
    if (!kinds[kind])
        return out;
    const change = diff(builtinOptions(kind), cleanListOptions(kind, options));
    const defaults = child(child(out, "lists"), "defaults");
    if (Object.keys(change).length === 0)
        delete defaults[kind];
    else
        defaults[kind] = change;
    return out;
}

// everything back to the defaults except the saved views
function resetAll(stored) {
    const given = isObject(stored) ? stored : {};
    const out = setList({
        "navigationFormat": given.navigationFormat
    }, "savedViews", given.savedViews);
    // a reset player look is Floating, not something to migrate again
    if (given.looksFormat >= looksFormat)
        out.looksFormat = looksFormat;
    if (given.homeFormat >= homeFormat)
        out.homeFormat = homeFormat;
    return out;
}

function setNowPlaying(stored, patch) {
    const out = base(stored);
    const given = isObject(patch) ? patch : {};
    const next = isObject(out.nowPlaying) ? out.nowPlaying : {};
    for (const key of Object.keys(nowPlayingOptions)) {
        if (nowPlayingOptions[key].indexOf(given[key]) >= 0)
            next[key] = given[key];
    }
    out.nowPlaying = next;
    return out;
}

// navigation, savedViews: an empty list is the default
function setList(stored, key, list) {
    const out = base(stored);
    if (!Array.isArray(list) || list.length === 0)
        delete out[key];
    else
        out[key] = copy(list);
    return out;
}

// The stored form of a layout from outside (an import): every known piece cleaned, the rest dropped.
function sanitize(stored) {
    const given = isObject(stored) ? stored : {};
    const out = {
        "version": version,
        "navigationFormat": navigationFormat
    };
    if (given.looksFormat >= looksFormat)
        out.looksFormat = looksFormat;
    if (given.homeFormat >= homeFormat)
        out.homeFormat = homeFormat;
    if (isObject(given.nowPlaying))
        out.nowPlaying = cleanNowPlaying(given.nowPlaying);
    if (isObject(given.surfaces)) {
        out.surfaces = {};
        for (const id of surfaceIds) {
            if (isObject(given.surfaces[id]))
                out.surfaces[id] = cleanSurface(id, given.surfaces[id]);
        }
    }
    if (isObject(given.lists))
        out.lists = cleanLists(given.lists);
    if (Array.isArray(given.navigation))
        out.navigation = cleanNavigation(given.navigation);
    if (Array.isArray(given.savedViews))
        out.savedViews = cleanSavedViews(given.savedViews);
    return out;
}

// {problem: "", layout} or {problem: "tooLarge" | "notJson" | "notLayout"}. prepare(raw), optional, upgrades a file
// from an older version before the cleaning drops what it would upgrade.
function parseImport(text, prepare) {
    if (typeof text !== "string" || text.length > 1048576)
        return {
            "problem": "tooLarge"
        };
    let raw;
    try {
        raw = JSON.parse(text);
    } catch (e) {
        return {
            "problem": "notJson"
        };
    }
    if (!isObject(raw) || typeof raw.version !== "number")
        return {
            "problem": "notLayout"
        };
    return {
        "problem": "",
        "layout": sanitize(prepare ? prepare(raw) : raw)
    };
}

// The view the side panel toggle opens: the remembered one when the surface still offers it, else the first of the
// offered ones (the queue when nothing was chosen), "" when there are none.
function sidePanelView(views, remembered) {
    if (views.length === 0)
        return "";
    return views.indexOf(remembered) >= 0 ? remembered : views.indexOf("queue") >= 0 ? "queue" : views[0];
}

// The full view's open panes from the state file, the last opened last: known names once each, the lyrics only while on
function viewPanes(remembered, lyricsOn) {
    return String(remembered ?? "").split(" ").filter((p, i, all) => (p === "queue" || p === "lyrics" && lyricsOn) && all.indexOf(p) === i);
}

// The open panes after a toggle of one. With room for one only the last opened shows, so a toggle leaves one or none.
function toggleViewPane(open, pane, single) {
    if (single)
        return open[open.length - 1] === pane ? [] : [pane];
    return open.indexOf(pane) >= 0 ? open.filter(p => p !== pane) : open.concat([pane]);
}
