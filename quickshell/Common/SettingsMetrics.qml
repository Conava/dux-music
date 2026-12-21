pragma Singleton

import QtQuick
import Quickshell
import qs.Common

Singleton {
    readonly property real windowWidth: 960
    readonly property real windowHeight: 760
    readonly property real windowMinWidth: 520
    readonly property real windowMinHeight: 420
    readonly property real sidebarWidth: 260
    readonly property real compactBreakpoint: 860
    readonly property real contentMaxWidth: 920
    // Now playing: the two previews stack below this
    readonly property real previewsSideBySideMinWidth: 560
    // a page's edit block lays out in two columns from this page width
    readonly property real pageEditorTwoColumnWidth: 900
    readonly property real pagePaddingV: Theme.spacingXL
    readonly property real paneMargin: Theme.windowInset
    readonly property real panePadding: Theme.spacingXL
    readonly property real rowPaddingH: Theme.spacingL + Theme.spacingXS
    readonly property real rowPaddingV: Theme.spacingL
    readonly property real rowContentSpacing: Theme.spacingL
    readonly property real sectionLabelTopGap: Theme.spacingS
    readonly property real sectionLabelBottomGap: Theme.spacingM
    readonly property real navIconSize: Theme.avatarSize
    readonly property real navItemMinHeight: Theme.listItemHeight
    readonly property real navGroupGap: Theme.spacingM
    readonly property real buttonGroupCompactThreshold: Theme.spacingXL * 8
    readonly property real navCardMinWidth: 120
    // a picture is as high as this share of its width, as in the window layout tiles
    readonly property real navPictureRatio: 0.4
    // the rail's share of a window in a picture, the bar's height in it
    readonly property real navPictureRailShare: 0.24
    readonly property real navPictureNarrowShare: 0.3
    readonly property real navPictureBarHeight: Theme.spacingL
    readonly property real choiceCardWidth: 104
    readonly property real choicePictureHeight: 60
    // a panel's share of the width in a picture of the full view
    readonly property real fullPicturePaneShare: 0.26
    // below this page width a media type's row leaves out the hover buttons
    readonly property real compactTypeRowWidth: 560
    // the editor shows its two menus side by side from this width
    readonly property real twoMenusWidth: 440
    readonly property real fieldWidth: 320
    readonly property real dropdownWidth: fieldWidth / 2
    // M3 linear progress track
    readonly property real usageBarHeight: 4
    readonly property real highlightBlend: 0.2
    readonly property color paneColor: Theme.floatingWindowPaneSurface
    readonly property color sidebarRowColor: Theme.lightSurfaces ? rowColor : Theme.floatingWindowPaneSurface
    readonly property color rowColor: Theme.foregroundColor(Theme.hostChipSurface, true)
    readonly property int fadeDuration: Theme.expressiveDurations.expressiveEffects
}
