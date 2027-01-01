// node quickshell/tests/layoutmigrations.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "").replace(/^\.import .*$/m, "");
const Layouts = new Function(read("Layouts.js") + "; return { serviceShelf, homeFormat, maxShelves, resetSurface, viewPanes, toggleViewPane, effective, setSurface, setPageOptions, setKindDefault, pageOptions, savedViewOptions, kindDefault, parseImport, cleanSurface, resetAll, keepUnchanged, setNowPlaying, sidePanelView, columnSort, sortKeys, columnSize, withColumnSizes, sizeName, sizeValue, setOptionsAt, setupHomeShelves, shelfLayouts, defaultShelfLook, optionSchema, version, looksFormat, maxZone, maxOverrides, playerLooks, dict, kinds, isObject, isCustomLine, copy, inst, defaultSurface, cleanZone, cleanListOptions, builtinOptions, diff };")();
const M = new Function("Layouts", read("LayoutMigrations.js") + "; return { migrate, needsMigration, migrateLooks, dropCustomColumns, upgradeLayout, extraTop, artColorMode };")(Layouts);
const L = Object.assign({}, Layouts, M);
const edited = require("./old-settings.js");

const types = list => list.filter(i => !i.hidden).map(i => i.type);
const zoneTypes = (eff, id, zone) => types(eff.surfaces[id].zones[zone]);
// the player and full view options a new setup has
const defaults = {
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
};
const options = patch => Object.assign({}, defaults, patch);

// Migration: the old setup comes back unchanged through the shapes the old UI reads
{
    assert.ok(L.needsMigration(edited));
    const layout = L.migrate(edited);
    assert.strictEqual(layout.version, 2);
    assert.ok(!L.needsMigration({
        "layout": layout
    }), "a migrated file is not migrated again");
    const eff = L.effective(L.upgradeLayout(layout));
    assert.deepStrictEqual(eff.nowPlaying, options({
        "playerLook": "card",
        "showAlbum": true,
        "showAddToPlaylist": false,
        "showDevice": false
    }));
    // the old full view's style stays for migrateLooks to pick the player's look; its zones are gone
    assert.deepStrictEqual(layout.nowPlaying, {
        "style": "m3e"
    });
    assert.deepStrictEqual(Object.keys(layout.surfaces), ["bar", "home"]);
    assert.strictEqual(layout.items, undefined);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "album", "castTarget"]);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "right"), ["lyrics", "queue", "volume"]);
    assert.strictEqual(eff.surfaces.side, undefined, "no side player");

    assert.deepStrictEqual(types(L.pageOptions(eff, "artist", "").sections), ["tracks", "albums"]);
    assert.deepStrictEqual(eff.navigation, edited.navigation);
    assert.deepStrictEqual(eff.savedViews.map(v => v.id), ["view-1"]);
    for (const key of ["tracks", "albums", "favorites-albums"]) {
        for (const field of ["layout", "tileSize", "sort", "descending"]) {
            if (edited.viewOptions[key][field] !== undefined)
                assert.deepStrictEqual(L.pageOptions(eff, key, "")[field], edited.viewOptions[key][field], key + "." + field);
        }
    }
    assert.strictEqual(L.pageOptions(eff, "playlist", "p1").sort, "position");
    assert.deepStrictEqual(L.pageOptions(eff, "albums", "").rules.list, [
        {
            "field": "library",
            "op": "isAny",
            "value": ["lib1"]
        }
    ]);
    assert.deepStrictEqual(L.pageOptions(eff, "albums", "").lines, ["artist", "year"]);
    assert.deepStrictEqual(eff.surfaces.home.zones.shelves.slice(1).map(s => [s.id, s.type, s.options.source, s.options.layout, s.options.size]), edited.homeShelves.map(s => [s.id, s.source.type, s.source.id, s.layout, s.size]));

    // duration and library leave the track info lines (End of row shows them)
    assert.deepStrictEqual(L.pageOptions(eff, "tracks", "").lines, ["artist", "album", "year"]);
    assert.deepStrictEqual(L.pageOptions(eff, "playlist", "p1").lines, ["artist"]);
    assert.strictEqual(L.pageOptions(eff, "playlist", "p1").descending, true, "one record served every playlist");
    // the Albums page's options served the genre and library pages
    assert.strictEqual(L.pageOptions(eff, "genre", "g1").layout, "list");
    assert.strictEqual(L.pageOptions(eff, "library", "x").tileSize, "l");
    assert.deepStrictEqual(types(eff.surfaces.home.zones.shelves), ["search", "continue", "playlist"]);
    assert.deepStrictEqual(eff.surfaces.home.zones.shelves[2].options, {
        "source": "local:7",
        "layout": "list",
        "size": "l"
    });
    assert.deepStrictEqual(types(L.pageOptions(eff, "artist", "a1").sections), ["tracks", "albums"]);
}

