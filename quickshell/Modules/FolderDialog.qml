pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Moves a playlist into a folder: one that exists, or a new one by its name.
WindowDialog {
    id: root

    readonly property string playlistId: Router.folderPick
    readonly property var choices: PlaylistService.folders.filter(f => f.id !== PlaylistService.folderOfPlaylist[playlistId])
    readonly property bool valid: field.text.trim() !== ""

    function close() {
        Router.folderPick = "";
    }

    function create() {
        if (!valid)
            return;
        const id = playlistId;
        const was = PlaylistService.folderOfPlaylist[id] ?? "";
        PlaylistService.createFolder(field.text.trim(), id, folder => Router.offerMoveUndo(id, folder.name, was));
        close();
    }

    opened: playlistId !== ""
    title: I18n.tr("Move to folder", "dialog title")
    acceptEnabled: valid
    onAccepted: create()
    onRejected: close()
    onOpenedChanged: {
        if (!opened)
            return;
        field.text = "";
        // with nothing to pick, the name is all there is to give
        if (choices.length === 0)
            Qt.callLater(() => field.forceActiveFocus());
    }

    Column {
        width: parent.width
        spacing: Theme.groupedListGap
        visible: root.choices.length > 0

        Repeater {
            model: root.opened ? root.choices : []

            DListItem {
                id: row
                required property var modelData
                required property int index
                width: parent.width
                firstInGroup: index === 0
                lastInGroup: index === root.choices.length - 1
                Accessible.name: modelData.name
                onClicked: {
                    Router.moveToFolder(root.playlistId, modelData.id);
                    root.close();
                }

                DIcon {
                    id: icon
                    anchors.left: parent.left
                    anchors.leftMargin: Theme.spacingL
                    anchors.verticalCenter: parent.verticalCenter
                    name: "folder"
                    size: Theme.iconSize
                    color: row.contentColor
                }

                StyledText {
                    anchors.left: icon.right
                    anchors.leftMargin: Theme.spacingL
                    anchors.right: parent.right
                    anchors.rightMargin: Theme.spacingL
                    anchors.verticalCenter: parent.verticalCenter
                    text: row.modelData.name
                    font.pixelSize: Theme.fontSizeMedium
                    color: row.contentColor
                    elide: Text.ElideRight
                    horizontalAlignment: Text.AlignLeft
                }
            }
        }
    }

    DTextField {
        id: field
        width: parent.width
        outlined: true
        labelText: I18n.tr("New folder", "field for the name of a new folder")
        maximumLength: 60
        onAccepted: root.create()
    }

    actions: [
        DButton {
            text: I18n.tr("Cancel", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.close()
        },
        DButton {
            text: I18n.tr("Create and move", "button that makes a folder and moves the playlist into it")
            enabled: root.valid
            onClicked: root.create()
        }
    ]
}
