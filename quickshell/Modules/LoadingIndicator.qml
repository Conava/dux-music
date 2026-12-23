pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets

// DLoadingIndicator, built only while it shows: one takes about 6 ms, a third of a frame, and most never spin.
Loader {
    id: root

    // the shared indicator's own default
    property real size: 48
    property bool contained: false
    property color color: contained ? Theme.onPrimaryContainer : Theme.primary

    width: size
    height: size
    active: visible
    sourceComponent: DLoadingIndicator {
        size: root.size
        contained: root.contained
        color: root.color
    }
}
