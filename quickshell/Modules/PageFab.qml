import QtQuick
import QtQuick.Window
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// A page's primary action, centred at its bottom. While it shows, the toast stands above it.
DFab {
    id: root

    readonly property var hostWindow: Window.window

    anchors.horizontalCenter: parent.horizontalCenter
    anchors.bottom: parent.bottom
    anchors.bottomMargin: Theme.spacingL + Router.pageEndInset
    onVisibleChanged: Router.showFab(root, visible)
    Component.onCompleted: Router.showFab(root, visible)
    Component.onDestruction: Router.showFab(root, false)
}
