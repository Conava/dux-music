import QtQuick
import qs.Common

// Base of every setup step: a column the host sizes, and the control that takes the focus when the step shows.
Column {
    // wide enough for two columns of facts
    readonly property bool wide: width >= PlayerMetrics.setupTwoColumnWidth
    // the column width the step asks for, 0 for the setup's own; the host narrows it to fit the window
    property real wantedWidth: 0
    // the height of the window area the step has; a step that scrolls inside itself fills it
    property real viewportHeight: 0

    spacing: Theme.spacingL

    function focusFirst() {
    }
}
