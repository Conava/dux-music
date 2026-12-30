pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Io
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.DCommon.Settings as DSettings
import qs.Modules
import qs.Widgets

SettingsPage {
    id: root

    signal shortcutsRequested

    property string layoutStatus: ""
    property bool layoutStatusError: false
    // the file read for an import, waiting for the confirm dialog
    property string pendingLayout: ""

    readonly property var languages: Object.keys(I18n.presentLocales).sort()

    // each language by its own name, so it can be found from any other
    function languageName(code) {
        if (code === "en")
            return "English";
        const name = Qt.locale(code).nativeLanguageName;
        return name.charAt(0).toUpperCase() + name.slice(1);
    }

    function setStatus(text, error) {
        layoutStatus = text;
        layoutStatusError = error;
    }

    readonly property var backupStatus: BackupService.status
    readonly property string undoFrom: Phrases.shortDateTime(new Date((backupStatus.undoFrom ?? 0) * 1000))
    readonly property string backupFolder: SettingsService.settings.backupFolder
    readonly property string backupInterval: SettingsService.settings.backupInterval
    readonly property var backupIntervals: ["off", "daily", "weekly"]

    function exportLayout(path) {
        exportFile.path = path;
        exportFile.setText(UiConfig.exportLayout());
    }

    SettingsCard {
        SettingsRow {
            title: I18n.tr("Language", "general setting: the language of the app")
            keywords: "locale translation deutsch german"

            DDropdown {
                id: languageDropdown
                objectName: "language"
                anchors.verticalCenter: parent?.verticalCenter
                dropdownWidth: SettingsMetrics.dropdownWidth
                options: [I18n.tr("System default", "language option: follow the system's language")].concat(root.languages.map(code => root.languageName(code)))
                optionValues: ["system"].concat(root.languages)
                Accessible.name: I18n.tr("Language", "general setting: the language of the app")
                onValueChanged: value => SettingsData.language = value === "system" ? "" : value
            }

            Binding {
                target: languageDropdown
                property: "currentValue"
                value: {
                    const chosen = SettingsData.language;
                    if (chosen === "")
                        return "system";
                    return root.languages.includes(chosen) ? chosen : chosen.split(/[_-]/)[0];
                }
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Background", "general settings section label")

        SettingsToggleRow {
            text: I18n.tr("Keep running in the background", "general setting")
            keywords: "close quit daemon"
            description: I18n.tr("Playback continues after the window is closed.", "general setting description")
            checked: PlayerService.settings.keepRunning
            onToggled: value => PlayerService.setSetting("keepRunning", value)
        }

        SettingsToggleRow {
            text: I18n.tr("Start at login", "general setting")
            keywords: "autostart boot"
            description: I18n.tr("Starts without a window.", "general setting description")
            checked: SettingsService.settings.startAtLogin
            onToggled: value => SettingsService.setSetting("startAtLogin", value)
        }

        SettingsToggleRow {
            text: I18n.tr("Show tray icon", "general setting")
            keywords: "system tray"
            description: SettingsService.trayKnown ? I18n.tr("Control playback from the system tray.", "general setting description") : PlayerService.unavailableText
            enabled: SettingsService.trayKnown
            checked: SettingsService.settings.showTrayIcon
            onToggled: value => SettingsService.setSetting("showTrayIcon", value)
        }
    }

    SettingsCard {
        title: I18n.tr("Network", "general settings section label")

        SettingsFieldRow {
            id: proxyRow
            readonly property string saved: SettingsService.settings.proxyUrl
            function save() {
                const address = field.text.trim();
                if (address !== saved)
                    SettingsService.setSetting("proxyUrl", address);
            }
            title: I18n.tr("Proxy", "general setting: proxy server address")
            keywords: "http https socks5 vpn"
            subtitle: I18n.tr("Empty uses the environment variables.", "general setting description")
            field.placeholderText: "socks5://user@host:1080"
            field.onEditingFinished: save()
            onAccepted: save()
            onSavedChanged: field.text = saved
        }

        SettingsFieldRow {
            id: proxyPasswordRow
            visible: SettingsService.settings.proxyUrl.indexOf("@") >= 0
            title: I18n.tr("Proxy password", "general setting")
            keywords: "http socks5 keyring"
            subtitle: SettingsService.proxyPassword ? I18n.tr("Stored in the system keyring", "password field state") : I18n.tr("No password set", "password field state")
            field.echoMode: TextInput.Password
            field.showPasswordToggle: true
            onAccepted: {
                if (field.text === "")
                    return;
                SettingsService.setProxyPassword(field.text);
                field.text = "";
            }

            DActionButton {
                visible: SettingsService.proxyPassword
                anchors.verticalCenter: parent?.verticalCenter
                iconName: "delete"
                tooltipText: I18n.tr("Remove password", "proxy password action")
                Accessible.name: tooltipText
                onClicked: SettingsService.setProxyPassword("")
            }
        }

        SettingsToggleRow {
            text: I18n.tr("Skip proxy at home", "general setting: reach the home network directly")
            keywords: "local network lan bypass"
            description: enabled ? "" : I18n.tr("Set a proxy address first.", "why a proxy setting is unavailable")
            enabled: SettingsService.settings.proxyUrl !== ""
            checked: SettingsService.settings.proxyBypassLocal
            onToggled: value => SettingsService.setSetting("proxyBypassLocal", value)
        }
    }

    SettingsCard {
        title: I18n.tr("Windows", "general settings section label")

        DSettings.SettingsWindowModeRow {
            id: settingsPlace
            readonly property SettingsGroup group: parent as SettingsGroup
            size: "small"
            // the shared row outside a shared group: color and corners come from this page's group
            rowColor: SettingsMetrics.rowColor
            topRadius: group?.firstRow === settingsPlace ? Theme.groupedListOuterRadius : Theme.groupedListInnerRadius
            bottomRadius: group?.lastRow === settingsPlace ? Theme.groupedListOuterRadius : Theme.groupedListInnerRadius
            value: SettingsData.settingsWindow
            onValueSelected: value => SettingsData.settingsWindow = value
        }

        SettingsToggleRow {
            visible: WindowRuleService.viaShell
            text: I18n.tr("Floating windows", "general setting")
            keywords: "tiling window rules compositor"
            description: I18n.tr("Adds a window rule through Dux Shell.", "general setting description")
            checked: WindowRuleService.active
            onToggled: value => WindowRuleService.setFloating(value)
        }

        SettingsRow {
            visible: WindowRuleService.supported && !WindowRuleService.viaShell
            title: I18n.tr("Floating windows", "general setting")
            subtitle: I18n.tr("Add this rule to the %1 config to open windows floating:", "open floating snippet intro, %1 is the compositor").arg(WindowRuleService.compositor)

            body: Column {
                width: parent.width
                spacing: Theme.spacingS

                Rectangle {
                    width: parent.width
                    height: snippet.implicitHeight + Theme.spacingM * 2
                    radius: Theme.cornerRadiusS
                    color: Theme.surfaceContainerHighest

                    StyledText {
                        id: snippet
                        x: Theme.spacingM
                        y: Theme.spacingM
                        width: parent.width - Theme.spacingM * 2
                        isMonospace: true
                        text: WindowRuleService.snippet()
                        font.pixelSize: Theme.fontSizeSmall
                        color: Theme.onSurface
                        wrapMode: Text.Wrap
                    }
                }

                DButton {
                    text: I18n.tr("Copy", "copy a config snippet")
                    iconName: "content_copy"
                    backgroundColor: Theme.secondaryContainer
                    textColor: Theme.onSecondaryContainer
                    onClicked: {
                        Quickshell.clipboardText = WindowRuleService.snippet();
                        Router.notify(I18n.tr("Copied", "toast after text was copied to the clipboard"));
                    }
                }
            }
        }

        SettingsRow {
            visible: !WindowRuleService.supported
            title: I18n.tr("Floating windows", "general setting")
            subtitle: I18n.tr("Set a floating rule for the app id %1 in the compositor.", "open floating note for compositors without known rules").arg(WindowRuleService.appId)
        }
    }

    SettingsCard {
        title: I18n.tr("Customization", "general settings section label")

        SettingsRow {
            title: I18n.tr("Layout", "general setting: every customization as one file")
            keywords: "export import backup"
            subtitle: I18n.tr("Now playing, pages, home and navigation in one file.", "general setting description")

            body: Column {
                width: parent.width
                spacing: Theme.spacingS

                Row {
                    spacing: Theme.spacingS

                    DButton {
                        text: I18n.tr("Export", "button that saves a file to export")
                        iconName: "save"
                        backgroundColor: Theme.secondaryContainer
                        textColor: Theme.onSecondaryContainer
                        onClicked: exportPicker.open()
                    }

                    DButton {
                        text: I18n.tr("Import", "button that opens a file to import")
                        iconName: "file_open"
                        backgroundColor: Theme.secondaryContainer
                        textColor: Theme.onSecondaryContainer
                        onClicked: importPicker.open()
                    }
                }

                StyledText {
                    width: parent.width
                    visible: text !== ""
                    text: root.layoutStatus
                    font.pixelSize: Theme.fontSizeSmall
                    color: root.layoutStatusError ? Theme.error : Theme.surfaceVariantText
                    wrapMode: Text.WordWrap
                }
            }
        }

        SettingsRow {
            title: I18n.tr("Reset all customization", "general setting")
            keywords: "defaults"
            subtitle: I18n.tr("Custom pages are kept.", "general setting description")

            DButton {
                anchors.verticalCenter: parent?.verticalCenter
                text: I18n.tr("Reset", "button that restores the defaults")
                backgroundColor: "transparent"
                textColor: Theme.error
                onClicked: (resetAllDialog.get() as ConfirmDialog).ask()
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Backup", "general settings section label")

        SettingsRow {
            title: I18n.tr("Backup file", "general setting: all of the app's data in one file")
            keywords: "export import restore data"
            subtitle: I18n.tr("Settings, sources, playlists, favorites and history. Logins aren't included.", "general setting description")

            body: Column {
                width: parent.width
                spacing: Theme.spacingS

                Row {
                    spacing: Theme.spacingS

                    DButton {
                        objectName: "backupCreate"
                        text: I18n.tr("Back up", "button that saves a backup file")
                        iconName: "save"
                        enabled: !BackupService.busy
                        backgroundColor: Theme.secondaryContainer
                        textColor: Theme.onSecondaryContainer
                        onClicked: backupSaver.open()
                    }

                    DButton {
                        objectName: "backupRestore"
                        text: I18n.tr("Restore", "button that opens a backup file to restore")
                        iconName: "file_open"
                        enabled: !BackupService.busy
                        backgroundColor: Theme.secondaryContainer
                        textColor: Theme.onSecondaryContainer
                        onClicked: backupOpener.open()
                    }
                }

                StyledText {
                    width: parent.width
                    visible: text !== ""
                    text: BackupService.message
                    font.pixelSize: Theme.fontSizeSmall
                    color: BackupService.failed ? Theme.error : Theme.surfaceVariantText
                    wrapMode: Text.WordWrap
                }
            }
        }

        SettingsRow {
            visible: root.backupStatus.canUndo === true
            title: I18n.tr("Undo restore", "general setting: taking the last restore of a backup back")
            keywords: "undo"
            subtitle: {
                if (root.backupStatus.result?.error)
                    return I18n.tr("The last try failed. Nothing changed.", "state of the last restore");
                return I18n.tr("Data from %1", "what undoing a restore brings back, %1 is date and time").arg(root.undoFrom);
            }

            DButton {
                objectName: "backupUndo"
                anchors.verticalCenter: parent?.verticalCenter
                text: I18n.tr("Undo", "button that undoes the last action")
                enabled: !BackupService.busy
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: (undoDialog.get() as ConfirmDialog).ask()
            }
        }

        SettingsRow {
            title: I18n.tr("Backup folder", "general setting: where automatic backups go")
            keywords: "automatic"
            subtitle: {
                if (root.backupFolder === "")
                    return I18n.tr("No folder chosen", "backup folder state");
                const last = root.backupStatus.auto ?? {};
                if (root.backupInterval !== "off" && last.error)
                    return BackupService.failedText(last.error, I18n.tr("Couldn't write to %1", "backup folder state after a failed automatic backup, %1 is the folder").arg(root.backupFolder));
                if (!last.written)
                    return root.backupFolder;
                const done = Phrases.join(root.backupFolder, I18n.tr("Last backup %1", "time of the last automatic backup, %1 is date and time").arg(Phrases.shortDateTime(new Date(last.written * 1000))));
                return (last.leftOut ?? []).length > 0 ? Phrases.join(done, BackupService.leftOutText(last.leftOut)) : done;
            }
            subtitleColor: root.backupInterval !== "off" && root.backupStatus.auto?.error ? Theme.error : Theme.surfaceVariantText

            DButton {
                objectName: "backupFolder"
                anchors.verticalCenter: parent?.verticalCenter
                text: I18n.tr("Choose", "button that opens a folder picker")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: folderPicker.open()
            }
        }

        SettingsButtonGroupRow {
            text: I18n.tr("Automatic backups", "general setting")
            keywords: "schedule daily weekly"
            description: root.backupFolder === "" ? I18n.tr("Choose a folder first.", "why automatic backups are unavailable") : I18n.tr("Keeps the newest five.", "automatic backups description")
            enabled: root.backupFolder !== ""
            model: [I18n.tr("Off", "automatic backups option"), I18n.tr("Daily", "automatic backups option"), I18n.tr("Weekly", "automatic backups option")]
            currentIndex: root.backupIntervals.indexOf(root.backupInterval)
            onSelectionChanged: (index, selected) => {
                if (selected)
                    SettingsService.setSetting("backupInterval", root.backupIntervals[index]);
            }
        }
    }

    SettingsCard {
        SettingsRow {
            objectName: "shortcutsLink"
            title: I18n.tr("Keyboard shortcuts", "general settings section label")
            keywords: "keybinds hotkeys keys"
            clickable: true
            showChevron: true
            onClicked: root.shortcutsRequested()
        }
    }

    SettingsCard {
        SettingsRow {
            title: I18n.tr("Quit Dux Music", "window menu action that stops playback and the player")
            keywords: "exit close stop"
            iconName: "power_settings_new"
            clickable: true
            onClicked: Router.quitPlayer()
        }
    }

    FileView {
        id: importFile
        printErrors: false
        blockLoading: false
        onLoaded: {
            root.pendingLayout = text();
            (importDialog.get() as ConfirmDialog).ask();
        }
        onLoadFailed: root.setStatus(I18n.tr("Couldn't read the layout file", "layout import failed"), true)
    }

    FileView {
        id: exportFile
        printErrors: false
        atomicWrites: true
        onSaved: root.setStatus(I18n.tr("Exported to %1", "custom theme export status").arg(path), false)
        onSaveFailed: error => {
            console.warn("layout export failed:", path, FileViewError.toString(error));
            root.setStatus(I18n.tr("Couldn't export to %1", "export failed status").arg(path), true);
        }
    }

    PathPicker {
        id: importPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Import layout", "file picker title")
        bucket: "layout"
        filters: ["*.json"]
        onFileSelected: path => {
            importFile.path = "";
            importFile.path = path;
        }
    }

    PathPicker {
        id: exportPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Export layout", "file picker title")
        bucket: "layout"
        saveMode: true
        filters: ["*.json"]
        defaultFileName: "dux-music-layout.json"
        onFileSelected: path => root.exportLayout(path)
    }

    PathPicker {
        id: backupSaver
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Back up", "file picker title")
        bucket: "backup"
        saveMode: true
        filters: ["*.dmbackup"]
        defaultFileName: "dux-music-" + Qt.formatDate(new Date(), "yyyy-MM-dd") + ".dmbackup"
        onFileSelected: path => BackupService.create(path)
    }

    PathPicker {
        id: backupOpener
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Restore backup", "file picker title")
        bucket: "backup"
        filters: ["*.dmbackup"]
        onFileSelected: path => BackupService.inspect(path, info => (restoreDialog.get() as RestoreDialog).ask(path, info.parts))
    }

    PathPicker {
        id: folderPicker
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Backup folder", "general setting: where automatic backups go")
        bucket: "backup"
        folderMode: true
        onFileSelected: path => SettingsService.setSetting("backupFolder", path)
    }

    OnDemand {
        id: restoreDialog

        RestoreDialog {
            host: root
        }
    }

    OnDemand {
        id: undoDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Undo the last restore?", "undo restore confirmation title")
            supportingText: I18n.tr("This will bring back the data from %1 and restart the player. Changes made since then are saved to a backup file.", "undo restore confirmation, %1 is date and time").arg(root.undoFrom)
            confirmText: I18n.tr("Undo", "button that undoes the last action")
            onConfirmed: BackupService.undo()
        }
    }

    OnDemand {
        id: importDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Replace the layout?", "layout import confirmation title")
            supportingText: I18n.tr("This will replace all current customization with the layout from the file.", "layout import confirmation")
            confirmText: I18n.tr("Replace", "layout import confirm button")
            onConfirmed: {
                const problem = UiConfig.importLayout(root.pendingLayout);
                root.pendingLayout = "";
                if (problem === "")
                    root.setStatus(I18n.tr("Layout imported", "layout import status"), false);
                else
                    root.setStatus(I18n.tr("Couldn't import the layout: %1", "layout import failed, %1 is the reason").arg(problem), true);
            }
            onRejected: root.pendingLayout = ""
        }
    }

    OnDemand {
        id: resetAllDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Reset all customization?", "reset all customization confirmation title")
            supportingText: I18n.tr("This will reset now playing, pages, home and navigation. Custom pages are not deleted.", "reset all customization confirmation")
            confirmText: I18n.tr("Reset", "button that restores the defaults")
            onConfirmed: {
                UiConfig.resetAll();
                root.setStatus("", false);
            }
        }
    }
}
