pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// A playlist folder as a grid tile with a mosaic of four covers, or with `row` as a list row. It opens on a click,
// takes a dragged playlist and offers rename and delete.
StyledButton {
    id: root

    required property var folder
    // the folder's playlists, as the page lists them
    required property var playlists
    property bool row: false
    property bool firstInGroup: true
    property bool lastInGroup: true
    readonly property string countText: playlists.length === 1 ? I18n.tr("1 playlist", "how many playlists a folder holds") : I18n.tr("%1 playlists", "how many playlists a folder holds").arg(playlists.length)
    readonly property real artSize: row ? PlayerMetrics.rowArtSize : width - PlayerMetrics.tileInset * 2

    implicitHeight: row ? PlayerMetrics.listRowTwoLineHeight : width + PlayerMetrics.gridCaptionHeight
    topInset: row ? 0 : PlayerMetrics.tileStackRoom
    radius: row ? Theme.groupedListInnerRadius : Theme.cornerRadiusL
    topLeftRadius: row && firstInGroup ? Theme.groupedListOuterRadius : radius
    topRightRadius: topLeftRadius
    bottomLeftRadius: row && lastInGroup ? Theme.groupedListOuterRadius : radius
    bottomRightRadius: bottomLeftRadius
    color: row ? PlayerMetrics.listRowColor : "transparent"
    Accessible.name: Phrases.named(I18n.tr("Folder %1", "a playlist folder, %1 is its name").arg(folder.name), countText)

    onClicked: Router.go("playlistFolder", folder.id)

    function openMenu(anchor, x, y) {
        menu.open(anchor, x, y);
    }

    function run(id) {
        const at = folder;
        if (id === "rename")
            Router.prompt(I18n.tr("Rename folder", "folder menu action"), at.name, I18n.tr("Rename", "dialog confirm button"), name => PlaylistService.renameFolder(at.id, name));
        else
            Router.confirm(I18n.tr("Delete %1?", "title of the question before deleting a playlist folder, %1 is its name").arg(at.name), I18n.tr("Playlists in this folder are not deleted.", "what deleting a playlist folder leaves"), I18n.tr("Delete folder", "button that deletes a playlist folder"), () => PlaylistService.deleteFolder(at.id));
    }

    StateLayer {
        anchors.margins: feedback.inset
        anchors.topMargin: root.topInset + feedback.inset
        control: root
        stateColor: Theme.onSurface
        hovered: root.hovered || menu.opened || drop.containsDrag
    }

    DPressFeedback {
        id: feedback
        control: root
    }

    TapHandler {
        acceptedButtons: Qt.RightButton
        onTapped: eventPoint => root.openMenu(root, eventPoint.position.x, eventPoint.position.y)
    }

    Keys.onPressed: event => {
        if (event.key === Qt.Key_Menu)
            root.openMenu(more);
        else if (event.key === Qt.Key_Delete || event.key === Qt.Key_Backspace)
            root.run("delete");
        else
            return;
        event.accepted = true;
    }

    Grid {
        id: mosaic
        x: root.row ? (I18n.isRtl ? root.width - width - Theme.spacingL : Theme.spacingL) : PlayerMetrics.tileInset + feedback.inset
        y: root.row ? (root.height - height) / 2 : PlayerMetrics.tileInset + PlayerMetrics.tileStackRoom + feedback.inset
        width: root.row ? root.artSize : root.artSize - feedback.inset * 2
        height: width
        columns: 2
        spacing: Theme.spacingXXS

        Repeater {
            model: 4

            Item {
                id: cell
                required property int index
                readonly property var playlist: root.playlists[index] ?? null
                width: (mosaic.width - mosaic.spacing) / 2
                height: width

                Rectangle {
                    anchors.fill: parent
                    visible: cell.playlist === null
                    radius: Theme.cornerRadiusXS
                    color: Theme.secondaryContainer
                }

                Loader {
                    anchors.fill: parent
                    active: cell.playlist !== null

                    sourceComponent: PlaylistCover {
                        playlist: cell.playlist
                        radius: Theme.cornerRadiusXS
                    }
                }
            }
        }
    }

    Column {
        x: root.row ? (I18n.isRtl ? more.width + Theme.spacingL : root.artSize + Theme.spacingL * 2) : PlayerMetrics.tileInset
        y: root.row ? (root.height - height) / 2 : PlayerMetrics.tileInset * 2 + PlayerMetrics.tileStackRoom + root.artSize
        width: root.row ? root.width - root.artSize - more.width - Theme.spacingL * 4 : root.artSize
        spacing: Theme.spacingXXS

        StyledText {
            width: parent.width
            text: root.folder.name
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignLeft
        }

        StyledText {
            width: parent.width
            text: root.countText
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.surfaceVariantText
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignLeft
        }
    }

    DIconButton {
        id: more
        anchors.right: parent.right
        anchors.rightMargin: root.row ? Theme.spacingS : PlayerMetrics.tileInset * 2
        anchors.top: root.row ? undefined : parent.top
        anchors.topMargin: PlayerMetrics.tileInset * 2 + PlayerMetrics.tileStackRoom
        anchors.verticalCenter: root.row ? parent.verticalCenter : undefined
        buttonSize: Theme.buttonHeightS
        variant: root.row ? "standard" : "tonal"
        iconName: "more_vert"
        opacity: root.row || root.hovered || root.visualFocus || visualFocus || menu.opened ? 1 : 0
        tooltipText: I18n.tr("More", "track row menu button")
        Accessible.name: I18n.tr("More for %1", "menu button of a playlist folder, %1 is its name").arg(root.folder.name)
        onClicked: root.openMenu(this)
    }

    DMenu {
        id: menu
        model: [
            {
                "id": "rename",
                "text": I18n.tr("Rename…", "folder menu action"),
                "icon": "edit"
            },
            {
                "id": "delete",
                "text": I18n.tr("Delete folder", "button that deletes a playlist folder"),
                "icon": "delete"
            }
        ]
        onTriggered: id => root.run(id)
    }

    DropArea {
        id: drop
        anchors.fill: parent
        anchors.topMargin: root.topInset
        keys: ["dmusic/playlist"]
        onDropped: Router.moveToFolder(Router.dragPlaylist, root.folder.id)

        Rectangle {
            anchors.fill: parent
            radius: root.radius
            color: "transparent"
            border.width: Theme.outlineWidthFocused
            border.color: Theme.primary
            visible: drop.containsDrag
        }
    }
}
