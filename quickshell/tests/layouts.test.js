// node quickshell/tests/layouts.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "").replace(/^\.import .*$/m, "");
const Layouts = new Function(read("Layouts.js") + "; return { columnStart, removeShelf, shelfHasSize, suggestedShelf, serviceShelf, viewPanes, toggleViewPane, effective, isKnownType, setSurface, setPageOptions, setKindDefault, pageOptions, savedViewOptions, kindDefault, parseImport, cleanSurface, resetAll, keepUnchanged, setNowPlaying, sidePanelView, columnSort, sortKeys, columnSize, withColumnSizes, sizeName, sizeValue, setOptionsAt, setupHomeShelves, shelfLayouts, defaultShelfLook, optionSchema, version, looksFormat, maxZone, maxOverrides, playerLooks, dict, kinds, isObject, copy, inst, defaultSurface, cleanZone, cleanListOptions, builtinOptions, diff, libraryTabs, withTab, sanitize };")();
const M = new Function("Layouts", read("LayoutMigrations.js") + "; return { migrate, needsMigration, migrateLooks, extraTop, artColorMode };")(Layouts);
const L = Object.assign({}, Layouts, M);
const edited = require("./old-settings.js");

const types = list => list.filter(i => !i.hidden).map(i => i.type);
const zoneTypes = (eff, id, zone) => types(eff.surfaces[id].zones[zone]);

// a list's rows are spread evenly over its columns, the first ones taking the extra rows
{
    const cases = [
        [6, 2, [3, 3]],
        [7, 2, [4, 3]],
        [10, 2, [5, 5]],
        [11, 3, [4, 4, 3]],
        [4, 3, [2, 1, 1]],
        [5, 1, [5]],
        [0, 1, [0]],
    ];
    for (const [count, columns, want] of cases) {
        const rows = want.map((_, i) => L.columnStart(count, columns, i + 1) - L.columnStart(count, columns, i));
        assert.deepStrictEqual(rows, want, count + " in " + columns);
        assert.strictEqual(L.columnStart(count, columns, 0), 0);
    }
}

// Cleaning: the file is never trusted
{
    const many = Array.from({
        "length": 80
    }, () => ({
                "type": "search"
            }));
    assert.strictEqual(L.cleanSurface("home", {
        "zones": {
            "shelves": many
        }
    }).zones.shelves.length, 64, "zones are capped");
    const cleaned = L.cleanSurface("home", {
        "zones": {
            "shelves": [
                {
                    "id": "Bad Id",
                    "type": "search",
                    "placement": "sideways",
                    "hidden": "yes"
                },
                {
                    "id": "x",
                    "type": "continue"
                },
                {
                    "id": "x",
                    "type": "playlists"
                },
                {
                    "type": "evil\u0000"
                },
                "search", null,
                {
                    "type": "fromTheFuture",
                    "options": {
                        "speed": 3,
                        "nested": {
                            "a": 1
                        },
                        "bad key": 1
                    }
                }
            ]
        }
    }).zones.shelves;
    assert.deepStrictEqual(cleaned.map(i => i.type), ["search", "continue", "playlists", "fromTheFuture"]);
    assert.deepStrictEqual(cleaned.map(i => i.id), ["search", "x", "playlists", "fromthefuture"]);
    assert.deepStrictEqual([cleaned[0].placement, cleaned[0].hidden], ["auto", false]);
    assert.deepStrictEqual([cleaned[3].options.speed, "nested" in cleaned[3].options, "bad key" in cleaned[3].options], [3, false, false], "unknown types and plain unknown options are kept");
    assert.deepStrictEqual(zoneTypes({
        "surfaces": {
            "home": L.cleanSurface("home", {
                "zones": {
                    "shelves": {
                        "length": 1
                    }
                }
            })
        }
    }, "home", "shelves"), zoneTypes(L.effective({}), "home", "shelves"), "a non-list zone is the default");
    assert.strictEqual(L.cleanSurface("bar", {}), null, "the player is no stored surface");

    const lists = L.effective({
        "lists": {
            "overrides": {
                "tracks": {
                    "layout": "spiral",
                    "lines": ["artist", "artist", "duration", 5, "x\u0007"],
                    "sort": "a".repeat(40),
                    "filters": {
                        "library": 3,
                        "favorites": true
                    },
                    "extra": "kept"
                },
                "playlist": {
                    "sort": "title"
                },
                "albums:1": {
                    "sort": "title"
                },
                "playlist:p1": {
                    "sort": "title"
                },
                "favorites": {
                    "sections": [
                        {
                            "type": "albums",
                            "hidden": true
                        },
                        {
                            "type": "tracks",
                            "hidden": true
                        },
                        {
                            "type": "artists",
                            "hidden": true
                        },
                        {
                            "type": "spam"
                        }
                    ]
                }
            }
        }
    }).lists;
    assert.deepStrictEqual(lists.overrides.tracks, {
        "lines": ["artist"],
        "rules": {
            "match": "all",
            "list": [
                {
                    "field": "favorite",
                    "op": "is",
                    "value": true
                }
            ]
        },
        "extra": "kept"
    });
    assert.deepStrictEqual(Object.keys(lists.overrides), ["tracks", "playlist:p1", "favorites"], "keys must match the kind");
    const sections = lists.overrides.favorites.sections;
    assert.deepStrictEqual(sections.map(s => s.type), ["albums", "tracks", "artists"]);
    assert.ok(sections.some(s => !s.hidden), "one section stays visible");
}

// Lines a page shows when nothing changed them
const lineCases = [["search tracks", "search", ["artist", "album"]], ["tracks", "tracks", ["artist", "album"]], ["album: the track artist on every row", "album", ["artist"]]];
for (const [name, kind, expected] of lineCases)
    assert.deepStrictEqual(L.pageOptions(L.effective({}), kind, "").lines, expected, name);

// An empty list meant "the defaults" in the old model
const emptyCases = [["no home shelves",
        {
            "homeShelves": []
        },
            eff => zoneTypes(eff, "home", "shelves"), zoneTypes(L.effective({}), "home", "shelves")]];
for (const [name, old, pick, expected] of emptyCases)
    assert.deepStrictEqual(pick(L.effective(L.migrate(old))), expected, name);

// Names on Object.prototype are not catalogue entries
const protoCases = [["saved view type", () => L.effective({
                "savedViews": [
                    {
                        "id": "v",
                        "name": "v",
                        "type": "constructor"
                    },
                    {
                        "id": "w",
                        "name": "w",
                        "type": "__proto__"
                    }
                ]
            }).savedViews.length, 0], ["list override key", () => Object.keys(L.effective({
                "lists": {
                    "overrides": {
                        "constructor": {
                            "layout": "grid"
                        }
                    }
                }
            }).lists.overrides).length, 0]];
for (const [name, run, expected] of protoCases)
    assert.deepStrictEqual(run(), expected, name);

