pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// Inside Flatpak the app can't grant itself a browser's profile folder: three steps walk through choosing the
// browser, granting read access with flatpak override (or Flatseal) and restarting. The folders come from the daemon,
// the same list it reads profiles from.
WindowDialog {
    id: root

    // [{browser, source, folders}] from the daemon
    property var installs: []
    property string choice: ""
    property int askTicket: 0
    readonly property var chosen: installs.find(i => key(i) === choice) ?? installs[0] ?? null
    readonly property var grants: (chosen?.folders ?? []).map(f => f + ":ro")
    readonly property var commandLines: chosen === null ? [] : ["flatpak override --user"].concat(grants.map(g => "--filesystem=" + g), [FilesService.flatpakId])
    readonly property string command: commandLines.join(" ")

    function key(install) {
        return install.browser + "\n" + install.source;
    }

    function label(install) {
        const name = Phrases.browserName(install.browser);
        switch (install.source) {
        case "flathub":
            return I18n.tr("%1 (Flathub)", "browser installed from Flathub, %1 is its name").arg(name);
        case "snap":
            return I18n.tr("%1 (Snap)", "browser installed as a Snap, %1 is its name").arg(name);
        }
        return name;
    }

    function show() {
        opened = true;
        const ticket = ++askTicket;
        const self = root;
        OnlineCatalogService.browserFolders(reply => {
            if (ticket === self.askTicket && !reply.error)
                self.installs = reply;
        });
    }

    title: I18n.tr("Sign in with a browser", "sign-in option and dialog that grant the Flatpak access to a browser profile")
    acceptEnabled: false
    onRejected: opened = false

    SettingsGroup {
        SettingsRow {
            title: I18n.tr("Choose the browser", "browser sign-in guide step")
            searchable: false

            leading: SignInBadge {
                letter: (1).toLocaleString(I18n.locale, "f", 0)
            }

            DDropdown {
                id: browserDropdown
                anchors.verticalCenter: parent.verticalCenter
                dropdownWidth: SettingsMetrics.dropdownWidth
                options: root.installs.map(i => root.label(i))
                optionValues: root.installs.map(i => root.key(i))
                onValueChanged: value => root.choice = value
            }

            Binding {
                target: browserDropdown
                property: "currentValue"
                value: root.chosen === null ? "" : root.key(root.chosen)
            }
        }

        SettingsRow {
            title: I18n.tr("Run this in a terminal", "browser sign-in guide step")
            searchable: false

            leading: SignInBadge {
                letter: (2).toLocaleString(I18n.locale, "f", 0)
            }

            body: Column {
                width: parent.width
                spacing: Theme.spacingS

                Rectangle {
                    width: parent.width
                    height: commandText.implicitHeight + Theme.spacingM * 2
                    radius: Theme.cornerRadiusS
                    color: Theme.surfaceContainerHighest

                    // one argument per line with shell continuations, so a line only breaks between arguments
                    StyledText {
                        id: commandText
                        x: Theme.spacingM
                        y: Theme.spacingM
                        width: parent.width - Theme.spacingM * 2
                        isMonospace: true
                        text: root.commandLines.join(" \\\n    ")
                        font.pixelSize: Theme.fontSizeSmall
                        color: Theme.onSurface
                        wrapMode: Text.Wrap
                        Accessible.name: root.command
                    }
                }

                DButton {
                    text: I18n.tr("Copy", "copy a config snippet")
                    iconName: "content_copy"
                    variant: "tonal"
                    enabled: root.command !== ""
                    onClicked: {
                        Quickshell.clipboardText = root.command;
                        Router.notify(I18n.tr("Copied", "toast after text was copied to the clipboard"));
                    }
                }

                StyledText {
                    width: parent.width
                    text: I18n.tr("Or add these in Flatseal:", "browser sign-in guide, followed by the folders to grant")
                    font.pixelSize: Theme.fontSizeSmall
                    color: Theme.surfaceVariantText
                    wrapMode: Text.Wrap
                }

                StyledText {
                    width: parent.width
                    isMonospace: true
                    text: root.grants.join("\n")
                    font.pixelSize: Theme.fontSizeSmall
                    color: Theme.surfaceVariantText
                    wrapMode: Text.Wrap
                }
            }
        }

        SettingsRow {
            title: I18n.tr("Restart Dux Music", "browser sign-in guide step")
            subtitle: I18n.tr("Access applies after a full restart.", "browser sign-in guide")
            searchable: false

            leading: SignInBadge {
                letter: (3).toLocaleString(I18n.locale, "f", 0)
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Quit", "browser sign-in guide button that quits the app and its player")
                variant: "tonal"
                onClicked: Router.quitPlayer()
            }
        }
    }

    actions: [
        DButton {
            text: I18n.tr("Close", "dialog dismiss button")
            variant: "text"
            onClicked: root.opened = false
        }
    ]
}