// Migration table: old key → effective result
const migrations = [["empty file: the default player",
        {},
            eff => {
            assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "castTarget"]);
            assert.deepStrictEqual(eff.nowPlaying, defaults);
        }], ["the album shown in the old bar stays shown",
        {
            "nowPlaying": {
                "showAlbumInBar": true
            }
        },
            eff => assert.deepStrictEqual(eff.nowPlaying, options({
                "playerLook": "card",
                "showAlbum": true
            }))], ["old zones with unknown and repeated ids: the buttons they lack stay off",
        {
            "nowPlayingBar": {
                "zones": {
                    "left": ["art", "bogus", "art"],
                    "right": "volume"
                }
            }
        },
            eff => assert.deepStrictEqual(eff.nowPlaying, options({
                "playerLook": "card",
                "showAddToPlaylist": false,
                "showDevice": false,
                "showVolume": false
            }))], ["a layout without a version wins over the old keys",
        {
            "nowPlaying": {
                "style": "m3e"
            },
            "layout": {
                "nowPlaying": {
                    "playerLook": "card"
                }
            }
        },
            eff => assert.strictEqual(eff.nowPlaying.playerLook, "card")], ["the oldest bar: right-hand buttons with a shown flag",
        {
            "nowPlayingBar": {
                "buttons": [
                    {
                        "id": "lyrics",
                        "shown": true
                    },
                    {
                        "id": "cast",
                        "shown": true
                    },
                    {
                        "id": "volume",
                        "shown": false
                    },
                    "junk",
                    {
                        "id": "bogus",
                        "shown": true
                    }
                ]
            }
        },
            eff => assert.deepStrictEqual(eff.nowPlaying, options({
                "playerLook": "card",
                "showAddToPlaylist": false,
                "showVolume": false
            }))], ["garbage values are ignored",
        {
            "nowPlaying": "x",
            "nowPlayingBar": [],
            "viewOptions": {
                "tracks": 5,
                "nope": {}
            },
            "homeShelves": [7,
                {
                    "source": "x"
                }
            ],
            "trackQuickActions": "favorite"
        },
            eff => {
            assert.deepStrictEqual(eff.lists.overrides, {});
            assert.deepStrictEqual(types(eff.surfaces.home.zones.shelves), types(L.effective({}).surfaces.home.zones.shelves));
        }]];
for (const [name, raw, check] of migrations) {
    const layout = L.upgradeLayout(L.migrate(raw));
    check(L.effective(layout), name);
    assert.strictEqual(L.needsMigration({
        "layout": layout
    }), false, name);
}

// Unknown top-level keys survive a write; only the old-format keys that migrate() consumed go.
assert.deepStrictEqual(L.extraTop({
    "layout": {
        "version": 1
    },
    "future": {
        "a": 1
    },
    "nowPlaying": {}
}), {
    "layout": {
        "version": 1
    },
    "future": {
        "a": 1
    },
    "nowPlaying": {}
});
assert.deepStrictEqual(L.extraTop({
    "themeMode": "dark",
    "future": 2,
    "nowPlaying": {},
    "savedViews": []
}), {
    "themeMode": "dark",
    "future": 2
});
assert.deepStrictEqual(L.extraTop("junk"), {});