// A write keeps the objects of what it didn't change
{
    const before = L.effective({});
    const after = L.keepUnchanged(before, L.effective(L.setNowPlaying({}, {
        "showVolume": false
    })));
    assert.strictEqual(after.surfaces.home, before.surfaces.home);
    assert.notStrictEqual(after.surfaces.bar, before.surfaces.bar);
    assert.deepStrictEqual(zoneTypes(after, "bar", "right"), ["addToPlaylist", "lyrics", "queue", "device"]);
}

// Lists: a page's change is what differs from its kind's default
{
    let layout = L.setPageOptions({}, "playlist", "p1", Object.assign(L.kindDefault(L.effective({}), "playlist"), {
        "sort": "title"
    }));
    assert.deepStrictEqual(layout.lists.overrides["playlist:p1"], {
        "sort": "title"
    });
    layout = L.setKindDefault(layout, "playlist", {
        "layout": "compact"
    });
    const eff = L.effective(layout);
    assert.strictEqual(L.pageOptions(eff, "playlist", "p1").layout, "compact", "a change keeps following the default");
    assert.strictEqual(L.pageOptions(eff, "playlist", "p2").sort, "position");
}

// Reset all keeps only the saved views
{
    assert.deepStrictEqual(L.resetAll(L.migrate(edited)), {
        "version": 2,
        "navigationFormat": 2,
        "savedViews": edited.savedViews
    });
}

// Player look: only known values are stored
{
    assert.strictEqual(L.effective(L.setNowPlaying({}, {
        "playerLook": "x"
    })).nowPlaying.playerLook, "floating");
    assert.strictEqual(L.effective(L.setNowPlaying({}, {
        "playerLook": "card"
    })).nowPlaying.playerLook, "card");
    assert.strictEqual(L.effective({
        "nowPlaying": {
            "playerLook": "attached"
        }
    }).nowPlaying.playerLook, "card", "the retired Attached look is a Card");
    assert.deepStrictEqual(L.effective({
        "nowPlaying": {
            "playerLook": "pill",
            "ambient": "yes",
            "controls": "dock",
            "layout": "top",
            "seekbar": "waveform",
            "seekHandle": "round",
            "seekWavy": "off"
        }
    }).nowPlaying, {
        "playerLook": "floating",
        "layout": "side",
        "ambient": false,
        "controls": "card",
        "seekbar": "slider",
        "seekHandle": "bar",
        "seekWavy": true,
        "showAlbum": false,
        "showAddToPlaylist": true,
        "showDevice": true,
        "showVolume": true
    }, "unknown values read as the defaults");
}

// Retired keys of an imported or stored layout are dropped from the effective Now playing and kept raw in the file
{
    const retired = {
        "start": "side",
        "openPane": "queue",
        "paneTabs": false,
        "queueHeader": false,
        "playerLook": "floating",
        "ambient": true
    };
    const eff = L.effective({
        "nowPlaying": retired
    }).nowPlaying;
    for (const key of ["start", "openPane", "paneTabs", "queueHeader"])
        assert.ok(!(key in eff), key + " is no longer part of Now playing");
    assert.deepStrictEqual([eff.playerLook, eff.ambient], ["floating", true]);
    const patched = L.setNowPlaying({
        "nowPlaying": retired
    }, {
        "start": "bar",
        "openPane": "lyrics",
        "paneTabs": true,
        "ambient": false
    });
    assert.deepStrictEqual([patched.nowPlaying.start, patched.nowPlaying.openPane, patched.nowPlaying.paneTabs, patched.nowPlaying.ambient], ["side", "queue", false, false], "a patch never writes the retired keys");
    assert.strictEqual(L.migrate({
        "nowPlaying": {
            "start": "side"
        }
    }).nowPlaying, undefined, "an old start is not carried over");
}

// The side panel layout no longer picks One panel ("tabs") or Two panels ("buttons"): a file with either loads without the
// key, keeps the rest, and the pane that was open last still opens
{
    const kept = {
        "playerLook": "card",
        "layout": "side",
        "ambient": true,
        "controls": "integrated",
        "seekbar": "bar",
        "seekHandle": "dot",
        "seekWavy": false,
        "showAlbum": true,
        "showAddToPlaylist": false,
        "showDevice": true,
        "showVolume": false
    };
    for (const form of ["tabs", "buttons"]) {
        const stored = {
            "version": 2,
            "looksFormat": 3,
            "nowPlaying": Object.assign({
                "sidePanes": form
            }, kept)
        };
        assert.deepStrictEqual(L.effective(L.migrateLooks(stored)).nowPlaying, kept, form);
        assert.deepStrictEqual(L.parseImport(JSON.stringify(stored), raw => L.migrateLooks(raw)).layout.nowPlaying, kept, form + " imported");
    }
    for (const pane of ["lyrics", "queue"])
        assert.deepStrictEqual(L.viewPanes(pane, true), [pane]);
}

// Import
const imports = [["not JSON", "{", "notJson"], ["not a layout", "[1]", "notLayout"], ["no version", "{}", "notLayout"], ["too large", " ".repeat(1048577), "tooLarge"], ["a layout", JSON.stringify(L.migrate(edited)), ""]];
for (const [name, text, problem] of imports)
    assert.strictEqual(L.parseImport(text).problem, problem, name);
assert.deepStrictEqual(L.effective(L.parseImport(JSON.stringify(L.migrate(edited))).layout).surfaces.home, L.effective(L.migrate(edited)).surfaces.home, "an export imports to the same layout");

// column widths and sorting; the custom columns of older versions are dropped on reading
{
    const read = record => L.kindDefault(L.effective(L.setKindDefault({}, "tracks", record)), "tracks");
    const got = read({
        "lines": ["artist", "custom:k1", "custom", "year"],
        "sort": "custom:k1",
        "lineTemplate": "%year%",
        "lineOptions": {
            "title": {
                "size": 1.5
            },
            "custom:k1": {
                "title": "Release",
                "template": "%album%",
                "size": 1
            },
            "artist": {
                "size": 0.01,
                "sort": "custom:k1"
            },
            "bad key": {
                "size": 1
            },
            "year": "text"
        }
    });
    assert.deepStrictEqual(got.lines, ["artist", "year"]);
    assert.strictEqual(got.sort, L.kindDefault(L.effective({}), "tracks").sort, "a sort on a custom column falls back to the kind's");
    assert.deepStrictEqual(got.lineOptions, {
        "title": {
            "size": 1.5
        },
        "artist": {
            "size": 0.4
        }
    });

    const o = {
        "lines": ["artist"],
        "lineOptions": {
            "artist": {
                "sort": "albumArtist"
            }
        }
    };
    assert.strictEqual(L.columnSort(o, "artist"), "albumArtist", "Sort by changes what a header sorts");
    assert.strictEqual(L.columnSort(o, "album"), "album", "no Sort by means its own key");
    assert.strictEqual(L.columnSize(o, "artist"), 1);
    assert.deepStrictEqual(["s", "m", "l"].map(k => L.sizeName(({
                "s": 0.7,
                "m": 1,
                "l": 1.5
            })[k])), ["s", "m", "l"]);
    assert.strictEqual(L.sizeName(1.2), "", "a dragged width lights no preset");
    assert.deepStrictEqual(["s", "m", "l"].map(L.sizeValue), [0.7, 1, 1.5]);
}

