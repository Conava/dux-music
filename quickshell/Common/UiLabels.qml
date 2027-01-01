pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "Layouts.js" as Layouts

// The words and icons for what UiConfig offers, which extends this so callers reach both under one name.
Singleton {
    readonly property var enabledSources: CatalogService.libraries.filter(l => l.enabled)
    // one source and that one local: Library's Sources tab shows its folders and is named after them
    readonly property bool foldersOnly: enabledSources.length === 1 && CatalogService.hasCapability(enabledSources[0].id, "folders")

    // a page section: the playlists' locations, or a media type
    function sectionLabel(type) {
        switch (type) {
        case "local":
            return I18n.tr("On this device", "playlists section for local playlists");
        case "server":
            return I18n.tr("On servers", "playlists section for the playlists of every server");
        case "catalog":
            return onlineName(OnlineCatalogService.catalogLibraries);
        case "favorites":
            return pageLabel(type);
        }
        return typeLabel(type);
    }

    // the first of these online libraries by name, else the name an online library gets by default
    function onlineName(libraries) {
        return libraries[0]?.name || OnlineCatalogService.sessionKinds[0]?.defaultName || I18n.tr("Online", "search section and Home shelf source: results from an online library");
    }

    function typeLabel(type) {
        switch (type) {
        case "albums":
            return I18n.tr("Albums", "navigation destination");
        case "artists":
            return I18n.tr("Artists", "navigation destination");
        case "tracks":
            return I18n.tr("Tracks", "navigation destination");
        case "playlists":
            return I18n.tr("Playlists", "playlists: page, section, library feature");
        case "sources":
            return foldersOnly ? I18n.tr("Folders", "library kind option") : I18n.tr("Sources", "the music sources: page, settings tab, section, Library tab, folder path");
        case "genres":
            return I18n.tr("Genres", "navigation destination");
        }
        return type;
    }

    function layoutChoices(type) {
        return [
            {
                "value": "list",
                "text": I18n.tr("List", "view layout option"),
                "icon": "view_list"
            },
            {
                "value": "grid",
                "text": I18n.tr("Grid", "view layout option"),
                "icon": "grid_view"
            },
            {
                "value": "compact",
                "text": I18n.tr("Compact", "view layout option"),
                "icon": "view_headline"
            }
        ];
    }

    function lineLabel(line) {
        switch (line) {
        case "artist":
            return I18n.tr("Artist", "track list column");
        case "album":
            return I18n.tr("Album", "an album: page label, list column, ReplayGain mode");
        case "year":
            return I18n.tr("Year", "view info line");
        case "genre":
            return I18n.tr("Genre", "view info line");
        case "trackCount":
            return I18n.tr("Track count", "view info line");
        case "albumCount":
            return I18n.tr("Album count", "view info line");
        case "duration":
            return I18n.tr("Length", "track list column and sort key: how long a track is");
        case "library":
            return I18n.tr("Source", "track list column");
        case "libraries":
            return I18n.tr("Sources", "the music sources: page, settings tab, section, Library tab, folder path");
        case "rating":
            return I18n.tr("Rating", "view info line");
        case "playCount":
            return I18n.tr("Plays", "view info line and sort key");
        case "favorite":
            return I18n.tr("Favorite", "view info line");
        case "composer":
            return I18n.tr("Composer", "view info line and sort key");
        case "format":
            return I18n.tr("Format", "details field: codec or file type");
        case "bitrate":
            return I18n.tr("Bitrate", "view info line and sort key");
        case "added":
            return I18n.tr("Date added", "sort key");
        }
        return line;
    }

    function templateFieldLabel(field) {
        switch (field) {
        case "title":
            return sortLabel("title");
        case "artist":
            return lineLabel("artist");
        case "artists":
            return elementLabel("artists");
        case "album":
            return lineLabel("album");
        case "albumartist":
            return I18n.tr("Album artist", "details field");
        case "composer":
        case "genre":
        case "year":
        case "duration":
        case "rating":
        case "library":
        case "format":
        case "bitrate":
        case "added":
            return lineLabel(field);
        case "tracknumber":
            return I18n.tr("Track number", "template field");
        case "discnumber":
            return I18n.tr("Disc number", "template field");
        case "playcount":
            return lineLabel("playCount");
        }
        return field;
    }

    function sortLabel(key) {
        switch (key) {
        case "albumArtist":
            return templateFieldLabel("albumartist");
        case "title":
            return I18n.tr("Title", "track list column");
        case "name":
            return I18n.tr("Name", "a name: field label, sort key");
        case "lastPlayed":
            return I18n.tr("Last played", "sort key");
        case "position":
            return I18n.tr("Playlist order", "sort key: the order a playlist keeps");
        case "order":
            return I18n.tr("Number", "sort key: favorite tracks in their numbered order");
        case "random":
            return I18n.tr("Random", "sort key: a new order each time the page opens");
        }
        return lineLabel(key);
    }

    function groupLabel(key) {
        switch (key) {
        case "":
            return I18n.tr("None", "group by choice: no grouping");
        case "initial":
            return I18n.tr("First letter", "group by choice: the first letter of the name");
        }
        return lineLabel(key);
    }

    function limitLabel(limit) {
        return limit > 0 ? I18n.tr("First %1", "limit choice on a custom page: keeps the first N items").arg(limit) : I18n.tr("No limit", "limit choice on a custom page: keeps every item");
    }

    readonly property var pageIcons: [
        {
            "value": "bookmark",
            "label": I18n.tr("Bookmark", "custom page icon choice")
        },
        {
            "value": "favorite",
            "label": I18n.tr("Heart", "custom page icon choice")
        },
        {
            "value": "star",
            "label": I18n.tr("Star", "custom page icon choice")
        },
        {
            "value": "music_note",
            "label": I18n.tr("Music note", "custom page icon choice")
        },
        {
            "value": "album",
            "label": I18n.tr("Record", "custom page icon choice")
        },
        {
            "value": "headphones",
            "label": I18n.tr("Headphones", "custom page icon choice")
        },
        {
            "value": "mic",
            "label": I18n.tr("Microphone", "custom page icon choice")
        },
        {
            "value": "trending_up",
            "label": I18n.tr("Trending", "custom page icon choice")
        },
        {
            "value": "bolt",
            "label": I18n.tr("Lightning", "custom page icon choice")
        },
        {
            "value": "bedtime",
            "label": I18n.tr("Moon", "custom page icon choice")
        }
    ]

    function pageKindLabel(kind) {
        switch (kind) {
        case "queue":
            return I18n.tr("Queue", "the play queue: panel, toggle");
        }
        return pageLabel(kind);
    }

    function pageKindIcon(kind) {
        switch (kind) {
        case "queue":
            return "queue_music";
        }
        return pageIcon(kind);
    }

    function shelfSourceLabel(type) {
        switch (type) {
        case "search":
            return I18n.tr("Search field", "home shelf: the large search field");
        case "continue":
            return I18n.tr("Continue listening", "home shelf with the last queue");
        case "favoriteTracks":
            return I18n.tr("Favorites", "favorite tracks: page, cache mode, library feature");
        case "recentTracks":
            return pageLabel("history");
        case "statistics":
            return pageLabel("stats");
        case "recentlyAdded":
            return I18n.tr("Recently added", "home shelf of newly indexed albums");
        case "mostPlayed":
            return I18n.tr("Most played", "home shelf and page of the most played tracks");
        case "favoriteAlbums":
            return I18n.tr("Favorite albums", "home shelf");
        case "speedDial":
            return I18n.tr("Speed dial", "home shelf of shuffle and pinned entries");
        case "genreChips":
            return typeLabel("genres");
        case "playlists":
            return I18n.tr("Playlists", "playlists: page, section, library feature");
        case "playlist":
            return I18n.tr("Playlist", "home shelf source kind");
        case "library":
            return I18n.tr("Source", "track list column");
        case "view":
            return I18n.tr("Custom page", "a custom page: page label, playback context");
        case "artist":
            return I18n.tr("Artist", "track list column");
        case "recommendation":
            return onlineName(OnlineCatalogService.recommendationLibraries);
        case "serviceShelf":
            return onlineName(OnlineCatalogService.homeShelfLibraries);
        case "suggested":
            return I18n.tr("Recommendations", "home shelf kind: the app's own suggestions");
        case "keepListening":
            return I18n.tr("Jump back in", "home shelf: albums and playlists that were started and not finished");
        case "because":
            return I18n.tr("More like a recent favorite", "home shelf, before it names what it is similar to");
        case "forgotten":
            return I18n.tr("Forgotten favorites", "home shelf: favorites not played for a long time");
        case "timeOfDay":
            return I18n.tr("For this time of day", "home shelf: what is often played at this hour");
        case "weekly":
            return I18n.tr("Weekly mix", "home shelf: a mix that changes every week");
        case "newReleases":
        case "new-from-artists":
            return I18n.tr("New from followed artists", "home shelf of an online library: new releases of followed artists");
        case "feed":
            return I18n.tr("%1 home", "home shelf with everything on an online service's page, %1 is the service").arg(OnlineCatalogService.sessionKinds[0]?.defaultName ?? onlineName(OnlineCatalogService.homeShelfLibraries));
        case "mixes":
            return I18n.tr("Mixes for you", "home shelf of an online library: personal mixes");
        case "discover":
            return I18n.tr("Discover", "home shelf and library page section: an online library's suggestions of new music");
        case "new-releases":
            return I18n.tr("New releases", "library page shelf of an online library: recently released albums");
        case "trending":
            return I18n.tr("Trending", "library page shelf of an online library: the songs on the rise");
        }
        return type;
    }

    // the fixed name of a kind of shelf from a service's start page, "" for one this version doesn't know
    function feedKindName(kind) {
        switch (kind) {
        case "quick-picks":
            return I18n.tr("Quick picks", "name of a kind of home shelf an online service sends");
        case "listen-again":
            return I18n.tr("Listen again", "name of a kind of home shelf an online service sends");
        case "keep-listening":
            return I18n.tr("Keep listening", "name of a kind of home shelf an online service sends");
        case "song-mixes":
            return I18n.tr("Song mixes", "name of a kind of home shelf an online service sends");
        case "your-daily-discover":
            return I18n.tr("Your daily discover", "name of a kind of home shelf an online service sends");
        case "trending-songs-for-you":
            return I18n.tr("Trending songs for you", "name of a kind of home shelf an online service sends");
        case "albums-for-you":
            return I18n.tr("Albums for you", "name of a kind of home shelf an online service sends");
        case "FEmusic_new_releases_albums":
            return I18n.tr("New releases", "name of a kind of home shelf an online service sends");
        case "forgotten-favorites":
            return I18n.tr("Forgotten favorites", "name of a kind of home shelf an online service sends");
        case "long-listens":
            return I18n.tr("Long listens", "name of a kind of home shelf an online service sends");
        case "covers-and-remixes":
            return I18n.tr("Covers and remixes", "name of a kind of home shelf an online service sends");
        case "from-the-community":
            return I18n.tr("From the community", "name of a kind of home shelf an online service sends");
        case "recaps":
            return I18n.tr("Recaps", "name of a kind of home shelf an online service sends");
        case "today-s-biggest-hits":
            return I18n.tr("Today's biggest hits", "name of a kind of home shelf an online service sends");
        case "throwback":
            return I18n.tr("Throwback", "name of a kind of home shelf an online service sends");
        case "because":
            return I18n.tr("Because you listened to…", "name of a kind of home shelf an online service sends");
        case "similar":
            return I18n.tr("Similar to…", "name of a kind of home shelf an online service sends");
        case "more-from":
            return I18n.tr("More from…", "name of a kind of home shelf an online service sends");
        case "artist":
            return I18n.tr("Artist spotlight", "name of a kind of home shelf an online service sends");
        }
        return "";
    }

    function pageLabel(page) {
        switch (page) {
        case "home":
            return I18n.tr("Home", "navigation destination");
        case "history":
            return I18n.tr("History", "navigation destination");
        case "stats":
            return I18n.tr("Statistics", "navigation destination: plays per day, top artists and genres");
        case "favorites":
            return I18n.tr("Favorites", "favorite tracks: page, cache mode, library feature");
        case "mostPlayed":
            return I18n.tr("Most played", "home shelf and page of the most played tracks");
        case "search":
            return I18n.tr("Search", "navigation destination");
        case "explore":
            return I18n.tr("Explore", "navigation destination: charts, new releases, moods and genres of an online library");
        case "collection":
            return I18n.tr("Library", "navigation destination: tracks, albums, artists and playlists in tabs");
        }
        return typeLabel(page);
    }

    function pageIcon(page) {
        switch (page) {
        case "home":
            return "home";
        case "albums":
            return "album";
        case "artists":
            return "artist";
        case "tracks":
            return "music_note";
        case "playlists":
            return "queue_music";
        case "genres":
            return "category";
        case "history":
            return "history";
        case "stats":
            return "insights";
        case "favorites":
            return "favorite";
        case "mostPlayed":
            return "trending_up";
        case "search":
            return "search";
        case "explore":
            return "explore";
        case "collection":
            return "library_music";
        }
        return "circle";
    }

    // a server playlist shows a cloud, a local one the playlist icon
    function playlistIcon(playlist) {
        return playlist?.kind === "server" ? "cloud" : "queue_music";
    }

    function navStyleLabel(style) {
        switch (style) {
        case "auto":
            return I18n.tr("Automatic", "option picked automatically");
        case "rail":
            return I18n.tr("Rail", "navigation style option");
        case "bar":
            return I18n.tr("Bar", "navigation style option");
        }
        return style;
    }

    // protocol: of a cast device
    function deviceIcon(kind, protocol) {
        switch (kind) {
        case "usb":
            return "usb";
        case "hdmi":
            return "tv";
        case "bluetooth":
            return "bluetooth";
        case "headset":
            return "headphones";
        case "cast":
            return protocol === "sonos" || protocol === "dlna" ? "speaker" : "cast";
        }
        return "speaker";
    }

    // an option's value: sizes, shelf layouts and columns
    function optionLabel(value) {
        switch (value) {
        case "s":
            return I18n.tr("Small", "size option");
        case "m":
            return I18n.tr("Medium", "size option");
        case "l":
            return I18n.tr("Large", "size option");
        case "carousel":
            return I18n.tr("Carousel", "home shelf layout option");
        case "lead":
            return I18n.tr("Lead tile", "home shelf layout option");
        case "ranked":
            return I18n.tr("Ranked list", "home shelf layout option");
        case "grid":
            return I18n.tr("Grid", "view layout option");
        case "list":
            return I18n.tr("List", "view layout option");
        case "one":
            return I18n.tr("One", "home shelf columns option");
        case "auto":
            return I18n.tr("Auto", "home shelf columns option");
        }
        return value;
    }

    function elementLabel(type) {
        switch (type) {
        case "artists":
            return I18n.tr("Artists", "navigation destination");
        case "playingFrom":
            return I18n.tr("Playing from", "now playing: label before where the queue came from");
        case "favorite":
            return I18n.tr("Favorite", "view info line");
        case "shuffle":
            return I18n.tr("Shuffle", "button or mode that plays in random order");
        case "previous":
            return I18n.tr("Previous", "transport button");
        case "next":
            return I18n.tr("Next", "transport button");
        case "repeat":
            return I18n.tr("Repeat", "now playing element");
        case "volume":
            return I18n.tr("Volume", "audio volume: settings section, slider");
        case "queue":
            return I18n.tr("Queue", "the play queue: panel, toggle");
        case "lyrics":
            return I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab");
        case "device":
            return I18n.tr("Playback device", "playback device: settings tab, button, dialog");
        case "sleep":
            return I18n.tr("Sleep timer", "now playing button");
        case "speed":
            return I18n.tr("Playback speed", "now playing button");
        case "addToPlaylist":
            return I18n.tr("Add to playlist", "track row action");
        case "goToAlbum":
            return I18n.tr("Go to album", "track menu action");
        case "goToArtist":
            return I18n.tr("Go to artist", "track menu action");
        case "details":
            return I18n.tr("Details", "menu action that shows everything known about a track or album");
        }
        return type;
    }

    function elementIcon(type) {
        switch (type) {
        case "artists":
            return "person";
        case "playingFrom":
            return "queue_music";
        case "favorite":
            return "favorite";
        case "shuffle":
            return "shuffle";
        case "previous":
            return "skip_previous";
        case "next":
            return "skip_next";
        case "repeat":
            return "repeat";
        case "volume":
            return "volume_up";
        case "queue":
            return "queue_music";
        case "lyrics":
            return "lyrics";
        case "device":
            return "speaker";
        case "sleep":
            return "bedtime";
        case "speed":
            return "speed";
        case "addToPlaylist":
            return "playlist_add";
        case "goToAlbum":
            return "album";
        case "goToArtist":
            return "artist";
        case "details":
            return "info";
        }
        return "circle";
    }

    // the menu actions of rows and tiles
    function actionLabel(id) {
        switch (id) {
        case "play":
            return I18n.tr("Play", "button that starts playback");
        case "shuffle":
            return I18n.tr("Shuffle", "button or mode that plays in random order");
        case "playNext":
            return I18n.tr("Play next", "track row action");
        case "playAfter":
            return I18n.tr("Play next", "track row action");
        case "stopAfter":
            return I18n.tr("Stop after this track", "queue row action");
        case "addToQueue":
            return I18n.tr("Add to queue", "track row action");
        case "addToPlaylist":
            return I18n.tr("Add to playlist…", "track menu action");
        case "favorite":
            return I18n.tr("Favorite", "view info line");
        case "goToAlbum":
            return I18n.tr("Go to album", "track menu action");
        case "goToArtist":
            return I18n.tr("Go to artist", "track menu action");
        case "details":
            return I18n.tr("Details", "menu action that shows everything known about a track or album");
        case "rate":
            return I18n.tr("Rate…", "track menu action that opens the star choices");
        case "showInFolder":
            return I18n.tr("Show in folder", "track menu action that selects the file in the file manager");
        case "removeFromPlaylist":
            return I18n.tr("Remove from playlist", "playlist track action");
        case "removeFromQueue":
            return I18n.tr("Remove from queue", "queue row action");
        case "keepOffline":
        case "keepTrack":
            return I18n.tr("Add to cache", "toggle that caches an item's tracks for offline play");
        case "hide":
            return I18n.tr("Block song", "track menu action: never play or suggest this song by itself");
        case "rename":
            return I18n.tr("Rename", "menu action that renames an item");
        case "duplicate":
            return I18n.tr("Duplicate", "playlist menu action");
        case "export":
            return I18n.tr("Export…", "playlist menu action");
        case "addToHome":
            return I18n.tr("Add to home", "page header action adding a home shelf");
        case "pin":
            return I18n.tr("Pin to navigation", "pin button");
        case "delete":
            return I18n.tr("Delete", "confirm button that deletes an item");
        }
        return id;
    }

    function actionIcon(id) {
        switch (id) {
        case "play":
            return "play_arrow";
        case "shuffle":
            return "shuffle";
        case "playNext":
        case "playAfter":
            return "playlist_play";
        case "stopAfter":
            return "stop_circle";
        case "addToQueue":
            return "low_priority";
        case "favorite":
            return "favorite";
        case "rate":
            return "star";
        case "showInFolder":
            return "folder_open";
        case "removeFromPlaylist":
        case "removeFromQueue":
            return "remove_circle_outline";
        case "keepOffline":
        case "keepTrack":
            return "download_for_offline";
        case "hide":
            return "block";
        case "rename":
            return "edit";
        case "duplicate":
            return "content_copy";
        case "export":
            return "file_export";
        case "addToHome":
            return "add_home";
        case "pin":
            return "push_pin";
        case "delete":
            return "delete";
        }
        return elementIcon(id);
    }
}
