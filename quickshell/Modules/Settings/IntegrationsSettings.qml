pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules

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

        SettingsToggleRow {
            visible: root.discordOpen
            searchable: false
            text: I18n.tr("Show album cover", "discord presence setting")
            description: root.discordFromServer ? I18n.tr("Libraries without public covers show the logo.", "discord album cover description with covers from the server") : I18n.tr("Sends artist and album to MusicBrainz.", "discord album cover description")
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

        SettingsRow {
            visible: root.discordOpen
            searchable: false
            title: I18n.tr("Preview", "discord card preview")

            body: DiscordCard {
                playing: PlayerService.playing && root.discordSample === PlayerService.current
                position: PlayerService.position
                duration: root.discordSample === PlayerService.current && PlayerService.duration > 0 ? PlayerService.duration : (root.discordSample?.duration ?? 0)
                detailsText: UiConfig.templateText(SettingsService.settings.discordDetails, root.discordSample, false)
                stateText: UiConfig.templateText(SettingsService.settings.discordState, root.discordSample, false)
                largeText: UiConfig.templateText(SettingsService.settings.discordLargeText, root.discordSample, false)
                image: root.discordImage
            }
        }
    }
}