// Filter rules
{
    const rule = (field, op, value) => ({
                field,
                op,
                value
            });
    const genre = rule("genre", "isAny", ["Rock", "Metal"]);
    const stored = rules => ({
                "lists": {
                    "overrides": {
                        "tracks": {
                            rules
                        }
                    }
                }
            });
    const clean = rules => L.effective(stored(rules)).lists.overrides.tracks.rules;

    // the file's round trip through a page edit
    const written = L.setPageOptions({}, "tracks", "", Object.assign({}, L.pageOptions(L.effective({}), "tracks", ""), {
        "rules": {
            "match": "any",
            "list": [genre, rule("year", "between", [1990, null])]
        }
    }));
    const read = L.pageOptions(L.effective(JSON.parse(JSON.stringify(written))), "tracks", "");
    assert.strictEqual(read.rules.match, "any");
    assert.deepStrictEqual(read.rules.list, [genre, rule("year", "between", [1990, null])], "a blank end of a range is kept");
    assert.deepStrictEqual(Object.keys(L.setPageOptions({}, "tracks", "", L.pageOptions(L.effective({}), "tracks", "")).lists?.overrides ?? {}), [], "no rules is no change");

    // a page's rules replace the kind's
    const withDefault = L.setKindDefault({}, "albums", Object.assign({}, L.kindDefault(L.effective({}), "albums"), {
        "rules": {
            "match": "all",
            "list": [genre]
        }
    }));
    const onPage = L.setPageOptions(withDefault, "genre", "Rock", Object.assign({}, L.pageOptions(L.effective(withDefault), "genre", "Rock"), {
        "rules": {
            "match": "all",
            "list": [rule("year", "is", 1)]
        }
    }));
    assert.strictEqual(L.pageOptions(L.effective(withDefault), "albums", "").rules.list.length, 1, "the kind default holds rules");
    assert.deepStrictEqual(L.pageOptions(L.effective(onPage), "genre", "Rock").rules.list, [rule("year", "is", 1)]);

    // a saved view: the same cleaning, on the view's own rules
    const view = L.effective({
        "savedViews": [
            {
                "id": "v",
                "name": "V",
                "type": "tracks",
                "options": {
                    "rules": {
                        "match": "any",
                        "list": [genre, "junk"]
                    }
                }
            }
        ]
    }).savedViews[0];
    assert.deepStrictEqual(view.options.rules, {
        "match": "any",
        "list": [genre]
    });

    // hostile and broken input: nothing throws, what can't be trusted goes
    assert.deepStrictEqual(clean({
        "match": "some",
        "list": [null, 3, "x",
            {},
            {
                "field": "bad field",
                "op": "is"
            },
            {
                "field": 5,
                "op": "is"
            },
            {
                "op": "is"
            },
            {
                "field": "a".repeat(33),
                "op": "is"
            }
        ]
    }), {
        "match": "all",
        "list": []
    });
    assert.deepStrictEqual(clean({
        "list": "genre"
    }), {
        "match": "all",
        "list": []
    }, "a list that isn't one");
    assert.strictEqual(L.effective(stored("junk")).lists.overrides.tracks.rules, undefined, "rules that aren't an object");
    const values = v => clean({
            "list": [rule("genre", "isAny", v)]
        }).list[0].value;
    assert.strictEqual(values("a\u0007"), undefined, "control characters");
    assert.strictEqual(values("a".repeat(257)), undefined, "a long value");
    assert.strictEqual(values(Infinity), undefined, "an infinite number");
    assert.strictEqual(values({
        "a": 1
    }), undefined, "an object");
    assert.strictEqual(values(["ok", "a\u0007"]), undefined, "a bad entry in a list");
    assert.strictEqual(values([["nested"]]), undefined, "a nested list");
    assert.strictEqual(values(new Array(33).fill("a")), undefined, "33 values");
    assert.strictEqual(values(new Array(32).fill("a")).length, 32, "32 values");
    assert.strictEqual(clean({
        "list": new Array(40).fill(genre)
    }).list.length, 32, "at most 32 rules");
    assert.deepStrictEqual(clean({
        "list": [
            {
                "field": "mood",
                "op": "soundsLike",
                "value": "sad"
            }
        ]
    }).list, [
        {
            "field": "mood",
            "op": "soundsLike",
            "value": "sad"
        }
    ], "a rule from a newer version is kept");

    // old filters become rules once, on the kinds that have rules
    const filters = (kind, f, more) => L.effective({
            "lists": {
                "overrides": {
                    [kind]: Object.assign({
                        "filters": f
                    }, more)
                }
            }
        }).lists.overrides[kind];
    const old = filters("tracks", {
        "library": "l1",
        "genre": "Rock",
        "favorites": true
    });
    assert.deepStrictEqual(old, {
        "rules": {
            "match": "all",
            "list": [rule("library", "isAny", ["l1"]), rule("genre", "isAny", ["Rock"]), rule("favorite", "is", true)]
        }
    });
    assert.deepStrictEqual(filters("tracks", {
        "library": "",
        "genre": "",
        "favorites": false
    }), {}, "empty filters leave nothing");
    assert.deepStrictEqual(filters("playlists", {
        "library": "l1"
    }).filters, {
        "library": "l1"
    }, "playlists keep their library filter");
    assert.strictEqual(filters("playlists", {
        "library": "l1"
    }).rules, undefined);

    // saving a page as a view turns its locked filter into a rule next to the page's rules
    const locked = filters("albums", {
        "genre": "Rock"
    }, {
        "rules": {
            "match": "all",
            "list": [rule("year", "is", 1)]
        }
    });
    assert.deepStrictEqual(locked.rules.list, [rule("genre", "isAny", ["Rock"]), rule("year", "is", 1)]);
    const anyOfTwo = filters("albums", {
        "genre": "Rock"
    }, {
        "rules": {
            "match": "any",
            "list": [rule("year", "is", 1), rule("year", "is", 2)]
        }
    });
    assert.strictEqual(anyOfTwo.filters.genre, "Rock", "a filter over any of two rules stays a filter");
    assert.strictEqual(anyOfTwo.rules.list.length, 2);
    assert.strictEqual(filters("albums", {
        "genre": "Rock"
    }, {
        "rules": {
            "match": "any",
            "list": [rule("year", "is", 1)]
        }
    }).rules.match, "all", "any of one rule joins the filter");
}

// removing a row takes that shelf out and moves no other, also past the ones a list doesn't show
{
    const app = which => Layouts.suggestedShelf(which);
    const plain = type => Layouts.inst(type, { "id": type });
    const home = [Layouts.serviceShelf("feed", "feed"), app("because"), app("newReleases"), app("favoriteTracks"), plain("recentlyAdded"), Layouts.serviceShelf("service-mixes", "mixes"), plain("mostPlayed")];
    const order = list => list.map(s => s.options?.shelf ?? s.type).join(" ");
    assert.strictEqual(order(Layouts.removeShelf(home, "feed")), "because newReleases favoriteTracks recentlyAdded mixes mostPlayed");
    assert.strictEqual(order(Layouts.removeShelf(home, home[3].id)), "feed because newReleases recentlyAdded mixes mostPlayed");
}

