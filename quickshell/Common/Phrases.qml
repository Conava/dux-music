pragma Singleton

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "Format.js" as Format

// Shared wording: joins, counts with their singular form, and the library and device lines several views show.
// A count has a "1 …" term and a "%1 …" term, like the shell's I18n.duration.
Singleton {
    // a browser id from the daemon ("zen", "chrome", ...) as its product name
    function browserName(id) {
        const names = {
            "firefox": "Firefox",
            "zen": "Zen",
            "librewolf": "LibreWolf",
            "floorp": "Floorp",
            "waterfox": "Waterfox",
            "chromium": "Chromium",
            "ungoogled-chromium": "Ungoogled Chromium",
            "chrome": "Chrome",
            "brave": "Brave",
            "brave-origin": "Brave Origin",
            "edge": "Edge",
            "vivaldi": "Vivaldi",
            "opera": "Opera",
            "opera-gx": "Opera GX",
            "helium": "Helium"
        };
        return names[id] ?? id.charAt(0).toUpperCase() + id.slice(1);
    }

    // a browser as installed from "system", "flathub" or "snap"
    function browserInstall(id, source) {
        const name = browserName(id);
        switch (source) {
        case "flathub":
            return I18n.tr("%1 (Flathub)", "browser installed from Flathub, %1 is its name").arg(name);
        case "snap":
            return I18n.tr("%1 (Snap)", "browser installed as a Snap, %1 is its name").arg(name);
        }
        return name;
    }

    function repeatState(mode) {
        switch (mode) {
        case "all":
            return I18n.tr("Repeat all", "transport button state");
        case "one":
            return I18n.tr("Repeat one", "transport button state");
        }
        return I18n.tr("Repeat off", "transport button state");
    }

    // Short date and date with time in the locale's format; the C locale prints digits without separators, so it gets ISO order.
    function shortDate(date) {
        return I18n.locale.name === "C" ? Qt.formatDate(date, "yyyy-MM-dd") : date.toLocaleDateString(I18n.locale, Locale.ShortFormat);
    }

    function shortDateTime(date) {
        return I18n.locale.name === "C" ? Qt.formatDateTime(date, "yyyy-MM-dd HH:mm") : date.toLocaleString(I18n.locale, Locale.ShortFormat);
    }

    function join(first, second) {
        return I18n.tr("%1 · %2", "two facts joined by a dot").arg(first).arg(second);
    }

    // joins the non-empty parts
    function joinAll(parts) {
        const kept = parts.filter(p => p !== "" && p !== undefined && p !== null);
        return kept.length > 0 ? kept.reduce((all, part) => join(all, part)) : "";
    }

    // why the app suggests an item, "" for one it doesn't say or the shelf's title says already
    function suggestionReason(suggestion) {
        switch (suggestion?.quiet ? "" : suggestion?.reason) {
        case "similar":
            return suggestion.seedName ? I18n.tr("Similar to %1", "why an item is suggested, %1 is an artist or a track").arg(suggestion.seedName) : I18n.tr("Similar", "why an item is suggested: it is like what the shelf is named after");
        case "because":
            return I18n.tr("Similar", "why an item is suggested: it is like what the shelf is named after");
        case "new":
            return I18n.tr("New release", "why an item is suggested");
        case "forgotten":
            return I18n.tr("Not played lately", "why an item is suggested");
        case "continue":
            return I18n.tr("Played lately", "why an item is suggested");
        case "time":
            return I18n.tr("Often played at this time", "why an item is suggested");
        case "fresh":
            return I18n.tr("Not played yet", "why an item is suggested");
        }
        return "";
    }

    // an accessible name: a title and its detail
    function named(title, detail) {
        return detail ? I18n.tr("%1, %2", "accessible name: a title and its detail").arg(title).arg(detail) : title;
    }

    // a cover's kind (Catalog.coverKind) as a word for an accessible name; an artist or genre says nothing
    function coverKind(kind) {
        switch (kind) {
        case "track":
            return I18n.tr("Track", "kind of item, in an accessible name");
        case "single":
            return I18n.tr("Single", "kind of item, in an accessible name");
        case "album":
            return I18n.tr("Album", "kind of item, in an accessible name");
        case "playlist":
            return I18n.tr("Playlist", "kind of item, in an accessible name");
        }
        return "";
    }

    function tracks(n) {
        return n === 1 ? I18n.tr("1 track", "track count, singular") : I18n.tr("%1 tracks", "track count, plural").arg(n);
    }

    function folders(n) {
        return n === 1 ? I18n.tr("1 folder", "folder count, singular") : I18n.tr("%1 folders", "folder count, plural").arg(n);
    }

    function favorites(n) {
        return n === 1 ? I18n.tr("1 favorite", "favorite count, singular") : I18n.tr("%1 favorites", "favorite count, plural").arg(n);
    }

    // what removing a library takes with it
    function removeLibrary(library) {
        if (!library)
            return "";
        if (library.kind === "local")
            return I18n.tr("This will remove the folders from Dux Music and delete the favorites and ratings of their tracks. The music files are not deleted.", "remove local library confirmation");
        // without an account or with the sync off, the hearts exist nowhere else
        if (library.anonymous === true)
            return I18n.tr("This will remove the source, its cached tracks and all favorites that exist only in Dux Music.", "remove confirmation of a source used without an account");
        if (library.syncFavorites === false)
            return I18n.tr("This will remove the server, its login, its cached tracks and all favorites that exist only in Dux Music. Nothing is deleted on the server.", "remove server library confirmation when favorites aren't synced");
        return I18n.tr("This will remove the server, its login and its cached tracks from Dux Music. Nothing is deleted on the server.", "remove server library confirmation");
    }

    // what a confirmed sync would clear, {tracks, favorites}
    function clearWhat(ask) {
        if (ask.tracks > 0 && ask.favorites > 0)
            return I18n.tr("%1 and %2", "two counts joined").arg(tracks(ask.tracks)).arg(favorites(ask.favorites));
        return ask.tracks > 0 ? tracks(ask.tracks) : favorites(ask.favorites);
    }

    function upNext(n) {
        return n === 1 ? I18n.tr("1 up next", "queue: one track after the current one") : I18n.tr("%1 up next", "queue: tracks after the current one").arg(n);
    }

    function albums(n) {
        return n === 1 ? I18n.tr("1 album", "album count, singular") : I18n.tr("%1 albums", "album count, plural").arg(n);
    }

    function artists(n) {
        return n === 1 ? I18n.tr("1 artist", "artist count, singular") : I18n.tr("%1 artists", "artist count, plural").arg(n);
    }

    function playlists(n) {
        return n === 1 ? I18n.tr("1 playlist", "playlist count, singular") : I18n.tr("%1 playlists", "playlist count, plural").arg(n);
    }

    function genres(n) {
        return n === 1 ? I18n.tr("1 genre", "genre count, singular") : I18n.tr("%1 genres", "genre count, plural").arg(n);
    }

    // the count for a list of one type
    function count(type, n) {
        switch (type) {
        case "albums":
            return albums(n);
        case "artists":
            return artists(n);
        case "playlists":
            return playlists(n);
        case "genres":
            return genres(n);
        }
        return tracks(n);
    }

    function plays(n) {
        return n === 1 ? I18n.tr("1 play", "play count, singular") : I18n.tr("%1 plays", "play count, plural").arg(n);
    }

    // an online service's rounded count: "999", "1.2K", "12K", "7.2M", "1.2B"; "" for 0 (the count is unknown)
    function compactCount(n) {
        const c = Format.compactCount(n);
        if (!c)
            return "";
        const text = c.value.toLocaleString(I18n.locale, "f", c.value % 1 === 0 ? 0 : 1);
        switch (c.unit) {
        case 1:
            return I18n.tr("%1K", "compact count: thousands, as in 1.2K").arg(text);
        case 2:
            return I18n.tr("%1M", "compact count: millions, as in 7.2M").arg(text);
        case 3:
            return I18n.tr("%1B", "compact count: billions, as in 1.2B").arg(text);
        }
        return text;
    }

    function subscribers(n) {
        if (n === 1)
            return I18n.tr("1 subscriber", "subscriber count of an artist, singular");
        const count = compactCount(n);
        return count !== "" ? I18n.tr("%1 subscribers", "subscriber count of an artist, plural, %1 is a rounded count").arg(count) : "";
    }

    // an online service's play count, rounded; plays() gives an exact one
    function compactPlays(n) {
        if (n === 1)
            return plays(n);
        const count = compactCount(n);
        return count !== "" ? I18n.tr("%1 plays", "play count, plural").arg(count) : "";
    }

    function selected(n) {
        return n === 1 ? I18n.tr("1 selected", "selection count, singular") : I18n.tr("%1 selected", "selection count, plural").arg(n);
    }

    // a download's or the offline storage's size: "412 MB", "1.6 GB"
    function size(bytes) {
        return bytes >= 1e9 ? I18n.tr("%1 GB", "file size").arg((bytes / 1e9).toFixed(1)) : I18n.tr("%1 MB", "file size").arg(Math.round(bytes / 1e6));
    }

    // An offline rule's name. ref: "library:id" of its playlist, album or artist (":id" for a local playlist); fallback
    // is shown while the item isn't loaded: its last known name, else its id.
    function offlineRule(kind, ref, fallback) {
        switch (kind) {
        case "everything":
            return I18n.tr("Everything", "offline rule: the whole library");
        case "favorites":
            return I18n.tr("Favorites", "favorite tracks: page, cache mode, library feature");
        case "played":
            return I18n.tr("Recently played", "offline rule: the tracks you played last");
        case "mostPlayed":
            return I18n.tr("Most played", "home shelf and page of the most played tracks");
        case "playlist":
            return join(I18n.tr("Playlist", "home shelf source kind"), PlaylistService.playlist(ref)?.name ?? fallback);
        case "album":
            return join(I18n.tr("Album", "an album: page label, list column, ReplayGain mode"), CatalogService.album(ref)?.title ?? fallback);
        case "artist":
            return join(I18n.tr("Artist", "track list column"), CatalogService.artist(ref)?.name ?? fallback);
        }
        return kind;
    }

    function componentName(id) {
        switch (id) {
        case "ffmpeg":
            return "FFmpeg";
        case "pipewire":
            return "PipeWire";
        case "wpctl":
            return "WirePlumber (wpctl)";
        case "yt-dlp":
            return "yt-dlp";
        case "dux-shell":
            return "Dux Shell";
        case "keyring":
            return I18n.tr("System keyring", "about page component: the Secret Service that stores passwords");
        }
        return id;
    }

    // what a component is for, or what is unavailable without it
    function componentText(c) {
        const ok = c.status === "ok";
        if (c.status === "restart")
            return I18n.tr("Installed. Restart Dux Music to use it.", "about page: a component was installed after the player started");
        switch (c.id) {
        case "mpv":
            if (c.status === "tooOld")
                return I18n.tr("Version %1 is too old. Requires %2 or newer.", "about page: the installed mpv can't be used").arg(c.version).arg(c.minVersion);
            if (c.status === "failed")
                return I18n.tr("Installed, but doesn't start. The built-in player is used, with fewer formats.", "about page: mpv is installed but broken");
            return ok ? I18n.tr("Audio playback", "about page credit") : I18n.tr("Not installed. The built-in player is used, with fewer formats.", "about page: mpv is missing");
        case "ffmpeg":
            return ok ? I18n.tr("Loudness and silence measurement", "about page: what ffmpeg is used for") : I18n.tr("Not installed. Loudness and silence aren't measured.", "about page: ffmpeg is missing");
        case "pipewire":
            return ok ? I18n.tr("Multiple outputs and the equalizer", "about page: what the PipeWire tools are used for") : I18n.tr("Not installed. Multiple outputs and the equalizer are unavailable.", "about page: the PipeWire tools are missing");
        case "wpctl":
            return ok ? I18n.tr("System volume", "volume controls option") : I18n.tr("Not installed. System volume is unavailable.", "about page: wpctl is missing");
        case "keyring":
            return ok ? I18n.tr("Server passwords and service keys", "about page: what the keyring is used for") : I18n.tr("Not running. Passwords and keys can't be saved.", "about page: no Secret Service is running");
        case "cast-helper":
            return ok ? I18n.tr("Casting", "about page: what cast-helper is used for") : I18n.tr("Not installed. Casting is unavailable.", "about page: cast-helper is missing");
        case "yt-dlp":
            return ok ? I18n.tr("Fallback for online streams", "about page: what yt-dlp is used for") : I18n.tr("Not installed. Some online tracks may not play.", "about page: yt-dlp is missing");
        case "dux-shell":
            return ok ? I18n.tr("Colors and style", "about page: what Dux Shell is used for") : I18n.tr("Not installed", "about page: a component is missing");
        }
        return ok ? "" : I18n.tr("Not installed", "about page: a component is missing");
    }

    function libraryLine(library) {
        if (OnlineCatalogService.sessionKinds.some(k => k.kind === library.kind)) {
            if (library.anonymous)
                return join(PlayerService.kindLabel(library.kind), I18n.tr("Without account", "state of an online library that isn't signed in"));
            return library.user ? join(PlayerService.kindLabel(library.kind), I18n.tr("Signed in as %1", "scrobbling account state, %1 is the user name").arg(library.user)) : PlayerService.kindLabel(library.kind);
        }
        if (PlayerService.isRemote(library.id))
            return join(PlayerService.kindLabel(library.kind), I18n.tr("%1 at %2", "server account: user at address").arg(library.user).arg(library.url.replace(/^https?:\/\//, "")));
        // a turned-off library's music isn't loaded, so there is nothing to count
        return joinAll([library.folders.join(", "), library.enabled ? tracks(libraryTrackCount(library.id)) : ""]);
    }

    // what needs attention; the library's page has the rest
    function libraryStatus(library) {
        if (!library.enabled)
            return "";
        if (library.error)
            return libraryError(library);
        const empty = library.noticeCodes?.find(n => n.code === "libraryEmpty");
        if (empty)
            return reason(empty.code, empty.message);
        return libraryBusy(library);
    }

    function eqPresetLabel(id) {
        switch (id) {
        case "flat":
            return I18n.tr("Flat", "equalizer preset");
        case "bass":
            return I18n.tr("Bass boost", "equalizer preset");
        case "treble":
            return I18n.tr("Treble boost", "equalizer preset");
        case "vocal":
            return I18n.tr("Vocal", "equalizer preset");
        case "rock":
            return I18n.tr("Rock", "equalizer preset");
        case "jazz":
            return I18n.tr("Jazz", "equalizer preset");
        case "classical":
            return I18n.tr("Classical", "equalizer preset");
        case "electronic":
            return I18n.tr("Electronic", "equalizer preset");
        case "pop":
            return I18n.tr("Pop", "equalizer preset");
        }
        return id;
    }

    // why the equalizer doesn't run right now; "" while it can
    function equalizerNote() {
        switch (PlayerService.equalizerState) {
        case "casting":
            return I18n.tr("The equalizer doesn't apply while casting", "equalizer state");
        case "unavailable":
            return PlayerService.devicesError !== "" ? I18n.tr("The equalizer couldn't start: %1", "equalizer state, %1 is the daemon's reason").arg(PlayerService.devicesError) : I18n.tr("Requires PipeWire (pipewire, pw-cli and pw-play)", "why several outputs and the equalizer are unavailable");
        }
        return "";
    }

    function libraryTrackCount(libraryId) {
        return PlayerService.albums.filter(a => a.library === libraryId).reduce((sum, a) => sum + a.trackCount, 0);
    }

    function libraryCounts(libraryId) {
        return join(albums(PlayerService.albums.filter(a => a.library === libraryId).length), tracks(libraryTrackCount(libraryId)));
    }

    // "" unless the library is being read
    function libraryBusy(library) {
        if (!library.scanning)
            return "";
        const progress = CatalogService.scanProgress[library.id];
        if (progress?.total > 0)
            return I18n.tr("Scanning… %1 of %2", "library row status while scanning").arg(progress.done).arg(progress.total);
        return PlayerService.isRemote(library.id) ? I18n.tr("Syncing…", "library status while a server library syncs") : I18n.tr("Scanning…", "library status while folders are read");
    }

    function isLocalOutput(device) {
        return device.kind !== "default" && device.kind !== "cast";
    }

    // the second line of a playback device row
    function deviceNote(device) {
        if (!device.available)
            return I18n.tr("Not connected", "playback device state");
        if (device.kind === "default")
            return I18n.tr("Follows the system setting", "playback device note");
        if (device.kind !== "cast")
            return "";
        if (OutputService.selectedOutputs.indexOf(device.id) >= 0)
            return OutputService.castPlaying ? I18n.tr("Playing now", "playback device note for the device being cast to") : I18n.tr("Connecting…", "playback device note");
        if (OutputService.castFailedId === device.id)
            return I18n.tr("Couldn't connect", "playback device note");
        switch (device.protocol) {
        case "sonos":
            return device.speakers > 1 ? I18n.tr("Sonos, %1 speakers", "playback device note: a group of speakers, %1 is 2 or more").arg(device.speakers) : I18n.tr("Sonos", "playback device note");
        case "dlna":
            return I18n.tr("DLNA", "playback device note");
        }
        return I18n.tr("Chromecast", "playback device note");
    }

    // why downloads and saved files wait; they go on by themselves
    function waiting(code) {
        switch (code) {
        case "botCheck":
        case "tooManyRequests":
        case "streamRefused":
        case "rateLimited":
            return I18n.tr("YouTube refused this connection", "why downloads are paused");
        case "metered":
            return I18n.tr("The connection is metered", "why downloads are paused");
        }
        return reason(code, "");
    }

    // a certificate fingerprint in groups of four, so it wraps and can be compared
    function fingerprint(hex) {
        return (hex.toUpperCase().match(/.{1,4}/g) ?? []).join(" ");
    }

    // A reason the daemon sends as a code plus English; the English is the fallback for a code this version
    // doesn't know. detail: the folder of folderMissing and folderNotFound, the library of folderInLibrary, serverAdded and kindAdded.
    function reason(code, english, detail) {
        switch (code) {
        case "serverUnreachable":
            return I18n.tr("Server unreachable", "why a server library or its tracks can't be used");
        case "rateLimited":
            return I18n.tr("The service is limiting requests. Try again later.", "why an online library's page can't load");
        case "noTracks":
            return I18n.tr("The service sent no tracks", "why a playlist of an online library can't load");
        case "streamRefused":
            return I18n.tr("Couldn't play this track", "why a track can't play");
        case "needsYtDlp":
            return I18n.tr("Couldn't play this track. Installing yt-dlp may help.", "why a track can't play");
        case "ageRestricted":
            return I18n.tr("Age-restricted tracks can't be played or downloaded.", "why a track can't play or be downloaded");
        case "botCheck":
        case "tooManyRequests":
            return I18n.tr("YouTube refused this connection. Try again later or without a VPN.", "why a track can't play");
        case "fileMissing":
            return detail ? I18n.tr("The file is missing on %1", "why a track of a server library can't play or be downloaded, %1 is the library").arg(detail) : I18n.tr("The file is missing on the server", "why a track of a server library can't play or be downloaded");
        case "libraryEmpty":
            return detail ? I18n.tr("%1 has no music right now. Its music folder may be unavailable.", "why a server library can't be used, %1 is the library").arg(detail) : I18n.tr("The server has no music right now. Its music folder may be unavailable.", "why a server library can't be used");
        case "trackUnavailable":
            return I18n.tr("This track is unavailable", "why a track can't play");
        case "noConnection":
            return I18n.tr("No connection to YouTube", "why a track can't play");
        case "timedOut":
            return I18n.tr("The server took too long to answer", "why a track can't play");
        case "accountNeeded":
            return I18n.tr("Choose an account to continue.", "sign-in step, why Add is disabled while the session holds several accounts");
        case "sessionNotFound":
            return I18n.tr("No signed-in session found", "why a browser sign-in can't be used");
        case "browserKeyUnavailable":
            return I18n.tr("Couldn't read the browser's key", "why a browser sign-in can't be used");
        case "browserUnreadable":
            return I18n.tr("Couldn't read the browser's cookies", "why a browser sign-in can't be used");
        case "noBrowser":
            return I18n.tr("Install Firefox, Chrome or another supported browser.", "why the sign-in window can't open");
        case "browserFailed":
            return I18n.tr("Couldn't open a sign-in window", "why a browser sign-in can't be used");
        case "saveFolderGone":
            return I18n.tr("The folder isn't available", "why tracks can't be downloaded to a folder: it was removed or its drive isn't mounted");
        case "saveFolderFull":
            return I18n.tr("Not enough free space", "why tracks can't be downloaded to a folder");
        case "saveFolderReadOnly":
            return I18n.tr("The folder is read-only", "why tracks can't be downloaded to a folder");
        case "saveFailed":
            return I18n.tr("Couldn't download the file", "why downloading a track to a folder failed");
        case "keepFailed":
            return I18n.tr("Couldn't cache the file", "why a track couldn't be cached");
        case "storageFull":
            return I18n.tr("Cache is full", "why tracks can't be cached");
        case "notFound":
            return I18n.tr("Not found", "why an album, playlist or artist can't be cached or downloaded");
        case "signInExpired":
            return I18n.tr("Sign-in expired. Sign in again.", "why a server library can't be used");
        case "quickConnectOff":
            return I18n.tr("Quick Connect is turned off on this server", "why Quick Connect can't sign in");
        case "keyringLocked":
            return I18n.tr("The system keyring is locked", "why a server library can't sign in");
        case "noKeyring":
            return I18n.tr("No system keyring is running", "why a server library can't sign in");
        case "openFailed":
            return I18n.tr("Couldn't open the source", "library error");
        case "folderMissing":
            if (detail)
                return I18n.tr("Folder not found: %1. It was removed or its drive isn't mounted.", "library error, %1 is the folder").arg(FilesService.label(detail));
            break;
        case "folderNotFound":
            if (detail)
                return I18n.tr("Folder not found: %1", "why a library can't be added, %1 is the folder").arg(FilesService.label(detail));
            break;
        case "folderInLibrary":
            if (detail)
                return I18n.tr("Already in %1", "why a folder can't be added, %1 is the library that holds it").arg(detail);
            break;
        case "serverAdded":
        case "kindAdded":
            if (detail)
                return I18n.tr("Already added as %1", "why a server can't be added, %1 is the library for the same account").arg(detail);
            break;
        case "foldersMissing":
            return I18n.tr("Folders not found. They were removed or their drive isn't mounted.", "library error");
        case "trackFolderMissing":
            return I18n.tr("Folder not found. It was removed or its drive isn't mounted.", "why a track can't play");
        case "needsMpv":
            return I18n.tr("Requires mpv to play this format", "why a track can't play");
        case "libraryOff":
            return I18n.tr("Source turned off or removed", "why a track can't play");
        case "outputFailed":
            return I18n.tr("Couldn't switch outputs", "playback device error");
        case "eqNoPipeWire":
            return I18n.tr("Requires PipeWire (pipewire and pw-cli)", "why the equalizer can't start");
        case "eqNoServer":
            return I18n.tr("PipeWire isn't running", "why the equalizer can't start");
        case "eqFailed":
            return I18n.tr("PipeWire filter failed to start", "why the equalizer can't start");
        case "notRegularFile":
            return I18n.tr("Not a regular file", "why ratings weren't written to a file");
        case "otherOwner":
            return I18n.tr("Owned by another user", "why ratings weren't written to a file");
        case "hardLinks":
            return I18n.tr("Has other hard links", "why ratings weren't written to a file");
        case "readOnlyFile":
            return I18n.tr("Read-only file", "why ratings weren't written to a file");
        case "readOnlyFolder":
            return I18n.tr("Read-only folder", "why ratings weren't written to a file");
        case "writeFailed":
            return I18n.tr("Couldn't write the file", "why ratings weren't written to a file");
        case "noSpace":
            return I18n.tr("Not enough free space", "why ratings weren't written to a file");
        case "listFailed":
            return I18n.tr("Couldn't read favorites and ratings from the source", "why writing ratings to files couldn't start");
        case "scanFailed":
            return I18n.tr("Couldn't scan the source", "library error");
        case "noFFmpeg":
            return I18n.tr("ffmpeg is not installed. Tracks without ReplayGain tags play without loudness correction.", "library notice");
        case "watchFailed":
            return I18n.tr("Changes on disk show only after a rescan", "library notice");
        case "tooManyFolders":
            return I18n.tr("Too many folders to watch (fs.inotify.max_user_watches); some changes show only after a rescan", "library notice");
        case "folderPolled":
            return I18n.tr("Checked for changes every 10 minutes.", "library notice for folders shared from outside the Flatpak sandbox");
        case "addressUnchecked":
            return I18n.tr("Checking the new address. Favorites and ratings are sent afterward.", "library notice while a changed server address is verified");
        case "serverReplaced":
            return I18n.tr("Another server answers at this address. Its cached tracks were removed.", "library notice after a changed address led to a different server");
        case "plainHttp":
            return I18n.tr("The connection isn't encrypted. Sign-in tokens and playback can be read on the network. Use an https address.", "library notice");
        case "passwordSignIn":
            return I18n.tr("Signs in with the password because this server doesn't accept token sign-in.", "library notice");
        case "signInRefused":
            return I18n.tr("Incorrect user name or password", "why a server connection test failed");
        case "passwordNeedsHttps":
            return I18n.tr("Signing in with the password requires an https server address", "why a server connection test failed");
        case "certificateInvalid":
        case "certificateUntrusted":
            return I18n.tr("The server's certificate isn't trusted", "why a server connection test failed");
        case "certificateChanged":
            return I18n.tr("The server's certificate changed", "why a server library can't be used");
        case "clientCertificate":
            return I18n.tr("Couldn't read the client certificate. Check the file and password.", "why a server library can't be used");
        case "otherServer":
            return I18n.tr("Another server answers at this address", "why a server library can't be used");
        case "unknownServer":
            return I18n.tr("The first address must connect once before a second one can be used.", "why a server's second address can't be used yet");
        case "badHeader":
            return I18n.tr("That header can't be added", "why an extra request header is refused");
        case "headerNeedsHttps":
            return I18n.tr("Extra headers are only sent over https.", "why a request header can't be added");
        case "addressRefused":
            return I18n.tr("The address refused the request", "why a server check failed: 401 or 403 before signing in");
        case "clientCertificateNeeded":
            return I18n.tr("The server asks for a client certificate", "why a server check failed");
        case "secondNeedsHttps":
            return I18n.tr("A second address has to use https.", "why a server's second address is refused");
        case "badAddress":
            return I18n.tr("That isn't an http(s) server address", "why a server connection test failed");
        case "credentialsInAddress":
            return I18n.tr("Enter the user name and password in their own fields, not in the server address", "why a server connection test failed");
        case "redirected":
            return I18n.tr("The server redirected to another address. Use that address instead.", "why a server connection test failed");
        case "notRecognized":
            return I18n.tr("That address isn't a server of this type", "why a server address check failed");
        case "testFailed":
            return I18n.tr("Couldn't connect to this server", "why a server connection test failed");
        case "daemonDisconnected":
            return I18n.tr("Lost the connection to the player", "why a request to the player daemon failed");
        case "daemonTimeout":
            return I18n.tr("The player didn't answer in time", "why a request to the player daemon failed");
        case "daemonOffline":
            return I18n.tr("Not connected to the player", "why a request to the player daemon failed");
        }
        return english ?? "";
    }

    // a library's error in the UI's language ("" without one)
    function libraryError(library) {
        return library ? reason(library.errorCode, library.error, library.folders?.[0]) : "";
    }
}
