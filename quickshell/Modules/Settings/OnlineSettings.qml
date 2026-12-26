pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules
import "../../Services/OnlineServices.js" as Online

// What is recorded on this device and what goes to services other than the libraries' own servers, a switch each.
SettingsPage {
    id: root

    readonly property var settings: SettingsService.settings
    readonly property bool online: !OnlineServices.off
    readonly property bool recording: settings.recordHistory === true
    readonly property var keyProviders: (SettingsService.artistInfo.providers ?? []).filter(p => p.needsKey)
    readonly property var infoNames: Online.serviceNames(SettingsService.artistInfo.providers ?? [])
    readonly property string infoServices: infoNames.length < 2 ? infoNames.join("") : I18n.tr("%1 and %2", "the last two names of a list, %1 is the names before").arg(infoNames.slice(0, -1).join(", ")).arg(infoNames[infoNames.length - 1])
    readonly property string onlineFirst: I18n.tr("Turn on online services first.", "why a setting of an online service is disabled")
    readonly property string serviceFirst: I18n.tr("Add a YouTube Music library first.", "why a setting of the online service is hidden")
    readonly property string checkedLibrary: CatalogService.libraries.find(l => l.enabled && l.hideAI !== undefined)?.id ?? ""
    property bool keysShown: false

    // a service with a page of its own: the row opens it, the switch turns the service on and off
    component PageToggleRow: SettingsRow {
        id: pageRow

        property string page: ""
        property bool checked: false
        property bool switchEnabled: true

        signal toggled(bool checked)

        clickable: true
        onClicked: Router.openSettings(page)

        DIcon {
            anchors.verticalCenter: parent.verticalCenter
            name: "chevron_right"
            size: Theme.iconSize
            color: Theme.surfaceVariantText
            rotation: I18n.isRtl ? 180 : 0
            opacity: pageRow.enabled ? 1 : Theme.disabledOpacity
        }

        DToggle {
            anchors.verticalCenter: parent.verticalCenter
            hideText: true
            text: pageRow.title
            enabled: pageRow.enabled && pageRow.switchEnabled
            checked: pageRow.checked
            onToggled: value => pageRow.toggled(value)
        }
    }

    SettingsCard {
        SettingsToggleRow {
            objectName: "allOnlineRow"
            iconName: "cloud"
            text: I18n.tr("Use online services", "setting: one switch for everything that goes to services other than the libraries")
            keywords: "privacy offline internet network"
            description: I18n.tr("Libraries still connect to their servers.", "description of the switch for all online services")
            checked: OnlineServices.any
            onToggled: value => OnlineServices.setAll(value)
        }
    }

    SettingsCard {
        title: I18n.tr("Kept on this device", "online services settings section: what is recorded locally")

        SettingsToggleRow {
            objectName: "recordHistoryRow"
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
            objectName: "recordSuggestionsRow"
            visible: SettingsService.has("recordSuggestions")
            unavailableReason: PlayerService.unavailableText
            enabled: root.recording
            iconName: "lightbulb"
            text: I18n.tr("Suggestion activity", "setting: record what became of suggestions")
            keywords: "recommendations privacy"
            description: I18n.tr("Which suggestions are shown, opened, played or skipped.", "suggestion activity setting description")
            checked: root.recording && root.settings.recordSuggestions === true
            onToggled: value => SettingsService.setSetting("recordSuggestions", value)
        }
    }

    SettingsCard {
        title: I18n.tr("Asks a service", "online services settings section: what the app looks up")

        PageToggleRow {
            objectName: "onlineLyricsRow"
            enabled: root.online
            page: "lyrics"
            iconName: "lyrics"
            title: I18n.tr("Online lyrics", "setting: ask the lyrics providers")
            subtitle: root.online ? I18n.tr("Sends title, artist, album and length to lyrics providers.", "online lyrics setting description") : root.onlineFirst
            checked: OnlineServices.lyrics
            onToggled: value => OnlineServices.setLyrics(value)
        }

        SettingsToggleRow {
            objectName: "artistInfoRow"
            iconName: "artist"
            text: I18n.tr("Look up artist info online", "general setting")
            keywords: "biography image"
            description: !root.online ? root.onlineFirst : SettingsService.artistInfoKnown ? I18n.tr("Sends artist names to %1.", "artist info setting description, %1 lists online services").arg(root.infoServices) : PlayerService.unavailableText
            enabled: root.online && SettingsService.artistInfoKnown
            checked: root.settings.artistInfoOnline
            onToggled: value => SettingsService.setSetting("artistInfoOnline", value)
        }

        SettingsRow {
            visible: root.keyProviders.length > 0
            unavailableReason: SettingsService.artistInfoKnown ? "" : PlayerService.unavailableText
            enabled: root.online && root.settings.artistInfoOnline
            iconName: "key"
            title: I18n.tr("API keys", "general setting: keys for online artist info services")
            keywords: "fanart"
            subtitle: root.online ? I18n.tr("Required by some services.", "general setting description") : root.onlineFirst
            clickable: true
            Accessible.checkable: true
            Accessible.checked: root.keysShown
            onClicked: root.keysShown = !root.keysShown

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: root.keysShown ? "expand_less" : "expand_more"
                size: Theme.iconSize
                color: Theme.surfaceVariantText
            }
        }

        Repeater {
            model: root.keysShown ? root.keyProviders : []

            SettingsFieldRow {
                id: keyRow
                required property var modelData
                width: parent?.width ?? 0
                enabled: root.online && root.settings.artistInfoOnline
                title: modelData.name
                subtitle: !root.online ? root.onlineFirst : modelData.hasKey ? I18n.tr("Key stored in the system keyring", "artist info API key state") : I18n.tr("No key set", "artist info API key state")
                field.echoMode: TextInput.Password
                field.showPasswordToggle: true
                field.placeholderText: I18n.tr("API key", "API key field")
                onAccepted: {
                    if (field.text.trim() === "")
                        return;
                    SettingsService.setArtistInfoKey(modelData.id, field.text.trim());
                    field.text = "";
                }

                DActionButton {
                    visible: keyRow.modelData.hasKey
                    anchors.verticalCenter: parent?.verticalCenter
                    iconName: "delete"
                    tooltipText: I18n.tr("Remove key", "artist info API key action")
                    Accessible.name: tooltipText
                    onClicked: SettingsService.setArtistInfoKey(keyRow.modelData.id, "")
                }
            }
        }

        SettingsToggleRow {
            objectName: "similarArtistsRow"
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
            objectName: "onlineSearchRow"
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
            objectName: "checkReleasesRow"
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
            objectName: "skipNonMusicRow"
            enabled: root.online
            visible: OnlineServices.searchable && SettingsService.has("skipNonMusic")
            unavailableReason: root.serviceFirst
            iconName: "fast_forward"
            text: I18n.tr("Skip parts without music", "setting: jump over the parts of music videos without music")
            keywords: "sponsorblock intro outro music video"
            description: root.online ? I18n.tr("Asks SponsorBlock about played music videos.", "skip parts without music setting description") : root.onlineFirst
            checked: root.settings.skipNonMusic === true
            onToggled: value => SettingsService.setSetting("skipNonMusic", value)
        }

        // part of the online library, so the switch above doesn't stop it
        SettingsRow {
            objectName: "aiCheckRow"
            visible: root.checkedLibrary !== ""
            unavailableReason: root.serviceFirst
            iconName: "auto_awesome"
            title: I18n.tr("AI label check", "online services setting: looks up which online songs are AI-generated")
            keywords: "hide known ai songs blocklist"
            subtitle: I18n.tr("Asks YouTube Music about shown songs and GitHub for a blocklist.", "AI label check description")
            clickable: true
            showChevron: true
            onClicked: Router.openSettings("libraries/" + root.checkedLibrary)
        }
    }

    SettingsCard {
        title: I18n.tr("Tells a service", "online services settings section: where plays are reported")

        PageToggleRow {
            enabled: root.online
            objectName: "scrobblingRow"
            page: "scrobble"
            iconName: "podcasts"
            title: I18n.tr("Scrobbling", "scrobbling: feature and settings tab")
            subtitle: !root.online ? root.onlineFirst : OnlineServices.hasAccount ? I18n.tr("Sends played tracks to ListenBrainz and Last.fm.", "scrobbling switch description") : I18n.tr("Sign in on the Scrobbling page first.", "why a library's scrobbling setting is unavailable")
            switchEnabled: OnlineServices.hasAccount
            checked: OnlineServices.scrobbling
            onToggled: value => OnlineServices.setScrobbling(value)
        }

        PageToggleRow {
            enabled: root.online
            objectName: "discordRow"
            page: "integrations"
            iconName: "extension"
            title: I18n.tr("Discord Rich Presence", "integrations setting")
            subtitle: root.online ? I18n.tr("Shows the playing track on the Discord profile.", "discord presence description") : root.onlineFirst
            checked: root.settings.discordPresence
            onToggled: value => SettingsService.setSetting("discordPresence", value)
        }

        SettingsToggleRow {
            objectName: "reportPlaysRow"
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
                    return I18n.tr("Turned off after songs were refused to the account.", "why the app turned reporting plays off");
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

        // goes to the library's own server, so the switch for online services doesn't stop it
        Repeater {
            model: CatalogService.libraries.filter(l => l.syncQueue !== undefined)

            SettingsToggleRow {
                id: queueRow
                required property var modelData
                property var pending: null
                objectName: "syncQueueRow"
                width: parent?.width ?? 0
                iconName: "queue_music"
                text: I18n.tr("Sync play queue", "library setting")
                keywords: "resume handoff"
                description: CatalogService.manyLibraries ? I18n.tr("Replaces the queue saved on %1.", "setting description, %1 is a server library's name").arg(modelData.name) : I18n.tr("Replaces the queue saved on the server.", "description of the Sync play queue library setting")
                toggling: pending !== null
                checked: pending ?? modelData.syncQueue
                onToggled: value => {
                    // the delegate is rebuilt once the list reports the value
                    const self = queueRow;
                    pending = value;
                    CatalogService.setLibraryOptions(modelData.id, {
                        "syncQueue": value
                    }, reply => {
                        if (self)
                            self.pending = null;
                        if (reply.error)
                            DaemonBridge.notice(I18n.tr("Couldn't change the library", "toast when turning a library on or off fails"));
                    });
                }
            }
        }
    }

    BlockedCard {}
}
