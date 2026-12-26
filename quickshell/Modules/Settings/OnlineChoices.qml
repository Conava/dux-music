import QtQuick
import qs.Common
import qs.Services

// The choices about online services and the listening history that the setup and the one-time notice ask.
Column {
    id: root

    function focusFirst() {
        (group.firstRow as Item)?.forceActiveFocus();
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingM

    SettingsGroup {
        id: group
        width: parent.width

        SettingsToggleRow {
            objectName: "choiceOnlineSearch"
            visible: OnlineServices.searchable && SettingsService.has("onlineSearch")
            searchable: false
            iconName: "search"
            text: I18n.tr("YouTube Music in search", "setting: show the online catalog's results in search")
            description: I18n.tr("Sends search words to YouTube Music.", "online search setting description")
            checked: UiConfig.onlineSearchOn
            onToggled: value => UiConfig.setOnlineSearch(value)
        }

        SettingsToggleRow {
            objectName: "choiceSimilarArtists"
            visible: SettingsService.has("similarArtistsOnline")
            searchable: false
            iconName: "groups"
            text: I18n.tr("Similar artists", "setting: ask ListenBrainz for artists similar to those played")
            description: I18n.tr("Sends artist names to ListenBrainz and MusicBrainz.", "similar artists setting description")
            checked: SettingsService.settings.similarArtistsOnline === true
            onToggled: value => SettingsService.setSetting("similarArtistsOnline", value)
        }

        SettingsToggleRow {
            objectName: "choiceHistory"
            visible: SettingsService.has("recordHistory")
            searchable: false
            iconName: "history"
            text: I18n.tr("Listening history", "setting: record plays and skips on this device")
            description: I18n.tr("Stays on this device.", "listening history setting description in the setup")
            checked: SettingsService.settings.recordHistory === true
            onToggled: value => SettingsService.setSetting("recordHistory", value)
        }
    }

    SettingsPageIntro {
        text: I18n.tr("Change later in Settings > Online services.", "where the choices about online services are found again")
    }
}
