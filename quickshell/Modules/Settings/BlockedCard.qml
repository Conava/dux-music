pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules

// what never comes up by itself
SettingsCard {
    id: root

    title: I18n.tr("Blocked songs and artists", "online services settings section")
    keywords: "block unblock hidden suggestions recommendations dislike"

    Repeater {
        model: BlockService.songs

        SettingsRow {
            id: songRow
            required property var modelData
            title: modelData.title || modelData.id
            searchable: false
            subtitle: CatalogService.manyLibraries ? Phrases.joinAll([modelData.artist, CatalogService.libraryName(modelData.library)]) : modelData.artist
            iconName: "music_note"
            iconColor: Theme.surfaceVariantText

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Unblock", "menu action that takes a block back")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: BlockService.unblockSong(songRow.modelData)
            }
        }
    }

    Repeater {
        model: BlockService.artists

        SettingsRow {
            id: artistRow
            required property var modelData
            title: modelData.artist || modelData.artistId
            searchable: false
            subtitle: CatalogService.manyLibraries ? CatalogService.libraryName(modelData.library) : ""
            iconName: "artist"
            iconColor: Theme.surfaceVariantText

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Unblock", "menu action that takes a block back")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: BlockService.unblockArtist(artistRow.modelData)
            }
        }
    }

    SettingsEmptyRow {
        visible: BlockService.songs.length === 0 && BlockService.artists.length === 0
        title: I18n.tr("Nothing blocked", "empty list of blocked songs and artists")
    }
}
