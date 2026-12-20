pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules.Settings
import "../../Common/Setup.js" as Setup

// Color mode cards first, then the style: Dux Shell (while it is detected) or the app's own colors, and the
// cover colors, which both styles share. Every pick is written at once, so the window follows it.
SetupStep {
    id: root

    readonly property var choice: Setup.styleOf(StyleSource.detected, SettingsData.followShell, SettingsData.styleGroups, SettingsData.themeMode)
    readonly property bool customShown: !StyleSource.detected || choice.style === "custom"

    function focusFirst() {
        modeCards.focusSelected();
    }

    function write(style: string, mode: string): void {
        const patch = Setup.stylePatch(StyleSource.detected, style, mode, SettingsData.colorScheme, SettingsData.styleGroups.transparency);
        for (const key of Object.keys(patch))
            SettingsData[key] = patch[key];
    }

    ThemeModeCards {
        id: modeCards
        objectName: "modeCards"
        width: parent.width
        mode: root.choice.mode
        onPicked: picked => root.write(root.choice.style, picked)
    }

    SettingsGroup {
        // above Style, whose note comes and goes, so it keeps its place when the style switches
        CoverColorRow {
            objectName: "coverColorRow"
        }

        SettingsButtonGroupRow {
            objectName: "styleRow"
            visible: StyleSource.detected
            text: I18n.tr("Style", "navigation settings section")
            description: root.choice.style === "shell" ? I18n.tr("Other style settings come from Dux Shell.", "setup note under Style while following the shell, next to the cover colors") : ""
            model: [I18n.tr("Dux Shell", "appearance settings section label"), I18n.tr("Custom", "option for your own values")]
            currentIndex: root.choice.style === "shell" ? 0 : 1
            onSelectionChanged: (index, selected) => {
                if (selected)
                    root.write(index === 0 ? "shell" : "custom", root.choice.mode);
            }
        }
    }

    onCustomShownChanged: {
        if (customShown && Theme.animationsEnabled)
            enter.restart();
        else {
            enter.stop();
            custom.opacity = 1;
        }
    }

    SettingsCard {
        id: custom
        objectName: "customCard"
        visible: root.customShown

        NumberAnimation {
            id: enter
            target: custom
            property: "opacity"
            from: 0
            to: 1
            duration: Theme.expressiveDurations.normal
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
        }

        PaletteRows {
            withCustomTheme: false
            presetsInRow: true
        }
    }

    SettingsCard {
        objectName: "titleBarsCard"
        visible: root.customShown
        opacity: custom.opacity

        // title bars share the transparency group, which this turns to the app's own while the shell is detected
        SettingsToggleRow {
            objectName: "titleBarsRow"
            text: I18n.tr("Title bars", "window title bars toggle label")
            checked: StyleSource.windowTitleBars
            onToggled: value => {
                SettingsData.windowTitleBars = value;
                if (StyleSource.detected)
                    StyleSource.setGroupSource("transparency", "custom");
            }
        }
    }
}
