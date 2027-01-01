.pragma library
.import "Layouts.js" as Layouts

// What the setup and the step after adding a source offer for an online service, and how the choices land on Home.

// while the other sources hold fewer tracks, the service is taken to be where the music is
const trackLimit = 100;

// the shelves offered without an account, all preselected for someone who mainly uses the service
const accountFree = ["new-releases", "trending", "feed:song-mixes", "feed:today-s-biggest-hits", "feed:throwback"];

// libraries: all of them; kind: the service's
function mainly(libraries, kind) {
    const others = libraries.filter(l => l.enabled && l.kind !== kind);
    // a first scan or sync may still find any number
    if (others.some(l => l.capabilities.indexOf("scan") >= 0 && (l.scanning || !(l.lastScan > 0))))
        return false;
    return others.reduce((sum, l) => sum + l.trackCount, 0) < trackLimit;
}

function row(key, on, included) {
    const feed = key.indexOf("feed:") === 0;
    const app = key === "releases";
    return {
        "key": key,
        "type": feed ? "recommendation" : app ? "suggested" : "serviceShelf",
        "which": feed ? key.slice(5) : app ? "newReleases" : key,
        "want": on,
        "on": on && !included,
        "included": included
    };
}

// The shelf switches, "YouTube Music home" (the "feed" shelf) first. account: signed in; feed: its switch as the user left it, null while untouched; before: that
// shelf on Home before this, "shown", "hidden" or "absent"; picks: the other switches once one was touched, else null;
// off: the keys the user switched off
function rows(cfg) {
    const feedOn = cfg.feedOffered && (cfg.feed ?? (cfg.before !== "absent" ? cfg.before === "shown" : cfg.account && cfg.mainly));
    const keys = cfg.account ? ["mixes", "releases"] : accountFree;
    const others = keys.map(key => row(key, cfg.picks ? cfg.picks[key] === true : cfg.account || cfg.mainly, feedOn));
    return (cfg.feedOffered ? [row("feed", feedOn, false)] : []).concat(others).map(r => Object.assign(r, {
            "off": cfg.off?.[r.key] === true
        }));
}

// picks after a switch changed: the others stay as they are, whatever the counts do from now on
function pick(list, picks, key, on) {
    const next = {};
    for (const r of list)
        if (r.key !== "feed")
            next[r.key] = picks ? picks[r.key] === true : r.want;
    next[key] = on;
    return next;
}

// what a switch the user set changes in the choice; from here the feed switch stays where it stands
function touch(list, choice, key, on) {
    const off = Object.assign({}, choice.off);
    if (on)
        delete off[key];
    else
        off[key] = true;
    return {
        "picks": pick(list, choice.picks, key, on),
        "feed": key === "feed" ? on : list.some(r => r.key === "feed" && r.on),
        "off": off
    };
}

// The source's page in the navigation. It is off while the feed shelf holds it, unless asked for. entryOn: its switch
// as set without that shelf; entryOnFeed: as set while it was on, null if not. pin: false or true to write, null to
// leave it.
function entry(feedOn, entryOn, entryOnFeed) {
    const on = feedOn ? entryOnFeed === true : entryOnFeed ?? entryOn;
    return {
        "on": on,
        "pin": feedOn && entryOnFeed === null ? null : on
    };
}

// without an account Explore answers a shelf only for the library it names
function explored(which) {
    return which === "new-releases" || which === "trending";
}

// whether this is the service shelf `which` of the library; "" follows the account
function holdsService(shelf, which, library, anonymous) {
    return shelf.type === "serviceShelf" && shelf.options.shelf === which && (shelf.options.source === library || !anonymous && (shelf.options.source ?? "") === "");
}

function sameShelf(shelf, r) {
    return shelf.type === r.type && (r.type === "recommendation" ? shelf.options.feed : shelf.options.shelf) === r.which;
}

function holds(shelf, r, library) {
    switch (r.type) {
    case "serviceShelf":
        return holdsService(shelf, r.which, library, explored(r.which));
    case "recommendation":
        return sameShelf(shelf, r) && shelf.options.source === library;
    }
    return sameShelf(shelf, r);
}

