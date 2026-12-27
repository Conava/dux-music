pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

SettingsPage {
    id: root

    readonly property var settings: PlayerService.settings
    readonly property var replayGainModes: ["off", "track", "album"]
    readonly property var continueModes: ["off", "random", "similar"]
    readonly property string ffmpegNote: I18n.tr("Requires ffmpeg to measure the silence.", "why the skip silence setting is unavailable")
    readonly property string mpvNote: I18n.tr("Requires mpv.", "why a playback setting is unavailable")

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
            objectName: "skipNonMusicRow"
            visible: OnlineServices.searchable && SettingsService.has("skipNonMusic")
            unavailableReason: I18n.tr("Add a YouTube Music source first.", "why a setting of the online service is hidden")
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

    EqualizerCard {
        host: root
    }

    SettingsCard {
        title: I18n.tr("Queue", "playback settings section label")

        SettingsButtonGroupRow {
            text: I18n.tr("Keep playing", "playback setting and queue menu toggle: similar songs follow when the queue runs out")
            keywords: "autoplay repeat stop queue ends"
            description: I18n.tr("Fills the queue when it runs out.", "playback setting description")
            model: [I18n.tr("Off", "auto-continue option"), I18n.tr("Random", "auto-continue option"), I18n.tr("Similar", "auto-continue option")]
            currentIndex: root.continueModes.indexOf(root.settings.autoContinue)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    PlayerService.setSetting("autoContinue", root.continueModes[index]);
            }
        }
    }
}