// a lead tile, a ranked list, Statistics and the combined service shelf have no tile size to pick
for (const [shelf, want] of [
    [Layouts.serviceShelf("feed", "feed"), false],
    [Layouts.serviceShelf("m", "mixes"), true],
    [Layouts.inst("statistics", { "id": "s" }), false],
    [Layouts.inst("recentlyAdded", { "id": "r", "options": { "layout": "lead" } }), false]
])
    assert.strictEqual(Layouts.shelfHasSize(shelf), want, shelf.type);

console.log("layouts: ok");

// setOptionsAt writes to the captured target, whatever page is current
{
    const list = [
        {
            "field": "year",
            "op": "is",
            "value": 2000
        }
    ];
    const rules = {
        "match": "all",
        "list": list
    };
    let s = L.setOptionsAt({}, {
        kind: "tracks",
        itemId: "",
        allScope: false
    }, {
        rules
    });
    assert.deepStrictEqual(L.pageOptions(L.effective(s), "tracks", "").rules.list.length, 1);
    assert.strictEqual(L.pageOptions(L.effective(s), "albums", "").rules.list.length, 0, "other pages are untouched");
    const sorted = L.setPageOptions({}, "tracks", "", Object.assign(L.pageOptions(L.effective({}), "tracks", ""), {
        "sort": "year"
    }));
    assert.strictEqual(L.pageOptions(L.effective(L.setOptionsAt(sorted, {
        kind: "tracks",
        itemId: "",
        allScope: false
    }, {
        rules
    })), "tracks", "").sort, "year", "other options stay");
    s = L.setOptionsAt({}, {
        kind: "playlist",
        itemId: "p1",
        allScope: true
    }, {
        rules
    });
    assert.strictEqual(L.kindDefault(L.effective(s), "playlist").rules.list.length, 1, "all pages: the kind's default");
    assert.strictEqual(L.pageOptions(L.effective(s), "playlist", "p1").rules.list.length, 1);
    const view = {
        id: "v1",
        name: "V",
        type: "tracks",
        options: {}
    };
    const withView = {
        savedViews: [view]
    };
    s = L.setOptionsAt(withView, {
        view: "v1"
    }, {
        rules
    });
    assert.strictEqual(L.savedViewOptions(L.effective(s), L.effective(s).savedViews[0]).rules.list.length, 1);
    assert.deepStrictEqual(L.effective(L.setOptionsAt({}, {
        view: "gone"
    }, {
        rules
    })).savedViews, [], "a deleted view is not recreated");
    assert.strictEqual(L.effective(L.setOptionsAt(withView, {
        view: "gone"
    }, {
        rules
    })).savedViews[0].options.rules, undefined, "another view is not touched");
}

// a column drag stores both sizes at once; 1 removes the size and an emptied entry
{
    const o = {
        "lineOptions": {
            "artist": {
                "size": 2,
                "sort": "album"
            },
            "album": {
                "size": 0.5
            },
            "year": {
                "size": 1.5
            }
        }
    };
    const r = L.withColumnSizes(o, {
        "artist": 1,
        "album": 1,
        "genre": 0.8
    });
    assert.deepStrictEqual(r.lineOptions, {
        "artist": {
            "sort": "album"
        },
        "year": {
            "size": 1.5
        },
        "genre": {
            "size": 0.8
        }
    });
    assert.strictEqual(o.lineOptions.album.size, 0.5);
}

// the Speed dial and Genre chips shelves are known types the Home picker offers, and keep their options
{
    for (const type of ["speedDial", "genreChips"]) {
        assert.ok(L.isKnownType(type), type);
    }
    const eff = L.effective({
        "surfaces": {
            "home": {
                "zones": {
                    "shelves": [
                        {
                            "id": "s1",
                            "type": "speedDial",
                            "options": {
                                "size": "l"
                            }
                        }
                    ]
                }
            }
        }
    });
    assert.deepStrictEqual(eff.surfaces.home.zones.shelves.map(s => [s.type, s.options.size]), [["speedDial", "l"]]);
}

// Collection tiles is kept only as a boolean
{
    const read = v => L.pageOptions(L.effective({
            "lists": {
                "defaults": {
                    "playlists": {
                        "collectionTiles": v
                    }
                }
            }
        }), "playlists", "").collectionTiles;
    assert.strictEqual(read(true), true);
    assert.strictEqual(read("yes"), undefined);
}

// The Artists page's Subscriptions section is kept only as a boolean and a stored layout without it keeps working
{
    const read = v => L.pageOptions(L.effective({
            "lists": {
                "defaults": {
                    "artists": {
                        "subscriptions": v
                    }
                }
            }
        }), "artists", "").subscriptions;
    assert.strictEqual(read(false), false);
    assert.strictEqual(read(true), true);
    assert.strictEqual(read("no"), undefined);
    assert.strictEqual(L.pageOptions(L.effective({}), "artists", "").subscriptions, undefined);
}

// a followed-artists list's All choice is kept only as a boolean
{
    const read = v => L.pageOptions(L.effective({
            "lists": {
                "overrides": {
                    "artists": {
                        "allArtists": v
                    }
                }
            }
        }), "artists", "").allArtists;
    assert.strictEqual(read(true), true);
    assert.strictEqual(read("all"), undefined);
}

// a custom page's own options are checked on load: a bad value is dropped, a good one survives
{
    const view = (options, icon) => ({
                "savedViews": [
                    {
                        "id": "v1",
                        "name": "V",
                        "type": "tracks",
                        "options": options,
                        "icon": icon
                    }
                ]
            });
    const read = (options, icon) => L.effective(view(options, icon)).savedViews[0];
    const good = read({
        "limit": 50,
        "click": "one",
        "ranked": true,
        "shuffleButton": false,
        "sort": "random",
        "group": "artist"
    }, "star");
    assert.deepStrictEqual([good.options.limit, good.options.click, good.options.ranked, good.options.shuffleButton, good.options.sort, good.options.group, good.icon], [50, "one", true, false, "random", "artist", "star"]);
    const bad = read({
        "limit": 7,
        "click": "all",
        "ranked": "yes",
        "shuffleButton": 0
    }, "../x");
    assert.deepStrictEqual([bad.options.limit, bad.options.click, bad.options.ranked, bad.options.shuffleButton, bad.icon], [undefined, undefined, undefined, undefined, undefined]);
    assert.strictEqual(read({
        "limit": "50"
    }).options.limit, undefined, "a number as text");
    assert.strictEqual(read({}, "x".repeat(49)).icon, undefined, "an icon name has a bound");
    assert.strictEqual(L.savedViewOptions(L.effective({}), read({})).limit, undefined, "no limit unless set");
}

