import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// The equalizer preset of what plays: the user's own, the built-in ones and Custom.
DDropdown {
    id: root

    readonly property var own: PlayerService.eqOwnPresets
    readonly property var sound: PlayerService.eqSound

    dropdownWidth: SettingsMetrics.dropdownWidth
    options: own.concat(PlayerService.eqPresetIds.map(id => Phrases.eqPresetLabel(id)), [I18n.tr("Custom", "option for your own values")])
    optionValues: own.concat(PlayerService.eqPresetIds, ["custom"])
    onValueChanged: value => {
        if (value !== "custom")
            PlayerService.setEqualizerPreset(value);
    }

    // a binding of its own: a pick drops a plain one
    readonly property Binding shown: Binding {
        target: root
        property: "currentValue"
        value: root.sound.own || root.sound.preset
    }
}