function made(r, library) {
    if (r.type === "suggested")
        return Layouts.suggestedShelf(r.which);
    if (r.type === "recommendation")
        return Layouts.inst("recommendation", {
            "id": "offer-" + r.which,
            "options": {
                "source": library,
                "feed": r.which,
                "layout": "carousel",
                "size": "m"
            }
        });
    const shelf = Layouts.serviceShelf("service-" + r.which, r.which);
    if (explored(r.which))
        shelf.options.source = library;
    return shelf;
}

// where a new shelf goes: Mixes for you keeps its default place, the others go under Continue listening in their order
function place(shelves, shelf, added) {
    if (shelf.type === "suggested")
        return shelves.length;
    const key = s => s.type === "serviceShelf" || s.type === "suggested" ? s.type + ":" + s.options.shelf : s.type;
    const usual = Layouts.defaultSurface("home").zones.shelves.map(key);
    const at = usual.indexOf(key(shelf));
    const before = at < 0 ? ["continue", "search", "serviceShelf:feed"] : usual.slice(0, at).reverse();
    const follows = at < 0 ? shelves.map((s, i) => added.indexOf(s) >= 0 || before.indexOf(key(s)) >= 0 ? i : -1) : [before.map(k => shelves.findIndex(s => key(s) === k)).find(i => i >= 0) ?? -1];
    return Math.max(-1, ...follows) + 1;
}

// what the setup preselects for someone who mainly uses the service
function setupKeys(account, feedOffered, mainly) {
    if (!mainly)
        return [];
    return account ? feedOffered ? ["feed"] : [] : accountFree;
}

// Home's shelves with the setup's preselection as ordinary rows, and the ids it added. added: those of an earlier call,
// which go once their key isn't preselected. A shelf already there, hidden too, is left as it is.
function setupShelves(shelves, keys, library, added, libraries) {
    const wanted = keys.map(k => row(k, true, false));
    const kept = shelves.filter(s => added.indexOf(s.id) < 0 || wanted.some(r => holds(s, r, library)));
    const next = apply(kept, wanted.filter(r => !kept.some(s => holds(s, r, library))), library, {
        "libraries": libraries
    });
    return {
        "shelves": next,
        "added": next.filter(s => added.indexOf(s.id) >= 0 || !kept.some(k => k.id === s.id)).map(s => s.id)
    };
}

// whether the setup has the source's page in the navigation; choice: as the user set it by hand, null untouched
function pageShown(feedListed, choice) {
    return choice ?? !feedListed;
}

// whether a list went from before to after in a way that adds, removes or moves a row that is the service's
function touches(before, after, ofService) {
    const ids = list => list.map(x => x.id);
    const own = list => ids(list.filter(ofService)).sort().join(" ");
    if (own(before) !== own(after))
        return true;
    const common = (list, other) => list.filter(x => ids(other).indexOf(x.id) >= 0);
    const places = list => list.map((x, i) => ofService(x) ? x.id + ":" + ids(list.slice(0, i)).sort().join(",") : "").join(" ").trim();
    return places(common(before, after)) !== places(common(after, before));
}

// Home's shelves with the switches applied. A shelf on Home goes only when its switch was turned off; the app's own is
// hidden instead. What the feed shelf holds stays. opts: {libraries: all ids, whose shelves of one no longer there are
// taken over}
function apply(shelves, list, library, opts) {
    const libraries = opts?.libraries;
    let next = shelves.slice();
    const added = [];
    const change = (shelf, patch) => next = next.map(s => s === shelf ? Object.assign({}, s, patch) : s);
    for (const r of list) {
        const have = next.find(s => holds(s, r, library));
        if (r.on && have) {
            if (have.hidden)
                change(have, {
                    "hidden": false
                });
        } else if (r.on) {
            const gone = libraries && r.type !== "suggested" ? next.find(s => sameShelf(s, r) && libraries.indexOf(s.options.source) < 0) : undefined;
            if (gone) {
                change(gone, {
                    "hidden": false,
                    "options": Object.assign({}, gone.options, {
                        "source": library
                    })
                });
                continue;
            }
            const shelf = made(r, library);
            next.splice(place(next, shelf, added), 0, shelf);
            added.push(shelf);
        } else if (have && !have.hidden && r.off && !r.included) {
            if (r.type === "suggested")
                change(have, {
                    "hidden": true
                });
            else
                next = next.filter(s => s !== have);
        }
    }
    return next;
}
