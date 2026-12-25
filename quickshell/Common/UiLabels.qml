pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "Layouts.js" as Layouts

// The words and icons for what UiConfig offers, which extends this so callers reach both under one name.
Singleton {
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
            return I18n.tr("Library", "track list column");
        case "libraries":
            return I18n.tr("Libraries", "the music libraries: page, settings tab, section");
        case "rating":
            return I18n.tr("Rating", "view info line");
        case "playCount":
            return I18n.tr("Plays", "view info line and sort key");
        case "favorite":
            return I18n.tr("Favorite", "view info line");
        case "custom":
            return I18n.tr("Custom text", "view info line built from a template");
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
        case "playingfrom":
            return elementLabel("playingFrom");
        }
        return field;
    }

    // A column's name: a custom column's own title when it has one.
    function lineName(line, lineOptions) {
        if (!Layouts.isCustomLine(line))
            return lineLabel(line);
        const o = lineOptions?.[line];
        if ((o?.title ?? "") !== "")
            return o.title;
        const t = o?.template ?? "";
        return t === "" ? lineLabel("custom") : t.length > 24 ? t.slice(0, 24) + "…" : t;
    }

    function sortLabel(key, lineOptions) {
        if (Layouts.isCustomLine(key))
            return lineName(key, lineOptions);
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
            return I18n.tr("Library", "track list column");
        case "view":
            return I18n.tr("Custom page", "a custom page: page label, playback context");
        case "artist":
            return I18n.tr("Artist", "track list column");
        case "recommendation":
            return I18n.tr("Recommended", "home shelf of suggestions from an online library");
        case "serviceShelf":
            return onlineName(OnlineCatalogService.homeShelfLibraries);
        case "suggested":
            return I18n.tr("Recommendations", "home shelf kind: the app's own suggestions");
        case "keepListening":
            return I18n.tr("Keep listening", "home shelf: albums and playlists that were started and not finished");
        case "because":
            return I18n.tr("More like recent plays", "home shelf, before it names what it is similar to");
        case "forgotten":
            return I18n.tr("Forgotten favorites", "home shelf: favorites not played for a long time");
        case "timeOfDay":
            return I18n.tr("For this time of day", "home shelf: what is often played at this hour");
        case "weekly":
            return I18n.tr("Weekly mix", "home shelf: a mix that changes every week");
        case "newReleases":
        case "new-from-artists":
            return I18n.tr("New from followed artists", "home shelf of an online library: new releases of followed artists");
        case "mixes":
            return I18n.tr("Mixes for you", "home shelf of an online library: personal mixes");
        case "discover":
            return I18n.tr("Discover", "home shelf and library page section: an online library's suggestions of new music");
        }
        return type;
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

    function deviceIcon(kind) {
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
            return "cast";
        }
        return "speaker";
    }

    function zoneText(zone) {
        switch (zone) {
        case "across":
            return I18n.tr("Across the top", "now playing zone: a line the bar's full width above its row");
        case "left":
            return I18n.tr("Left", "now playing zone");
        case "right":
            return I18n.tr("Right", "now playing zone");
        case "controls":
            return I18n.tr("Transport row", "now playing zone");
        case "seekAbove":
            return I18n.tr("Above the seekbar", "now playing zone");
        case "seekBelow":
            return I18n.tr("Below the seekbar", "now playing zone");
        case "seek":
            return I18n.tr("Seekbar row", "now playing zone");
        case "shelves":
            return I18n.tr("Shelves", "home zone");
        case "trailing":
            return I18n.tr("End of row", "row actions zone");
        case "hover":
            return I18n.tr("On hover", "row actions zone");
        case "menu":
            return I18n.tr("⋮ menu", "row actions zone");
        case "context":
            return I18n.tr("Right-click menu", "row actions zone");
        }
        return zone;
    }

    // an element option's value: sizes, shelf layouts and columns
    function optionLabel(value) {
        switch (value) {
        case "xl":
            return I18n.tr("Largest", "size option");
        case "s":
            return I18n.tr("Small", "size option");
        case "m":
            return I18n.tr("Medium", "size option");
        case "l":
            return I18n.tr("Large", "size option");
        case "fill":
            return I18n.tr("Fill", "spacer size option");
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
        case "cover":
            return I18n.tr("Cover", "now playing element");
        case "title":
            return I18n.tr("Title", "track list column");
        case "artists":
            return I18n.tr("Artists", "navigation destination");
        case "album":
            return I18n.tr("Album", "an album: page label, list column, ReplayGain mode");
        case "text":
            return I18n.tr("Text", "now playing element: a line built from track fields");
        case "lyricLine":
            return I18n.tr("Lyric line", "now playing bar element: the sung line of the lyrics");
        case "libraryBadge":
            return I18n.tr("Library badge", "now playing element");
        case "playingFrom":
            return I18n.tr("Playing from", "now playing: label before where the queue came from");
        case "castTarget":
            return I18n.tr("Playing on", "now playing element: the cast device while casting");
        case "expand":
            return I18n.tr("Open now playing", "now playing bar button");
        case "favorite":
            return I18n.tr("Favorite", "view info line");
        case "rating":
            return I18n.tr("Rating", "view info line");
        case "shuffle":
            return I18n.tr("Shuffle", "button or mode that plays in random order");
        case "previous":
            return I18n.tr("Previous", "transport button");
        case "playPause":
            return I18n.tr("Play/pause", "now playing element");
        case "next":
            return I18n.tr("Next", "transport button");
        case "repeat":
            return I18n.tr("Repeat", "now playing element");
        case "elapsed":
            return I18n.tr("Elapsed time", "now playing element");
        case "seekbar":
            return I18n.tr("Seekbar", "bar setting");
        case "duration":
            return I18n.tr("Length", "now playing element: how long the track is");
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
            return I18n.tr("Add to playlist…", "track menu action");
        case "goToAlbum":
            return I18n.tr("Go to album", "track menu action");
        case "goToArtist":
            return I18n.tr("Go to artist", "track menu action");
        case "details":
            return I18n.tr("Details", "menu action that shows everything known about a track or album");
        case "spacer":
            return I18n.tr("Spacer", "layout element: empty space");
        case "divider":
            return I18n.tr("Divider", "layout element: a separating line");
        }
        return type;
    }

    function elementIcon(type) {
        switch (type) {
        case "cover":
            return "image";
        case "title":
            return "title";
        case "artists":
            return "person";
        case "album":
            return "album";
        case "text":
            return "text_fields";
        case "lyricLine":
            return "lyrics";
        case "libraryBadge":
            return "library_music";
        case "playingFrom":
            return "queue_music";
        case "castTarget":
            return "cast";
        case "expand":
            return "open_in_full";
        case "favorite":
            return "favorite";
        case "rating":
            return "star";
        case "shuffle":
            return "shuffle";
        case "previous":
            return "skip_previous";
        case "playPause":
            return "play_pause";
        case "next":
            return "skip_next";
        case "repeat":
            return "repeat";
        case "elapsed":
            return "timer";
        case "seekbar":
            return "linear_scale";
        case "duration":
            return "schedule";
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
        case "spacer":
            return "space_bar";
        case "divider":
            return "horizontal_rule";
        }
        return "circle";
    }

    // type: the media type, for the actions whose words differ by type
    function actionLabel(type, id) {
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
        case "rating":
            return I18n.tr("Rating", "view info line");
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
        case "remove":
        case "removeFromQueue":
            return I18n.tr("Remove from queue", "queue row action");
        case "keepOffline":
        case "keepTrack":
            return I18n.tr("Add to cache", "toggle that caches an item's tracks for offline play");
        case "hide":
            return I18n.tr("Hide", "track menu action that keeps an online song out of recommendations and searches");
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
        case "library":
            return I18n.tr("Library", "track list column");
        case "cloud":
            return I18n.tr("Server status", "row element: the cloud icon of a track from a server");
        case "duration":
            return I18n.tr("Length", "track list column and sort key: how long a track is");
        case "addedByYou":
            return I18n.tr("Added to the queue", "row element: the mark on queue rows for tracks added by you or automatically");
        case "more":
            return I18n.tr("More", "track row menu button");
        case "spacer":
        case "divider":
            return elementLabel(id);
        }
        return id;
    }

    function actionIcon(type, id) {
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
        case "rating":
        case "rate":
            return "star";
        case "showInFolder":
            return "folder_open";
        case "removeFromPlaylist":
        case "removeFromQueue":
        case "remove":
            return "remove_circle_outline";
        case "keepOffline":
        case "keepTrack":
            return "download_for_offline";
        case "hide":
            return "visibility_off";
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
        case "library":
            return "library_music";
        case "cloud":
            return "cloud";
        case "duration":
            return "schedule";
        case "addedByYou":
            return "playlist_add";
        case "more":
            return "more_vert";
        }
        return elementIcon(id);
    }
}
