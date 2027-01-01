pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules
import "../../Services/OnlineServices.js" as Online

// What goes to or comes from the internet and what is recorded on this device. The Privacy page has a switch for
// what is set nowhere else and a link for the rest; the setup and the one-time notice ask a switch for each.
Column {
    id: root

    property bool inForm: false

    readonly property var settings: SettingsService.settings
    // the form has no switch for all of them to turn back on
    readonly property bool online: inForm || !OnlineServices.off
    readonly property bool recording: settings.recordHistory === true
    readonly property var infoNames: Online.serviceNames(SettingsService.artistInfo.providers ?? [])
    readonly property string infoServices: infoNames.length < 2 ? infoNames.join("") : I18n.tr("%1 and %2", "the last two names of a list, %1 is the names before").arg(infoNames.slice(0, -1).join(", ")).arg(infoNames[infoNames.length - 1])
    readonly property string onlineFirst: I18n.tr("Turn on online services first.", "why a setting of an online service is disabled")
    readonly property string serviceFirst: I18n.tr("Add a YouTube Music source first.", "why a setting of the online service is hidden")
    readonly property string lyricsSent: I18n.tr("Sends title, artist, album and length to lyrics providers.", "online lyrics setting description")
    readonly property string artistInfoSent: SettingsService.artistInfoKnown ? I18n.tr("Sends artist names to %1.", "artist info setting description, %1 lists online services").arg(infoServices) : PlayerService.unavailableText

    readonly property string skipSent: I18n.tr("Asks SponsorBlock about played music videos.", "skip parts without music setting description")

    function focusFirst() {
        (searchRow.visible ? searchRow : lyricsRow).forceActiveFocus();
    }

    function stateText(on: bool): string {
        return on ? I18n.tr("On", "option that turns something on") : I18n.tr("Off", "option that turns something off");
    }

    function rowName(form: string, page: string): string {
        return inForm ? form : page;
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingL

    // a feature that is set on another page
    component LinkRow: SettingsRow {
        property string page: ""
        property bool on: false

        clickable: true
        showChevron: true
        trailingBadge: root.stateText(on)
        onClicked: Router.openSettings(page)
    }

    SettingsCard {
        title: I18n.tr("Online services", "privacy settings section: what goes to or comes from the internet")

        SettingsToggleRow {
            id: searchRow
            objectName: root.rowName("choiceOnlineSearch", "onlineSearchRow")
            enabled: root.online
            visible: OnlineServices.searchable && SettingsService.has("onlineSearch")
            unavailableReason: root.serviceFirst
            iconName: "search"
            text: I18n.tr("YouTube Music in search", "setting: show the online catalog's results in search")
            description: root.online ? I18n.tr("Sends search words to YouTube Music.", "online search setting description") : root.onlineFirst
            checked: UiConfig.onlineSearchOn
            onToggled: value => UiConfig.setOnlineSearch(value)
        }

        SettingsToggleRow {
            id: lyricsRow
            objectName: "choiceLyrics"
            visible: root.inForm
            searchable: false
            iconName: "lyrics"
            text: I18n.tr("Online lyrics", "setting: ask the lyrics providers")
            description: root.lyricsSent
            checked: OnlineServices.lyrics
            onToggled: value => OnlineServices.setLyrics(value)
        }

        SettingsToggleRow {
            objectName: "choiceArtistInfo"
            visible: root.inForm
            searchable: false
            iconName: "artist"
            text: I18n.tr("Look up artist info online", "general setting")
            description: root.artistInfoSent
            enabled: SettingsService.artistInfoKnown
            checked: root.settings.artistInfoOnline
            onToggled: value => SettingsService.setSetting("artistInfoOnline", value)
        }

        SettingsToggleRow {
            objectName: "choiceDiscord"
            visible: root.inForm
            searchable: false
            iconName: "extension"
            text: I18n.tr("Discord Rich Presence", "integrations setting")
            description: I18n.tr("Shows the playing track on the Discord profile.", "discord presence description")
            checked: root.settings.discordPresence
            onToggled: value => SettingsService.setSetting("discordPresence", value)
        }

        SettingsToggleRow {
            objectName: "choiceDiscordCover"
            visible: root.inForm
            searchable: false
            enabled: root.settings.discordPresence
            iconName: "image"
            text: I18n.tr("Album cover on Discord", "discord presence setting")
            description: !root.settings.discordPresence ? I18n.tr("Turn on Discord Rich Presence first.", "why the Discord album cover switch is disabled") : root.settings.discordCoverServer ? I18n.tr("Shows a logo when no public cover is available.", "discord album cover description with covers from the server") : I18n.tr("Sends artist and album to MusicBrainz.", "discord album cover description")
            checked: root.settings.discordCover
            onToggled: value => SettingsService.setSetting("discordCover", value)
        }

        SettingsToggleRow {
            objectName: root.rowName("choiceSimilarArtists", "similarArtistsRow")
            enabled: root.online
            visible: SettingsService.has("similarArtistsOnline")
            unavailableReason: PlayerService.unavailableText
            iconName: "groups"
            text: I18n.tr("Similar artists", "setting: ask ListenBrainz for artists similar to those played")
            keywords: "listenbrainz recommendations suggestions"
            description: root.online ? I18n.tr("Sends artist names to ListenBrainz and MusicBrainz.", "similar artists setting description") : root.onlineFirst
            checked: root.settings.similarArtistsOnline === true
            onToggled: value => SettingsService.setSetting("similarArtistsOnline", value)
        }

        SettingsToggleRow {
            objectName: root.rowName("choiceDiscovery", "discoveryRow")
            // only an online catalog can be searched
            enabled: root.online && OnlineServices.searchable
            visible: SettingsService.has("discoverAllSources")
            unavailableReason: PlayerService.unavailableText
            iconName: "travel_explore"
            text: I18n.tr("Improved discovery", "setting: use every source to find new music online")
            keywords: "discover recommendations suggestions"
            description: !OnlineServices.searchable ? root.serviceFirst : root.online ? I18n.tr("Looks up artists and songs from all sources online to find new music.", "improved discovery setting description") : root.onlineFirst
            checked: OnlineServices.searchable && root.settings.discoverAllSources === true
            onToggled: value => SettingsService.setSetting("discoverAllSources", value)
        }

        // part of the online library, so the switch for all online services doesn't stop it
        HideAIRow {
            readonly property var filterable: CatalogService.libraries.filter(l => l.enabled && l.hideAI !== undefined)
            objectName: root.rowName("choiceHideAI", "hideAIRow")
            visible: filterable.length > 0
            unavailableReason: root.serviceFirst
            iconName: "auto_awesome"
            checked: filterable.every(l => l.hideAI)
            onToggled: value => CatalogService.setHideAI(filterable.map(l => l.id), value)
        }

        SettingsToggleRow {
            objectName: "choiceSkipNonMusic"
            searchable: false
            visible: root.inForm && OnlineServices.searchable && SettingsService.has("skipNonMusic")
            iconName: "fast_forward"
            text: I18n.tr("Skip parts without music", "setting: jump over the parts of music videos without music")
            keywords: "sponsorblock intro outro music video"
            description: root.skipSent
            checked: root.settings.skipNonMusic === true
            onToggled: value => SettingsService.setSetting("skipNonMusic", value)
        }

        SettingsToggleRow {
            objectName: root.rowName("choiceReleases", "checkReleasesRow")
            enabled: root.online
            visible: OnlineServices.releases && SettingsService.has("checkNewReleases")
            unavailableReason: root.serviceFirst
            iconName: "new_releases"
            text: I18n.tr("Check for new releases", "setting: look at followed artists' pages once a day")
            keywords: "followed artists albums"
            description: root.online ? I18n.tr("Asks YouTube Music about followed artists daily.", "new releases setting description") : root.onlineFirst
            checked: root.settings.checkNewReleases === true
            onToggled: value => SettingsService.setSetting("checkNewReleases", value)
        }

        SettingsToggleRow {
            objectName: root.rowName("choiceReportPlays", "reportPlaysRow")
            visible: OnlineServices.reports
            unavailableReason: root.serviceFirst
            enabled: root.online
            iconName: "upload"
            text: I18n.tr("YouTube Music history", "setting: report plays to the account's watch history")
            keywords: "watch report plays scrobble"
            description: {
                if (!root.online)
                    return root.onlineFirst;
                switch (SettingsService.reportPlaysReason) {
                case "refusedTracks":
                    return I18n.tr("Turned off because YouTube Music refused songs for this account.", "why the app turned reporting plays off");
                case "notArrived":
                    return I18n.tr("Last report didn't arrive", "reporting plays is paused: the watch history lacks what was sent");
                case "signedOut":
                    return I18n.tr("Sign in again to continue.", "why no plays are reported: the service refused the session");
                case "uncertain":
                    return I18n.tr("Account couldn't be confirmed.", "why no plays are reported: it isn't certain which account would get them");
                }
                return I18n.tr("Adds plays to the account's watch history.", "YouTube Music history setting description");
            }
            checked: root.settings.reportPlays === true
            onToggled: value => SettingsService.setSetting("reportPlays", value)
        }
    }

    SettingsCard {
        visible: !root.inForm
        title: I18n.tr("Other online features", "privacy settings section: what is sent or fetched but set on other pages")

        LinkRow {
            objectName: "lyricsLink"
            searchable: false
            page: "lyrics"
            iconName: "lyrics"
            title: I18n.tr("Online lyrics", "setting: ask the lyrics providers")
            subtitle: root.lyricsSent
            on: OnlineServices.lyrics
        }

        LinkRow {
            objectName: "artistInfoLink"
            searchable: false
            page: "integrations"
            iconName: "artist"
            title: I18n.tr("Artist info", "online lookup of artist biographies and pictures: settings card and link")
            subtitle: root.artistInfoSent
            on: SettingsService.artistInfoKnown && root.settings.artistInfoOnline
        }

        LinkRow {
            objectName: "discordLink"
            searchable: false
            page: "integrations"
            iconName: "extension"
            title: I18n.tr("Discord Rich Presence", "integrations setting")
            subtitle: root.settings.discordCover && !root.settings.discordCoverServer ? I18n.tr("Sends the track to Discord, artist and album to MusicBrainz.", "what Discord Rich Presence with album covers sends") : I18n.tr("Sends the playing track to Discord.", "what Discord Rich Presence sends")
            on: root.settings.discordPresence
        }

        LinkRow {
            objectName: "scrobblingLink"
            searchable: false
            page: "scrobble"
            iconName: "podcasts"
            title: I18n.tr("Scrobbling", "scrobbling: feature and settings tab")
            subtitle: OnlineServices.hasAccount ? I18n.tr("Sends played tracks to ListenBrainz and Last.fm.", "scrobbling switch description") : I18n.tr("Sign in on the Scrobbling page first.", "why a library's scrobbling setting is unavailable")
            on: OnlineServices.scrobbling
        }

        LinkRow {
            objectName: "skipNonMusicLink"
            searchable: false
            visible: OnlineServices.searchable && SettingsService.has("skipNonMusic")
            unavailableReason: root.serviceFirst
            page: "playback"
            iconName: "fast_forward"
            title: I18n.tr("Skip parts without music", "setting: jump over the parts of music videos without music")
            subtitle: root.skipSent
            on: root.settings.skipNonMusic === true
        }

        // goes to the library's own server, so the switch for online services doesn't stop it
        Repeater {
            model: root.inForm ? [] : CatalogService.libraries.filter(l => l.syncQueue !== undefined)

            LinkRow {
                required property var modelData
                objectName: "syncQueueLink"
                searchable: false
                width: parent?.width ?? 0
                page: "libraries/" + modelData.id
                iconName: "queue_music"
                title: I18n.tr("Sync play queue", "library setting")
                subtitle: CatalogService.manyLibraries ? I18n.tr("Saves the play queue to %1, replacing the one stored there.", "setting description, %1 is a server library's name").arg(modelData.name) : I18n.tr("Saves the play queue to the server, replacing the one stored there.", "description of the Sync play queue library setting")
                on: modelData.syncQueue
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Data collection", "privacy settings section: what is recorded locally")
        description: I18n.tr("Stays on this device.", "description of the Data collection settings section")

        SettingsToggleRow {
            objectName: root.rowName("choiceHistory", "recordHistoryRow")
            visible: SettingsService.has("recordHistory")
            unavailableReason: PlayerService.unavailableText
            iconName: "history"
            text: I18n.tr("Listening history", "setting: record plays and skips on this device")
            keywords: "statistics record privacy"
            description: I18n.tr("Plays and skips, for History, Statistics and suggestions.", "listening history setting description")
            checked: root.recording
            onToggled: value => SettingsService.setSetting("recordHistory", value)
        }

        SettingsToggleRow {
            objectName: root.rowName("choiceSuggestions", "recordSuggestionsRow")
            visible: SettingsService.has("recordSuggestions")
            unavailableReason: PlayerService.unavailableText
            enabled: root.recording
            iconName: "lightbulb"
            text: I18n.tr("Suggestion activity", "setting: record what became of suggestions")
            keywords: "recommendations privacy"
            description: root.recording ? I18n.tr("Which suggestions are shown, opened, played or skipped.", "suggestion activity setting description") : I18n.tr("Turn on listening history first.", "why the suggestion activity switch is disabled")
            checked: root.recording && root.settings.recordSuggestions === true
            onToggled: value => SettingsService.setSetting("recordSuggestions", value)
        }
    }
}
