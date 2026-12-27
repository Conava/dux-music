.pragma library

// Brings a layout from before Library replaced the four list pages up to date, once: `navigationFormat` marks a
// layout that has been through it. Works on the stored objects without cleaning them, so whatever this version
// doesn't know comes out as it went in. Pure.

const format = 2;

// pages that became shelves on Home
const shelfOfPage = {
    "history": "recentTracks",
    "stats": "statistics",
    "genres": "genreChips"
};
const listPages = ["tracks", "albums", "artists", "playlists"];

function isRecord(v) {
    return v !== null && typeof v === "object" && !Array.isArray(v);
}

function recordOf(v) {
    return isRecord(v) ? v : {};
}

function isUpgraded(layout) {
    return isRecord(layout) && layout.navigationFormat >= format;
}

// the page an entry opens, "" for anything else; an entry without a key was never shown
function pageOf(entry) {
    return isRecord(entry) && entry.kind === "page" && typeof entry.key === "string" && typeof entry.target === "string" ? entry.target : "";
}

function isShelfPage(entry) {
    return Object.prototype.hasOwnProperty.call(shelfOfPage, pageOf(entry));
}

function isShown(entry) {
    return isRecord(entry) && entry.hidden !== true;
}

function shownAgain(entry) {
    return Object.assign({}, entry, {
        "hidden": false
    });
}

function pageEntry(page) {
    return {
        "key": "page:" + page,
        "kind": "page",
        "target": page,
        "label": "",
        "hidden": false
    };
}

function isLibrary(entry) {
    return pageOf(entry) === "collection";
}

function showsLibrary(navigation) {
    return navigation.some(e => isLibrary(e) && isShown(e));
}

// The entries in `leaving` taken out. Library stands for them: where it is when it shows, else in the place of `at`,
// one of them.
function libraryInstead(navigation, leaving, at) {
    const stays = e => leaving.indexOf(e) < 0;
    if (showsLibrary(navigation))
        return navigation.filter(stays);
    const library = shownAgain(navigation.find(isLibrary) ?? pageEntry("collection"));
    return navigation.filter(e => e === at || stays(e) && !isLibrary(e)).map(e => e === at ? library : e);
}

// Library in the place of the last of the four list pages. A hidden, renamed or missing one was a choice: then all
// of them stay and Library isn't turned on.
function withLibrary(navigation) {
    const lists = navigation.filter(e => listPages.indexOf(pageOf(e)) >= 0);
    const untouched = e => isShown(e) && !(typeof e.label === "string" && e.label !== "");
    if (!listPages.every(p => lists.some(e => pageOf(e) === p)) || !lists.every(untouched))
        return navigation;
    return libraryInstead(navigation, lists, lists[lists.length - 1]);
}

// The entries for a window too small for all of them: the pages that are tabs of Library leave together and Library
// takes the place of the first, unless it shows already. tabs: the ones Library can show. Returns `entries` itself when
// that wouldn't make the list shorter. A hidden Library among the entries comes back with its name.
function foldIntoLibrary(entries, tabs) {
    const leaving = entries.filter(e => isShown(e) && listPages.indexOf(pageOf(e)) >= 0 && tabs.indexOf(pageOf(e)) >= 0);
    if (leaving.length < (showsLibrary(entries) ? 1 : 2))
        return entries;
    return libraryInstead(entries, leaving, leaving[0]);
}

// The shelf pages taken out. Home holds their shelves now, so when one of them was shown and Home isn't, Home takes
// the place of the first: the entry the app starts on doesn't change.
function withoutShelfPages(navigation) {
    const isHome = e => pageOf(e) === "home";
    const first = navigation.find(e => isShelfPage(e) && isShown(e));
    if (first === undefined || navigation.some(e => isHome(e) && isShown(e)))
        return navigation.filter(e => !isShelfPage(e));
    const old = navigation.find(isHome);
    const home = shownAgain(old ?? pageEntry("home"));
    return navigation.filter(e => e === first || e !== old && !isShelfPage(e)).map(e => e === first ? home : e);
}

