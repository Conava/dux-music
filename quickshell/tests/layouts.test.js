// node quickshell/tests/layouts.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/Layouts.js"), "utf8").replace(".pragma library", "");
const L = new Function(source + "; return { typesFor, migrate, viewPanes, toggleViewPane, needsMigration, effective, problems, setSurface, setItem, setPageOptions, setKindDefault, pageOptions, savedViewOptions, kindDefault, parseImport, cleanSurface, resetAll, resetKindDefault, accepts, keepUnchanged, setNowPlaying, migrateLooks, floatingUse, floatingParts, sidePanelView, sideViews, extraTop, columnSort, sortKeys, columnSize, withColumnSizes, sizeName, sizeValue, artColorMode, canAddCustom, sortTemplate, newCustomLine, setOptionsAt, withServiceShelves, withShelf, withServiceShelf, setupHomeShelves, shelfLayouts, defaultShelfLook, optionSchema };")();

const types = (list) => list.filter(i => !i.hidden).map(i => i.type);
const zoneTypes = (eff, id, zone) => types(eff.surfaces[id].zones[zone]);

// An old ui-settings.json shaped like a long-used install: every customization key edited.
const edited = {
    "themeMode": "dark",
    "nowPlaying": {
        "start": "side",
        "style": "m3e",
        "layout": "artQueue",
        "showAlbum": false,
        "showAlbumInBar": true,
        "zones": {
            "top": ["volume", "lyrics", "device"],
            "seek": ["elapsed", "seekbar", "duration"],
            "controls": ["shuffle", "previous", "playPause", "next", "repeat"],
            "bottom": ["favorite", "queue", "speed"]
        }
    },
    "nowPlayingBar": {
        "zones": {
            "left": ["art", "info"],
            "controls": ["previous", "playPause", "next"],
            "seek": ["elapsed", "seekbar", "duration"],
            "right": ["queue", "lyrics", "volume", "expand"]
        }
    },
    "trackQuickActions": ["favorite", "playNext", "playlist"],
    "viewOptions": {
        "tracks": {
            "layout": "compact",
            "tileSize": "m",
            "lines": ["artist", "album", "library", "duration", "year"],
            "sort": "artist",
            "descending": true,
            "filters": {
                "library": "",
                "genre": "",
                "favorites": false
            }
        },
        "albums": {
            "layout": "list",
            "tileSize": "l",
            "lines": ["artist", "year"],
            "sort": "year",
            "descending": false,
            "filters": {
                "library": "lib1",
                "genre": "",
                "favorites": false
            }
        },
        "playlist": {
            "lines": ["artist", "duration"],
            "sort": "position",
            "descending": true
        },
        "favorites-albums": {
            "layout": "grid",
            "tileSize": "s",
            "sort": "added"
        }
    },
    "homeShelves": [{
            "id": "continue",
            "source": {
                "type": "continue"
            },
            "layout": "carousel",
            "size": "m"
        }, {
            "id": "shelf-1712345678901",
            "source": {
                "type": "playlist",
                "id": "local:7"
            },
            "layout": "list",
            "size": "l"
        }],
    "navigation": [{
            "key": "page:home",
            "kind": "page",
            "target": "home",
            "label": "",
            "hidden": false
        }, {
            "key": "playlist:local:7",
            "kind": "playlist",
            "target": "local:7",
            "label": "Road",
            "hidden": false
        }],
    "savedViews": [{
            "id": "view-1",
            "name": "Loud",
            "type": "albums",
            "options": {
                "layout": "grid",
                "sort": "year"
            }
        }],
    "artistView": "tracks"
};

// Migration: the old setup comes back unchanged through the shapes the old UI reads
{
    assert.ok(L.needsMigration(edited));
    const layout = L.migrate(edited);
    assert.strictEqual(layout.version, 2);
    assert.ok(!L.needsMigration({
        "layout": layout
    }), "a migrated file is not migrated again");
    const eff = L.effective(layout);
    assert.deepStrictEqual(eff.nowPlaying, {
        "playerLook": "floating",
        "layout": "side",
        "ambient": false,
        "controls": "card",
        "seekbar": "slider",
        "seekHandle": "bar",
        "seekWavy": true
    });
    // the old full view's style stays for migrateLooks to pick the player's look; its zones are gone
    assert.deepStrictEqual(layout.nowPlaying, {
        "style": "m3e"
    });
    assert.deepStrictEqual(Object.keys(layout.surfaces), ["bar", "home"]);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "controls"), edited.nowPlayingBar.zones.controls);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "seek"), edited.nowPlayingBar.zones.seek);
    // the heart stays at the end of the row, the rest become hover actions
    assert.deepStrictEqual(types(eff.items.track.zones.trailing), ["favorite", "library", "cloud", "duration", "more"]);
    assert.deepStrictEqual(types(eff.items.track.zones.hover), ["playNext", "addToPlaylist"]);
    // an edited bar keeps its library badge
    assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "album", "libraryBadge", "castTarget"]);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "right"), ["queue", "lyrics", "volume", "expand"]);
    assert.strictEqual(eff.surfaces.side, undefined, "no side player");
    assert.deepStrictEqual(eff.panes, ["queue", "lyrics"]);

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
    assert.deepStrictEqual(L.pageOptions(eff, "albums", "").rules.list, [{
            "field": "library",
            "op": "isAny",
            "value": ["lib1"]
        }]);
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
    assert.deepStrictEqual(types(eff.items.track.zones.hover), ["playNext", "addToPlaylist"]);
    assert.deepStrictEqual(types(L.pageOptions(eff, "artist", "a1").sections), ["tracks", "albums"]);
}

// Migration table: old key → effective result
const migrations = [
    ["empty file: defaults, library badge hidden in the bar", {}, eff => {
            assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "castTarget"]);
            assert.deepStrictEqual(eff.nowPlaying, {
                "playerLook": "floating",
                "layout": "side",
                "ambient": false,
                "controls": "card",
                "seekbar": "slider",
                "seekHandle": "bar",
                "seekWavy": true
            });
            assert.deepStrictEqual(eff.panes, ["lyrics", "queue"]);
        }],
    ["unedited bar with the album shown: defaults plus the album", {
            "nowPlaying": {
                "showAlbumInBar": true
            }
        }, eff => assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "album", "castTarget"])],
    ["old zones with unknown and repeated ids are cleaned the old way", {
            "nowPlayingBar": {
                "zones": {
                    "left": ["art", "bogus", "art"],
                    "right": "volume"
                }
            }
        }, eff => {
            assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover"]);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "right"), []);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "controls"), []);
        }],
    ["quick actions without favorite: favorite stays at the end of the row", {
            "trackQuickActions": ["queue", "details"]
        }, eff => {
            assert.deepStrictEqual(types(eff.items.track.zones.hover), ["addToQueue", "details"]);
            assert.ok(types(eff.items.track.zones.trailing).indexOf("favorite") >= 0);
        }],
    ["a layout without a version wins over the old keys", {
            "nowPlaying": {
                "style": "m3e"
            },
            "layout": {
                "nowPlaying": {
                    "playerLook": "card"
                }
            }
        }, eff => assert.strictEqual(eff.nowPlaying.playerLook, "card")],
    ["the oldest bar: right-hand buttons with a shown flag and a seekbar style", {
            "nowPlaying": {
                "layout": "artLyrics",
                "showAlbum": true,
                "style": "m3e"
            },
            "nowPlayingBar": {
                "buttons": [{
                        "id": "favorite",
                        "shown": true
                    }, {
                        "id": "lyrics",
                        "shown": true
                    }, {
                        "id": "queue",
                        "shown": true
                    }, {
                        "id": "sleep",
                        "shown": false
                    }, {
                        "id": "cast",
                        "shown": true
                    }, {
                        "id": "volume",
                        "shown": true
                    }, "junk", {
                        "id": "bogus",
                        "shown": true
                    }],
                "seekbar": "times"
            }
        }, eff => {
            const right = eff.surfaces.bar.zones.right;
            assert.deepStrictEqual(right.map(i => i.type), ["favorite", "lyrics", "queue", "sleep", "device", "volume"]);
            assert.deepStrictEqual(right.filter(i => i.hidden).map(i => i.type), ["sleep"]);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "castTarget"], "the badge takes the new default");
            assert.deepStrictEqual(zoneTypes(eff, "bar", "seek"), ["elapsed", "seekbar", "duration"]);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "controls"), ["shuffle", "previous", "playPause", "next", "repeat"]);
            assert.deepStrictEqual(eff.panes, ["lyrics", "queue"]);
            assert.deepStrictEqual(eff.nowPlaying, {
                "playerLook": "floating",
                "layout": "side",
                "ambient": false,
                "controls": "card",
                "seekbar": "slider",
                "seekHandle": "bar",
                "seekWavy": true
            });
        }],
    ["the oldest bar without its seekbar", {
            "nowPlayingBar": {
                "seekbar": "hidden"
            }
        }, eff => {
            assert.deepStrictEqual(zoneTypes(eff, "bar", "seek"), []);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "castTarget"]);
        }],
    ["garbage values are ignored", {
            "nowPlaying": "x",
            "nowPlayingBar": [],
            "viewOptions": {
                "tracks": 5,
                "nope": {}
            },
            "homeShelves": [7, {
                    "source": "x"
                }],
            "trackQuickActions": "favorite"
        }, eff => {
            assert.deepStrictEqual(eff.lists.overrides, {});
            assert.deepStrictEqual(types(eff.surfaces.home.zones.shelves), types(L.effective({}).surfaces.home.zones.shelves));
        }]
];
for (const [name, raw, check] of migrations) {
    const layout = L.migrate(raw);
    check(L.effective(layout), name);
    assert.strictEqual(L.needsMigration({
        "layout": layout
    }), false, name);
}