// the cover color choice, from the stored one or the two old toggles
for (const [raw, want] of [[
        {},
        "off"], [null, "off"], [
        {
            "artColors": false,
            "artColorsApp": true
        },
        "off"], [
        {
            "artColors": true
        },
        "nowPlaying"], [
        {
            "artColors": true,
            "artColorsApp": false
        },
        "nowPlaying"], [
        {
            "artColors": true,
            "artColorsApp": true
        },
        "app"], [
        {
            "artColorMode": "nowPlaying",
            "artColors": true,
            "artColorsApp": true
        },
        "nowPlaying"], [
        {
            "artColorMode": "off",
            "artColors": true,
            "artColorsApp": true
        },
        "off"], [
        {
            "artColorMode": "bogus",
            "artColors": true,
            "artColorsApp": true
        },
        "app"],])
    assert.strictEqual(L.artColorMode(raw), want, JSON.stringify(raw));

// Existing setups get the new looks and lose the side player, once
{
    const barOf = types => ({
                "zones": {
                    "right": types.map(type => ({
                                "type": type
                            }))
                }
            });
    // the old default bar as the element editor saved it
    const savedDefault = {
        "zones": {
            "left": [
                {
                    "type": "cover"
                },
                {
                    "type": "title",
                    "options": {
                        "width": "m",
                        "adaptive": false,
                        "favorite": true
                    }
                },
                {
                    "type": "artists"
                },
                {
                    "type": "album",
                    "hidden": true
                },
                {
                    "type": "libraryBadge",
                    "hidden": true
                },
                {
                    "type": "castTarget"
                }
            ]
        }
    };
    const ownSide = {
        "panesFollowBar": false,
        "zones": {
            "top": [
                {
                    "type": "sleep"
                }
            ],
            "bottom": [
                {
                    "type": "dock"
                }
            ]
        }
    };
    const before = patch => Object.assign({
            "version": 2,
            "future": [1]
        }, patch);
    const marked = patch => Object.assign({
            "version": 2,
            "looksFormat": 1,
            "future": [1]
        }, patch);
    // name, stored layout, then the look and the surfaces the result keeps
    const cases = [["unmarked, no look, unchanged bar: Floating, the side layout dropped", before({
                "surfaces": {
                    "side": ownSide
                }
            }), "floating", undefined], ["unmarked, no look, changed bar: Card, the bar kept", before({
                "surfaces": {
                    "side": ownSide,
                    "bar": barOf(["volume"])
                }
            }), "card", ["bar"]], ["unmarked, no look, bar style changed: Card", before({
                "nowPlaying": {
                    "barStyle": "m3e"
                }
            }), "card", undefined], ["unmarked, no look, full view style only: the bar follows it, Card", before({
                "nowPlaying": {
                    "style": "m3e"
                }
            }), "card", undefined], ["unmarked, no look, bar saved as the default: Floating", before({
                "surfaces": {
                    "bar": savedDefault
                }
            }), "floating", ["bar"]], ["unmarked, a changed full view alone doesn't make Card", before({
                "surfaces": {
                    "fullM3e": barOf(["volume"])
                }
            }), "floating", undefined], ["marked: loses only the side layout, its bar unchanged", marked({
                "nowPlaying": {
                    "playerLook": "floating"
                },
                "surfaces": {
                    "side": ownSide,
                    "bar": barOf(["volume"])
                }
            }), "floating", ["bar"]], ["a saved Card stays", before({
                "nowPlaying": {
                    "playerLook": "card"
                }
            }), "card", undefined], ["a saved Attached becomes Card", marked({
                "nowPlaying": {
                    "playerLook": "attached"
                },
                "surfaces": {
                    "side": ownSide
                }
            }), "card", undefined], ["a saved Floating stays over a changed bar", before({
                "nowPlaying": {
                    "playerLook": "floating"
                },
                "surfaces": {
                    "bar": barOf(["volume"])
                }
            }), "floating", ["bar"]]];
    for (const [name, stored, look, kept] of cases) {
        const out = L.migrateLooks(JSON.parse(JSON.stringify(stored)));
        assert.deepStrictEqual([L.effective(out).nowPlaying.playerLook, out.surfaces === undefined ? undefined : Object.keys(out.surfaces), out.looksFormat, out.future], [look, kept, 3, [1]], name);
    }

    // a layout at this format comes back as it is
    const done = L.migrateLooks(before({}));
    assert.strictEqual(done.version, 2, "the layout version is not touched");
    assert.strictEqual(L.migrateLooks(done), done, "a migrated layout is left alone");
    assert.strictEqual(L.migrateLooks({}).nowPlaying.playerLook, "floating", "a new setup gets Floating");
    assert.strictEqual(L.migrateLooks(undefined), undefined, "no layout object is left alone");
    // navigation's own migration adds Home, which isn't a change to the bar
    assert.strictEqual(L.migrateLooks(before({
        "surfaces": {
            "home": {
                "zones": {
                    "shelves": []
                }
            }
        },
        "navigationFormat": 2
    })).nowPlaying.playerLook, "floating");

    // the retired keys leave, unknown ones stay
    const styled = L.migrateLooks(before({
        "nowPlaying": {
            "style": "bento",
            "barStyle": "m3e",
            "sideStyle": "m3e",
            "paneLook": "card",
            "future": 1
        }
    }));
    assert.deepStrictEqual(styled.nowPlaying, {
        "playerLook": "card",
        "future": 1
    });
    const markedStyle = marked({
        "nowPlaying": {
            "playerLook": "floating",
            "style": "m3e"
        }
    });
    assert.deepStrictEqual(L.migrateLooks(markedStyle).nowPlaying, {
        "playerLook": "floating"
    }, "a marked layout keeps its look");

    const reset = L.resetAll(L.migrateLooks({
        "nowPlaying": {
            "playerLook": "attached"
        }
    }));
    assert.strictEqual(reset.looksFormat, 3, "a reset layout isn't migrated again");
    assert.strictEqual(L.effective(reset).nowPlaying.playerLook, "floating");
}

