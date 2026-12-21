pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules

// The full view as Settings pictures it: the picked layout over its background, with its panels open. Every option comes
// from UiConfig, the panes from here, so Router's stay as they are.
Rectangle {
    id: root

    readonly property var panes: UiConfig.lyricsOn && UiConfig.sideLayout && UiConfig.sideButtons ? ["lyrics", "queue"] : ["queue"]

    color: Theme.hostSurface
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    Loader {
        anchors.fill: parent
        active: UiConfig.ambientMode
        sourceComponent: FullViewBackground {}
    }

    Loader {
        anchors.fill: parent
        anchors.topMargin: Theme.spacingXL
        sourceComponent: UiConfig.sideLayout ? sideLayout : barLayout
    }

    Component {
        id: sideLayout
        FullViewSide {
            shown: visible
            viewPanes: root.panes
            lastPane: "queue"
        }
    }

    Component {
        id: barLayout
        FullViewBar {
            shown: visible
            viewPanes: root.panes
            lastPane: "queue"
        }
    }
}