// Cleaning: the file is never trusted
{
    const many = Array.from({
        "length": 50
    }, () => ({
            "type": "spacer"
        }));
    const cleaned = L.cleanSurface("bar", {
        "zones": {
            "left": many,
            "controls": [{
                    "id": "Bad Id",
                    "type": "playPause",
                    "placement": "sideways",
                    "hidden": "yes"
                }, {
                    "id": "x",
                    "type": "next"
                }, {
                    "id": "x",
                    "type": "previous"
                }, {
                    "type": "evil\u0000"
                }, "playPause", null, {
                    "type": "fromTheFuture",
                    "options": {
                        "speed": 3,
                        "nested": {
                            "a": 1
                        },
                        "bad key": 1
                    }
                }],
            "seek": {
                "length": 1
            },
            "right": [{
                    "type": "spacer",
                    "options": {
                        "size": "huge"
                    }
                }]
        }
    });
    assert.strictEqual(cleaned.zones.left.length, 32, "zones are capped");
    assert.deepStrictEqual(cleaned.zones.controls.map(i => i.type), ["playPause", "next", "previous", "fromTheFuture"]);
    assert.deepStrictEqual(cleaned.zones.controls.map(i => i.id), ["playpause", "x", "previous", "fromthefuture"]);
    assert.deepStrictEqual(cleaned.zones.controls[0].placement, "auto");
    assert.strictEqual(cleaned.zones.controls[0].hidden, false);
    assert.deepStrictEqual(cleaned.zones.controls[3].options, {
        "speed": 3
    }, "unknown types and plain unknown options are kept");
    assert.deepStrictEqual(cleaned.zones.seek.map(i => i.type), ["elapsed", "seekbar", "duration"], "a non-list zone is the default");
    assert.deepStrictEqual(cleaned.zones.right[0].options, {
        "size": "m"
    });
    const ids = Object.keys(cleaned.zones).reduce((all, z) => all.concat(cleaned.zones[z].map(i => i.id)), []);
    assert.strictEqual(new Set(ids).size, ids.length, "ids are unique within a surface");

    const item = L.effective({
        "items": {
            "track": {
                "zones": {
                    "menu": [{
                            "type": "playNext"
                        }, {
                            "type": "playNext"
                        }, {
                            "type": "divider"
                        }, {
                            "type": "divider"
                        }],
                    "trailing": [{
                            "type": "spacer"
                        }, {
                            "type": "spacer"
                        }, {
                            "type": "more"
                        }, {
                            "type": "more"
                        }]
                }
            }
        }
    }).items.track;
    assert.deepStrictEqual(types(item.zones.menu), ["playNext", "divider", "divider"]);
    assert.deepStrictEqual(types(item.zones.trailing), ["spacer", "spacer", "more"]);
    assert.deepStrictEqual(types(item.zones.context), types(item.zones.menu), "the right-click menu follows the ⋮ menu");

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
                    "sections": [{
                            "type": "albums",
                            "hidden": true
                        }, {
                            "type": "tracks",
                            "hidden": true
                        }, {
                            "type": "artists",
                            "hidden": true
                        }, {
                            "type": "spam"
                        }]
                }
            }
        }
    }).lists;
    assert.deepStrictEqual(lists.overrides.tracks, {
        "lines": ["artist"],
        "rules": {
            "match": "all",
            "list": [{
                    "field": "favorite",
                    "op": "is",
                    "value": true
                }]
        },
        "extra": "kept"
    });
    assert.deepStrictEqual(Object.keys(lists.overrides), ["tracks", "playlist:p1", "favorites"], "keys must match the kind");
    const sections = lists.overrides.favorites.sections;
    assert.deepStrictEqual(sections.map(s => s.type), ["albums", "tracks", "artists"]);
    assert.ok(sections.some(s => !s.hidden), "one section stays visible");
}

// Problems: essentials warn
const problemCases = [
    ["defaults have none", "bar", {}, []],
    ["no play/pause", "bar", {
            "surfaces": {
                "bar": {
                    "zones": {
                        "controls": [{
                                "type": "next"
                            }]
                    }
                }
            }
        }, ["noPlayPause"]],
    ["hidden play/pause counts as none", "bar", {
            "surfaces": {
                "bar": {
                    "zones": {
                        "controls": [{
                                "type": "playPause",
                                "hidden": true
                            }]
                    }
                }
            }
        }, ["noPlayPause"]],
    ["bar without a way to the full view", "bar", {
            "surfaces": {
                "bar": {
                    "zones": {
                        "left": [{
                                "type": "artists"
                            }]
                    }
                }
            }
        }, ["noFullView"]],
    ["expand opens the full view", "bar", {
            "surfaces": {
                "bar": {
                    "zones": {
                        "left": [],
                        "right": [{
                                "type": "expand"
                            }]
                    }
                }
            }
        }, []],
    ["item without ⋮", "album", {
            "items": {
                "album": {
                    "zones": {
                        "trailing": [{
                                "type": "play"
                            }]
                    }
                }
            }
        }, ["noMenuButton"]],
    ["home has no essentials", "home", {
            "surfaces": {
                "home": {
                    "zones": {
                        "shelves": []
                    }
                }
            }
        }, []]
];
for (const [name, id, layout, expected] of problemCases)
    assert.deepStrictEqual(L.problems(L.effective(layout), id), expected, name);

// The lyrics and queue panes in the bar's order, and the ones the panel toggle opens
const bar = right => ({
        "surfaces": {
            "bar": {
                "zones": {
                    "right": right.map(t => typeof t === "string" ? {
                            "type": t
                        } : t)
                }
            }
        }
    });
const paneCases = [
    ["bar order", bar(["queue", "lyrics"]), ["queue", "lyrics"], ["queue", "lyrics"]],
    ["a pane the bar doesn't show goes last", bar(["queue"]), ["queue", "lyrics"], ["queue"]],
    ["neither in the bar keeps the default order", bar(["volume"]), ["lyrics", "queue"], []],
    ["a hidden button counts as not shown", bar([{
                "type": "lyrics",
                "hidden": true
            }, "queue"]), ["queue", "lyrics"], ["queue"]]
];
for (const [name, layout, expected, views] of paneCases) {
    const eff = L.effective(layout);
    assert.deepStrictEqual([eff.panes, L.sideViews(eff.surfaces.bar)], [expected, views], name);
}

// The dock button is gone: a stored one is dropped, and a stored side player layout is ignored and can't be written
{
    const stored = bar(["volume", "dock", "queue"]);
    stored.surfaces.side = {
        "zones": {
            "top": [{
                    "type": "sleep"
                }]
        }
    };
    const eff = L.effective(stored);
    assert.deepStrictEqual([zoneTypes(eff, "bar", "right"), eff.surfaces.side], [["volume", "queue"], undefined]);
    assert.strictEqual(L.setSurface({}, "side", {
        "zones": {
            "top": []
        }
    }).surfaces, undefined);
    // unknown zones from a newer version survive an edit
    const layout = L.setSurface({
        "surfaces": {
            "bar": {
                "zones": {
                    "future": [{
                            "type": "x"
                        }]
                }
            }
        }
    }, "bar", {
        "zones": {}
    });
    assert.ok(Array.isArray(layout.surfaces.bar.zones.future));
}

// Moving an element: a zone takes only its types, and a single type only once
const one = type => [{
        "type": type
    }];
const acceptCases = [
    ["new type", "track", "hover", [], "playNext", true],
    ["already there", "track", "hover", one("playNext"), "playNext", false],
    ["already at the row end", "track", "trailing", one("more"), "more", false],
    ["spacers repeat", "track", "trailing", one("spacer"), "spacer", true],
    ["dividers repeat", "track", "menu", one("divider"), "divider", true],
    ["wrong zone", "track", "hover", [], "spacer", false],
    ["bar buttons repeat", "bar", "right", one("volume"), "volume", true],
    ["add to playlist at the end of a track row", "track", "trailing", [], "addToPlaylist", true],
    ["add to playlist at the end of a queue row", "queue", "trailing", [], "addToPlaylist", true],
    ["add to playlist at the end of an artist row", "artist", "trailing", [], "addToPlaylist", false],
    ["lyric line in a bar row", "bar", "left", [], "lyricLine", true],
    ["lyric line in the transport row", "bar", "controls", [], "lyricLine", true],
    ["lyric line in the seek line", "bar", "seek", [], "lyricLine", true],
    ["a cover in the bar's right zone", "bar", "right", [], "cover", true],
    ["times outside the seek line", "bar", "right", [], "elapsed", true],
    ["the seekbar on a line of its own", "bar", "seekBelow", [], "seekbar", true],
    ["no seekbar in a row it shares", "bar", "right", [], "seekbar", false],
    ["expand in the bar", "bar", "seekBelow", [], "expand", true],
    ["no seekbar beside the transport", "bar", "controls", [], "seekbar", false],
    ["the full views are gone", "fullM3e", "controls", [], "playPause", false]
];
for (const [name, id, zone, list, type, expected] of acceptCases)
    assert.strictEqual(L.accepts(id, zone, list, type), expected, name);

// The bar's lyric line is off until it is added
for (const zone of ["left", "controls", "right"])
    assert.ok(!zoneTypes(L.effective({}), "bar", zone).includes("lyricLine"), "not in the default bar: " + zone);

// The player has a zone above and below the seekbar, taking every element
for (const zone of ["seekAbove", "seekBelow"]) {
    for (const type of ["lyricLine", "title", "text", "cover", "elapsed", "seekbar", "playPause", "volume", "details", "spacer", "divider"])
        assert.ok(L.accepts("bar", zone, [], type), type + " in " + zone);
}

// A layout from before these zones reads as empty new zones, with every old zone as it was
const oldBar = {
    "surfaces": {
        "bar": {
            "zones": {
                "left": [{
                        "id": "cover",
                        "type": "cover"
                    }]
            }
        }
    }
};
for (const stored of [{}, oldBar, edited]) {
    const eff = L.effective(L.migrate(stored));
    assert.deepStrictEqual(eff.surfaces.bar.zones.seekAbove, [], "above");
    assert.deepStrictEqual(eff.surfaces.bar.zones.seekBelow, [], "below");
}
assert.deepStrictEqual(zoneTypes(L.effective({}), "bar", "seek"), ["elapsed", "seekbar", "duration"]);

// The new zones survive a write and a read; the rest of the surface stays
const withZone = (id, zone, list) => {
    const zones = JSON.parse(JSON.stringify(L.effective({}).surfaces[id].zones));
    zones[zone] = list;
    return L.setSurface({}, id, {
        "zones": zones
    });
};
{
    const stored = JSON.parse(JSON.stringify(withZone("bar", "seekBelow", [{
                        "type": "lyricLine"
                    }, {
                        "type": "volume"
                    }])));
    const eff = L.effective(stored);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "seekBelow"), ["lyricLine", "volume"]);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "right"), zoneTypes(L.effective({}), "bar", "right"));
}

