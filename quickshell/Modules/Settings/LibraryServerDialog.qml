import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets

// Changes a server library's address or signs in to it again; a session library imports a new session.
WindowDialog {
    id: root

    property string libraryId: ""
    // the reason Save is disabled shows only after the first edit or a submit attempt
    property bool touched: false
    readonly property string quickState: signIn.quickState
    readonly property bool session: OnlineCatalogService.sessionKinds.some(k => k.kind === (PlayerService.library(libraryId)?.kind ?? ""))

    // signing in as somebody else is the one edit that takes something away
    readonly property bool otherAccount: {
        const before = (PlayerService.library(libraryId)?.user ?? "").toLowerCase();
        return !session && !signIn.quickMode && before !== "" && signIn.user !== "" && signIn.user.toLowerCase() !== before;
    }

    function open(id) {
        const library = PlayerService.library(id);
        libraryId = id;
        signIn.reset(library?.url ?? "", library?.user ?? "");
        sessionIn.reset();
        touched = false;
        opened = true;
        if (session)
            sessionIn.focusFirst();
        else
            signIn.focusFirst();
    }

    function save() {
        touched = true;
        if (!session) {
            signIn.submit();
            return;
        }
        if (sessionIn.step === "paste")
            sessionIn.importPasted();
        else
            saveSession();
    }

    function saveSession() {
        if (sessionIn.ticket === "")
            return;
        PlayerService.updateLibrary(libraryId, {
            "session": sessionIn.ticket
        });
        sessionIn.taken();
        sessionIn.reset();
        opened = false;
    }

    maximumHeight: parent ? parent.height - Theme.spacingXL * 2 : Infinity
    title: session ? sessionIn.title : I18n.tr("Server", "details field: the server address")
    acceptEnabled: session ? sessionIn.canImport || sessionIn.ready && !sessionIn.busy : signIn.valid && signIn.testState !== "testing"
    onAccepted: save()
    onRejected: opened = false
    onOpenedChanged: {
        if (opened)
            return;
        signIn.clear();
        sessionIn.reset();
    }
    onQuickStateChanged: {
        if (opened && !session && signIn.quickMode && quickState === "done")
            opened = false;
    }

    ServerSignIn {
        id: signIn
        visible: !root.session
        spacing: root.contentSpacing
        libraryId: root.libraryId
        kind: PlayerService.library(root.libraryId)?.kind ?? ""
        onEdited: root.touched = true
        onReady: {
            PlayerService.updateLibrary(root.libraryId, patch());
            clear();
            root.opened = false;
        }
    }

    SessionSignIn {
        id: sessionIn
        visible: root.session
        spacing: root.contentSpacing
        libraryId: root.libraryId
        kind: root.session ? PlayerService.library(root.libraryId)?.kind ?? "" : ""
        active: root.opened && root.session
        onEdited: root.touched = true
        onSignedIn: saveButton.forceActiveFocus()
    }

    StyledText {
        objectName: "otherAccountNote"
        width: parent.width
        visible: root.otherAccount
        text: signIn.moving ? I18n.tr("Switching accounts will replace all ratings and synced favorites, and delete cached tracks.", "note in the dialog that changes a server's sign-in") : I18n.tr("Switching accounts will replace all ratings and synced favorites.", "note in the dialog that changes a server's sign-in")
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }

    StyledText {
        width: parent.width
        visible: root.touched && !root.session && signIn.blocker !== "" && !signIn.quickMode
        text: signIn.blocker
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }

    actions: [
        DButton {
            text: I18n.tr("Back", "dialog button that returns to the previous step")
            visible: root.session && (sessionIn.step === "window" || sessionIn.step === "profiles" || sessionIn.step === "paste")
            enabled: !sessionIn.busy
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: sessionIn.back()
        },
        DButton {
            text: I18n.tr("Cancel", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.rejected()
        },
        DButton {
            text: I18n.tr("Import", "button that imports a file or text")
            visible: root.session && sessionIn.step === "paste"
            busy: sessionIn.importing === "import"
            enabled: sessionIn.canImport
            onClicked: sessionIn.importPasted()
        },
        DButton {
            id: saveButton
            objectName: "librarySignInSave"
            text: I18n.tr("Save", "dialog confirm button")
            visible: root.session ? sessionIn.step === "signed" : !signIn.quickMode
            enabled: root.acceptEnabled
            busy: !root.session && signIn.savePending
            onClicked: root.save()
        }
    ]
}
