import QtQuick
import qs.Common
import qs.DCommon.Widgets

DFlickable {
    id: root

    default property alias content: column.data
    property alias spacing: column.spacing
    property real contentMaxWidth: SettingsMetrics.contentMaxWidth
    property alias bottomPadding: column.bottomPadding

    // the view reaches this far past the column on both sides, so a focus ring at the column's edge isn't clipped; whole pixels, or the content blurs
    readonly property real ringRoom: Math.ceil(Theme.focusRingOffset + Theme.focusRingWidth)

    anchors.fill: parent
    anchors.leftMargin: -ringRoom
    anchors.rightMargin: -ringRoom
    clip: true
    contentHeight: column.height + Theme.spacingXL
    contentWidth: width

    Column {
        id: column
        topPadding: Theme.spacingXS
        width: Math.min(root.contentMaxWidth, parent.width - root.ringRoom * 2)
        bottomPadding: SettingsMetrics.pagePaddingV
        anchors.horizontalCenter: parent.horizontalCenter
        spacing: Theme.spacingL
    }
}
