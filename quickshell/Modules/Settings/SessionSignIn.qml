pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Modules
import "../../Common/SignIn.js" as SignIn
import qs.DCommon.Widgets
import qs.Widgets

// A session library's Log in step: sign in through a browser window with a profile of the app's own, share the session
// of a browser profile, or paste cookies, with a guide to finding them. In a Flatpak the user starts that window from a
// command shown here, and sharing needs a one-time grant of the browser's folder. Each way answers with a ticket that
// the host's Add or Save sends to the daemon; a host that used it calls taken(). The host draws the footer: Back and
// Cancel, Import on the paste step, Add or Save once signed in. A new library of a kind that works without an account
// also offers that, as a row of its own that the host answers.
Column {
    id: root

    // the library signing in again, "" for a new one
    property string libraryId: ""
    property string kind: ""
    // the dialog is open on this step; nothing is requested or polled otherwise
    property bool active: false

    // "options", "window" (Flatpak), "profiles", "paste" or "signed"
    readonly property string step: currentStep
    property string currentStep: "options"

    // from the last sign-in, "" until one succeeded
    property string ticket: ""
    property string account: ""
    // the row whose import runs ("copy", "paste", "import" or a profile id), "" while none does
    property string importing: ""
    property bool listing: false
    // the row a failure belongs to, with its text; on the paste step the field shows it
    property string errorRow: ""
    property string errorText: ""
    // the sign-in window: null without one, else what SignIn.next made of the daemon's last answer
    property var attempt: null
    // its daemon session, "" until the daemon answered
    property string session: ""
    property string windowBrowser: ""
    // in a Flatpak, what to run per browser; the choice is kept across attempts
    property var commands: []
    property string commandChoice: ""
    // the browser the window would open in: null until answered, "" when none is supported
    property var installed: null
    property bool polling: false
    property var sessions: []
    property bool refused: false
    property int listTicket: 0
    property int importTicket: 0
    property int attemptTicket: 0

    readonly property int pollInterval: 1000
    // a Cookie header that holds the session cookie; anything else on the clipboard is never sent
    readonly property var cookiePattern: /(^|;\s*)(SAPISID|__Secure-3PAPISID)=/
    readonly property bool busy: importing !== "" || listing
    readonly property bool waiting: attempt?.phase === "waiting"
    readonly property bool noBrowser: !FilesService.sandboxed && installed === ""
    readonly property string signInTitle: I18n.tr("Sign in to %1", "highlighted sign-in option and its step, %1 is the service").arg(PlayerService.kindLabel(kind))
    // why the sign-in window gave no session, "" while it can
    readonly property string windowError: {
        switch (attempt?.phase) {
        case "closed":
            return I18n.tr("Sign-in window closed", "why the sign-in window gave no session");
        case "timedOut":
            return I18n.tr("Sign-in timed out", "why the sign-in window gave no session");
        case "failed":
            return Phrases.reason(attempt.code, attempt.error);
        }
        return "";
    }
    readonly property string extensionsNote: I18n.tr("Browser extensions aren't available in the sign-in window.", "shown with the sign-in window or its command")
    readonly property var chosenCommand: SignIn.command(commands, commandChoice)
    readonly property bool canImport: step === "paste" && !busy
    // signed in, and the account is chosen when the session holds several
    readonly property bool ready: step === "signed" && accountChoices.loaded && !accountChoices.failed && !accountChoices.needsChoice && !accountChoices.switching
    readonly property string signInUrl: OnlineCatalogService.sessionKinds.find(k => k.kind === kind)?.signInUrl ?? ""
    readonly property string signInHost: signInUrl.replace(/^[a-z]+:\/\//, "").split(/[/?#]/)[0]
    readonly property bool browsersReadable: !FilesService.sandboxed || OnlineCatalogService.sessionKinds.find(k => k.kind === kind)?.browsers === true
    // the cookie guide; open from the start where pasting is the usual way in
    property bool guideOpen: FilesService.sandboxed
    // rows of the guide fade in only after a click on it, never when the paste step appears
    property bool guideToggled: false
    // opacity of the guide's steps while they leave
    property real guideFade: 1
    readonly property bool signInExpired: libraryId !== "" && PlayerService.library(libraryId)?.errorCode === "signInExpired"
    // a library without an account signs in through the same rows, so it is only offered for a new one
    readonly property bool offersWithoutAccount: libraryId === "" && OnlineCatalogService.sessionKinds.find(k => k.kind === kind)?.anonymous === true
    readonly property var signedSessions: sessions.filter(s => s.signedIn)
    readonly property string title: {
        switch (step) {
        case "window":
            return signInTitle;
        case "profiles":
            return I18n.tr("Share a browser's login", "sign-in option that copies the session of a browser profile");
        case "paste":
            return I18n.tr("Paste cookies", "add library dialog action that shows a field for pasted cookies");
        }
        return I18n.tr("Sign in", "title of the sign-in step for an account library");
    }

    // the field was typed in or an import changed the ticket
    signal edited
    signal signedIn
    signal withoutAccount

    // Every exit comes through here: the pasted text, the ticket, the sign-in window and any reply still on its way
    // are dropped.
    function reset() {
        dropWindow();
        commandChoice = "";
        listTicket++;
        importTicket++;
        currentStep = "options";
        ticket = "";
        account = "";
        importing = "";
        listing = false;
        sessions = [];
        refused = false;
        guideToggled = false;
        guideExit.stop();
        clearError();
        clearField();
    }

    // closes the sign-in window and forgets its ticket
    function dropWindow() {
        if (session !== "")
            OnlineCatalogService.windowSignInCancel(session);
        taken();
    }

    // a library has the ticket: the window stays open for the user to close
    function taken() {
        attemptTicket++;
        session = "";
        attempt = null;
        windowBrowser = "";
        commands = [];
        polling = false;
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
            if (noBrowser)
                shareRow.forceActiveFocus();
            else
                mainRow.forceActiveFocus();
            return;
        case "window":
            browserRow.forceActiveFocus();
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

    function clearError() {
        errorRow = "";
        errorText = "";
    }

    function fail(row, reply) {
        errorRow = row;
        errorText = failure(reply);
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

    function startWindow() {
        // an open window is left alone; a running import would answer over the window's sign-in
        if (busy || waiting && !FilesService.sandboxed)
            return;
        clearError();
        dropWindow();
        attempt = SignIn.waiting();
        if (FilesService.sandboxed)
            currentStep = "window";
        // the pressed Try again is gone now
        focusFirst();
        const ticket = attemptTicket;
        const self = root;
        const service = OnlineCatalogService;
        service.windowSignIn(kind, libraryId, reply => {
            // the step was left meanwhile; ids throw once this is destroyed
            if (ticket !== self.attemptTicket) {
                if (!reply.error)
                    service.windowSignInCancel(reply.session);
                return;
            }
            if (reply.error) {
                self.attempt = Object.assign(SignIn.waiting(), {
                    "phase": "failed",
                    "code": reply.code,
                    "error": reply.error
                });
                return;
            }
            self.session = reply.session;
            self.windowBrowser = reply.browser;
            self.commands = reply.commands ?? [];
        });
    }

    function cancelWindow() {
        dropWindow();
        mainRow.forceActiveFocus();
    }

    function askWindow() {
        const ticket = attemptTicket;
        polling = true;
        const self = root;
        OnlineCatalogService.windowSignInState(session, reply => {
            if (ticket !== self.attemptTicket)
                return;
            self.polling = false;
            const before = self.attempt.phase;
            self.attempt = SignIn.next(self.attempt, reply);
            if (before !== "signedIn" && self.attempt.phase === "signedIn")
                self.finish(self.attempt);
        });
    }

    function copyLogin() {
        if (busy)
            return;
        clearError();
        dropWindow();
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

    // the clipboard is read here and by the field's paste button only, and its text is never kept
    function pasteCookies() {
        if (busy)
            return;
        clearError();
        dropWindow();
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
        OnlineCatalogService.importSession(kind, browserId, cookies, libraryId, reply => {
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
        if (active) {
            const self = root;
            OnlineCatalogService.windowSignInBrowser(reply => {
                if (!reply.error)
                    self.installed = reply.browser;
            });
            return;
        }
        reset();
        guideOpen = FilesService.sandboxed;
        const access = browserAccess.item as BrowserAccessDialog;
        if (access)
            access.opened = false;
    }
    Component.onDestruction: dropWindow()

    Timer {
        interval: root.pollInterval
        repeat: true
        running: root.active && root.visible && root.session !== "" && !root.polling && root.attempt !== null && SignIn.polls(root.attempt)
        onTriggered: root.askWindow()
    }

    // the answer can come after the main row took the focus, which a disabled row can't use
    onNoBrowserChanged: {
        if (noBrowser && mainRow.activeFocus)
            shareRow.forceActiveFocus();
    }

    component OptionRow: SettingsRow {
        id: option
        property string badgeIcon: ""
        property bool spinning: false
        property color badgeColor: Theme.primaryContainer
        property color badgeContentColor: Theme.onPrimaryContainer

        clickable: true
        searchable: false

        leading: SignInBadge {
            iconName: option.badgeIcon
            spinning: option.spinning
            color: option.badgeColor
            contentColor: option.badgeContentColor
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

        OptionRow {
            id: mainRow
            objectName: "ownSignIn"
            clickable: !root.noBrowser
            paddingV: Theme.spacingL
            titleSize: Theme.fontSizeLarge
            rowColor: root.noBrowser ? SettingsMetrics.rowColor : Theme.primaryContainer
            titleColor: root.noBrowser ? Theme.onSurface_38 : Theme.onPrimaryContainer
            subtitle: {
                if (root.noBrowser)
                    return Phrases.reason("noBrowser");
                if (root.waiting) {
                    const browser = root.windowBrowser || root.installed;
                    return browser ? I18n.tr("Waiting for sign-in in %1", "sign-in option while the sign-in window is open, %1 is a browser").arg(Phrases.browserName(browser)) : I18n.tr("Waiting for sign-in", "a sign-in while its window or command is awaited");
                }
                return root.windowError || I18n.tr("Stays signed in even after logging out in the browser.", "highlighted sign-in option, what sets it apart from sharing a browser's login");
            }
            subtitleColor: root.windowError !== "" ? Theme.error : root.noBrowser ? Theme.surfaceVariantText : Theme.onPrimaryContainer
            badgeIcon: "login"
            badgeColor: root.noBrowser ? Theme.surfaceContainerHighest : Theme.primary
            badgeContentColor: root.noBrowser ? Theme.onSurface_38 : Theme.onPrimary
            spinning: root.waiting
            title: root.signInTitle
            onClicked: root.startWindow()

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.waiting
                text: I18n.tr("Cancel", "dialog dismiss button")
                variant: "text"
                textColor: Theme.onPrimaryContainer
                onClicked: root.cancelWindow()
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.windowError !== ""
                text: I18n.tr("Try again", "library action that checks an unavailable library again")
                variant: "text"
                textColor: Theme.onPrimaryContainer
                onClicked: root.startWindow()
            }

            body: StyledText {
                width: parent.width
                visible: root.waiting && root.attempt?.open === true
                text: root.extensionsNote
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.onPrimaryContainer
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }
        }
    }

    SettingsGroup {
        visible: root.step === "options"

        OptionRow {
            id: shareRow
            subtitle: root.rowStatus("copy", I18n.tr("Logging out in the browser also signs out Dux Music.", "sign-in option that shares a browser's login, what follows from it"))
            subtitleColor: root.errorRow === "copy" ? Theme.error : Theme.surfaceVariantText
            badgeIcon: "link"
            spinning: root.importing === "copy" || root.listing
            title: I18n.tr("Share a browser's login", "sign-in option that copies the session of a browser profile")
            onClicked: {
                if (root.browsersReadable) {
                    root.copyLogin();
                    return;
                }
                root.dropWindow();
                (browserAccess.get() as BrowserAccessDialog).show();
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
                root.dropWindow();
                root.withoutAccount();
            }
        }
    }

    SettingsGroup {
        visible: root.step === "window"

        SettingsRow {
            id: browserRow
            title: I18n.tr("Choose the browser", "browser sign-in guide step")
            searchable: false

            leading: SignInBadge {
                letter: (1).toLocaleString(I18n.locale, "f", 0)
            }

            DDropdown {
                id: commandDropdown
                objectName: "signInBrowser"
                anchors.verticalCenter: parent.verticalCenter
                dropdownWidth: SettingsMetrics.dropdownWidth
                options: root.commands.map(c => Phrases.browserInstall(c.browser, c.source))
                optionValues: root.commands.map(c => c.browser + "\n" + c.source)
                onValueChanged: value => root.commandChoice = value
            }

            Binding {
                target: commandDropdown
                property: "currentValue"
                value: root.chosenCommand === null ? "" : root.chosenCommand.browser + "\n" + root.chosenCommand.source
            }
        }

        SettingsRow {
            title: I18n.tr("Run this in a terminal", "browser sign-in guide step")
            searchable: false

            leading: SignInBadge {
                letter: (2).toLocaleString(I18n.locale, "f", 0)
            }

            body: CommandBox {
                command: root.chosenCommand?.command ?? ""
                words: SignIn.words(command)
                // an ended sign-in's command no longer works
                copyable: command !== "" && root.windowError === ""
            }
        }

        SettingsRow {
            title: root.windowError || I18n.tr("Waiting for sign-in", "a sign-in while its window or command is awaited")
            titleColor: root.windowError !== "" ? Theme.error : Theme.surfaceText
            subtitle: root.windowError === "" ? root.extensionsNote : ""
            searchable: false

            leading: SignInBadge {
                letter: root.windowError !== "" ? (3).toLocaleString(I18n.locale, "f", 0) : ""
                spinning: root.waiting
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.windowError !== ""
                variant: "tonal"
                text: I18n.tr("Try again", "library action that checks an unavailable library again")
                onClicked: root.startWindow()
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

                title: Phrases.browserName(modelData.browser)
                subtitle: root.rowStatus(modelData.id, modelData.profile)
                subtitleColor: root.errorRow === modelData.id ? Theme.error : Theme.surfaceVariantText
                clickable: true
                searchable: false
                onClicked: root.importProfile(modelData)

                leading: SignInBadge {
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

    AccountChoices {
        id: accountChoices
        kind: root.kind
        ticket: root.step === "signed" ? root.ticket : ""
        active: root.active && root.step === "signed"
    }

    SettingsGroup {
        id: guide
        visible: root.step === "paste" && root.signInHost !== ""
        topPadding: Theme.spacingL

        add: DListMotion.Add {
            active: root.guideToggled
        }

        SettingsRow {
            title: I18n.tr("How to get the cookies", "sign-in step, expands the steps that copy cookies from a browser")
            clickable: true
            searchable: false
            Accessible.checkable: true
            Accessible.checked: root.guideOpen
            onClicked: {
                root.guideToggled = true;
                root.guideOpen = !root.guideOpen;
                if (root.guideOpen)
                    guideExit.stop();
                else if (Theme.animationsEnabled)
                    guideExit.restart();
            }

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: "expand_more"
                size: Theme.iconSize
                color: Theme.surfaceVariantText
                rotation: root.guideOpen ? 180 : 0

                Behavior on rotation {
                    enabled: Theme.animationsEnabled && root.guideToggled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.expressiveFastSpatial
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Theme.expressiveCurves.expressiveFastSpatial
                    }
                }
            }
        }

        // the steps stay until they have faded out
        NumberAnimation {
            id: guideExit
            target: root
            property: "guideFade"
            from: 1
            to: 0
            duration: Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.emphasizedAccel
        }

        Repeater {
            model: [I18n.tr("Sign in at %1 in a browser.", "cookie guide step, %1 is the service's address").arg(root.signInHost), I18n.tr("Press F12 and open the Network tab.", "cookie guide step, names the browser's developer tools tab"), I18n.tr("Reload, then select a request to %1.", "cookie guide step, %1 is the service's address").arg(root.signInHost), I18n.tr("Copy the Cookie request header and paste it here.", "cookie guide step, Cookie is the header's name")]

            SettingsRow {
                id: guideStep
                required property string modelData
                required property int index

                visible: root.guideOpen || guideExit.running
                opacity: root.guideOpen ? 1 : root.guideFade
                title: modelData
                searchable: false

                leading: SignInBadge {
                    letter: (guideStep.index + 1).toLocaleString(I18n.locale, "f", 0)
                }

                DButton {
                    anchors.verticalCenter: parent.verticalCenter
                    visible: guideStep.index === 0
                    variant: "tonal"
                    text: I18n.tr("Open %1", "cookie guide button that opens the service's website, %1 is its address").arg(root.signInHost)
                    onClicked: OnlineCatalogService.openSignIn(root.kind)
                }
            }
        }
    }

    SettingsGroup {
        visible: root.step === "signed"

        SettingsRow {
            title: PlayerService.kindLabel(root.kind)
            subtitle: accountChoices.needsChoice ? I18n.tr("%1 accounts found", "sign-in step, how many accounts the session holds").arg(accountChoices.list.length) : I18n.tr("Signed in as %1", "scrobbling account state, %1 is the user name").arg(accountChoices.current ? accountChoices.label(accountChoices.current) : root.account)
            searchable: false

            leading: SignInBadge {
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

        Repeater {
            model: accountChoices.list

            AccountRow {
                required property var modelData

                choice: modelData
                selected: accountChoices.current?.id === modelData.id
                enabled: !accountChoices.switching
                onClicked: accountChoices.choose(modelData, reply => {
                    if (reply.error)
                        DaemonBridge.notice(I18n.tr("Couldn't change the account", "toast when switching the signed-in account of a library fails"));
                    else
                        root.account = modelData.name;
                })
            }
        }

        AccountsFailed {
            choices: accountChoices
        }
    }

    SettingsGroup {
        visible: root.step === "signed" && root.attempt?.open === true

        SettingsRow {
            title: I18n.tr("Close the sign-in window", "sign-in step after signing in through the sign-in window")
            subtitle: I18n.tr("Without logging out there.", "sign-in step, how to close the sign-in window")
            searchable: false

            leading: SignInBadge {
                iconName: "info"
            }
        }
    }

    StyledText {
        width: parent.width
        visible: root.step === "signed" && accountChoices.needsChoice && !accountChoices.switching
        text: I18n.tr("Choose an account to continue.", "sign-in step, why Add is disabled while the session holds several accounts")
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }

    OnDemand {
        id: browserAccess

        BrowserAccessDialog {
            host: root
        }
    }
}
