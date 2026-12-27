import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules.Settings

// Asks an installation from before the online services' switches what the setup asks a new one. Nothing is sent to the
// new services until Done; closed any other way, it comes again at the next start.
WindowDialog {
    id: root
    objectName: "onlineNotice"

    readonly property bool wanted: Router.setupDecided && !Router.setupOpen && CatalogService.libraries.length > 0 && !SettingsService.servicesSeen

    Connections {
        target: Router

        function onServicesAsked() {
            root.opened = true;
        }
    }

    title: I18n.tr("Online Services & Data Collection", "setup step title: online services and the listening history")
    onWantedChanged: if (wanted)
        opened = true
    Component.onCompleted: if (wanted)
        opened = true
    // Enter is no answer: only Done confirms
    acceptEnabled: false
    onRejected: opened = false

    OnlineChoices {}

    actions: [
        DButton {
            text: I18n.tr("Done", "edit mode finish button")
            onClicked: {
                root.opened = false;
                SettingsService.confirmServices();
            }
        }
    ]
}
