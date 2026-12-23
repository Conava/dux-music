pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.DCommon.Settings as DSettings
import "../../Common/CustomTheme.js" as CustomTheme
import "../../Common/StockTheme.js" as StockTheme

// Follow Dux Shell, or set each style group on its own (each can still take the shell's value).
SettingsPage {
    id: root

    property string themeStatus: ""
    property bool themeStatusError: false

    function groupTitle(group) {
        switch (group) {
        case "colors":
            return I18n.tr("Colors", "appearance setting for the color source");
        case "mode":
            return I18n.tr("Light and dark", "appearance style group");
        case "font":
            return I18n.tr("Font", "appearance style group");
        case "transparency":
            return I18n.tr("Transparency", "appearance style group");
        case "motion":
            return I18n.tr("Motion", "appearance settings section label");
        }
        return group;
    }

    function importTheme(path) {
        importFile.path = "";
        importFile.path = path;
    }

    function exportTheme(path) {
        const name = SettingsData.customTheme?.name || I18n.tr("Dux Music theme", "default name of an exported theme");
        exportFile.path = path;
        exportFile.setText(CustomTheme.serialize(name, StyleSource.ownColors(StockTheme.getPreset(SettingsData.presetTheme, false), false), StyleSource.ownColors(StockTheme.getPreset(SettingsData.presetTheme, true), true)));
    }

    // One card per style group: the source in its header, its own controls only while it is "Custom".
    component Group: SettingsSection {
        id: group

        property string key: ""
        readonly property bool shellOwned: StyleSource.fromShell[key] === true
        default property Component controls: null

        wanted: !StyleSource.following
        section: SettingsCard {
            title: root.groupTitle(group.key)
            unavailableReason: I18n.tr("All style settings come from Dux Shell.", "appearance note while following the shell")
            headerActions: DButtonGroup {
                visible: StyleSource.detected
                size: "small"
                model: [I18n.tr("Dux Shell", "appearance settings section label"), I18n.tr("Custom", "option for your own values")]
                currentIndex: group.shellOwned ? 0 : 1
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        StyleSource.setGroupSource(group.key, index === 0 ? "shell" : "custom");
                }
            }

            content: [
                SettingsRow {
                    visible: group.shellOwned
                    title: I18n.tr("From Dux Shell", "appearance group following the shell")
                    searchable: false
                    subtitle: I18n.tr("Set by Dux Shell. Choose Custom to override.", "appearance group following the shell")
                    iconName: "link"
                },
                Loader {
                    // the settings search reads it
                    property string unavailableReason: I18n.tr("Set by Dux Shell. Choose Custom to override.", "appearance group following the shell")
                    width: parent?.width ?? 0
                    visible: !group.shellOwned
                    active: !group.shellOwned || root.buildAll
                    sourceComponent: group.controls
                }
            ]
        }
    }

    SettingsCard {
        visible: StyleSource.detected
        unavailableReason: I18n.tr("Requires Dux Shell.", "why the Dux Shell settings are hidden")
        title: I18n.tr("Dux Shell", "appearance settings section label")

        SettingsToggleRow {
            text: I18n.tr("Follow Dux Shell", "appearance setting")
            keywords: "theme"
            description: I18n.tr("Uses the style settings of Dux Shell.", "appearance setting description")
            checked: SettingsData.followShell
            onToggled: value => SettingsData.followShell = value
        }

        SettingsRow {
            visible: StyleSource.following
            iconName: "link"
            title: I18n.tr("All style settings come from Dux Shell.", "appearance note while following the shell")
            searchable: false
        }
    }

    Group {
        key: "colors"

        PaletteRows {
            id: paletteRows

            SettingsRow {
                visible: SettingsData.colorScheme === "custom"
                unavailableReason: paletteRows.paletteReason(I18n.tr("Custom theme", "color scheme option"))
                title: SettingsData.customTheme ? I18n.tr("Theme: %1", "loaded custom theme name").arg(SettingsData.customTheme.name || I18n.tr("Unnamed", "custom theme without a name")) : I18n.tr("No custom theme loaded", "custom theme state")
                subtitle: I18n.tr("Dux Shell theme file with light and dark palettes.", "custom theme description")

                body: Column {
                    width: parent.width
                    spacing: Theme.spacingS

                    Row {
                        spacing: Theme.spacingS

                        DButton {
                            text: I18n.tr("Import…", "button that opens a file to import")
                            iconName: "file_open"
                            backgroundColor: Theme.secondaryContainer
                            textColor: Theme.onSecondaryContainer
                            onClicked: importPicker.open()
                        }

                        DButton {
                            text: I18n.tr("Export…", "button that saves a file to export")
                            iconName: "save"
                            backgroundColor: "transparent"
                            textColor: Theme.primary
                            onClicked: exportPicker.open()
                        }
                    }

                    StyledText {
                        width: parent.width
                        visible: text !== ""
                        text: root.themeStatus
                        font.pixelSize: Theme.fontSizeSmall
                        color: root.themeStatusError ? Theme.error : Theme.surfaceVariantText
                        wrapMode: Text.WordWrap
                    }
                }
            }
        }
    }

    Group {
        key: "mode"

        SettingsGroup {
            SettingsRow {
                title: I18n.tr("Color mode", "appearance setting for light or dark")
                keywords: "theme dark light"
                body: ThemeModeCards {
                    width: parent.width
                    mode: SettingsData.themeMode
                    onPicked: picked => SettingsData.themeMode = picked
                }
            }
        }
    }

    Group {
        key: "font"

        SettingsGroup {
            SettingsSliderRow {
                text: I18n.tr("Text size", "appearance setting")
                keywords: "font scale"
                minimum: 80
                maximum: 140
                step: 5
                unit: "%"
                value: Math.round(SettingsData.fontScale * 100)
                onSliderDragFinished: finalValue => SettingsData.fontScale = finalValue / 100
            }
        }
    }

    Group {
        key: "transparency"

        SettingsGroup {
            SettingsToggleRow {
                text: I18n.tr("Opacity", "appearance setting")
                keywords: "transparent transparency"
                checked: SettingsData.opacityEnabled
                onToggled: value => SettingsData.opacityOn = value
            }

            SettingsSliderRow {
                visible: SettingsData.opacityEnabled
                unavailableReason: I18n.tr("Turn on Opacity first.", "why the opacity sliders are hidden")
                text: I18n.tr("Background", "opacity slider")
                minimum: Math.round(StyleSource.minWindowOpacity * 100)
                maximum: 100
                step: 5
                unit: "%"
                value: Math.round(StyleSource.ownWindowOpacity * 100)
                onSliderDragFinished: finalValue => SettingsData.windowTransparency = finalValue / 100
            }

            SettingsSliderRow {
                visible: SettingsData.opacityEnabled
                unavailableReason: I18n.tr("Turn on Opacity first.", "why the opacity sliders are hidden")
                text: I18n.tr("Foreground", "opacity slider")
                minimum: 0
                maximum: 100
                step: 5
                unit: "%"
                value: Math.round(StyleSource.ownForegroundOpacity * 100)
                onSliderDragFinished: finalValue => SettingsData.foregroundOpacity = finalValue / 100
            }

            SettingsToggleRow {
                text: I18n.tr("Title bars", "window title bars toggle label")
                keywords: "decorations csd window header"
                description: UiConfig.titleBarsNeeded ? I18n.tr("A bar at the top needs title bars.", "why title bars can't be turned off with the navigation at the top") : ""
                enabled: !UiConfig.titleBarsNeeded
                checked: UiConfig.titleBarsNeeded || SettingsData.windowTitleBars
                onToggled: value => SettingsData.windowTitleBars = value
            }

            SettingsRow {
                objectName: "windowLayoutRow"
                readonly property bool locked: UiConfig.titleBarsNeeded
                visible: SettingsData.windowTitleBars || locked
                title: I18n.tr("Window layout", "appearance setting for how the window's top is drawn")
                subtitle: locked ? I18n.tr("A bar at the top needs the integrated layout.", "why the window layout can't be changed with the navigation at the top") : ""
                keywords: "title header handle hidden drag buttons integrated"
                enabled: !locked

                body: DSettings.SettingsWindowLayoutPicker {
                    value: StyleSource.windowLayout
                    paneColor: SettingsMetrics.paneColor
                    sidebarColor: "transparent"
                    onChosen: value => SettingsData.windowLayout = value
                }
            }
        }
    }

    Group {
        key: "motion"

        SettingsGroup {
            SettingsToggleRow {
                text: I18n.tr("Reduce motion", "appearance setting")
                keywords: "animation accessibility"
                checked: SettingsData.reduceMotion
                onToggled: value => SettingsData.reduceMotion = value
            }
        }
    }

    SettingsSection {
        SettingsCard {
            title: I18n.tr("Layout", "appearance settings section label")

            SettingsButtonGroupRow {
                readonly property var densities: ["compact", "comfortable", "spacious"]
                text: I18n.tr("Density", "appearance setting for the spacing of lists, tiles, sections and navigation")
                description: I18n.tr("Spacing of lists, tiles, sections and navigation.", "appearance density description")
                keywords: "row height compact spacious spacing size"
                model: [I18n.tr("Compact", "density option"), I18n.tr("Default", "density option"), I18n.tr("Spacious", "density option")]
                // an unknown stored value counts as the default, as in Theme.densityLevel
                currentIndex: {
                    const i = densities.indexOf(SettingsData.density);
                    return i < 0 ? 1 : i;
                }
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        SettingsData.density = densities[index];
                }
            }
        }
    }

    SettingsSection {
        SettingsCard {
            title: I18n.tr("Cover colors", "appearance settings section label")

            CoverColorRow {}
        }
    }

    function importProblem(code) {
        switch (code) {
        case "empty":
            return I18n.tr("The file is empty", "why a theme file can't be imported");
        case "tooLarge":
            return I18n.tr("The file is too large", "why a theme file can't be imported");
        case "noColors":
            return I18n.tr("The file has no colors", "why a theme file can't be imported");
        }
        return I18n.tr("Not a theme file", "why a theme file can't be imported");
    }

    FileView {
        id: importFile
        printErrors: false
        blockLoading: false
        onLoaded: {
            const result = CustomTheme.parse(text());
            if (result.error) {
                root.themeStatusError = true;
                root.themeStatus = I18n.tr("Couldn't import the theme: %1", "custom theme import failed, %1 is the reason").arg(root.importProblem(result.error));
                return;
            }
            SettingsData.customTheme = result.theme;
            SettingsData.colorScheme = "custom";
            root.themeStatusError = false;
            root.themeStatus = I18n.tr("Imported %1", "custom theme import status").arg(result.theme.name || path);
        }
        onLoadFailed: {
            root.themeStatusError = true;
            root.themeStatus = I18n.tr("Couldn't read the theme file", "custom theme import failed");
        }
    }

    FileView {
        id: exportFile
        printErrors: false
        atomicWrites: true
        onSaved: {
            root.themeStatusError = false;
            root.themeStatus = I18n.tr("Exported to %1", "custom theme export status").arg(path);
        }
        onSaveFailed: error => {
            console.warn("theme export failed:", path, FileViewError.toString(error));
            root.themeStatusError = true;
            root.themeStatus = I18n.tr("Couldn't export to %1", "export failed status").arg(path);
        }
    }

    PathPicker {
        id: importPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Import theme", "file picker title")
        bucket: "theme"
        filters: ["*.json"]
        onFileSelected: path => root.importTheme(path)
    }

    PathPicker {
        id: exportPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Export theme", "file picker title")
        bucket: "theme"
        saveMode: true
        filters: ["*.json"]
        defaultFileName: "dux-music-theme.json"
        onFileSelected: path => root.exportTheme(path)
    }
}
