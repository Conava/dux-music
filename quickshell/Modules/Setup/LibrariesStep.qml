pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import qs.Services
import qs.Modules
import qs.Modules.Settings
import qs.DCommon.Widgets
import qs.Widgets

// Adds and lists the music libraries. The kind cards stay on top, so the next library is one click away.
SetupStep {
    id: root

    function focusFirst(): void {
        cards.focusFirst();
    }

    function remove(library): void {
        const text = library.kind !== "local" ? I18n.tr("The server and its saved password are removed from Dux Music. Nothing is deleted on the server.", "remove server library confirmation") : I18n.tr("Removes the folders and the favorites and ratings of their tracks. No files are deleted.", "remove local library confirmation");
        Router.confirm(I18n.tr("Remove \"%1\"?", "remove library confirmation title").arg(library.name), text, I18n.tr("Remove", "button that removes an item"), () => PlayerService.removeLibrary(library.id));
    }

    LibraryKindCards {
        id: cards
        onChosen: choice => dialog.add(choice.kind)
    }

    // for someone who has been here before, while there is nothing to replace
    DButton {
        objectName: "setupRestore"
        anchors.horizontalCenter: parent.horizontalCenter
        visible: PlayerService.libraries.length === 0
        enabled: !BackupService.busy
        text: I18n.tr("Restore backup", "button on the first setup step, brings back the data of a backup file")
        backgroundColor: "transparent"
        textColor: Theme.primary
        onClicked: opener.open()
    }

    // the Settings card shows a file that can't be read; here nothing else would
    StyledText {
        width: parent.width
        visible: BackupService.failed && BackupService.message !== ""
        text: BackupService.message
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.error
        wrapMode: Text.WordWrap
        horizontalAlignment: Text.AlignHCenter
    }

    SettingsGroup {
        id: list
        objectName: "libraryList"
        visible: PlayerService.libraries.length > 0
        add: DListMotion.Add {}

        Repeater {
            model: PlayerService.libraries

            SettingsRow {
                id: row
                required property var modelData
                readonly property bool remote: PlayerService.isRemote(modelData.id)

                objectName: "libraryRow-" + modelData.id
                title: modelData.name
                subtitle: Phrases.libraryLine(modelData)
                searchable: false

                leading: Rectangle {
                    width: Theme.iconButtonSize
                    height: Theme.iconButtonSize
                    radius: Theme.fullRadius(width, height)
                    anchors.verticalCenter: parent.verticalCenter
                    color: row.remote ? Theme.tertiaryContainer : Theme.secondaryContainer

                    DBrandIcon {
                        anchors.centerIn: parent
                        name: UiConfig.entryIcon({
                            "kind": "library",
                            "target": row.modelData.id
                        })
                        brand: row.modelData.kind ?? ""
                        size: Theme.iconSizeMedium
                        color: row.remote ? Theme.onTertiaryContainer : Theme.onSecondaryContainer
                    }
                }

                body: StyledText {
                    width: parent.width
                    visible: text !== ""
                    text: Phrases.libraryStatus(row.modelData)
                    font.pixelSize: Theme.fontSizeSmall
                    color: row.modelData.scanning ? Theme.primary : Theme.error
                    wrapMode: Text.WordWrap
                    horizontalAlignment: Text.AlignLeft
                }

                DActionButton {
                    objectName: "libraryRemove-" + row.modelData.id
                    anchors.verticalCenter: parent.verticalCenter
                    iconName: "close"
                    tooltipText: I18n.tr("Remove", "button that removes an item")
                    Accessible.name: Phrases.named(tooltipText, row.modelData.name)
                    onClicked: root.remove(row.modelData)
                }
            }
        }
    }

    PathPicker {
        id: opener
        parentModal: root.QsWindow.window
        browserTitle: I18n.tr("Restore backup", "file picker title")
        bucket: "backup"
        filters: ["*.dmbackup"]
        onFileSelected: path => BackupService.inspect(path, info => (restoreDialog.get() as RestoreDialog).ask(path, info.parts))
    }

    OnDemand {
        id: restoreDialog

        RestoreDialog {
            host: root
        }
    }

    LibraryDialog {
        id: dialog
        host: root
        offerPages: false
    }
}
