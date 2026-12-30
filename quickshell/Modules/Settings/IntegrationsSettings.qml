pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules
import "../../Services/OnlineServices.js" as Online

SettingsPage {
    id: root

    // runtime only: each visit starts collapsed
    property bool discordExpanded: false
    readonly property bool discordOn: SettingsService.settings.discordPresence
    readonly property bool discordOpen: discordOn && discordExpanded
    readonly property var discordSample: PlayerService.current ?? CatalogService.sampleTrack()
    readonly property bool discordFromServer: SettingsService.settings.discordCoverServer
    // the album and the source the preview shows a cover from, "" when it shows the logo
    readonly property string discordCoverAlbum: discordOpen && SettingsService.settings.discordCover && (discordSample?.album ?? "") !== "" ? [discordFromServer, discordSample.library, discordSample.albumId, discordSample.coverId, discordSample.albumArtist, discordSample.artist, discordSample.album].join("\n") : ""
    property string discordImage: ""
    readonly property bool artistInfoOn: SettingsService.artistInfoKnown && SettingsService.settings.artistInfoOnline
    readonly property var infoProviders: SettingsService.artistInfo.providers ?? []
    readonly property var keyProviders: infoProviders.filter(p => p.needsKey)
    readonly property var infoNames: Online.serviceNames(infoProviders)
    readonly property string infoServices: infoNames.length < 2 ? infoNames.join("") : I18n.tr("%1 and %2", "the last two names of a list, %1 is the names before").arg(infoNames.slice(0, -1).join(", ")).arg(infoNames[infoNames.length - 1])
    readonly property string keysDisabled: artistInfoOn ? "" : SettingsService.artistInfoKnown ? I18n.tr("Turn on artist info first.", "why the artist info API keys are disabled") : PlayerService.unavailableText

    onDiscordCoverAlbumChanged: {
        discordImage = "";
        askDiscordCover();
    }

    function askDiscordCover() {
        const album = discordCoverAlbum;
        if (album === "")
            return;
        SettingsService.discordCover(discordSample, discordFromServer, url => {
            if (root.discordCoverAlbum === album)
                root.discordImage = url;
        });
    }

    Connections {
        target: SettingsService

        function onDiscordCoverFound() {
            if (root.discordImage === "")
                root.askDiscordCover();
        }
    }

    SettingsCard {
        SettingsRow {
            objectName: "discordRow"
            title: I18n.tr("Discord Rich Presence", "integrations setting")
            subtitle: I18n.tr("Shows the playing track on the Discord profile.", "discord presence description")
            keywords: "discord status activity"
            clickable: root.discordOn
            Accessible.role: Accessible.Button
            Accessible.checkable: root.discordOn
            Accessible.checked: root.discordOpen
            onClicked: root.discordExpanded = !root.discordExpanded

            DToggle {
                anchors.verticalCenter: parent.verticalCenter
                hideText: true
                text: I18n.tr("Discord Rich Presence", "integrations setting")
                checked: root.discordOn
                onToggled: value => SettingsService.setSetting("discordPresence", value)
            }

            // keeps its room while off so the switch doesn't move
            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                opacity: root.discordOn ? 1 : 0
                name: root.discordOpen ? "expand_less" : "expand_more"
                size: Theme.iconSize
                color: Theme.surfaceVariantText
            }
        }

        SettingsToggleRow {
            objectName: "discordCoverRow"
            enabled: root.discordOn
            text: I18n.tr("Show album cover", "discord presence setting")
            keywords: "discord artwork musicbrainz"
            description: !root.discordOn ? I18n.tr("Turn on Discord Rich Presence first.", "why the Discord album cover switch is disabled") : root.discordFromServer ? I18n.tr("Shows a logo when no public cover is available.", "discord album cover description with covers from the server") : I18n.tr("Sends artist and album to MusicBrainz.", "discord album cover description")
            checked: SettingsService.settings.discordCover
            onToggled: value => SettingsService.setSetting("discordCover", value)
        }

        SettingsToggleRow {
            visible: root.discordOpen
            searchable: false
            enabled: SettingsService.settings.discordCover
            text: I18n.tr("Covers from the server", "discord presence setting")
            description: I18n.tr("More reliable, but shows the server address on the profile.", "discord server cover description")
            checked: root.discordFromServer
            onToggled: value => SettingsService.setSetting("discordCoverServer", value)
        }

        TemplateRow {
            visible: root.discordOpen
            searchable: false
            showPreview: false
            title: I18n.tr("First line", "discord presence template")
            template: SettingsService.settings.discordDetails
            onEdited: value => SettingsService.setSetting("discordDetails", value)
        }

        TemplateRow {
            visible: root.discordOpen
            searchable: false
            showPreview: false
            title: I18n.tr("Second line", "discord presence template")
            template: SettingsService.settings.discordState
            onEdited: value => SettingsService.setSetting("discordState", value)
        }

        TemplateRow {
            visible: root.discordOpen
            searchable: false
            showPreview: false
            title: I18n.tr("Third line", "discord presence template")
            template: SettingsService.settings.discordLargeText
            onEdited: value => SettingsService.setSetting("discordLargeText", value)
        }

        SettingsRow {
            visible: root.discordOpen
            searchable: false
            title: I18n.tr("Profile status", "discord presence setting: the text after the icon on the profile")

            DDropdown {
                id: discordStatusDropdown
                dropdownWidth: SettingsMetrics.dropdownWidth
                options: [I18n.tr("App name", "discord profile status option"), I18n.tr("First line", "discord presence template"), I18n.tr("Second line", "discord presence template")]
                optionValues: ["name", "details", "state"]
                onValueChanged: value => SettingsService.setSetting("discordStatus", value)
            }

            Binding {
                target: discordStatusDropdown
                property: "currentValue"
                value: SettingsService.settings.discordStatus
            }
        }

        SettingsRow {
            visible: root.discordOpen
            searchable: false
            title: I18n.tr("Preview", "discord card preview")

            body: DiscordCard {
                playing: PlayerService.playing && root.discordSample === PlayerService.current
                position: PlayerService.position
                duration: root.discordSample === PlayerService.current && PlayerService.duration > 0 ? PlayerService.duration : (root.discordSample?.duration ?? 0)
                detailsText: UiConfig.templateText(SettingsService.settings.discordDetails, root.discordSample)
                stateText: UiConfig.templateText(SettingsService.settings.discordState, root.discordSample)
                largeText: UiConfig.templateText(SettingsService.settings.discordLargeText, root.discordSample)
                image: root.discordImage
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Artist info", "online lookup of artist biographies and pictures: settings card and link")

        SettingsToggleRow {
            objectName: "artistInfoRow"
            text: I18n.tr("Look up artist info online", "general setting")
            keywords: "biography image api key fanart"
            description: SettingsService.artistInfoKnown ? I18n.tr("Sends artist names to %1.", "artist info setting description, %1 lists online services").arg(root.infoServices) : PlayerService.unavailableText
            enabled: SettingsService.artistInfoKnown
            checked: SettingsService.settings.artistInfoOnline
            onToggled: value => SettingsService.setSetting("artistInfoOnline", value)
        }

        Repeater {
            model: root.keyProviders

            SettingsFieldRow {
                id: keyRow
                required property var modelData
                objectName: "artistKeyRow"
                width: parent?.width ?? 0
                enabled: root.artistInfoOn
                title: I18n.tr("%1 API key", "artist info API key field title, %1 is the service's name").arg(modelData.name)
                keywords: "api key fanart"
                subtitle: root.keysDisabled || I18n.tr("Adds artist pictures.", "what an artist info API key is for") + " " + (modelData.hasKey ? I18n.tr("Key stored in the system keyring", "artist info API key state") : I18n.tr("No key set", "artist info API key state"))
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
    }
}