// The width option of a lyric line only means something in the bar's left and right zones
{
    const options = (id, zone, type) => L.effective(withZone(id, zone, [{
                    "type": type
                }])).surfaces[id].zones[zone][0].options;
    assert.strictEqual(options("bar", "right", "lyricLine").width, "m");
    assert.strictEqual(options("bar", "seekAbove", "lyricLine").width, undefined);
    assert.strictEqual(options("bar", "seekAbove", "lyricLine").smooth, false);
    assert.strictEqual(options("bar", "left", "cover").size, undefined);
}

// The panes follow the bar's reading order: the transport row before the seek line
{
    const zones = JSON.parse(JSON.stringify(L.effective({}).surfaces.bar.zones));
    zones.seek.push({
        "type": "sleep"
    }, {
        "type": "lyrics"
    });
    zones.controls.push({
        "type": "speed"
    }, {
        "type": "queue"
    });
    const eff = L.effective(L.setSurface({}, "bar", {
        "zones": zones
    }));
    assert.deepStrictEqual(eff.panes, ["queue", "lyrics"]);
}

// Lines a page shows when nothing changed them
const lineCases = [
    ["search tracks", "search", ["artist", "album"]],
    ["tracks", "tracks", ["artist", "album"]],
    ["album: the track artist on every row", "album", ["artist"]]
];
for (const [name, kind, expected] of lineCases)
    assert.deepStrictEqual(L.pageOptions(L.effective({}), kind, "").lines, expected, name);

// An empty list meant "the defaults" in the old model
const emptyCases = [
    ["no hover actions", {
            "trackQuickActions": []
        }, eff => types(eff.items.track.zones.hover), types(L.effective({}).items.track.zones.hover)],
    ["no home shelves", {
            "homeShelves": []
        }, eff => zoneTypes(eff, "home", "shelves"), zoneTypes(L.effective({}), "home", "shelves")]
];
for (const [name, old, pick, expected] of emptyCases)
    assert.deepStrictEqual(pick(L.effective(L.migrate(old))), expected, name);

// Names on Object.prototype are not catalogue entries
const protoCases = [
    ["saved view type", () => L.effective({
                "savedViews": [{
                        "id": "v",
                        "name": "v",
                        "type": "constructor"
                    }, {
                        "id": "w",
                        "name": "w",
                        "type": "__proto__"
                    }]
            }).savedViews.length, 0],
    ["list override key", () => Object.keys(L.effective({
                "lists": {
                    "overrides": {
                        "constructor": {
                            "layout": "grid"
                        }
                    }
                }
            }).lists.overrides).length, 0],
    ["old quick action", () => types(L.effective(L.migrate({
                    "trackQuickActions": ["constructor", "playNext"]
                })).items.track.zones.hover), ["playNext"]]
];
for (const [name, run, expected] of protoCases)
    assert.deepStrictEqual(run(), expected, name);

// A write keeps the objects of what it didn't change
{
    const before = L.effective({});
    const after = L.keepUnchanged(before, L.effective(L.setSurface({}, "bar", {
        "zones": {
            "right": one("volume")
        }
    })));
    assert.strictEqual(after.surfaces.home, before.surfaces.home);
    assert.notStrictEqual(after.surfaces.bar, before.surfaces.bar);
    assert.deepStrictEqual(zoneTypes(after, "bar", "right"), ["volume"]);
}

// Turning "Same as ⋮ menu" off starts the right-click menu as a copy
{
    const layout = L.setItem({}, "track", {
        "contextSameAsMenu": false
    });
    const item = L.effective(layout).items.track;
    assert.strictEqual(item.contextSameAsMenu, false);
    assert.deepStrictEqual(types(item.zones.context), types(item.zones.menu));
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

// Resets: all of it keeps only the saved views; a kind's default keeps the pages' own changes
{
    const layout = L.migrate(edited);
    assert.deepStrictEqual(L.resetAll(layout), {
        "version": 2,
        "navigationFormat": 2,
        "savedViews": edited.savedViews
    });
    const changed = L.setPageOptions(L.setKindDefault(layout, "playlist", {
        "layout": "compact"
    }), "playlist", "p1", {
        "layout": "list",
        "sort": "title"
    });
    const eff = L.effective(L.resetKindDefault(changed, "playlist"));
    assert.strictEqual(L.kindDefault(eff, "playlist").layout, "list");
    assert.strictEqual(L.pageOptions(eff, "playlist", "p1").sort, "title");
}

// The default bar has shuffle and repeat around the transport
assert.deepStrictEqual(zoneTypes(L.effective({}), "bar", "controls"), ["shuffle", "previous", "playPause", "next", "repeat"]);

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
        "seekWavy": true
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
    const kept = { "playerLook": "card", "layout": "side", "ambient": true, "controls": "integrated", "seekbar": "bar", "seekHandle": "dot", "seekWavy": false };
    for (const form of ["tabs", "buttons"]) {
        const stored = { "version": 2, "looksFormat": 3, "nowPlaying": Object.assign({ "sidePanes": form }, kept) };
        assert.deepStrictEqual(L.effective(L.migrateLooks(stored)).nowPlaying, kept, form);
        assert.deepStrictEqual(L.parseImport(JSON.stringify(stored), raw => L.migrateLooks(raw)).layout.nowPlaying, kept, form + " imported");
    }
    for (const pane of ["lyrics", "queue"])
        assert.deepStrictEqual(L.viewPanes(pane, true), [pane]);
}

// The bar's Across the top line: empty by default, keeps a seekbar
{
    const withAcross = L.effective({
        "surfaces": {
            "bar": {
                "zones": {
                    "across": [{
                            "type": "seekbar"
                        }, {
                            "type": "favorite"
                        }]
                }
            }
        }
    });
    assert.deepStrictEqual(L.effective({}).surfaces.bar.zones.across, []);
    assert.deepStrictEqual(zoneTypes(withAcross, "bar", "across"), ["seekbar", "favorite"]);
    assert.ok(L.typesFor("bar", "across").indexOf("seekbar") >= 0);
}

// The Play/pause label option is a boolean that defaults to off, in every zone
{
    for (const zone of ["controls", "right"]) {
        const label = value => L.cleanSurface("bar", {
                "zones": {
                    [zone]: [{
                            "type": "playPause",
                            "options": {
                                "label": value
                            }
                        }]
                }
            }).zones[zone][0].options.label;
        assert.deepStrictEqual([label(true), label("yes"), label(undefined)], [true, false, false], zone);
    }
}

// The title's heart
{
    // the default layouts carry the heart; a customized title keeps what it had
    assert.strictEqual(L.effective({}).surfaces.bar.zones.left.find(i => i.type === "title").options.favorite, true);
    assert.strictEqual(L.setSurface({}, "bar", {
        "zones": {
            "left": [{
                    "type": "title"
                }]
        }
    }).surfaces.bar.zones.left[0].options.favorite, false);
}

// Import
const imports = [
    ["not JSON", "{", "notJson"],
    ["not a layout", "[1]", "notLayout"],
    ["no version", "{}", "notLayout"],
    ["too large", " ".repeat(1048577), "tooLarge"],
    ["a layout", JSON.stringify(L.migrate(edited)), ""]
];
for (const [name, text, problem] of imports)
    assert.strictEqual(L.parseImport(text).problem, problem, name);
assert.deepStrictEqual(L.effective(L.parseImport(JSON.stringify(L.migrate(edited))).layout).surfaces.bar, L.effective(L.migrate(edited)).surfaces.bar, "an export imports to the same layout");

{
    const withCustom = L.setKindDefault({}, "tracks", Object.assign(L.kindDefault(L.effective({}), "tracks"), {
        "lines": ["custom:k1"]
    }));
    const stored = L.setPageOptions(withCustom, "playlist", "p1", Object.assign(L.pageOptions(L.effective(withCustom), "playlist", "p1"), {
        "sort": "custom:k1",
        "lines": ["custom:k1"]
    }));
    assert.strictEqual(L.pageOptions(L.effective(stored), "playlist", "p1").sort, "custom:k1");
    const gone = L.setPageOptions(stored, "playlist", "p1", Object.assign(L.pageOptions(L.effective(stored), "playlist", "p1"), {
        "lines": []
    }));
    assert.strictEqual(L.pageOptions(L.effective(gone), "playlist", "p1").sort, "position", "custom sort without the line falls back to the kind's sort");
    const view = {
        "type": "tracks",
        "options": {
            "sort": "custom:k1"
        }
    };
    assert.strictEqual(L.savedViewOptions(L.effective({}), view).sort, L.kindDefault(L.effective({}), "tracks").sort, "saved view");
}

// Several custom text columns, each with its own template, sort and width
{
    const read = record => L.kindDefault(L.effective(L.setKindDefault({}, "tracks", record)), "tracks");
    const record = {
        "lines": ["artist", "custom:k1", "custom:p9", "year"],
        "sort": "custom:p9",
        "lineOptions": {
            "title": {"size": 1.5},
            "custom:k1": {"title": "Release", "template": "%album% (%year%)", "sort": "year", "size": 1},
            "custom:p9": {"title": "Quality", "template": "%format%", "size": 0.7}
        }
    };
    const got = read(record);
    assert.deepStrictEqual(got.lines, record.lines, "two custom columns are kept");
    assert.deepStrictEqual(got.lineOptions, record.lineOptions, "each keeps its own template, sort and size");
    assert.strictEqual(got.sort, "custom:p9");

    const nine = Array.from({length: 10}, (_, i) => "custom:c" + i);
    assert.strictEqual(read({"lines": nine}).lines.length, 8, "custom columns are capped");
    assert.deepStrictEqual(read({"lines": ["custom:a b", "custom:", "custom:ok"]}).lines, ["custom:ok"], "bad custom keys are dropped");

    const hostile = read({
        "lineOptions": {
            "custom:k1": {"title": "x".repeat(65), "template": "a\u0000b", "sort": "bad sort!", "size": 99},
            "artist": {"title": "no title on a built-in column", "template": "%x%", "size": 0.01},
            "bad key": {"size": 1},
            "year": "text"
        }
    }).lineOptions;
    assert.deepStrictEqual(hostile, {"custom:k1": {"size": 3}, "artist": {"size": 0.4}}, "hostile values are rejected or clamped");

    // the old format: lines ["custom"], lineTemplate, lineTitle, sort "custom"
    const old = read({"lines": ["artist", "custom"], "lineTemplate": "%year%", "lineTitle": "Y", "sort": "custom"});
    assert.deepStrictEqual(old.lines, ["artist", "custom:c1"]);
    assert.deepStrictEqual(old.lineOptions, {"custom:c1": {"title": "Y", "template": "%year%"}}, "the old template and title carry over");
    assert.strictEqual(old.sort, "custom:c1");
    assert.strictEqual(old.lineTemplate, undefined);

    const o = {"lines": ["artist", "custom:k1"], "lineOptions": {"artist": {"sort": "albumArtist"}, "custom:k1": {"template": "%year%", "sort": "custom:zz"}}};
    assert.strictEqual(L.columnSort(o, "artist"), "albumArtist", "Sort by changes what a header sorts");
    assert.strictEqual(L.columnSort(o, "album"), "album", "no Sort by means its own key");
    assert.strictEqual(L.columnSort(o, "custom:k1"), "custom:k1", "a sort on a column that is gone falls back to the column's text");
    assert.strictEqual(L.sortTemplate(o, "custom:k1"), "%year%");
    assert.strictEqual(L.sortTemplate(o, "custom:k2"), "", "a custom sort without options sorts by empty text");
    assert.strictEqual(L.sortTemplate(o, "year"), null);
    assert.strictEqual(L.columnSize(o, "artist"), 1);
    assert.deepStrictEqual(["s", "m", "l"].map(k => L.sizeName(({"s": 0.7, "m": 1, "l": 1.5})[k])), ["s", "m", "l"]);
    assert.strictEqual(L.sizeName(1.2), "", "a dragged width lights no preset");
    assert.strictEqual(L.newCustomLine(["custom:c1", "custom:c3"]), "custom:c2");
    assert.strictEqual(L.newCustomLine(["custom:c1"], {"sort": "custom:c2"}), "custom:c3", "a stored page sort keeps its id taken");
    assert.strictEqual(L.newCustomLine(["custom:c1"], {"lineOptions": {"artist": {"sort": "custom:c2"}}}), "custom:c3", "a column's Sort by keeps its id taken");
    assert.deepStrictEqual(["s", "m", "l"].map(L.sizeValue), [0.7, 1, 1.5]);
    assert.strictEqual(L.canAddCustom(nine.slice(0, 7)), true);
    assert.strictEqual(L.canAddCustom(nine.slice(0, 8)), false, "the eighth custom column is the last");
}

