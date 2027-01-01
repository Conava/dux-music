pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Catalog.js" as Catalog

// The daemon's settings and accounts: playback settings and the equalizer, lyrics providers, scrobbling,
// marks written to files, and the desktop's color scheme.
Singleton {
    id: root

    readonly property var log: Log.scoped("SettingsService")

    property var settings: ({
            "gapless": true,
            "replayGain": "track",
            "keepRunning": true,
            "speed": 1,
            "preservePitch": true,
            // preset, own, bands and correction are the shared sound; outputs holds what differs per device key
            "equalizer": {
                "enabled": false,
                "preset": "flat",
                "own": "",
                "bands": [0, 0, 0, 0, 0, 0, 0, 0, 0, 0],
                "correction": null,
                "perOutput": false,
                "outputs": {},
                "presets": {}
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
            "skipNonMusic": false,
            "prefetchOnMetered": false,
            "lyrics": true,
            "lyricsAudioTiming": true,
            "keepAwake": false,
            "startAtLogin": false,
            "fadeOnPause": false,
            "proxyUrl": "",
            "proxyBypassLocal": true,
            "backupFolder": "",
            // "off" | "daily" | "weekly"
            "backupInterval": "off",
            // the library a song in several libraries plays from; "" the best quality
            "preferredLibrary": ""
        })
    // switches an older daemon doesn't report: they are in settings only once this one has
    readonly property var laterSwitches: ["recordHistory", "recordSuggestions", "similarArtistsOnline", "discoverAllSources", "onlineSearch", "checkNewReleases", "skipNonMusic", "reportPlays"]
    // why no plays are reported: "" | "refusedTracks" | "notArrived" | "signedOut" | "uncertain"
    property string reportPlaysReason: ""
    // the notice about online services was seen; true until the daemon says otherwise
    property bool servicesSeen: true
    // false while the daemon refuses online search: switched off, or the question about online services is open
    property bool searchAllowed: true

    function has(name) {
        return settings[name] !== undefined;
    }

    property var eqBands: [31, 62, 125, 250, 500, 1000, 2000, 4000, 8000, 16000]
    property var eqPresets: ({})
    readonly property var eqPresetIds: Object.keys(eqPresets)
    readonly property var eqOwnPresets: Object.keys(settings.equalizer.presets ?? {}).sort((a, b) => a.localeCompare(b))
    // {preset, own, bands, correction} of what plays now
    readonly property var eqSound: {
        const eq = settings.equalizer;
        return (eq.perOutput ? eq.outputs?.[OutputService.eqOutput] : null) ?? eq;
    }
    // the daemon can drive the system output's volume; the status of settings.get or the player says so
    property bool systemVolume: false
    // status.ffmpeg: silence and loudness can be measured
    property bool ffmpeg: true
    // status.sleepInhibit: logind or the desktop portal can hold off suspend
    property bool sleepInhibit: false
    // status.proxyPassword: the keyring holds one for the proxy
    property bool proxyPassword: false
    // the player's status: mpv plays and can crossfade, change the speed and keep the pitch; the built-in player can't
    property bool canCrossfade: true
    // the player can fade around pause; an mpv without volume-gain can't
    property bool canFade: true
    property bool canChangeSpeed: true
    property bool canPreservePitch: true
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
    // the daemon's build: {version, commit, apiVersion}; empty until it answers
    property var daemonBuild: ({})
    // artistInfo.status: {online, providers: [{id, name, uses, needsKey, hasKey}]}
    property var artistInfo: ({
            "providers": []
        })
    // system.components: [{id, required, status: "ok" | "missing" | "tooOld" | "failed" | "restart", version, minVersion,
    // detail}]; checked only while the about page asks
    property var components: []
    property bool componentsChecking: false

    // made with this service, so the cache status is read at connect: lists reserve room for cache marks by it
    readonly property var _cacheService: CacheService
    // made with this service too: it tells how a restore went when the window is back
    readonly property var _backupService: BackupService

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

    // the card found a cover that an earlier answer may have lacked
    signal discordCoverFound

    // the daemon's copy of the cover the Discord card shows for a track's album; "" for the logo, also when the lookup
    // fails
    function discordCover(track, fromServer, then) {
        DaemonBridge.request("discord.cover", Catalog.coverParams(track, fromServer), null, r => then(r.file ? "file://" + r.file.split("/").map(encodeURIComponent).join("/") : ""), () => then(""));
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
        case "preservePitch":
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
        case "skipNonMusic":
        case "prefetchOnMetered":
        case "lyrics":
        case "lyricsAudioTiming":
        case "keepAwake":
        case "startAtLogin":
        case "fadeOnPause":
        case "proxyUrl":
        case "proxyBypassLocal":
        case "backupFolder":
        case "backupInterval":
        case "preferredLibrary":
        case "recordHistory":
        case "recordSuggestions":
        case "similarArtistsOnline":
        case "discoverAllSources":
        case "onlineSearch":
        case "reportPlays":
        case "checkNewReleases":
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

    function setProxyPassword(password) {
        DaemonBridge.request("proxy.setPassword", {
            "password": password
        }, I18n.tr("Couldn't save the password", "toast when the keyring refuses the proxy password"), r => root.proxyPassword = r.stored === true);
    }

    // settings.set requests in flight
    property int _settingsBusy: 0

    // preset: a built-in id or the name of one of the user's
    function setEqualizerPreset(preset) {
        // an own preset may be named like a property every object has
        const builtin = Object.prototype.hasOwnProperty.call(eqPresets, preset);
        const bands = (builtin ? eqPresets[preset] : settings.equalizer.presets?.[preset] ?? _eqBandsNow()).slice();
        _eqDraft = {
            "output": OutputService.eqOutput,
            "bands": bands
        };
        _sendEqualizer(_forOutput({
            "preset": preset
        }));
    }

    function setEqualizerBand(index, gain) {
        const bands = _eqBandsNow().slice();
        bands[index] = gain;
        _eqDraft = {
            "output": OutputService.eqOutput,
            "bands": bands
        };
        _sendEqualizer(_forOutput({
            "bands": bands
        }));
    }

    // perOutput, save, rename, delete and correction: each one counts, so no later change replaces it
    function changeEqualizer(change) {
        _sendEqualizer(_forOutput(change), true);
    }

    function importCorrection(path) {
        const params = {
            "file": path
        };
        if (settings.equalizer.perOutput)
            params.output = OutputService.eqOutput;
        DaemonBridge.request("equalizer.import", params, reply => {
            if (reply.code === "eqGraphicEQ")
                return I18n.tr("GraphicEQ files aren't supported", "toast when an equalizer correction file is refused");
            if (reply.code === "eqNoFilters")
                return I18n.tr("The file has no filters", "toast when an equalizer correction file is refused");
            return I18n.tr("Couldn't read the correction file", "toast when an equalizer correction file is refused");
        }, r => {
            if (root._settingsBusy === 0)
                root._applySettings(r);
            DaemonBridge.notice(I18n.tr("Correction imported", "toast after importing a headphone correction file"));
        });
    }

    // with a sound per output, a change goes to the one the view shows
    function _forOutput(change) {
        return settings.equalizer.perOutput ? Object.assign({
            "output": OutputService.eqOutput
        }, change) : change;
    }

    // enabled: {id: bool}; providers it doesn't name stay as they are
    function setLyricsProvidersEnabled(enabled) {
        _setProviders(lyricsProviders.map(p => enabled[p.id] === undefined ? p : Object.assign({}, p, {
                "enabled": enabled[p.id]
            })));
    }

    // after this similar artists may be asked for online
    function confirmServices() {
        if (servicesSeen)
            return;
        servicesSeen = true;
        DaemonBridge.request("services.confirm", null, null, null, () => root._refreshSettings());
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

    function setScrobbleHearts(enabled) {
        _scrobbleSwitch("scrobble.setHearts", {
            "enabled": enabled
        }, Object.assign({}, scrobble, {
            "listenbrainzHearts": enabled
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

    // Ratings and favorites in files (local libraries with writeMarks)

    function setWriteMarks(libraryId, enabled) {
        const before = CatalogService.library(libraryId)?.writeMarks === true;
        // a pass this starts reports anew, not with the last one's result
        if (enabled && !before) {
            markFilesDone = null;
            markFilesFailed = null;
        }
        CatalogService.patchLibrary(libraryId, {
            "writeMarks": enabled
        });
        DaemonBridge.request("marks.setWriteToFiles", {
            "library": libraryId,
            "enabled": enabled
        }, I18n.tr("Couldn't save the setting", "toast when the daemon refuses a settings change"), () => {
            CatalogService.refreshLibraries(false);
            root._refreshMarkFiles();
        }, () => CatalogService.patchLibrary(libraryId, {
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

    // the last gapless mode other than "no"
    property string _gaplessOn: "weak"
    // bands sent but not confirmed yet, so two quick band changes both count
    property var _eqDraft: null
    property bool _eqBusy: false
    property var _eqQueued: []

    function _eqBandsNow() {
        const draft = _eqDraft;
        return draft && (!settings.equalizer.perOutput || draft.output === OutputService.eqOutput) ? draft.bands : eqSound.bands;
    }

    // Each change rebuilds the daemon's filter chain, so one goes at a time and the others wait, in order. A waiting
    // band or preset change is replaced by a newer one.
    function _sendEqualizer(value, keep) {
        if (_eqBusy) {
            const last = _eqQueued[_eqQueued.length - 1];
            const before = last && !last.keep && !keep ? _eqQueued.slice(0, -1) : _eqQueued;
            _eqQueued = before.concat([
                {
                    "value": value,
                    "keep": keep === true
                }
            ]);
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
            const next = root._eqQueued[0];
            root._eqQueued = root._eqQueued.slice(1);
            if (next)
                root._sendEqualizer(next.value, next.keep);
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
            "preservePitch": s.preservePitch !== false,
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
            "lyricsAudioTiming": s.lyricsAudioTiming !== false,
            "keepAwake": s.keepAwake === true,
            "startAtLogin": s.startAtLogin === true,
            "fadeOnPause": s.fadeOnPause === true,
            "proxyUrl": s.proxyUrl ?? "",
            "proxyBypassLocal": s.proxyBypassLocal !== false,
            "backupFolder": s.backupFolder ?? "",
            "backupInterval": s.backupInterval ?? "off",
            "preferredLibrary": s.preferredLibrary ?? ""
        }, _laterSettings(s));
        servicesSeen = s.servicesSeen !== false;
        artistInfoKnown = s.artistInfoOnline !== undefined;
        trayKnown = s.showTrayIcon !== undefined;
        if (status.systemVolume !== undefined)
            systemVolume = status.systemVolume === true;
        if (status.onlineSearch !== undefined)
            searchAllowed = status.onlineSearch === true;
        if (status.ffmpeg !== undefined)
            ffmpeg = status.ffmpeg === true;
        if (status.sleepInhibit !== undefined)
            sleepInhibit = status.sleepInhibit === true;
        if (status.proxyPassword !== undefined)
            proxyPassword = status.proxyPassword === true;
        if (status.equalizerBands)
            eqBands = status.equalizerBands;
        if (status.equalizerPresets)
            eqPresets = status.equalizerPresets;
    }

    function _laterSettings(s) {
        const out = {};
        for (const name of laterSwitches) {
            if (typeof s[name] === "boolean")
                out[name] = s[name];
        }
        return out;
    }

    function _applyScrobble(s) {
        if (s.listenbrainz)
            scrobble = s;
    }

    function _refreshReportPlays() {
        // an older daemon doesn't have it
        DaemonBridge.call("playreport.status", null, r => root.reportPlaysReason = r.reason ?? "", undefined, true);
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
        _refreshReportPlays();
        _refreshSettings();
        DaemonBridge.request("lyrics.providers", null, null, list => root.lyricsProviders = list);
        DaemonBridge.request("scrobble.status", null, null, s => root._applyScrobble(s));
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
        DaemonBridge.subscribeTopic("playreport", e => {
            root.reportPlaysReason = e.reason ?? "";
            if (e.switchedOff)
                DaemonBridge.notice(I18n.tr("YouTube Music history turned off", "toast when the app stops reporting plays by itself"));
        });
        DaemonBridge.subscribeTopic("discordCover", () => root.discordCoverFound());
        DaemonBridge.subscribeTopic("lyricsProviders", list => root.lyricsProviders = list);
        DaemonBridge.subscribeTopic("scrobble", s => root._applyScrobble(s));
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
