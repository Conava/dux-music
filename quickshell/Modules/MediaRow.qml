pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// A list row for an album, artist, playlist or genre; tracks use TrackRow. Its end, hover buttons and menus are
// the type's (Settings → Pages → Buttons and menus).
DListItem {
    id: root

    property string kind: "album"
    required property var item
    property var lines: []
    // the shelf or page it is shown on, which a play or the page opened from it is recorded under
    property string shelfId: ""
    property bool compact: false
    // a settings preview: the row, its buttons and menus look live and change nothing
    property bool preview: false
    // the end of the info line says why the app suggests the item
    property bool explained: false
    readonly property string info: Phrases.joinAll([UiConfig.infoText(item, lines), explained ? Phrases.suggestionReason(item?.suggestion) : ""])

    implicitHeight: compact ? PlayerMetrics.listRowHeight : PlayerMetrics.listRowTwoLineHeight
    surfaceColor: PlayerMetrics.listRowColor
    Accessible.name: Phrases.named(Phrases.named(item?.title ?? item?.name ?? "", Phrases.coverKind(art.coverKind)), info)
    // stays highlighted while its menu is open
    isHovered: hovered || menu.opened
    onClicked: {
        if (!preview)
            Router.openItem(kind, item, shelfId);
    }
    onContextMenuRequested: (x, y) => menu.open(root, x, y)
    Keys.onPressed: event => {
        if (event.key !== Qt.Key_Menu)
            return;
        menu.open(trailing.moreButton ?? root);
        event.accepted = true;
    }

    // the pointer resting here fetches the page behind it ahead
    Timer {
        interval: PlayerMetrics.prefetchDwell
        running: root.hovered && !root.preview && root.kind !== "track" && root.kind !== "genre"
        onTriggered: OnlineCatalogService.prefetchPage(root.kind, root.item)
    }

    MediaMenu {
        id: menu
        preview: root.preview
        kind: root.kind
        item: root.item
        shelfId: root.shelfId
    }

    MediaArt {
        id: art
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingL
        anchors.verticalCenter: parent.verticalCenter
        width: root.compact ? Theme.iconSize : PlayerMetrics.rowArtSize
        height: width
        stack: "end"
        kind: root.kind
        item: root.item
        radius: root.compact ? Theme.cornerRadiusXS : Theme.cornerRadiusS
    }

    Column {
        anchors.left: art.right
        anchors.leftMargin: Theme.spacingL
        anchors.right: trailing.left
        anchors.rightMargin: Theme.spacingM
        anchors.verticalCenter: parent.verticalCenter
        spacing: Theme.spacingXXS

        StyledText {
            id: titleText
            width: parent.width - aiBadge.room
            text: root.compact && root.info !== "" ? Phrases.join(root.item?.title ?? root.item?.name ?? "", root.info) : root.item?.title ?? root.item?.name ?? ""
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: root.contentColor
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignLeft

            AIBadge {
                id: aiBadge
                after: titleText
                x: trail
                anchors.verticalCenter: parent.verticalCenter
                kind: root.kind === "artist" ? "artist" : "track"
                libraryId: root.item?.library ?? ""
                itemId: root.kind === "track" || root.kind === "artist" ? root.item?.id ?? "" : ""
                artistId: root.item?.artistId ?? ""
                albumId: root.item?.albumId ?? ""
            }
        }

        StyledText {
            width: parent.width
            visible: !root.compact && root.info !== ""
            text: root.info
            font.pixelSize: Theme.fontSizeSmall
            color: root.supportingContentColor
            elide: Text.ElideRight
            wrapMode: Text.NoWrap
            horizontalAlignment: Text.AlignLeft
        }
    }

    RowEnd {
        id: trailing
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingS
        anchors.verticalCenter: parent.verticalCenter
        actions: menu
        item: root.item
        hovering: root.hovered || pointerInside || menu.opened
        textColor: root.supportingContentColor
    }

    Loader {
        anchors.fill: parent
        active: root.kind === "playlist" && PlaylistService.folders.length > 0 && root.item?.live !== true && !root.preview

        sourceComponent: PlaylistDrag {
            playlist: root.item
        }
    }

    // tracks dragged onto a playlist are added to it
    TrackDropArea {
        enabled: root.kind === "playlist" && !root.preview
        onDropped: PlayerService.reportSkipped(PlayerService.addToPlaylist(root.item.id, Router.dragTracks))
    }
}
