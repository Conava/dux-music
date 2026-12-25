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

    readonly property var keyProviders: (SettingsService.artistInfo.providers ?? []).filter(p => p.needsKey)
    readonly property string onlineServices: (SettingsService.artistInfo.providers ?? []).map(p => p.name).join(", ")
    property bool keysShown: false
    property string layoutStatus: ""
    property bool layoutStatusError: false
    // the file read for an import, waiting for the confirm dialog
    property string pendingLayout: ""

    function setStatus(text, error) {
        layoutStatus = text;
        layoutStatusError = error;
    }

    function exportLayout(path) {
        exportFile.path = path;
        exportFile.setText(UiConfig.exportLayout());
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
        title: I18n.tr("Artists", "navigation destination")

        SettingsToggleRow {
            text: I18n.tr("Look up artist info online", "general setting")
            keywords: "biography image"
            description: SettingsService.artistInfoKnown ? I18n.tr("Sends artist names to %1 for images and biographies.", "general setting description, %1 lists online services").arg(root.onlineServices) : PlayerService.unavailableText
            enabled: SettingsService.artistInfoKnown
            checked: SettingsService.settings.artistInfoOnline
            onToggled: value => SettingsService.setSetting("artistInfoOnline", value)
        }

        SettingsRow {
            visible: root.keyProviders.length > 0
            unavailableReason: SettingsService.artistInfoKnown ? "" : PlayerService.unavailableText
            enabled: SettingsService.settings.artistInfoOnline
            title: I18n.tr("API keys", "general setting: keys for online artist info services")
            keywords: "fanart"
            subtitle: I18n.tr("Required by some services.", "general setting description")
            clickable: true
            Accessible.checkable: true
            Accessible.checked: root.keysShown
            onClicked: root.keysShown = !root.keysShown

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                name: root.keysShown ? "expand_less" : "expand_more"
                size: Theme.iconSize
                color: Theme.surfaceVariantText
            }
        }

        Repeater {
            model: root.keysShown ? root.keyProviders : []

            SettingsFieldRow {
                id: keyRow
                required property var modelData
                width: parent?.width ?? 0
                enabled: SettingsService.settings.artistInfoOnline
                title: modelData.name
                subtitle: modelData.hasKey ? I18n.tr("Key stored in the system keyring", "artist info API key state") : I18n.tr("No key set", "artist info API key state")
                field.echoMode: TextInput.Password
                field.showPasswordToggle: true
                field.placeholderText: I18n.tr("API key", "API key field")
                onAccepted: {
                    if (field.text.trim() === "")
                        return;
                    SettingsService.setArtistInfoKey(modelData.id, field.text.trim());
                    field.text = "";
                }

                DActionButton {
                    visible: keyRow.modelData.hasKey
                    anchors.verticalCenter: parent?.verticalCenter
                    iconName: "delete"
                    tooltipText: I18n.tr("Remove key", "artist info API key action")
                    Accessible.name: tooltipText
                    onClicked: SettingsService.setArtistInfoKey(keyRow.modelData.id, "")
                }
            }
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
            subtitle: I18n.tr("Now playing, pages, rows and menus, home and navigation in one file.", "general setting description")

            body: Column {
                width: parent.width
                spacing: Theme.spacingS

                Row {
                    spacing: Theme.spacingS

                    DButton {
                        text: I18n.tr("Export…", "button that saves a file to export")
                        iconName: "save"
                        backgroundColor: Theme.secondaryContainer
                        textColor: Theme.onSecondaryContainer
                        onClicked: exportPicker.open()
                    }

                    DButton {
                        text: I18n.tr("Import…", "button that opens a file to import")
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

    SettingsSection {
        SettingsCard {
            title: I18n.tr("Keyboard shortcuts", "general settings section label")
            keywords: "keybinds hotkeys keys"

            Repeater {
                model: ["searchPage", "searchAll"]

                SettingsRow {
                    id: shortcutRow
                    required property string modelData
                    // why the last combination was refused; cleared by the next try
                    property string problem: ""
                    title: UiConfig.shortcutLabel(modelData)
                    keywords: UiConfig.shortcut(modelData)
                    subtitle: problem
                    subtitleColor: Theme.error

                    DKeySequenceField {
                        id: keyField
                        anchors.verticalCenter: parent.verticalCenter
                        sequence: UiConfig.shortcut(shortcutRow.modelData)
                        Accessible.description: shortcutRow.title
                        onCaptured: sequence => {
                            shortcutRow.problem = UiConfig.setShortcut(shortcutRow.modelData, sequence);
                            if (shortcutRow.problem !== "")
                                keyField.shake();
                        }
                    }

                    DActionButton {
                        anchors.verticalCenter: parent.verticalCenter
                        iconName: "restart_alt"
                        visible: UiConfig.shortcut(shortcutRow.modelData) !== UiConfig.shortcutDefaults[shortcutRow.modelData]
                        tooltipText: I18n.tr("Reset to %1", "keyboard shortcut reset button, %1 is the default combination").arg(UiConfig.shortcutDefaults[shortcutRow.modelData])
                        Accessible.name: tooltipText
                        onClicked: shortcutRow.problem = UiConfig.setShortcut(shortcutRow.modelData, UiConfig.shortcutDefaults[shortcutRow.modelData])
                    }
                }
            }

            // the fixed keys; MainWindow.qml's Shortcuts are the source of truth
            FixedKeyRow {
                title: I18n.tr("Play or pause", "fixed keyboard shortcut")
                keys: ["Space", "Ctrl+Space"]
            }
            FixedKeyRow {
                title: I18n.tr("Seek 5 seconds", "fixed keyboard shortcut")
                keys: ["Left", "Right"]
            }
            FixedKeyRow {
                title: I18n.tr("Previous or next track", "fixed keyboard shortcut")
                keys: ["Ctrl+Left", "Ctrl+Right"]
            }
            FixedKeyRow {
                title: I18n.tr("Open or close full view", "fixed keyboard shortcut")
                keys: ["F"]
            }
            FixedKeyRow {
                title: I18n.tr("Back or forward", "fixed keyboard shortcut")
                keys: ["Alt+Left", "Alt+Right"]
            }
            FixedKeyRow {
                title: I18n.tr("Settings", "fixed keyboard shortcut")
                keys: ["Ctrl+,"]
            }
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

    // keycaps sit at the row's end and move under the title when both don't fit
    component FixedKeyRow: SettingsRow {
        id: fixedRow
        property var keys: []
        readonly property bool stacked: width < SettingsMetrics.rowPaddingH * 2 + titleMetrics.width + keysRow.implicitWidth + SettingsMetrics.rowContentSpacing
        keywords: "keyboard shortcut key " + keys.join(" ")
        Accessible.name: title + ": " + keys.join(", ")

        TextMetrics {
            id: titleMetrics
            text: fixedRow.title
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
        }

        // as tall as the shortcut fields above, so every row of the card has one height
        Row {
            id: keysRow
            anchors.verticalCenter: parent.verticalCenter
            height: Theme.buttonHeightS
            spacing: Theme.spacingXS
            visible: !fixedRow.stacked
            Repeater {
                model: fixedRow.keys
                DKeycap {
                    required property string modelData
                    anchors.verticalCenter: parent?.verticalCenter
                    text: modelData
                }
            }
        }

        body: Flow {
            width: parent.width
            spacing: Theme.spacingXS
            visible: fixedRow.stacked
            Repeater {
                model: fixedRow.keys
                DKeycap {
                    required property string modelData
                    text: modelData
                }
            }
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

    OnDemand {
        id: importDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Replace the layout?", "layout import confirmation title")
            supportingText: I18n.tr("Replaces all customization with the file's layout.", "layout import confirmation")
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
            supportingText: I18n.tr("Resets now playing, pages, rows and menus, home and navigation. Custom pages are kept.", "reset all customization confirmation")
            confirmText: I18n.tr("Reset", "button that restores the defaults")
            onConfirmed: {
                UiConfig.resetAll();
                root.setStatus("", false);
            }
        }
    }
}