// Filter rules
{
    const rule = (field, op, value) => ({ field, op, value });
    const genre = rule("genre", "isAny", ["Rock", "Metal"]);
    const stored = rules => ({
        "lists": {
            "overrides": {
                "tracks": { rules }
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
        "savedViews": [{
                "id": "v",
                "name": "V",
                "type": "tracks",
                "options": {
                    "rules": {
                        "match": "any",
                        "list": [genre, "junk"]
                    }
                }
            }]
    }).savedViews[0];
    assert.deepStrictEqual(view.options.rules, {
        "match": "any",
        "list": [genre]
    });

    // hostile and broken input: nothing throws, what can't be trusted goes
    assert.deepStrictEqual(clean({
        "match": "some",
        "list": [null, 3, "x", {}, {
                "field": "bad field",
                "op": "is"
            }, {
                "field": 5,
                "op": "is"
            }, {
                "op": "is"
            }, {
                "field": "a".repeat(33),
                "op": "is"
            }]
    }), {
        "match": "all",
        "list": []
    });
    assert.deepStrictEqual(clean({ "list": "genre" }), { "match": "all", "list": [] }, "a list that isn't one");
    assert.strictEqual(L.effective(stored("junk")).lists.overrides.tracks.rules, undefined, "rules that aren't an object");
    const values = v => clean({
        "list": [rule("genre", "isAny", v)]
    }).list[0].value;
    assert.strictEqual(values("a\u0007"), undefined, "control characters");
    assert.strictEqual(values("a".repeat(257)), undefined, "a long value");
    assert.strictEqual(values(Infinity), undefined, "an infinite number");
    assert.strictEqual(values({ "a": 1 }), undefined, "an object");
    assert.strictEqual(values(["ok", "a\u0007"]), undefined, "a bad entry in a list");
    assert.strictEqual(values([["nested"]]), undefined, "a nested list");
    assert.strictEqual(values(new Array(33).fill("a")), undefined, "33 values");
    assert.strictEqual(values(new Array(32).fill("a")).length, 32, "32 values");
    assert.strictEqual(clean({
        "list": new Array(40).fill(genre)
    }).list.length, 32, "at most 32 rules");
    assert.deepStrictEqual(clean({
        "list": [{ "field": "mood", "op": "soundsLike", "value": "sad" }]
    }).list, [{ "field": "mood", "op": "soundsLike", "value": "sad" }], "a rule from a newer version is kept");

    // old filters become rules once, on the kinds that have rules
    const filters = (kind, f, more) => L.effective({
        "lists": {
            "overrides": {
                [kind]: Object.assign({ "filters": f }, more)
            }
        }
    }).lists.overrides[kind];
    const old = filters("tracks", { "library": "l1", "genre": "Rock", "favorites": true });
    assert.deepStrictEqual(old, {
        "rules": {
            "match": "all",
            "list": [rule("library", "isAny", ["l1"]), rule("genre", "isAny", ["Rock"]), rule("favorite", "is", true)]
        }
    });
    assert.deepStrictEqual(filters("tracks", { "library": "", "genre": "", "favorites": false }), {}, "empty filters leave nothing");
    assert.deepStrictEqual(filters("playlists", { "library": "l1" }).filters, { "library": "l1" }, "playlists keep their library filter");
    assert.strictEqual(filters("playlists", { "library": "l1" }).rules, undefined);

    // saving a page as a view turns its locked filter into a rule next to the page's rules
    const locked = filters("albums", { "genre": "Rock" }, {
        "rules": {
            "match": "all",
            "list": [rule("year", "is", 1)]
        }
    });
    assert.deepStrictEqual(locked.rules.list, [rule("genre", "isAny", ["Rock"]), rule("year", "is", 1)]);
    const anyOfTwo = filters("albums", { "genre": "Rock" }, {
        "rules": {
            "match": "any",
            "list": [rule("year", "is", 1), rule("year", "is", 2)]
        }
    });
    assert.strictEqual(anyOfTwo.filters.genre, "Rock", "a filter over any of two rules stays a filter");
    assert.strictEqual(anyOfTwo.rules.list.length, 2);
    assert.strictEqual(filters("albums", { "genre": "Rock" }, {
        "rules": {
            "match": "any",
            "list": [rule("year", "is", 1)]
        }
    }).rules.match, "all", "any of one rule joins the filter");
}

console.log("layouts: ok");

// Unknown top-level keys survive a write; only the old-format keys that migrate() consumed go.
assert.deepStrictEqual(L.extraTop({ "layout": { "version": 1 }, "future": { "a": 1 }, "nowPlaying": {} }), { "layout": { "version": 1 }, "future": { "a": 1 }, "nowPlaying": {} });
assert.deepStrictEqual(L.extraTop({ "themeMode": "dark", "future": 2, "nowPlaying": {}, "savedViews": [] }), { "themeMode": "dark", "future": 2 });
assert.deepStrictEqual(L.extraTop("junk"), {});

// setOptionsAt writes to the captured target, whatever page is current
{
    const list = [{ "field": "year", "op": "is", "value": 2000 }];
    const rules = { "match": "all", "list": list };
    let s = L.setOptionsAt({}, { kind: "tracks", itemId: "", allScope: false }, { rules });
    assert.deepStrictEqual(L.pageOptions(L.effective(s), "tracks", "").rules.list.length, 1);
    assert.strictEqual(L.pageOptions(L.effective(s), "albums", "").rules.list.length, 0, "other pages are untouched");
    const sorted = L.setPageOptions({}, "tracks", "", Object.assign(L.pageOptions(L.effective({}), "tracks", ""), { "sort": "year" }));
    assert.strictEqual(L.pageOptions(L.effective(L.setOptionsAt(sorted, { kind: "tracks", itemId: "", allScope: false }, { rules })), "tracks", "").sort, "year", "other options stay");
    s = L.setOptionsAt({}, { kind: "playlist", itemId: "p1", allScope: true }, { rules });
    assert.strictEqual(L.kindDefault(L.effective(s), "playlist").rules.list.length, 1, "all pages: the kind's default");
    assert.strictEqual(L.pageOptions(L.effective(s), "playlist", "p1").rules.list.length, 1);
    const view = { id: "v1", name: "V", type: "tracks", options: {} };
    const withView = { savedViews: [view] };
    s = L.setOptionsAt(withView, { view: "v1" }, { rules });
    assert.strictEqual(L.savedViewOptions(L.effective(s), L.effective(s).savedViews[0]).rules.list.length, 1);
    assert.deepStrictEqual(L.effective(L.setOptionsAt({}, { view: "gone" }, { rules })).savedViews, [], "a deleted view is not recreated");
    assert.strictEqual(L.effective(L.setOptionsAt(withView, { view: "gone" }, { rules })).savedViews[0].options.rules, undefined, "another view is not touched");
}

// a column drag stores both sizes at once; 1 removes the size and an emptied entry
{
    const o = { "lineOptions": { "artist": { "size": 2, "sort": "album" }, "album": { "size": 0.5 }, "year": { "size": 1.5 } } };
    const r = L.withColumnSizes(o, { "artist": 1, "album": 1, "genre": 0.8 });
    assert.deepStrictEqual(r.lineOptions, { "artist": { "sort": "album" }, "year": { "size": 1.5 }, "genre": { "size": 0.8 } });
    assert.strictEqual(o.lineOptions.album.size, 0.5);
}

// the Speed dial and Genre chips shelves are known types the Home picker offers, and keep their options
{
    for (const type of ["speedDial", "genreChips"]) {
        assert.ok(L.typesFor("home", "shelves").indexOf(type) >= 0, type);
    }
    const eff = L.effective({ "surfaces": { "home": { "zones": { "shelves": [{ "id": "s1", "type": "speedDial", "options": { "size": "l" } }] } } } });
    assert.deepStrictEqual(eff.surfaces.home.zones.shelves.map(s => [s.type, s.options.size]), [["speedDial", "l"]]);
}

// Collection tiles is kept only as a boolean
{
    const read = v => L.pageOptions(L.effective({ "lists": { "defaults": { "playlists": { "collectionTiles": v } } } }), "playlists", "").collectionTiles;
    assert.strictEqual(read(true), true);
    assert.strictEqual(read("yes"), undefined);
}

// The Artists page's Subscriptions section is kept only as a boolean and a stored layout without it keeps working
{
    const read = v => L.pageOptions(L.effective({ "lists": { "defaults": { "artists": { "subscriptions": v } } } }), "artists", "").subscriptions;
    assert.strictEqual(read(false), false);
    assert.strictEqual(read(true), true);
    assert.strictEqual(read("no"), undefined);
    assert.strictEqual(L.pageOptions(L.effective({}), "artists", "").subscriptions, undefined);
}

// a followed-artists list's All choice is kept only as a boolean
{
    const read = v => L.pageOptions(L.effective({ "lists": { "overrides": { "artists": { "allArtists": v } } } }), "artists", "").allArtists;
    assert.strictEqual(read(true), true);
    assert.strictEqual(read("all"), undefined);
}

// a custom page's own options are checked on load: a bad value is dropped, a good one survives
{
    const view = (options, icon) => ({ "savedViews": [{ "id": "v1", "name": "V", "type": "tracks", "options": options, "icon": icon }] });
    const read = (options, icon) => L.effective(view(options, icon)).savedViews[0];
    const good = read({ "limit": 50, "click": "one", "ranked": true, "shuffleButton": false, "sort": "random", "group": "artist" }, "star");
    assert.deepStrictEqual([good.options.limit, good.options.click, good.options.ranked, good.options.shuffleButton, good.options.sort, good.options.group, good.icon], [50, "one", true, false, "random", "artist", "star"]);
    const bad = read({ "limit": 7, "click": "all", "ranked": "yes", "shuffleButton": 0 }, "../x");
    assert.deepStrictEqual([bad.options.limit, bad.options.click, bad.options.ranked, bad.options.shuffleButton, bad.icon], [undefined, undefined, undefined, undefined, undefined]);
    assert.strictEqual(read({ "limit": "50" }).options.limit, undefined, "a number as text");
    assert.strictEqual(read({}, "x".repeat(49)).icon, undefined, "an icon name has a bound");
    assert.strictEqual(L.savedViewOptions(L.effective({}), read({})).limit, undefined, "no limit unless set");
}

// editing a custom page keeps its icon and the new options
{
    const s = { "savedViews": [{ "id": "v1", "name": "V", "type": "tracks", "options": {}, "icon": "bolt" }] };
    const next = L.effective(L.setOptionsAt(s, { view: "v1" }, { "limit": 25, "ranked": true })).savedViews[0];
    assert.deepStrictEqual([next.icon, next.options.limit, next.options.ranked], ["bolt", 25, true]);
}

// the cover color choice, from the stored one or the two old toggles
for (const [raw, want] of [
    [{}, "off"],
    [null, "off"],
    [{ "artColors": false, "artColorsApp": true }, "off"],
    [{ "artColors": true }, "nowPlaying"],
    [{ "artColors": true, "artColorsApp": false }, "nowPlaying"],
    [{ "artColors": true, "artColorsApp": true }, "app"],
    [{ "artColorMode": "nowPlaying", "artColors": true, "artColorsApp": true }, "nowPlaying"],
    [{ "artColorMode": "off", "artColors": true, "artColorsApp": true }, "off"],
    [{ "artColorMode": "bogus", "artColors": true, "artColorsApp": true }, "app"],
]) assert.strictEqual(L.artColorMode(raw), want, JSON.stringify(raw));

// the narrow sort menu: the number column's key, the custom columns' keys, then the built-in ones, once each
{
    const builtin = ["title", "artist", "year", "playCount"];
    const o = { "lines": ["artist", "custom:k1"], "lineOptions": { "title": { "sort": "albumArtist" }, "custom:k1": { "sort": "year" } } };
    assert.deepStrictEqual(L.sortKeys({}, "", builtin, "title"), builtin);
    assert.deepStrictEqual(L.sortKeys({}, "position", builtin, "position"), ["position"].concat(builtin));
    assert.deepStrictEqual(L.sortKeys(o, "", builtin, "playCount"), ["year", "albumArtist", "artist", "playCount"], "a column's Sort by replaces its own key, and a key is listed once");
    assert.deepStrictEqual(L.sortKeys({ "lines": ["custom:k2"] }, "", builtin, "custom:k2"), ["custom:k2"].concat(builtin));
    assert.deepStrictEqual(L.sortKeys({}, "", builtin, "bitrate"), builtin.concat(["bitrate"]), "the current key stays listed");
    assert.deepStrictEqual(L.sortKeys({}, "", builtin, ""), builtin, "a random order has no key to add");
}

// an album page that chose its lines keeps them
{
    const stored = { "version": 2, "lists": { "defaults": {}, "overrides": { "album:l:a": { "lines": ["year"] }, "album:l:b": { "group": "" } } } };
    assert.deepStrictEqual(L.pageOptions(L.effective(stored), "album", "l:a").lines, ["year"]);
    assert.deepStrictEqual(L.pageOptions(L.effective(stored), "album", "l:b").lines, ["artist"], "another change leaves the lines at the default");
}

// the queue offers Play next once (move the entry); a stored queue layout with the old copying one drops it
{
    for (const zone of ["hover", "menu"])
        assert.strictEqual(L.typesFor("queue", zone).indexOf("playNext"), -1, zone);
    const entry = type => ({ "type": type });
    const stored = { "version": 2, "items": { "queue": { "contextSameAsMenu": false, "zones": { "hover": [entry("playNext"), entry("playAfter")], "menu": [entry("playAfter"), entry("playNext"), entry("addToQueue")], "context": [entry("playNext")] } } } };
    const queue = L.effective(stored).items.queue;
    assert.deepStrictEqual(types(queue.zones.hover), ["playAfter"]);
    assert.deepStrictEqual(types(queue.zones.menu), ["playAfter", "addToQueue"]);
    assert.deepStrictEqual(types(queue.zones.context), []);
    const written = L.setItem(stored, "queue", {});
    assert.deepStrictEqual(written.items.queue.zones.menu.map(i => i.type), ["playAfter", "addToQueue"], "the next write leaves it out of the file");
    assert.deepStrictEqual(types(L.effective(stored).items.track.zones.hover), ["playNext", "addToQueue"], "tracks keep theirs");
}

// a recommendation shelf keeps the library and the feed's key
{
    const shelf = (type, options) => ({ "type": type, "options": options });
    const stored = L.setSurface({}, "home", { "zones": { "shelves": [shelf("recommendation", { "source": "yt", "feed": "mixed" })] } });
    const shelves = L.effective(stored).surfaces.home.zones.shelves;
    assert.deepStrictEqual(shelves.map(s => s.type), ["recommendation"]);
    assert.deepStrictEqual([shelves[0].options.source, shelves[0].options.feed], ["yt", "mixed"]);
    assert.ok(L.typesFor("home", "shelves").indexOf("recommendation") >= 0);
}

// a new install's Home runs Search, Continue playing, Favorites, then the shelves in the order below with the online ones between; a stored Home keeps its own shelves
{
    const shelves = L.effective({}).surfaces.home.zones.shelves;
    const name = s => s.type === "serviceShelf" ? s.options.shelf : s.type;
    assert.deepStrictEqual(shelves.map(name), ["search", "continue", "favoriteTracks", "recentlyAdded", "new-from-artists", "mostPlayed", "mixes", "playlists", "discover"]);
    assert.strictEqual(new Set(shelves.map(s => s.id)).size, shelves.length, "ids stay unique");
    const stored = { "version": 2, "surfaces": { "home": { "zones": { "shelves": [{ "id": "continue", "type": "continue" }] } } } };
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
        "service-new": "carousel m -",
        "added": "list s auto",
        "service-mixes": "carousel m -",
        "mostplayed": "ranked m -",
        "service-discover": "lead m -",
        "playlists": "carousel m -",
    });
    const old = { "version": 2, "surfaces": { "home": { "zones": { "shelves": [{ "id": "added", "type": "recentlyAdded", "options": { "layout": "carousel", "size": "s" } }, { "id": "mostplayed", "type": "mostPlayed", "options": { "layout": "list", "size": "s" } }] } } } };
    assert.deepStrictEqual(L.effective(old).surfaces.home.zones.shelves.map(look), ["carousel s -", "list s -"]);
    const edited = L.setSurface({}, "home", { "zones": { "shelves": L.effective({}).surfaces.home.zones.shelves.slice().reverse() } });
    assert.deepStrictEqual(Object.fromEntries(L.effective(edited).surfaces.home.zones.shelves.filter(s => s.type !== "search").map(s => [s.id, look(s)])), byId);
}

