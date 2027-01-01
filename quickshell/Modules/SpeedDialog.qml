import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules.Settings

WindowDialog {
    id: root

    readonly property var speeds: PlayerMetrics.playbackSpeeds

    opened: Router.speedPickerOpen
    title: I18n.tr("Playback speed", "now playing button")
    supportingText: SettingsService.canChangeSpeed ? "" : I18n.tr("Requires mpv.", "why a playback setting is unavailable")
    acceptEnabled: false
    onRejected: Router.speedPickerOpen = false

    DButtonGroup {
        model: root.speeds.map(s => I18n.tr("%1×", "playback speed option").arg(s))
        enabled: SettingsService.canChangeSpeed
        currentIndex: root.speeds.indexOf(PlayerService.effectiveSpeed)
        onSelectionChanged: (index, selected) => {
            if (selected)
                PlayerService.setSetting("speed", root.speeds[index]);
        }
    }

    SettingsGroup {
        width: parent.width

        SettingsToggleRow {
            objectName: "preservePitch"
            searchable: false
            text: I18n.tr("Preserve pitch", "playback speed switch")
            description: SettingsService.canPreservePitch || !SettingsService.canChangeSpeed ? "" : I18n.tr("Requires mpv.", "why a playback setting is unavailable")
            enabled: SettingsService.canPreservePitch
            checked: SettingsService.canPreservePitch && SettingsService.settings.preservePitch
            onToggled: value => PlayerService.setSetting("preservePitch", value)
        }
    }

    actions: [
        DButton {
            text: I18n.tr("Close", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: Router.speedPickerOpen = false
        }
    ]
}
