pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import Quickshell

// How a server library is reached beside its address. One row until any of it is used.
SettingsCard {
    id: root

    property string libraryId: ""
    readonly property var library: PlayerService.library(libraryId)
    property bool opened: false
    readonly property bool shown: opened || (library?.usesConnection ?? false)
    readonly property var certificate: library?.certificate ?? null

    function change(values) {
        CatalogService.setConnection(libraryId, values, reply => {
            if (reply.error)
                DaemonBridge.notice(Phrases.reason(reply.code, reply.error, reply.detail));
        });
    }

    function edit(mode, initial) {
        (dialog.get() as ConnectionDialog).ask(mode, initial);
    }

    onLibraryIdChanged: opened = false

    title: shown ? I18n.tr("Connection", "library page section: how the server is reached") : ""

    OnDemand {
        id: dialog

        ConnectionDialog {
            host: root
            libraryId: root.libraryId
        }
    }

    SettingsRow {
        objectName: "connectionRow"
        visible: !root.shown
        title: I18n.tr("Connection", "library page section: how the server is reached")
        subtitle: I18n.tr("Second address, certificates and headers.", "description of the row that shows the connection settings")
        keywords: "vpn proxy tls mtls"
        iconName: "lan"
        showChevron: true
        clickable: true
        onClicked: {
            root.opened = true;
            // the row is gone with the click
            Qt.callLater(() => secondRow.forceActiveFocus(Qt.TabFocusReason));
        }
    }

    SettingsRow {
        objectName: "pendingCertificateRow"
        visible: root.shown && root.certificate !== null
        searchable: false
        title: root.certificate?.changed ? I18n.tr("The certificate changed", "server dialog: another certificate than the accepted one") : I18n.tr("Certificate not trusted", "server dialog: a certificate that can be accepted by its fingerprint")
        subtitle: root.certificate ? root.certificate.address + "\n" + I18n.tr("SHA-256 fingerprint: %1", "certificate fingerprint, %1 is the hex digits").arg(Phrases.fingerprint(root.certificate.fingerprint)) : ""
        iconName: "gpp_maybe"
        iconColor: Theme.error

        DButton {
            anchors.verticalCenter: parent.verticalCenter
            objectName: "pendingCertificateAccept"
            text: I18n.tr("Accept", "button that accepts a server certificate")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: root.change({
                "certificate": root.certificate.address,
                "fingerprint": root.certificate.fingerprint
            })
        }
    }

    SettingsRow {
        id: secondRow
        objectName: "secondAddressRow"
        visible: root.shown
        title: I18n.tr("Second address", "connection setting: another address of the same server")
        subtitle: root.library?.otherNetwork ? root.library.secondUrl + "\n" + I18n.tr("The first address isn't used on unknown networks.", "second server address: why everything goes over it") : root.library?.secondUrl || I18n.tr("Used when the first address doesn't answer.", "second server address description")
        iconName: "alt_route"
        clickable: true
        onClicked: root.edit("address", root.library?.secondUrl ?? "")

        DButton {
            anchors.verticalCenter: parent.verticalCenter
            objectName: "useHere"
            visible: root.library?.otherNetwork ?? false
            text: I18n.tr("Use here", "button that uses the first server address on the current network")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: root.change({
                "useHere": true
            })
        }

        DActionButton {
            anchors.verticalCenter: parent.verticalCenter
            visible: (root.library?.secondUrl ?? "") !== ""
            iconName: "close"
            tooltipText: I18n.tr("Remove second address", "connection setting action")
            Accessible.name: tooltipText
            onClicked: root.change({
                "secondAddress": ""
            })
        }
    }

    SettingsRow {
        objectName: "clientCertRow"
        visible: root.shown
        title: I18n.tr("Client certificate", "connection setting: a certificate that identifies this device to the server")
        subtitle: root.library?.clientCert ? FilesService.label(root.library.clientCert) : ""
        keywords: "mtls p12 pfx"
        iconName: "badge"
        clickable: true
        onClicked: root.edit("certificate", root.library?.clientCert ?? "")

        DActionButton {
            anchors.verticalCenter: parent.verticalCenter
            visible: (root.library?.clientCert ?? "") !== ""
            iconName: "close"
            tooltipText: I18n.tr("Remove client certificate", "connection setting action")
            Accessible.name: tooltipText
            onClicked: root.change({
                "clientCert": "",
                "clientCertPassword": ""
            })
        }
    }

    Repeater {
        model: root.shown ? root.library?.headers ?? [] : []

        SettingsRow {
            id: header
            required property string modelData
            objectName: "headerRow"
            searchable: false
            title: modelData
            subtitle: I18n.tr("Request header", "an extra header sent with every request to the server")
            iconName: "data_object"

            DActionButton {
                anchors.verticalCenter: parent.verticalCenter
                iconName: "close"
                tooltipText: I18n.tr("Remove header", "connection setting action")
                Accessible.name: Phrases.named(tooltipText, header.title)
                onClicked: root.change({
                    "header": header.modelData,
                    "value": ""
                })
            }
        }
    }

    Repeater {
        model: root.shown ? root.library?.trust ?? [] : []

        SettingsRow {
            id: accepted
            // {address, fingerprint}
            required property var modelData
            objectName: "acceptedCertificateRow"
            searchable: false
            title: I18n.tr("Accepted certificate", "a server certificate accepted by its fingerprint")
            subtitle: modelData.address + "\n" + I18n.tr("SHA-256 fingerprint: %1", "certificate fingerprint, %1 is the hex digits").arg(Phrases.fingerprint(modelData.fingerprint))
            iconName: "verified_user"

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Forget", "button that forgets an accepted certificate")
                Accessible.name: Phrases.named(text, accepted.modelData.address)
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: root.change({
                    "certificate": accepted.modelData.address,
                    "fingerprint": ""
                })
            }
        }
    }

    SettingsRow {
        objectName: "addHeaderRow"
        visible: root.shown
        title: I18n.tr("Add header", "connection setting action: an extra request header")
        keywords: "proxy authorization"
        iconName: "add"
        clickable: true
        onClicked: root.edit("header", "")
    }
}