// Importing an old layout migrates its looks first, and the result carries the mark
{
    const old = {
        "version": 2,
        "surfaces": {
            "bar": {
                "zones": {
                    "right": [
                        {
                            "type": "volume"
                        }
                    ]
                }
            },
            "side": {
                "panesFollowBar": false,
                "zones": {
                    "top": [
                        {
                            "type": "sleep"
                        }
                    ],
                    "bottom": []
                }
            }
        }
    };
    const imported = L.parseImport(JSON.stringify(old), raw => L.migrateLooks(raw)).layout;
    assert.deepStrictEqual([imported.nowPlaying.playerLook, imported.looksFormat, imported.surfaces.side], ["card", 3, undefined], "a changed bar keeps Card");
    assert.strictEqual(L.migrateLooks(imported), imported, "so it isn't migrated again at the next start");
    assert.strictEqual(L.parseImport(JSON.stringify({
        "version": 2
    })).layout.looksFormat, undefined, "without the hook nothing is marked");
}

// One full view: Bento and Material, their editors and the background choice become Ambient mode and Controls
{
    const edits = zone => ({
                "zones": {
                    [zone]: [
                        {
                            "type": "volume"
                        }
                    ]
                }
            });
    const two = patch => Object.assign({
            "version": 2,
            "looksFormat": 2,
            "future": [1]
        }, patch);
    // name, stored layout, then the stored nowPlaying, the surfaces kept and the effective ambient
    const cases = [["a blurred Material view with edited full views: Ambient on, only the bar kept", two({
                "nowPlaying": {
                    "style": "m3e",
                    "background": "blur",
                    "playerLook": "card"
                },
                "surfaces": {
                    "fullBento": edits("bottom"),
                    "fullM3e": edits("end"),
                    "bar": edits("right")
                }
            }),
            {
                "playerLook": "card",
                "ambient": true
            },
            ["bar"], true], ["a plain background writes nothing", two({
                "nowPlaying": {
                    "style": "bento",
                    "background": "plain",
                    "playerLook": "floating"
                }
            }),
            {
                "playerLook": "floating"
            },
            undefined, false], ["no Now playing at all: the defaults", two({}), undefined, undefined, false]];
    for (const [name, stored, np, kept, ambient] of cases) {
        const out = L.migrateLooks(JSON.parse(JSON.stringify(stored)));
        const eff = L.effective(out);
        assert.deepStrictEqual([out.nowPlaying, out.surfaces === undefined ? undefined : Object.keys(out.surfaces), out.looksFormat, out.version, out.future], [np, kept, 3, 2, [1]], name);
        assert.deepStrictEqual(eff.nowPlaying, options({
            "playerLook": np?.playerLook ?? "floating",
            "ambient": ambient
        }), name);
    }
    assert.deepStrictEqual(L.migrateLooks(two({
        "surfaces": {
            "bar": edits("right")
        }
    })).surfaces.bar, edits("right"), "the bar layout stays for the next step");

    // an unmarked layout runs every step: Card from a changed bar, the side player and the full views gone, blur to Ambient
    const old = L.migrateLooks({
        "version": 2,
        "nowPlaying": {
            "style": "bento",
            "background": "blur"
        },
        "surfaces": {
            "bar": edits("right"),
            "side": edits("top"),
            "fullBento": edits("bottom")
        }
    });
    assert.deepStrictEqual([old.nowPlaying, Object.keys(old.surfaces), old.looksFormat], [
        {
            "playerLook": "card",
            "ambient": true
        },
        ["bar"], 3]);

    // a layout at this format comes back as the same object; no layout stays none
    const done = two({
        "looksFormat": 3,
        "nowPlaying": {
            "style": "m3e"
        }
    });
    assert.strictEqual(L.migrateLooks(done), done);
    assert.strictEqual(L.migrateLooks(undefined), undefined);

    // an old export imports through the migration: blur becomes Ambient there too, and it isn't migrated again
    const exported = {
        "version": 2,
        "looksFormat": 2,
        "nowPlaying": {
            "style": "m3e",
            "background": "blur"
        },
        "surfaces": {
            "fullM3e": edits("end")
        }
    };
    const imported = L.parseImport(JSON.stringify(exported), raw => L.migrateLooks(raw)).layout;
    assert.deepStrictEqual([imported.nowPlaying, imported.surfaces, imported.looksFormat], [options({
            "ambient": true
        }), undefined, 3]);
    assert.strictEqual(L.migrateLooks(imported), imported);

    // a hand-edited layout marked 3 still reads as the new model
    const handEdited = L.effective({
        "version": 2,
        "looksFormat": 3,
        "nowPlaying": {
            "style": "m3e",
            "background": "blur",
            "playerLook": "card"
        },
        "surfaces": {
            "fullBento": edits("bottom"),
            "fullM3e": edits("end")
        }
    });
    assert.deepStrictEqual(handEdited.nowPlaying, options({
        "playerLook": "card"
    }));
    assert.deepStrictEqual(Object.keys(handEdited.surfaces), ["home", "bar"]);
}

