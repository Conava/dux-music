import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Modules
import qs.Widgets

DFloatingWindow {
    id: window

    readonly property SettingsView view: settingsView

    // page: "" (as it was), a tab id, or "<tab>/<sub-page>"
    function open(page) {
        visible = true;
        settingsView.open(page);
    }

    function openAt(entry) {
        visible = true;
        settingsView.openAt(entry);
    }

    title: I18n.tr("Dux Music Settings", "settings window title")
    minimumSize: Qt.size(SettingsMetrics.windowMinWidth, SettingsMetrics.windowMinHeight)
    implicitWidth: SettingsMetrics.windowWidth
    implicitHeight: screen ? Math.min(SettingsMetrics.windowHeight, screen.height - PlayerMetrics.screenMargin) : SettingsMetrics.windowHeight
    surfaceColor: Theme.withAlpha(Theme.hostRecessSurface, Theme.floatingWindowTransparency)
    visible: false
    onClosed: visible = false

    SettingsView {
        id: settingsView
        anchors.fill: parent
        focus: true
        shown: window.visible
        hostControls: windowControls
        onCloseRequested: window.visible = false
    }

    Snackbar {
        inSettings: true
        z: Theme.zToast
    }

    FloatingWindowControls {
        id: windowControls
        targetWindow: window
    }
}
