import QtQuick
import qs.Common
import qs.DCommon.Widgets

// A small chip naming the online service an item belongs to.
Rectangle {
    id: tag

    property string text: ""
    property string iconName: ""

    implicitWidth: tagRow.implicitWidth + Theme.spacingXS + Theme.spacingS
    implicitHeight: Theme.spacingL + Theme.spacingXS
    radius: Theme.cornerRadiusXS
    color: Theme.secondaryContainer
    Accessible.ignored: true

    Row {
        id: tagRow
        anchors.verticalCenter: parent.verticalCenter
        x: I18n.isRtl ? Theme.spacingS : Theme.spacingXS
        spacing: Theme.spacingXS
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        DIcon {
            anchors.verticalCenter: parent.verticalCenter
            name: tag.iconName
            size: Theme.iconSizeSmall
            color: Theme.onSecondaryContainer
        }

        StyledText {
            anchors.verticalCenter: parent.verticalCenter
            text: tag.text
            font.pixelSize: Theme.fontSizeSmall
            font.weight: Theme.fontWeightMedium
            color: Theme.onSecondaryContainer
        }
    }
}
