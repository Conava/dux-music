import QtQuick
import qs.Common

// What the two layouts of the full view share. The view places one between its header and its bottom edge.
Item {
    id: root

    // the travelling cover stands in for the layout's own
    property bool artHeld: false
    // on screen and not under the bottom sheet, so its lines and the seekbar may move
    property bool shown: false
    // the cover the flight lands on
    property PlayerArt artItem: null
    // what the controls take at the bottom; the window's snackbar sits above it
    property real controlsHeight: 0
    // there is room for one open pane, so only the last opened shows
    property bool singlePane: true

    // narrow, the lyrics and the queue are in the view's bottom sheet and the layout holds the player alone
    readonly property bool wide: width >= PlayerMetrics.fullWideBreakpoint
    readonly property bool animated: Theme.animationsEnabled && visible
    readonly property real margin: wide ? Theme.spacingXL : Theme.spacingL
}
