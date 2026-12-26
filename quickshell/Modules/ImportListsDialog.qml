pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Which playlists of an import file to take.
WindowDialog {
    id: root

    property var lists: []
    // list position -> true: not taken
    property var skipped: ({})
    readonly property var chosen: lists.map((l, i) => i).filter(i => !skipped[i])
    // closed with Match songs, so the job stays
    property bool matching: false

    function match() {
        if (chosen.length === 0)
            return;
        matching = true;
        ImportService.start(chosen);
        opened = false;
        Router.go("import");
    }

    function ask() {
        lists = ImportService.job.lists ?? [];
        skipped = {};
        matching = false;
        opened = true;
    }

    function cancel() {
        opened = false;
        ImportService.cancel();
    }

    title: I18n.tr("Playlists to import", "dialog title")
    acceptEnabled: chosen.length > 0
    onAccepted: match()
    onRejected: cancel()

    Column {
        width: parent.width
        spacing: Theme.groupedListGap

        Repeater {
            model: root.lists

            DListItem {
                id: row
                required property var modelData
                required property int index
                readonly property bool taken: !root.skipped[index]
                width: parent.width
                implicitHeight: Theme.listItemTwoLineHeight
                firstInGroup: index === 0
                lastInGroup: index === root.lists.length - 1
                Accessible.role: Accessible.CheckBox
                Accessible.name: modelData.name
                Accessible.checked: taken
                onClicked: root.skipped = Object.assign({}, root.skipped, {
                    [index]: taken
                })

                DIcon {
                    id: box
                    anchors.left: parent.left
                    anchors.leftMargin: Theme.spacingL
                    anchors.verticalCenter: parent.verticalCenter
                    name: row.taken ? "check_box" : "check_box_outline_blank"
                    filled: row.taken
                    size: Theme.iconSize
                    color: row.taken ? Theme.primary : row.contentColor
                }

                Column {
                    anchors.left: box.right
                    anchors.leftMargin: Theme.spacingL
                    anchors.right: parent.right
                    anchors.rightMargin: Theme.spacingL
                    anchors.verticalCenter: parent.verticalCenter
                    spacing: Theme.spacingXXS

                    StyledText {
                        width: parent.width
                        text: row.modelData.name
                        font.pixelSize: Theme.fontSizeMedium
                        color: row.contentColor
                        elide: Text.ElideRight
                        wrapMode: Text.NoWrap
                        horizontalAlignment: Text.AlignLeft
                    }

                    StyledText {
                        width: parent.width
                        text: row.modelData.songs === 1 ? I18n.tr("1 song", "how many songs a playlist of an import file holds") : I18n.tr("%1 songs", "how many songs a playlist of an import file holds").arg(row.modelData.songs)
                        font.pixelSize: Theme.fontSizeSmall
                        color: row.supportingContentColor
                        horizontalAlignment: Text.AlignLeft
                    }
                }
            }
        }
    }

    actions: [
        DButton {
            text: I18n.tr("Cancel", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.cancel()
        },
        DButton {
            text: I18n.tr("Match songs", "button that looks the songs of an import up")
            enabled: root.chosen.length > 0
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.match()
        }
    ]
}
