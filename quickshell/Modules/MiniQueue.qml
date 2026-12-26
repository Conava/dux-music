pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Common/Format.js" as Format

// The queue as the mini player shows it: one row per entry, a click plays it. Editing stays with the main window.
Item {
    id: root

    function showCurrent() {
        if (PlayerService.queueIndex >= 0 && PlayerService.queueIndex < list.count)
            list.positionViewAtIndex(PlayerService.queueIndex, ListView.Center);
    }

    Component.onCompleted: Qt.callLater(showCurrent)

    readonly property int current: PlayerService.queueIndex
    onCurrentChanged: Qt.callLater(showCurrent)

    DListView {
        id: list
        objectName: "miniQueueList"
        anchors.fill: parent
        anchors.leftMargin: Theme.spacingS
        anchors.rightMargin: Theme.spacingS
        anchors.bottomMargin: Theme.spacingS
        clip: true
        spacing: Theme.spacingXXS
        // a count, so a change of the queue keeps the scroll position
        model: PlayerService.queue.length

        delegate: DListItem {
            id: entry
            required property int index
            readonly property var track: PlayerService.track(PlayerService.queueItem(PlayerService.queue[index]?.qid))

            width: list.width
            implicitHeight: PlayerMetrics.listRowTwoLineHeight
            surfaceColor: "transparent"
            isSelected: index === PlayerService.queueIndex
            radius: Theme.cornerRadiusM
            topLeftRadius: radius
            topRightRadius: radius
            bottomLeftRadius: radius
            bottomRightRadius: radius
            Accessible.name: Phrases.named(track?.title ?? "", track?.artist ?? "")
            onClicked: PlayerService.queueJump(index)

            AlbumArt {
                id: cover
                anchors.left: parent.left
                anchors.leftMargin: Theme.spacingS
                anchors.verticalCenter: parent.verticalCenter
                width: PlayerMetrics.rowArtSize
                height: width
                radius: Theme.cornerRadiusS
                item: entry.track
            }

            Column {
                anchors.left: cover.right
                anchors.leftMargin: Theme.spacingM
                anchors.right: length.left
                anchors.rightMargin: Theme.spacingM
                anchors.verticalCenter: parent.verticalCenter

                StyledText {
                    width: parent.width
                    text: entry.track?.title ?? ""
                    font.pixelSize: Theme.fontSizeMedium
                    font.weight: Theme.fontWeightMedium
                    color: entry.contentColor
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                    horizontalAlignment: Text.AlignLeft
                }

                StyledText {
                    width: parent.width
                    text: entry.track?.artist ?? ""
                    font.pixelSize: Theme.fontSizeSmall
                    color: entry.supportingContentColor
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                    horizontalAlignment: Text.AlignLeft
                }
            }

            StyledText {
                id: length
                anchors.right: parent.right
                anchors.rightMargin: Theme.spacingM
                anchors.verticalCenter: parent.verticalCenter
                text: entry.track?.duration > 0 ? Format.duration(entry.track.duration) : ""
                font.pixelSize: Theme.fontSizeSmall
                color: entry.supportingContentColor
                wrapMode: Text.NoWrap
            }
        }
    }

    Column {
        anchors.centerIn: parent
        width: parent.width - Theme.spacingL * 2
        spacing: Theme.spacingS
        visible: list.count === 0

        DIcon {
            anchors.horizontalCenter: parent.horizontalCenter
            name: "queue_music"
            size: Theme.iconSize
            color: Theme.onSurfaceVariant
        }

        StyledText {
            width: parent.width
            text: I18n.tr("Queue is empty", "mini player queue with nothing in it")
            font.pixelSize: Theme.fontSizeMedium
            color: Theme.onSurfaceVariant
            horizontalAlignment: Text.AlignHCenter
            wrapMode: Text.WordWrap
        }
    }
}
