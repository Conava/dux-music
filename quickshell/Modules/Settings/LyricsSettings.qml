pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets

SettingsPage {
    id: root

    readonly property var providers: PlayerService.lyricsProviders
    readonly property bool serverLyrics: CatalogService.libraries.some(l => (l.capabilities ?? []).indexOf("lyrics") >= 0)
    // the server row is hidden without a library that has lyrics; the list shows the rest and keeps the full order
    readonly property var shownIndices: root.providers.map((p, i) => i).filter(i => root.serverLyrics || root.providers[i].id !== "server")
    readonly property var shownProviders: root.shownIndices.map(i => root.providers[i])

    // indices are positions in the shown list; a hidden entry keeps its place in the full order
    function moveShown(indices) {
        const order = root.providers.map((p, i) => i);
        const placed = indices.map(i => root.shownIndices[i]);
        let next = 0;
        for (let pos = 0; pos < order.length; pos++) {
            if (root.shownIndices.indexOf(pos) >= 0)
                order[pos] = placed[next++];
        }
        PlayerService.moveLyricsProviders(order);
    }

    SettingsPageIntro {
        text: I18n.tr("Lyrics files and tags first, then the providers below.", "lyrics settings intro")
    }

    SettingsCard {
        SettingsToggleRow {
            text: I18n.tr("Show lyrics", "lyrics master setting")
            checked: SettingsService.settings.lyrics
            onToggled: value => SettingsService.setSetting("lyrics", value)
        }

        SettingsToggleRow {
            objectName: "onlineLyricsRow"
            text: I18n.tr("Online lyrics", "setting: ask the lyrics providers")
            description: SettingsService.settings.lyrics ? I18n.tr("Sends title, artist, album and length to lyrics providers.", "online lyrics setting description") : I18n.tr("Turn on Show lyrics first.", "why the online lyrics switch is disabled")
            enabled: SettingsService.settings.lyrics
            checked: OnlineServices.lyrics
            onToggled: value => OnlineServices.setLyrics(value)
        }

        SettingsToggleRow {
            text: I18n.tr("Match timing to the audio", "lyrics setting")
            keywords: "sync offset delay early late"
            description: SettingsService.ffmpeg ? I18n.tr("Aligns word and syllable timing to the singing in tracks stored on this device.", "lyrics setting description") : I18n.tr("Requires ffmpeg to read the audio.", "why the lyrics audio timing setting is unavailable")
            enabled: SettingsService.settings.lyrics && SettingsService.ffmpeg
            checked: SettingsService.settings.lyricsAudioTiming
            onToggled: value => SettingsService.setSetting("lyricsAudioTiming", value)
        }
    }

    SettingsCard {
        enabled: SettingsService.settings.lyrics
        title: I18n.tr("Display", "lyrics settings section label")

        SettingsButtonGroupRow {
            text: I18n.tr("Text size", "appearance setting")
            keywords: "font"
            model: [I18n.tr("Small", "size option"), I18n.tr("Medium", "size option"), I18n.tr("Large", "size option")]
            currentIndex: ["s", "m", "l"].indexOf(UiConfig.lyricsTextSize)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    UiConfig.setLyricsDisplay({
                        "textSize": ["s", "m", "l"][index]
                    });
            }
        }

        SettingsToggleRow {
            text: I18n.tr("Word and syllable sync", "lyrics setting")
            keywords: "karaoke synced word by word"
            description: I18n.tr("Highlights each word or syllable as it's sung.", "lyrics setting description")
            checked: UiConfig.lyricsWordSync
            onToggled: value => UiConfig.setLyricsDisplay({
                    "wordSync": value
                })
        }

        SettingsToggleRow {
            text: I18n.tr("Latin letters", "switch showing a reading in Latin letters below lyrics in other scripts")
            keywords: "romanization romaji pinyin transliteration korean chinese cyrillic russian greek"
            description: I18n.tr("Shown under Korean, Chinese, Cyrillic and Greek lines.", "lyrics setting description")
            checked: UiConfig.lyricsLatin
            onToggled: value => UiConfig.setLyricsDisplay({
                    "latin": value
                })
        }
    }

    SectionLabel {
        text: I18n.tr("Providers", "lyrics settings section label")
    }

    DReorderList {
        id: list
        enabled: SettingsService.settings.lyrics
        width: parent.width
        model: root.shownProviders
        flickable: root
        onReordered: indices => root.moveShown(indices)

        delegate: ReorderRow {
            id: entry
            required property var modelData
            readonly property string name: modelData.id === "server" ? I18n.tr("Server", "details field: the server address") : modelData.name
            // found by the settings search
            readonly property bool isSettingsEntry: true
            readonly property string title: name
            view: list
            label: name
            onClicked: PlayerService.setLyricsProviderEnabled(modelData.id, !modelData.enabled)

            StyledText {
                anchors.left: entry.handle.right
                anchors.leftMargin: Theme.spacingS
                anchors.right: toggle.left
                anchors.verticalCenter: parent.verticalCenter
                text: entry.name
                font.pixelSize: Theme.fontSizeMedium
                color: entry.contentColor
                opacity: entry.modelData.enabled ? 1 : Theme.disabledOpacity
                horizontalAlignment: Text.AlignLeft
            }

            DToggle {
                id: toggle
                anchors.right: parent.right
                anchors.rightMargin: SettingsMetrics.rowPaddingH
                anchors.verticalCenter: parent.verticalCenter
                hideText: true
                text: entry.name
                checked: entry.modelData.enabled
                onToggled: value => PlayerService.setLyricsProviderEnabled(entry.modelData.id, value)
            }
        }
    }
}
