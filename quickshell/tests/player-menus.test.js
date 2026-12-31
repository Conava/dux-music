// node quickshell/tests/player-menus.test.js
const fs = require("fs");
const path = require("path");
const assert = require("assert");

const read = file => fs.readFileSync(path.join(__dirname, "../Common", file), "utf8").replace(".pragma library", "").replace(/^\.import .*$/m, "");
const Layouts = new Function(read("Layouts.js") + "; return { serviceShelf, homeFormat, maxShelves, effective, parseImport, arrangeMenu, menuActions, rowSlots, hoverActions, inst, isObject, copy, dict, cleanZone, cleanSurface, version, looksFormat, maxZone, maxOverrides, playerLooks, kinds, cleanListOptions, builtinOptions, diff };")();
const M = new Function("Layouts", read("LayoutMigrations.js") + "; return { upgradeLayout };")(Layouts);

const zoneTypes = (stored, zone) => Layouts.effective(stored).surfaces.bar.zones[zone].map(i => i.type);
const cardOptions = np => [np.showAlbum, np.showAddToPlaylist, np.showDevice, np.showVolume];

// The player's options decide what its zones hold
{
    const all = ["cover", "title", "artists", "castTarget"];
    const cases = [["defaults",
            {},
            all, ["addToPlaylist", "lyrics", "queue", "device", "volume"]], ["album name on",
            {
                "showAlbum": true
            },
            ["cover", "title", "artists", "album", "castTarget"], ["addToPlaylist", "lyrics", "queue", "device", "volume"]], ["every button off",
            {
                "showAddToPlaylist": false,
                "showDevice": false,
                "showVolume": false
            },
            all, ["lyrics", "queue"]], ["a value that is no switch is the default",
            {
                "showVolume": "no",
                "showAlbum": 1
            },
            all, ["addToPlaylist", "lyrics", "queue", "device", "volume"]]];
    for (const [name, nowPlaying, left, right] of cases) {
        const stored = {
            "nowPlaying": nowPlaying
        };
        assert.deepStrictEqual([zoneTypes(stored, "left"), zoneTypes(stored, "right")], [left, right], name);
    }
    // a stored element layout no longer reaches the player
    assert.deepStrictEqual(zoneTypes({
        "surfaces": {
            "bar": {
                "zones": {
                    "right": [
                        {
                            "type": "speed"
                        }
                    ]
                }
            }
        }
    }, "right"), ["addToPlaylist", "lyrics", "queue", "device", "volume"]);
}

// Rows and menus are fixed: the same groups in the same order, whatever the entries come in
{
    const entry = id => ({
                "id": id
            });
    const shape = list => list.map(e => e.divider ? "|" : e.id).join(" ");
    const cases = [["a track, everything offered", "track", ["removeFromPlaylist", "blockArtist", "suggestLess", "hide", "select", "openFolder", "keepTrack", "copyLink", "showInFolder", "details", "goToArtist", "goToAlbum", "rate", "favorite", "addToPlaylist", "startRadio", "addToQueue", "playNext"], "playNext addToQueue startRadio | addToPlaylist favorite rate | goToAlbum goToArtist details showInFolder | copyLink keepTrack openFolder | select | suggestLess blockArtist hide | removeFromPlaylist"], ["a queue entry", "queue", ["removeFromQueue", "addToPlaylist", "playAfter", "stopAfter", "addToQueue"], "playAfter stopAfter addToQueue | addToPlaylist | removeFromQueue"], ["a group with nothing in it leaves no divider", "track", ["playNext", "removeFromPlaylist"], "playNext | removeFromPlaylist"], ["a playlist with the page's own entry", "playlist", ["delete", "cover", "rename", "play"], "play | rename cover | delete"]];
    for (const [name, type, ids, want] of cases)
        assert.strictEqual(shape(Layouts.arrangeMenu(type, ids.map(entry))), want, name);

    // every action of a type has its place in a group, so none is listed twice or left out
    for (const type of ["track", "album", "artist", "playlist", "genre", "queue"]) {
        const ids = Layouts.menuActions(type);
        assert.strictEqual(new Set(ids).size, ids.length, type);
        assert.ok(Layouts.hoverActions(type).every(id => ids.indexOf(id) >= 0), type + " hover buttons are in the menu");
        assert.strictEqual(Layouts.rowSlots(type).slice(-1)[0], "more", type + " rows end on the menu button");
    }
}

// The element editor and Buttons and menus are gone: a saved layout keeps what maps to a player option
{
    const bar = right => ({
                "version": 2,
                "looksFormat": 3,
                "nowPlaying": {
                    "playerLook": "card"
                },
                "surfaces": {
                    "bar": {
                        "zones": right
                    }
                }
            });
    const el = (type, hidden) => ({
                "id": type.toLowerCase(),
                "type": type,
                "hidden": hidden === true
            });
    const cases = [["album shown, device hidden, volume removed", bar({
                "left": [el("cover"), el("album")],
                "right": [el("addToPlaylist"), el("device", true), el("lyrics")]
            }),
            {
                "playerLook": "card",
                "showAlbum": true,
                "showDevice": false,
                "showVolume": false
            }
        ], ["an element moved to another zone still counts", bar({
                "right": [],
                "controls": [el("volume"), el("addToPlaylist"), el("device")]
            }),
            {
                "playerLook": "card"
            }
        ], ["a zone the file leaves out is its default", bar({
                "right": [el("lyrics")]
            }),
            {
                "playerLook": "card",
                "showAddToPlaylist": false,
                "showDevice": false,
                "showVolume": false
            }
        ]];
    for (const [name, stored, nowPlaying] of cases) {
        const out = M.upgradeLayout(stored);
        assert.deepStrictEqual(out.nowPlaying, nowPlaying, name);
        assert.strictEqual(out.surfaces, undefined, name);
    }

    const rows = {
        "version": 2,
        "looksFormat": 3,
        "homeFormat": 1,
        "items": {
            "track": {
                "zones": {
                    "hover": []
                }
            }
        },
        "surfaces": {
            "home": {
                "zones": {
                    "shelves": []
                }
            }
        },
        "future": 1
    };
    assert.deepStrictEqual(M.upgradeLayout(rows), {
        "version": 2,
        "looksFormat": 3,
        "homeFormat": 1,
        "surfaces": {
            "home": {
                "zones": {
                    "shelves": []
                }
            }
        },
        "future": 1
    }, "saved rows and menus go, the rest stays");

    const current = {
        "version": 2,
        "looksFormat": 3,
        "homeFormat": 1,
        "nowPlaying": {
            "showAlbum": true
        }
    };
    assert.strictEqual(M.upgradeLayout(current), current, "nothing to do leaves the object, so nothing is saved");

    // an imported file of an older version carries its options over too
    const imported = Layouts.parseImport(JSON.stringify(bar({
        "left": [el("album")],
        "right": [el("volume")]
    })), M.upgradeLayout).layout;
    assert.deepStrictEqual(cardOptions(Layouts.effective(imported).nowPlaying), [true, false, false, true]);
    assert.strictEqual(imported.surfaces && imported.surfaces.bar, undefined);
}

console.log("player-menus.test.js: ok");
