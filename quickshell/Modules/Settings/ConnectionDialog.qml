import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import Quickshell

// Sets one connection setting of a server library. It stays open until the daemon took the value.
WindowDialog {
    id: root

    property string libraryId: ""
    // "address" | "certificate" | "header"
    property string mode: "address"
    property bool saving: false
    property string refusal: ""
    property int _ticket: 0
    readonly property bool valid: first.text.trim() !== "" && (mode !== "header" || second.text !== "") && !saving

    function ask(wanted, initial) {
        _ticket++;
        mode = wanted;
        first.text = initial;
        second.text = "";
        refusal = "";
        saving = false;
        opened = true;
        first.forceActiveFocus();
        first.selectAll();
    }

    function save() {
        if (!valid)
            return;
        const value = first.text.trim();
        const values = mode === "address" ? {
            "secondAddress": value
        } : mode === "certificate" ? {
            "clientCert": value,
            "clientCertPassword": second.text
        } : {
            "header": value,
            "value": second.text
        };
        const ticket = ++_ticket;
        const self = root;
        saving = true;
        refusal = "";
        CatalogService.setConnection(libraryId, values, reply => {
            if (ticket !== self?._ticket)
                return;
            self.saving = false;
            const warning = reply.warning;
            if (reply.error)
                self.refusal = Phrases.reason(reply.code, reply.error, reply.detail);
            else if (warning)
                self.refusal = I18n.tr("Saved. %1", "a second address was saved but doesn't work, %1 is why").arg(Phrases.reason(warning.code, warning.error, warning.detail));
            else
                self.opened = false;
        });
    }

    title: mode === "address" ? I18n.tr("Second address", "connection setting: another address of the same server") : mode === "certificate" ? I18n.tr("Client certificate", "connection setting: a certificate that identifies this device to the server") : I18n.tr("Add header", "connection setting action: an extra request header")
    acceptEnabled: valid
    onAccepted: save()
    onRejected: opened = false
    // typed secrets don't stay behind
    onOpenedChanged: if (!opened)
        second.text = ""

    DTextField {
        id: first
        objectName: "connectionFirst"
        width: parent.width
        outlined: true
        labelText: root.mode === "address" ? I18n.tr("Server address", "add server dialog field") : root.mode === "certificate" ? I18n.tr("File (.p12 or .pfx)", "client certificate file field") : I18n.tr("Name", "a name: field label, sort key")
        onAccepted: root.mode === "address" ? root.save() : second.forceActiveFocus()
    }

    DButton {
        visible: root.mode === "certificate"
        text: I18n.tr("Choose file", "button that opens a file picker")
        backgroundColor: Theme.secondaryContainer
        textColor: Theme.onSecondaryContainer
        onClicked: picker.open()
    }

    DTextField {
        id: second
        objectName: "connectionSecond"
        visible: root.mode !== "address"
        width: parent.width
        outlined: true
        labelText: root.mode === "certificate" ? I18n.tr("Password", "add server dialog field") : I18n.tr("Value", "request header value field")
        supportingText: I18n.tr("Stored in the system keyring.", "where a secret is kept")
        echoMode: TextInput.Password
        showPasswordToggle: true
        onAccepted: root.save()
    }

    StyledText {
        objectName: "connectionRefusal"
        width: parent.width
        visible: root.refusal !== ""
        text: root.refusal
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.error
        wrapMode: Text.WordWrap
    }

    PathPicker {
        id: picker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose certificate", "file picker title")
        bucket: "certificate"
        filters: ["*.p12", "*.pfx"]
        onFileSelected: path => first.text = path
    }

    actions: [
        DButton {
            text: I18n.tr("Cancel", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.opened = false
        },
        DButton {
            objectName: "connectionSave"
            text: I18n.tr("Save", "dialog confirm button")
            enabled: root.valid
            busy: root.saving
            onClicked: root.save()
        }
    ]
}
