// node quickshell/tests/layouts.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const source = fs.readFileSync(path.join(__dirname, "../Common/Layouts.js"), "utf8").replace(".pragma library", "");
const L = new Function(source + "; return { typesFor, migrate, needsMigration, effective, problems, setSurface, setItem, setPageOptions, setKindDefault, resetKind, pageOptions, savedViewOptions, kindDefault, changedPages, parseImport, cleanSurface, resetAll, resetKindDefault, accepts, keepUnchanged, setNowPlaying, migrateLooks, floatingUse, floatingParts, sidePanelView, extraTop, columnSort, sortKeys, columnSize, withColumnSizes, sizeName, sizeValue, artColorMode, canAddCustom, sortTemplate, newCustomLine, setOptionsAt, withServiceShelves, withShelf, withServiceShelf, setupShelves, withSetupShelves, shelfLayouts, defaultShelfLook, optionSchema };")();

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
        "style": "m3e",
        "playerLook": "floating",
        "background": "plain"
    });
    for (const zone of ["top", "seek", "controls", "bottom"])
        assert.deepStrictEqual(zoneTypes(eff, "fullBento", zone), edited.nowPlaying.zones[zone], "fullBento " + zone);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "controls"), edited.nowPlayingBar.zones.controls);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "seek"), edited.nowPlayingBar.zones.seek);
    assert.strictEqual(eff.surfaces.fullBento.zones.cover[0].options.size, "m", "artQueue keeps the normal cover");
    assert.deepStrictEqual(zoneTypes(eff, "fullBento", "title"), ["title", "artists"], "Show album off hides the album");
    // the heart stays at the end of the row, the rest become hover actions
    assert.deepStrictEqual(types(eff.items.track.zones.trailing), ["favorite", "library", "cloud", "duration", "more"]);
    assert.deepStrictEqual(types(eff.items.track.zones.hover), ["playNext", "addToPlaylist"]);
    // an edited bar keeps its library badge, and the dock button it always added
    assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "album", "libraryBadge", "castTarget"]);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "right"), ["queue", "lyrics", "volume", "expand", "dock"]);
    // M3E: modes go to the far end, the top zone becomes the button group
    assert.deepStrictEqual(zoneTypes(eff, "fullM3e", "buttons"), ["volume", "lyrics", "device"]);
    assert.deepStrictEqual(zoneTypes(eff, "fullM3e", "controls"), ["previous", "playPause", "next"]);
    assert.deepStrictEqual(zoneTypes(eff, "fullM3e", "end"), ["favorite", "queue", "speed", "shuffle", "repeat"]);
    // the side panel is read from the bar
    assert.deepStrictEqual(zoneTypes(eff, "side", "top"), ["volume", "device"].filter(t => zoneTypes(eff, "bar", "right").indexOf(t) >= 0));
    assert.deepStrictEqual(eff.sidePanes, ["cover", "queue", "lyrics"]);

    const lined = L.effective({
        "surfaces": {
            "bar": {
                "zones": {
                    "seekAbove": [{
                            "type": "lyricLine"
                        }]
                }
            }
        }
    });
    assert.deepStrictEqual(zoneTypes(lined, "side", "seekAbove"), ["lyricLine"], "a seek line stays one in the side panel");
    assert.ok(zoneTypes(lined, "side", "title").indexOf("lyricLine") < 0);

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
                "style": "bento",
                "playerLook": "floating",
                "background": "plain"
            });
            assert.deepStrictEqual(eff.sidePanes, ["cover", "lyrics", "queue"]);
        }],
    ["unedited bar with the album shown: defaults plus the album", {
            "nowPlaying": {
                "showAlbumInBar": true
            }
        }, eff => assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "album", "castTarget"])],
    ["big art: large cover in both styles", {
            "nowPlaying": {
                "layout": "bigArt"
            }
        }, eff => {
            assert.strictEqual(eff.surfaces.fullBento.zones.cover[0].options.size, "l");
            assert.strictEqual(eff.surfaces.fullM3e.zones.cover[0].options.size, "l");
        }],
    ["minimal: cover hidden in both styles", {
            "nowPlaying": {
                "layout": "minimal"
            }
        }, eff => {
            assert.strictEqual(eff.surfaces.fullBento.zones.cover[0].hidden, true);
            assert.strictEqual(eff.surfaces.fullM3e.zones.cover[0].hidden, true);
        }],
    ["old zones with unknown and repeated ids are cleaned the old way", {
            "nowPlayingBar": {
                "zones": {
                    "left": ["art", "bogus", "art"],
                    "right": "volume"
                }
            }
        }, eff => {
            assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover"]);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "right"), ["dock"]);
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
                    "style": "bento"
                }
            }
        }, eff => assert.strictEqual(eff.nowPlaying.style, "bento")],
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
            assert.deepStrictEqual(right.map(i => i.type), ["favorite", "lyrics", "queue", "sleep", "device", "volume", "dock"]);
            assert.deepStrictEqual(right.filter(i => i.hidden).map(i => i.type), ["sleep"]);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists", "castTarget"], "the badge takes the new default");
            assert.deepStrictEqual(zoneTypes(eff, "bar", "seek"), ["elapsed", "seekbar", "duration"]);
            assert.deepStrictEqual(zoneTypes(eff, "bar", "controls"), ["shuffle", "previous", "playPause", "next", "repeat"]);
            assert.deepStrictEqual(eff.sidePanes, ["cover", "lyrics", "queue"]);
            assert.deepStrictEqual(eff.nowPlaying, {
                "style": "m3e",
                "playerLook": "floating",
                "background": "plain"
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
    ["no play/pause", "fullBento", {
            "surfaces": {
                "fullBento": {
                    "zones": {
                        "controls": [{
                                "type": "next"
                            }]
                    }
                }
            }
        }, ["noPlayPause"]],
    ["hidden play/pause counts as none", "fullM3e", {
            "surfaces": {
                "fullM3e": {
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

// Side panes derived from the bar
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
    ["bar order", bar(["queue", "lyrics"]), ["cover", "queue", "lyrics"]],
    ["a pane the bar doesn't show goes last", bar(["queue"]), ["cover", "queue", "lyrics"]],
    ["neither in the bar keeps the default order", bar(["volume"]), ["cover", "lyrics", "queue"]],
    ["a hidden button counts as not shown", bar([{
                "type": "lyrics",
                "hidden": true
            }, "queue"]), ["cover", "queue", "lyrics"]]
];
for (const [name, layout, expected] of paneCases)
    assert.deepStrictEqual(L.effective(layout).sidePanes, expected, name);

// The side panel's shared zones come from the bar; the seek row stays its own
const edBar = {
    "surfaces": {
        "bar": {
            "zones": {
                "left": [{
                        "type": "cover"
                    }, {
                        "type": "title"
                    }, {
                        "type": "album",
                        "hidden": true
                    }],
                "controls": [{
                        "type": "previous"
                    }, {
                        "type": "playPause"
                    }],
                "seek": [{
                        "type": "seekbar"
                    }],
                "right": [{
                        "type": "favorite",
                        "placement": "overflow"
                    }, {
                        "type": "lyrics"
                    }, {
                        "type": "spacer"
                    }, {
                        "type": "dock"
                    }, {
                        "type": "device"
                    }, {
                        "type": "volume"
                    }]
            }
        }
    }
};
const followCases = [
    ["title without the cover, hidden kept", "title", ["title", "album"], z => z.map(i => i.hidden)[1] === true],
    ["transport in bar order", "controls", ["previous", "playPause"], null],
    ["buttons without tabs, spacers and window buttons, placement kept, device at the far end", "top", ["favorite", "volume", "spacer", "device"], z => z[0].placement === "overflow" && z[2].options.size === "fill"],
    ["window buttons at the bottom", "bottom", ["dock"], null],
    ["the seek row is the player's", "seek", ["seekbar"], null]
];
for (const [name, zone, expected, extra] of followCases) {
    const z = L.effective(edBar).surfaces.side.zones[zone];
    assert.deepStrictEqual(z.map(i => i.type), expected, name);
    if (extra)
        assert.ok(extra(z), name);
}
{
    // the side panel has no layout of its own: a stored one is ignored and can't be written
    const stored = JSON.parse(JSON.stringify(edBar));
    stored.surfaces.side = {
        "panesFollowBar": false,
        "zones": {
            "top": [{
                    "type": "sleep"
                }]
        }
    };
    assert.deepStrictEqual(L.effective(stored).surfaces.side.zones.top.map(i => i.type), L.effective(edBar).surfaces.side.zones.top.map(i => i.type));
    assert.strictEqual(L.setSurface(edBar, "side", {
        "zones": {
            "top": []
        }
    }).surfaces.side, undefined);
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
    ["lyric line in a full view's row", "fullM3e", "end", [], "lyricLine", true],
    ["lyric line in a title column", "fullBento", "title", [], "lyricLine", true],
    ["a button in a title column", "side", "title", [], "volume", true],
    ["transport in a title column", "fullM3e", "title", [], "playPause", true],
    ["a small cover in a full view's row", "fullBento", "bottom", [], "cover", true],
    ["a cover in the bar's right zone", "bar", "right", [], "cover", true],
    ["times outside the seek line", "bar", "right", [], "elapsed", true],
    ["the dock button in a full view", "fullM3e", "end", [], "dock", true],
    ["the seekbar on a line of its own", "side", "seekBelow", [], "seekbar", true],
    ["the seekbar in a title column", "fullBento", "title", [], "seekbar", true],
    ["no seekbar in a row it shares", "bar", "right", [], "seekbar", false],
    ["no seekbar beside the transport", "fullM3e", "controls", [], "seekbar", false],
    ["expand has nothing to open in a full view", "fullBento", "seekAbove", [], "expand", false],
    ["expand in the bar", "bar", "seekBelow", [], "expand", true],
    ["only the art in the art's place", "fullM3e", "cover", [], "lyricLine", false]
];
for (const [name, id, zone, list, type, expected] of acceptCases)
    assert.strictEqual(L.accepts(id, zone, list, type), expected, name);

// The bar's lyric line is off until it is added
for (const zone of ["left", "controls", "right"])
    assert.ok(!zoneTypes(L.effective({}), "bar", zone).includes("lyricLine"), "not in the default bar: " + zone);

// Every now-playing surface has a zone above and below the seekbar, taking every element but the ones it can't show
const nowPlayingIds = ["bar", "side", "fullBento", "fullM3e"];
for (const id of nowPlayingIds) {
    for (const zone of ["seekAbove", "seekBelow"]) {
        for (const type of ["lyricLine", "title", "text", "cover", "elapsed", "seekbar", "playPause", "volume", "details", "spacer", "divider", "dock"])
            assert.ok(L.accepts(id, zone, [], type), type + " in " + id + " " + zone);
    }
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
    for (const id of nowPlayingIds) {
        assert.deepStrictEqual(eff.surfaces[id].zones.seekAbove, [], id + " above");
        assert.deepStrictEqual(eff.surfaces[id].zones.seekBelow, [], id + " below");
    }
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
    const stored = JSON.parse(JSON.stringify(withZone("fullBento", "seekBelow", [{
                        "type": "lyricLine"
                    }, {
                        "type": "volume"
                    }])));
    const eff = L.effective(stored);
    assert.deepStrictEqual(zoneTypes(eff, "fullBento", "seekBelow"), ["lyricLine", "volume"]);
    assert.deepStrictEqual(zoneTypes(eff, "fullBento", "bottom"), zoneTypes(L.effective({}), "fullBento", "bottom"));
}

// The width option of a lyric line only means something in the bar's left and right zones, and the art's options in the art's place
{
    const options = (id, zone, type) => L.effective(withZone(id, zone, [{
                    "type": type
                }])).surfaces[id].zones[zone][0].options;
    assert.strictEqual(options("bar", "right", "lyricLine").width, "m");
    assert.strictEqual(options("bar", "seekAbove", "lyricLine").width, undefined);
    assert.strictEqual(options("fullBento", "seekBelow", "lyricLine").width, undefined);
    assert.strictEqual(options("fullM3e", "title", "lyricLine").smooth, false);
    assert.strictEqual(options("fullBento", "cover", "cover").size, "m");
    assert.strictEqual(options("fullBento", "bottom", "cover").size, undefined);
}

// The title's alignment stays unset until it is chosen, and later edits of the surface keep it
{
    assert.strictEqual(L.effective({}).surfaces.side.centerTitle, undefined);
    const centered = L.setSurface({}, "fullM3e", {
        "zones": {},
        "centerTitle": true
    });
    const moved = L.setSurface(centered, "fullM3e", {
        "zones": L.effective(centered).surfaces.fullM3e.zones
    });
    assert.strictEqual(L.effective(moved).surfaces.fullM3e.centerTitle, true);
}

// The bar's lines stay lines in the side panel
{
    const stored = withZone("bar", "seekAbove", [{
                "type": "lyricLine"
            }, {
                "type": "sleep"
            }, {
                "type": "spacer"
            }]);
    const side = L.effective(stored).surfaces.side;
    assert.ok(!types(side.zones.title).includes("lyricLine"));
    assert.ok(!types(side.zones.top).includes("sleep"));
    assert.deepStrictEqual(types(side.zones.seekAbove), ["lyricLine", "sleep", "spacer"]);
}

// What the side panel takes from the bar keeps the old reading order: transport row before the seek line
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
    const top = types(eff.surfaces.side.zones.top);
    assert.ok(top.indexOf("speed") < top.indexOf("sleep"), "transport row first");
    assert.deepStrictEqual(eff.sidePanes, ["cover", "queue", "lyrics"]);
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
    assert.strictEqual(L.changedPages(eff, "playlist"), 1);
    layout = L.resetKind(layout, "playlist");
    assert.strictEqual(L.changedPages(L.effective(layout), "playlist"), 0);
    assert.strictEqual(L.pageOptions(L.effective(layout), "playlist", "p1").layout, "list");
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

// The default bar has shuffle and repeat around the transport, and the side dock following it the same row
{
    const eff = L.effective({});
    assert.deepStrictEqual(zoneTypes(eff, "bar", "controls"), ["shuffle", "previous", "playPause", "next", "repeat"]);
    assert.deepStrictEqual(zoneTypes(eff, "side", "controls"), ["shuffle", "previous", "playPause", "next", "repeat"]);
}

// One style for the player, the side panel and the full view
{
    const eff = L.effective(L.setNowPlaying({}, {
        "style": "m3e",
        "barStyle": "bento"
    })).nowPlaying;
    assert.deepStrictEqual(eff, {
        "style": "m3e",
        "playerLook": "floating",
        "background": "plain"
    }, "Floating is the default look and a retired style key reads as nothing");
}

// Player look: only known values are stored
{
    assert.strictEqual(L.effective(L.setNowPlaying({}, {
        "playerLook": "x"
    })).nowPlaying.playerLook, "floating");
    assert.strictEqual(L.effective(L.setNowPlaying({}, {
        "playerLook": "attached"
    })).nowPlaying.playerLook, "attached");
}

// Player look and the full view's options: only known values are stored
{
    const np = patch => L.effective(L.setNowPlaying({}, patch)).nowPlaying;
    assert.strictEqual(np({
        "playerLook": "floating"
    }).playerLook, "floating");
    assert.strictEqual(L.effective({
        "nowPlaying": {
            "playerLook": "pill"
        }
    }).nowPlaying.playerLook, "floating");
    const bad = {
        "background": "fog"
    };
    assert.strictEqual(L.effective({
        "nowPlaying": bad
    }).nowPlaying.background, "plain");
    assert.strictEqual(np(bad).background, "plain");
    assert.strictEqual(np({
        "background": "blur"
    }).background, "blur");
}

// Retired keys of an imported or stored layout are dropped from the effective Now playing and kept raw in the file
{
    const retired = {
        "start": "side",
        "openPane": "queue",
        "paneTabs": false,
        "queueHeader": false,
        "style": "m3e",
        "playerLook": "floating",
        "background": "blur"
    };
    const eff = L.effective({
        "nowPlaying": retired
    }).nowPlaying;
    for (const key of ["start", "openPane", "paneTabs", "queueHeader"])
        assert.ok(!(key in eff), key + " is no longer part of Now playing");
    assert.deepStrictEqual([eff.style, eff.playerLook, eff.background], ["m3e", "floating", "blur"]);
    const patched = L.setNowPlaying({
        "nowPlaying": retired
    }, {
        "start": "bar",
        "openPane": "lyrics",
        "paneTabs": true,
        "background": "plain"
    });
    assert.deepStrictEqual([patched.nowPlaying.start, patched.nowPlaying.openPane, patched.nowPlaying.paneTabs, patched.nowPlaying.background], ["side", "queue", false, "plain"], "a patch never writes the retired keys");
    assert.strictEqual(L.migrate({
        "nowPlaying": {
            "start": "side"
        }
    }).nowPlaying.start, "side", "an old start stays raw for the dock fallback");
}

// The bar's Across the top line: empty by default, keeps a seekbar, and the side panel following the bar takes its buttons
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
    const top = zoneTypes(withAcross, "side", "top");
    assert.ok(top.indexOf("favorite") >= 0 && top.indexOf("seekbar") < 0);
}

// The Play/pause label option is a boolean that defaults to off, on every surface
{
    for (const [id, zone] of [["bar", "controls"], ["fullM3e", "controls"], ["side", "controls"], ["fullBento", "controls"]]) {
        const label = value => L.cleanSurface(id, {
                "zones": {
                    [zone]: [{
                            "type": "playPause",
                            "options": {
                                "label": value
                            }
                        }]
                }
            }).zones[zone][0].options.label;
        assert.deepStrictEqual([label(true), label("yes"), label(undefined)], [true, false, false], id);
    }
}

// Art shape and rotation: a stored value outside the schema falls back to the surface's own default
{
    const cover = (id, options) => L.cleanSurface(id, {
            "zones": {
                "cover": [{
                        "type": "cover",
                        "options": options
                    }]
            }
        }).zones.cover[0].options;
    const cases = [
        ["unknown shape on Bento", "fullBento", {
                "shape": "blob"
            }, "shape", "cookie"],
        ["Material defaults to rounded", "fullM3e", {}, "shape", "rounded"],
        ["the side panel defaults to rounded", "side", {}, "shape", "rounded"],
        ["a known shape stays on the side panel", "side", {
                "shape": "cookie"
            }, "shape", "cookie"],
        ["a known shape stays", "fullM3e", {
                "shape": "circle"
            }, "shape", "circle"],
        ["rotation off stays off", "fullBento", {
                "rotate": false
            }, "rotate", false],
        ["rotation as text is dropped", "fullBento", {
                "rotate": "no"
            }, "rotate", true]
    ];
    for (const [name, id, options, key, want] of cases)
        assert.strictEqual(cover(id, options)[key], want, name);
}

// Title style: Bento and the side panel offer it, defaulting to the expressive face
{
    const title = (id, options) => L.cleanSurface(id, {
            "zones": {
                "title": [{
                        "type": "title",
                        "options": options
                    }]
            }
        }).zones.title[0].options.face;
    assert.strictEqual(title("fullBento", {}), "expressive");
    assert.strictEqual(title("side", {
        "face": "display"
    }), "display");
    assert.strictEqual(title("side", {
        "face": "comic"
    }), "expressive");
    assert.strictEqual(title("fullM3e", {}), undefined);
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
    assert.deepStrictEqual(shelves.map(name), ["search", "continue", "favoriteTracks", "new-from-artists", "recentlyAdded", "mixes", "recentlyPlayed", "mostPlayed", "discover", "playlists", "randomAlbums"]);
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
        "played": "list s auto",
        "mostplayed": "ranked m -",
        "service-discover": "lead m -",
        "playlists": "carousel m -",
        "random": "grid m -"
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
    assert.deepStrictEqual(L.defaultShelfLook("randomAlbums"), { "layout": "grid", "size": "m" });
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

// a library page's sections: all six by default, a page's own order and hidden ones kept
{
    const eff = L.effective({});
    assert.deepStrictEqual(types(L.pageOptions(eff, "libraryPage", "lib1").sections), ["discover", "albums", "artists", "tracks", "playlists", "favorites"]);
    const written = L.setPageOptions({}, "libraryPage", "lib1", { "sections": [{ "type": "artists" }, { "type": "albums", "hidden": true }] });
    const mine = L.pageOptions(L.effective(written), "libraryPage", "lib1").sections;
    assert.deepStrictEqual(mine.map(s => [s.type, s.hidden]), [["artists", false], ["albums", true], ["discover", false], ["tracks", false], ["playlists", false], ["favorites", false]]);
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
    assert.deepStrictEqual(out.slice(0, 4).map(s => s.type), ["search", "continue", "favoriteTracks", "serviceShelf"], "the removed one is back behind Favorites");
    const bare = L.withServiceShelves(home.filter(s => s.type === "randomAlbums" || s.type === "search"), ["new-from-artists", "mixes", "discover"]);
    assert.deepStrictEqual(bare.map(s => s.options.shelf ?? s.type), ["search", "new-from-artists", "mixes", "discover", "randomAlbums"], "behind the nearest shelf that is there");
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

    const off = L.withShelf(shelves(), "randomAlbums", false);
    assert.strictEqual(count(off, "randomAlbums"), 0);
    assert.strictEqual(off.length, shelves().length - 1);
    assert.deepStrictEqual(L.withShelf(off, "randomAlbums", false), off, "off twice changes nothing");

    const hidden = shelves().map(s => s.type === "randomAlbums" ? Object.assign({}, s, { "hidden": true }) : s);
    const shown = L.withShelf(hidden, "randomAlbums", true);
    assert.strictEqual(shown.length, hidden.length, "a hidden instance is unhidden, not duplicated");
    assert.strictEqual(shown.find(s => s.type === "randomAlbums").hidden, false);
    assert.strictEqual(shown.findIndex(s => s.type === "randomAlbums"), hidden.findIndex(s => s.type === "randomAlbums"));

    const withSource = shelves().concat([{ "id": "r2", "type": "randomAlbums", "hidden": false, "placement": "auto", "options": { "source": "lib1" } }]);
    assert.strictEqual(count(L.withShelf(withSource, "randomAlbums", false), "randomAlbums"), 1, "an instance with a source stays");
}

// the already-shown guard: a hidden instance in front of a shown one leaves the list as it is
{
    const base = L.effective({}).surfaces.home.zones.shelves.filter(s => s.type !== "randomAlbums");
    const mk = (id, hidden) => ({ "id": id, "type": "randomAlbums", "hidden": hidden, "placement": "auto", "options": {} });
    const list = base.concat([mk("r1", true), mk("r2", false)]);
    assert.deepStrictEqual(L.withShelf(list, "randomAlbums", true), list);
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

// the setup's Home list: Home's order with hidden shelves in place, missing ones hidden at the end; writing it back
// keeps that order and leaves shelves with a source where they are
{
    const types = ["search", "randomAlbums", "speedDial", "genreChips"];
    const home = () => L.effective({}).surfaces.home.zones.shelves;
    const key = s => s.type === "serviceShelf" ? s.options.shelf : s.type;
    const list = L.setupShelves(home(), types);
    assert.deepStrictEqual(list.slice(0, home().length).map(s => s.id), home().map(s => s.id), "Home's order first");
    assert.deepStrictEqual(list.slice(home().length).map(key), ["speedDial", "genreChips"], "missing shelves last");
    assert.ok(list.slice(home().length).every(s => s.hidden), "and hidden");

    const hiddenRandom = home().map(s => s.type === "randomAlbums" ? Object.assign({}, s, { "hidden": true }) : s);
    assert.strictEqual(L.setupShelves(hiddenRandom, types).findIndex(s => s.type === "randomAlbums"), home().findIndex(s => s.type === "randomAlbums"), "a hidden shelf keeps its place");

    const sourced = { "id": "pl", "type": "playlist", "hidden": false, "placement": "auto", "options": { "source": "p1" } };
    const withSourced = home();
    withSourced.splice(2, 0, sourced);
    const moved = L.setupShelves(withSourced, types);
    moved.unshift(moved.pop());
    const written = L.withSetupShelves(withSourced, moved);
    assert.strictEqual(written.indexOf(sourced), 2, "a shelf with a source keeps its slot");
    assert.strictEqual(written.length, withSourced.length + 2, "the missing shelves are stored");
    assert.deepStrictEqual(written.filter(s => s !== sourced).map(key), moved.map(key), "the rest follows the list");
}

// Existing setups get the new looks, once
{
    const barOf = (types, extra) => ({
        "zones": {
            "right": types.map(type => ({
                    "type": type
                }))
        }
    });
    const look = (layout, place) => L.migrateLooks(layout, place).nowPlaying.playerLook;
    const old = patch => Object.assign({
        "version": 2
    }, patch);
    const cases = [
        ["nobody picked, nothing changed: Floating", old({}), "bar", "floating"],
        ["a saved Card stays", old({ "nowPlaying": { "playerLook": "card" } }), "bar", "card"],
        ["a saved Attached stays at the side", old({ "nowPlaying": { "playerLook": "attached" } }), "side", "attached"],
        ["a saved Floating stays, the place is remembered", old({ "nowPlaying": { "playerLook": "floating" } }), "side", "floating"],
        ["never picked, player at the side: Card", old({}), "side", "card"],
        ["never picked, bar elements changed: Card", old({ "surfaces": { "bar": barOf(["volume"]) } }), "bar", "card"],
        ["never picked, bar saved as the default: Floating", old({ "surfaces": { "bar": L.effective({}).surfaces.bar } }), "bar", "floating"],
        ["never picked, bar style changed: Card", old({ "nowPlaying": { "barStyle": "m3e" } }), "bar", "card"],
        ["never picked, full view style only: the bar follows it, Card", old({ "nowPlaying": { "style": "m3e" } }), "bar", "card"],
        ["a changed full view layout alone doesn't keep Card", old({ "surfaces": { "fullM3e": barOf(["volume"]) } }), "bar", "floating"]
    ];
    for (const [name, layout, place, want] of cases)
        assert.strictEqual(look(layout, place), want, name);

    const done = L.migrateLooks(old({}), "bar");
    assert.strictEqual(done.version, 2, "the layout version is not touched");
    assert.strictEqual(done.looksFormat, 1);
    assert.strictEqual(L.migrateLooks(done, "side"), done, "a migrated layout is left alone, whatever the place");
    assert.strictEqual(L.migrateLooks({}, "side").nowPlaying.playerLook, "card", "no layout at all, player at the side: Card");
    assert.strictEqual(L.migrateLooks({}, "bar").nowPlaying.playerLook, "floating", "a new setup gets Floating");
    assert.strictEqual(L.migrateLooks(undefined, "bar"), undefined, "no layout object is left alone");
    // navigation's own migration adds Home, which isn't a change to the bar
    assert.strictEqual(look(old({ "surfaces": { "home": { "zones": { "shelves": [] } } }, "navigationFormat": 2 }), "bar"), "floating");

    // later edits to the bar don't turn a migrated Floating into Card
    const edited = L.setSurface(done, "bar", { "zones": barOf(["volume"]).zones });
    assert.strictEqual(L.effective(L.migrateLooks(edited, "bar")).nowPlaying.playerLook, "floating");

    // one style, the full view's; the retired keys leave, unknown ones stay
    const styled = L.migrateLooks(old({ "nowPlaying": { "style": "bento", "barStyle": "m3e", "sideStyle": "m3e", "paneLook": "card", "future": 1 } }), "bar");
    assert.deepStrictEqual(styled.nowPlaying, { "style": "bento", "playerLook": "card", "future": 1 });
    assert.strictEqual(styled.future, undefined);
    assert.deepStrictEqual(L.migrateLooks(old({ "future": [1] }), "bar").future, [1], "keys it doesn't understand are kept");

    // the side panel's own layout: the place in use wins
    const ownSide = {
        "panesFollowBar": false,
        "zones": {
            "panes": [{ "type": "queue" }, { "type": "cover" }, { "type": "lyrics" }],
            "title": [{ "type": "title" }, { "type": "artists" }],
            "controls": [{ "type": "playPause" }],
            "top": [{ "type": "sleep" }, { "type": "spacer" }, { "type": "volume" }],
            "bottom": [{ "type": "dock" }]
        }
    };
    const atSide = L.migrateLooks(old({ "surfaces": { "side": ownSide } }), "side");
    assert.strictEqual(atSide.surfaces.side, undefined, "the side layout is gone");
    const eff = L.effective(atSide);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "left"), ["cover", "title", "artists"]);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "controls"), ["playPause"]);
    assert.deepStrictEqual(zoneTypes(eff, "bar", "right"), ["queue", "lyrics", "sleep", "volume", "dock"]);
    assert.deepStrictEqual(eff.sidePanes, ["cover", "queue", "lyrics"], "the panes keep their order");
    assert.strictEqual(eff.nowPlaying.playerLook, "card");

    const atBottom = L.migrateLooks(old({ "surfaces": { "side": ownSide, "bar": barOf(["volume"]) } }), "bar");
    assert.deepStrictEqual(zoneTypes(L.effective(atBottom), "bar", "right"), ["volume"], "the bar's elements stay");
    assert.strictEqual(atBottom.surfaces.side, undefined);
    assert.strictEqual(L.migrateLooks(old({ "surfaces": { "side": { "zones": {} } } }), "bar").surfaces, undefined, "a side layout that followed the bar leaves nothing");
}

{
    const reset = L.resetAll(L.migrateLooks({ "nowPlaying": { "playerLook": "attached" } }, "bar"));
    assert.strictEqual(reset.looksFormat, 1, "a reset layout isn't migrated again");
    assert.strictEqual(L.effective(reset).nowPlaying.playerLook, "floating");
}

// The side panel shows the seek elements the player shows
{
    const hidden = L.effective({ "surfaces": { "bar": { "zones": { "seek": [{ "type": "elapsed", "hidden": true }, { "type": "seekbar", "hidden": true }, { "type": "duration", "hidden": true }] } } } });
    assert.deepStrictEqual(zoneTypes(hidden, "side", "seek"), [], "a player without a seek row gives the side none");
    const across = L.effective({ "surfaces": { "bar": { "zones": { "seek": [], "across": [{ "type": "seekbar" }, { "type": "elapsed" }] } } } });
    assert.deepStrictEqual(zoneTypes(across, "side", "seek"), ["seekbar", "elapsed"], "seek elements placed elsewhere come along");
}

// What the floating player draws, whichever zone an element sits in
{
    const bar = zones => L.effective({ "surfaces": { "bar": { "zones": Object.assign({ "left": [], "seek": [], "controls": [], "right": [] }, zones) } } }).surfaces.bar;
    const t = list => list.map(i => i.type);
    const moved = L.floatingParts(bar({
        "left": [{ "type": "cover" }, { "type": "playPause" }, { "type": "queue" }],
        "seek": [{ "type": "volume" }, { "type": "elapsed" }],
        "right": [{ "type": "title" }, { "type": "artists" }, { "type": "dock" }, { "type": "device" }, { "type": "spacer" }],
        "across": [{ "type": "seekbar" }]
    }));
    assert.strictEqual(moved.cover.type, "cover");
    assert.strictEqual(moved.title.type, "title", "a title in the right zone is the title");
    assert.deepStrictEqual([moved.artists, moved.album, moved.seekbar], [true, false, true], "the seekbar fills from Across the top");
    assert.deepStrictEqual([moved.elapsed, moved.duration], [undefined, undefined], "the times have no place");
    assert.deepStrictEqual(t(moved.buttons), ["volume", "device", "sidePanel", "playPause"], "buttons from every zone, one side panel button after them, the transport last; no dock, no spacer");
    assert.deepStrictEqual(moved.sideViews, ["queue"], "only the views the surface holds");
    const both = L.floatingParts(bar({ "right": [{ "type": "lyrics" }, { "type": "volume" }, { "type": "queue" }] }));
    assert.deepStrictEqual([t(both.buttons), both.sideViews], [["volume", "sidePanel"], ["lyrics", "queue"]], "lyrics and queue are one button");
    const hiddenViews = L.floatingParts(bar({ "right": [{ "type": "lyrics", "hidden": true }, { "type": "queue", "hidden": true }] }));
    assert.deepStrictEqual([t(hiddenViews.buttons), hiddenViews.sideViews], [[], []], "neither view, no button");
    const none = L.floatingParts(bar({ "seek": [{ "type": "seekbar", "hidden": true }], "left": [{ "type": "title", "hidden": true }] }));
    assert.deepStrictEqual([none.title, none.cover, none.seekbar], [null, null, false]);
    assert.strictEqual(L.floatingParts(bar({ "seekBelow": [{ "type": "seekbar" }] })).seekbar, true);
}

// The side's cover shape belongs to the player's cover; an own side layout's shape is carried over once
{
    const ownCover = options => ({ "panesFollowBar": false, "zones": { "cover": [{ "type": "cover", "options": options }] } });
    const shape = (eff, id) => [eff.surfaces[id].zones[id === "bar" ? "left" : "cover"].find(i => i.type === "cover").options.shape, eff.surfaces[id].zones[id === "bar" ? "left" : "cover"].find(i => i.type === "cover").options.rotate];
    assert.deepStrictEqual(shape(L.effective({}), "side"), ["rounded", true]);
    const stored = L.migrateLooks({ "version": 2, "surfaces": { "side": ownCover({ "shape": "circle", "rotate": false }) } }, "bar");
    assert.deepStrictEqual(shape(L.effective(stored), "bar"), ["circle", false], "an unchanged player cover takes the side cover's shape");
    assert.deepStrictEqual(shape(L.effective(stored), "side"), ["circle", false], "and the side shows it");
    const changed = L.migrateLooks({ "version": 2, "surfaces": { "bar": { "zones": { "left": [{ "type": "cover", "options": { "shape": "square" } }] } }, "side": ownCover({ "shape": "circle" }) } }, "bar");
    assert.deepStrictEqual(shape(L.effective(changed), "bar"), ["square", true], "a player cover that was changed keeps its own");
    const plain = L.migrateLooks({ "version": 2, "surfaces": { "side": ownCover({}) } }, "bar");
    assert.strictEqual(plain.surfaces, undefined, "a default cover leaves the bar alone");
    const hiddenCover = L.effective({ "surfaces": { "bar": { "zones": { "left": [{ "type": "cover", "hidden": true }] } } } });
    assert.strictEqual(hiddenCover.surfaces.side.zones.cover[0].hidden, false, "hiding the player's cover keeps the Playing tab's");
}

// A side that followed the bar keeps its own cover shape and seek row too
{
    const follower = {
        "version": 2,
        "surfaces": {
            "side": {
                "panesFollowBar": true,
                "zones": {
                    "cover": [{ "type": "cover", "options": { "shape": "circle", "rotate": false } }],
                    "seek": [{ "type": "seekbar" }, { "type": "duration", "hidden": true }]
                }
            }
        }
    };
    const eff = L.effective(L.migrateLooks(follower, "bar"));
    assert.deepStrictEqual(eff.surfaces.bar.zones.seek.map(i => [i.type, i.hidden]), [["seekbar", false], ["duration", true]], "the seek row goes to the player");
    assert.deepStrictEqual(eff.surfaces.side.zones.seek.filter(i => !i.hidden).map(i => i.type), ["seekbar"]);
    assert.deepStrictEqual([eff.surfaces.side.zones.cover[0].options.shape, eff.surfaces.side.zones.cover[0].options.rotate], ["circle", false], "and the cover shape");
    const edited = L.migrateLooks({ "version": 2, "surfaces": { "bar": { "zones": { "seek": [{ "type": "elapsed" }] } }, "side": follower.surfaces.side } }, "bar");
    assert.deepStrictEqual(L.effective(edited).surfaces.bar.zones.seek.map(i => i.type), ["elapsed"], "a player seek row that was changed stays");
}

// An own side layout with the seekbar Across the top leaves the side one seekbar
{
    const layout = L.migrateLooks({
        "version": 2,
        "surfaces": {
            "bar": { "zones": { "across": [{ "type": "seekbar" }] } },
            "side": { "panesFollowBar": false, "zones": { "seek": [{ "type": "elapsed" }, { "type": "seekbar" }, { "type": "duration" }] } }
        }
    }, "side");
    const eff = L.effective(layout);
    const seekbars = ["across", "seek"].reduce((n, z) => n + eff.surfaces.bar.zones[z].filter(i => i.type === "seekbar").length, 0);
    assert.strictEqual(seekbars, 1, "one seekbar in the player");
    assert.strictEqual(eff.surfaces.side.zones.seek.filter(i => i.type === "seekbar").length, 1, "and one in the side");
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
    const place = where => raw => L.migrateLooks(raw, where);
    const atBottom = L.parseImport(JSON.stringify(old), place("bar"));
    assert.strictEqual(atBottom.layout.nowPlaying.playerLook, "card", "a changed bar keeps Card");
    assert.strictEqual(atBottom.layout.looksFormat, 1);
    assert.strictEqual(L.migrateLooks(atBottom.layout, "side"), atBottom.layout, "so it isn't migrated again at the next start");
    const atSide = L.parseImport(JSON.stringify(old), place("side")).layout;
    assert.deepStrictEqual(atSide.surfaces.bar.zones.right.map(i => i.type), ["sleep"], "an own side layout becomes the player's");
    assert.strictEqual(atSide.surfaces.side, undefined);
    assert.strictEqual(L.parseImport(JSON.stringify({ "version": 2 })).layout.looksFormat, undefined, "without the hook nothing is marked");
}

// The view the side panel button opens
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
        ["dock", "right", "none"], ["spacer", "right", "none"], ["divider", "left", "none"],
        ["volume", "seekAbove", "none"], ["seekbar", "across", "fills"], ["seekbar", "seekBelow", "fills"], ["lyricLine", "across", "none"], ["libraryBadge", "left", "none"], ["castTarget", "left", "none"], ["artists", "left", "shown"], ["volume", "seekBelow", "none"],
        ["seekbar", "seek", "fills"], ["elapsed", "seek", "none"], ["duration", "right", "none"], ["volume", "right", "shown"], ["cover", "left", "shown"], ["queue", "right", "merged"], ["lyrics", "controls", "merged"], ["queue", "seekBelow", "none"]
    ];
    for (const [type, zone, want] of cases)
        assert.strictEqual(L.floatingUse(zone, type), want, type + " in " + zone);
}