// lead tile is offered for every shelf with a layout, ranked only where the source has a ranking; a value this version doesn't know leaves the shelf with the default look
{
    assert.deepStrictEqual(L.shelfLayouts("mostPlayed"), ["carousel", "grid", "list", "lead", "ranked"]);
    assert.deepStrictEqual(L.shelfLayouts("recentlyAdded"), ["carousel", "grid", "list", "lead"]);
    assert.deepStrictEqual(L.shelfLayouts("serviceShelf"), ["carousel", "grid", "list", "lead"]);
    const read = (type, options) => L.effective({ "version": 2, "surfaces": { "home": { "zones": { "shelves": [{ "id": "s", "type": type, "options": options }] } } } }).surfaces.home.zones.shelves[0].options;
    assert.strictEqual(read("mostPlayed", { "layout": "ranked" }).layout, "ranked");
    assert.strictEqual(read("recentlyAdded", { "layout": "ranked" }).layout, "carousel");
    assert.strictEqual(read("playlists", { "layout": "lead", "size": "s" }).layout, "lead");
    assert.strictEqual(read("serviceShelf", { "shelf": "discover", "layout": "lead" }).layout, "lead");
    assert.strictEqual(read("playlists", { "layout": "wide", "size": "l" }).size, "l");
    assert.strictEqual(read("playlists", { "layout": "wide" }).layout, "carousel");
    assert.strictEqual(read("recentlyAdded", { "layout": "list", "columns": "auto" }).columns, "auto");
}

// a shelf added from Add shelf starts with the default Home's look for its type
{
    assert.deepStrictEqual(L.defaultShelfLook("recentlyAdded"), { "layout": "list", "size": "s", "columns": "auto" });
    assert.deepStrictEqual(L.defaultShelfLook("mostPlayed"), { "layout": "ranked", "size": "m" });
    assert.deepStrictEqual(L.defaultShelfLook("serviceShelf", "discover"), { "layout": "lead", "size": "m" });
    assert.deepStrictEqual(L.defaultShelfLook("favoriteTracks"), { "layout": "list", "size": "m" });
    assert.strictEqual(L.defaultShelfLook("favoriteAlbums"), null);
    assert.strictEqual(L.defaultShelfLook("serviceShelf", "bogus"), null);
}