// editing a custom page keeps its icon and the new options
{
    const s = {
        "savedViews": [
            {
                "id": "v1",
                "name": "V",
                "type": "tracks",
                "options": {},
                "icon": "bolt"
            }
        ]
    };
    const next = L.effective(L.setOptionsAt(s, {
        view: "v1"
    }, {
        "limit": 25,
        "ranked": true
    })).savedViews[0];
    assert.deepStrictEqual([next.icon, next.options.limit, next.options.ranked], ["bolt", 25, true]);
}

// the narrow sort menu: the number column's key, then the built-in ones, once each
{
    const builtin = ["title", "artist", "year", "playCount"];
    const o = {
        "lines": ["artist"],
        "lineOptions": {
            "title": {
                "sort": "albumArtist"
            }
        }
    };
    assert.deepStrictEqual(L.sortKeys({}, "", builtin, "title"), builtin);
    assert.deepStrictEqual(L.sortKeys({}, "position", builtin, "position"), ["position"].concat(builtin));
    assert.deepStrictEqual(L.sortKeys(o, "", builtin, "playCount"), ["albumArtist", "artist", "year", "playCount"], "a column's Sort by replaces its own key, and a key is listed once");
    assert.deepStrictEqual(L.sortKeys({}, "", builtin, "bitrate"), builtin.concat(["bitrate"]), "the current key stays listed");
    assert.deepStrictEqual(L.sortKeys({}, "", builtin, ""), builtin, "a random order has no key to add");
}

// an album page that chose its lines keeps them
{
    const stored = {
        "version": 2,
        "lists": {
            "defaults": {},
            "overrides": {
                "album:l:a": {
                    "lines": ["year"]
                },
                "album:l:b": {
                    "group": ""
                }
            }
        }
    };
    assert.deepStrictEqual(L.pageOptions(L.effective(stored), "album", "l:a").lines, ["year"]);
    assert.deepStrictEqual(L.pageOptions(L.effective(stored), "album", "l:b").lines, ["artist"], "another change leaves the lines at the default");
}

// a recommendation shelf keeps the library and the feed's key
{
    const shelf = (type, options) => ({
                "type": type,
                "options": options
            });
    const stored = L.setSurface({}, "home", {
        "zones": {
            "shelves": [shelf("recommendation", {
                    "source": "yt",
                    "feed": "mixed"
                })]
        }
    });
    const shelves = L.effective(stored).surfaces.home.zones.shelves;
    assert.deepStrictEqual(shelves.map(s => s.type), ["recommendation"]);
    assert.deepStrictEqual([shelves[0].options.source, shelves[0].options.feed], ["yt", "mixed"]);
    assert.ok(L.isKnownType("recommendation"));
}

// a new install's Home runs Search, Continue playing, Favorites, then the shelves in the order below with the online ones between; a stored Home keeps its own shelves
{
    const shelves = L.effective({}).surfaces.home.zones.shelves;
    const name = s => s.options.shelf ?? s.type;
    assert.deepStrictEqual(shelves.map(name), ["search", "continue", "favoriteTracks", "recentlyAdded", "newReleases", "mostPlayed", "mixes", "playlists", "discover"]);
    assert.strictEqual(new Set(shelves.map(s => s.id)).size, shelves.length, "ids stay unique");
    const stored = {
        "version": 2,
        "surfaces": {
            "home": {
                "zones": {
                    "shelves": [
                        {
                            "id": "continue",
                            "type": "continue"
                        }
                    ]
                }
            }
        }
    };
    assert.deepStrictEqual(types(L.effective(stored).surfaces.home.zones.shelves), ["continue"]);
}

// each default shelf has its own look; a Home nobody edited reads the current defaults, one that was edited keeps the looks it stored
{
    const look = s => [s.options.layout, s.options.size, s.options.columns ?? "-"].join(" ");
    const shelves = L.effective({}).surfaces.home.zones.shelves;
    const byId = Object.fromEntries(shelves.filter(s => s.type !== "search").map(s => [s.id, look(s)]));
    assert.deepStrictEqual(byId, {
        "continue": "carousel m -",
        "favorites": "list m -",
        "suggested-newreleases": "carousel m -",
        "added": "list s auto",
        "service-mixes": "carousel m -",
        "mostplayed": "ranked m -",
        "suggested-discover": "lead m -",
        "playlists": "carousel m -"
    });
    const old = {
        "version": 2,
        "surfaces": {
            "home": {
                "zones": {
                    "shelves": [
                        {
                            "id": "added",
                            "type": "recentlyAdded",
                            "options": {
                                "layout": "carousel",
                                "size": "s"
                            }
                        },
                        {
                            "id": "mostplayed",
                            "type": "mostPlayed",
                            "options": {
                                "layout": "list",
                                "size": "s"
                            }
                        }
                    ]
                }
            }
        }
    };
    assert.deepStrictEqual(L.effective(old).surfaces.home.zones.shelves.map(look), ["carousel s -", "list s -"]);
    const edited = L.setSurface({}, "home", {
        "zones": {
            "shelves": L.effective({}).surfaces.home.zones.shelves.slice().reverse()
        }
    });
    assert.deepStrictEqual(Object.fromEntries(L.effective(edited).surfaces.home.zones.shelves.filter(s => s.type !== "search").map(s => [s.id, look(s)])), byId);
}

// lead tile is offered for every shelf with a layout, ranked only where the source has a ranking; a value this version doesn't know leaves the shelf with the default look
{
    assert.deepStrictEqual(L.shelfLayouts("mostPlayed"), ["carousel", "grid", "list", "lead", "ranked"]);
    assert.deepStrictEqual(L.shelfLayouts("recentlyAdded"), ["carousel", "grid", "list", "lead"]);
    assert.deepStrictEqual(L.shelfLayouts("serviceShelf"), ["carousel", "grid", "list", "lead"]);
    const read = (type, options) => L.effective({
            "version": 2,
            "surfaces": {
                "home": {
                    "zones": {
                        "shelves": [
                            {
                                "id": "s",
                                "type": type,
                                "options": options
                            }
                        ]
                    }
                }
            }
        }).surfaces.home.zones.shelves[0].options;
    assert.strictEqual(read("mostPlayed", {
        "layout": "ranked"
    }).layout, "ranked");
    assert.strictEqual(read("recentlyAdded", {
        "layout": "ranked"
    }).layout, "carousel");
    assert.strictEqual(read("playlists", {
        "layout": "lead",
        "size": "s"
    }).layout, "lead");
    assert.strictEqual(read("serviceShelf", {
        "shelf": "discover",
        "layout": "lead"
    }).layout, "lead");
    assert.strictEqual(read("suggested", {
        "shelf": "forgotten",
        "layout": "grid"
    }).shelf, "forgotten");
    assert.strictEqual(read("suggested", {
        "shelf": "bogus"
    }).shelf, "because");
    assert.strictEqual(read("playlists", {
        "layout": "wide",
        "size": "l"
    }).size, "l");
    assert.strictEqual(read("playlists", {
        "layout": "wide"
    }).layout, "carousel");
    assert.strictEqual(read("recentlyAdded", {
        "layout": "list",
        "columns": "auto"
    }).columns, "auto");
}

