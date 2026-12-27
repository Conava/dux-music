import QtQuick
import qs.Common

// What the two layouts of the full view share. The view places one between its header and its bottom edge.
Item {
    id: root

    // the travelling cover stands in for the layout's own
    property bool artHeld: false
    // on screen and not under the bottom sheet, so its lines and the seekbar may move
    property bool shown: false
    // takes the focus back from a title that stops being a link
    property Item home: null
    // the cover the flight lands on
    property PlayerArt artItem: null
    // what the controls take at the bottom; the window's snackbar sits above it
    property real controlsHeight: 0
    // the panes asked for, in the order they were opened; the settings' preview passes its own
    property var viewPanes: Router.viewPanes
    // the panes' contents where the settings' preview shows samples (FullViewPanes.samples)
    property var samplePanes: null
    // FullViewControls.cardOutline, for the same preview
    property real cardOutline: 0
    // the panes that show. From the layout's own room: Router's say arrives after the first frame, and a panel would
    // slide in with the view
    readonly property var openPanes: singlePane ? viewPanes.slice(-1) : viewPanes
    // there is room for one open pane, so only the last opened shows
    property bool singlePane: true

    // narrow, the lyrics and the queue are in the view's bottom sheet and the layout holds the player alone
    readonly property bool wide: width >= PlayerMetrics.fullWideBreakpoint
    readonly property bool animated: Theme.animationsEnabled && visible
    readonly property real margin: wide ? Theme.spacingXL : Theme.spacingL
}