// a service shelf added later (Discover after it was switched off) gets the look the default Home gives it
{
    const shelves = L.effective({}).surfaces.home.zones.shelves;
    const added = L.withServiceShelves(L.withServiceShelf(shelves, "discover", false), ["discover"]);
    assert.strictEqual(added.find(s => s.options.shelf === "discover").options.layout, "lead");
    assert.strictEqual(L.withServiceShelves([], ["mixes"])[0].options.layout, "carousel");
}

// Library's tabs can be reordered and hidden, and one always shows; a page's cover layout takes its two values only
{
    const tabs = sections => types(L.pageOptions(L.effective({ "lists": { "overrides": { "collection": { "sections": sections } } } }), "collection", "").sections);
    assert.deepStrictEqual(types(L.pageOptions(L.effective({}), "collection", "").sections), ["tracks", "albums", "artists", "playlists"]);
    assert.deepStrictEqual(tabs([{ "type": "playlists" }, { "type": "albums", "hidden": true }]), ["playlists", "tracks", "artists"]);
    assert.deepStrictEqual(tabs(["tracks", "albums", "artists", "playlists"].map(t => ({ "type": t, "hidden": true }))), ["tracks"]);
    const set = L.setPageOptions(L.setKindDefault({}, "playlist", { "detailLayout": "sideBySide" }), "playlist", "l:1", { "detailLayout": "stacked" });
    const read = (kind, id) => L.pageOptions(L.effective(set), kind, id).detailLayout;
    assert.deepStrictEqual([read("playlist", "l:1"), read("playlist", "l:2"), read("album", "l:1")], ["stacked", "sideBySide", "stacked"]);
    assert.strictEqual(L.pageOptions(L.effective({ "lists": { "defaults": { "album": { "detailLayout": "diagonal" } } } }), "album", "a").detailLayout, "stacked");
}

// the Statistics shelf takes no source, layout or size
{
    assert.deepStrictEqual([L.optionSchema("home", "statistics", "shelves"), L.shelfLayouts("statistics")], [{}, []]);
    const home = L.setSurface({}, "home", { "zones": { "shelves": L.withShelf([], "statistics", true) } });
    assert.deepStrictEqual(L.effective(home).surfaces.home.zones.shelves.map(s => [s.type, s.options]), [["statistics", {}]]);
}

// a saved entry for a page that has none any more is dropped when read and gone after the next write, whatever that write changes
{
    const entry = (kind, target) => ({ "key": kind + ":" + target, "kind": kind, "target": target, "label": "", "hidden": false });
    const stored = { "version": 2, "navigation": [entry("page", "home")].concat(["libraries", "history", "stats", "genres"].map(p => entry("page", p)), entry("playlist", "local:7")) };
    const keys = list => list.map(e => e.key);
    assert.deepStrictEqual(keys(L.effective(stored).navigation), ["page:home", "playlist:local:7"]);
    assert.deepStrictEqual(keys(L.setSurface(stored, "home", { "zones": { "shelves": [] } }).navigation), ["page:home", "playlist:local:7"]);
    assert.deepStrictEqual(keys(L.parseImport(JSON.stringify(stored)).layout.navigation), ["page:home", "playlist:local:7"]);
    assert.deepStrictEqual(keys(L.effective({ "version": 2, "navigation": [entry("library", "libraries")] }).navigation), ["library:libraries"], "a library whose id is libraries stays");
}

// a stored search section list gets the online catalog section at its end, shown
{
    const stored = { "version": 2, "lists": { "defaults": { "search": { "sections": [{ "type": "albums" }, { "type": "tracks", "hidden": true }] } } } };
    const sections = L.pageOptions(L.effective(stored), "search", "").sections;
    assert.deepStrictEqual(sections.map(s => [s.type, s.hidden]), [["albums", false], ["tracks", true], ["artists", false], ["playlists", false], ["catalog", false]]);
    assert.deepStrictEqual(types(L.pageOptions(L.effective({}), "search", "").sections), ["tracks", "albums", "artists", "playlists", "catalog"]);
}

// a service shelf's options are checked: an unknown shelf falls back to mixes, a control character drops the source
{
    const shelf = options => ({ "id": "s", "type": "serviceShelf", "options": options });
    const read = options => L.effective({ "version": 2, "surfaces": { "home": { "zones": { "shelves": [shelf(options)] } } } }).surfaces.home.zones.shelves[0].options;
    assert.deepStrictEqual(read({ "shelf": "bogus", "source": "yt\u0007" }), { "source": "", "shelf": "mixes", "layout": "carousel", "size": "m" });
    assert.deepStrictEqual(read({ "shelf": "discover", "source": "yt", "layout": "grid", "size": "l" }), { "source": "yt", "shelf": "discover", "layout": "grid", "size": "l" });
    assert.ok(L.typesFor("home", "shelves").indexOf("serviceShelf") >= 0);
}

// a library page's sections: all five, the ones the navigation rail has hidden by default; a page's own order and hidden ones kept
{
    const eff = L.effective({});
    assert.deepStrictEqual(L.pageOptions(eff, "libraryPage", "lib1").sections.map(s => [s.type, s.hidden]), [["albums", false], ["artists", false], ["tracks", false], ["playlists", true], ["favorites", true]]);
    const written = L.setPageOptions({}, "libraryPage", "lib1", { "sections": [{ "type": "artists" }, { "type": "albums", "hidden": true }] });
    const mine = L.pageOptions(L.effective(written), "libraryPage", "lib1").sections;
    assert.deepStrictEqual(mine.map(s => [s.type, s.hidden]), [["artists", false], ["albums", true], ["tracks", false], ["playlists", false], ["favorites", false]]);
    assert.deepStrictEqual(types(L.pageOptions(L.effective(written), "libraryPage", "lib2").sections), types(L.pageOptions(eff, "libraryPage", "lib1").sections), "each library has its own");
    const none = L.setPageOptions({}, "libraryPage", "lib1", { "sections": L.pageOptions(eff, "libraryPage", "lib1").sections.map(x => ({ "type": x.type, "hidden": true })) });
    assert.ok(L.pageOptions(L.effective(none), "libraryPage", "lib1").sections.every(x => x.hidden), "a library page with every section removed stays empty");
}

// Home's service shelves: chosen ones are shown (kept in place, missing ones in their usual place), unchosen ones go
{
    const homeShelves = eff => eff.surfaces.home.zones.shelves;
    const services = list => list.filter(s => s.type === "serviceShelf").map(s => [s.options.shelf, s.hidden]);
    const home = homeShelves(L.effective({}));
    assert.deepStrictEqual(services(L.withServiceShelves(home, ["new-from-artists", "mixes"])), [["new-from-artists", false], ["mixes", false]]);

    const edited = home.filter(s => s.id !== "service-new").map(s => s.id === "service-mixes" ? Object.assign({}, s, { "hidden": true }) : s);
    const out = L.withServiceShelves(edited, ["new-from-artists", "mixes"]);
    assert.deepStrictEqual(services(out), [["new-from-artists", false], ["mixes", false]], "removed one back, hidden one shown in place");
    assert.deepStrictEqual(out.slice(0, 5).map(s => s.type), ["search", "continue", "favoriteTracks", "recentlyAdded", "serviceShelf"], "the removed one is back behind Recently added");
    const bare = L.withServiceShelves(home.filter(s => s.type === "search"), ["new-from-artists", "mixes", "discover"]);
    assert.deepStrictEqual(bare.map(s => s.options.shelf ?? s.type), ["search", "new-from-artists", "mixes", "discover"], "behind the nearest shelf that is there");
    assert.strictEqual(out.length, edited.length, "the discover shelf left, the removed one came back");
    assert.deepStrictEqual(L.withServiceShelves(home, ["new-from-artists", "mixes", "discover"]), home, "unchanged when all chosen and shown");
}

// a shelf type without a source: on adds or unhides one instance, off removes them all
{
    const shelves = () => L.effective({}).surfaces.home.zones.shelves;
    const count = (list, type) => list.filter(s => s.type === type).length;
    const on = L.withShelf(shelves(), "speedDial", true);
    assert.strictEqual(count(on, "speedDial"), 1);
    assert.strictEqual(on.length, shelves().length + 1);
    assert.strictEqual(on[on.length - 1].hidden, false);
    const again = L.withShelf(on, "speedDial", true);
    assert.deepStrictEqual(again, on, "on twice adds nothing");

    const cleaned = L.effective({ "version": 2, "surfaces": { "home": { "zones": { "shelves": on } } } }).surfaces.home.zones.shelves;
    const added = cleaned.find(s => s.type === "speedDial");
    assert.ok(added.id && added.options.layout, "the cleaner gives the added shelf an id and options");

    const off = L.withShelf(shelves(), "playlists", false);
    assert.strictEqual(count(off, "playlists"), 0);
    assert.strictEqual(off.length, shelves().length - 1);
    assert.deepStrictEqual(L.withShelf(off, "playlists", false), off, "off twice changes nothing");

    const hidden = shelves().map(s => s.type === "playlists" ? Object.assign({}, s, { "hidden": true }) : s);
    const shown = L.withShelf(hidden, "playlists", true);
    assert.strictEqual(shown.length, hidden.length, "a hidden instance is unhidden, not duplicated");
    assert.strictEqual(shown.find(s => s.type === "playlists").hidden, false);
    assert.strictEqual(shown.findIndex(s => s.type === "playlists"), hidden.findIndex(s => s.type === "playlists"));

    const withSource = shelves().concat([{ "id": "r2", "type": "playlists", "hidden": false, "placement": "auto", "options": { "source": "lib1" } }]);
    assert.strictEqual(count(L.withShelf(withSource, "playlists", false), "playlists"), 1, "an instance with a source stays");
}

// the already-shown guard: a hidden instance in front of a shown one leaves the list as it is
{
    const base = L.effective({}).surfaces.home.zones.shelves.filter(s => s.type !== "playlists");
    const mk = (id, hidden) => ({ "id": id, "type": "playlists", "hidden": hidden, "placement": "auto", "options": {} });
    const list = base.concat([mk("r1", true), mk("r2", false)]);
    assert.deepStrictEqual(L.withShelf(list, "playlists", true), list);
}

