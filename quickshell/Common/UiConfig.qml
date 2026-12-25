pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import "Format.js" as Format
import "LayoutMigrations.js" as Migrations
import "Layouts.js" as Layouts
import "NavLayout.js" as NavLayout
import "Template.js" as Template
import "../Services/Catalog.js" as Catalog

// Effective customization and the choices the editors offer; UiLabels has their words and icons.
// Other shapes (plain JSON in ui-settings.json):
//   lyrics        {textSize: "s"|"m"|"l", wordSync: bool}
UiLabels {
    id: root

    function lineChoices(type) {
        switch (type) {
        case "albums":
            return ["artist", "year", "genre", "trackCount", "duration", "library", "rating", "playCount"];
        case "artists":
            return ["albumCount", "trackCount", "library"];
        case "tracks":
            return ["artist", "album", "year", "genre", "duration", "library", "rating", "playCount", "composer", "format", "bitrate", "added", "custom"];
        case "playlists":
            return ["trackCount", "duration", "libraries"];
        case "genres":
            return ["albumCount", "trackCount"];
        }
        return [];
    }

    function kindOf(type) {
        return {
            "albums": "album",
            "artists": "artist",
            "tracks": "track",
            "playlists": "playlist",
            "genres": "genre"
        }[type] ?? type;
    }

    function stars(rating) {
        return "\u2605".repeat(rating) + "\u2606".repeat(5 - rating);
    }

    readonly property string defaultTemplate: Layouts.defaultTemplate()
    readonly property var templateFieldNames: ["title", "artist", "artists", "album", "albumartist", "composer", "genre", "year", "tracknumber", "discnumber", "duration", "rating", "playcount", "library", "format", "bitrate", "added", "playingfrom"]

    // A template over a track; nowPlaying adds what only the playing track has.
    function templateText(template, track, nowPlaying) {
        if (!track)
            return "";
        // 0 means unknown for these; the play count keeps its 0
        const count = n => n > 0 ? String(n) : "";
        return Template.format(template, {
            "title": track.title ?? "",
            "artist": track.artist ?? "",
            "artists": (track.artists ?? []).map(a => a.name).join(", "),
            "album": track.album ?? "",
            "albumartist": track.albumArtist ?? "",
            "composer": track.composer ?? "",
            "genre": track.genre ?? "",
            "year": count(track.year),
            "tracknumber": count(track.number),
            "discnumber": count(track.discTag),
            "duration": track.duration > 0 ? Format.duration(track.duration) : "",
            "rating": track.rating > 0 ? stars(track.rating) : "",
            "playcount": String(track.playCount ?? 0),
            "library": PlayerService.libraryName(track.library),
            "format": track.format ?? "",
            "bitrate": count(track.bitrate),
            "added": template.indexOf("added") >= 0 ? infoText(track, ["added"]) : "",
            "playingfrom": nowPlaying && !PlayerService.ended ? contextLabel(PlayerService.playContext) : ""
        });
    }

    // The secondary text of a browse item, from the info lines a view shows; lineOptions holds the custom lines' templates.
    function infoText(item, lines, lineOptions) {
        // a view's delegate can outlive its model's row by a moment
        if (!item)
            return "";
        const parts = [];
        // an artist from an online catalog, or one only followed there, has no counts to show
        const countless = item.live === true || item.albumCount === 0 && item.trackCount === 0;
        for (const line of lines) {
            if (Layouts.isCustomLine(line)) {
                const text = templateText(lineOptions?.[line]?.template ?? "", item, false);
                if (text !== "")
                    parts.push(text);
                continue;
            }
            switch (line) {
            case "artist":
            case "album":
            case "genre":
            case "composer":
            case "format":
                if (item[line])
                    parts.push(item[line]);
                break;
            case "bitrate":
                if (item.bitrate > 0)
                    parts.push(I18n.tr("%1 kbps", "bitrate").arg(item.bitrate));
                break;
            case "added":
                if (item.added > 0)
                    parts.push(Phrases.shortDate(new Date(item.added * 1000)));
                break;
            case "year":
                if (item.year)
                    parts.push(String(item.year));
                break;
            case "trackCount":
                // an artist with albums and no tracks is one whose tracks weren't counted
                if (item.trackCount > 0 || !countless && !(item.albumCount > 0))
                    parts.push(Phrases.tracks(item.trackCount ?? 0));
                break;
            case "albumCount":
                if (!countless || item.albumCount > 0)
                    parts.push(Phrases.albums(item.albumCount ?? 0));
                break;
            // a mix or stream without a known length shows none, not 0:00
            case "duration":
                if (item.duration > 0)
                    parts.push(Format.duration(item.duration));
                break;
            case "library":
                parts.push(PlayerService.libraryName(item.library));
                break;
            case "libraries":
                if ((item.libraries ?? []).length > 1)
                    parts.push(I18n.tr("from %1 libraries", "playlist info line").arg(item.libraries.length));
                break;
            case "rating":
                if (item.rating > 0)
                    parts.push(stars(item.rating));
                break;
            case "playCount":
                parts.push(Phrases.plays(item.playCount ?? 0));
                break;
            // the service's own count, unlike playCount; unknown is 0 and shows nothing
            case "plays":
                if (item.plays > 0)
                    parts.push(Phrases.compactPlays(item.plays));
                break;
            }
        }
        return parts.join(" \u00b7 ");
    }

    // What a row shows for the sort it is in, in place of a header: "" when the title, length or order says it already.
    function sortValue(item, key, lineOptions) {
        switch (key) {
        case "":
        case "title":
        case "duration":
        case "library":
        case "position":
        case "order":
        case "random":
            return "";
        case "lastPlayed":
            return item.lastPlayed > 0 ? Phrases.shortDate(new Date(item.lastPlayed * 1000)) : "";
        case "albumArtist":
            return item.albumArtist ?? "";
        }
        return infoText(item, [key], lineOptions);
    }

    // Track list columns for the wide layout from a page's options, computed once by the list for the header and
    // every row. fill: share of the leftover width; width: fixed width instead.
    function trackColumns(options) {
        const specs = {
            "artist": {
                "fill": 2
            },
            "album": {
                "fill": 2
            },
            "genre": {
                "width": PlayerMetrics.columnGenreWidth
            },
            "year": {
                "width": PlayerMetrics.columnYearWidth
            },
            "library": {
                "width": PlayerMetrics.columnLibraryWidth
            },
            "rating": {
                "width": PlayerMetrics.columnRatingWidth
            },
            "playCount": {
                "width": PlayerMetrics.columnYearWidth
            },
            "composer": {
                "fill": 2
            },
            "custom": {
                "fill": 2
            },
            "format": {
                "width": PlayerMetrics.columnYearWidth
            },
            "bitrate": {
                "width": PlayerMetrics.columnRatingWidth
            },
            "added": {
                "width": PlayerMetrics.columnRatingWidth
            }
        };
        const specOf = line => Layouts.isCustomLine(line) ? specs.custom : specs[line];
        // each column's own Width multiplies its fill share or fixed width
        const sized = (line, base) => base * Layouts.columnSize(options, line);
        return (options.lines ?? []).filter(line => line !== "duration" && line !== "library" && specOf(line) !== undefined).map(line => {
            const spec = specOf(line);
            return {
                "line": line,
                "label": lineName(line, options.lineOptions),
                "sort": Layouts.columnSort(options, line),
                "fill": spec.fill !== undefined ? sized(line, spec.fill) : undefined,
                "width": spec.width !== undefined ? sized(line, spec.width) : undefined
            };
        });
    }

    // the title column's fill share and the length slot's width, with their Width multipliers
    function titleWeight(options) {
        return PlayerMetrics.titleColumnWeight * Layouts.columnSize(options, "title");
    }

    // Custom pages: the Group by choices of a type ("" is no grouping), and the limit and icon presets

    function groupChoices(type) {
        switch (type) {
        case "tracks":
            return ["", "artist", "album", "genre", "year", "initial"];
        case "albums":
            return ["", "artist", "genre", "year", "initial"];
        case "artists":
            return ["", "initial"];
        }
        return [];
    }

    readonly property var pageLimits: Layouts.pageLimits

    function sortChoices(type) {
        switch (type) {
        case "albums":
            return ["title", "artist", "year", "added", "playCount", "rating", "lastPlayed"];
        case "artists":
            return ["name", "albumCount", "trackCount"];
        case "tracks":
            return ["title", "artist", "album", "year", "duration", "library", "playCount", "rating", "lastPlayed", "composer", "genre", "albumArtist", "format", "bitrate", "added"];
        case "playlists":
            return ["name", "trackCount", "duration"];
        case "genres":
            return ["name", "albumCount", "trackCount"];
        }
        return [];
    }

    // Customization: the stored `layout` (SettingsData.layout) with the defaults applied. Shapes and rules are
    // in Layouts.js.
    readonly property var effective: _stable(Layouts.effective(SettingsData.layout))
    // the last effective layout, held outside the property system so the binding above doesn't depend on it
    readonly property var _last: ({})

    // a write rebuilds only the views of what it changed
    function _stable(next) {
        _last.value = Layouts.keepUnchanged(_last.value, next);
        return _last.value;
    }

    // List options: a default per page kind, and a change per page (per item for kinds with many pages)

    // itemId: the playlist, album, artist, genre or library for kinds with many pages; "" for the kind default
    function pageOptions(kind, itemId) {
        return Layouts.pageOptions(effective, kind, itemId ?? "");
    }

    function setPageOptions(kind, itemId, options) {
        SettingsData.layout = Layouts.setPageOptions(SettingsData.layout, kind, itemId ?? "", options);
    }

    // an undo that outlives the page: writes patch onto the target captured now, wherever the user is by then
    function optionsUndo(target, patch) {
        return () => {
            SettingsData.layout = Layouts.setOptionsAt(SettingsData.layout, target, patch);
        };
    }

    function resetPageOptions(kind, itemId) {
        SettingsData.layout = Layouts.resetPageOptions(SettingsData.layout, kind, itemId ?? "");
    }

    // a column drag on a page: one write, so one undo. A custom page writes into itself, any other into its own change.
    function setColumnSizes(sizes, kind, itemId, savedView) {
        if (savedView)
            updateSavedView(savedView.id, {
                "options": Layouts.withColumnSizes(savedViewOptions(savedView), sizes)
            });
        else
            setPageOptions(kind, itemId, Layouts.withColumnSizes(pageOptions(kind, itemId), sizes));
    }

    function savedViewOptions(view) {
        return Layouts.savedViewOptions(effective, view);
    }

    // Saved media views

    function savedView(id) {
        return effective.savedViews.find(v => v.id === id) ?? null;
    }

    function setSavedViews(list) {
        SettingsData.layout = Layouts.setList(SettingsData.layout, "savedViews", list);
    }

    function saveView(name, type, options) {
        const id = "view-" + Date.now();
        setSavedViews(effective.savedViews.concat([
            {
                "id": id,
                "name": name,
                "type": type,
                "options": options
            }
        ]));
        return id;
    }

    function updateSavedView(id, patch) {
        setSavedViews(effective.savedViews.map(v => v.id === id ? Object.assign({}, v, patch) : v));
    }

    function deleteSavedView(id) {
        setSavedViews(effective.savedViews.filter(v => v.id !== id));
        setNavigation(navigation.filter(e => !(e.kind === "view" && e.target === id)));
        const shelves = effective.surfaces.home.zones.shelves;
        const kept = shelves.filter(s => !(s.type === "view" && s.options.source === id));
        if (kept.length !== shelves.length)
            setSurface("home", {
                "zones": {
                    "shelves": kept
                }
            });
    }

    // Home

    readonly property var shelfSourceTypes: ["search", "continue", "favoriteTracks", "playlists", "recentTracks", "mostPlayed", "recentlyAdded", "favoriteAlbums", "speedDial", "genreChips", "statistics"]
    // the shelves an online library offers for Home, the `shelf` option of a serviceShelf
    readonly property var serviceShelfIds: Layouts.serviceShelves
    // the app's own suggestions, the `shelf` option of a suggested shelf
    readonly property var suggestedShelfIds: Layouts.suggestedShelves

    function homeShelves() {
        return surface("home").zones.shelves;
    }

    function setHomeShelves(next) {
        if (JSON.stringify(next) === JSON.stringify(homeShelves()))
            return;
        setSurface("home", {
            "zones": {
                "shelves": next
            }
        });
    }

    function shownServiceShelves() {
        return homeShelves().filter(s => s.type === "serviceShelf" && !s.hidden).map(s => s.options.shelf);
    }

    // whether Search lists the online catalog section
    function catalogSearchShown() {
        const sections = pageOptions("search", "").sections ?? [];
        return sections.some(s => s.type === "catalog" && !s.hidden);
    }

    function setCatalogSearchShown(on) {
        const search = pageOptions("search", "");
        const sections = search.sections ?? [];
        if (!sections.some(s => s.type === "catalog" && s.hidden === on))
            return;
        setPageOptions("search", "", Object.assign({}, search, {
            "sections": sections.map(s => s.type === "catalog" ? Object.assign({}, s, {
                    "hidden": !on
                }) : s)
        }));
    }

    // whether Search asks the online libraries: its section shows and the daemon may ask
    readonly property bool onlineSearchOn: SettingsService.settings.onlineSearch !== false && catalogSearchShown()

    function setOnlineSearch(on) {
        if (on)
            setCatalogSearchShown(true);
        SettingsService.setSetting("onlineSearch", on);
    }

    // choices: {library: id, entry: bool or null, shelves: [service shelf id] or null, search: bool or null, hideAI: bool
    // or null}. `entry` is the library's own navigation entry; hideAI is the library's option, which is on until asked. One write per area,
    // none for an area that already matches. An empty `shelves` removes every service shelf; pass null for an
    // area the library doesn't offer, which leaves it alone.
    function applyServicePages(choices) {
        if (choices.entry === true && !isPinned("library", choices.library))
            pin("library", choices.library);
        else if (choices.entry === false && isPinned("library", choices.library))
            unpin("library", choices.library);
        if (choices.shelves)
            setHomeShelves(Layouts.withServiceShelves(homeShelves(), choices.shelves));
        if (choices.search !== null && choices.search !== undefined)
            setOnlineSearch(choices.search);
        if (choices.hideAI === false)
            CatalogService.setHideAI([choices.library], false);
    }

    // a home shelf instance's title: the item's name for shelves of one playlist, genre, library or view
    function shelfTitle(shelf) {
        const id = shelf.options?.source ?? "";
        switch (shelf.type) {
        case "playlist":
            return PlayerService.playlist(id)?.name ?? shelfSourceLabel("playlist");
        case "library":
            return PlayerService.libraryName(id) || shelfSourceLabel("library");
        case "view":
            return savedView(id)?.name ?? shelfSourceLabel("view");
        case "recommendation":
            return OnlineCatalogService.recommendationTitle(id, shelf.options?.feed ?? "") || shelfSourceLabel("recommendation");
        case "serviceShelf":
            return shelfSourceLabel(shelf.options?.shelf ?? "mixes");
        case "suggested":
            return suggestedTitle(shelf.options?.shelf ?? "");
        }
        return shelfSourceLabel(shelf.type);
    }

    function suggestedTitle(which) {
        const seed = which === "because" ? RecommendationService.shelf(which)?.seed ?? "" : "";
        if (seed !== "")
            return I18n.tr("More like %1", "home shelf title: suggestions similar to an artist, album or track that was played").arg(seed);
        return which === "timeOfDay" ? RecommendationService.timeOfDayTitle : shelfSourceLabel(which);
    }

    function shelfIcon(shelf) {
        switch (shelf.type) {
        case "search":
            return "search";
        case "continue":
            return "resume";
        case "favoriteTracks":
        case "favoriteAlbums":
            return "favorite";
        case "recentTracks":
            return "history";
        case "recentlyAdded":
            return "new_releases";
        case "mostPlayed":
            return "trending_up";
        case "playlists":
            return "queue_music";
        case "recommendation":
            return "recommend";
        case "speedDial":
            return "grid_view";
        case "genreChips":
            return "category";
        case "statistics":
            return pageIcon("stats");
        case "suggested":
            switch (shelf.options?.shelf) {
            case "keepListening":
                return "playlist_play";
            case "discover":
                return "explore";
            case "newReleases":
                return "new_releases";
            case "forgotten":
                return "favorite";
            case "timeOfDay":
                return "schedule";
            case "weekly":
                return "calendar_month";
            }
            return "recommend";
        case "serviceShelf":
            switch (shelf.options?.shelf) {
            case "new-from-artists":
                return "new_releases";
            case "discover":
                return "explore";
            }
            return "queue_music";
        }
        return entryIcon({
            "kind": shelf.type,
            "target": shelf.options?.source ?? ""
        });
    }

    // "Playlist · Road trip": where the current queue came from

    function contextLabel(context) {
        const id = context?.id ?? "";
        switch (context?.type) {
        case "album":
            return Phrases.join(I18n.tr("Album", "an album: page label, list column, ReplayGain mode"), PlayerService.album(id)?.title ?? context.name ?? "");
        case "playlist":
            return Phrases.join(I18n.tr("Playlist", "home shelf source kind"), PlayerService.playlist(id)?.name ?? context.name ?? "");
        case "artist":
            return Phrases.join(I18n.tr("Artist", "track list column"), PlayerService.artist(id)?.name ?? context.name ?? "");
        case "genre":
            return Phrases.join(I18n.tr("Genre", "view info line"), PlayerService.genre(id)?.name ?? context.name ?? "");
        case "library":
            return Phrases.join(I18n.tr("Library", "track list column"), PlayerService.libraryName(id));
        case "view":
            return Phrases.join(I18n.tr("Custom page", "a custom page: page label, playback context"), savedView(id)?.name ?? "");
        case "favorites":
            return pageLabel("favorites");
        case "history":
            return pageLabel("history");
        case "search":
            return I18n.tr("Search results", "playback context label");
        case "radio":
            return Phrases.join(I18n.tr("Radio", "playback context: tracks similar to a song"), context.name ?? "");
        case "adhoc":
            return context.name ?? "";
        }
        return typeLabel("tracks");
    }

    // Navigation

    // Explore needs a library that offers it
    readonly property var pageTargets: Catalog.pageTargets.filter(p => pageAvailable(p))
    // every entry, turned off ones included, in the order set in Settings
    readonly property var navigation: Catalog.navEntries(effective.navigation, pageTargets, ["home", "favorites", "playlists", "collection", "search"], OnlineCatalogService.exploreLibraries.map(l => l.id))
    // set by the main window: its header holds the search field. Search is an entry exactly while it doesn't.
    property bool searchInHeader: true
    readonly property bool searchEntryShown: !searchInHeader
    // without the header no header button offers Settings
    readonly property bool settingsEntryShown: !StyleSource.windowHeader
    readonly property var shownNavigation: Catalog.forceNav(navigation, searchEntryShown, settingsEntryShown).filter(e => !e.hidden && entryValid(e))

    function defaultEntryLabel(entry) {
        switch (entry.kind) {
        case "page":
            return pageLabel(entry.target);
        case "playlist":
            return PlayerService.playlist(entry.target)?.name ?? "";
        case "genre":
            return PlayerService.genre(entry.target)?.name ?? "";
        case "library":
            return libraryEntryName(entry.target);
        case "view":
            return savedView(entry.target)?.name ?? "";
        case "artist":
            return PlayerService.artist(entry.target)?.name ?? entry.name ?? "";
        case "settings":
            return I18n.tr("Settings", "the settings window");
        }
        return "";
    }

    // a library that keeps its service's name goes by the service's short name in the navigation
    function libraryEntryName(id) {
        const name = PlayerService.libraryName(id);
        const kind = PlayerService.library(id)?.kind ?? "";
        const service = OnlineCatalogService.sessionKinds.find(k => k.kind === kind);
        return service && name === service.defaultName ? service.shortName || name : name;
    }

    function entryLabel(entry) {
        return entry.label || defaultEntryLabel(entry);
    }

    function entryIcon(entry) {
        switch (entry.kind) {
        case "page":
            return pageIcon(entry.target);
        case "playlist":
            return playlistIcon(PlayerService.playlist(entry.target));
        case "genre":
            return "category";
        case "library":
            return PlayerService.isRemote(entry.target) ? "cloud" : "folder";
        case "view":
            return savedView(entry.target)?.icon ?? "bookmark";
        case "artist":
            return "artist";
        case "settings":
            return "settings";
        }
        return "circle";
    }

    // the kind of the library an entry opens, whose logo replaces its icon; "" for any other entry
    function entryBrand(entry) {
        return entry.kind === "library" ? PlayerService.library(entry.target)?.kind ?? "" : "";
    }

    // entries as the rail and the navigation bars take them
    function entriesModel(entries) {
        return entries.map(e => ({
                    "text": entryLabel(e),
                    "icon": entryIcon(e),
                    "brand": entryBrand(e),
                    "action": e.kind === "settings"
                }));
    }

    // the item an entry points at may have been deleted
    function pageAvailable(page) {
        return page !== "explore" || OnlineCatalogService.exploreLibraries.length > 0;
    }

    function entryValid(entry) {
        return entry.kind === "page" ? pageAvailable(entry.target) : defaultEntryLabel(entry) !== "";
    }

    function entryRoute(entry) {
        if (entry.kind === "page")
            return {
                "page": entry.target,
                "itemId": ""
            };
        return {
            "page": entry.kind,
            "itemId": entry.target
        };
    }

    // where the playlists are: Library's Playlists tab while the navigation shows Library with it, else their own page
    function playlistsRoute() {
        return libraryTabs.indexOf("playlists") >= 0 && shownNavigation.some(e => e.kind === "page" && e.target === "collection") ? "collection" : "playlists";
    }

    function setNavigation(list) {
        SettingsData.layout = Layouts.setList(SettingsData.layout, "navigation", list);
    }

    function isPinned(kind, target) {
        return navigation.some(e => e.kind === kind && e.target === target && !e.hidden);
    }

    function pin(kind, target, name) {
        setNavigation(Catalog.setPinned(navigation, kind, target, true, name));
    }

    function unpin(kind, target) {
        setNavigation(Catalog.setPinned(navigation, kind, target, false));
    }

    // drops a pinned item's entry for good (a deleted playlist, a removed entry)
    function removeEntry(kind, target) {
        const kept = navigation.filter(e => !(e.kind === kind && e.target === target));
        if (kept.length !== navigation.length)
            setNavigation(kept);
    }

    // Now playing: surfaces (bar, home) of zones of element instances, and the media types' row and menu actions
    // (track, album, artist, playlist, genre, queue).

    // {playerLook: "floating" | "card", layout: "side" | "bar", ambient: bool, controls: "card" | "integrated",
    // seekbar: "slider" | "bar", seekHandle: "bar" | "dot", seekWavy: bool}
    readonly property var nowPlaying: effective.nowPlaying
    // the panes the full view opens with, [] for the player alone
    readonly property var startPanes: Layouts.viewPanes(SettingsData.lastPane, lyricsOn)
    readonly property bool lyricsOn: SettingsService.settings.lyrics !== false
    // the side panel's tabs: "lyrics" | "queue", in order
    readonly property var panes: effective.panes.filter(p => lyricsOn || p !== "lyrics")

    readonly property bool floatingLook: nowPlaying.playerLook === "floating"
    // the full view: lyrics and queue in panels beside the player rather than every control in a bar at the bottom
    readonly property bool sideLayout: nowPlaying.layout !== "bar"
    // the blurred cover behind all of the full view
    readonly property bool ambientMode: nowPlaying.ambient === true
    // the bottom bar layout: its controls in a raised card rather than a flush bar
    readonly property bool cardControls: nowPlaying.controls !== "integrated"
    // the seekbar of the full view and the docked bar: a slider rather than a thick bar, its handle and its wave
    readonly property bool seekSlider: nowPlaying.seekbar !== "bar"
    readonly property bool seekDot: nowPlaying.seekHandle === "dot"
    readonly property bool seekWavy: nowPlaying.seekWavy !== false

    // what the floating player draws from the player's zones, wherever its elements sit
    function floatingParts(zones) {
        return Layouts.floatingParts({
            "zones": zones
        });
    }

    // The lyrics and queue the side panel toggle can open: what the player's surface holds, the lyrics only while on
    readonly property var sideViews: Layouts.sideViews(surface("bar")).filter(v => v !== "lyrics" || lyricsOn)

    // "shown" | "fills" | "none": what the floating player does with an element of a zone of the player
    function floatingUse(zone, type) {
        return Layouts.floatingUse(zone, type);
    }

    function setNowPlaying(patch) {
        SettingsData.layout = Layouts.setNowPlaying(SettingsData.layout, patch);
    }

    function surface(id) {
        return effective.surfaces[id] ?? null;
    }

    // the looks a Home shelf of this type offers
    function shelfLayouts(type) {
        return Layouts.shelfLayouts(type);
    }

    function defaultShelfLook(type, which) {
        return Layouts.defaultShelfLook(type, which);
    }

    // a lead tile, a ranked list and Statistics size themselves
    function shelfHasSize(shelf) {
        return shelf.type !== "statistics" && ["lead", "ranked"].indexOf(shelf.options.layout) < 0;
    }

    function setSurface(id, value) {
        SettingsData.layout = Layouts.setSurface(SettingsData.layout, id, value);
    }

    function resetSurface(id) {
        SettingsData.layout = Layouts.resetSurface(SettingsData.layout, id);
    }

    function item(type) {
        return effective.items[type] ?? null;
    }

    // patch: {zones?: {zoneId: [instance]}, contextSameAsMenu?}
    function setItem(type, patch) {
        SettingsData.layout = Layouts.setItem(SettingsData.layout, type, patch);
    }

    function resetItem(type) {
        SettingsData.layout = Layouts.resetItem(SettingsData.layout, type);
    }

    // id: a surface or a media type
    function zonesOf(id) {
        return Layouts.zonesOf(id).map(z => ({
                    "id": z.id,
                    "label": zoneText(z.id),
                    "row": z.kind !== "column",
                    "overflows": z.overflows,
                    "kind": z.kind
                }));
    }

    // what the picker offers for a zone; options: {key: {values: [..] | null (short text), default?}}
    function typesFor(id, zone) {
        const forItem = Layouts.isItemType(id);
        return Layouts.typesFor(id, zone).map(type => ({
                    "type": type,
                    "label": forItem ? actionLabel(id, type) : id === "home" ? shelfSourceLabel(type) : elementLabel(type),
                    "icon": forItem ? actionIcon(id, type) : elementIcon(type),
                    "group": forItem ? "" : Layouts.groupOf(type),
                    "options": Layouts.optionSchema(id, type, zone)
                }));
    }

    // whether an element of type can move into zone, which holds list
    function accepts(id, zone, list, type) {
        return Layouts.accepts(id, zone, list, type);
    }

    // false for a type a newer version stored: kept, listed greyed, never rendered
    function isKnown(type) {
        return Layouts.isKnownType(type);
    }

    function problems(id) {
        return Layouts.problems(effective, id).map(code => {
            switch (code) {
            case "noPlayPause":
                return I18n.tr("No play/pause button. Media keys and the CLI still work.", "customization warning");
            case "noFullView":
                return I18n.tr("No cover, title or open button. The full view can't be opened from the bar.", "customization warning");
            case "noMenuButton":
                return I18n.tr("No ⋮ button. Right-click and the Menu key still open the menu.", "customization warning");
            }
            return code;
        });
    }

    // all customization back to the defaults; saved views are kept
    function resetAll() {
        SettingsData.layout = Layouts.resetAll(SettingsData.layout);
    }

    function exportLayout() {
        return JSON.stringify(Layouts.sanitize(SettingsData.layout), null, 2);
    }

    // "" when imported, else why not
    function importLayout(text) {
        const result = Layouts.parseImport(text, raw => Migrations.migrateLooks(NavLayout.upgrade(raw, null, Layouts.defaultSurface("home").zones.shelves)));
        switch (result.problem) {
        case "":
            // a file without navigation or saved views keeps the local ones
            for (const key of ["navigation", "savedViews"]) {
                if (result.layout[key] === undefined && SettingsData.layout?.[key] !== undefined)
                    result.layout[key] = SettingsData.layout[key];
            }
            SettingsData.layout = result.layout;
            return "";
        case "tooLarge":
            return I18n.tr("The file is too large", "why a layout file can't be imported");
        }
        return I18n.tr("Not a layout file", "why a layout file can't be imported");
    }

    // Keyboard shortcuts the user can change: searchPage focuses the page's own search, searchAll opens the
    // search over everything
    readonly property var shortcutDefaults: ({
            "searchPage": "Ctrl+F",
            "searchAll": "Ctrl+Shift+F"
        })

    function shortcut(id) {
        const stored = SettingsData.shortcuts?.[id];
        return typeof stored === "string" && shortcutProblem(stored) === "" ? stored : shortcutDefaults[id];
    }

    // why a sequence can't be used, or ""; other: the shortcut it must not collide with
    function shortcutProblem(sequence, other) {
        if (typeof sequence !== "string" || sequence.length === 0 || sequence.length > 64 || /[\u0000-\u001f\u007f]/.test(sequence))
            return I18n.tr("Not a key combination", "why a keyboard shortcut can't be used");
        const parts = sequence.split("+");
        const key = parts[parts.length - 1];
        const mods = parts.slice(0, -1);
        if (key === "" || mods.some(m => ["Ctrl", "Alt", "Shift", "Meta"].indexOf(m) < 0))
            return I18n.tr("Not a key combination", "why a keyboard shortcut can't be used");
        // a plain or shifted key would be typed into fields instead
        if (!mods.some(m => m !== "Shift") && !/^F\d+$/.test(key))
            return I18n.tr("Include Ctrl, Alt or Super", "why a keyboard shortcut can't be used");
        // a Shortcut with the same sequence as MainWindow's fixed keys would leave neither firing
        if (["ctrl+left", "ctrl+right", "ctrl+space", "alt+left", "alt+right"].indexOf(sequence.toLowerCase()) >= 0)
            return I18n.tr("Already used by %1", "why a keyboard shortcut can't be used, %1 is the other shortcut").arg(I18n.tr("Dux Music", "app name"));
        if (other !== undefined && sequence.toLowerCase() === shortcut(other).toLowerCase())
            return I18n.tr("Already used by %1", "why a keyboard shortcut can't be used, %1 is the other shortcut").arg(shortcutLabel(other));
        return "";
    }

    function shortcutLabel(id) {
        return id === "searchAll" ? I18n.tr("Search everything", "keyboard shortcut name") : I18n.tr("Search this page", "keyboard shortcut name");
    }

    // "" when saved, else the reason it wasn't
    function setShortcut(id, sequence) {
        const problem = shortcutProblem(sequence, id === "searchAll" ? "searchPage" : "searchAll");
        if (problem !== "")
            return problem;
        const all = Object.assign({}, SettingsData.shortcuts);
        if (sequence === shortcutDefaults[id])
            delete all[id];
        else
            all[id] = sequence;
        SettingsData.shortcuts = all;
        return "";
    }
    readonly property var statsRanges: [7, 14, 30]
    readonly property int statsDays: statsRanges.indexOf(SettingsData.statsDays) >= 0 ? SettingsData.statsDays : 7
    // Library's shown tabs in order; through a string, so a layout write that leaves them alone doesn't rebuild the tabs
    readonly property string libraryTabList: pageOptions("collection", "").sections.filter(s => !s.hidden).map(s => s.type).join(",")
    readonly property var libraryTabs: libraryTabList.split(",")
    // a stored value that isn't exactly the other choice falls back to the default
    readonly property bool pageTinted: SettingsData.pageHeader !== "plain"
    readonly property string libraryTab: libraryTabs.indexOf(SettingsData.libraryTab) >= 0 ? SettingsData.libraryTab : libraryTabs[0]

    readonly property var navStyles: ["auto", "rail", "bar"]
    readonly property string navStyle: navStyles.indexOf(SettingsData.navStyle) >= 0 ? SettingsData.navStyle : "auto"
    readonly property string navBarPosition: SettingsData.navBarPosition === "top" ? "top" : "bottom"
    readonly property var navLabelModes: ["auto", "labels", "icons"]
    readonly property string navLabelMode: navLabelModes.indexOf(SettingsData.navLabelMode) >= 0 ? SettingsData.navLabelMode : "auto"
    // the rail shows labels unless told not to, the bars only when told to
    readonly property bool railLabels: navLabelMode !== "icons"
    readonly property bool barLabels: navLabelMode === "labels"
    // a bar at the top stands in the title bar, which then has the integrated layout
    readonly property bool titleBarsNeeded: navStyle === "bar" && navBarPosition === "top"

    // Lyrics display

    readonly property string lyricsTextSize: SettingsData.lyricsDisplay.textSize ?? "m"
    readonly property bool lyricsWordSync: SettingsData.lyricsDisplay.wordSync ?? true

    function setLyricsDisplay(patch) {
        SettingsData.lyricsDisplay = Object.assign({}, SettingsData.lyricsDisplay, patch);
    }
}