// Search alone was a valid choice once; now the window decides whether it shows, so Home stands in
function withShownPage(navigation) {
    if (navigation.some(e => isShown(e) && pageOf(e) !== "search"))
        return navigation;
    return navigation.map(e => pageOf(e) === "home" ? shownAgain(e) : e);
}

// `shelves` with one of this type shown: a hidden one in its place, a missing one at the end
function withShelf(shelves, type) {
    const isIt = s => isRecord(s) && s.type === type && !recordOf(s.options).source;
    if (shelves.some(s => isIt(s) && isShown(s)))
        return shelves;
    const at = shelves.findIndex(isIt);
    if (at >= 0)
        return shelves.map((s, i) => i === at ? shownAgain(s) : s);
    return shelves.concat([{
            "id": type.toLowerCase(),
            "type": type,
            "hidden": false,
            "options": type === "recentTracks" ? {
                "layout": "list",
                "size": "s",
                "columns": "auto"
            } : {}
        }]);
}

function withHomeShelves(layout, types, homeDefault) {
    const surfaces = recordOf(layout.surfaces);
    const home = recordOf(surfaces.home);
    const zones = recordOf(home.zones);
    const shelves = types.reduce(withShelf, Array.isArray(zones.shelves) ? zones.shelves : homeDefault);
    return Object.assign({}, layout, {
        "surfaces": Object.assign({}, surfaces, {
            "home": Object.assign({}, home, {
                "zones": Object.assign({}, zones, {
                    "shelves": shelves
                })
            })
        })
    });
}

// the app-wide album page choice as the option of every album page
function withAlbumsSideBySide(layout) {
    const lists = recordOf(layout.lists);
    const defaults = recordOf(lists.defaults);
    const album = recordOf(defaults.album);
    if (album.detailLayout !== undefined)
        return layout;
    return Object.assign({}, layout, {
        "lists": Object.assign({}, lists, {
            "defaults": Object.assign({}, defaults, {
                "album": Object.assign({}, album, {
                    "detailLayout": "sideBySide"
                })
            })
        })
    });
}

// The stored layout upgraded, or the same object when it already is. old: the file's top-level object;
// homeDefault: the shelves of a Home nobody changed.
function upgrade(layout, old, homeDefault) {
    if (isUpgraded(layout))
        return layout;
    let out = Object.assign({}, layout, {
        "navigationFormat": format
    });
    // none means the defaults, which have nothing to carry over
    if (Array.isArray(layout.navigation)) {
        const shelves = layout.navigation.filter(e => isShelfPage(e) && isShown(e)).map(e => shelfOfPage[pageOf(e)]);
        out.navigation = withShownPage(withLibrary(withoutShelfPages(layout.navigation)));
        if (shelves.length > 0)
            out = withHomeShelves(out, shelves, homeDefault);
    }
    return recordOf(old).albumLayout === "sideBySide" ? withAlbumsSideBySide(out) : out;
}

// What the file's navigation style means now. null leaves the rail's remembered state or the bar's stored position. An
// older version writes its own styles into an upgraded file too; "rail" and "bar" are this version's as well, so there
// they say nothing about the rest.
function navState(raw) {
    const file = recordOf(raw);
    const upgraded = isUpgraded(file.layout);
    const state = (navStyle, railExpanded, navBarPosition) => ({
                "navStyle": navStyle,
                "railExpanded": railExpanded,
                "navBarPosition": navBarPosition
            });
    switch (file.navStyle) {
    case "railLabels":
        return state("rail", true, null);
    case "rail":
        return state("rail", upgraded ? null : false, null);
    case "bar":
        // the bar was at the top before it had a position
        return state("bar", null, upgraded ? null : "top");
    }
    return state(file.navStyle, null, null);
}

const labelModes = ["auto", "labels", "icons"];

// The labels choice an older file's `navLabels` switch means, null to keep the stored one. Every older file holds the
// switch, off unless somebody turned it on, so only "on" is a choice; a stored choice always wins, since the old key
// stays in the file and must not undo a later pick.
function navLabelMode(raw) {
    const file = recordOf(raw);
    if (labelModes.indexOf(file.navLabelMode) >= 0)
        return null;
    return file.navLabels === true ? "labels" : null;
}
