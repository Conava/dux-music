pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import "../DCommon/Common/Shape.js" as Shape
import "CustomTheme.js" as CustomTheme
import "Scheme.js" as Scheme
import "WindowChrome.js" as WindowChrome

// The one place that resolves every style value; Theme and DCommon (as DC.Style.settings) read only from here.
// "Follow Dux Shell" takes every group from the shell. Otherwise each group (colors, mode, font, transparency,
// motion) comes from the shell or from the app's own settings, per group. Corners, animation speed, ripple,
// focus ring, elevation and blur always follow a detected shell and have fixed values without one.
Singleton {
    id: root

    readonly property ShellStyleSource shell: ShellStyleSource {}

    readonly property var groups: ["colors", "mode", "font", "transparency", "motion"]
    readonly property bool detected: shell.found
    readonly property bool following: detected && SettingsData.followShell
    // per group: true when its values come from the shell
    readonly property var fromShell: {
        const result = {};
        for (const group of groups)
            result[group] = detected && (following || SettingsData.styleGroups[group] === "shell");
        return result;
    }

    // Colors: the shell's dms-colors.json when the group follows the shell, or as the fallback while the app has
    // no colors of its own picked.
    readonly property bool colorsFromShell: fromShell.colors || (detected && colorScheme === "")
    // "" (unset) | "stock" | "seed" | "custom"
    readonly property string colorScheme: SettingsData.colorScheme
    readonly property string presetTheme: SettingsData.presetTheme
    readonly property var customTheme: SettingsData.customTheme

    // The app's own palette for a mode, on top of the stock preset's semantic colors.
    function ownColors(preset, isLight) {
        switch (colorScheme) {
        case "seed":
            return Object.assign({}, preset, Scheme.fromSeed(SettingsData.seedColor, isLight));
        case "custom":
            return Object.assign({}, preset, CustomTheme.palette(customTheme, isLight));
        }
        return preset;
    }

    readonly property string themeMode: fromShell.mode ? (shell.isLightMode ? "light" : "dark") : SettingsData.themeMode

    // "custom" with no family is the bundled font
    readonly property string fontSource: fromShell.font ? "auto" : "custom"
    readonly property string fontFamily: ""
    readonly property string monoFontFamily: fromShell.font ? "" : SettingsData.monoFontFamily
    readonly property string displayFontFamily: fromShell.font ? "" : SettingsData.displayFontFamily
    readonly property int fontWeight: fromShell.font ? shell.value("fontWeight", 400) : Font.Normal
    readonly property real fontScale: fromShell.font ? shell.value("fontScale", 1) : SettingsData.fontScale

    // the shell syncs window transparency to its popup value unless floatingWindowSyncGlobal is off
    readonly property bool shellWindowSync: shell.value("floatingWindowSyncGlobal", true)
    // lowest opacity our own setting applies; a smaller stored value stays in the file
    readonly property real minWindowOpacity: 0.5
    readonly property real ownWindowOpacity: SettingsData.opacityEnabled ? Math.max(minWindowOpacity, SettingsData.windowTransparency) : 1
    readonly property real ownForegroundOpacity: SettingsData.opacityEnabled ? SettingsData.foregroundOpacity : 1
    readonly property real popupTransparency: fromShell.transparency ? shell.value("popupTransparency", 1) : ownWindowOpacity
    readonly property real floatingWindowTransparency: fromShell.transparency ? (shellWindowSync ? popupTransparency : shell.value("floatingWindowTransparency", 1)) : ownWindowOpacity
    readonly property real foregroundLayerTransparency: fromShell.transparency ? shell.value("foregroundLayerTransparency", 1) : ownForegroundOpacity
    readonly property bool foregroundLayers: fromShell.transparency ? shell.value("blurForegroundLayers", true) : true
    readonly property real floatingWindowForegroundTransparency: fromShell.transparency && !shellWindowSync ? shell.value("floatingWindowForegroundTransparency", 1) : foregroundLayerTransparency
    readonly property bool floatingWindowForegroundLayers: fromShell.transparency && !shellWindowSync ? shell.value("floatingWindowForegroundLayers", true) : foregroundLayers

    // The shell's title bars and window layout, with the window opacity's group. A navigation bar at the
    // top stands in the title bar, so it keeps the integrated header on, whatever is stored (WindowChrome.js).
    readonly property var windowChrome: WindowChrome.resolve(fromShell.transparency ? {
        "titleBars": shell.value("floatingWindowTitleBars", true),
        "layout": shell.value("settingsWindowLayout", "integrated")
    } : {
        "titleBars": SettingsData.windowTitleBars,
        "layout": SettingsData.windowLayout
    }, SettingsData.navStyle === "bar" && SettingsData.navBarPosition === "top")
    readonly property bool windowTitleBars: windowChrome.titleBars
    // "integrated" | "handle" | "hidden"; "integrated" without title bars
    readonly property string windowLayout: windowChrome.layout
    // the window draws its own title row
    readonly property bool windowHeader: windowChrome.header
    readonly property real radiusStrength: detected ? shell.value("radiusStrength", 50) : (SettingsService.compositorRadius >= 0 ? Shape.strengthFromRadius(SettingsService.compositorRadius) : 50)
    readonly property real fixedRadius: detected && shell.value("radiusMode", "scale") === "fixed" ? shell.value("fixedRadius", 12) : -1
    readonly property string density: SettingsData.density
    // the shell's Classic interface style has no pill controls and no press morph
    readonly property bool classicShape: detected && shell.value("interfaceStyle", "expressive") === "classic"

    // Runtime only, never saved: the headless harness slows motion down through it.
    property int fallbackAnimationDuration: 250
    readonly property int animationDuration: detected ? shell.value("animationDuration", 250) : fallbackAnimationDuration
    readonly property bool reduceMotion: fromShell.motion ? shell.value("reduceMotion", false) : SettingsData.reduceMotion
    readonly property int springBounce: detected ? shell.value("springBounce", 1) : SettingsData.springBounce

    readonly property bool enableRippleEffects: detected ? shell.value("enableRippleEffects", true) : true
    readonly property bool focusRingEnabled: detected ? shell.value("focusRingEnabled", true) : true
    readonly property real focusRingWidth: detected ? shell.value("focusRingWidth", 1.5) : SettingsData.focusRingWidth
    readonly property string focusRingColor: detected ? shell.value("focusRingColor", "primary") : SettingsData.focusRingColor

    readonly property bool elevationEnabled: detected ? shell.value("m3ElevationEnabled", true) : true
    // the shell's defaults without it: its shadows scale the base levels by intensity / 12 and opacity / 60
    readonly property real elevationIntensity: detected ? shell.value("m3ElevationIntensity", 12) : 12
    readonly property real elevationOpacity: detected ? shell.value("m3ElevationOpacity", 30) : 30
    readonly property bool blurEnabled: detected ? shell.value("blurEnabled", false) : true
    readonly property real blurLayerOutlineOpacity: detected ? shell.value("blurLayerOutlineOpacity", 0) : 0

    // What DCommon reads through DC.Style.settings
    readonly property bool popoutElevationEnabled: elevationEnabled
    readonly property bool scrollbarsEnabled: following ? shell.value("scrollbarsEnabled", true) : true
    readonly property bool scrollShadowsEnabled: following ? shell.value("scrollShadowsEnabled", true) : true
    readonly property bool switchStateIcons: following ? shell.value("switchStateIcons", false) : false
    readonly property real sectionDividerOpacity: following ? shell.value("sectionDividerOpacity", 0.1) : 0.1
    readonly property int fileNameSize: following ? shell.value("fileNameSize", 0) : 0
    readonly property bool showExtensions: true
    readonly property int textRenderType: fromShell.font ? shell.value("textRenderType", 0) : 0
    readonly property int textRenderQuality: fromShell.font ? shell.value("textRenderQuality", 0) : 0
    readonly property bool blurBorderEnabled: detected && shell.value("blurBorderEnabled", false)
    readonly property real blurBorderOpacity: detected ? shell.value("blurBorderOpacity", 0.35) : 0.35
    readonly property string blurBorderColor: detected ? shell.value("blurBorderColor", "outline") : "outline"
    readonly property string blurBorderCustomColor: detected ? shell.value("blurBorderCustomColor", "#ffffff") : "#ffffff"
    readonly property bool powerActionConfirm: true
    readonly property real powerActionHoldDuration: 0.5
    readonly property var powerMenuActions: []
    readonly property string powerMenuDefaultAction: "logout"
    readonly property bool powerMenuGridLayout: false

    function setGroupSource(group, source) {
        const all = Object.assign({}, SettingsData.styleGroups);
        all[group] = source;
        SettingsData.styleGroups = all;
    }
}
