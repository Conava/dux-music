pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import Quickshell

// Adds a library in steps that replace the content: a kind card, then folders (all of them make one library), one account on an (Open)Subsonic or
// Jellyfin server, or a browser session followed by the pages the new library brings.
WindowDialog {
    id: root

    // "kinds", "folder", "server", "login" or "offer"
    property string step: "kinds"
    property string kind: ""
    property var folders: []
    property bool subfolders: true
    // the reason Add is disabled shows only after the first edit or a submit attempt
    property bool touched: false
    // the daemon's answer to Add is pending; a closed dialog or another step drops it
    property bool adding: false
    property int addTicket: 0
    // the music folder may still fill the empty path field: until something is typed, picked or added
    property bool seedable: false
    property string musicCandidate: ""
    readonly property bool listed: CatalogService.librariesLoaded
    onListedChanged: trySeed()
    // in the sandbox a library folder can be a document portal path, compared by its host path once known
    readonly property bool foldersKnown: CatalogService.libraries.every(lib => (lib.folders ?? []).every(folder => FilesService.labelKnown(folder)))
    onFoldersKnownChanged: trySeed()
    // why the daemon refused the library, shown until the next edit
    property string refusal: ""
    // false inside the first-run setup: a session sign-in applies the offer's defaults and closes
    property bool offerPages: true
    // the library the Add pages step is about
    property string addedLibrary: ""
    // the add was answered, the step waits for the library to show in the list, which refreshes on its own
    property bool offerPending: false
    readonly property bool addedListed: addedLibrary !== "" && CatalogService.library(addedLibrary) !== null
    onAddedListedChanged: Qt.callLater(tryOffer)

    // the kind cards sit in one row at this width; narrower windows clamp it
    readonly property real wideWidth: 600
    readonly property var serverKinds: cards.serverKinds
    readonly property var sessionKind: OnlineCatalogService.sessionKinds.find(k => k.kind === kind) ?? null
    readonly property string quickState: signIn.quickState
    readonly property bool canSubmit: {
        if (adding)
            return false;
        switch (step) {
        case "folder":
            return folders.length > 0 || !FilesService.sandboxed && folderField.text.trim() !== "";
        case "server":
            return signIn.valid && signIn.testState !== "testing" && !signIn.checking;
        case "login":
            return sessionIn.ready || sessionIn.canImport;
        case "offer":
            return offer.ready;
        }
        return false;
    }
    readonly property string blocker: {
        if (step === "folder" && !canSubmit && !adding)
            return I18n.tr("Add at least one folder.", "add local library dialog, why add is disabled");
        if (step === "server")
            return signIn.blocker;
        return "";
    }

    // kind: "" for the cards, else a library kind to start at
    function add(kind) {
        refusal = "";
        opened = true;
        const choice = cards.choices.find(c => c.kind === kind || c.step === "server" && serverKinds.indexOf(kind) >= 0);
        if (choice && !choice.taken)
            choose(choice, kind);
        else
            showKinds();
    }

    function showKinds() {
        dropAdd();
        step = "kinds";
        kind = "";
        signIn.clear();
        cards.focusFirst();
    }

    function choose(choice, wanted) {
        dropAdd();
        touched = false;
        kind = choice.step === "server" && serverKinds.indexOf(wanted) >= 0 ? wanted : choice.kind;
        step = choice.step;
        nameField.text = "";
        switch (step) {
        case "folder":
            folders = [];
            subfolders = true;
            folderField.text = "";
            if (FilesService.sandboxed)
                addFolderButton.forceActiveFocus();
            else
                folderField.forceActiveFocus();
            seedMusicFolder();
            return;
        case "server":
            signIn.reset("", "");
            signIn.focusFirst();
            return;
        case "login":
            sessionIn.reset();
            sessionIn.focusFirst();
            return;
        }
    }

    // Fills the field with the music folder unless it is missing or overlaps a library; waits for the library list
    // and drops the reply once the user touched the field or the step changed.
    function seedMusicFolder() {
        seedable = true;
        musicCandidate = "";
        const ticket = addTicket;
        FilesService.musicFolder(path => {
            if (ticket !== addTicket)
                return;
            musicCandidate = path;
            trySeed();
        });
    }

    function trySeed() {
        if (!seedable || musicCandidate === "" || !listed || !foldersKnown || inLibrary(musicCandidate))
            return;
        seedable = false;
        // the sandbox has no path field; the music folder is shared with it, so it goes straight to the list
        if (FilesService.sandboxed && folders.length === 0)
            folders = [musicCandidate];
        else if (!FilesService.sandboxed)
            folderField.text = musicCandidate;
    }

    // inside a library's folder, or holding one
    function inLibrary(typed) {
        const path = FilesService.label(typed);
        return CatalogService.libraries.some(lib => (lib.folders ?? []).some(known => {
                const folder = FilesService.label(known);
                return path === folder || path.startsWith(folder + "/") || folder.startsWith(path + "/");
            }));
    }

    function back() {
        if (step === "login" && sessionIn.back())
            return;
        showKinds();
    }

    // a reply still on its way no longer belongs to what shows
    function dropAdd() {
        addTicket++;
        seedable = false;
        adding = false;
        offerPending = false;
        addedLibrary = "";
        offerTimer.stop();
        refusal = "";
    }

    function addFolder(typed) {
        const path = Paths.expandTilde(typed.trim()).replace(/(.)\/+$/, "$1");
        folderField.text = "";
        if (path === "" || folders.indexOf(path) >= 0)
            return;
        folders = folders.concat([path]);
        refusal = "";
        touched = true;
    }

    function folderKey(event) {
        if (folderField.text.trim() === "") {
            event.accepted = false;
            return;
        }
        event.accepted = true;
        addFolder(folderField.text);
    }

    function save() {
        touched = true;
        if (!canSubmit)
            return;
        switch (step) {
        case "folder":
            if (!FilesService.sandboxed && folderField.text.trim() !== "")
                addFolder(folderField.text);
            commit();
            return;
        case "server":
            signIn.submit();
            return;
        case "login":
            if (sessionIn.step === "paste")
                sessionIn.importPasted();
            else
                commit();
            return;
        case "offer":
            offer.apply();
            opened = false;
            return;
        }
    }

    function commit() {
        if (adding)
            return;
        adding = true;
        refusal = "";
        const ticket = ++addTicket;
        // ids throw once this is destroyed; a captured object reads undefined, so the check below drops the reply
        const self = root;
        const done = reply => {
            if (ticket !== self.addTicket || !self.adding)
                return;
            if (reply.error) {
                self.adding = false;
                self.refusal = Phrases.reason(reply.code, reply.error, reply.detail);
                return;
            }
            if (self.step === "login") {
                // before the step changes, which would cancel the sign-in window
                sessionIn.taken();
                self.offerPending = true;
                self.addedLibrary = reply.id ?? "";
                offerTimer.restart();
                self.tryOffer();
            } else {
                self.adding = false;
                self.opened = false;
            }
        };
        switch (step) {
        case "folder":
            CatalogService.addLocalLibrary(nameField.text.trim(), folders, subfolders, done);
            return;
        case "server":
            CatalogService.addServerLibrary(kind, nameField.text.trim(), signIn.url, signIn.user, signIn.password, done, signIn.fingerprint, signIn.connection());
            return;
        case "login":
            CatalogService.addSessionLibrary(kind, "", sessionIn.ticket, done);
            return;
        }
    }

    // the step opens once the library is listed with its capabilities; a library with nothing to offer skips it
    function tryOffer() {
        if (!offerPending || !addedListed)
            return;
        offerPending = false;
        offerTimer.stop();
        adding = false;
        if (!offerPages) {
            // the setup's Interface step asks about "YouTube Music home"
            offer.reset(true);
            UiConfig.applyServicePages(offer.choices);
            opened = false;
        } else if (offer.anyOffered)
            showOffer();
        else
            opened = false;
    }

    function showOffer() {
        offer.reset();
        step = "offer";
        offer.focusFirst();
    }

    maximumWidth: wideWidth
    maximumHeight: parent ? parent.height - Theme.spacingXL * 2 : Infinity
    title: {
        switch (step) {
        case "folder":
            return I18n.tr("Add music folder", "add library dialog title for a folder library");
        case "server":
            return I18n.tr("Add server", "add library dialog title for a server library");
        case "login":
            return sessionIn.title;
        case "offer":
            return I18n.tr("Recommended changes", "add library dialog title of the step that suggests Home shelves and pages for the new library");
        }
        return I18n.tr("Add source", "libraries settings primary action");
    }
    acceptEnabled: canSubmit
    onAccepted: save()
    onRejected: opened = false
    onOpenedChanged: {
        if (opened)
            return;
        dropAdd();
        signIn.clear();
        sessionIn.reset();
    }
    onQuickStateChanged: {
        if (opened && step === "server" && signIn.quickMode && quickState === "done")
            opened = false;
    }

    LibraryKindCards {
        id: cards
        visible: root.step === "kinds"
        onChosen: choice => root.choose(choice, choice.kind)
    }

    // the sandbox sees only folders picked in the portal's dialog, so it has no path field
    Item {
        width: parent.width
        height: folderField.height
        visible: root.step === "folder" && !FilesService.sandboxed

        DButton {
            id: browseFolder
            objectName: "browseFolder"
            anchors.right: parent.right
            // the field's height includes the floating label above its outline, so center on the outline
            anchors.top: parent.top
            anchors.topMargin: folderField.containerTop + (folderField.containerHeight - height) / 2
            text: I18n.tr("Browse", "library dialog button that opens the folder picker")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: folderPicker.open()
        }

        DTextField {
            id: folderField
            objectName: "folderField"
            anchors.left: parent.left
            anchors.right: browseFolder.left
            anchors.rightMargin: Theme.spacingM
            outlined: true
            labelText: I18n.tr("Folder", "library dialog folder field")
            placeholderText: I18n.tr("~/Music", "example folder path in the library dialog")
            leftIconName: "create_new_folder"
            onTextChanged: {
                root.refusal = "";
                root.seedable = false;
            }
            // Enter on a typed path adds it to the list; on an empty field it goes to the dialog's Add
            Keys.onReturnPressed: event => root.folderKey(event)
            Keys.onEnterPressed: event => root.folderKey(event)
        }
    }

    DButton {
        id: addFolderButton
        visible: root.step === "folder"
        text: FilesService.sandboxed ? I18n.tr("Add folder", "library dialog folder action") : I18n.tr("Add this folder", "library dialog button that adds the typed folder to the list")
        iconName: "add"
        enabled: FilesService.sandboxed || folderField.text.trim() !== ""
        backgroundColor: Theme.secondaryContainer
        textColor: Theme.onSecondaryContainer
        onClicked: {
            if (FilesService.sandboxed) {
                folderPicker.open();
                return;
            }
            root.addFolder(folderField.text);
            folderField.forceActiveFocus();
        }
    }

    Column {
        width: parent.width
        spacing: Theme.groupedListGap
        visible: root.step === "folder" && root.folders.length > 0

        StyledText {
            width: parent.width
            bottomPadding: Theme.spacingXS
            text: I18n.tr("Folders in this source", "library dialog heading of the folder list, which becomes one library")
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.surfaceVariantText
            wrapMode: Text.WordWrap
        }

        Repeater {
            model: root.folders

            DListRow {
                id: folderRow
                required property string modelData
                required property int index
                width: parent.width
                firstInGroup: index === 0
                lastInGroup: index === root.folders.length - 1

                contentItem: Item {
                    DIcon {
                        id: folderIcon
                        anchors.left: parent.left
                        anchors.leftMargin: Theme.spacingL
                        anchors.verticalCenter: parent.verticalCenter
                        name: "folder"
                        size: Theme.iconSize
                        color: folderRow.supportingContentColor
                    }

                    StyledText {
                        anchors.left: folderIcon.right
                        anchors.leftMargin: Theme.spacingM
                        anchors.right: removeFolder.left
                        anchors.rightMargin: Theme.spacingS
                        anchors.verticalCenter: parent.verticalCenter
                        text: FilesService.label(folderRow.modelData)
                        font.pixelSize: Theme.fontSizeMedium
                        color: folderRow.contentColor
                        elide: Text.ElideMiddle
                        wrapMode: Text.NoWrap
                        horizontalAlignment: Text.AlignLeft
                    }

                    DActionButton {
                        id: removeFolder
                        anchors.right: parent.right
                        anchors.rightMargin: Theme.spacingS
                        anchors.verticalCenter: parent.verticalCenter
                        iconName: "close"
                        tooltipText: I18n.tr("Remove folder", "library dialog folder action")
                        Accessible.name: tooltipText
                        onClicked: {
                            root.folders = root.folders.filter((_, i) => i !== folderRow.index);
                            root.refusal = "";
                        }
                    }
                }
            }
        }
    }

    DTextField {
        id: nameField
        width: parent.width
        visible: root.step === "folder" || root.step === "server" && !signIn.atAddress
        enabled: !signIn.quickBusy
        outlined: true
        labelText: I18n.tr("Name (optional)", "library dialog field")
        placeholderText: root.step === "server" ? I18n.tr("Uses the server address", "library dialog name placeholder for a server") : I18n.tr("Uses the folder name", "library dialog name placeholder for a local library")
        onTextChanged: root.refusal = ""
    }

    DToggle {
        id: subfoldersToggle
        width: parent.width
        visible: root.step === "folder"
        text: I18n.tr("Include subfolders", "library dialog switch for reading the folders below each folder")
        checked: root.subfolders
        onToggled: value => root.subfolders = value
    }

    Item {
        width: parent.width
        height: Math.max(typeLabel.height, typeGroup.height)
        visible: root.step === "server" && root.serverKinds.length > 1

        StyledText {
            id: typeLabel
            anchors.left: parent.left
            anchors.right: typeGroup.left
            anchors.rightMargin: Theme.spacingM
            anchors.verticalCenter: parent.verticalCenter
            text: I18n.tr("Type", "add server dialog: the kind of server")
            font.pixelSize: Theme.fontSizeLarge
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            elide: Text.ElideRight
            horizontalAlignment: Text.AlignLeft
        }

        DButtonGroup {
            id: typeGroup
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            enabled: !signIn.quickBusy && !signIn.checking
            model: root.serverKinds.map(k => ({
                        "text": PlayerService.kindLabel(k)
                    }))
            currentIndex: root.serverKinds.indexOf(root.kind)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    root.kind = root.serverKinds[index];
            }
        }
    }

    StyledText {
        width: parent.width
        visible: root.step === "server" && root.kind === "subsonic"
        text: I18n.tr("Also Navidrome, Gonic, Airsonic and others.", "add server dialog, note under the Subsonic type")
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
        horizontalAlignment: Text.AlignLeft
    }

    ServerSignIn {
        id: signIn
        visible: root.step === "server"
        spacing: root.contentSpacing
        kind: root.step === "server" ? root.kind : ""
        name: nameField.text.trim()
        onEdited: {
            root.touched = true;
            root.refusal = "";
        }
        onReady: root.commit()
    }

    SessionSignIn {
        id: sessionIn
        visible: root.step === "login"
        spacing: root.contentSpacing
        kind: root.step === "login" ? root.kind : ""
        active: root.opened && root.step === "login"
        onEdited: root.refusal = ""
        onSignedIn: addButton.forceActiveFocus()
        onWithoutAccount: root.commit()
    }

    Timer {
        id: offerTimer
        interval: PlayerMetrics.addedLibraryWait
        onTriggered: {
            if (!root.offerPending)
                return;
            root.offerPending = false;
            root.adding = false;
            root.opened = false;
        }
    }

    PagesOffer {
        id: offer
        visible: root.step === "offer"
        serviceName: root.sessionKind?.defaultName || PlayerService.kindLabel(root.kind)
        libraryId: root.addedLibrary
    }

    StyledText {
        width: parent.width
        visible: text !== "" && root.step !== "kinds" && root.step !== "offer" && !(root.step === "server" && signIn.quickMode)
        text: root.refusal !== "" ? root.refusal : root.touched ? root.blocker : ""
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }

    PathPicker {
        id: folderPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose folder", "library dialog folder action")
        bucket: "library"
        folderMode: true
        onFileSelected: path => {
            if (FilesService.sandboxed) {
                root.addFolder(path);
                return;
            }
            folderField.text = path;
            folderField.forceActiveFocus();
        }
    }

    actions: [
        DButton {
            text: I18n.tr("Back", "dialog button that returns to the previous step")
            visible: root.step === "folder" || root.step === "server" || root.step === "login" && sessionIn.step !== "signed"
            enabled: !root.adding
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.back()
        },
        DButton {
            text: I18n.tr("Skip", "add pages step, closes without adding pages")
            visible: root.step === "offer"
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.opened = false
        },
        DButton {
            text: I18n.tr("Cancel", "dialog dismiss button")
            visible: root.step !== "offer"
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.rejected()
        },
        DButton {
            text: I18n.tr("Continue anyway", "add server dialog, goes on without a successful address check")
            visible: root.step === "server" && signIn.stage === "error" && signIn.canSkipCheck
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: signIn.skipCheck()
        },
        DButton {
            text: I18n.tr("Import", "button that imports a file or text")
            visible: root.step === "login" && sessionIn.step === "paste"
            busy: sessionIn.importing === "import"
            enabled: sessionIn.canImport
            onClicked: sessionIn.importPasted()
        },
        DButton {
            id: addButton
            objectName: "addLibraryAdd"
            text: {
                if (root.step === "offer")
                    return I18n.tr("Done", "add pages step, adds the pages switched on");
                if (root.step === "server" && signIn.atAddress)
                    return signIn.stage === "error" ? I18n.tr("Try again", "library action that checks an unavailable library again") : I18n.tr("Continue", "add server dialog, checks the address");
                return I18n.tr("Add", "dialog confirm button");
            }
            reserveText: root.step === "server" ? I18n.tr("Try again", "library action that checks an unavailable library again") : ""
            visible: root.step === "folder" || root.step === "offer" || root.step === "server" && !signIn.quickMode || root.step === "login" && sessionIn.step === "signed"
            enabled: root.canSubmit
            busy: root.adding || root.step === "server" && (signIn.savePending || signIn.checking)
            onClicked: root.save()
        }
    ]
}
