pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.DCommon.Common
import qs.Services
import "StockTheme.js" as StockTheme
import "../DCommon/Common/Shape.js" as Shape
import "../DCommon/Common/Surface.js" as Surface
import "../DCommon/Common/Contrast.js" as Contrast
import "../DCommon/Common/Accents.js" as Accents
import "../DCommon/Common/Tonal.js" as Tonal

Singleton {
    id: root

    readonly property string defaultFontFamily: Fonts.sans
    readonly property string defaultMonoFontFamily: Fonts.mono
    readonly property string defaultDisplayFontFamily: Fonts.display
    readonly property var log: Log.scoped("Theme")

    // "auto" follows the desktop portal color-scheme; no preference counts as light
    readonly property bool isLightMode: {
        switch (StyleSource.themeMode) {
        case "light":
            return true;
        case "dark":
            return false;
        default:
            return PortalService.systemPrefersLight;
        }
    }

    // Inside Flatpak StandardPaths resolve to the sandbox cache; DMS writes to the host cache, which only HOST_XDG_CACHE_HOME or HOME locates.
    readonly property string xdgCacheDir: {
        const flatpakId = Quickshell.env("FLATPAK_ID");
        if (!flatpakId || flatpakId === "")
            return Paths.strip(Paths.xdgCache);
        const hostXdg = Quickshell.env("HOST_XDG_CACHE_HOME");
        if (hostXdg && hostXdg !== "")
            return hostXdg;
        return Quickshell.env("HOME") + "/.cache";
    }

    property bool useLegacyDmsCache: false
    readonly property string dmsColorsPath: xdgCacheDir + (useLegacyDmsCache ? "/DankMaterialShell" : "/dms") + "/dms-colors.json"
    readonly property string dmsTypographyPath: xdgCacheDir + "/dms/dms-typography.json"

    property var matugenColors: ({})
    property bool colorsLoaded: false

    // True when DMS is actively publishing dynamic colors, so "auto" can prefer them.
    readonly property bool dmsColorsAvailable: colorsLoaded

    function getMatugenColor(path, fallback, light) {
        const colorMode = (light ?? isLightMode) ? "light" : "dark";
        let cur = matugenColors && matugenColors.colors && matugenColors.colors[colorMode];
        if (!cur)
            return fallback;
        const parts = path.split(".");
        for (let i = 0; i < parts.length; i++) {
            if (!cur || typeof cur !== "object" || !(parts[i] in cur))
                return fallback;
            cur = cur[parts[i]];
        }
        return cur || fallback;
    }

    function presetNames() {
        return StockTheme.presetNames();
    }

    function presetLabel(name) {
        return StockTheme.presetLabel(name);
    }

    function presetVariant(name) {
        return StockTheme.variantName(name, isLightMode);
    }

    function presetStrip(name) {
        return StockTheme.strip(name, isLightMode);
    }

    function presetColors(name) {
        return StockTheme.getPreset(name, isLightMode);
    }

    function buildDmsTheme(fallback, light) {
        return {
            "primary": getMatugenColor("primary", fallback.primary, light),
            "primaryText": getMatugenColor("on_primary", fallback.primaryText, light),
            "primaryContainer": getMatugenColor("primary_container", fallback.primaryContainer, light),
            "onPrimaryContainer": getMatugenColor("on_primary_container", fallback.onPrimaryContainer, light),
            "secondary": getMatugenColor("secondary", fallback.secondary, light),
            "secondaryContainer": getMatugenColor("secondary_container", fallback.secondaryContainer, light),
            "onSecondaryContainer": getMatugenColor("on_secondary_container", fallback.onSecondaryContainer, light),
            "tertiary": getMatugenColor("tertiary", fallback.tertiary, light),
            "tertiaryContainer": getMatugenColor("tertiary_container", fallback.tertiaryContainer, light),
            "onTertiaryContainer": getMatugenColor("on_tertiary_container", fallback.onTertiaryContainer, light),
            "surface": getMatugenColor("surface", fallback.surface, light),
            "surfaceText": getMatugenColor("on_surface", fallback.surfaceText, light),
            "surfaceVariant": getMatugenColor("surface_variant", fallback.surfaceVariant, light),
            "surfaceVariantText": getMatugenColor("on_surface_variant", fallback.surfaceVariantText, light),
            "surfaceTint": getMatugenColor("surface_tint", fallback.surfaceTint, light),
            "surfaceBright": getMatugenColor("surface_bright", fallback.surfaceBright, light),
            "surfaceDim": getMatugenColor("surface_dim", fallback.surfaceDim, light),
            "background": getMatugenColor("background", fallback.background, light),
            "backgroundText": getMatugenColor("on_background", fallback.backgroundText, light),
            "outline": getMatugenColor("outline", fallback.outline, light),
            "outlineVariant": getMatugenColor("outline_variant", fallback.outlineVariant, light),
            "surfaceContainerLowest": getMatugenColor("surface_container_lowest", fallback.surfaceContainerLowest, light),
            "surfaceContainerLow": getMatugenColor("surface_container_low", fallback.surfaceContainerLow, light),
            "surfaceContainer": getMatugenColor("surface_container", fallback.surfaceContainer, light),
            "surfaceContainerHigh": getMatugenColor("surface_container_high", fallback.surfaceContainerHigh, light),
            "surfaceContainerHighest": getMatugenColor("surface_container_highest", fallback.surfaceContainerHighest, light),
            "inverseSurface": getMatugenColor("inverse_surface", fallback.inverseSurface, light),
            "inverseOnSurface": getMatugenColor("inverse_on_surface", fallback.inverseOnSurface, light),
            "inversePrimary": getMatugenColor("inverse_primary", fallback.inversePrimary, light),
            "scrim": getMatugenColor("scrim", fallback.scrim, light),
            "error": getMatugenColor("error", fallback.error, light),
            "errorText": getMatugenColor("on_error", fallback.errorText, light),
            "errorContainer": getMatugenColor("error_container", fallback.errorContainer, light),
            "errorContainerText": getMatugenColor("on_error_container", fallback.errorContainerText, light),
            "warning": fallback.warning,
            "info": fallback.info,
            "success": fallback.success
        };
    }

    // The shell's colors or the app's own for one mode, without the cover's whole-app colors.
    function modeThemeData(isLight) {
        const preset = StockTheme.getPreset(StyleSource.presetTheme, isLight);
        if (StyleSource.colorsFromShell)
            return colorsLoaded ? buildDmsTheme(preset, isLight) : preset;
        return StyleSource.ownColors(preset, isLight);
    }

    readonly property real outlineVariantAlpha: 0.6

    function outlineVariantOf(d) {
        return d.outlineVariant || withAlpha(d.outline, outlineVariantAlpha);
    }

    function primaryContainerOf(d) {
        if (d.softPrimaryContainer)
            return d.softPrimaryContainer;
        // theme data holds hex strings, and the tonal math reads r, g and b
        const card = Qt.color(d.surfaceContainer);
        return Tonal.softContainer(Qt.color(d.primary), card, d.containerTint ?? Tonal.defaultTint(card));
    }

    // The colors a window preview needs in the given mode, whatever mode the app shows.
    function previewColors(isLight) {
        const d = modeThemeData(isLight);
        return {
            "surface": d.surface,
            "surfaceContainer": d.surfaceContainer,
            "surfaceContainerHigh": d.surfaceContainerHigh,
            "primary": d.primary,
            "primaryContainer": primaryContainerOf(d),
            "outlineVariant": outlineVariantOf(d)
        };
    }

    readonly property var currentThemeData: {
        const isLight = isLightMode;
        if (ArtColors.wholeApp)
            return Object.assign({}, StockTheme.getPreset(StyleSource.presetTheme, isLight), ArtColors.appScheme(isLight));
        return modeThemeData(isLight);
    }

    property color primary: currentThemeData.primary
    property color primaryText: currentThemeData.primaryText
    readonly property real containerTint: currentThemeData.containerTint ?? Tonal.defaultTint(surfaceContainer)
    property color primaryContainer: primaryContainerOf(currentThemeData)
    property color secondary: currentThemeData.secondary
    property color secondaryContainer: currentThemeData.secondaryContainer || Tonal.softContainer(secondary, surfaceContainer, containerTint)
    property color tertiary: currentThemeData.tertiary || currentThemeData.secondary
    property color tertiaryContainer: currentThemeData.tertiaryContainer || Tonal.softContainer(tertiary, surfaceContainer, containerTint)
    readonly property real selectedContainerTint: currentThemeData.selectedContainerTint ?? 0.2
    // DMS exports surfaceContainerHigh as secondary_container when the theme sets none
    readonly property bool themedSelectedContainer: !!currentThemeData.secondaryContainer && !Qt.colorEqual(secondaryContainer, surfaceContainerHigh) && Contrast.isTonal(secondaryContainer, onSecondaryContainer) && Contrast.isTonal(secondaryContainer, surfaceText)
    readonly property color selectedContainer: currentThemeData.selectedContainer || (themedSelectedContainer ? secondaryContainer : Contrast.subtleTint(surfaceContainerHigh, primary, surfaceText, selectedContainerTint))
    readonly property color accentOnSelectedContainer: currentThemeData.accentOnSelectedContainer || (Contrast.ratio(primary, selectedContainer) >= 3 ? primary : onSelectedContainer)
    readonly property color accentOnPrimaryContainer: currentThemeData.accentOnPrimaryContainer || (Contrast.ratio(primary, primaryContainer) >= 3 ? primary : onPrimaryContainer)
    readonly property var accents: Accents.derive(primary, isLightMode, currentThemeData.accents ?? null)
    property color surface: currentThemeData.surface
    property color surfaceText: currentThemeData.surfaceText
    property color surfaceVariant: currentThemeData.surfaceVariant
    property color surfaceVariantText: currentThemeData.surfaceVariantText
    property color surfaceTint: currentThemeData.surfaceTint
    readonly property color backdropColor: lightSurfaces ? Tonal.dropTone(surfaceLadder.host, Tonal.LIGHT_HOST_DROP) : scrimColor
    property color surfaceBright: currentThemeData.surfaceBright || (isLightMode ? surface : surfaceContainerHighest)
    property color surfaceDim: currentThemeData.surfaceDim || (isLightMode ? surfaceContainer : background)
    property color background: currentThemeData.background
    property color backgroundText: currentThemeData.backgroundText
    property color outline: currentThemeData.outline
    property color outlineVariant: outlineVariantOf(currentThemeData)
    property color surfaceContainerLowest: currentThemeData.surfaceContainerLowest || blend(surfaceContainer, surface, 1.2)
    property color surfaceContainerLow: currentThemeData.surfaceContainerLow || blend(surface, surfaceContainer, 0.667)
    property color surfaceContainer: currentThemeData.surfaceContainer
    property color surfaceContainerHigh: currentThemeData.surfaceContainerHigh
    property color surfaceContainerHighest: currentThemeData.surfaceContainerHighest || surfaceContainerHigh
    // Keyed on the surface tone, not isLightMode: a dark-only theme keeps its dark ladder in light mode
    readonly property bool lightSurfaces: Tonal.isLight(surface)
    readonly property var surfaceLadder: Tonal.surfaceLadder(surface, surfaceContainerLow, surfaceContainer, surfaceContainerHigh, surfaceContainerHighest)
    readonly property color hostSurface: surfaceLadder.host
    readonly property color cardSurface: surfaceLadder.card
    readonly property color chipSurface: surfaceLadder.chip
    readonly property color chipSurfaceNested: surfaceLadder.nested
    // A hovered light chip lands on the dim host tone, so a chip straight on the host takes the card tone there
    readonly property color hostChipSurface: lightSurfaces ? cardSurface : chipSurface
    // the light window sits a step below its panes, so their edges show
    readonly property color hostRecessSurface: lightSurfaces ? Tonal.dropTone(hostSurface, Tonal.LIGHT_RECESS_DROP) : hostSurface
    // A dark backdrop greys a see-through light window until muted text on it is hard to read
    readonly property bool lightSeeThrough: lightSurfaces && floatingWindowTransparency < 1
    readonly property color hostTextVariant: lightSeeThrough ? surfaceText : surfaceVariantText
    // accent text is too weak on the light window tone, even an opaque one
    readonly property color hostSelectedText: lightSurfaces ? surfaceText : secondary
    property color inverseSurface: currentThemeData.inverseSurface || surfaceText
    property color inverseOnSurface: currentThemeData.inverseOnSurface || surface
    // presets without it get the closest tone they have
    property color inversePrimary: currentThemeData.inversePrimary || primaryContainer
    readonly property color contrastDark: "#000000"
    readonly property color contrastLight: "#ffffff"

    property color onSurface // qmllint disable signal-handler-name-clash
    property color onSurfaceVariant // qmllint disable signal-handler-name-clash
    property color onPrimary // qmllint disable signal-handler-name-clash
    property color onPrimaryContainer // qmllint disable signal-handler-name-clash
    property color onSecondaryContainer // qmllint disable signal-handler-name-clash
    property color onTertiaryContainer // qmllint disable signal-handler-name-clash
    property color onSelectedContainer // qmllint disable signal-handler-name-clash
    property color onError // qmllint disable signal-handler-name-clash
    property color onErrorContainer // qmllint disable signal-handler-name-clash
    property color onSurface_12: withAlpha(onSurface, 0.12)
    property color onSurface_38: withAlpha(onSurface, disabledOpacity)
    property color onSurfaceVariant_30: withAlpha(onSurfaceVariant, 0.3)
    property color onSurfaceVariant_40: withAlpha(onSurfaceVariant, 0.4)
    readonly property list<QtObject> roleBindings: [
        Binding {
            target: root
            property: "onSurface"
            value: root.surfaceText
        },
        Binding {
            target: root
            property: "onSurfaceVariant"
            value: root.surfaceVariantText
        },
        Binding {
            target: root
            property: "onPrimary"
            value: root.primaryText
        },
        Binding {
            target: root
            property: "onPrimaryContainer"
            value: {
                const explicit = root.currentThemeData.onPrimaryContainer;
                if (!explicit)
                    return Contrast.readableOn(root.primaryContainer, root.onContainerCandidates);
                if (root.currentThemeData.softPrimaryContainer)
                    return explicit;
                return Contrast.readableOn(root.primaryContainer, [Qt.color(explicit)].concat(root.onContainerCandidates));
            }
        },
        Binding {
            target: root
            property: "onSecondaryContainer"
            value: root.currentThemeData.onSecondaryContainer || Contrast.readableOn(root.secondaryContainer, root.onContainerCandidates)
        },
        Binding {
            target: root
            property: "onTertiaryContainer"
            value: root.currentThemeData.onTertiaryContainer || Contrast.readableOn(root.tertiaryContainer, root.onContainerCandidates)
        },
        Binding {
            target: root
            property: "onError"
            value: root.currentThemeData.errorText || root.surface
        },
        Binding {
            target: root
            property: "onErrorContainer"
            value: root.currentThemeData.errorContainerText
        },
        Binding {
            target: root
            property: "onSelectedContainer"
            value: root.currentThemeData.onSelectedContainer || (root.currentThemeData.selectedContainer ? Contrast.readableOn(root.selectedContainer, root.onContainerCandidates) : root.themedSelectedContainer ? root.onSecondaryContainer : root.surfaceText)
        }
    ]
    readonly property var onContainerCandidates: [surfaceText, surface, contrastLight, contrastDark]
    readonly property real tonalTintAlpha: 0.16

    property color error: currentThemeData.error
    property color errorContainer: currentThemeData.errorContainer
    property color warning: currentThemeData.warning
    property color info: currentThemeData.info
    property color success: currentThemeData.success

    property color primaryHover: Qt.rgba(primary.r, primary.g, primary.b, 0.12)
    property color primaryHoverLight: Qt.rgba(primary.r, primary.g, primary.b, 0.08)
    property color primaryPressed: Qt.rgba(primary.r, primary.g, primary.b, 0.16)
    property color primarySelected: Qt.rgba(primary.r, primary.g, primary.b, 0.3)

    property color surfaceHover: Qt.rgba(surfaceVariant.r, surfaceVariant.g, surfaceVariant.b, 0.08)
    property color surfacePressed: Qt.rgba(surfaceVariant.r, surfaceVariant.g, surfaceVariant.b, 0.12)
    property color surfaceLight: Qt.rgba(surfaceVariant.r, surfaceVariant.g, surfaceVariant.b, 0.1)
    property color surfaceVariantAlpha: Qt.rgba(surfaceVariant.r, surfaceVariant.g, surfaceVariant.b, 0.2)

    property color surfaceTextHover: Qt.rgba(surfaceText.r, surfaceText.g, surfaceText.b, 0.08)
    property color surfaceTextMedium: Qt.rgba(surfaceText.r, surfaceText.g, surfaceText.b, 0.7)

    property color outlineButton: Qt.rgba(outline.r, outline.g, outline.b, 0.5)
    readonly property real layerOutlineOpacity: Math.max(0, Math.min(1, StyleSource.blurLayerOutlineOpacity))
    readonly property int layerOutlineWidth: layerOutlineOpacity > 0 ? 1 : 0
    property color outlineMedium: withAlpha(outline, layerOutlineOpacity)
    property color outlineStrong: withAlpha(outline, Math.min(1, layerOutlineOpacity * 1.5))
    property color outlineHeavy: Qt.rgba(outline.r, outline.g, outline.b, 0.2)

    property color surfaceTextSecondary: Qt.rgba(surfaceText.r, surfaceText.g, surfaceText.b, 0.6)

    property color errorHover: Qt.rgba(error.r, error.g, error.b, 0.12)
    property color errorSelected: Qt.rgba(error.r, error.g, error.b, 0.3)

    property color shadowStrong: Qt.rgba(0, 0, 0, 0.3)

    property color buttonBg: primary
    property color buttonText: primaryText
    property color buttonHover: primaryHover
    property color buttonPressed: primaryPressed

    property real spacingXXS: 2
    property real spacingXS: 4
    property real spacingS: 8
    property real spacingM: 12
    readonly property real windowInset: spacingM
    property real spacingL: 16
    property real spacingXL: 24

    readonly property FontSource typography: FontSource {
        source: StyleSource.fontSource
        dmsPath: root.dmsTypographyPath
        family: StyleSource.fontFamily
        monoFamily: StyleSource.monoFontFamily
        displayFamily: StyleSource.displayFontFamily
        weight: StyleSource.fontWeight
        scale: StyleSource.fontScale
    }
    readonly property real fontScale: typography.fontScale
    property real fontSizeSmall: Math.round(fontScale * 12)
    property real fontSizeMedium: Math.round(fontScale * 14)
    property real fontSizeLarge: Math.round(fontScale * 16)
    property real fontSizeXLarge: Math.round(fontScale * 20)
    property real fontSizeXXLarge: Math.round(fontScale * 28)
    property real fontSizeDisplay: Math.round(fontScale * 36)
    property real fontSizeDisplayLarge: Math.round(fontScale * 57)

    property real iconSize: 24
    property real iconSizeSmall: 16
    readonly property real iconSizeMedium: 20
    property real iconSizeLarge: 32

    readonly property real radiusStrength: StyleSource.radiusStrength
    readonly property real shapeScale: Shape.scaleForStrength(radiusStrength)
    readonly property real fixedRadius: StyleSource.fixedRadius
    readonly property bool pillControls: !StyleSource.classicShape
    readonly property bool shapeMorph: !StyleSource.classicShape
    readonly property bool classicStyle: StyleSource.classicShape
    // A pressed button never moves or resizes its neighbours
    readonly property bool buttonPressExpand: false
    readonly property real cornerRadius: cornerRadiusM
    readonly property real cornerRadiusXXS: Shape.radius("xxs", shapeScale)
    readonly property real cornerRadiusXS: Shape.radius("xs", shapeScale)
    readonly property real cornerRadiusS: Shape.radius("s", shapeScale)
    readonly property real cornerRadiusM: Shape.radius("m", shapeScale)
    readonly property real cornerRadiusL: Shape.radius("l", shapeScale)
    readonly property real cornerRadiusLIncreased: Shape.radius("lIncreased", shapeScale)
    readonly property real cornerRadiusXL: Shape.radius("xl", shapeScale)
    readonly property real cornerRadiusXLIncreased: Shape.radius("xlIncreased", shapeScale)
    readonly property real cornerRadiusXXL: Shape.radius("xxl", shapeScale)
    readonly property real cornerRadiusFull: shapeScale > 0 ? 9999 : 0
    readonly property real cornerRadiusSmall: cornerRadiusS
    readonly property real cornerRadiusLarge: cornerRadiusL
    readonly property real windowRadius: cornerRadiusL

    function scaledRadius(radius, limit) {
        return Shape.scaledRadius(radius, limit, shapeScale);
    }

    function fullRadius(width, height) {
        return Shape.fullRadius(width, height, shapeScale, fixedRadius);
    }

    function buttonRadius(width, height, sizeHeight, pressed, round) {
        return Shape.buttonRadius(width, height, sizeHeight, pressed, round, shapeScale, fixedRadius, shapeMorph, pillControls);
    }

    readonly property int densityLevel: {
        switch (StyleSource.density) {
        case "spacious":
            return 1;
        case "compact":
            return -1;
        default:
            return 0;
        }
    }
    readonly property real groupedListGap: spacingXXS
    readonly property real groupedListInnerRadius: cornerRadiusXS
    readonly property real groupedListOuterRadius: cornerRadiusL
    readonly property int smallBreakpoint: 480
    readonly property int mediumBreakpoint: 768
    readonly property real iconButtonSize: 40
    readonly property real minimumTouchTargetSize: 48
    readonly property real sidebarWidth: 240
    readonly property real listItemHeight: 56
    readonly property real listItemTwoLineHeight: 72
    readonly property real avatarSize: 36
    readonly property real sliderTrackHeight: 16
    readonly property real sliderHandleWidth: 4
    readonly property real sliderHandleWidthPressed: 2
    readonly property real sliderHandleHeight: 44
    readonly property real sliderHandleGap: 6
    readonly property real sliderTrackHeightS: 24
    readonly property real sliderHandleHeightS: 44
    readonly property real sliderTrackHeightM: 40
    readonly property real sliderHandleHeightM: 44
    readonly property real sliderTrackHeightL: 56
    readonly property real sliderHandleHeightL: 68
    readonly property real sliderTrackHeightXL: 96
    readonly property real sliderHandleHeightXL: 108
    readonly property real switchTrackWidth: 52
    readonly property real switchTrackHeight: 32
    readonly property real switchOutlineWidth: 2
    readonly property real switchThumbUnselected: 16
    readonly property real switchThumbSelected: 24
    readonly property real switchThumbPressed: 28
    readonly property real sliderStopSize: 4
    readonly property real sliderTrackMinAlpha: 0.4
    readonly property real selectedLayerMinAlpha: 0.4
    readonly property real sliderTickSize: 3
    readonly property real menuItemHeight: 40
    readonly property real outlineWidth: 1
    readonly property real outlineWidthFocused: 2
    readonly property real dividerWidth: 1
    readonly property real focusRingWidth: StyleSource.focusRingEnabled ? StyleSource.focusRingWidth : 0
    readonly property real focusRingOffset: 3
    readonly property color focusRingColor: {
        switch (StyleSource.focusRingColor) {
        case "secondary":
            return secondary;
        case "outline":
            return outline;
        case "surfaceText":
            return surfaceText;
        default:
            return primary;
        }
    }
    readonly property real scrimAlpha: 0.55
    readonly property color scrimColor: currentThemeData.scrim || "#000000"
    readonly property real buttonHeightXXS: 28
    readonly property real buttonHeightXS: 32
    readonly property real buttonHeightS: 40
    readonly property real buttonHeightM: 56
    readonly property real buttonMinWidth: 58
    readonly property real pressScale: 0.98
    readonly property real iconEnterScale: 0.6
    readonly property real dialogMaxWidth: 560
    readonly property real navigationHeight: 64 + densityLevel * spacingS
    readonly property real navigationRailWidth: 96
    readonly property real navigationItemMinWidth: 80
    readonly property real navigationIndicatorWidth: 56
    readonly property real navigationIndicatorHeight: 32
    readonly property real navigationVerticalPadding: 6 + densityLevel * spacingXS
    readonly property real popupEnterScale: 1
    readonly property real pendingOpacity: 0.6
    readonly property real spinnerStrokeWidth: 2
    readonly property real linearProgressThickness: 4
    readonly property real linearProgressGapSize: 4
    readonly property real tabMinWidth: 64
    readonly property real tabIndicatorHeight: 3
    readonly property real tabIndicatorMinWidth: 24
    readonly property real tabIndicatorInset: 2
    readonly property real fieldDefaultWidth: 200
    readonly property real fieldHeight: Math.round(fontSizeMedium * 3)
    readonly property real fieldHeightLarge: 48
    readonly property real outlinedFieldLabelLineHeight: 16
    readonly property real osdHeight: sliderHandleHeight + spacingS * 2
    readonly property real bottomSheetHandleWidth: 36
    readonly property real bottomSheetHandleHeight: 4
    readonly property real launcherTileSize: 120
    readonly property real launcherImageRatio: 0.75
    readonly property int launcherMaxVisibleRows: 8
    readonly property real launcherWidthMicro: 500
    readonly property real launcherWidthDefault: 620
    readonly property real launcherWidthWide: 720
    readonly property real launcherWidthLarge: 860
    readonly property real launcherHeightDefault: 600
    readonly property real launcherScreenMargin: 100
    readonly property color lockScreenContentColor: "#ffffff"
    readonly property real lockScreenScrimAlpha: 0.4
    readonly property real lockScreenBlur: 0.8
    readonly property int lockScreenBlurMax: 32
    readonly property color screenOffColor: "#000000"
    readonly property real textFieldSpatialStiffness: 800
    readonly property real textFieldSpatialDampingRatio: 1
    readonly property real textFieldFastEffectsStiffness: 3800
    readonly property real textFieldSlowEffectsStiffness: 800
    readonly property real textEditHeight: Math.round(fontSizeMedium * 8)
    readonly property real tooltipMaxWidth: 300
    readonly property int tooltipDelay: 400
    readonly property real scrollbarThickness: 6
    readonly property real scrollbarGap: spacingXS
    readonly property int scrollbarHideDelay: 1200
    readonly property real menuMaxHeight: 400
    readonly property real clockFaceSize: 250
    readonly property real clockOuterRingRatio: 0.34
    readonly property real clockInnerRingRatio: 0.2
    readonly property real clockHandWidth: 2
    readonly property real clockHandleSize: 40
    readonly property real clockCenterSize: 8
    readonly property int clockSwitchDelay: 100
    readonly property real chipIconSize: 18
    readonly property real buttonGroupExpandRatio: 0.15

    readonly property string fontFamily: typography.fontFamily
    readonly property string monoFontFamily: typography.monoFontFamily
    readonly property string displayFontFamily: typography.displayFontFamily
    readonly property int fontWeight: typography.fontWeight
    readonly property int fontWeightMedium: shiftedFontWeight(Font.Medium)
    readonly property int fontWeightBold: shiftedFontWeight(Font.Bold)

    function shiftedFontWeight(weight) {
        return Math.max(Font.Thin, Math.min(Font.Black, weight + fontWeight - Font.Normal));
    }

    readonly property real popupTransparency: StyleSource.popupTransparency
    readonly property bool foregroundLayers: StyleSource.foregroundLayers
    readonly property real foregroundLayerTransparency: StyleSource.foregroundLayerTransparency
    readonly property real foregroundAlpha: Surface.foregroundAlpha(foregroundLayers, foregroundLayerTransparency)
    readonly property bool blurLayersActive: StyleSource.blurEnabled
    readonly property bool connectedSurfaceBlurEnabled: true

    readonly property color floatingSurface: withAlpha(surfaceContainer, popupTransparency)
    readonly property color nestedSurface: withAlpha(surfaceContainerHigh, foregroundAlpha)
    readonly property real floatingWindowTransparency: StyleSource.floatingWindowTransparency
    readonly property bool floatingWindowForegroundLayers: StyleSource.floatingWindowForegroundLayers
    readonly property real floatingWindowForegroundTransparency: StyleSource.floatingWindowForegroundTransparency
    readonly property real floatingWindowForegroundAlpha: Surface.foregroundAlpha(floatingWindowForegroundLayers, floatingWindowForegroundTransparency)
    readonly property color floatingWindowSurface: withAlpha(surfaceContainer, floatingWindowTransparency)
    readonly property color floatingWindowNestedSurface: withAlpha(surfaceContainerHigh, floatingWindowForegroundAlpha)
    readonly property color floatingWindowPaneSurface: withAlpha(lightSurfaces ? hostSurface : cardSurface, floatingWindowForegroundAlpha)
    readonly property color floatingWindowFieldColor: floatingWindowNestedSurface
    readonly property color floatingWindowFieldBorderColor: withAlpha(outline, 0.16)
    readonly property color floatingWindowFieldFocusedBorderColor: primary
    readonly property color popupFieldColor: nestedSurface
    readonly property color popupFieldBorderColor: withAlpha(outline, 0.16)
    readonly property color popupFieldFocusedBorderColor: primary

    function accent(name) {
        return accents[name] ?? null;
    }

    function foregroundColor(baseColor, floatingWindow = false) {
        return blendAlpha(baseColor, floatingWindow ? floatingWindowForegroundAlpha : foregroundAlpha);
    }

    property color widgetBaseHoverColor: {
        const blended = blend(surfaceContainerHigh, primary, 0.1);
        return withAlpha(blended, Math.max(0.3, blended.a));
    }

    // Shared widgets scale their spec durations by motionScale (spec timings are for a base of 500 ms) and check
    // reduceMotion only, so an animation speed of zero counts as reduced motion.
    readonly property bool reduceMotion: StyleSource.reduceMotion || StyleSource.animationDuration <= 0
    readonly property bool motionOff: reduceMotion
    readonly property int currentAnimationBaseDuration: motionOff ? 0 : StyleSource.animationDuration
    readonly property real motionScale: currentAnimationBaseDuration / 500
    readonly property int shorterDuration: Math.round(100 * motionScale)
    readonly property int shortDuration: Math.round(150 * motionScale)
    readonly property int mediumDuration: Math.round(300 * motionScale)
    readonly property bool elevationEnabled: StyleSource.elevationEnabled
    readonly property string elevationLightDirection: "top"

    readonly property real stateLayerHover: 0.08
    readonly property real stateLayerFocus: 0.12
    readonly property real stateLayerPressed: 0.12
    readonly property real stateLayerDrag: 0.16
    readonly property real disabledOpacity: 0.38

    // stacking inside a window, bottom to top
    readonly property int zBar: 5
    readonly property int zHeader: 10
    readonly property int zSheet: 20
    readonly property int zDialog: 30
    readonly property int zPrompt: 31
    readonly property int zToast: 32
    readonly property int zDrag: 40

    readonly property var springSpecs: ({
            "fast": [220, 23],
            "default": [300, 24],
            "fastSpatial": [800, 33.9],
            "defaultSpatial": [380, 31.2],
            "slowSpatial": [200, 22.6],
            "fastEffects": [3800, 123.3],
            "defaultEffects": [1600, 80],
            "slowEffects": [800, 56.6]
        })
    readonly property var springDampingScales: [1.22, 1.0, 0.82]
    readonly property bool animationsEnabled: !motionOff

    // The shared widgets call it with the name only
    function springPreset(name, baseDuration = currentAnimationBaseDuration) {
        const spec = springSpecs[name] ?? springSpecs["default"];
        const f = Math.max(0.05, baseDuration / 500);
        const bounce = springDampingScales[Math.round(StyleSource.springBounce)] ?? 1;
        return {
            "stiffness": spec[0] / (f * f),
            "damping": spec[1] / f * bounce,
            "mass": 1
        };
    }

    readonly property real elevationScale: StyleSource.elevationIntensity / 12
    readonly property real elevationAlphaScale: StyleSource.elevationOpacity / 60

    readonly property var elevationLevel1: ({
            blurPx: 4 * elevationScale,
            offsetX: 0,
            offsetY: 1 * elevationScale,
            spreadPx: 0,
            alpha: 0.2 * elevationAlphaScale
        })

    readonly property var elevationLevel2: ({
            blurPx: 8 * elevationScale,
            offsetX: 0,
            offsetY: 4 * elevationScale,
            spreadPx: 0,
            alpha: 0.25 * elevationAlphaScale
        })

    readonly property var elevationLevel3: ({
            blurPx: 12 * elevationScale,
            offsetX: 0,
            offsetY: 6 * elevationScale,
            spreadPx: 0,
            alpha: 0.3 * elevationAlphaScale
        })

    readonly property var expressiveCurves: ({
            "emphasized": [0.05, 0, 2 / 15, 0.06, 1 / 6, 0.4, 5 / 24, 0.82, 0.25, 1, 1, 1],
            "emphasizedAccel": [0.3, 0, 0.8, 0.15, 1, 1],
            "emphasizedDecel": [0.05, 0.7, 0.1, 1, 1, 1],
            "standard": [0.2, 0, 0, 1, 1, 1],
            "standardAccel": [0.3, 0, 1, 1, 1, 1],
            "standardDecel": [0, 0, 0, 1, 1, 1],
            "expressiveFastSpatial": [0.42, 1.67, 0.21, 0.9, 1, 1],
            "expressiveDefaultSpatial": [0.38, 1.21, 0.22, 1, 1, 1],
            "expressiveSlowSpatial": [0.39, 1.29, 0.35, 0.98, 1, 1],
            "expressiveFastEffects": [0.31, 0.94, 0.34, 1, 1, 1],
            "expressiveEffects": [0.34, 0.8, 0.34, 1, 1, 1],
            "expressiveSlowEffects": [0.34, 0.88, 0.34, 1, 1, 1]
        })

    readonly property var expressiveDurations: ({
            "fast": currentAnimationBaseDuration * 0.4,
            "normal": currentAnimationBaseDuration * 0.8,
            "large": currentAnimationBaseDuration * 1.2,
            "extraLarge": currentAnimationBaseDuration * 2.0,
            "expressiveFastSpatial": currentAnimationBaseDuration * 0.7,
            "expressiveDefaultSpatial": currentAnimationBaseDuration,
            "expressiveSlowSpatial": currentAnimationBaseDuration * 1.3,
            "expressiveFastEffects": currentAnimationBaseDuration * 0.3,
            "expressiveEffects": currentAnimationBaseDuration * 0.4,
            "expressiveSlowEffects": currentAnimationBaseDuration * 0.6
        })

    function elevationOffsetXFor(level, direction, fallback) {
        return level?.offsetX ?? 0;
    }

    function elevationOffsetYFor(level, direction, fallback) {
        return level?.offsetY ?? (fallback ?? 0);
    }

    function elevationShadowColor(level) {
        return Qt.rgba(0, 0, 0, level?.alpha ?? 0.3);
    }

    function elevationAmbient(level) {
        return {
            "blurPx": (level?.blurPx ?? 0) * 1.75,
            "spreadPx": 1,
            "alpha": (level?.alpha ?? 0.3) * 0.5
        };
    }

    function withAlpha(c, a) {
        return Style.withAlpha(c, a);
    }

    function blendAlpha(c, a) {
        return Style.blendAlpha(c, a);
    }

    function blend(c1, c2, r) {
        return Qt.rgba(c1.r * (1 - r) + c2.r * r, c1.g * (1 - r) + c2.g * r, c1.b * (1 - r) + c2.b * r, c1.a * (1 - r) + c2.a * r);
    }

    FileView {
        id: dmsColorsView
        path: StyleSource.colorsFromShell ? root.dmsColorsPath : ""
        blockLoading: false
        watchChanges: true
        printErrors: false

        onLoaded: {
            try {
                const text = dmsColorsView.text();
                if (!text)
                    return;
                root.matugenColors = JSON.parse(text);
                root.colorsLoaded = true;
            } catch (e) {
                root.log.warn(`ignoring unreadable dms colors: ${e}`);
                root.colorsLoaded = false;
            }
        }

        onFileChanged: dmsColorsView.reload()

        onLoadFailed: function (error) {
            if (!root.useLegacyDmsCache) {
                root.useLegacyDmsCache = true;
                return;
            }
            root.colorsLoaded = false;
        }
    }
}