// custom columns leave a saved file, and nothing else does
{
    const old = {
        "version": 2,
        "looksFormat": 3,
        "lists": {
            "defaults": {
                "tracks": {
                    "lines": ["artist", "custom:c1"],
                    "sort": "custom:c1",
                    "lineOptions": {
                        "custom:c1": {
                            "title": "Style",
                            "template": "%genre%"
                        },
                        "artist": {
                            "size": 1.5,
                            "sort": "custom:c1"
                        }
                    },
                    "rules": {
                        "match": "all",
                        "list": []
                    }
                }
            },
            "overrides": {
                "playlist:p1": {
                    "lines": ["custom"],
                    "lineTemplate": "%year%",
                    "lineTitle": "Y",
                    "sort": "custom"
                }
            }
        },
        "savedViews": [
            {
                "id": "view-1",
                "name": "Mine",
                "type": "tracks",
                "options": {
                    "lines": ["year", "custom:c2"],
                    "tileLines": ["custom:c2"],
                    "lineOptions": {
                        "custom:c2": {
                            "template": "%format%"
                        }
                    }
                }
            }
        ],
        "navigation": [
            {
                "kind": "view",
                "target": "view-1"
            }
        ]
    };
    const next = L.dropCustomColumns(old);
    assert.deepStrictEqual(next, {
        "version": 2,
        "looksFormat": 3,
        "lists": {
            "defaults": {
                "tracks": {
                    "lines": ["artist"],
                    "lineOptions": {
                        "artist": {
                            "size": 1.5
                        }
                    },
                    "rules": {
                        "match": "all",
                        "list": []
                    }
                }
            },
            "overrides": {
                "playlist:p1": {
                    "lines": []
                }
            }
        },
        "savedViews": [
            {
                "id": "view-1",
                "name": "Mine",
                "type": "tracks",
                "options": {
                    "lines": ["year"],
                    "tileLines": [],
                    "lineOptions": {}
                }
            }
        ],
        "navigation": [
            {
                "kind": "view",
                "target": "view-1"
            }
        ]
    });
    assert.strictEqual(L.dropCustomColumns(next), next, "a file without them isn't written again");
    assert.strictEqual(L.dropCustomColumns(undefined), undefined);
}