// switching one service shelf keeps the other shown ones; an unknown shelf id is dropped by the function, but a cleaned list has none
{
    const shown = list => list.filter(s => s.type === "serviceShelf" && !s.hidden).map(s => s.options.shelf);
    const home = L.effective({}).surfaces.home.zones.shelves;
    const cases = [
        [home, "mixes", false, ["new-from-artists", "discover"]],
        [home, "mixes", true, ["new-from-artists", "mixes", "discover"]],
        [L.withServiceShelf(home, "mixes", false), "mixes", true, ["new-from-artists", "mixes", "discover"]],
        [L.withServiceShelves(home, ["discover"]), "new-from-artists", true, ["new-from-artists", "discover"]],
        [L.withServiceShelves(home, []), "discover", true, ["discover"]],
    ];
    for (const [list, id, on, expected] of cases)
        assert.deepStrictEqual(shown(L.withServiceShelf(list, id, on)), expected, `${id} ${on}`);

    const bogus = home.map(s => s.id === "service-mixes" ? Object.assign({}, s, { "options": Object.assign({}, s.options, { "shelf": "bogus" }) }) : s);
    assert.deepStrictEqual(shown(L.withServiceShelf(bogus, "discover", true)), ["new-from-artists", "discover"], "an uncleaned unknown shelf is dropped");
    const cleaned = L.effective({ "version": 2, "surfaces": { "home": { "zones": { "shelves": bogus } } } }).surfaces.home.zones.shelves;
    assert.ok(shown(L.withServiceShelf(cleaned, "discover", true)).indexOf("mixes") >= 0, "the cleaner maps it to mixes, which is kept");
}

// the setup's Home: its shelves shown in its order, the ones Home has reused, the rest following unchanged
{
    const home = () => L.effective({}).surfaces.home.zones.shelves;
    const key = s => s.type === "serviceShelf" ? s.options.shelf : s.type;
    const list = L.setupHomeShelves(home());
    assert.deepStrictEqual(list.map(key), ["search", "continue", "playlists", "new-from-artists", "favoriteTracks", "recentlyAdded", "mixes", "mostPlayed", "discover", "statistics"]);
    assert.ok(list.every(s => !s.hidden));
    assert.deepStrictEqual(list.find(s => s.type === "recentlyAdded").options, home().find(s => s.type === "recentlyAdded").options, "a shelf keeps its look");

    const sourced = { "id": "pl", "type": "playlist", "hidden": false, "placement": "auto", "options": { "source": "p1" } };
    const hiddenMost = home().filter(s => s.type !== "playlists").map(s => s.type === "mostPlayed" ? Object.assign({}, s, { "hidden": true }) : s).concat([sourced]);
    const again = L.setupHomeShelves(hiddenMost);
    assert.strictEqual(again.find(s => s.type === "mostPlayed").hidden, false, "a hidden shelf is shown");
    assert.ok(again.some(s => s.type === "playlists" && !s.options.source), "a missing shelf is made");
    assert.strictEqual(again[again.length - 1], sourced, "a shelf it doesn't list follows");
    assert.strictEqual(again.length, 11);
    const cleaned = L.effective({ "version": 2, "surfaces": { "home": { "zones": { "shelves": list } } } }).surfaces.home.zones.shelves;
    assert.deepStrictEqual(cleaned.map(key), list.map(key), "the cleaner keeps the order and the statistics shelf");
}

// Existing setups get the new looks and lose the side player, once
{
    const barOf = types => ({
        "zones": {
            "right": types.map(type => ({
                    "type": type
                }))
        }
    });
    const ownSide = { "panesFollowBar": false, "zones": { "top": [{ "type": "sleep" }], "bottom": [{ "type": "dock" }] } };
    const before = patch => Object.assign({ "version": 2, "future": [1] }, patch);
    const marked = patch => Object.assign({ "version": 2, "looksFormat": 1, "future": [1] }, patch);
    // name, stored layout, then the look, the bar's right zone and the surfaces the result keeps
    const cases = [
        ["unmarked, no look, unchanged bar: Floating, the side layout dropped", before({ "surfaces": { "side": ownSide } }), "floating", null, undefined],
        ["unmarked, no look, changed bar: Card, the bar kept", before({ "surfaces": { "side": ownSide, "bar": barOf(["volume"]) } }), "card", ["volume"], ["bar"]],
        ["unmarked, no look, bar style changed: Card", before({ "nowPlaying": { "barStyle": "m3e" } }), "card", null, undefined],
        ["unmarked, no look, full view style only: the bar follows it, Card", before({ "nowPlaying": { "style": "m3e" } }), "card", null, undefined],
        ["unmarked, no look, bar saved as the default: Floating", before({ "surfaces": { "bar": L.effective({}).surfaces.bar } }), "floating", null, ["bar"]],
        ["unmarked, a changed full view alone doesn't make Card", before({ "surfaces": { "fullM3e": barOf(["volume"]) } }), "floating", null, undefined],
        ["marked: loses only the side layout, its bar unchanged", marked({ "nowPlaying": { "playerLook": "floating" }, "surfaces": { "side": ownSide, "bar": barOf(["volume"]) } }), "floating", ["volume"], ["bar"]],
        ["a saved Card stays", before({ "nowPlaying": { "playerLook": "card" } }), "card", null, undefined],
        ["a saved Attached becomes Card", marked({ "nowPlaying": { "playerLook": "attached" }, "surfaces": { "side": ownSide } }), "card", null, undefined],
        ["a saved Floating stays over a changed bar", before({ "nowPlaying": { "playerLook": "floating" }, "surfaces": { "bar": barOf(["volume"]) } }), "floating", ["volume"], ["bar"]]
    ];
    for (const [name, stored, look, right, kept] of cases) {
        const out = L.migrateLooks(JSON.parse(JSON.stringify(stored)));
        const eff = L.effective(out);
        const bar = right ?? zoneTypes(L.effective({}), "bar", "right");
        assert.deepStrictEqual([eff.nowPlaying.playerLook, zoneTypes(eff, "bar", "right"), out.surfaces === undefined ? undefined : Object.keys(out.surfaces), out.looksFormat, out.future], [look, bar, kept, 3, [1]], name);
    }

    // a layout at this format comes back as it is, and later edits to the bar don't turn Floating into Card
    const done = L.migrateLooks(before({}));
    assert.strictEqual(done.version, 2, "the layout version is not touched");
    assert.strictEqual(L.migrateLooks(done), done, "a migrated layout is left alone");
    const edited = L.setSurface(done, "bar", { "zones": barOf(["volume"]).zones });
    assert.strictEqual(L.migrateLooks(edited), edited);
    assert.strictEqual(L.effective(edited).nowPlaying.playerLook, "floating");
    assert.strictEqual(L.migrateLooks({}).nowPlaying.playerLook, "floating", "a new setup gets Floating");
    assert.strictEqual(L.migrateLooks(undefined), undefined, "no layout object is left alone");
    // navigation's own migration adds Home, which isn't a change to the bar
    assert.strictEqual(L.migrateLooks(before({ "surfaces": { "home": { "zones": { "shelves": [] } } }, "navigationFormat": 2 })).nowPlaying.playerLook, "floating");

    // the retired keys leave, unknown ones stay
    const styled = L.migrateLooks(before({ "nowPlaying": { "style": "bento", "barStyle": "m3e", "sideStyle": "m3e", "paneLook": "card", "future": 1 } }));
    assert.deepStrictEqual(styled.nowPlaying, { "playerLook": "card", "future": 1 });
    const markedStyle = marked({ "nowPlaying": { "playerLook": "floating", "style": "m3e" } });
    assert.deepStrictEqual(L.migrateLooks(markedStyle).nowPlaying, { "playerLook": "floating" }, "a marked layout keeps its look");

    const reset = L.resetAll(L.migrateLooks({ "nowPlaying": { "playerLook": "attached" } }));
    assert.strictEqual(reset.looksFormat, 3, "a reset layout isn't migrated again");
    assert.strictEqual(L.effective(reset).nowPlaying.playerLook, "floating");
}

// An unmarked side that followed the bar hands its seek row to the player when the player's was never changed
{
    const side = { "panesFollowBar": true, "zones": { "seek": [{ "type": "seekbar" }, { "type": "duration", "hidden": true }] } };
    const eff = L.effective(L.migrateLooks({ "version": 2, "surfaces": { "side": side } }));
    assert.deepStrictEqual(eff.surfaces.bar.zones.seek.map(i => [i.type, i.hidden]), [["seekbar", false], ["duration", true]], "the seek row goes to the player");
    const changed = L.migrateLooks({ "version": 2, "surfaces": { "bar": { "zones": { "seek": [{ "type": "elapsed" }] } }, "side": side } });
    assert.deepStrictEqual(L.effective(changed).surfaces.bar.zones.seek.map(i => i.type), ["elapsed"], "a player seek row that was changed stays");
    const own = L.migrateLooks({ "version": 2, "surfaces": { "side": Object.assign({}, side, { "panesFollowBar": false }) } });
    assert.strictEqual(own.surfaces, undefined, "an own side layout leaves nothing");
}

// Importing an old layout migrates its looks first, and the result carries the mark
{
    const old = {
        "version": 2,
        "surfaces": {
            "bar": { "zones": { "right": [{ "type": "volume" }] } },
            "side": { "panesFollowBar": false, "zones": { "top": [{ "type": "sleep" }], "bottom": [] } }
        }
    };
    const imported = L.parseImport(JSON.stringify(old), raw => L.migrateLooks(raw)).layout;
    assert.deepStrictEqual([imported.nowPlaying.playerLook, imported.looksFormat, imported.surfaces.side], ["card", 3, undefined], "a changed bar keeps Card");
    assert.strictEqual(L.migrateLooks(imported), imported, "so it isn't migrated again at the next start");
    assert.strictEqual(L.parseImport(JSON.stringify({ "version": 2 })).layout.looksFormat, undefined, "without the hook nothing is marked");
}

