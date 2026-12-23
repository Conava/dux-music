pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// The palette choice and the rows of the chosen palette. Rows added where it is used join the same group.
SettingsGroup {
    id: root

    // offers a theme file as a palette; its row belongs to the page that imports files
    property bool withCustomTheme: true
    // the preset cards in one row that scrolls sideways, for a narrow place
    property bool presetsInRow: false
    readonly property var colorSchemes: ["stock", "seed", "custom"]

    // a stored theme file has no option here, so the group shows Preset without writing it
    readonly property string shownScheme: !withCustomTheme && SettingsData.colorScheme === "custom" ? "stock" : SettingsData.colorScheme

    function paletteReason(option) {
        return I18n.tr("Available when Palette is %1.", "why an appearance setting is hidden, %1 is a palette option").arg(option);
    }

    SettingsButtonGroupRow {
        text: I18n.tr("Palette", "color source option")
        keywords: "theme"
        model: root.withCustomTheme ? [I18n.tr("Preset", "color scheme option"), I18n.tr("From a color", "color scheme option"), I18n.tr("Custom theme", "color scheme option")] : [I18n.tr("Preset", "color scheme option"), I18n.tr("From a color", "color scheme option")]
        description: SettingsData.colorScheme === "" && StyleSource.detected ? I18n.tr("Uses Dux Shell colors by default.", "appearance palette fallback note") : ""
        currentIndex: root.shownScheme === "" && !StyleSource.detected ? 0 : root.colorSchemes.indexOf(root.shownScheme)
        onSelectionChanged: (index, selected) => {
            if (selected)
                SettingsData.colorScheme = root.colorSchemes[index];
        }
    }

    SettingsRow {
        id: presetRow
        visible: root.shownScheme === "stock" || (root.shownScheme === "" && !StyleSource.detected)
        unavailableReason: root.paletteReason(I18n.tr("Preset", "color scheme option"))
        title: I18n.tr("Preset", "appearance setting")
        titleShown: !root.presetsInRow
        keywords: "theme dux catppuccin gruvbox nord tokyo night dracula rose pine rosepine everforest solarized one dark kanagawa"

        body: Loader {
            width: parent.width
            active: presetRow.visible
            sourceComponent: ThemeCards {
                singleRow: root.presetsInRow
                preset: SettingsData.presetTheme
                onPicked: id => {
                    SettingsData.colorScheme = "stock";
                    SettingsData.presetTheme = id;
                }
            }
        }
    }

    SettingsRow {
        id: seedRow
        visible: SettingsData.colorScheme === "seed"
        unavailableReason: root.paletteReason(I18n.tr("From a color", "color scheme option"))
        title: I18n.tr("Base color", "appearance setting")
        keywords: "theme seed accent"
        subtitle: I18n.tr("Light and dark palettes are generated from this color.", "appearance setting description")

        body: Loader {
            width: parent.width
            active: seedRow.visible
            sourceComponent: Column {
                width: parent.width
                spacing: Theme.spacingS

                SeedSwatches {
                    width: parent.width
                }

                DTextField {
                    width: Math.min(parent.width, SettingsMetrics.fieldWidth)
                    outlined: true
                    labelText: I18n.tr("Hex color", "appearance seed color field")
                    text: SettingsData.seedColor
                    leftIconName: "palette"
                    transform: DShake {
                        id: hexShake
                        distance: PlayerMetrics.shakeDistance
                        cycles: PlayerMetrics.shakeCycles
                    }
                    onAccepted: {
                        if (/^#[0-9a-fA-F]{6}$/.test(text.trim()))
                            SettingsData.seedColor = text.trim();
                        else
                            hexShake.shake();
                    }
                }
            }
        }
    }
}
