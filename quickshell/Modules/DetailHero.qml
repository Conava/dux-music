import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// The top of a detail page: the cover, then an eyebrow, the title and the page's own lines below them.
Item {
    id: root

    property string eyebrow: ""
    property string title: ""
    // the page's data is on its way: until the title is known the text column is a stand-in for it
    property bool waiting: false
    readonly property bool pending: waiting && title === ""
    // the stand-in's width as a share of the text column's
    readonly property real standInShare: 0.5
    // the art; it fills a square of coverSize
    property alias cover: coverBox.data
    default property alias details: detailColumn.data
    // the card form: the cover on top at the full width
    property bool card: false
    // the card form's cover gives up height down to a minimum so the details fit; 0 for no limit
    property real maxHeight: 0
    readonly property real spacing: Theme.spacingXL
    // the text column needs this much beside the cover (the Shuffle button is the widest line); under it the text goes below
    readonly property real minTextWidth: 220
    readonly property real besideCover: width - Math.min(PlayerMetrics.detailArtSize, width / 3) - spacing
    readonly property bool stacked: card || besideCover < minTextWidth
    readonly property real coverSize: card ? Math.min(width, maxHeight > 0 ? Math.max(PlayerMetrics.detailCardMinArtSize, maxHeight - spacing - detailColumn.height) : width) : Math.min(PlayerMetrics.detailArtSize, stacked ? width : width / 3)

    width: parent?.width ?? 0
    implicitHeight: stacked ? coverBox.height + spacing + detailColumn.height : Math.max(coverBox.height, detailColumn.height)

    Item {
        id: coverBox
        anchors.left: parent.left
        anchors.leftMargin: root.card ? (root.width - width) / 2 : 0
        width: root.coverSize
        height: width
    }

    Column {
        id: detailColumn
        anchors.left: root.stacked ? parent.left : coverBox.right
        anchors.leftMargin: root.stacked ? 0 : root.spacing
        width: root.stacked ? root.width : root.width - coverBox.width - root.spacing
        // centered on the cover while it fits; a taller column grows downwards, never past the page's top
        y: root.stacked ? coverBox.height + root.spacing : Math.max(0, (coverBox.height - height) / 2)
        spacing: Theme.spacingS
        // the text comes in once the title is known
        opacity: root.pending ? 0 : 1

        Behavior on opacity {
            enabled: Theme.animationsEnabled
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }

        StyledText {
            width: parent.width
            text: root.eyebrow
            horizontalAlignment: Text.AlignLeft
            font.pixelSize: Theme.fontSizeSmall
            font.weight: Theme.fontWeightMedium
            color: Theme.primary
        }

        StyledText {
            id: titleText
            width: parent.width
            text: root.title
            font.pixelSize: Theme.fontSizeDisplay
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            wrapMode: Text.WordWrap
            horizontalAlignment: Text.AlignLeft
        }
    }

    // stands where the title will, at its height, and leaves as the text comes in
    Item {
        x: detailColumn.x
        y: detailColumn.y + titleText.y
        width: detailColumn.width
        height: titleText.height
        opacity: root.pending ? 1 : 0
        visible: opacity > 0

        Behavior on opacity {
            enabled: Theme.animationsEnabled
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }

        SkeletonBlock {
            anchors.verticalCenter: parent.verticalCenter
            width: parent.width * root.standInShare
            height: Theme.fontSizeDisplay
        }
    }
}
