.pragma library

// Every shortcut that can be changed, in the order the settings list them; a key is "" for none, in Qt's portable
// text ("Ctrl+Shift+F").
//   needs    "player": left to fields; "app": the window shows with nothing over it; "search": pages can be searched;
//            "any": always
//   plain    may be a key without Ctrl, Alt or Super
//   pages    needs the main window's pages, which the mini player has none of
//   repeats  fires again while held
//   also     the keyboard's own key for it, fixed
var actions = [
    { id: "playPause", group: "playback", key: "Space", needs: "player", plain: true },
    { id: "seekBack", group: "playback", key: "Left", needs: "player", plain: true, repeats: true },
    { id: "seekForward", group: "playback", key: "Right", needs: "player", plain: true, repeats: true },
    { id: "previous", group: "playback", key: "Ctrl+Left", needs: "player", plain: true, repeats: true },
    { id: "next", group: "playback", key: "Ctrl+Right", needs: "player", plain: true, repeats: true },
    { id: "volumeUp", group: "playback", key: "", needs: "player", plain: true, repeats: true },
    { id: "volumeDown", group: "playback", key: "", needs: "player", plain: true, repeats: true },
    { id: "shuffle", group: "playback", key: "", needs: "player", plain: true },
    { id: "repeat", group: "playback", key: "", needs: "player", plain: true },
    { id: "favorite", group: "playback", key: "", needs: "player", plain: true },
    { id: "fullView", group: "window", key: "F", needs: "player", plain: true, pages: true },
    { id: "miniPlayer", group: "window", key: "Ctrl+M", needs: "app", plain: true },
    { id: "settings", group: "window", key: "Ctrl+,", needs: "any", plain: true },
    { id: "back", group: "window", key: "Alt+Left", needs: "app", plain: true, pages: true, repeats: true, also: "Back" },
    { id: "forward", group: "window", key: "Alt+Right", needs: "app", plain: true, pages: true, repeats: true, also: "Forward" },
    { id: "searchPage", group: "search", key: "Ctrl+F", needs: "search", pages: true },
    { id: "searchAll", group: "search", key: "Ctrl+Shift+F", needs: "search", pages: true }
];

// Keys no shortcut can take: canonical form to the action it belongs to, "" for one that isn't listed
var fixed = {
    "escape": "",
    "ctrl+space": "playPause",
    "ctrl+a": "",
    "del": ""
};

var modifiers = ["ctrl", "alt", "shift", "meta"];
var namedKeys = ["space", "return", "del", "home", "end", "pgup", "pgdown", "left", "right", "up", "down"];
var aliases = { "delete": "del", "esc": "escape", "enter": "return" };

function byId(id) {
    return actions.find(a => a.id === id);
}

// {mods, key} in lower case, or null for what is no key combination
function parse(sequence) {
    if (typeof sequence !== "string" || sequence.length === 0 || sequence.length > 64 || /[\u0000-\u001f\u007f]/.test(sequence))
        return null;
    let text = sequence.toLowerCase();
    let key = "";
    // "+" is a key of its own, and also what joins the parts
    if (text === "+" || text.endsWith("++")) {
        key = "+";
        text = text.slice(0, -2);
    } else {
        const at = text.lastIndexOf("+");
        key = text.slice(at + 1);
        text = at < 0 ? "" : text.slice(0, at);
    }
    key = aliases[key] ?? key;
    const mods = text === "" ? [] : text.split("+");
    if (mods.some(m => modifiers.indexOf(m) < 0))
        return null;
    // Latin-1 too: umlauts and the eszett are keys of their own
    const known = /^[!-~\u00a1-\u00ff]$/.test(key) || /^f([1-9]|[12]\d|3[0-5])$/.test(key) || namedKeys.indexOf(key) >= 0 || key === "escape";
    return known ? { "mods": modifiers.filter(m => mods.indexOf(m) >= 0), "key": key } : null;
}

// equal for two spellings of one combination, "" for what is none
function canonical(sequence) {
    const p = parse(sequence);
    return p ? p.mods.concat([p.key]).join("+") : "";
}

// a key that types text or moves the cursor where a field has the keyboard
function isPlain(sequence) {
    const p = parse(sequence);
    return p !== null && p.mods.every(m => m === "shift") && !/^f\d+$/.test(p.key);
}

// edits a field's text; a field doesn't claim all of them itself. SettingsView.qml lists the same keys.
function editsText(sequence) {
    const p = parse(sequence);
    return p !== null && p.mods.indexOf("ctrl") >= 0 && p.mods.every(m => m === "ctrl" || m === "shift") && ["del", "u", "k", "left", "right", "home", "end"].indexOf(p.key) >= 0;
}

// sliders take these
function isCursorKey(sequence) {
    const p = parse(sequence);
    return isPlain(sequence) && ["left", "right", "up", "down", "home", "end", "pgup", "pgdown"].indexOf(p.key) >= 0;
}

// the action holding a fixed key ("" for none), or null when the key is free; preferences is the platform's own key
function fixedOwner(action, sequence, preferences) {
    const c = canonical(sequence);
    if (c === canonical(action.key))
        return null;
    if (fixed[c] !== undefined)
        return fixed[c];
    // inline settings search with Ctrl+F, so only a search may share it
    if (c === "ctrl+f" && action.group !== "search")
        return "searchPage";
    return action.id !== "settings" && c === canonical(preferences) ? "settings" : null;
}

function usable(action, sequence, preferences) {
    return parse(sequence) !== null && (action.plain === true || !isPlain(sequence)) && fixedOwner(action, sequence, preferences) === null;
}

// {id: key} from the stored map, which holds only what differs ("" for removed). A damaged value falls back to the
// default, of two equal keys the first keeps it, and a stored key beats another action's default.
function resolve(stored, preferences) {
    const map = stored && typeof stored === "object" && !Array.isArray(stored) ? stored : {};
    const out = {};
    const taken = {};
    const claim = (id, sequence) => {
        const c = canonical(sequence);
        out[id] = c !== "" && taken[c] ? "" : sequence;
        if (c !== "")
            taken[c] = true;
    };
    for (const a of actions) {
        const value = map[a.id];
        if (value === "" || (usable(a, value, preferences) && !taken[canonical(value)]))
            claim(a.id, value);
    }
    for (const a of actions) {
        if (out[a.id] === undefined)
            claim(a.id, a.key);
    }
    return out;
}

// null when id can take sequence ("" removes it), else {why: "invalid" | "modifier" | "used", other: an id or ""}
function problem(stored, id, sequence, preferences) {
    if (sequence === "")
        return null;
    const action = byId(id);
    if (parse(sequence) === null)
        return { "why": "invalid", "other": "" };
    const owner = fixedOwner(action, sequence, preferences);
    if (owner !== null)
        return { "why": "used", "other": owner };
    if (!action.plain && isPlain(sequence))
        return { "why": "modifier", "other": "" };
    const bound = resolve(stored, preferences);
    const other = actions.find(a => a.id !== id && canonical(bound[a.id]) === canonical(sequence));
    return other ? { "why": "used", "other": other.id } : null;
}

// the map to store with id bound to sequence
function change(stored, id, sequence) {
    const out = Object.assign({}, stored);
    if (canonical(sequence) === canonical(byId(id).key))
        delete out[id];
    else
        out[id] = sequence;
    return out;
}

// the map with every listed action back on its default; entries of other versions stay
function clear(stored) {
    const out = Object.assign({}, stored);
    for (const a of actions)
        delete out[a.id];
    return out;
}
