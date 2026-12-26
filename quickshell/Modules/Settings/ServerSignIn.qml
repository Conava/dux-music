pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import Quickshell

// A server library's address and sign-in: a password, tested before it is saved, or a Quick Connect code.
Column {
    id: root

    // the library signing in again, "" for a new one
    property string libraryId: ""
    property string kind: ""
    // a new library's name, for its Quick Connect sign-in
    property string name: ""
    // "" | "testing" | "ok" | "failed"
    property string testState: ""
    property string testMessage: ""
    // "password" | "quickConnect"
    property string method: "password"
    // submit() waits for the connection test it started
    property bool savePending: false
    property int testTicket: 0
    // a new server's address is checked first: "address" | "checking" | "error" | "form"
    property string stage: "address"
    property string probeMessage: ""
    property string probeCode: ""
    // the probe filled in the scheme; that edit isn't the user going back to the address step
    property bool applyingProbe: false
    // what the check said of Quick Connect; undefined when it didn't say
    property var probedQuick: undefined
    property int probeTicket: 0
    // a certificate the address presented and the system doesn't trust: {address, fingerprint, changed}
    property var certificate: null
    // the one accepted for the address as typed, sent with every call
    property string fingerprint: ""
    // the server asked for a client certificate or refused the request, so the fields for them show
    property bool asksConnection: false
    property int headerCount: 1

    readonly property bool editing: libraryId !== ""
    readonly property var library: editing ? PlayerService.library(libraryId) : null
    readonly property string url: urlField.text.trim().replace(/\/+$/, "")
    // an edit that leaves for another server takes that server's certificate and headers
    readonly property bool moving: editing && url !== "" && CatalogService.otherServer(library?.url ?? "", url)
    // an address the daemon calls malformed can't work on a second try
    readonly property bool canSkipCheck: probeCode !== "badAddress" && probeCode !== "credentialsInAddress"
    readonly property string user: userField.text.trim()
    readonly property string password: passwordField.text
    readonly property var quickConnect: CatalogService.quickConnect
    readonly property string quickState: quickConnect.state
    // a library that signs in with a code has no password to ask for, until its sign-in expires
    readonly property bool codeLibrary: editing && library?.auth === "quickConnect"
    readonly property bool signInExpired: editing && library?.errorCode === "signInExpired"
    // a new server shows only its address until the check passes or is skipped
    readonly property bool atAddress: !editing && stage !== "form"
    readonly property bool checking: stage === "checking"
    readonly property bool quickOffered: editing ? (library?.capabilities ?? []).indexOf("quickConnect") >= 0 && url === (library?.url ?? "") : CatalogService.quickConnectKinds.indexOf(kind) >= 0 && probedQuick !== false
    readonly property bool quickMode: quickOffered && method === "quickConnect"
    readonly property bool passwordForm: !quickMode && !atAddress
    readonly property bool keepsPassword: editing && passwordField.text === "" && !noPassword.checked
    // a login is tested before it is saved, unless the saved password is kept
    readonly property bool needsTest: testState !== "ok" && !keepsPassword
    readonly property bool quickBusy: quickMode && ["requesting", "waiting", "approved"].indexOf(quickState) >= 0
    readonly property bool valid: blocker === "" && !quickMode
    readonly property string blocker: {
        if (atAddress)
            return url === "" ? I18n.tr("Enter the server address.", "Quick Connect state before a code can be asked for") : "";
        if (codeLibrary && keepsPassword)
            return I18n.tr("Enter the password.", "edit server dialog, why save is disabled");
        if (url === "" || user === "")
            return I18n.tr("Enter the server address and user name.", "add server dialog, why add is disabled");
        if (editing && url !== (library?.url ?? "") && keepsPassword)
            return I18n.tr("Enter the password again for a new server address.", "edit server dialog, why save is disabled");
        return "";
    }

    // the fields typed in
    signal edited
    // submit() passed: the sign-in was tested or needs no test
    signal ready

    function reset(address, account) {
        urlField.text = address;
        userField.text = account;
        passwordField.text = "";
        noPassword.checked = false;
        fingerprint = "";
        certificate = null;
        backToAddress();
        testMessage = "";
        if (signInExpired && codeLibrary && quickOffered)
            selectMethod("quickConnect");
    }

    // What reaching the server takes beyond its address: of an edit that stays the library's own, else the fields.
    function connection() {
        if (editing && !moving)
            return {
                "library": libraryId
            };
        if (!asksConnection)
            return {};
        const headers = {};
        for (let i = 0; i < headerFields.count; i++) {
            const row = headerFields.itemAt(i) as HeaderFields;
            if (row && row.name !== "")
                headers[row.name] = row.value;
        }
        return {
            "clientCert": certificateField.text.trim(),
            "clientCertPassword": certificatePassword.text,
            "headers": headers
        };
    }

    // why: of a move, shown by the fields as the address check of a new server shows it
    function offerConnection(code, why) {
        if ((editing && !moving) || (code !== "addressRefused" && code !== "clientCertificateNeeded"))
            return;
        asksConnection = true;
        if (editing)
            probeMessage = why;
    }

    // A failed test only says the sign-in didn't work; the address check says whether the new server wants more.
    function askMoved() {
        const ticket = testTicket;
        const self = root;
        PlayerService.probeServer(kind, url, r => {
            if (ticket === self.testTicket && r.error)
                self.offerConnection(r.code, Phrases.reason(r.code, r.error));
        }, fingerprint, connection());
    }

    // they belong to one server
    function dropConnection() {
        asksConnection = false;
        probeMessage = "";
        certificateField.text = "";
        certificatePassword.text = "";
        headerCount = 1;
        for (let i = 0; i < headerFields.count; i++)
            (headerFields.itemAt(i) as HeaderFields)?.empty();
    }

    function clear() {
        dropConnection();
        passwordField.text = "";
        invalidateTest();
        CatalogService.cancelQuickConnect();
    }

    function connectionEdited() {
        invalidateTest();
        edited();
    }

    // Reads the certificate out of a refusal, whose detail is "host:port fingerprint".
    function offerCertificate(code, detail) {
        const at = detail.lastIndexOf(" ");
        certificate = (code === "certificateUntrusted" || code === "certificateChanged") && at > 0 ? {
            "address": detail.slice(0, at),
            "fingerprint": detail.slice(at + 1),
            "changed": code === "certificateChanged"
        } : null;
    }

    function acceptCertificate() {
        const accepted = certificate.fingerprint;
        const again = stage === "error";
        // only an https address has a certificate, so one typed without a scheme was tried as https
        if (url.indexOf("://") < 0)
            showAddress("https://" + url);
        fingerprint = accepted;
        certificate = null;
        if (again)
            check();
        else
            runTest();
    }

    // Back to the address step: the check no longer holds, and a running one is dropped.
    function backToAddress() {
        probeTicket++;
        stage = "address";
        probeMessage = "";
        probeCode = "";
        probedQuick = undefined;
        certificate = null;
        method = "password";
        dropConnection();
        CatalogService.cancelQuickConnect();
        invalidateTest();
    }

    function check() {
        if (url === "" || checking)
            return;
        stage = "checking";
        const ticket = ++probeTicket;
        // ids throw once this is destroyed; a captured object reads undefined, so the checks below drop the reply
        const self = root;
        const field = userField;
        PlayerService.probeServer(kind, url, r => {
            if (ticket !== self.probeTicket || !self.checking)
                return;
            if (r.error) {
                self.probeMessage = Phrases.reason(r.code, r.error);
                self.probeCode = r.code;
                self.stage = "error";
                self.offerCertificate(r.code, r.detail);
                self.offerConnection(r.code, self.probeMessage);
                return;
            }
            self.probedQuick = r.quickConnect;
            if (r.url && r.url !== self.url)
                self.showAddress(r.url);
            self.stage = "form";
            field.forceActiveFocus();
        }, fingerprint, connection());
    }

    function showAddress(address) {
        applyingProbe = true;
        urlField.text = address;
        applyingProbe = false;
    }

    function skipCheck() {
        probeTicket++;
        probedQuick = undefined;
        stage = "form";
        userField.forceActiveFocus();
    }

    function focusFirst() {
        urlField.forceActiveFocus();
    }

    function startQuickConnect() {
        if (url === "")
            return;
        CatalogService.startQuickConnect(libraryId, kind, name, url, fingerprint, editing ? {} : connection());
    }

    function selectMethod(next) {
        method = next;
        invalidateTest();
        if (next === "quickConnect")
            startQuickConnect();
        else
            CatalogService.cancelQuickConnect();
    }

    // A field edit or closing makes a running test's reply stale.
    function invalidateTest() {
        testTicket++;
        testState = "";
        savePending = false;
    }

    function runTest() {
        testState = "testing";
        certificate = null;
        probeMessage = "";
        PlayerService.testServer(kind, url, user, passwordField.text, ++testTicket, fingerprint, connection());
    }

    function submit() {
        if (!valid || testState === "testing")
            return;
        if (atAddress) {
            check();
            return;
        }
        if (needsTest) {
            savePending = true;
            runTest();
            return;
        }
        ready();
    }

    // the libraries.update fields of an edit; a password left out keeps the saved one
    function patch() {
        return {
            "url": url,
            "user": user,
            "password": noPassword.checked ? "" : passwordField.text || undefined,
            // back to a password, from a library that signed in with a code
            "auth": codeLibrary ? "" : undefined,
            "fingerprint": fingerprint,
            "connection": moving && asksConnection ? connection() : undefined
        };
    }

    // one extra request header of a new server
    component HeaderFields: Column {
        readonly property string name: headerName.text.trim()
        readonly property string value: headerValue.text

        function empty() {
            headerName.text = "";
            headerValue.text = "";
        }
        width: parent?.width ?? 0
        spacing: root.spacing

        DTextField {
            id: headerName
            objectName: "newHeaderName"
            width: parent.width
            outlined: true
            labelText: I18n.tr("Header name", "add server dialog field: name of an extra request header")
            leftIconName: "data_object"
            onTextChanged: root.connectionEdited()
        }

        DTextField {
            id: headerValue
            objectName: "newHeaderValue"
            width: parent.width
            outlined: true
            labelText: I18n.tr("Header value", "add server dialog field: value of an extra request header")
            supportingText: I18n.tr("Stored in the system keyring.", "where a secret is kept")
            echoMode: TextInput.Password
            showPasswordToggle: true
            leftIconName: "key"
            onTextChanged: root.connectionEdited()
        }
    }

    width: parent?.width ?? 0
    onKindChanged: backToAddress()
    Component.onDestruction: CatalogService.cancelQuickConnect()

    Connections {
        target: PlayerService
        function onServerTestFinished(ok, message, ticket, code, detail) {
            if (ticket !== root.testTicket || root.testState !== "testing")
                return;
            root.offerCertificate(code, detail);
            root.offerConnection(code, message);
            if (!ok && root.moving && !root.asksConnection)
                root.askMoved();
            root.testState = ok ? "ok" : "failed";
            root.testMessage = message;
            const pending = root.savePending;
            root.savePending = false;
            if (ok && pending)
                root.ready();
        }
    }

    StyledText {
        width: parent.width
        visible: root.signInExpired
        text: Phrases.reason("signInExpired")
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.error
        wrapMode: Text.WordWrap
    }

    DTextField {
        id: urlField
        width: parent.width
        outlined: true
        labelText: I18n.tr("Server address", "add server dialog field")
        placeholderText: I18n.tr("https://music.example.net", "example server address in the add server dialog")
        leftIconName: "dns"
        enabled: !root.quickBusy && !root.checking
        onTextChanged: {
            if (!root.applyingProbe) {
                // accepted for the address it was shown for
                root.fingerprint = "";
                root.certificate = null;
            }
            if (root.editing && !root.applyingProbe && root.asksConnection)
                root.dropConnection();
            if (!root.editing && root.stage !== "address" && !root.applyingProbe)
                root.backToAddress();
            root.invalidateTest();
            root.edited();
            if (["off", "failed", "expired"].indexOf(root.quickState) >= 0)
                CatalogService.cancelQuickConnect();
        }
    }

    StyledText {
        width: parent.width
        objectName: "addressProblem"
        visible: (root.stage === "error" || root.moving && root.asksConnection && root.testState !== "ok") && root.certificate === null && root.probeMessage !== ""
        text: root.probeMessage
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.error
        wrapMode: Text.WordWrap
    }

    // a certificate to accept by its fingerprint
    SettingsGroup {
        objectName: "certificateOffer"
        visible: root.certificate !== null
        width: parent.width

        SettingsRow {
            title: root.certificate?.changed ? I18n.tr("The certificate changed", "server dialog: another certificate than the accepted one") : I18n.tr("Certificate not trusted", "server dialog: a certificate that can be accepted by its fingerprint")
            subtitle: I18n.tr("SHA-256 fingerprint: %1", "certificate fingerprint, %1 is the hex digits").arg(Phrases.fingerprint(root.certificate?.fingerprint ?? ""))
            iconName: "gpp_maybe"
            iconColor: Theme.error
            searchable: false

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                objectName: "certificateAccept"
                text: I18n.tr("Accept", "button that accepts a server certificate")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: root.acceptCertificate()
            }
        }
    }

    Column {
        objectName: "connectionFields"
        visible: root.asksConnection
        width: parent.width
        spacing: root.spacing

        DTextField {
            id: certificateField
            objectName: "newCertificateFile"
            width: parent.width
            outlined: true
            labelText: I18n.tr("Client certificate (.p12 or .pfx)", "add server dialog field: a certificate file")
            leftIconName: "badge"
            onTextChanged: root.connectionEdited()
        }

        DButton {
            text: I18n.tr("Choose file", "button that opens a file picker")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: certificatePicker.open()
        }

        DTextField {
            id: certificatePassword
            objectName: "newCertificatePassword"
            visible: certificateField.text !== ""
            width: parent.width
            outlined: true
            labelText: I18n.tr("Certificate password", "add server dialog field")
            supportingText: I18n.tr("Stored in the system keyring.", "where a secret is kept")
            echoMode: TextInput.Password
            showPasswordToggle: true
            leftIconName: "key"
            onTextChanged: root.connectionEdited()
        }

        Repeater {
            id: headerFields
            model: root.headerCount

            HeaderFields {}
        }

        DButton {
            // the daemon's limit
            visible: root.headerCount < 8
            text: I18n.tr("Add header", "connection setting action: an extra request header")
            iconName: "add"
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: root.headerCount++
        }
    }

    PathPicker {
        id: certificatePicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose certificate", "file picker title")
        bucket: "certificate"
        filters: ["*.p12", "*.pfx"]
        onFileSelected: path => certificateField.text = path
    }

    DButtonGroup {
        visible: root.quickOffered && !root.atAddress
        model: [
            {
                "text": I18n.tr("Password", "add server dialog field"),
                "icon": "key"
            },
            {
                "text": I18n.tr("Quick Connect", "add server dialog sign-in method"),
                "icon": "qr_code"
            }
        ]
        currentIndex: root.method === "quickConnect" ? 1 : 0
        onSelectionChanged: (index, selected) => {
            if (selected && root.method !== (index === 1 ? "quickConnect" : "password"))
                root.selectMethod(index === 1 ? "quickConnect" : "password");
        }
    }

    SettingsGroup {
        visible: root.quickMode
        width: parent.width

        SettingsRow {
            visible: root.quickState === "requesting" || root.quickState === "approved"
            title: root.quickState === "approved" ? I18n.tr("Approved. Signing in…", "Quick Connect state") : I18n.tr("Getting a code…", "Quick Connect state")
            searchable: false

            LoadingIndicator {
                anchors.verticalCenter: parent.verticalCenter
                size: Theme.iconSizeMedium
            }
        }

        SettingsRow {
            visible: root.quickState === "" && root.url === ""
            title: I18n.tr("Enter the server address.", "Quick Connect state before a code can be asked for")
            iconName: "dns"
            searchable: false
        }

        SettingsRow {
            visible: root.quickState === "waiting"
            title: root.quickConnect.code
            titleColor: Theme.primary
            subtitle: I18n.tr("On a signed-in device, open Settings, then Quick Connect, and enter this code.", "Quick Connect instructions")
            searchable: false

            DActionButton {
                anchors.verticalCenter: parent.verticalCenter
                iconName: "content_copy"
                tooltipText: I18n.tr("Copy", "copy a config snippet")
                Accessible.name: tooltipText
                onClicked: {
                    Quickshell.clipboardText = root.quickConnect.code;
                    Router.notify(I18n.tr("Copied", "toast after text was copied to the clipboard"));
                }
            }
        }

        SettingsRow {
            visible: root.quickState === "waiting"
            title: I18n.tr("Waiting for approval", "Quick Connect state")
            subtitle: I18n.tr("The code expires after 10 minutes.", "Quick Connect hint")
            searchable: false

            LoadingIndicator {
                anchors.verticalCenter: parent.verticalCenter
                size: Theme.iconSizeMedium
            }
        }

        SettingsRow {
            visible: ["failed", "expired", "off"].indexOf(root.quickState) >= 0
            title: root.quickState === "expired" ? I18n.tr("The code expired", "Quick Connect state") : root.quickState === "off" ? Phrases.reason("quickConnectOff") : I18n.tr("Couldn't sign in with Quick Connect", "Quick Connect state")
            subtitle: root.quickState === "expired" ? I18n.tr("It wasn't approved in time.", "Quick Connect state") : root.quickState === "off" ? I18n.tr("Sign in with a password instead.", "Quick Connect state") : Phrases.reason(root.quickConnect.errorCode, "", root.quickConnect.errorDetail)
            iconName: "error"
            iconColor: Theme.error
            searchable: false
        }
    }

    DButton {
        visible: root.quickMode && (root.quickState === "failed" || root.quickState === "expired" || (root.quickState === "" && root.url !== ""))
        text: root.quickState === "expired" ? I18n.tr("Get a new code", "Quick Connect action") : root.quickState === "" ? I18n.tr("Get a code", "Quick Connect action") : I18n.tr("Try again", "library action that checks an unavailable library again")
        backgroundColor: Theme.secondaryContainer
        textColor: Theme.onSecondaryContainer
        enabled: root.url !== ""
        onClicked: root.startQuickConnect()
    }

    DTextField {
        id: userField
        visible: root.passwordForm
        width: parent.width
        outlined: true
        labelText: I18n.tr("User name", "add server dialog field")
        leftIconName: "person"
        onTextChanged: {
            root.invalidateTest();
            root.edited();
        }
    }

    DTextField {
        id: passwordField
        visible: root.passwordForm
        width: parent.width
        outlined: true
        labelText: I18n.tr("Password", "add server dialog field")
        supportingText: root.editing ? noPassword.checked ? "" : I18n.tr("Leave empty to keep the saved password. Stored in the system keyring.", "edit server dialog password hint") : I18n.tr("Leave empty if the account has none. Stored in the system keyring.", "add server dialog password hint")
        enabled: !noPassword.checked
        echoMode: TextInput.Password
        showPasswordToggle: true
        leftIconName: "key"
        onTextChanged: {
            root.invalidateTest();
            root.edited();
        }
    }

    DToggle {
        id: noPassword
        visible: root.passwordForm && root.editing
        width: parent.width
        text: I18n.tr("Account has no password", "edit server dialog toggle")
        onToggled: value => {
            checked = value;
            passwordField.text = "";
            root.invalidateTest();
            root.edited();
        }
    }

    Row {
        visible: root.passwordForm
        spacing: Theme.spacingM

        DButton {
            text: I18n.tr("Test connection", "add server dialog action")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            busy: root.testState === "testing"
            enabled: root.testState !== "testing" && root.url !== ""
            onClicked: root.runTest()
        }

        StyledText {
            anchors.verticalCenter: parent.verticalCenter
            visible: root.testState === "ok" || root.testState === "failed"
            text: root.testState === "ok" ? I18n.tr("Connected", "add server dialog, connection test passed") : I18n.tr("Couldn't connect to server", "add server dialog, connection test failed title")
            font.pixelSize: Theme.fontSizeMedium
            color: root.testState === "ok" ? Theme.primary : Theme.error
        }
    }

    StyledText {
        width: parent.width
        visible: root.passwordForm && root.testState === "failed" && root.testMessage !== "" && root.certificate === null
        text: root.testMessage
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }
}
