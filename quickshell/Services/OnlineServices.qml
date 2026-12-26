pragma Singleton

import QtQuick
import Quickshell
import qs.Common
import "OnlineServices.js" as Online

// What the app asks or tells services other than the libraries' own servers, and the switch for all of it.
Singleton {
    id: root

    readonly property var state: ({
            "settings": SettingsService.settings,
            "providers": SettingsService.lyricsProviders,
            "scrobble": SettingsService.scrobble
        })
    readonly property var running: Online.running(state)
    readonly property bool any: Online.anyRunning(state)
    // turned off by the switch, which greys the single ones out
    readonly property bool off: Online.isOff(state, SettingsData.servicesBefore.all ?? null)
    readonly property bool lyrics: running.providers.length > 0
    readonly property bool scrobbling: running.accounts.length > 0
    readonly property bool hasAccount: SettingsService.scrobble.listenbrainz?.connected === true || SettingsService.scrobble.lastfm?.connected === true
    // what the libraries make possible: online search, release checks, plays in the account's watch history
    readonly property bool searchable: OnlineCatalogService.catalogLibraries.length > 0
    readonly property bool releases: OnlineCatalogService.homeShelfLibraries.length > 0
    readonly property bool reports: SettingsService.has("reportPlays") && CatalogService.libraries.some(l => l.enabled && CatalogService.hasCapability(l.id, "reportPlays"))

    function _remember(key, value) {
        SettingsData.servicesBefore = Object.assign({}, SettingsData.servicesBefore, {
            [key]: value
        });
    }

    function setAll(on) {
        const c = Online.changes(state, on, SettingsData.servicesBefore.all ?? null);
        _remember("all", c.memory);
        for (const name of Object.keys(c.settings))
            SettingsService.setSetting(name, c.settings[name]);
        if (c.providers)
            SettingsService.setLyricsProvidersEnabled(c.providers);
        for (const service of Object.keys(c.accounts))
            SettingsService.setScrobbleEnabled(service, c.accounts[service]);
    }

    // the providers alone: lyrics files and a library's own lyrics go on
    function setLyrics(on) {
        const online = SettingsService.lyricsProviders.filter(Online.askable).map(p => p.id);
        if (!on) {
            _remember("lyrics", running.providers);
            SettingsService.setLyricsProvidersEnabled(Online.setTo(online, false));
            return;
        }
        if (!SettingsService.settings.lyrics)
            SettingsService.setSetting("lyrics", true);
        if (lyrics)
            return;
        const before = Online.listed(SettingsData.servicesBefore, "lyrics").filter(id => online.indexOf(id) >= 0);
        SettingsService.setLyricsProvidersEnabled(Online.setTo(before.length > 0 ? before : online, true));
    }

    function setScrobbling(on) {
        for (const service of Online.accounts) {
            if (SettingsService.scrobble[service]?.connected === true)
                SettingsService.setScrobbleEnabled(service, on);
        }
    }
}
