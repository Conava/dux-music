pragma ComponentBehavior: Bound

import QtQuick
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

    function show() {
        opened = true;
        const ticket = ++askTicket;
        const self = root;
        OnlineCatalogService.browserFolders(reply => {
            if (ticket === self.askTicket && !reply.error)
                self.installs = reply;
        });
    }

    title: I18n.tr("Share a browser's login", "sign-in option that copies the session of a browser profile")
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
                options: root.installs.map(i => Phrases.browserInstall(i.browser, i.source))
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

                CommandBox {
                    command: root.command
                    words: root.commandLines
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
