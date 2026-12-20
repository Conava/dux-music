import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules.Settings

SetupStep {
    id: root

    readonly property var settings: PlayerService.settings
    readonly property var replayGainModes: ["off", "track", "album"]
    readonly property string mpvNote: I18n.tr("Requires mpv.", "why a playback setting is unavailable")
    readonly property real cardWidth: wide ? (width - Theme.spacingL) / 2 : width
    readonly property bool eqUsable: SettingsService.canRoute && settings.equalizer.enabled

    Flow {
        width: root.width
        spacing: Theme.spacingL

        SettingsCard {
            width: root.cardWidth
            title: I18n.tr("Volume", "audio volume: settings section, slider")

            SettingsButtonGroupRow {
                objectName: "replayGainRow"
                text: I18n.tr("Normalize volume", "playback setting: ReplayGain mode")
                description: I18n.tr("Uses ReplayGain tags.", "playback setting description")
                model: [I18n.tr("Off", "option that turns something off"), I18n.tr("Track", "replaygain mode"), I18n.tr("Album", "an album: page label, list column, ReplayGain mode")]
                currentIndex: root.replayGainModes.indexOf(root.settings.replayGain)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        PlayerService.setSetting("replayGain", root.replayGainModes[index]);
                }
            }
        }

        SettingsCard {
            width: root.cardWidth
            title: I18n.tr("Output", "playback settings section label")

            SettingsToggleRow {
                objectName: "pauseOnDisconnectRow"
                text: I18n.tr("Pause when the output disconnects", "playback device setting")
                checked: OutputService.pauseOnDisconnect
                onToggled: value => OutputService.setPauseOnDisconnect(value)
            }
        }
    }

    // two cards side by side while the step is wide, so the step fits the default window
    Flow {
        width: root.width
        spacing: Theme.spacingL

        SettingsCard {
            width: root.cardWidth
            title: I18n.tr("Equalizer", "playback settings section label")

            SettingsToggleRow {
                objectName: "eqRow"
                text: I18n.tr("Use the equalizer", "equalizer switch")
                description: SettingsService.canRoute ? Phrases.equalizerNote() : root.mpvNote
                enabled: SettingsService.canRoute
                descriptionColor: PlayerService.equalizerState === "unavailable" ? Theme.error : Theme.surfaceVariantText
                checked: root.eqUsable
                onToggled: value => PlayerService.setSetting("equalizer", {
                        "enabled": value
                    })
            }

            SettingsRow {
                id: presetRow
                objectName: "eqPresetRow"
                title: I18n.tr("Preset", "equalizer setting")
                enabled: root.eqUsable

                DDropdown {
                    id: presetDropdown
                    enabled: presetRow.enabled
                    dropdownWidth: SettingsMetrics.dropdownWidth
                    options: PlayerService.eqPresetIds.map(id => Phrases.eqPresetLabel(id)).concat([I18n.tr("Custom", "option for your own values")])
                    optionValues: PlayerService.eqPresetIds.concat(["custom"])
                    onValueChanged: value => {
                        if (value !== "custom")
                            PlayerService.setEqualizerPreset(value);
                    }
                }

                Binding {
                    target: presetDropdown
                    property: "currentValue"
                    value: root.settings.equalizer.preset
                }
            }
        }

        SettingsCard {
            width: root.cardWidth
            title: I18n.tr("Transitions", "playback settings section label")

            SettingsToggleRow {
                objectName: "crossfadeRow"
                text: I18n.tr("Crossfade", "playback setting")
                description: SettingsService.canCrossfade ? "" : root.mpvNote
                enabled: SettingsService.canCrossfade
                checked: SettingsService.canCrossfade && root.settings.crossfade.enabled
                onToggled: value => PlayerService.setSetting("crossfade", {
                        "enabled": value
                    })
            }

            SettingsSliderRow {
                text: I18n.tr("Crossfade duration", "playback setting")
                description: SettingsService.canCrossfade ? "" : root.mpvNote
                enabled: SettingsService.canCrossfade && root.settings.crossfade.enabled
                minimum: 1
                maximum: 12
                unit: I18n.tr("s", "unit suffix for seconds")
                value: root.settings.crossfade.seconds
                onSliderDragFinished: finalValue => PlayerService.setSetting("crossfade", {
                        "seconds": finalValue
                    })
            }
        }
    }
}
