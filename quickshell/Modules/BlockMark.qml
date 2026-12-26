import QtQuick
import qs.Common
import qs.DCommon.Widgets

// The mark of a blocked song, after its title; the title leaves `room` for it.
DIcon {
    property bool shown: false
    readonly property real room: shown ? width + Theme.spacingXS : 0

    visible: shown
    name: "block"
    size: Theme.iconSizeSmall
}