// One full view: Bento and Material, their editors and the background choice become Ambient mode and Controls
{
    const edits = zone => ({ "zones": { [zone]: [{ "type": "volume" }] } });
    const two = patch => Object.assign({ "version": 2, "looksFormat": 2, "future": [1] }, patch);
    // name, stored layout, then the stored nowPlaying, the surfaces kept and the effective ambient
    const cases = [
        ["a blurred Material view with edited full views: Ambient on, only the bar kept", two({ "nowPlaying": { "style": "m3e", "background": "blur", "playerLook": "card" }, "surfaces": { "fullBento": edits("bottom"), "fullM3e": edits("end"), "bar": edits("right") } }), { "playerLook": "card", "ambient": true }, ["bar"], true],
        ["a plain background writes nothing", two({ "nowPlaying": { "style": "bento", "background": "plain", "playerLook": "floating" } }), { "playerLook": "floating" }, undefined, false],
        ["no Now playing at all: the defaults", two({}), undefined, undefined, false]
    ];
    for (const [name, stored, np, kept, ambient] of cases) {
        const out = L.migrateLooks(JSON.parse(JSON.stringify(stored)));
        const eff = L.effective(out);
        assert.deepStrictEqual([out.nowPlaying, out.surfaces === undefined ? undefined : Object.keys(out.surfaces), out.looksFormat, out.version, out.future], [np, kept, 3, 2, [1]], name);
        assert.deepStrictEqual(eff.nowPlaying, { "playerLook": np?.playerLook ?? "floating", "layout": "side", "ambient": ambient, "controls": "card", "seekbar": "slider", "seekHandle": "bar", "seekWavy": true }, name);
    }
    assert.deepStrictEqual(zoneTypes(L.effective(L.migrateLooks(two({ "surfaces": { "bar": edits("right") } }))), "bar", "right"), ["volume"], "the bar layout stays");

    // an unmarked layout runs every step: Card from a changed bar, the side player and the full views gone, blur to Ambient
    const old = L.migrateLooks({ "version": 2, "nowPlaying": { "style": "bento", "background": "blur" }, "surfaces": { "bar": edits("right"), "side": edits("top"), "fullBento": edits("bottom") } });
    assert.deepStrictEqual([old.nowPlaying, Object.keys(old.surfaces), old.looksFormat], [{ "playerLook": "card", "ambient": true }, ["bar"], 3]);

    // a layout at this format comes back as the same object; no layout stays none
    const done = two({ "looksFormat": 3, "nowPlaying": { "style": "m3e" } });
    assert.strictEqual(L.migrateLooks(done), done);
    assert.strictEqual(L.migrateLooks(undefined), undefined);

    // an old export imports through the migration: blur becomes Ambient there too, and it isn't migrated again
    const exported = { "version": 2, "looksFormat": 2, "nowPlaying": { "style": "m3e", "background": "blur" }, "surfaces": { "fullM3e": edits("end") } };
    const imported = L.parseImport(JSON.stringify(exported), raw => L.migrateLooks(raw)).layout;
    assert.deepStrictEqual([imported.nowPlaying, imported.surfaces, imported.looksFormat], [{ "playerLook": "floating", "layout": "side", "ambient": true, "controls": "card", "seekbar": "slider", "seekHandle": "bar", "seekWavy": true }, undefined, 3]);
    assert.strictEqual(L.migrateLooks(imported), imported);

    // a hand-edited layout marked 3 still reads as the new model
    const handEdited = L.effective({ "version": 2, "looksFormat": 3, "nowPlaying": { "style": "m3e", "background": "blur", "playerLook": "card" }, "surfaces": { "fullBento": edits("bottom"), "fullM3e": edits("end") } });
    assert.deepStrictEqual(handEdited.nowPlaying, { "playerLook": "card", "layout": "side", "ambient": false, "controls": "card", "seekbar": "slider", "seekHandle": "bar", "seekWavy": true });
    assert.deepStrictEqual(Object.keys(handEdited.surfaces), ["bar", "home"]);
}

// The full view's options take only their own values; the retired style and background are never written
{
    const cases = [
        [{ "ambient": true }, { "ambient": true }],
        [{ "ambient": false }, { "ambient": false }],
        [{ "ambient": "yes" }, {}],
        [{ "ambient": 1 }, {}],
        [{ "controls": "card" }, { "controls": "card" }],
        [{ "controls": "integrated" }, { "controls": "integrated" }],
        [{ "controls": "dock" }, {}],
        [{ "layout": "bar" }, { "layout": "bar" }],
        [{ "layout": "side" }, { "layout": "side" }],
        [{ "layout": "top" }, {}],
        [{ "sidePanes": "buttons" }, {}],
        [{ "seekbar": "bar" }, { "seekbar": "bar" }],
        [{ "seekbar": "slider", "seekHandle": "dot", "seekWavy": false }, { "seekbar": "slider", "seekHandle": "dot", "seekWavy": false }],
        [{ "seekHandle": "bar", "seekWavy": true }, { "seekHandle": "bar", "seekWavy": true }],
        [{ "seekbar": "waveform", "seekHandle": "round", "seekWavy": 0 }, {}],
        [{ "style": "m3e", "background": "blur" }, {}]
    ];
    for (const [patch, want] of cases)
        assert.deepStrictEqual(L.setNowPlaying({}, patch).nowPlaying, want, JSON.stringify(patch));
    assert.deepStrictEqual(L.effective(L.setNowPlaying({}, { "layout": "bar", "controls": "integrated", "ambient": true })).nowPlaying, { "playerLook": "floating", "layout": "bar", "ambient": true, "controls": "integrated", "seekbar": "slider", "seekHandle": "bar", "seekWavy": true });
}

// The seekbar's style: the slider's options outlive Bar, an import keeps them, and other settings are left alone
{
    const seek = np => [np.seekbar, np.seekHandle, np.seekWavy];
    const dot = L.setNowPlaying({ "nowPlaying": { "playerLook": "card", "future": 1 } }, { "seekHandle": "dot", "seekWavy": false });
    const bar = L.setNowPlaying(dot, { "seekbar": "bar" });
    assert.deepStrictEqual(bar.nowPlaying, { "playerLook": "card", "future": 1, "seekHandle": "dot", "seekWavy": false, "seekbar": "bar" });
    assert.deepStrictEqual(seek(L.effective(bar).nowPlaying), ["bar", "dot", false]);
    assert.deepStrictEqual(seek(L.parseImport(JSON.stringify(bar), raw => raw).layout.nowPlaying), ["bar", "dot", false]);
}

// What the floating player draws, whichever zone an element sits in
{
    const bar = zones => L.effective({ "surfaces": { "bar": { "zones": Object.assign({ "left": [], "seek": [], "controls": [], "right": [] }, zones) } } }).surfaces.bar;
    const t = list => list.map(i => i.type);
    const moved = L.floatingParts(bar({
        "left": [{ "type": "cover" }, { "type": "next" }, { "type": "queue" }],
        "seek": [{ "type": "volume" }, { "type": "elapsed" }, { "type": "shuffle" }],
        "right": [{ "type": "title" }, { "type": "artists" }, { "type": "device" }, { "type": "repeat" }, { "type": "previous", "hidden": true }],
        "across": [{ "type": "seekbar" }]
    }));
    assert.strictEqual(moved.cover.type, "cover");
    assert.strictEqual(moved.title.type, "title", "a title in the right zone is the title");
    assert.deepStrictEqual([moved.artists, moved.album, moved.seekbar], [true, false, true], "the seekbar fills from Across the top");
    assert.deepStrictEqual(Object.keys(moved).sort(), ["album", "artists", "buttons", "cover", "seekbar", "title"]);
    assert.deepStrictEqual(t(moved.buttons), ["shuffle", "playPause", "next"], "shuffle, previous and next as the surface shows them, play always, in their fixed order; nothing else");
    const full = L.floatingParts(L.effective({}).surfaces.bar);
    assert.deepStrictEqual(t(full.buttons), ["shuffle", "previous", "playPause", "next"]);
    const none = L.floatingParts(bar({ "seek": [{ "type": "seekbar", "hidden": true }], "left": [{ "type": "title", "hidden": true }] }));
    assert.deepStrictEqual([none.title, none.cover, none.seekbar], [null, null, false]);
    assert.strictEqual(L.floatingParts(bar({ "seekBelow": [{ "type": "seekbar" }] })).seekbar, true);
}

// The view the side panel toggle opens
{
    const cases = [
        [["lyrics", "queue"], "lyrics", "lyrics"], [["lyrics", "queue"], "queue", "queue"], [["lyrics", "queue"], "", "queue"],
        [["lyrics", "queue"], "cover", "queue"], [["lyrics"], "queue", "lyrics"], [["queue"], "lyrics", "queue"], [[], "queue", ""]
    ];
    for (const [views, remembered, want] of cases)
        assert.strictEqual(L.sidePanelView(views, remembered), want, views + " with " + JSON.stringify(remembered));
}

// What the floating player does with an element
{
    const cases = [
        ["spacer", "right", "none"], ["divider", "left", "none"],
        ["volume", "seekAbove", "none"], ["seekbar", "across", "fills"], ["seekbar", "seekBelow", "fills"], ["lyricLine", "across", "none"], ["libraryBadge", "left", "none"], ["castTarget", "left", "none"], ["artists", "left", "shown"], ["volume", "seekBelow", "none"],
        ["seekbar", "seek", "fills"], ["elapsed", "seek", "none"], ["duration", "right", "none"], ["volume", "right", "none"], ["cover", "left", "shown"], ["queue", "right", "none"], ["lyrics", "controls", "none"], ["queue", "seekBelow", "none"],
        ["shuffle", "controls", "shown"], ["repeat", "controls", "none"], ["playPause", "right", "shown"], ["favorite", "right", "none"], ["device", "right", "none"]
    ];
    for (const [type, zone, want] of cases)
        assert.strictEqual(L.floatingUse(zone, type), want, type + " in " + zone);
}

// The full view's open panes: what the state file remembers, and what a toggle leaves open
{
    const remembered = [
        ["", true, []],
        ["queue", true, ["queue"]],
        ["queue lyrics", true, ["queue", "lyrics"]],
        ["queue lyrics", false, ["queue"]],
        ["queue queue art", true, ["queue"]],
        [undefined, true, []]
    ];
    for (const [text, lyricsOn, want] of remembered)
        assert.deepStrictEqual(L.viewPanes(text, lyricsOn), want, JSON.stringify([text, lyricsOn]));
    const toggles = [
        ["opens beside the other", ["queue"], "lyrics", false, ["queue", "lyrics"]],
        ["closes only its own", ["queue", "lyrics"], "queue", false, ["lyrics"]],
        ["the last one leaves none", ["queue"], "queue", false, []],
        ["with room for one it takes the other's place", ["queue"], "lyrics", true, ["lyrics"]],
        ["a hidden one comes to the front", ["queue", "lyrics"], "queue", true, ["queue"]],
        ["closing the shown one doesn't reveal the hidden one", ["queue", "lyrics"], "lyrics", true, []]
    ];
    for (const [name, open, pane, single, want] of toggles)
        assert.deepStrictEqual(L.toggleViewPane(open, pane, single), want, name);
}
