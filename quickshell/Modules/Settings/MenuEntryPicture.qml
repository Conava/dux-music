import QtQuick
import qs.Common
import qs.DCommon.Widgets

// One row of a menu as the settings page draws it: the action's icon and name, or a divider.
Item {
    id: root

    property string itemType: ""
    // an action's id, or "divider"
    property string action: ""
    readonly property bool divider: action === "divider"
    // the name shown, empty for a divider
    readonly property string label: divider ? "" : UiConfig.actionLabel(itemType, action)

    width: parent?.width ?? 0
    height: divider ? Theme.spacingXS * 2 + Theme.dividerWidth : Theme.buttonHeightXS

    Rectangle {
        anchors.verticalCenter: parent.verticalCenter
        width: parent.width
        height: Theme.dividerWidth
        visible: root.divider
        color: Theme.outlineVariant
    }

    DIcon {
        id: icon
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingM
        anchors.verticalCenter: parent.verticalCenter
        visible: !root.divider
        name: root.divider ? "" : UiConfig.actionIcon(root.itemType, root.action)
        size: Theme.iconSizeSmall
        color: Theme.surfaceVariantText
    }

    StyledText {
        anchors.left: icon.right
        anchors.leftMargin: Theme.spacingM
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingM
        anchors.verticalCenter: parent.verticalCenter
        visible: !root.divider
        text: root.label
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.surfaceText
        elide: Text.ElideRight
        wrapMode: Text.NoWrap
        horizontalAlignment: Text.AlignLeft
    }
}
