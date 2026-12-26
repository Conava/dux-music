pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules
import qs.Widgets

// The equalizer: a preset, per output when wanted, a headphone correction and the ten bands.
SettingsCard {
    id: root

    // the page, which the dialogs cover the window of
    required property Item host

    readonly property var settings: PlayerService.settings
    readonly property var sound: PlayerService.eqSound
    readonly property var correction: sound.correction ?? null
    readonly property bool usable: SettingsService.canRoute && settings.equalizer.enabled
    readonly property string mpvNote: I18n.tr("Requires mpv.", "why a playback setting is unavailable")
    readonly property string outputName: {
        if (OutputService.eqOutput === "multi")
            return I18n.tr("Several outputs", "equalizer: the sound used while playing on several outputs");
        return OutputService.eqOutputName || I18n.tr("System default", "playback device name");
    }

    // the preset the delete dialog asks about
    property string doomed: ""

    // names a preset of the user's may not take
    function nameTaken(name: string): bool {
        const lower = name.toLocaleLowerCase();
        const labels = PlayerService.eqPresetIds.map(id => Phrases.eqPresetLabel(id)).concat(PlayerService.eqPresetIds, [I18n.tr("Custom", "option for your own values"), "custom"]);
        return PlayerService.eqOwnPresets.includes(name) || labels.some(l => l.toLocaleLowerCase() === lower);
    }

    function askName(title: string, initial: string, done: var): void {
        const dialog = nameDialog.get() as TextPromptDialog;
        dialog.ask(title, initial, I18n.tr("Save", "dialog confirm button"), name => {
            if (name === initial)
                return;
            if (root.nameTaken(name))
                DaemonBridge.notice(I18n.tr("Name already in use", "toast when an equalizer preset name is taken"));
            else
                done(name);
        });
    }

    function presetAction(id: string): void {
        const own = root.sound.own;
        switch (id) {
        case "save":
            askName(I18n.tr("Save preset", "dialog title: name the current equalizer sound"), "", name => PlayerService.changeEqualizer({
                    "save": name
                }));
            break;
        case "rename":
            askName(I18n.tr("Rename preset", "dialog title"), own, name => PlayerService.changeEqualizer({
                    "rename": {
                        "from": own,
                        "to": name
                    }
                }));
            break;
        case "delete":
            const dialog = deleteDialog.get() as ConfirmDialog;
            dialog.title = I18n.tr("Delete %1?", "delete an equalizer preset, %1 is its name").arg(own);
            root.doomed = own;
            dialog.ask();
            break;
        }
    }

    readonly property OnDemand nameDialog: OnDemand {
        TextPromptDialog {
            host: root.host
            maximumLength: 40
        }
    }

    readonly property OnDemand deleteDialog: OnDemand {
        ConfirmDialog {
            host: root.host
            confirmText: I18n.tr("Delete preset", "dialog confirm button")
            onConfirmed: PlayerService.changeEqualizer({
                "delete": root.doomed
            })
        }
    }

    readonly property PathPicker picker: PathPicker {
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Import correction", "file picker title: a headphone correction file")
        bucket: "equalizer"
        filters: ["*.txt"]
        onFileSelected: path => PlayerService.importCorrection(path)
    }

    title: I18n.tr("Equalizer", "playback settings section label")

    SettingsToggleRow {
        text: I18n.tr("Use the equalizer", "equalizer switch")
        keywords: "eq"
        description: SettingsService.canRoute ? Phrases.equalizerNote() : root.mpvNote
        enabled: SettingsService.canRoute
        descriptionColor: PlayerService.equalizerState === "unavailable" ? Theme.error : Theme.surfaceVariantText
        checked: root.usable
        onToggled: value => PlayerService.setSetting("equalizer", {
                "enabled": value
            })
    }

    SettingsToggleRow {
        objectName: "eqPerOutputRow"
        text: I18n.tr("Preset per output", "equalizer switch: every output has its own sound")
        keywords: "eq headphones speakers device"
        description: I18n.tr("Each output keeps its own sound.", "preset per output setting description")
        enabled: root.usable
        checked: root.settings.equalizer.perOutput === true
        onToggled: value => PlayerService.changeEqualizer({
                "perOutput": value
            })
    }

    SettingsRow {
        id: presetRow
        title: I18n.tr("Preset", "equalizer setting")
        subtitle: root.settings.equalizer.perOutput ? I18n.tr("For %1", "equalizer preset of one output, %1 is its name").arg(root.outputName) : ""
        keywords: "eq"
        enabled: root.usable

        EqPresetDropdown {
            anchors.verticalCenter: parent.verticalCenter
            enabled: presetRow.enabled
        }

        DIconButton {
            anchors.verticalCenter: parent.verticalCenter
            enabled: presetRow.enabled
            iconName: "more_vert"
            tooltipText: I18n.tr("Preset actions", "button that opens the save, rename and delete menu of equalizer presets")
            Accessible.name: tooltipText
            onClicked: menu.open(this)

            DMenu {
                id: menu
                model: [
                    {
                        "id": "save",
                        "icon": "add",
                        "text": I18n.tr("Save as preset…", "equalizer preset menu entry")
                    }
                ].concat(root.sound.own ? [
                    {
                        "id": "rename",
                        "icon": "edit",
                        "text": I18n.tr("Rename…", "menu entry that renames an item")
                    },
                    {
                        "id": "delete",
                        "icon": "delete",
                        "text": I18n.tr("Delete", "button or menu entry that deletes")
                    }
                ] : [])
                onTriggered: id => root.presetAction(id)
            }
        }
    }

    SettingsRow {
        id: correctionRow
        objectName: "eqCorrectionRow"
        title: I18n.tr("Headphone correction", "equalizer setting: an imported correction file")
        subtitle: {
            const c = root.correction;
            if (!c)
                return I18n.tr("None", "no headphone correction imported");
            if (c.filters.length === 1)
                return I18n.tr("%1, 1 filter", "headphone correction, %1 is its name").arg(c.name);
            return I18n.tr("%1, %2 filters", "headphone correction, %1 is its name, %2 the number of filters").arg(c.name).arg(c.filters.length);
        }
        keywords: "eq autoeq apo import file"
        enabled: root.usable

        DIconButton {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.correction !== null
            enabled: correctionRow.enabled
            iconName: "delete"
            tooltipText: I18n.tr("Remove correction", "button that removes the headphone correction")
            Accessible.name: tooltipText
            onClicked: PlayerService.changeEqualizer({
                "correction": null
            })
        }

        DButton {
            anchors.verticalCenter: parent.verticalCenter
            objectName: "eqImportButton"
            enabled: correctionRow.enabled
            text: I18n.tr("Import…", "button that picks a file to import")
            tooltipText: I18n.tr("AutoEQ or Equalizer APO file", "tooltip of the correction import button")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: root.picker.open()
        }
    }

    // one row per band; DCommon has no vertical slider for the usual fader look
    SettingsRow {
        enabled: root.usable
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
                            enabled: root.usable
                            wheelEnabled: false
                            showValue: false
                            Accessible.name: band.label
                            // the daemon applies changes live, so the band is heard while dragging
                            onSliderValueChanged: newValue => PlayerService.setEqualizerBand(band.index, newValue)

                            Binding on value {
                                value: root.sound.bands[band.index]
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
