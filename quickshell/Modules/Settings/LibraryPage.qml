pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import Quickshell

// One library's settings, shown inside the Libraries page. Everything applies at once.
Column {
    id: root

    property string libraryId: ""
    readonly property CacheWatch cacheWatch: CacheWatch {
        active: root.visible && root.enabled && (root.Window.window?.visible ?? false)
    }
    OnDemand {
        id: namePrompt

        TextPromptDialog {
            host: root
        }
    }
    OnDemand {
        id: serverDialog

        LibraryServerDialog {
            host: root
        }
    }
    OnDemand {
        id: removeDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Remove \"%1\"?", "remove library confirmation title").arg(root.library?.name ?? "")
            supportingText: root.server ? I18n.tr("The server and its saved password are removed from Dux Music. Nothing is deleted on the server.", "remove server library confirmation") : I18n.tr("Removes the folders and the favorites and ratings of their tracks. No files are deleted.", "remove local library confirmation")
            confirmText: I18n.tr("Remove", "button that removes an item")
            onConfirmed: PlayerService.removeLibrary(root.libraryId)
        }
    }

    // a sync of this library waits for the user's say before it clears much of the copy
    readonly property bool asked: CatalogService.clearAsks[libraryId] !== undefined
    // what the dialog shows, kept while it fades out
    property var clearAsk: null
    OnDemand {
        id: clearDialog

        ConfirmDialog {
            host: root
            title: !root.clearAsk ? "" : root.clearAsk.empty ? I18n.tr("Library is empty on the server", "dialog title: a sync would remove every track") : root.clearAsk.shrunk ? I18n.tr("Library shrank on the server", "dialog title: a sync would remove most tracks") : I18n.tr("Favorites shrank on the server", "dialog title: a sync would take most favorites off")
            supportingText: !root.clearAsk ? "" : root.clearAsk.downloads && root.clearAsk.favorites > 0 ? I18n.tr("Removes %1 from this device. Cached tracks of those favorites are deleted too.", "dialog text: what a sync clears, %1 is a count such as 20 tracks").arg(Phrases.clearWhat(root.clearAsk)) : I18n.tr("Removes %1 from this device.", "dialog text: what a sync clears, %1 is a count such as 20 tracks").arg(Phrases.clearWhat(root.clearAsk))
            confirmText: !root.clearAsk ? "" : root.clearAsk.empty ? I18n.tr("Clear library", "button that confirms a sync clearing the library") : root.clearAsk.shrunk ? I18n.tr("Remove tracks", "button that confirms a sync removing most tracks") : I18n.tr("Clear favorites", "button that confirms a sync clearing favorites")
            onRejected: {
                opened = false;
                CatalogService.dropClearAsk(root.libraryId);
            }
            onConfirmed: PlayerService.rescanLibrary(root.libraryId, root.clearAsk)
        }
    }
    onAskedChanged: Qt.callLater(askClear)

    function askClear() {
        if (!asked)
            return;
        clearAsk = Object.assign({
            "downloads": (usage.count ?? 0) > 0
        }, CatalogService.clearAsks[libraryId]);
        clearDialog.whenBuilt(dialog => dialog.ask());
    }

    readonly property var library: PlayerService.library(libraryId)
    readonly property bool server: (library?.kind ?? "local") !== "local"
    // signs in with a browser session, not an address and password
    readonly property bool session: OnlineCatalogService.sessionKinds.some(k => k.kind === library?.kind)
    readonly property var hiddenHere: SettingsData.hiddenItems.filter(h => h.library === libraryId)
    readonly property bool signInExpired: library?.errorCode === "signInExpired"
    // a session library that was added without an account
    readonly property bool anonymous: session && library?.anonymous === true
    readonly property var folders: library?.folders ?? []
    readonly property var capabilities: library?.capabilities ?? []
    // a library signed in with a code can't change its address until the sign-in expires
    readonly property bool signedInWithCode: library?.auth === "quickConnect" && library?.errorCode !== "signInExpired"
    readonly property var usage: CacheService.cacheLibrary(libraryId)
    property bool typingPath: false

    readonly property var marksJob: SettingsService.markFiles.job?.library === libraryId ? SettingsService.markFiles.job : null
    readonly property var marksDone: SettingsService.markFilesDone?.library === libraryId ? SettingsService.markFilesDone : null
    readonly property var marksFailed: SettingsService.markFilesFailed?.library === libraryId ? SettingsService.markFilesFailed : null
    // the daemon keeps the last problems of every library; these are the ones in this library's folders
    readonly property var marksProblems: (SettingsService.markFiles.problems ?? []).filter(pr => folders.some(f => pr.path.startsWith(f.replace(/\/?$/, "/"))))
    readonly property bool toServer: capabilities.indexOf("scrobble") >= 0 && (PlayerService.scrobble.noServerLibraries ?? []).indexOf(libraryId) < 0
    // the accounts that take plays: signed in and switched on
    readonly property bool listenbrainz: PlayerService.scrobble.listenbrainz?.connected === true && PlayerService.scrobble.listenbrainz?.enabled === true
    readonly property bool lastfm: PlayerService.scrobble.lastfm?.connected === true && PlayerService.scrobble.lastfm?.enabled === true
    // signed in to an account, switched on or not
    readonly property bool signedInAccount: PlayerService.scrobble.listenbrainz?.connected === true || PlayerService.scrobble.lastfm?.connected === true

    AccountChoices {
        id: accountChoices
        kind: root.library?.kind ?? ""
        libraryId: root.session && !root.anonymous && !root.signInExpired ? root.libraryId : ""
        active: root.session && !root.anonymous && !root.signInExpired
    }

    function status() {
        if (!library)
            return "";
        if (library.error)
            return Phrases.libraryError(library);
        if (library.scanning)
            return Phrases.libraryBusy(library);
        if (!library.lastScan)
            return "";
        return I18n.tr("Last scanned %1", "library row status, %1 is a date and time").arg(Phrases.shortDateTime(new Date(library.lastScan * 1000)));
    }

    // the sign-in of a library without an account
    function logIn(id: string, opening: var): void {
        serverDialog.whenBuilt(dialog => {
            opening();
            dialog.open(id);
        });
    }

    function address() {
        return (library?.url ?? "").replace(/^https?:\/\//, "");
    }

    function setFolders(next) {
        PlayerService.updateLibrary(libraryId, {
            "folders": next
        });
    }

    // the switch shows the new value at once; the daemon's answer settles it
    property var pendingSync: null

    function setSyncFavorites(value) {
        const id = libraryId;
        pendingSync = value;
        CatalogService.setLibraryOptions(id, {
            "syncFavorites": value
        }, reply => {
            if (libraryId === id)
                pendingSync = null;
            if (reply.error)
                DaemonBridge.notice(I18n.tr("Couldn't change the library", "toast when turning a library on or off fails"));
        });
    }

    property var pendingQueue: null

    function setSyncQueue(value) {
        const id = libraryId;
        pendingQueue = value;
        CatalogService.setLibraryOptions(id, {
            "syncQueue": value
        }, reply => {
            if (libraryId === id)
                pendingQueue = null;
            if (reply.error)
                DaemonBridge.notice(I18n.tr("Couldn't change the library", "toast when turning a library on or off fails"));
        });
    }

    property var pendingSubfolders: null

    function setSubfolders(value) {
        const id = libraryId;
        pendingSubfolders = value;
        PlayerService.updateLibrary(id, {
            "subfolders": value
        }, () => {
            if (libraryId === id)
                pendingSubfolders = null;
        });
    }

    function addFolder(typed) {
        const path = Paths.expandTilde(typed.trim()).replace(/(.)\/+$/, "$1");
        if (path === "" || folders.indexOf(path) >= 0)
            return;
        setFolders(folders.concat([path]));
        folderRow.field.text = "";
    }

    property var pendingHideAI: null
    property var pendingPreferSongs: null

    function setPreferSongs(value) {
        const id = libraryId;
        pendingPreferSongs = value;
        CatalogService.setLibraryOptions(id, {
            "preferSongs": value
        }, reply => {
            if (root?.libraryId === id)
                root.pendingPreferSongs = null;
            if (reply.error)
                DaemonBridge.notice(I18n.tr("Couldn't change the library", "toast when turning a library on or off fails"));
        });
    }

    function setHideAI(value) {
        const id = libraryId;
        pendingHideAI = value;
        CatalogService.setLibraryOptions(id, {
            "hideAI": value
        }, reply => {
            if (root?.libraryId === id)
                root.pendingHideAI = null;
            if (reply.error)
                DaemonBridge.notice(I18n.tr("Couldn't change the library", "toast when turning a library on or off fails"));
        });
    }

    onLibraryIdChanged: {
        typingPath = false;
        pendingSync = null;
        pendingQueue = null;
        pendingSubfolders = null;
        pendingHideAI = null;
        pendingPreferSongs = null;
    }
    // the settings search's section for this page's rows: the page header shows the name
    readonly property string searchSection: library?.name ?? ""
    width: parent?.width ?? 0
    spacing: Theme.spacingL

    SettingsCard {
        SettingsToggleRow {
            text: I18n.tr("Enabled", "library row switch")
            description: checked ? "" : I18n.tr("Off. Its tracks are hidden and skipped in playlists.", "disabled library status")
            checked: root.library?.enabled ?? false
            onToggled: value => PlayerService.setLibraryEnabled(root.libraryId, value)
        }

        SettingsRow {
            title: I18n.tr("Name", "a name: field label, sort key")
            trailingBadge: root.library?.name ?? ""
            showChevron: true
            clickable: true
            onClicked: (namePrompt.get() as TextPromptDialog).ask(I18n.tr("Rename library", "library page: the rename dialog title"), root.library?.name ?? "", I18n.tr("Save", "dialog confirm button"), name => PlayerService.updateLibrary(root.libraryId, {
                    "name": name
                }))
        }

        SettingsRow {
            visible: root.session
            title: I18n.tr("Account", "library page: the signed-in account of a session library")
            subtitle: root.anonymous ? I18n.tr("Without account", "state of an online library that isn't signed in") : root.signInExpired ? Phrases.reason("signInExpired") : accountChoices.current ? I18n.tr("Signed in as %1", "scrobbling account state, %1 is the user name").arg(accountChoices.label(accountChoices.current)) : root.library?.user ? I18n.tr("Signed in as %1", "scrobbling account state, %1 is the user name").arg(root.library.user) : ""
            subtitleColor: root.signInExpired ? Theme.error : Theme.surfaceVariantText
            trailingBadge: root.anonymous ? I18n.tr("Log in", "button that starts adding an online library by signing in") : root.signInExpired ? I18n.tr("Sign in again", "library action that signs in to an expired library") : ""
            searchable: false
            showChevron: true
            clickable: true
            onClicked: (serverDialog.get() as LibraryServerDialog).open(root.libraryId)

            body: StyledText {
                width: parent.width
                visible: text !== ""
                text: PlayerService.featureSummary(root.libraryId)
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.surfaceVariantText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        Repeater {
            model: accountChoices.list

            AccountRow {
                required property var modelData

                choice: modelData
                selected: accountChoices.current?.id === modelData.id
                libraryId: root.libraryId
                enabled: !accountChoices.switching
                onClicked: accountChoices.choose(modelData, reply => {
                    if (reply.error)
                        DaemonBridge.notice(I18n.tr("Couldn't change the account", "toast when switching the signed-in account of a library fails"));
                })
            }
        }

        AccountsFailed {
            choices: accountChoices
        }

        SettingsRow {
            visible: root.server && !root.session
            title: I18n.tr("Server", "details field: the server address")
            subtitle: root.signInExpired ? Phrases.reason("signInExpired") : root.library?.user ? I18n.tr("Signed in as %1", "scrobbling account state, %1 is the user name").arg(root.library.user) : ""
            subtitleColor: root.signInExpired ? Theme.error : Theme.surfaceVariantText
            trailingBadge: root.address()
            showChevron: !root.signedInWithCode
            clickable: !root.signedInWithCode
            onClicked: (serverDialog.get() as LibraryServerDialog).open(root.libraryId)

            body: StyledText {
                width: parent.width
                visible: text !== ""
                text: PlayerService.featureSummary(root.libraryId)
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.surfaceVariantText
                wrapMode: Text.WordWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        SettingsToggleRow {
            // the daemon reports the option only for a server that keeps favorites
            visible: root.library?.syncFavorites !== undefined
            text: I18n.tr("Sync favorites", "library setting")
            keywords: "likes hearts"
            toggling: root.pendingSync !== null
            checked: root.pendingSync ?? root.library?.syncFavorites ?? true
            onToggled: value => root.setSyncFavorites(value)
        }

        SettingsToggleRow {
            // the daemon reports the option only for a server that keeps a queue
            visible: root.library?.syncQueue !== undefined
            text: I18n.tr("Sync play queue", "library setting")
            description: I18n.tr("Replaces the queue saved on the server.", "description of the Sync play queue library setting")
            keywords: "resume handoff"
            toggling: root.pendingQueue !== null
            checked: root.pendingQueue ?? root.library?.syncQueue ?? true
            onToggled: value => root.setSyncQueue(value)
        }

        HideAIRow {
            // the daemon reports the option only for a source that can filter
            visible: root.library?.hideAI !== undefined
            toggling: root.pendingHideAI !== null
            checked: root.pendingHideAI ?? root.library?.hideAI ?? true
            onToggled: value => root.setHideAI(value)
        }

        SettingsToggleRow {
            objectName: "preferSongsRow"
            // the daemon reports the option only for a source that tells songs from videos
            visible: root.library?.preferSongs !== undefined
            enabled: root.pendingPreferSongs === null
            text: I18n.tr("Prefer songs over videos", "setting: radios play the song in place of its music video")
            keywords: "music video radio autoplay"
            description: I18n.tr("In radios and autoplay.", "where songs are preferred over videos")
            checked: root.pendingPreferSongs ?? root.library?.preferSongs ?? true
            onToggled: value => root.setPreferSongs(value)
        }

        Repeater {
            model: root.library?.noticeCodes ?? []

            SettingsRow {
                // {code, message, detail}
                required property var modelData
                title: Phrases.reason(modelData.code, modelData.message, modelData.detail)
                searchable: false
                iconName: "info"
            }
        }
    }

    ConnectionCard {
        visible: root.server && !root.session
        libraryId: root.libraryId
    }

    SettingsCard {
        visible: !root.server
        title: I18n.tr("Folders", "library kind option")
        keywords: "add folder music path enter a path"
        headerActions: Row {
            spacing: Theme.spacingXS

            DButton {
                // the sandbox sees only folders picked in the portal's dialog
                visible: !root.typingPath && !FilesService.sandboxed
                text: I18n.tr("Enter a path", "library dialog action that shows a folder path field")
                variant: "text"
                buttonHeight: Theme.buttonHeightXS
                onClicked: {
                    root.typingPath = true;
                    folderRow.field.forceActiveFocus();
                }
            }

            SectionAddButton {
                accessibleName: I18n.tr("Add folder", "library dialog folder action")
                onClicked: folderPicker.open()
            }
        }

        Repeater {
            model: root.folders

            SettingsRow {
                id: folder
                required property string modelData
                title: FilesService.label(modelData)
                searchable: false
                iconName: "folder"

                // a library keeps at least one folder
                DActionButton {
                    anchors.verticalCenter: parent.verticalCenter
                    visible: root.folders.length > 1
                    iconName: "close"
                    tooltipText: I18n.tr("Remove folder", "library dialog folder action")
                    Accessible.name: Phrases.named(tooltipText, folder.title)
                    onClicked: root.setFolders(root.folders.filter(f => f !== folder.modelData))
                }
            }
        }

        SettingsFieldRow {
            id: folderRow
            visible: root.typingPath && !FilesService.sandboxed
            title: I18n.tr("Folder", "library dialog folder field")
            searchable: false
            subtitle: I18n.tr("Press Enter to add the folder.", "library dialog folder field hint")
            field.placeholderText: I18n.tr("~/Music", "example folder path in the library dialog")
            field.leftIconName: "create_new_folder"
            onAccepted: root.addFolder(field.text)
        }

        SettingsToggleRow {
            text: I18n.tr("Include subfolders", "library dialog switch for reading the folders below each folder")
            keywords: "nested recursive"
            toggling: root.pendingSubfolders !== null
            checked: root.pendingSubfolders ?? root.library?.subfolders ?? true
            onToggled: value => root.setSubfolders(value)
        }
    }

    // ratings and favorites in the files' tags
    SettingsCard {
        visible: root.capabilities.indexOf("writeMarks") >= 0
        title: I18n.tr("Ratings in files", "library page section")

        SettingsToggleRow {
            text: I18n.tr("Write ratings and favorites to files", "local library setting")
            description: I18n.tr("Stores ratings and favorites in the tags of the music files.", "local library setting description")
            checked: root.library?.writeMarks ?? false
            onToggled: value => SettingsService.setWriteMarks(root.libraryId, value)
        }

        SettingsRow {
            visible: (root.library?.writeMarks ?? false) && (root.marksJob || root.marksFailed || root.marksDone)
            searchable: false
            title: {
                // a pass still listing the library has no total yet
                if (root.marksJob?.total === 0)
                    return I18n.tr("Writing…", "writing ratings to files, before the file count is known");
                if (root.marksJob)
                    return I18n.tr("Writing… %1 of %2", "progress of writing ratings to files").arg(root.marksJob.done).arg(root.marksJob.total);
                if (root.marksFailed)
                    return Phrases.reason(root.marksFailed.code, root.marksFailed.reason);
                if (root.marksDone)
                    return root.marksDone.failed > 0 ? I18n.tr("%1 files written, %2 failed", "ratings written to files").arg(root.marksDone.written).arg(root.marksDone.failed) : I18n.tr("%1 files written", "ratings written to files").arg(root.marksDone.written);
                return "";
            }
            subtitle: root.marksJob && SettingsService.markFiles.waiting ? I18n.tr("The current track is written when the next one starts", "why writing ratings to files waits") : ""
        }

        Repeater {
            model: (root.library?.writeMarks ?? false) ? root.marksProblems : []

            SettingsRow {
                required property var modelData
                title: modelData.path.substring(modelData.path.lastIndexOf("/") + 1)
                searchable: false
                subtitle: Phrases.join(modelData.skipped ? I18n.tr("Skipped", "a file left alone when writing ratings") : I18n.tr("Failed", "a file that couldn't be written"), Phrases.reason(modelData.code, modelData.reason))
                iconName: modelData.skipped ? "block" : "error"
                iconColor: modelData.skipped ? Theme.surfaceVariantText : Theme.error
                Accessible.description: Phrases.join(modelData.path, subtitle)
            }
        }
    }

    // songs hidden from recommendations, searches and mixes
    SettingsCard {
        visible: root.library?.kind === "ytmusic" && root.hiddenHere.length > 0
        title: I18n.tr("Hidden songs", "library page section")

        Repeater {
            model: root.hiddenHere

            SettingsRow {
                id: hiddenRow
                required property var modelData
                title: modelData.name !== "" ? modelData.name : modelData.id
                searchable: false
                subtitle: modelData.artist ?? ""
                iconName: "visibility_off"
                iconColor: Theme.surfaceVariantText

                DButton {
                    anchors.verticalCenter: parent.verticalCenter
                    text: I18n.tr("Unhide", "button that shows a hidden song again")
                    backgroundColor: Theme.secondaryContainer
                    textColor: Theme.onSecondaryContainer
                    onClicked: OnlineCatalogService.unhideTrack(hiddenRow.modelData)
                }
            }
        }
    }

    // where the library's plays are reported
    SettingsCard {
        title: I18n.tr("Scrobbling", "scrobbling: feature and settings tab")

        SettingsToggleRow {
            visible: root.capabilities.indexOf("scrobble") >= 0
            text: I18n.tr("Report plays to %1", "library setting, %1 is the server library").arg(root.library?.name ?? "")
            searchable: false
            checked: root.toServer
            onToggled: value => PlayerService.setScrobbleLibraryServer(root.libraryId, value)
        }

        SettingsToggleRow {
            // brand names stay untranslated
            text: root.listenbrainz === root.lastfm ? I18n.tr("Use the app's ListenBrainz and Last.fm scrobbling", "library setting") : root.listenbrainz ? I18n.tr("Use the app's ListenBrainz scrobbling", "library setting") : I18n.tr("Use the app's Last.fm scrobbling", "library setting")
            searchable: false
            description: !enabled ? (root.signedInAccount ? I18n.tr("Turn on an account on the Scrobbling page first.", "why a library's scrobbling setting is unavailable") : I18n.tr("Sign in on the Scrobbling page first.", "why a library's scrobbling setting is unavailable")) : root.toServer && checked ? I18n.tr("Plays may count twice if the server also scrobbles.", "scrobbling server library row") : ""
            enabled: root.listenbrainz || root.lastfm
            checked: enabled && (PlayerService.scrobble.noAccountsLibraries ?? []).indexOf(root.libraryId) < 0
            onToggled: value => PlayerService.setScrobbleLibraryAccounts(root.libraryId, value)
        }
    }

    // servers only, and only with a working offline cache: its status then has a limit
    SettingsGroup {
        visible: PlayerService.isRemote(root.libraryId) && CacheService.cache.limit !== undefined

        SettingsRow {
            title: I18n.tr("Cached tracks", "library offline overview section")
            iconName: "offline_pin"
            trailingBadge: Phrases.join(Phrases.tracks(root.usage.count ?? 0), Phrases.size(root.usage.used ?? 0))
            showChevron: true
            clickable: true
            onClicked: Router.openSettings("downloads/library:" + root.libraryId)
        }
    }

    SettingsGroup {
        SettingsRow {
            title: root.server ? I18n.tr("Sync now", "library row action") : I18n.tr("Rescan", "library row action")
            subtitle: root.status()
            subtitleColor: root.library?.scanning ? Theme.primary : root.library?.error && root.library?.enabled ? Theme.error : Theme.surfaceVariantText
            iconName: "refresh"

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: (root.library?.enabled ?? false) && !(root.library?.available ?? true)
                text: I18n.tr("Try again", "library action that checks an unavailable library again")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: PlayerService.retryLibrary(root.libraryId)
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                text: root.server ? I18n.tr("Sync now", "library row action") : I18n.tr("Rescan", "library row action")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                busy: root.library?.scanning ?? false
                enabled: (root.library?.enabled ?? false) && !(root.library?.scanning ?? false)
                onClicked: PlayerService.rescanLibrary(root.libraryId)
            }
        }

        SettingsRow {
            title: I18n.tr("Remove library", "library page action")
            iconName: "delete"
            iconColor: Theme.error

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Remove", "button that removes an item")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: (removeDialog.get() as ConfirmDialog).ask()
            }
        }
    }

    PathPicker {
        id: folderPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Choose folder", "library dialog folder action")
        bucket: "library"
        folderMode: true
        onFileSelected: path => root.addFolder(path)
    }
}
