pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import "Format.js" as Format
import "LayoutMigrations.js" as Migrations
import "Layouts.js" as Layouts
import "ServiceOffer.js" as ServiceOffer
import "NavLayout.js" as NavLayout
import "Template.js" as Template
import "../Services/Catalog.js" as Catalog

// Effective customization and the choices the editors offer; UiLabels has their words and icons.
// Other shapes (plain JSON in ui-settings.json):
//   lyrics        {textSize: "s"|"m"|"l", wordSync: bool, latin: bool}
UiLabels {
    id: root

    function lineChoices(type) {
        switch (type) {
        case "albums":
            return ["artist", "year", "genre", "trackCount", "duration", "library", "rating", "playCount"];
        case "artists":
            return ["albumCount", "trackCount", "library"];
        case "tracks":
            return ["artist", "album", "year", "genre", "duration", "library", "rating", "playCount", "composer", "format", "bitrate", "added"];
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
    readonly property var templateFieldNames: ["title", "artist", "artists", "album", "albumartist", "composer", "genre", "year", "tracknumber", "discnumber", "duration", "rating", "playcount", "library", "format", "bitrate", "added"]

    // A template over a track.
    function templateText(template, track) {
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
            "added": template.indexOf("added") >= 0 ? infoText(track, ["added"]) : ""
        });
    }

    // The secondary text of a browse item, from the info lines a view shows.
    function infoText(item, lines) {
        // a view's delegate can outlive its model's row by a moment
        if (!item)
            return "";
        const parts = [];
        // an artist from an online catalog, or one only followed there, has no counts to show
        const countless = item.live === true || item.albumCount === 0 && item.trackCount === 0;
        for (const line of lines) {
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
                    parts.push(I18n.tr("from %1 sources", "playlist info line").arg(item.libraries.length));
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
    function sortValue(item, key) {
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
        return infoText(item, [key]);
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
        // each column's own Width multiplies its fill share or fixed width
        const sized = (line, base) => base * Layouts.columnSize(options, line);
        return (options.lines ?? []).filter(line => line !== "duration" && line !== "library" && specs[line] !== undefined).map(line => {
            const spec = specs[line];
            return {
                "line": line,
                "label": lineLabel(line),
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

    // the library Home's "YouTube Music home" shelf shows, "" without one
    function feedHolder(shelves) {
        const feed = Catalog.shownFeedShelf(shelves);
        return feed ? OnlineCatalogService.feedLibrary(feed.options.source ?? "") : "";
    }

    // Home keeps such a shelf in its layout but doesn't show it; holder: feedHolder's
    function replacedByFeed(shelf, holder) {
        return Catalog.replacedByFeed(shelf, holder, OnlineCatalogService.homeShelfLibrary(holder) === holder);
    }

    // why a shelf Home leaves out does
    readonly property string includedNote: I18n.tr("Included in %1", "add pages step: why a shelf can't be chosen, %1 is the shelf that holds it").arg(shelfSourceLabel("feed"))
    readonly property string feedNote: I18n.tr("Replaces all individual %1 shelves.", "note under the shelf that holds everything of an online service, %1 is the service").arg(OnlineCatalogService.sessionKinds[0]?.defaultName ?? "")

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

    // choices: {library: id, entry: bool or null, shelves: [ServiceOffer row] or null, search: bool or
    // null, hideAI: bool or null}. `entry` is the library's own navigation entry; hideAI is the library's option, which is
    // on until asked. One write per area, none for an area that already matches; pass null for an area the library doesn't
    // offer, which leaves it alone.
    function applyServicePages(choices) {
        // shelves first, so pinning the page knows what Home shows
        if (choices.shelves)
            setHomeShelves(ServiceOffer.apply(homeShelves(), choices.shelves, choices.library, {
                "libraries": CatalogService.libraries.map(l => l.id)
            }));
        if (choices.entry === true && !isPinned("library", choices.library))
            pin("library", choices.library, undefined, true);
        else if (choices.entry === false && isPinned("library", choices.library))
            unpin("library", choices.library);
        if (choices.search !== null && choices.search !== undefined)
            setOnlineSearch(choices.search);
        if (choices.hideAI === false)
            CatalogService.setHideAI([choices.library], false);
    }

    // a home shelf instance's title: the item's name for shelves of one playlist, genre, library or view.
    // generic: where the shelf is being set up, not the song it happens to show now
    function shelfTitle(shelf, generic) {
        const id = shelf.options?.source ?? "";
        switch (shelf.type) {
        case "playlist":
            return PlayerService.playlist(id)?.name ?? shelfSourceLabel("playlist");
        case "library":
            return PlayerService.libraryName(id) || shelfSourceLabel("library");
        case "view":
            return savedView(id)?.name ?? shelfSourceLabel("view");
        case "recommendation":
            {
                // edit mode and the setup name the kind, Home the words the service sends today
                const feed = shelf.options?.feed ?? "";
                const sent = OnlineCatalogService.recommendationTitle(id, feed);
                const fixed = feedKindName(feed);
                return (generic ? fixed || sent : sent || fixed) || shelfSourceLabel("recommendation");
            }
        case "serviceShelf":
            return shelfSourceLabel(shelf.options?.shelf ?? "mixes");
        case "suggested":
            return generic && shelf.options?.shelf === "because" ? shelfSourceLabel("because") : suggestedTitle(shelf.options?.shelf ?? "");
        }
        return shelfSourceLabel(shelf.type);
    }

    function suggestedTitle(which) {
        const seed = which === "because" ? RecommendationService.shelf(which)?.seed ?? "" : "";
        if (seed !== "")
            return I18n.tr("More like %1", "home shelf title: suggestions similar to an artist, album or track that was played").arg(seed);
        return which === "timeOfDay" ? RecommendationService.timeOfDayTitle : shelfSourceLabel(which);
    }

    function serviceLibrary(id) {
        const kind = OnlineCatalogService.sessionKinds[0]?.kind;
        return kind !== undefined && CatalogService.library(id)?.kind === kind;
    }

    // the badge of a shelf that shows an online service's own content, "" else
    function shelfService(shelf) {
        const session = OnlineCatalogService.sessionKinds[0];
        return session && Catalog.onlyFromService(shelf, serviceLibrary) ? session.defaultName : "";
    }

    // whether only the online service can fill the shelf
    function needsService(shelf) {
        return OnlineCatalogService.sessionKinds.length > 0 && Catalog.needsService(shelf, serviceLibrary);
    }

    // when an empty shelf fills, one short line. answered: its service has answered without it
    function shelfEmptyHint(shelf, answered) {
        switch (shelf.type === "suggested" ? shelf.options?.shelf : shelf.type) {
        case "favoriteTracks":
        case "favoriteAlbums":
            return I18n.tr("Shows favorites.", "empty home shelf in edit mode");
        case "recentTracks":
            return I18n.tr("Shows recently played music.", "empty home shelf");
        case "mostPlayed":
            return I18n.tr("Shows the most played music.", "empty home shelf");
        case "statistics":
            return I18n.tr("Shows listening statistics.", "empty home shelf");
        case "recentlyAdded":
            return I18n.tr("Shows recently added music.", "empty home shelf in edit mode");
        case "playlists":
            return I18n.tr("Shows playlists.", "empty home shelf in edit mode");
        case "keepListening":
            return I18n.tr("Shows started albums and playlists.", "empty home shelf in edit mode");
        case "because":
            return I18n.tr("Shows suggestions once a few songs are favorites.", "empty home shelf in edit mode");
        case "discover":
            return I18n.tr("Shows new music after some listening.", "empty home shelf in edit mode");
        case "newReleases":
            return I18n.tr("Shows new releases from followed artists.", "empty home shelf in edit mode");
        case "forgotten":
            return I18n.tr("Shows favorites not played lately.", "empty home shelf in edit mode");
        case "timeOfDay":
            return I18n.tr("Shows music often played at this time of day.", "empty home shelf in edit mode");
        case "weekly":
            return I18n.tr("Shows a new mix each week.", "empty home shelf in edit mode");
        case "serviceShelf":
            return I18n.tr("Shows suggestions from the service.", "empty home shelf in edit mode");
        case "recommendation":
            {
                if (answered)
                    return noDataHint(shelf.options?.source ?? "");
                const name = CatalogService.libraryName(shelf.options?.source ?? "");
                return name ? I18n.tr("Shows when %1 offers this shelf.", "empty home shelf in edit mode, %1 is the source").arg(name) : I18n.tr("Shows suggestions from the service.", "empty home shelf in edit mode");
            }
        case "genreChips":
            return I18n.tr("Shows the genres of the music.", "empty home shelf in edit mode");
        }
        return I18n.tr("Shows music once some is available.", "empty home shelf in edit mode");
    }

    function noDataHint(library) {
        return I18n.tr("Currently no data from %1, so not shown on Home.", "home shelf in edit mode that the service didn't send, %1 is the source").arg(CatalogService.libraryName(library));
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
            return Catalog.feedKind(shelf.options?.feed ?? "")?.icon ?? "recommend";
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
            case "feed":
                // the logo of shelfBrand stands for it
                return "cloud";
            case "new-from-artists":
                return "new_releases";
            case "discover":
                return "explore";
            case "new-releases":
                return "new_releases";
            case "trending":
                return "trending_up";
            }
            return "queue_music";
        }
        return entryIcon({
            "kind": shelf.type,
            "target": shelf.options?.source ?? ""
        });
    }

    // the library kind whose logo replaces a shelf's icon; "" for any other shelf
    function shelfBrand(shelf) {
        return shelf.type === "serviceShelf" && shelf.options?.shelf === "feed" ? OnlineCatalogService.sessionKinds[0]?.kind ?? "" : "";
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
        case "folder":
            return Phrases.join(I18n.tr("Folder", "playback context: a folder of a library"), context.name ?? "");
        case "library":
            return Phrases.join(I18n.tr("Source", "track list column"), PlayerService.libraryName(id));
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
    // set by Router: the window has no room for every entry, so the pages that are tabs of Library show as Library
    property bool navFolded: false
    // the list for a window without the room, shownNavigation itself when folding wouldn't shorten it. Folded with
    // the hidden entries in it, so a hidden Library comes back under its name.
    readonly property var foldedNavigation: {
        const all = Catalog.forceNav(navigation, searchEntryShown, settingsEntryShown);
        // every tab the user didn't turn off: a page folded away is a tab again
        const folded = NavLayout.foldIntoLibrary(all, resolveLibraryTabs(pageOptions("collection", "").sections, []).filter(s => !s.hidden).map(s => s.type));
        return folded === all ? shownNavigation : folded.filter(e => !e.hidden && entryValid(e));
    }
    // the entries the window shows
    readonly property var windowNavigation: navFolded ? foldedNavigation : shownNavigation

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

    // Adding the page of the library "YouTube Music home" shows says that Home has it all already, with Undo
    // told: the place that pins already says that Home includes the page
    function setNavigation(list, told) {
        const library = feedHolder(homeShelves());
        const before = navigation;
        const wasPinned = library !== "" && isPinned("library", library);
        SettingsData.layout = Layouts.setList(SettingsData.layout, "navigation", list);
        if (!told && library !== "" && !wasPinned && isPinned("library", library))
            DaemonBridge.noticeAction(I18n.tr("Home already includes all of %1", "toast after adding a source's page to the navigation, %1 is the source").arg(CatalogService.libraryName(library)), I18n.tr("Undo", "button that undoes the last action"), () => setNavigation(before));
    }

    function isPinned(kind, target) {
        return navigation.some(e => e.kind === kind && e.target === target && !e.hidden);
    }

    function pin(kind, target, name, told) {
        setNavigation(Catalog.setPinned(navigation, kind, target, true, name), told);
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

    // Now playing: the player's and the full view's options, and the surfaces (bar, home) of zones of element
    // instances. The player's zones follow from its options.

    // {playerLook: "floating" | "card", layout: "side" | "bar", ambient: bool, controls: "card" | "integrated",
    // seekbar: "slider" | "bar", seekHandle: "bar" | "dot", seekWavy: bool, showAlbum, showAddToPlaylist,
    // showDevice, showVolume: bool}
    readonly property var nowPlaying: effective.nowPlaying
    // the panes the full view opens with, [] for the player alone
    readonly property var startPanes: Layouts.viewPanes(SettingsData.lastPane, lyricsOn)
    readonly property bool lyricsOn: SettingsService.settings.lyrics !== false
    // the side panel's tabs, in order
    readonly property var panes: lyricsOn ? ["lyrics", "queue"] : ["queue"]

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

    function setNowPlaying(patch) {
        SettingsData.layout = Layouts.setNowPlaying(SettingsData.layout, patch);
    }

    function resetNowPlaying() {
        setNowPlaying(Layouts.cleanNowPlaying(null));
    }

    function surface(id) {
        return effective.surfaces[id] ?? null;
    }

    // the looks a Home shelf of this type offers
    function shelfLayouts(type, which) {
        return Layouts.shelfLayouts(type, which);
    }

    function defaultShelfLook(type, which) {
        return Layouts.defaultShelfLook(type, which);
    }

    function shelfHasSize(shelf) {
        return Layouts.shelfHasSize(shelf);
    }

    function setSurface(id, value) {
        SettingsData.layout = Layouts.setSurface(SettingsData.layout, id, value);
    }

    function resetSurface(id) {
        SettingsData.layout = Layouts.resetSurface(SettingsData.layout, id);
    }

    // false for a shelf type a newer version stored: kept, listed greyed, never rendered
    function isKnown(type) {
        return Layouts.isKnownType(type);
    }

    // the fixed rows and menus of a media type (track, album, artist, playlist, genre, queue)

    function rowSlots(type) {
        return Layouts.rowSlots(type);
    }

    function hoverActions(type) {
        return Layouts.hoverActions(type);
    }

    function menuActions(type) {
        return Layouts.menuActions(type);
    }

    function arrangeMenu(type, entries) {
        return Layouts.arrangeMenu(type, entries);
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
        const result = Layouts.parseImport(text, raw => Migrations.upgradeLayout(NavLayout.upgrade(raw, null, Layouts.defaultSurface("home").zones.shelves)));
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

    readonly property var statsRanges: [7, 14, 30]
    readonly property int statsDays: statsRanges.indexOf(SettingsData.statsDays) >= 0 ? SettingsData.statsDays : 7
    readonly property int sourceCount: enabledSources.length
    readonly property bool hasFolderSource: CatalogService.libraries.some(l => l.enabled && CatalogService.hasCapability(l.id, "folders"))
    // `sections` of Library's tabs as they show beside the pages of navEntries
    function resolveLibraryTabs(sections: var, navEntries: var): var {
        return Layouts.libraryTabs(sections, navEntries.filter(e => e.kind === "page").map(e => e.target), sourceCount, hasFolderSource);
    }
    readonly property var librarySections: resolveLibraryTabs(pageOptions("collection", "").sections, windowNavigation)
    // Library's shown tabs in order; through a string, so a layout write that leaves them alone doesn't rebuild the tabs
    readonly property string libraryTabList: librarySections.filter(s => !s.hidden).map(s => s.type).join(",")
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
    // a reading in Latin letters below lines in other scripts
    readonly property bool lyricsLatin: SettingsData.lyricsDisplay.latin ?? false

    function setLyricsDisplay(patch) {
        SettingsData.lyricsDisplay = Object.assign({}, SettingsData.lyricsDisplay, patch);
    }
}