// a shelf added from Add shelf starts with the default Home's look for its type
{
    assert.deepStrictEqual(L.defaultShelfLook("recentlyAdded"), {
        "layout": "list",
        "size": "s",
        "columns": "auto"
    });
    assert.deepStrictEqual(L.defaultShelfLook("mostPlayed"), {
        "layout": "ranked",
        "size": "m"
    });
    assert.deepStrictEqual(L.defaultShelfLook("serviceShelf", "mixes"), {
        "layout": "carousel",
        "size": "m"
    });
    assert.deepStrictEqual(L.defaultShelfLook("suggested", "discover"), {
        "layout": "lead",
        "size": "m"
    }, "songs");
    assert.deepStrictEqual(L.defaultShelfLook("favoriteTracks"), {
        "layout": "list",
        "size": "m"
    });
    assert.deepStrictEqual(L.defaultShelfLook("suggested", "weekly"), {
        "layout": "carousel",
        "size": "m"
    });
    assert.strictEqual(L.defaultShelfLook("favoriteAlbums"), null);
    assert.strictEqual(L.defaultShelfLook("serviceShelf", "bogus"), null);
    assert.deepStrictEqual(L.defaultShelfLook("serviceShelf", "feed"), {});
}

// Library's tabs can be reordered and hidden, and one always shows; a page's cover layout takes its two values only
{
    const tabs = sections => types(L.pageOptions(L.effective({
            "lists": {
                "overrides": {
                    "collection": {
                        "sections": sections
                    }
                }
            }
        }), "collection", "").sections);
    assert.deepStrictEqual(types(L.pageOptions(L.effective({}), "collection", "").sections), ["tracks", "albums", "artists", "playlists", "sources"]);
    assert.deepStrictEqual(tabs([
        {
            "type": "playlists"
        },
        {
            "type": "albums",
            "hidden": true
        }
    ]), ["playlists", "tracks", "artists", "sources"]);
    assert.deepStrictEqual(tabs(["tracks", "albums", "artists", "playlists", "sources"].map(t => ({
                "type": t,
                "hidden": true
            }))), ["tracks"]);
    const set = L.setPageOptions(L.setKindDefault({}, "playlist", {
        "detailLayout": "sideBySide"
    }), "playlist", "l:1", {
        "detailLayout": "stacked"
    });
    const read = (kind, id) => L.pageOptions(L.effective(set), kind, id).detailLayout;
    assert.deepStrictEqual([read("playlist", "l:1"), read("playlist", "l:2"), read("album", "l:1")], ["stacked", "sideBySide", "stacked"]);
    assert.strictEqual(L.pageOptions(L.effective({
        "lists": {
            "defaults": {
                "album": {
                    "detailLayout": "diagonal"
                }
            }
        }
    }), "album", "a").detailLayout, "stacked");
}

// Library's tabs leave out the pages with their own navigation entry and Sources while there is one source, until the
// user sets a tab; a saved Folders tab is the Sources tab
{
    const stored = sections => L.pageOptions(L.effective({
            "lists": {
                "overrides": {
                    "collection": {
                        "sections": sections
                    }
                }
            }
        }), "collection", "").sections;
    const fresh = L.pageOptions(L.effective({}), "collection", "").sections;
    const shown = (sections, pages, sources, folders) => L.libraryTabs(sections, pages, sources, folders).filter(s => !s.hidden).map(s => s.type);
    // one local source: its folders are reached from here, so the tab shows; one the user hid stays hidden
    assert.deepStrictEqual(shown(fresh, ["home"], 1, true), ["tracks", "albums", "artists", "playlists", "sources"]);
    assert.deepStrictEqual(shown(L.withTab(fresh, "sources", true), ["home"], 1, true), ["tracks", "albums", "artists", "playlists"]);
    assert.deepStrictEqual(shown(fresh, ["home", "favorites", "playlists", "collection"], 1), ["tracks", "albums", "artists"]);
    assert.deepStrictEqual(shown(fresh, ["home", "collection", "favorites"], 2), ["tracks", "albums", "artists", "playlists", "sources"]);
    assert.deepStrictEqual(shown(fresh, ["tracks", "albums"], 1), ["artists", "playlists"]);
    assert.deepStrictEqual(shown(fresh, ["tracks", "albums", "artists", "playlists"], 1), ["tracks"]);
    // the user turns Playlists on: it stays beside its entry, the others still follow
    const set = L.setPageOptions({}, "collection", "", {
        "sections": L.withTab(fresh, "playlists", false)
    });
    const after = L.pageOptions(L.effective(set), "collection", "").sections;
    assert.deepStrictEqual(shown(after, ["playlists", "albums"], 2), ["tracks", "artists", "playlists", "sources"]);
    const one = L.setPageOptions({}, "collection", "", {
        "sections": L.withTab(fresh, "sources", false)
    });
    assert.deepStrictEqual(shown(L.pageOptions(L.effective(one), "collection", "").sections, [], 1), ["tracks", "albums", "artists", "playlists", "sources"]);
    // a list saved before: what it names is the user's, but a Folders tab left on never was a choice
    const old = hidden => stored([
            {
                "type": "folders",
                "hidden": hidden
            },
            {
                "type": "playlists"
            },
            {
                "type": "tracks",
                "hidden": true
            },
            {
                "type": "albums"
            },
            {
                "type": "artists"
            }
        ]);
    assert.deepStrictEqual(shown(old(false), ["playlists"], 1), ["playlists", "albums", "artists"]);
    assert.deepStrictEqual(shown(old(false), ["playlists"], 2), ["sources", "playlists", "albums", "artists"]);
    assert.deepStrictEqual(shown(old(true), [], 2), ["playlists", "albums", "artists"]);
    const imported = L.sanitize({
        "version": 2,
        "lists": {
            "overrides": {
                "collection": {
                    "sections": [
                        {
                            "type": "folders",
                            "hidden": true
                        }
                    ]
                }
            }
        }
    });
    assert.deepStrictEqual(imported.lists.overrides.collection.sections.map(s => [s.type, s.hidden])[0], ["sources", true]);
}

// the Statistics shelf takes no source, layout or size
{
    assert.deepStrictEqual([L.optionSchema("home", "statistics", "shelves"), L.shelfLayouts("statistics")], [
        {},
        []]);
    const home = L.setSurface({}, "home", {
        "zones": {
            "shelves": [
                {
                    "type": "statistics",
                    "hidden": false,
                    "options": {}
                }
            ]
        }
    });
    assert.deepStrictEqual(L.effective(home).surfaces.home.zones.shelves.map(s => [s.type, s.options]), [["statistics",
            {}
        ]]);
}

