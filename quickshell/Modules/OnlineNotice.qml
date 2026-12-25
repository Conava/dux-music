import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules.Settings

// Asks an installation from before the online services' switches once what the setup asks a new one. Nothing is sent
// to the new services until it closes, whichever way.
WindowDialog {
    id: root
    objectName: "onlineNotice"

    readonly property bool wanted: Router.setupDecided && !Router.setupOpen && CatalogService.libraries.length > 0 && !SettingsService.servicesSeen

    title: I18n.tr("Choose what goes online", "setup step title: online services and the listening history")
    onWantedChanged: if (wanted)
        opened = true
    Component.onCompleted: if (wanted)
        opened = true
    onAccepted: finish()
    onRejected: finish()

    function finish() {
        opened = false;
        SettingsService.confirmServices();
    }

    OnlineChoices {}

    actions: [
        DButton {
            text: I18n.tr("Done", "edit mode finish button")
            onClicked: root.finish()
        }
    ]
}
