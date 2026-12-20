pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// A session library's Log in step: copy the session of a signed-in browser profile, sign in through the browser that
// opens links (at once when it already holds a session, else on its sign-in page), or paste cookies. The import
// answers with a ticket that the host's Add or Save sends to the daemon. The host draws the footer: Back and Cancel,
// Import on the paste step, Add or Save once signed in. A new library of a kind that works without an account also
// offers that, as a row of its own that the host answers.
Column {
    id: root

    // the library signing in again, "" for a new one
    property string libraryId: ""
    property string kind: ""
    // the dialog is open on this step; nothing is requested or polled otherwise
    property bool active: false

    // "options", "profiles", "paste" or "signed"
    readonly property string step: currentStep
    property string currentStep: "options"

    // from the last import, "" until one succeeded
    property string ticket: ""
    property string account: ""
    // the row whose import runs ("copy", "open", "paste", "import" or a profile id), "" while none does
    property string importing: ""
    property bool listing: false
    // the row a failure belongs to, with its text; on the paste step the field shows it
    property string errorRow: ""
    property string errorText: ""
    // the sign-in page is open and its browser is asked until it holds a session
    property bool watching: false
    // the browser the page opened in, "" when the system's default browser is unknown
    property string watchBrowser: ""
    property double watchUntil: 0
    property bool polling: false
    property var sessions: []
    property bool refused: false
    property int listTicket: 0
    property int importTicket: 0
    property int pollTicket: 0

    readonly property int pollInterval: 2000
    readonly property int watchLimit: 300000
    // a Cookie header that holds the session cookie; anything else on the clipboard is never sent
    readonly property var cookiePattern: /(^|;\s*)(SAPISID|__Secure-3PAPISID)=/
    readonly property bool busy: importing !== "" || listing
    readonly property string waitingText: watchBrowser !== "" ? I18n.tr("Waiting for sign-in in %1", "sign-in option while the sign-in page is open, %1 is a browser").arg(browserLabel(watchBrowser)) : I18n.tr("Waiting for sign-in in the browser", "sign-in option while the sign-in page is open")
    readonly property bool canImport: step === "paste" && !busy
    readonly property string signInUrl: OnlineCatalogService.sessionKinds.find(k => k.kind === kind)?.signInUrl ?? ""
    readonly property bool signInExpired: libraryId !== "" && PlayerService.library(libraryId)?.errorCode === "signInExpired"
    // a library without an account signs in through the same rows, so it is only offered for a new one
    readonly property bool offersWithoutAccount: libraryId === "" && OnlineCatalogService.sessionKinds.find(k => k.kind === kind)?.anonymous === true
    readonly property var signedSessions: sessions.filter(s => s.signedIn)
    readonly property string title: {
        switch (step) {
        case "profiles":
            return I18n.tr("Copy login from a browser", "sign-in option that imports a browser profile's session");
        case "paste":
            return I18n.tr("Paste cookies", "add library dialog action that shows a field for pasted cookies");
        }
        return I18n.tr("Log in", "title of the sign-in step for an account library");
    }

    // the field was typed in or an import changed the ticket
    signal edited
    signal signedIn
    signal withoutAccount

    // Every exit comes through here: the pasted text, the ticket and any reply still on its way are dropped.
    function reset() {
        listTicket++;
        importTicket++;
        pollTicket++;
        currentStep = "options";
        ticket = "";
        account = "";
        importing = "";
        listing = false;
        watching = false;
        polling = false;
        sessions = [];
        refused = false;
        clearError();
        clearField();
    }

    function clearField() {
        cookieField.text = "";
    }

    // true when it went back a step; Change on the signed step goes back the same way
    function back() {
        if (step === "options")
            return false;
        reset();
        edited();
        focusFirst();
        return true;
    }

    function focusFirst() {
        switch (step) {
        case "options":
            if (FilesService.sandboxed)
                pasteRow.forceActiveFocus();
            else
                copyRow.forceActiveFocus();
            return;
        case "profiles":
            for (let i = 0; i < profileRows.count; i++) {
                const row = profileRows.itemAt(i) as SettingsRow;
                if (row) {
                    row.forceActiveFocus();
                    return;
                }
            }
            return;
        case "paste":
            cookieField.focusInput();
            return;
        case "signed":
            changeButton.forceActiveFocus();
            return;
        }
    }

    // drops a poll still on its way
    function stopWatching() {
        if (!watching)
            return;
        watching = false;
        pollTicket++;
        polling = false;
    }

    function clearError() {
        errorRow = "";
        errorText = "";
    }

    function fail(row, reply) {
        errorRow = row;
        errorText = failure(reply);
    }

    function browserLabel(id) {
        const names = {
            "firefox": "Firefox",
            "zen": "Zen",
            "librewolf": "LibreWolf",
            "floorp": "Floorp",
            "waterfox": "Waterfox",
            "chromium": "Chromium",
            "chrome": "Chrome",
            "brave": "Brave",
            "edge": "Edge",
            "vivaldi": "Vivaldi"
        };
        return names[id] ?? id.charAt(0).toUpperCase() + id.slice(1);
    }

    // a refused session isn't a wrong password
    function failure(reply) {
        if (reply.code === "signInRefused")
            return notSignedIn();
        return Phrases.reason(reply.code, reply.error, reply.detail);
    }

    // a row's subtitle: its failure, "Signing in" while its import runs, or `idle`
    function rowStatus(row, idle) {
        if (errorRow === row)
            return errorText;
        if (importing === row)
            return I18n.tr("Signing in", "a sign-in option while its import runs");
        return idle;
    }

    function notSignedIn() {
        return I18n.tr("Not signed in to this account", "why a browser sign-in can't be used");
    }

    // then(sessions) with the default browser's profiles first; a failure shows on `row`
    function listSessions(row, then) {
        const ticket = ++listTicket;
        listing = true;
        // a destroyed root reads undefined, so the ticket check drops late replies
        const self = root;
        OnlineCatalogService.browserSessions(kind, reply => {
            if (ticket !== self.listTicket || !self.active)
                return;
            self.listing = false;
            if (reply.error) {
                self.fail(row, reply);
                return;
            }
            self.sessions = reply.slice().sort((a, b) => (b.default ? 1 : 0) - (a.default ? 1 : 0));
            then(self.sessions);
        });
    }

    function copyLogin() {
        if (busy)
            return;
        clearError();
        stopWatching();
        listSessions("copy", found => {
            const signed = found.filter(s => s.signedIn);
            if (signed.length === 1) {
                runImport("copy", signed[0].id, "", reply => fail("copy", reply));
                return;
            }
            currentStep = "profiles";
            focusFirst();
        });
    }

    // again while waiting, it opens the page once more and keeps waiting
    function openSignIn() {
        if (watching) {
            OnlineCatalogService.openSignIn(kind);
            return;
        }
        if (busy)
            return;
        clearError();
        importing = "open";
        askBrowser(true);
    }

    // The first ask signs in from a browser that already holds a session or opens the sign-in page; later asks
    // come from the poll while that page is open.
    function askBrowser(first) {
        const ticket = ++pollTicket;
        polling = true;
        const self = root;
        OnlineCatalogService.browserSignIn(kind, reply => {
            if (ticket !== self.pollTicket || !self.active)
                return;
            self.polling = false;
            if (first)
                self.importing = "";
            if (reply.error) {
                self.stopWatching();
                self.fail("open", reply);
                return;
            }
            if (reply.ticket) {
                self.stopWatching();
                self.finish(reply);
                return;
            }
            if (reply.several) {
                self.stopWatching();
                self.copyLogin();
                return;
            }
            if (first) {
                self.watchBrowser = reply.browser ?? "";
                self.watchUntil = Date.now() + self.watchLimit;
                self.watching = true;
                OnlineCatalogService.openSignIn(self.kind);
                return;
            }
            if (Date.now() < self.watchUntil)
                return;
            self.stopWatching();
            self.errorRow = "open";
            self.errorText = I18n.tr("No signed-in browser profile found.", "sign-in step, no browser profile holds a session");
        });
    }

    function cancelWatching() {
        stopWatching();
        openRow.forceActiveFocus();
    }

    // the clipboard is read here and by the field's paste button only, and its text is never kept
    function pasteCookies() {
        if (busy)
            return;
        clearError();
        stopWatching();
        const text = (Quickshell.clipboardText ?? "").trim();
        if (!cookiePattern.test(text)) {
            showPaste();
            return;
        }
        runImport("paste", "", text, reply => {
            showPaste();
            fail("import", reply);
        });
    }

    function showPaste() {
        currentStep = "paste";
        clearField();
        refused = false;
        focusFirst();
    }

    function importProfile(session) {
        if (busy)
            return;
        clearError();
        if (!session.signedIn) {
            errorRow = session.id;
            errorText = notSignedIn();
            return;
        }
        runImport(session.id, session.id, "", reply => fail(session.id, reply));
    }

    function importPasted() {
        if (!canImport)
            return;
        const text = cookieField.text.trim();
        if (text === "") {
            refused = true;
            cookieField.shake();
            cookieField.focusInput();
            return;
        }
        clearError();
        runImport("import", "", text, reply => fail("import", reply));
    }

    function runImport(row, browserId, cookies, failed) {
        importing = row;
        const ticket = ++importTicket;
        const self = root;
        OnlineCatalogService.importSession(kind, browserId, cookies, reply => {
            if (ticket !== self.importTicket || self.importing === "")
                return;
            self.importing = "";
            if (reply.error) {
                failed(reply);
                return;
            }
            self.finish(reply);
        });
    }

    function finish(reply) {
        ticket = reply.ticket;
        account = reply.account;
        currentStep = "signed";
        clearField();
        edited();
        signedIn();
    }

    width: parent?.width ?? 0
    onActiveChanged: {
        if (!active)
            reset();
    }

    Timer {
        interval: root.pollInterval
        repeat: true
        running: root.active && root.visible && root.watching && !root.polling
        onTriggered: root.askBrowser(false)
    }

    component Badge: Rectangle {
        id: badge
        property string iconName: ""
        property string letter: ""
        property bool spinning: false

        anchors.verticalCenter: parent?.verticalCenter
        width: Theme.iconButtonSize
        height: Theme.iconButtonSize
        radius: Theme.fullRadius(width, height)
        color: Theme.primaryContainer

        DIcon {
            anchors.centerIn: parent
            visible: !badge.spinning && badge.iconName !== ""
            name: badge.iconName
            size: Theme.iconSizeMedium
            color: Theme.onPrimaryContainer
        }

        StyledText {
            anchors.centerIn: parent
            visible: !badge.spinning && badge.letter !== ""
            text: badge.letter
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.onPrimaryContainer
        }

        DLoadingIndicator {
            anchors.centerIn: parent
            visible: badge.spinning
            size: badge.width
            color: Theme.onPrimaryContainer
        }
    }

    component OptionRow: SettingsRow {
        id: option
        property string badgeIcon: ""
        property bool spinning: false

        clickable: true
        searchable: false

        leading: Badge {
            iconName: option.badgeIcon
            spinning: option.spinning
        }
    }

    StyledText {
        width: parent.width
        visible: root.signInExpired && root.step === "options"
        text: Phrases.reason("signInExpired")
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.error
        wrapMode: Text.WordWrap
    }

    SettingsGroup {
        visible: root.step === "options"

        // the Flatpak sandbox can't read browser profiles
        OptionRow {
            id: copyRow
            visible: !FilesService.sandboxed
            subtitle: root.rowStatus("copy", "")
            subtitleColor: root.errorRow === "copy" ? Theme.error : Theme.surfaceVariantText
            badgeIcon: "content_copy"
            spinning: root.importing === "copy" || root.listing
            title: I18n.tr("Copy login from a browser", "sign-in option that imports a browser profile's session")
            onClicked: root.copyLogin()
        }

        OptionRow {
            id: openRow
            subtitle: root.rowStatus("open", root.watching ? root.waitingText : "")
            subtitleColor: root.errorRow === "open" ? Theme.error : Theme.surfaceVariantText
            badgeIcon: "open_in_new"
            spinning: root.importing === "open" || root.watching
            visible: root.signInUrl !== "" && !FilesService.sandboxed
            title: I18n.tr("Open sign-in in the browser", "sign-in option that opens the service's sign-in page")
            onClicked: root.openSignIn()

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.watching
                text: I18n.tr("Cancel", "dialog dismiss button")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: root.cancelWatching()
            }
        }

        OptionRow {
            id: pasteRow
            subtitle: root.rowStatus("paste", "")
            badgeIcon: "content_paste"
            spinning: root.importing === "paste"
            title: I18n.tr("Paste cookies", "add library dialog action that shows a field for pasted cookies")
            onClicked: root.pasteCookies()
        }
    }

    SettingsGroup {
        visible: root.step === "options" && root.offersWithoutAccount

        OptionRow {
            objectName: "withoutAccount"
            badgeIcon: "person_off"
            enabled: !root.busy
            title: I18n.tr("Without account", "sign-in option that adds the library without signing in")
            onClicked: {
                root.stopWatching();
                root.withoutAccount();
            }
        }
    }

    SettingsGroup {
        visible: root.step === "profiles"

        SettingsRow {
            visible: root.signedSessions.length === 0
            title: I18n.tr("No signed-in browser profile found.", "sign-in step, no browser profile holds a session")
            searchable: false
        }

        Repeater {
            id: profileRows
            model: root.signedSessions.length > 0 ? root.sessions : []

            SettingsRow {
                id: profile
                required property var modelData

                title: root.browserLabel(modelData.browser)
                subtitle: root.rowStatus(modelData.id, modelData.profile)
                subtitleColor: root.errorRow === modelData.id ? Theme.error : Theme.surfaceVariantText
                clickable: true
                searchable: false
                onClicked: root.importProfile(modelData)

                leading: Badge {
                    letter: profile.title.charAt(0)
                    spinning: root.importing === profile.modelData.id
                }
            }
        }
    }

    DOutlinedTextArea {
        id: cookieField
        width: parent.width
        visible: root.step === "paste"
        label: I18n.tr("Cookies", "add library dialog field for pasted cookies")
        supportingText: root.errorRow === "import" ? root.errorText : I18n.tr("Cookie header from a signed-in browser request.", "supporting text of the pasted cookies field")
        error: root.refused || root.errorRow === "import"
        // read-only rather than disabled: a disabled field would hand the focus away during the import
        readOnly: root.busy
        inputMethodHints: Qt.ImhSensitiveData | Qt.ImhNoPredictiveText | Qt.ImhNoAutoUppercase
        showPasteButton: true
        pasteTooltip: I18n.tr("Paste", "button that fills a field from the clipboard")
        onAccepted: root.importPasted()
        onPasteClicked: {
            text = (Quickshell.clipboardText ?? "").trim();
            cursorPosition = text.length;
            focusInput();
        }
        onTextChanged: {
            if (text === "")
                return;
            root.refused = false;
            if (root.errorRow === "import")
                root.clearError();
            root.edited();
        }
    }

    SettingsGroup {
        visible: root.step === "signed"

        SettingsRow {
            title: PlayerService.kindLabel(root.kind)
            subtitle: I18n.tr("Signed in as %1", "scrobbling account state, %1 is the user name").arg(root.account)
            searchable: false

            leading: Badge {
                iconName: "cloud"
            }

            DButton {
                id: changeButton
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Change", "sign-in step, goes back to the sign-in options")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: root.back()
            }
        }
    }
}