// a saved entry for a page that has none any more is dropped when read and gone after the next write, whatever that write changes
{
    const entry = (kind, target) => ({
                "key": kind + ":" + target,
                "kind": kind,
                "target": target,
                "label": "",
                "hidden": false
            });
    const stored = {
        "version": 2,
        "navigation": [entry("page", "home")].concat(["libraries", "history", "stats", "genres"].map(p => entry("page", p)), entry("playlist", "local:7"))
    };
    const keys = list => list.map(e => e.key);
    assert.deepStrictEqual(keys(L.effective(stored).navigation), ["page:home", "playlist:local:7"]);
    assert.deepStrictEqual(keys(L.setSurface(stored, "home", {
        "zones": {
            "shelves": []
        }
    }).navigation), ["page:home", "playlist:local:7"]);
    assert.deepStrictEqual(keys(L.parseImport(JSON.stringify(stored)).layout.navigation), ["page:home", "playlist:local:7"]);
    assert.deepStrictEqual(keys(L.effective({
        "version": 2,
        "navigation": [entry("library", "libraries")]
    }).navigation), ["library:libraries"], "a library whose id is libraries stays");
}

// a stored search section list gets the online catalog section at its end, shown
{
    const stored = {
        "version": 2,
        "lists": {
            "defaults": {
                "search": {
                    "sections": [
                        {
                            "type": "albums"
                        },
                        {
                            "type": "tracks",
                            "hidden": true
                        }
                    ]
                }
            }
        }
    };
    const sections = L.pageOptions(L.effective(stored), "search", "").sections;
    assert.deepStrictEqual(sections.map(s => [s.type, s.hidden]), [["albums", false], ["tracks", true], ["artists", false], ["playlists", false], ["catalog", false]]);
    assert.deepStrictEqual(types(L.pageOptions(L.effective({}), "search", "").sections), ["tracks", "albums", "artists", "playlists", "catalog"]);
}

// a service shelf's options are checked: an unknown shelf falls back to mixes, a control character drops the source
{
    const shelf = options => ({
                "id": "s",
                "type": "serviceShelf",
                "options": options
            });
    const read = options => L.effective({
            "version": 2,
            "surfaces": {
                "home": {
                    "zones": {
                        "shelves": [shelf(options)]
                    }
                }
            }
        }).surfaces.home.zones.shelves[0].options;
    assert.deepStrictEqual(read({
        "shelf": "bogus",
        "source": "yt\u0007"
    }), {
        "source": "",
        "shelf": "mixes",
        "layout": "carousel",
        "size": "m"
    });
    assert.deepStrictEqual(read({
        "shelf": "mixes",
        "source": "yt",
        "layout": "grid",
        "size": "l"
    }), {
        "source": "yt",
        "shelf": "mixes",
        "layout": "grid",
        "size": "l"
    });
    assert.ok(L.isKnownType("serviceShelf"));
}

// a library page's sections: all five, the ones the navigation rail has hidden by default; a page's own order and hidden ones kept
{
    const eff = L.effective({});
    assert.deepStrictEqual(L.pageOptions(eff, "libraryPage", "lib1").sections.map(s => [s.type, s.hidden]), [["albums", false], ["artists", false], ["tracks", false], ["playlists", true], ["favorites", true]]);
    const written = L.setPageOptions({}, "libraryPage", "lib1", {
        "sections": [
            {
                "type": "artists"
            },
            {
                "type": "albums",
                "hidden": true
            }
        ]
    });
    const mine = L.pageOptions(L.effective(written), "libraryPage", "lib1").sections;
    assert.deepStrictEqual(mine.map(s => [s.type, s.hidden]), [["artists", false], ["albums", true], ["tracks", false], ["playlists", false], ["favorites", false]]);
    assert.deepStrictEqual(types(L.pageOptions(L.effective(written), "libraryPage", "lib2").sections), types(L.pageOptions(eff, "libraryPage", "lib1").sections), "each library has its own");
    const none = L.setPageOptions({}, "libraryPage", "lib1", {
        "sections": L.pageOptions(eff, "libraryPage", "lib1").sections.map(x => ({
                    "type": x.type,
                    "hidden": true
                }))
    });
    assert.ok(L.pageOptions(L.effective(none), "libraryPage", "lib1").sections.every(x => x.hidden), "a library page with every section removed stays empty");
}

// Home has the app's own New from followed artists and Discover: a saved service version takes their place, keeping
// its look, or goes when the app's own is already there
{
    const service = (which, patch) => Object.assign({
            "id": "service-" + which,
            "type": "serviceShelf",
            "hidden": false,
            "options": {
                "source": "",
                "shelf": which,
                "layout": "grid",
                "size": "l"
            }
        }, patch);
    const own = (which, patch) => Object.assign({
            "id": "suggested-" + which.toLowerCase(),
            "type": "suggested",
            "hidden": false,
            "options": {
                "shelf": which,
                "layout": "carousel",
                "size": "m"
            }
        }, patch);
    const read = shelves => L.effective({
            "version": 2,
            "surfaces": {
                "home": {
                    "zones": {
                        "shelves": shelves
                    }
                }
            }
        }).surfaces.home.zones.shelves.map(s => [s.options.shelf ?? s.type, s.hidden, s.options.layout ?? "-", s.options.size ?? "-", s.options.source ?? "-"]);
    const cont = {
        "id": "continue",
        "type": "continue"
    };
    const cases = [["converted at its place", [service("new-from-artists"), cont, service("discover", {
                    "hidden": true
                })], [["newReleases", false, "grid", "l", "-"], ["continue", false, "carousel", "m", "-"], ["discover", true, "grid", "l", "-"]]], ["gone beside the app's own", [service("discover"), cont, own("discover")], [["continue", false, "carousel", "m", "-"], ["discover", false, "carousel", "m", "-"]]], ["a shown one wins over a hidden own", [own("newReleases", {
                    "hidden": true
                }), cont, service("new-from-artists")], [["continue", false, "carousel", "m", "-"], ["newReleases", false, "grid", "l", "-"]]], ["two of one kind become one", [service("discover"), service("discover", {
                    "id": "again"
                })], [["discover", false, "grid", "l", "-"]]], ["mixes stay the service's", [service("mixes")], [["mixes", false, "grid", "l", ""]]],];
    for (const [why, stored, want] of cases)
        assert.deepStrictEqual(read(stored), want, why);
}

// the setup's Home: its shelves shown in its order, the ones Home has reused, the rest following unchanged
{
    const home = () => L.effective({}).surfaces.home.zones.shelves;
    const key = s => s.options.shelf ?? s.type;
    const list = L.setupHomeShelves(home());
    assert.deepStrictEqual(list.map(key), ["search", "continue", "keepListening", "playlists", "because", "newReleases", "favoriteTracks", "recentlyAdded", "mixes", "mostPlayed", "discover", "statistics"]);
    assert.ok(list.every(s => !s.hidden));
    assert.deepStrictEqual(list.find(s => s.type === "recentlyAdded").options, home().find(s => s.type === "recentlyAdded").options, "a shelf keeps its look");

    const sourced = {
        "id": "pl",
        "type": "playlist",
        "hidden": false,
        "placement": "auto",
        "options": {
            "source": "p1"
        }
    };
    const hiddenMost = home().filter(s => s.type !== "playlists").map(s => s.type === "mostPlayed" ? Object.assign({}, s, {
            "hidden": true
        }) : s).concat([sourced]);
    const again = L.setupHomeShelves(hiddenMost);
    assert.strictEqual(again.find(s => s.type === "mostPlayed").hidden, false, "a hidden shelf is shown");
    assert.ok(again.some(s => s.type === "playlists" && !s.options.source), "a missing shelf is made");
    assert.strictEqual(again[again.length - 1], sourced, "a shelf it doesn't list follows");
    assert.strictEqual(again.length, 13);
    const cleaned = L.effective({
        "version": 2,
        "surfaces": {
            "home": {
                "zones": {
                    "shelves": list
                }
            }
        }
    }).surfaces.home.zones.shelves;
    assert.deepStrictEqual(cleaned.map(key), list.map(key), "the cleaner keeps the order and the statistics shelf");
}

