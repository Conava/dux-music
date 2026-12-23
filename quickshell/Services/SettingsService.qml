pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog

// The daemon's settings and accounts: playback settings and the equalizer, lyrics providers, scrobbling,
// the offline cache, and the desktop's color scheme.
Singleton {
    id: root

    readonly property var log: Log.scoped("SettingsService")

    property var settings: ({
            "gapless": true,
            "replayGain": "track",
            "keepRunning": true,
            "speed": 1,
            "equalizer": {
                "enabled": false,
                "preset": "flat",
                "bands": [0, 0, 0, 0, 0, 0, 0, 0, 0, 0]
            },
            // "off" | "random" | "similar"
            "autoContinue": "similar",
            "crossfade": {
                "enabled": false,
                "seconds": 5
            },
            "discordPresence": false,
            // templates for the Discord card's three lines; the last is also the image's hover text
            "discordDetails": "%title%",
            "discordState": "[by %artist%]",
            "discordLargeText": "%album%",
            // what the profile shows: "name" (the app's) | "details" (first line) | "state" (second line)
            "discordStatus": "name",
            "discordCover": false,
            "discordCoverServer": false,
            "allowVolumeBoost": false,
            // "app" (mpv's own volume) | "system" (the default output's)
            "volumeTarget": "app",
            "artistInfoOnline": true,
            "showTrayIcon": true,
            "skipSilence": false,
            "prefetchOnMetered": false,
            "lyrics": true,
            "lyricsAudioTiming": true
        })
    property var eqBands: [31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000]
    property var eqPresets: ({})
    readonly property var eqPresetIds: Object.keys(eqPresets)
    // the daemon can drive the system output's volume; the status of settings.get or the player says so
    property bool systemVolume: false
    // status.ffmpeg: silence and loudness can be measured
    property bool ffmpeg: true
    // the player's status: mpv plays and can crossfade and change the speed; the built-in player can't
    property bool canCrossfade: true
    property bool canChangeSpeed: true
    property bool canRoute: true
    // the daemon's volume ceiling, 1.3 with the boost on
    readonly property real volumeMax: settings.allowVolumeBoost ? 1.3 : 1

    // [{id, name, enabled}] in priority order
    property var lyricsProviders: []
    // scrobble.status: {listenbrainz, lastfm, lastfmBuiltIn, noServerLibraries, noAccountsLibraries, queued}
    property var scrobble: ({
            "listenbrainz": {},
            "lastfm": {},
            "noServerLibraries": [],
            "noAccountsLibraries": [],
            "queued": 0
        })
    // cache.status: {limit, used, count, queued, downloading, full, pinned, pinnedOverLimit,
    // libraries: [{library, used, count, excluded}], rules}; a rule: {library ("" = all servers), kind, id,
    // limit, key, local (a local playlist), tracks, cached, size}
    property var cache: ({
            "libraries": [],
            "rules": []
        })
    // "library|key" of rules removed but held back by an Undo toast
    property var hiddenRules: ({})
    // marks.fileStatus: {pending, job: {library, done, total, written, failed}, last, waiting, problems: [{path, code, reason, skipped}]}
    property var markFiles: ({
            "problems": []
        })
    // the last finished pass ({library, done, total, written, failed}) and the last that couldn't start
    // ({library, reason}); the daemon only tells them by event
    property var markFilesDone: null
    property var markFilesFailed: null

    // the daemon reports these settings (an older core doesn't)
    property bool artistInfoKnown: false
    property bool trayKnown: false
    // the daemon's build: {version, commit}; empty until it answers
    property var daemonBuild: ({})
    // artistInfo.status: {online, providers: [{id, name, uses, needsKey, hasKey}]}
    property var artistInfo: ({
            "providers": []
        })
    // system.components: [{id, required, status: "ok" | "missing" | "tooOld" | "failed" | "restart", version, minVersion,
    // detail}]; checked only while the about page asks
    property var components: []
    property bool componentsChecking: false

    // provider: "fanarttv"; "" clears the key
    function setArtistInfoKey(provider, key) {
        DaemonBridge.request("artistInfo.setKey", {
            "provider": provider,
            "key": key
        }, I18n.tr("Couldn't save the API key", "toast when storing an artist info API key fails"), r => root.artistInfo = r);
    }

    property bool colorSchemeAvailable: false
    // org.freedesktop.appearance color-scheme: 0 = no preference, 1 = prefer dark, 2 = prefer light
    property int colorScheme: 0
    // the compositor's window corner radius in px; -1 when unknown
    property int compositorRadius: -1

    // the cover the Discord card shows for a track's album; "" for the logo, also when the lookup fails
    function discordCover(track, fromServer, then) {
        DaemonBridge.request("discord.cover", {
            "albumArtist": track.albumArtist ?? "",
            "artist": track.artist ?? "",
            "album": track.album ?? "",
            "fromServer": fromServer,
            "library": track.library ?? "",
            "albumId": track.albumId ?? "",
            "coverId": track.coverId ?? ""
        }, null, r => then(r.image ?? ""), () => then(""));
    }

    function setSetting(name, value) {
        const params = {};
        switch (name) {
        case "gapless":
            // the daemon also knows "yes" (always gapless); turning it back on keeps whichever it had
            params.gaplessMode = value ? _gaplessOn : "no";
            break;
        case "replayGain":
            params.replayGainMode = value;
            break;
        case "keepRunning":
            params.keepPlayingOnClose = value;
            break;
        case "equalizer":
            _sendEqualizer(value);
            return;
        case "speed":
        case "autoContinue":
        case "crossfade":
        case "discordPresence":
        case "discordDetails":
        case "discordState":
        case "discordLargeText":
        case "discordStatus":
        case "discordCover":
        case "discordCoverServer":
        case "allowVolumeBoost":
        case "volumeTarget":
        case "artistInfoOnline":
        case "showTrayIcon":
        case "skipSilence":
        case "prefetchOnMetered":
        case "lyrics":
        case "lyricsAudioTiming":
            params[name] = value;
            break;
        default:
            return;
        }
        // shown at once; events wait until every change is answered, so none pulls the value back. The
        // daemon merges a partial crossfade object, so the shown one does too.
        settings = Object.assign({}, settings, {
            [name]: name === "crossfade" && typeof value === "object" && value !== null ? Object.assign({}, settings.crossfade, value) : value
        });
        _settingsBusy++;
        DaemonBridge.request("settings.set", params, I18n.tr("Couldn't save the setting", "toast when the daemon refuses a settings change"), r => {
            root._settingsBusy--;
            if (root._settingsBusy === 0)
                root._applySettings(r);
        }, () => {
            root._settingsBusy--;
            if (root._settingsBusy === 0)
                root._refreshSettings();
        });
    }

    // settings.set requests in flight
    property int _settingsBusy: 0

    function setEqualizerPreset(preset) {
        const bands = (eqPresets[preset] ?? _eqBandsNow()).slice();
        _eqDraft = bands;
        _sendEqualizer({
            "preset": preset,
            "bands": bands
        });
    }

    function setEqualizerBand(index, gain) {
        const bands = _eqBandsNow().slice();
        bands[index] = gain;
        _eqDraft = bands;
        _sendEqualizer({
            "preset": "custom",
            "bands": bands
        });
    }

    function setLyricsProviderEnabled(id, enabled) {
        _setProviders(lyricsProviders.map(p => p.id === id ? Object.assign({}, p, {
                "enabled": enabled
            }) : p));
    }

    function moveLyricsProviders(order) {
        _setProviders(order.map(i => lyricsProviders[i]));
    }

    // Scrobbling. service: "listenbrainz" | "lastfm"

    // params: ListenBrainz {token}; Last.fm {apiKey, apiSecret}, or {} for the build's own key; then the browser
    // opens the approval page
    function scrobbleConnect(service, params, done) {
        DaemonBridge.request("scrobble.connect", Object.assign({
            "service": service
        }, params), I18n.tr("Couldn't sign in", "toast when connecting a scrobbling account fails"), result => {
            if (/^https:\/\//.test(result.authUrl ?? ""))
                Qt.openUrlExternally(result.authUrl);
            else
                root._applyScrobble(result);
            done?.();
        });
    }

    function scrobbleFinishAuth() {
        DaemonBridge.call("scrobble.finishAuth", null, result => {
            if (result.error) {
                root.log.warn("scrobble.finishAuth", result.error);
                // Last.fm answers error 14 until the token is approved in the browser
                DaemonBridge.notice(/\(14\)/.test(result.error) ? I18n.tr("Not approved on Last.fm yet", "snackbar when the Last.fm sign-in isn't approved") : I18n.tr("Couldn't finish the sign-in", "snackbar when finishing the Last.fm sign-in fails"));
                return;
            }
            root._applyScrobble(result);
        });
    }

    function scrobbleDisconnect(service) {
        DaemonBridge.request("scrobble.disconnect", {
            "service": service
        }, I18n.tr("Couldn't sign out", "toast when disconnecting a scrobbling account fails"), result => root._applyScrobble(result));
    }

    function scrobbleTest(service) {
        DaemonBridge.call("scrobble.test", {
            "service": service
        }, result => DaemonBridge.notice(result.ok ? I18n.tr("Signed in as %1", "scrobbling account state, %1 is the user name").arg(result.user ?? "") : I18n.tr("Couldn't reach the account", "snackbar after a failed scrobbling account test")));
    }

    function setScrobbleEnabled(service, enabled) {
        _scrobbleSwitch("scrobble.setEnabled", {
            "service": service,
            "enabled": enabled
        }, Object.assign({}, scrobble, {
            [service]: Object.assign({}, scrobble[service], {
                "enabled": enabled
            })
        }));
    }

    function setScrobbleLibraryAccounts(libraryId, enabled) {
        _scrobbleSwitch("scrobble.setLibraryAccounts", {
            "library": libraryId,
            "enabled": enabled
        }, Object.assign({}, scrobble, {
            "noAccountsLibraries": _withMember(scrobble.noAccountsLibraries, libraryId, !enabled)
        }));
    }

    function setScrobbleLibraryServer(libraryId, enabled) {
        _scrobbleSwitch("scrobble.setLibraryServer", {
            "library": libraryId,
            "enabled": enabled
        }, Object.assign({}, scrobble, {
            "noServerLibraries": _withMember(scrobble.noServerLibraries, libraryId, !enabled)
        }));
    }

    function _withMember(list, id, present) {
        return (list ?? []).filter(i => i !== id).concat(present ? [id] : []);
    }

    // shows `shown` at once; the reply replaces it. A failure reads the status again, since putting the old one back
    // could undo a newer scrobble event
    function _scrobbleSwitch(method, params, shown) {
        scrobble = shown;
        DaemonBridge.request(method, params, I18n.tr("Couldn't save the setting", "toast when the daemon refuses a settings change"), r => root._applyScrobble(r), () => DaemonBridge.request("scrobble.status", null, null, s => root._applyScrobble(s)));
    }

    // Cache for server libraries

    // cache.status is read again on a change only while a view shows it (CacheWatch)
    property int _cacheWatchers: 0
    property bool _cacheStale: false

    function watchCache(on) {
        _cacheWatchers += on ? 1 : -1;
        if (_cacheWatchers > 0 && _cacheStale)
            _refreshCache();
    }

    function _onCacheEvent() {
        if (_cacheWatchers > 0)
            _refreshCache();
        else
            _cacheStale = true;
    }

    // every offline rule, server and local, without those held back
    function cacheRules() {
        return (cache.rules ?? []).filter(r => !hiddenRules[(r.library ?? "") + "|" + r.key]);
    }

    // the rules that apply to one server library: scoped to it, or to all servers
    function rulesFor(libraryId) {
        return cacheRules().filter(r => !r.local && (r.library === libraryId || (r.library ?? "") === ""));
    }

    // a server library's status entry {library, used, count, excluded}, or {}
    function cacheLibrary(libraryId) {
        return (cache.libraries ?? []).find(c => c.library === libraryId) ?? {};
    }

    // the capability a server needs to list a rule kind's tracks; "" when any server can
    function ruleCapability(kind) {
        switch (kind) {
        case "everything":
        case "album":
        case "artist":
            return "browse";
        case "playlist":
            return "playlists";
        case "favorites":
            return "favorites";
        }
        return "";
    }

    // scope: a server library, "" for all servers (or, with kind playlist, a local playlist);
    // limit: {songs} or {bytes}, for played and mostPlayed
    function addCacheRule(scope, kind, id, limit) {
        const params = {
            "library": scope,
            "kind": kind
        };
        if (id)
            params.id = id;
        if (limit)
            params.limit = limit;
        const key = scope === "" ? "all:" + kind : id ? kind + ":" + id : kind;
        _setRules(cacheRules().filter(r => !((r.library ?? "") === scope && r.key === key)).concat([
            {
                "library": scope,
                "kind": kind,
                "id": id ?? "",
                "limit": limit,
                "key": key,
                "local": scope === "" && !!id,
                "tracks": 0,
                "cached": 0,
                "size": 0
            }
        ]));
        DaemonBridge.request("cache.addRule", params, I18n.tr("Couldn't add it to the cache", "toast when adding an offline rule fails"), null, () => root._refreshCache());
    }

    // the rules as shown until the next cache status replaces them
    function _setRules(rules) {
        cache = Object.assign({}, cache, {
            "rules": rules
        });
    }

    function _refreshCache() {
        _cacheStale = false;
        DaemonBridge.request("cache.status", null, null, s => root.cache = s);
    }

    // changes: {limit} and/or {scope}
    function updateCacheRule(rule, changes) {
        const params = {
            "library": rule.library ?? "",
            "kind": rule.kind
        };
        if (rule.id)
            params.id = rule.id;
        if (changes.limit !== undefined)
            params.limit = changes.limit;
        if (changes.scope !== undefined)
            params.scope = changes.scope;
        const scope = changes.scope ?? rule.library ?? "";
        _setRules((cache.rules ?? []).map(r => (r.library ?? "") === (rule.library ?? "") && r.kind === rule.kind && (r.id ?? "") === (rule.id ?? "") ? Object.assign({}, r, {
                "library": scope,
                "limit": changes.limit ?? r.limit
            }) : r));
        DaemonBridge.request("cache.updateRule", params, I18n.tr("Couldn't save the cache setting", "toast when an offline cache setting is refused"), null, () => root._refreshCache());
    }

    // done() once the status without the rule is in, or the removal failed
    function removeCacheRule(libraryId, kind, id, done) {
        DaemonBridge.request("cache.removeRule", {
            "library": libraryId,
            "kind": kind,
            "id": id ?? ""
        }, I18n.tr("Couldn't remove it from the cache", "toast when removing an offline rule fails"), () => DaemonBridge.request("cache.status", null, null, st => {
                root.cache = st;
                done?.();
            }, () => done?.()), () => done?.());
    }

    function keepTracks(tracks, keep, then) {
        DaemonBridge.request("cache.keep", {
            "tracks": Catalog.refsOf(tracks),
            "keep": keep
        }, keep ? I18n.tr("Couldn't add it to the cache", "toast when adding an offline rule fails") : I18n.tr("Couldn't remove it from the cache", "toast when removing an offline rule fails"), then);
    }

    // hidden while an Undo toast holds the removal back
    function hideRule(libraryId, key, hidden) {
        const next = Object.assign({}, hiddenRules);
        if (hidden)
            next[libraryId + "|" + key] = true;
        else
            delete next[libraryId + "|" + key];
        hiddenRules = next;
    }

    // "Add to cache" of a playlist, album or artist: {shown, kept, blocker}. Ids are "library:id",
    // local playlists ":id".
    function keepState(kind, item) {
        const id = item?.id ?? "";
        const cut = id.indexOf(":");
        if (cut < 0)
            return {
                "shown": false,
                "kept": false,
                "blocker": ""
            };
        const lib = id.substring(0, cut);
        const raw = id.substring(cut + 1);
        const rules = lib === "" ? cacheRules().filter(r => r.local) : rulesFor(lib);
        const kept = rules.some(r => r.kind === kind && r.id === raw);
        if (lib === "")
            return {
                "shown": CatalogService.libraries.some(l => CatalogService.isRemote(l.id)),
                "kept": kept,
                "blocker": ""
            };
        const everything = rules.some(r => r.kind === "everything") && CatalogService.hasCapability(lib, "browse");
        return {
            "shown": CatalogService.isRemote(lib) && (CatalogService.hasCapability(lib, ruleCapability(kind)) || CatalogService.hasCapability(lib, "onlineCatalog")),
            "kept": kept || everything,
            "blocker": everything ? I18n.tr("All of %1 is cached", "why Add to cache is locked on, %1 is the library").arg(CatalogService.libraryName(lib)) : ""
        };
    }

    function setKept(kind, item, keep) {
        const id = item.id;
        const cut = id.indexOf(":");
        const lib = id.substring(0, cut);
        const raw = id.substring(cut + 1);
        if (keep) {
            addCacheRule(lib, kind, raw);
            return;
        }
        _setRules((cache.rules ?? []).filter(r => !((r.library ?? "") === lib && r.kind === kind && r.id === raw)));
        removeCacheRule(lib, kind, raw);
    }

    // Ratings and favorites in files (local libraries with writeMarks)

    function setWriteMarks(libraryId, enabled) {
        const before = CatalogService.library(libraryId)?.writeMarks === true;
        // a pass this starts reports anew, not with the last one's result
        if (enabled && !before) {
            markFilesDone = null;
            markFilesFailed = null;
        }
        CatalogService._patchLibrary(libraryId, {
            "writeMarks": enabled
        });
        DaemonBridge.request("marks.setWriteToFiles", {
            "library": libraryId,
            "enabled": enabled
        }, I18n.tr("Couldn't save the setting", "toast when the daemon refuses a settings change"), () => {
            CatalogService.refreshLibraries(false);
            root._refreshMarkFiles();
        }, () => CatalogService._patchLibrary(libraryId, {
                "writeMarks": before
            }));
    }

    function _refreshMarkFiles() {
        DaemonBridge.call("marks.fileStatus", null, r => {
            if (r.error)
                return;
            root.markFiles = r;
            // the last finished pass, so its result shows after a restart of the window too
            if (r.last?.state === "done") {
                root.markFilesDone = r.last;
                root.markFilesFailed = null;
            } else if (r.last?.state === "failed") {
                root.markFilesFailed = r.last;
                root.markFilesDone = null;
            }
        });
    }

    function setCacheLimit(mb) {
        const limit = Math.max(100, Math.round(mb));
        cache = Object.assign({}, cache, {
            "limit": limit * 1e6
        });
        DaemonBridge.request("cache.setLimit", {
            "mb": limit
        }, I18n.tr("Couldn't save the cache setting", "toast when an offline cache setting is refused"), null, () => root._refreshCache());
    }

    // failed() on an error; done({total, items}); items are {track, size, added, used, played, rules, excluded}, the excluded tracks
    // first when excludedOnly is off, then the copies most recently used first
    function cacheTracks(libraryId, offset, limit, excludedOnly, done, failed) {
        DaemonBridge.request("cache.tracks", {
            "library": libraryId,
            "offset": offset,
            "limit": limit,
            "excluded": excludedOnly
        }, I18n.tr("Couldn't load cached tracks", "toast when the offline cache's track list can't be read"), r => done({
                "total": r.total,
                "items": (r.items ?? []).map(c => Object.assign({}, c, {
                        "track": Catalog.track(c.track)
                    }))
            }), failed);
    }

    function deleteDownload(track, exclude, then, failed) {
        DaemonBridge.request("cache.delete", {
            "track": Catalog.refsOf([track])[0],
            "exclude": exclude
        }, I18n.tr("Couldn't remove the track", "toast when deleting one downloaded track fails"), then, failed);
    }

    function includeDownload(track, then, failed) {
        DaemonBridge.request("cache.include", {
            "track": Catalog.refsOf([track])[0]
        }, I18n.tr("Couldn't cache it again", "toast when lifting a track's exclusion fails"), then, failed);
    }

    function clearCache(libraryId) {
        DaemonBridge.request("cache.clear", libraryId ? {
            "library": libraryId
        } : null, I18n.tr("Couldn't remove the cached tracks", "toast when emptying the offline cache fails"));
    }

    // the last gapless mode other than "no"
    property string _gaplessOn: "weak"
    // bands sent but not confirmed yet, so two quick band changes both count
    property var _eqDraft: null
    property bool _eqBusy: false
    property var _eqQueued: null

    function _eqBandsNow() {
        return _eqDraft ?? settings.equalizer.bands;
    }

    // Each change rebuilds the daemon's filter chain, so one goes at a time and the latest waits.
    function _sendEqualizer(value) {
        if (_eqBusy) {
            _eqQueued = value;
            return;
        }
        _eqBusy = true;
        DaemonBridge.call("settings.set", {
            "equalizer": value
        }, r => {
            root._eqBusy = false;
            if (r.error) {
                root.log.warn("settings.set equalizer", r.error);
                DaemonBridge.notice(I18n.tr("Couldn't save the setting", "toast when the daemon refuses a settings change"));
            } else if (root._settingsBusy > 0)
                // the rest of this reply may predate settings still on their way
                root.settings = Object.assign({}, root.settings, {
                    "equalizer": r.settings?.equalizer ?? root.settings.equalizer
                });
            else
                root._applySettings(r);
            const next = root._eqQueued;
            root._eqQueued = null;
            if (next)
                root._sendEqualizer(next);
            else
                root._eqDraft = null;
        });
    }

    function _setProviders(list) {
        lyricsProviders = list;
        DaemonBridge.request("lyrics.setProviders", {
            "providers": list.map(p => ({
                        "id": p.id,
                        "enabled": p.enabled
                    }))
        }, I18n.tr("Couldn't save the setting", "toast when the daemon refuses a settings change"), null, () => DaemonBridge.request("lyrics.providers", null, null, l => root.lyricsProviders = l));
    }

    function _applySettings(r) {
        const s = r.settings ?? {};
        const status = r.status ?? {};
        if (s.gaplessMode && s.gaplessMode !== "no")
            _gaplessOn = s.gaplessMode;
        settings = Object.assign({}, settings, {
            "gapless": s.gaplessMode !== "no",
            "replayGain": s.replayGainMode ?? "track",
            "keepRunning": s.keepPlayingOnClose !== false,
            "speed": s.speed ?? 1,
            "equalizer": s.equalizer ?? settings.equalizer,
            "autoContinue": s.autoContinue ?? "similar",
            "crossfade": s.crossfade ?? settings.crossfade,
            "discordPresence": s.discordPresence === true,
            "discordDetails": s.discordDetails ?? settings.discordDetails,
            "discordState": s.discordState ?? settings.discordState,
            "discordLargeText": s.discordLargeText ?? settings.discordLargeText,
            "discordStatus": s.discordStatus ?? "name",
            "discordCover": s.discordCover === true,
            "discordCoverServer": s.discordCoverServer === true,
            "allowVolumeBoost": s.allowVolumeBoost === true,
            "volumeTarget": s.volumeTarget === "system" ? "system" : "app",
            "artistInfoOnline": s.artistInfoOnline !== false,
            "showTrayIcon": s.showTrayIcon !== false,
            "skipSilence": s.skipSilence === true,
            "prefetchOnMetered": s.prefetchOnMetered === true,
            "lyrics": s.lyrics !== false,
            "lyricsAudioTiming": s.lyricsAudioTiming !== false
        });
        artistInfoKnown = s.artistInfoOnline !== undefined;
        trayKnown = s.showTrayIcon !== undefined;
        if (status.systemVolume !== undefined)
            systemVolume = status.systemVolume === true;
        if (status.ffmpeg !== undefined)
            ffmpeg = status.ffmpeg === true;
        if (status.equalizerBands)
            eqBands = status.equalizerBands;
        if (status.equalizerPresets)
            eqPresets = status.equalizerPresets;
    }

    function _applyScrobble(s) {
        if (s.listenbrainz)
            scrobble = s;
    }

    function _refreshSettings() {
        DaemonBridge.request("settings.get", null, null, r => root._applySettings(r));
    }

    function checkComponents() {
        if (componentsChecking)
            return;
        componentsChecking = true;
        DaemonBridge.call("system.components", null, r => {
            root.componentsChecking = false;
            if (r.error) {
                root.log.warn("system.components", r.error);
                return;
            }
            root.components = r.components ?? [];
        });
    }

    function _refreshAll() {
        _refreshSettings();
        DaemonBridge.request("lyrics.providers", null, null, list => root.lyricsProviders = list);
        DaemonBridge.request("scrobble.status", null, null, s => root._applyScrobble(s));
        // once without a watcher: lists reserve room for cache marks by it
        _refreshCache();
        _refreshMarkFiles();
        DaemonBridge.call("version", null, r => {
            if (!r.error)
                root.daemonBuild = r;
        });
        DaemonBridge.call("artistInfo.status", null, r => {
            if (!r.error)
                root.artistInfo = r;
        });
        DaemonBridge.call("appearance.colorScheme", null, r => {
            if (r.scheme === undefined)
                return;
            root.colorScheme = r.scheme;
            root.colorSchemeAvailable = true;
        });
        DaemonBridge.call("appearance.windowRadius", null, r => {
            if (r.error || typeof r.radius !== "number")
                return;
            root.compositorRadius = Math.round(r.radius);
        });
    }

    Component.onCompleted: {
        DaemonBridge.subscribeTopic("settings", r => {
            if (root._settingsBusy === 0)
                root._applySettings(r);
        });
        DaemonBridge.subscribeTopic("lyricsProviders", list => root.lyricsProviders = list);
        DaemonBridge.subscribeTopic("scrobble", s => root._applyScrobble(s));
        DaemonBridge.subscribeTopic("cache", () => root._onCacheEvent());
        DaemonBridge.subscribeTopic("markFiles", e => {
            if (e.type === "done")
                root.markFilesDone = e.job;
            else if (e.type === "failed")
                root.markFilesFailed = e;
            root._refreshMarkFiles();
        });
        DaemonBridge.subscribeTopic("colorScheme", e => {
            root.colorScheme = e.scheme ?? 0;
            root.colorSchemeAvailable = true;
        });
        if (DaemonBridge.subscribed)
            _refreshAll();
    }

    Connections {
        target: DaemonBridge

        function onResubscribed() {
            root._refreshAll();
        }
    }
}
