import QtQuick
import qs.Common
import qs.Services

// Title bars, as on the Appearance page and in the setup.
SettingsToggleRow {
    text: I18n.tr("Title bars", "window title bars toggle label")
    keywords: "decorations csd window header"
    description: UiConfig.titleBarsNeeded ? I18n.tr("A bar at the top needs title bars.", "why title bars can't be turned off with the navigation at the top") : ""
    enabled: !UiConfig.titleBarsNeeded
    checked: UiConfig.titleBarsNeeded || StyleSource.windowTitleBars
    onToggled: value => {
        SettingsData.windowTitleBars = value;
        // title bars share the transparency group, which this turns to the app's own while the shell is detected
        if (StyleSource.detected)
            StyleSource.setGroupSource("transparency", "custom");
    }
}
