pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import qs.DCommon.FileBrowser
import "../../Common/CustomTheme.js" as CustomTheme
import "../../Common/StockTheme.js" as StockTheme
import "../../DCommon/Common/Accents.js" as Accents

// Follow Dux Shell, or set each style group on its own (each can still take the shell's value).
SettingsPage {
    id: root

    readonly property var themeModes: ["auto", "light", "dark"]
    readonly property var colorSchemes: ["stock", "seed", "custom"]
    readonly property var seedChoices: ["red", "orange", "yellow", "green", "teal", "blue", "purple", "pink"]
    readonly property var seedNames: [I18n.tr("Red", "color palette name"), I18n.tr("Orange", "color palette name"), I18n.tr("Yellow", "color palette name"), I18n.tr("Green", "color palette name"), I18n.tr("Teal", "color palette name"), I18n.tr("Blue", "color palette name"), I18n.tr("Purple", "color palette name"), I18n.tr("Pink", "color palette name")]
    // The accents follow the picked color, so a swatch's own color would drift away from the stored seed; these come
    // from a fixed key and stay put.
    readonly property var seedAccents: Accents.derive(Qt.color(StockTheme.getPreset("purple", true).primary), true, null)
    property string themeStatus: ""
    property bool themeStatusError: false

    function paletteReason(option) {
        return I18n.tr("Available when Palette is %1.", "why an appearance setting is hidden, %1 is a palette option").arg(option);
    }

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
        const name = SettingsData.customTheme?.name || I18n.tr("Dux Player theme", "default name of an exported theme");
        exportFile.path = path;
        exportFile.setText(CustomTheme.serialize(name, StyleSource.ownColors(StockTheme.getPreset(SettingsData.presetTheme, false), false), StyleSource.ownColors(StockTheme.getPreset(SettingsData.presetTheme, true), true)));
    }

    // One card per style group: the source in its header, its own controls only while it is "Custom".
    component Group: SettingsCard {
        id: group

        property string key: ""
        readonly property bool shellOwned: StyleSource.fromShell[key] === true
        default property alias controls: body.data

        title: root.groupTitle(key)
        visible: !StyleSource.following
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
            SettingsGroup {
                id: body
                // the settings search reads it
                property string unavailableReason: I18n.tr("Set by Dux Shell. Choose Custom to override.", "appearance group following the shell")
                visible: !group.shellOwned
            }
        ]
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

        SettingsButtonGroupRow {
            text: I18n.tr("Palette", "color source option")
            keywords: "theme"
            model: [I18n.tr("Preset", "color scheme option"), I18n.tr("From a color", "color scheme option"), I18n.tr("Custom theme", "color scheme option")]
            description: SettingsData.colorScheme === "" && StyleSource.detected ? I18n.tr("Uses Dux Shell colors by default.", "appearance palette fallback note") : ""
            currentIndex: SettingsData.colorScheme === "" && !StyleSource.detected ? 0 : root.colorSchemes.indexOf(SettingsData.colorScheme)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    SettingsData.colorScheme = root.colorSchemes[index];
            }
        }

        SettingsRow {
            id: presetRow
            visible: SettingsData.colorScheme === "stock" || (SettingsData.colorScheme === "" && !StyleSource.detected)
            unavailableReason: root.paletteReason(I18n.tr("Preset", "color scheme option"))
            title: I18n.tr("Preset", "appearance setting")
            keywords: "theme"

            DDropdown {
                id: presetDropdown
                dropdownWidth: SettingsMetrics.dropdownWidth
                options: Theme.presetNames().map(n => Theme.presetLabel(n))
                optionValues: Theme.presetNames()
                onValueChanged: value => {
                    SettingsData.colorScheme = "stock";
                    SettingsData.presetTheme = value;
                }
            }

            Binding {
                target: presetDropdown
                property: "currentValue"
                value: SettingsData.presetTheme
            }
        }

        SettingsRow {
            visible: SettingsData.colorScheme === "seed"
            unavailableReason: root.paletteReason(I18n.tr("From a color", "color scheme option"))
            title: I18n.tr("Base color", "appearance setting")
            keywords: "theme seed accent"
            subtitle: I18n.tr("Light and dark palettes are generated from this color.", "appearance setting description")

            body: Column {
                width: parent.width
                spacing: Theme.spacingS

                Flow {
                    width: parent.width
                    spacing: Theme.spacingS

                    Repeater {
                        model: root.seedChoices

                        StyledButton {
                            id: seedSwatch
                            objectName: "swatch"
                            required property string modelData
                            required property int index
                            readonly property bool chosen: Qt.colorEqual(Qt.color(SettingsData.seedColor), swatch)
                            readonly property var accent: root.seedAccents[modelData]
                            readonly property color swatch: accent?.container ?? Theme.primary
                            width: Theme.minimumTouchTargetSize
                            height: width
                            radius: chosen ? Theme.cornerRadiusL : Theme.fullRadius(width, height)
                            color: swatch
                            Accessible.role: Accessible.RadioButton
                            Accessible.name: root.seedNames[index]
                            Accessible.checked: chosen
                            onClicked: SettingsData.seedColor = swatch.toString()

                            Behavior on radius {
                                enabled: Theme.animationsEnabled
                                NumberAnimation {
                                    duration: Theme.expressiveDurations.expressiveEffects
                                    easing.type: Easing.BezierSpline
                                    easing.bezierCurve: Theme.expressiveCurves.standard
                                }
                            }

                            DIcon {
                                anchors.centerIn: parent
                                name: "check"
                                size: Theme.iconSize
                                color: seedSwatch.accent?.onContainer ?? Theme.primaryText
                                opacity: seedSwatch.chosen ? 1 : 0
                                scale: seedSwatch.chosen ? 1 : 0

                                Behavior on opacity {
                                    enabled: Theme.animationsEnabled
                                    NumberAnimation {
                                        duration: Theme.expressiveDurations.expressiveFastEffects
                                        easing.type: Easing.BezierSpline
                                        easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                                    }
                                }

                                Behavior on scale {
                                    enabled: Theme.animationsEnabled
                                    NumberAnimation {
                                        duration: Theme.expressiveDurations.expressiveFastEffects
                                        easing.type: Easing.BezierSpline
                                        easing.bezierCurve: Theme.expressiveCurves.expressiveFastEffects
                                    }
                                }
                            }

                            StateLayer {
                                control: seedSwatch
                                stateColor: Theme.onSurface
                            }

                            FocusRing {
                                visible: seedSwatch.visualFocus
                            }
                        }
                    }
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

        SettingsRow {
            visible: SettingsData.colorScheme === "custom"
            unavailableReason: root.paletteReason(I18n.tr("Custom theme", "color scheme option"))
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

    Group {
        key: "mode"

        SettingsButtonGroupRow {
            text: I18n.tr("Color mode", "appearance setting for light or dark")
            keywords: "theme dark light"
            model: [I18n.tr("System", "theme mode"), I18n.tr("Light", "theme mode"), I18n.tr("Dark", "theme mode")]
            currentIndex: root.themeModes.indexOf(SettingsData.themeMode)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    SettingsData.themeMode = root.themeModes[index];
            }
        }
    }

    Group {
        key: "font"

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

    Group {
        key: "transparency"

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
            checked: SettingsData.windowTitleBars
            onToggled: value => SettingsData.windowTitleBars = value
        }
    }

    Group {
        key: "motion"

        SettingsToggleRow {
            text: I18n.tr("Reduce motion", "appearance setting")
            keywords: "animation accessibility"
            checked: SettingsData.reduceMotion
            onToggled: value => SettingsData.reduceMotion = value
        }
    }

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

    SettingsCard {
        title: I18n.tr("Cover colors", "appearance settings section label")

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

    FileBrowserModal {
        id: importPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Import theme", "file picker title")
        bucket: "theme"
        filters: ["*.json"]
        onFileSelected: path => root.importTheme(path)
    }

    FileBrowserModal {
        id: exportPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Export theme", "file picker title")
        bucket: "theme"
        saveMode: true
        filters: ["*.json"]
        defaultFileName: "dux-player-theme.json"
        onFileSelected: path => root.exportTheme(path)
    }
}
