import QtQuick
import qs.Common

// Base of every setup step: a column the host sizes, and the control that takes the focus when the step shows.
Column {
    // wide enough for two columns of facts
    readonly property bool wide: width >= PlayerMetrics.setupTwoColumnWidth

    spacing: Theme.spacingL

    function focusFirst() {
    }
}
