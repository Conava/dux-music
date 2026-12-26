pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Common/Format.js" as Format
import "../Services/Catalog.js" as Catalog

// The queue as the mini player shows it: one row per entry, a click plays it. Editing stays with the main window.
Item {
    id: root

    // the queue's ids as the list has them
    property var shown: []
    // the current entry the list last followed
    property var followed: null
    readonly property var currentQid: PlayerService.queue[PlayerService.queueIndex]?.qid ?? null
    readonly property var queue: PlayerService.queue

    function sync() {
        const want = queue.map(e => e.qid);
        const edit = Catalog.diff(shown, want);
        shown = want;
        Catalog.applyDiff(rows, edit);
    }

    // a new current entry is centred, unless the list was scrolled away from the one before
    function follow() {
        const before = shown.indexOf(followed);
        followed = currentQid;
        if (before >= 0) {
            list.forceLayout();
            const row = list.itemAtIndex(before);
            if (!row || row.y + row.height <= list.contentY || row.y >= list.contentY + list.height)
                return;
        }
        const at = shown.indexOf(currentQid);
        if (at >= 0)
            list.positionViewAtIndex(at, ListView.Center);
    }

    onQueueChanged: sync()
    // later, when the queue has been taken over too
    onCurrentQidChanged: Qt.callLater(follow)
    Component.onCompleted: {
        sync();
        Qt.callLater(follow);
    }

    ListModel {
        id: rows
    }

    DListView {
        id: list
        objectName: "miniQueueList"
        anchors.fill: parent
        anchors.leftMargin: Theme.spacingS
        anchors.rightMargin: Theme.spacingS
        anchors.bottomMargin: Theme.spacingS
        clip: true
        spacing: Theme.spacingXXS
        // closing the panel would cut off rows still being built
        cacheBuffer: 0
        model: rows

        delegate: DListItem {
            id: entry
            required property int index
            required property var qid
            readonly property var track: PlayerService.track(PlayerService.queueItem(qid))
            readonly property bool blocked: BlockService.songBlocked(track)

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
            Accessible.description: blocked ? I18n.tr("Blocked", "state of a blocked song") : ""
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
                opacity: entry.blocked && !entry.isSelected ? Theme.disabledOpacity : 1

                StyledText {
                    objectName: "miniQueueTitle"
                    width: parent.width - blockMark.room
                    text: entry.track?.title ?? ""
                    font.pixelSize: Theme.fontSizeMedium
                    font.weight: Theme.fontWeightMedium
                    color: entry.contentColor
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                    horizontalAlignment: Text.AlignLeft

                    BlockMark {
                        id: blockMark
                        objectName: "miniBlockMark"
                        anchors.left: parent.right
                        anchors.verticalCenter: parent.verticalCenter
                        shown: entry.blocked
                        color: entry.supportingContentColor
                    }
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
        visible: rows.count === 0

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
