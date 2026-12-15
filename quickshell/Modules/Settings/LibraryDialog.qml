pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import qs.DCommon.FileBrowser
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
    // why the daemon refused the library, shown until the next edit
    property string refusal: ""
    // the library the Add pages step is about
    property string addedLibrary: ""
    // the add was answered, the step waits for the library to show in the list, which refreshes on its own
    property bool offerPending: false
    readonly property bool addedListed: addedLibrary !== "" && CatalogService.library(addedLibrary) !== null
    onAddedListedChanged: Qt.callLater(tryOffer)

    // the kind cards sit in one row at this width; narrower windows clamp it
    readonly property real wideWidth: 600
    readonly property var serverKinds: ["subsonic", "jellyfin"].filter(k => PlayerService.libraryKinds.indexOf(k) >= 0)
    readonly property var sessionKind: OnlineCatalogService.sessionKinds.find(k => k.kind === kind) ?? null
    readonly property var choices: {
        const out = [];
        if (PlayerService.libraryKinds.indexOf("local") >= 0)
            out.push({
                "step": "folder",
                "kind": "local",
                "icon": "folder",
                "label": I18n.tr("Music folder", "add library dialog, kind card for folders on this computer"),
                "taken": false
            });
        if (serverKinds.length > 0)
            out.push({
                "step": "server",
                "kind": serverKinds[0],
                "icon": "dns",
                "label": I18n.tr("Server", "add library dialog, kind card for a music server"),
                "taken": false
            });
        for (const k of OnlineCatalogService.sessionKinds) {
            if (PlayerService.libraryKinds.indexOf(k.kind) < 0)
                continue;
            out.push({
                "step": "login",
                "kind": k.kind,
                "icon": OnlineCatalogService.serviceIcon,
                "label": PlayerService.kindLabel(k.kind),
                // a kind that allows one library refuses a second one
                "taken": (k.single ?? false) && PlayerService.libraries.some(l => l.kind === k.kind)
            });
        }
        return out;
    }
    readonly property string quickState: signIn.quickState
    readonly property bool canSubmit: {
        if (adding)
            return false;
        switch (step) {
        case "folder":
            return folders.length > 0 || folderField.text.trim() !== "";
        case "server":
            return signIn.valid && signIn.testState !== "testing" && !signIn.checking;
        case "login":
            return sessionIn.step === "signed" || sessionIn.canImport;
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
        const choice = choices.find(c => c.kind === kind || c.step === "server" && serverKinds.indexOf(kind) >= 0);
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
        for (let i = 0; i < cards.count; i++) {
            const card = cards.itemAt(i) as KindCard;
            if (card && !card.modelData.taken) {
                card.forceActiveFocus();
                return;
            }
        }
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
            folderField.forceActiveFocus();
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

    function back() {
        if (step === "login" && sessionIn.back())
            return;
        showKinds();
    }

    // a reply still on its way no longer belongs to what shows
    function dropAdd() {
        addTicket++;
        adding = false;
        offerPending = false;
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
            if (folderField.text.trim() !== "")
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
            CatalogService.addServerLibrary(kind, nameField.text.trim(), signIn.url, signIn.user, signIn.password, done);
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
        if (offer.anyOffered)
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
            return I18n.tr("Add pages", "add library dialog title of the step that offers pages for the new library");
        }
        return I18n.tr("Add library", "libraries settings primary action");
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

    component KindCard: DListItem {
        id: card

        required property var modelData

        implicitHeight: cardContent.height + Theme.spacingXL * 2
        text: modelData.label
        enabled: !modelData.taken
        surfaceColor: SettingsMetrics.rowColor
        Accessible.name: text
        Accessible.description: modelData.taken ? takenLabel.text : ""

        Column {
            id: cardContent
            x: Theme.spacingL
            y: Theme.spacingXL
            width: card.width - Theme.spacingL * 2
            spacing: Theme.spacingXS
            opacity: card.modelData.taken ? Theme.disabledOpacity : 1

            Rectangle {
                width: Theme.buttonHeightM
                height: Theme.buttonHeightM
                radius: Theme.fullRadius(width, height)
                color: Theme.primaryContainer

                DIcon {
                    anchors.centerIn: parent
                    name: card.modelData.icon
                    size: Theme.iconSize
                    color: Theme.onPrimaryContainer
                }
            }

            Item {
                width: 1
                height: Theme.spacingM - Theme.spacingXS
            }

            StyledText {
                width: parent.width
                text: card.modelData.label
                font.pixelSize: Theme.fontSizeLarge
                font.weight: Theme.fontWeightMedium
                color: Theme.surfaceText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                id: takenLabel
                width: parent.width
                visible: card.modelData.taken
                text: I18n.tr("Already added", "add library dialog, a kind that allows one library and has one")
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }
        }
    }

    Row {
        id: cardRow

        // the tallest card's height, for all of them
        property real cardHeight: 0

        function refit() {
            let tallest = 0;
            for (let i = 0; i < cards.count; i++)
                tallest = Math.max(tallest, cards.itemAt(i)?.implicitHeight ?? 0);
            cardHeight = tallest;
        }

        width: parent.width
        visible: root.step === "kinds"
        spacing: Theme.spacingM

        Repeater {
            id: cards
            model: root.choices
            onItemAdded: cardRow.refit()
            onItemRemoved: cardRow.refit()

            KindCard {
                width: (cardRow.width - cardRow.spacing * (cards.count - 1)) / Math.max(1, cards.count)
                height: cardRow.cardHeight
                onImplicitHeightChanged: cardRow.refit()
                // clicked() still reaches a disabled card from code and accessibility tools
                onClicked: {
                    if (!modelData.taken)
                        root.choose(modelData, modelData.kind);
                }
            }
        }
    }

    Item {
        width: parent.width
        height: folderField.height
        visible: root.step === "folder"

        DButton {
            id: browseFolder
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            text: I18n.tr("Browse…", "library dialog button that opens the folder picker")
            backgroundColor: Theme.secondaryContainer
            textColor: Theme.onSecondaryContainer
            onClicked: folderPicker.open()
        }

        DTextField {
            id: folderField
            anchors.left: parent.left
            anchors.right: browseFolder.left
            anchors.rightMargin: Theme.spacingM
            outlined: true
            labelText: I18n.tr("Folder", "library dialog folder field")
            placeholderText: I18n.tr("~/Music", "example folder path in the library dialog")
            leftIconName: "create_new_folder"
            onTextChanged: root.refusal = ""
            // Enter on a typed path adds it to the list; on an empty field it goes to the dialog's Add
            Keys.onReturnPressed: event => root.folderKey(event)
            Keys.onEnterPressed: event => root.folderKey(event)
        }
    }

    DButton {
        visible: root.step === "folder"
        text: I18n.tr("Add this folder", "library dialog button that adds the typed folder to the list")
        iconName: "add"
        enabled: folderField.text.trim() !== ""
        backgroundColor: Theme.secondaryContainer
        textColor: Theme.onSecondaryContainer
        onClicked: {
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
            text: I18n.tr("Folders in this library", "library dialog heading of the folder list, which becomes one library")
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
                        text: folderRow.modelData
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

    FileBrowserModal {
        id: folderPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose folder", "library dialog folder action")
        bucket: "library"
        folderMode: true
        onFileSelected: path => {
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