// the start page's shelf is no default any more: a Home that had it keeps it, no other gets it
{
    const layout = patch => Object.assign({
            "version": 2,
            "looksFormat": 3
        }, patch);
    const home = (shelves, patch) => layout(Object.assign({
            "surfaces": {
                "home": {
                    "zones": {
                        "shelves": shelves
                    }
                }
            }
        }, patch));
    const shelf = (type, options, patch) => Object.assign({
            "id": type.toLowerCase(),
            "type": type,
            "options": options ?? {}
        }, patch);
    const feed = shelf("serviceShelf", {
        "source": "",
        "shelf": "feed",
        "layout": "carousel",
        "size": "m"
    }, {
        "id": "service-feed",
        "hidden": true
    });
    const options = out => L.effective(out).surfaces.home.zones.shelves.find(s => s.options.shelf === "feed").options;
    const names = out => out.surfaces.home.zones.shelves.map(s => s.id);

    const kept = L.upgradeLayout(home([shelf("playlists"), feed, shelf("continue")], {
        "homeFormat": 1
    }));
    assert.deepStrictEqual(kept.surfaces.home.zones.shelves.map(s => [s.id, s.hidden]), [["playlists", undefined], ["service-feed", true], ["continue", undefined]], "in its place and hidden");
    assert.deepStrictEqual(options(kept), {
        "source": "",
        "shelf": "feed",
        "size": "m",
        "layout": "auto",
        "columns": "auto",
        "entries": "normal"
    }, "its stored style was never a choice");
    assert.strictEqual(kept.homeFormat, 2);

    // one that showed it through the old default gets that Home written down
    const old = ["search", "continue", "service-feed", "favorites", "added", "suggested-newreleases", "mostplayed", "service-mixes", "playlists", "suggested-discover"];
    const written = L.upgradeLayout(layout({
        "homeFormat": 1
    }));
    assert.deepStrictEqual(L.effective(written).surfaces.home.zones.shelves.map(s => s.id), old);
    assert.strictEqual(written.homeFormat, 2);
    assert.strictEqual(L.upgradeLayout(written), written, "once");

    // new installs and older layouts never get it
    for (const stored of [{}, layout({}), home([shelf("continue")]), home([shelf("continue")], {
            "homeFormat": 2
        })]) {
        const out = L.upgradeLayout(stored);
        assert.ok(!L.effective(out).surfaces.home.zones.shelves.some(s => s.options.shelf === "feed"), JSON.stringify(stored));
        assert.strictEqual(out.homeFormat, 2);
    }
    assert.deepStrictEqual(names(L.upgradeLayout(home([], {
        "homeFormat": 1
    }))), [], "an emptied Home stays empty");

    // removing it or resetting Home stays that way
    const removed = L.setSurface(written, "home", {
        "zones": {
            "shelves": [shelf("continue")]
        }
    });
    assert.deepStrictEqual(names(L.upgradeLayout(removed)), ["continue"]);
    assert.strictEqual(L.upgradeLayout(L.resetSurface(written, "home")).surfaces.home, undefined);
    assert.strictEqual(L.upgradeLayout(L.resetAll(written)).surfaces, undefined);

    // an entry added afterwards survives a restart, an export and import, and a reset of the rest
    const added = L.setSurface(removed, "home", {
        "zones": {
            "shelves": [shelf("continue"), feed]
        }
    });
    assert.deepStrictEqual(names(L.upgradeLayout(added)), ["continue", "service-feed"]);
    assert.deepStrictEqual(names(L.parseImport(JSON.stringify(added), L.upgradeLayout).layout), ["continue", "service-feed"]);
    // an export of the format before imports as it was
    assert.deepStrictEqual(names(L.parseImport(JSON.stringify(home([feed], {
        "homeFormat": 1
    })), L.upgradeLayout).layout), ["service-feed"]);
}

console.log("layoutmigrations: ok");
