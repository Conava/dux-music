pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules

SettingsPage {
    id: root

    readonly property var settings: PlayerService.settings
    readonly property var replayGainModes: ["off", "track", "album"]
    readonly property var continueModes: ["off", "random", "similar"]
    readonly property string ffmpegNote: I18n.tr("Requires ffmpeg to measure the silence.", "why the skip silence setting is unavailable")
    readonly property string mpvNote: I18n.tr("Requires mpv.", "why a playback setting is unavailable")
    readonly property bool eqUsable: SettingsService.canRoute && settings.equalizer.enabled

    SettingsCard {
        title: I18n.tr("Transitions", "playback settings section label")

        SettingsToggleRow {
            text: I18n.tr("Gapless playback", "playback setting")
            checked: root.settings.gapless
            onToggled: value => PlayerService.setSetting("gapless", value)
        }

        // without mpv the rows show what plays (off, 1×) and keep the saved choice for when mpv is back
        SettingsToggleRow {
            text: I18n.tr("Crossfade", "playback setting")
            keywords: "fade"
            description: SettingsService.canCrossfade ? "" : root.mpvNote
            enabled: SettingsService.canCrossfade
            checked: SettingsService.canCrossfade && root.settings.crossfade.enabled
            onToggled: value => PlayerService.setSetting("crossfade", {
                    "enabled": value
                })
        }

        SettingsSliderRow {
            text: I18n.tr("Crossfade duration", "playback setting")
            keywords: "fade"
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

        SettingsToggleRow {
            visible: SettingsService.canFade
            text: I18n.tr("Fade on pause", "playback setting")
            keywords: "resume soft"
            checked: root.settings.fadeOnPause
            onToggled: value => PlayerService.setSetting("fadeOnPause", value)
        }

        SettingsToggleRow {
            text: I18n.tr("Skip silence", "playback setting")
            keywords: "trim start end"
            description: SettingsService.ffmpeg ? "" : root.ffmpegNote
            enabled: SettingsService.ffmpeg
            checked: root.settings.skipSilence
            onToggled: value => PlayerService.setSetting("skipSilence", value)
        }

        SettingsToggleRow {
            visible: OnlineServices.searchable && SettingsService.has("skipNonMusic")
            unavailableReason: I18n.tr("Add a YouTube Music library first.", "why a setting of the online service is hidden")
            enabled: !OnlineServices.off
            text: I18n.tr("Skip parts without music", "setting: jump over the parts of music videos without music")
            keywords: "sponsorblock intro outro music video"
            description: OnlineServices.off ? I18n.tr("Turn on online services first.", "why a setting of an online service is disabled") : I18n.tr("Asks SponsorBlock about played music videos.", "skip parts without music setting description")
            checked: root.settings.skipNonMusic === true
            onToggled: value => PlayerService.setSetting("skipNonMusic", value)
        }
    }

    SettingsCard {
        visible: SettingsService.sleepInhibit
        title: I18n.tr("Power", "playback settings section label")

        SettingsToggleRow {
            text: I18n.tr("Prevent suspend while playing", "playback setting")
            keywords: "sleep inhibit awake"
            description: I18n.tr("The screen can still turn off.", "playback setting description")
            checked: root.settings.keepAwake
            onToggled: value => PlayerService.setSetting("keepAwake", value)
        }
    }

    SettingsCard {
        title: I18n.tr("Volume", "audio volume: settings section, slider")

        SettingsButtonGroupRow {
            text: I18n.tr("Normalize volume", "playback setting: ReplayGain mode")
            keywords: "replaygain loudness"
            description: I18n.tr("Uses ReplayGain tags.", "playback setting description")
            model: [I18n.tr("Off", "option that turns something off"), I18n.tr("Track", "replaygain mode"), I18n.tr("Album", "an album: page label, list column, ReplayGain mode")]
            currentIndex: root.replayGainModes.indexOf(root.settings.replayGain)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    PlayerService.setSetting("replayGain", root.replayGainModes[index]);
            }
        }

        SettingsButtonGroupRow {
            text: I18n.tr("Volume controls", "playback setting: what the volume slider changes")
            keywords: "system"
            description: SettingsService.systemVolume ? I18n.tr("System volume changes the volume of the default output.", "playback setting description") : I18n.tr("System volume requires wpctl (WirePlumber).", "why the system volume option is unavailable")
            enabled: SettingsService.systemVolume || root.settings.volumeTarget === "system"
            model: [I18n.tr("App volume", "volume controls option"), I18n.tr("System volume", "volume controls option")]
            currentIndex: root.settings.volumeTarget === "system" ? 1 : 0
            onSelectionChanged: (index, selected) => {
                if (selected)
                    PlayerService.setSetting("volumeTarget", index === 1 ? "system" : "app");
            }
        }

        SettingsToggleRow {
            text: I18n.tr("Allow volume above 100%", "playback setting")
            keywords: "boost amplify"
            description: I18n.tr("Up to 130%. Loud tracks may distort.", "playback setting description")
            checked: root.settings.allowVolumeBoost
            onToggled: value => PlayerService.setSetting("allowVolumeBoost", value)
        }
    }

    SettingsCard {
        title: I18n.tr("Equalizer", "playback settings section label")

        SettingsToggleRow {
            text: I18n.tr("Use the equalizer", "equalizer switch")
            keywords: "eq"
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
            title: I18n.tr("Preset", "equalizer setting")
            keywords: "eq"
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

        // one row per band; DCommon has no vertical slider for the usual fader look
        SettingsRow {
            enabled: root.eqUsable
            title: I18n.tr("Bands", "equalizer setting")
            keywords: "eq bass treble"
            subtitle: I18n.tr("Changing a band switches the preset to Custom.", "equalizer setting description")

            body: SettingsSection {
                Column {
                    width: parent.width
                    spacing: Theme.spacingXS

                    Repeater {
                        model: PlayerService.eqBands

                        Row {
                            id: band
                            required property int modelData
                            required property int index
                            readonly property string label: modelData >= 1000 ? I18n.tr("%1 kHz", "equalizer band").arg(modelData / 1000) : I18n.tr("%1 Hz", "equalizer band").arg(modelData)
                            width: parent.width
                            spacing: Theme.spacingM

                            StyledText {
                                anchors.verticalCenter: parent.verticalCenter
                                width: PlayerMetrics.eqBandLabelWidth
                                text: band.label
                                font.pixelSize: Theme.fontSizeSmall
                                color: Theme.surfaceVariantText
                            }

                            DSlider {
                                id: bandSlider
                                anchors.verticalCenter: parent.verticalCenter
                                width: parent.width - PlayerMetrics.eqBandLabelWidth - gain.width - parent.spacing * 2
                                size: "s"
                                minimum: -12
                                maximum: 12
                                unit: I18n.tr(" dB", "unit suffix for decibels")
                                enabled: root.eqUsable
                                wheelEnabled: false
                                showValue: false
                                Accessible.name: band.label
                                // the daemon applies changes live, so the band is heard while dragging
                                onSliderValueChanged: newValue => PlayerService.setEqualizerBand(band.index, newValue)

                                Binding on value {
                                    value: root.settings.equalizer.bands[band.index]
                                    when: !bandSlider.isDragging
                                    restoreMode: Binding.RestoreNone
                                }
                            }

                            NumericText {
                                id: gain
                                anchors.verticalCenter: parent.verticalCenter
                                width: Math.ceil(reservedWidth)
                                isMonospace: false
                                text: (bandSlider.value > 0 ? "+" : "") + bandSlider.formatValue(bandSlider.value)
                                reserveText: "+" + bandSlider.formatValue(bandSlider.maximum)
                                font.pixelSize: Theme.fontSizeSmall
                                color: Theme.surfaceVariantText
                                opacity: bandSlider.enabled ? 1 : Theme.disabledOpacity
                                horizontalAlignment: Text.AlignRight
                            }
                        }
                    }
                }
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Queue", "playback settings section label")

        SettingsButtonGroupRow {
            text: I18n.tr("When the queue ends", "playback setting")
            keywords: "autoplay repeat stop"
            description: I18n.tr("Similar picks tracks by the artists, genres and playlists of this session.", "playback setting description")
            model: [I18n.tr("Stop", "auto-continue option"), I18n.tr("Random", "auto-continue option"), I18n.tr("Similar", "auto-continue option")]
            currentIndex: root.continueModes.indexOf(root.settings.autoContinue)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    PlayerService.setSetting("autoContinue", root.continueModes[index]);
            }
        }
    }
}