// The full view's options take only their own values; the retired style and background are never written
{
    const cases = [[
            {
                "ambient": true
            },
            {
                "ambient": true
            }
        ], [
            {
                "ambient": false
            },
            {
                "ambient": false
            }
        ], [
            {
                "ambient": "yes"
            },
            {}
        ], [
            {
                "ambient": 1
            },
            {}
        ], [
            {
                "controls": "card"
            },
            {
                "controls": "card"
            }
        ], [
            {
                "controls": "integrated"
            },
            {
                "controls": "integrated"
            }
        ], [
            {
                "controls": "dock"
            },
            {}
        ], [
            {
                "layout": "bar"
            },
            {
                "layout": "bar"
            }
        ], [
            {
                "layout": "side"
            },
            {
                "layout": "side"
            }
        ], [
            {
                "layout": "top"
            },
            {}
        ], [
            {
                "sidePanes": "buttons"
            },
            {}
        ], [
            {
                "seekbar": "bar"
            },
            {
                "seekbar": "bar"
            }
        ], [
            {
                "seekbar": "slider",
                "seekHandle": "dot",
                "seekWavy": false
            },
            {
                "seekbar": "slider",
                "seekHandle": "dot",
                "seekWavy": false
            }
        ], [
            {
                "seekHandle": "bar",
                "seekWavy": true
            },
            {
                "seekHandle": "bar",
                "seekWavy": true
            }
        ], [
            {
                "seekbar": "waveform",
                "seekHandle": "round",
                "seekWavy": 0
            },
            {}
        ], [
            {
                "style": "m3e",
                "background": "blur"
            },
            {}
        ]];
    for (const [patch, want] of cases)
        assert.deepStrictEqual(L.setNowPlaying({}, patch).nowPlaying, want, JSON.stringify(patch));
    assert.deepStrictEqual(L.effective(L.setNowPlaying({}, {
        "layout": "bar",
        "controls": "integrated",
        "ambient": true
    })).nowPlaying, {
        "playerLook": "floating",
        "layout": "bar",
        "ambient": true,
        "controls": "integrated",
        "seekbar": "slider",
        "seekHandle": "bar",
        "seekWavy": true,
        "showAlbum": false,
        "showAddToPlaylist": true,
        "showDevice": true,
        "showVolume": true
    });
}

// The seekbar's style: the slider's options outlive Bar, an import keeps them, and other settings are left alone
{
    const seek = np => [np.seekbar, np.seekHandle, np.seekWavy];
    const dot = L.setNowPlaying({
        "nowPlaying": {
            "playerLook": "card",
            "future": 1
        }
    }, {
        "seekHandle": "dot",
        "seekWavy": false
    });
    const bar = L.setNowPlaying(dot, {
        "seekbar": "bar"
    });
    assert.deepStrictEqual(bar.nowPlaying, {
        "playerLook": "card",
        "future": 1,
        "seekHandle": "dot",
        "seekWavy": false,
        "seekbar": "bar"
    });
    assert.deepStrictEqual(seek(L.effective(bar).nowPlaying), ["bar", "dot", false]);
    assert.deepStrictEqual(seek(L.parseImport(JSON.stringify(bar), raw => raw).layout.nowPlaying), ["bar", "dot", false]);
}

// The view the side panel toggle opens
{
    const cases = [[["lyrics", "queue"], "lyrics", "lyrics"], [["lyrics", "queue"], "queue", "queue"], [["lyrics", "queue"], "", "queue"], [["lyrics", "queue"], "cover", "queue"], [["lyrics"], "queue", "lyrics"], [["queue"], "lyrics", "queue"], [[], "queue", ""]];
    for (const [views, remembered, want] of cases)
        assert.strictEqual(L.sidePanelView(views, remembered), want, views + " with " + JSON.stringify(remembered));
}

// The full view's open panes: what the state file remembers, and what a toggle leaves open
{
    const remembered = [["", true, []], ["queue", true, ["queue"]], ["queue lyrics", true, ["queue", "lyrics"]], ["queue lyrics", false, ["queue"]], ["queue queue art", true, ["queue"]], [undefined, true, []]];
    for (const [text, lyricsOn, want] of remembered)
        assert.deepStrictEqual(L.viewPanes(text, lyricsOn), want, JSON.stringify([text, lyricsOn]));
    const toggles = [["opens beside the other", ["queue"], "lyrics", false, ["queue", "lyrics"]], ["closes only its own", ["queue", "lyrics"], "queue", false, ["lyrics"]], ["the last one leaves none", ["queue"], "queue", false, []], ["with room for one it takes the other's place", ["queue"], "lyrics", true, ["lyrics"]], ["a hidden one comes to the front", ["queue", "lyrics"], "queue", true, ["queue"]], ["closing the shown one doesn't reveal the hidden one", ["queue", "lyrics"], "lyrics", true, []]];
    for (const [name, open, pane, single, want] of toggles)
        assert.deepStrictEqual(L.toggleViewPane(open, pane, single), want, name);
}

// the start page's shelf has a style of its own: an automatic layout and how many entries its shelves show
{
    const read = options => L.cleanSurface("home", {
        "zones": {
            "shelves": [
                {
                    "type": "serviceShelf",
                    "options": options
                }
            ]
        }
    }).zones.shelves[0].options;
    assert.deepStrictEqual(read({ "shelf": "feed" }), { "shelf": "feed", "source": "", "entries": "normal" });
    const chosen = { "shelf": "feed", "source": "", "entries": "all" };
    assert.deepStrictEqual(read(chosen), chosen);
    assert.deepStrictEqual(read({ "shelf": "feed", "layout": "list", "size": "l", "columns": "one", "entries": 3 }), read({ "shelf": "feed" }), "its shelves have no common look");
    assert.deepStrictEqual(read({ "shelf": "mixes", "layout": "auto" }), { "shelf": "mixes", "source": "", "layout": "carousel", "size": "m" }, "other service shelves have no auto");
    assert.deepStrictEqual(L.shelfLayouts("serviceShelf", "feed"), []);
    for (const shelf of ["new-releases", "trending"])
        assert.strictEqual(read({ "shelf": shelf, "source": "yt" }).shelf, shelf, "a signed-out library's shelf stays what it is");

    const stored = L.setSurface({}, "home", { "zones": { "shelves": [{ "type": "serviceShelf", "options": chosen }] } });
    assert.deepStrictEqual(L.parseImport(JSON.stringify(stored)).layout.surfaces.home.zones.shelves[0].options, chosen, "and persists");
}
