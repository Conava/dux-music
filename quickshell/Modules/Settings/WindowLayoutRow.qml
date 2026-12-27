import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Settings as DSettings

// How the window's top is drawn, as on the Appearance page and in the setup.
SettingsRow {
    readonly property bool locked: UiConfig.titleBarsNeeded

    visible: StyleSource.windowTitleBars || locked
    title: I18n.tr("Window layout", "appearance setting for how the window's top is drawn")
    subtitle: locked ? I18n.tr("A bar at the top needs the integrated layout.", "why the window layout can't be changed with the navigation at the top") : ""
    keywords: "title header handle hidden drag buttons integrated"
    enabled: !locked

    body: DSettings.SettingsWindowLayoutPicker {
        value: StyleSource.windowLayout
        paneColor: SettingsMetrics.paneColor
        sidebarColor: "transparent"
        onChosen: value => {
            SettingsData.windowLayout = value;
            if (StyleSource.detected)
                StyleSource.setGroupSource("transparency", "custom");
        }
    }
}
