.pragma library

// Rules of the first-run setup: when it shows, which steps can be reached, how the Appearance choice maps
// to the stored style keys, and what the Interface step's miniature shows. Pure; the window reads and writes the settings.

const steps = ["libraries", "online", "pages", "appearance", "dependencies", "playback"];

function wanted(loaded, libraryCount) {
    return loaded === true && libraryCount === 0;
}

// Back is always allowed; going forward needs a library, since the later steps work on one.
function reachable(from, to, libraryCount) {
    const inRange = i => Number.isInteger(i) && i >= 0 && i < steps.length;
    if (!inRange(from) || !inRange(to) || from === to)
        return false;
    return to < from || libraryCount > 0;
}

function modeOf(themeMode) {
    return themeMode === "light" || themeMode === "dark" ? themeMode : "auto";
}

function styleOf(detected, followShell, styleGroups, themeMode) {
    if (!detected)
        return { style: "custom", mode: modeOf(themeMode) };
    if (followShell)
        return { style: "shell", mode: "auto" };
    const groups = styleGroups || {};
    return {
        style: groups.colors === "shell" ? "shell" : "custom",
        mode: groups.mode === "shell" ? "auto" : modeOf(themeMode)
    };
}

// Follow Dux Shell (shell, auto) is today's default and writes only followShell. Every other choice leaves it
// off and takes font and motion from the shell, and transparency too unless the app's own is already chosen.
function stylePatch(detected, style, mode, colorScheme, transparency) {
    if (!detected)
        return { themeMode: mode };
    if (style === "shell" && mode === "auto")
        return { followShell: true };
    const custom = style !== "shell";
    const patch = {
        followShell: false,
        styleGroups: { colors: custom ? "custom" : "shell", mode: "custom", font: "shell", transparency: transparency === "custom" ? "custom" : "shell", motion: "shell" },
        themeMode: mode
    };
    if (custom && colorScheme === "")
        patch.colorScheme = "stock";
    return patch;
}

// The navigation the setup starts with: Home, Library, Favorites, Playlists, then the library entries, all shown. The other
// pages stay in the list, off, and the rest keeps its order and state.
const startPages = ["home", "collection", "favorites", "playlists"];

function startNavigation(list) {
    const isPage = (e, target) => e.kind === "page" && e.target === target;
    const front = startPages.map(target => list.find(e => isPage(e, target)) ?? { key: "page:" + target, kind: "page", target: target, label: "" }).map(e => Object.assign({}, e, { hidden: false }));
    const libraries = list.filter(e => e.kind === "library" && !e.hidden);
    const rest = list.filter(e => !front.some(f => f.key === e.key) && libraries.indexOf(e) < 0).map(e => e.kind === "page" && e.target !== "search" ? Object.assign({}, e, { hidden: true }) : e);
    return front.concat(libraries, rest);
}

// How a Home shelf draws in the miniature: from its own layout and columns, the type only for the special shelves.
// search, card, chips, tiles (a carousel), grid (two rows of tiles), lead, rows, rows2 (two columns) or ranked
// (numbered, in two columns).
function shelfLook(shelf) {
    const options = shelf.options || {};
    switch (shelf.type) {
    case "search":
        return "search";
    case "continue":
        return "card";
    case "genreChips":
        return "chips";
    case "speedDial":
        return "tiles";
    }
    switch (options.layout) {
    case "list":
        return options.columns === "auto" ? "rows2" : "rows";
    case "ranked":
    case "grid":
    case "lead":
        return options.layout;
    }
    return "tiles";
}

// Makes a ListModel hold `items` (objects with a unique `key`) with the fewest edits, so a view's transitions run
// for what changed: rows gone are removed, rows out of place move, new rows are inserted and kept rows are
// rewritten only when a field differs.
function syncList(model, items) {
    const left = {};
    items.forEach(item => left[item.key] = (left[item.key] || 0) + 1);
    // a key may repeat: the first rows with it stay, the extra ones go
    const drop = [];
    for (let i = 0; i < model.count; i++) {
        const key = model.get(i).key;
        if (left[key] > 0)
            left[key]--;
        else
            drop.push(i);
    }
    drop.reverse().forEach(i => model.remove(i));
    items.forEach((item, i) => {
        if (!(i < model.count && model.get(i).key === item.key)) {
            let at = -1;
            for (let j = i + 1; j < model.count && at < 0; j++) {
                if (model.get(j).key === item.key)
                    at = j;
            }
            if (at < 0) {
                model.insert(i, item);
                return;
            }
            model.move(at, i, 1);
        }
        const row = model.get(i);
        if (Object.keys(item).some(f => row[f] !== item[f]))
            model.set(i, item);
    });
}
