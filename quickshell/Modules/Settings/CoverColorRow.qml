import QtQuick
import qs.Common

// Where the album cover colors the app.
SettingsButtonGroupRow {
    readonly property var modes: ["off", "nowPlaying", "app"]

    text: I18n.tr("Color from the cover", "appearance setting: album art colors")
    keywords: "album art dynamic theme"
    model: [I18n.tr("Off", "option that turns something off"), I18n.tr("Now playing", "settings sidebar tab label"), I18n.tr("Whole app", "cover color option: album art colors everywhere")]
    currentIndex: Math.max(0, modes.indexOf(SettingsData.artColorMode))
    onSelectionChanged: (index, selected) => {
        if (selected)
            SettingsData.artColorMode = modes[index];
    }
}
