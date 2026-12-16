import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// A titled card of the statistics, on the Statistics page and in Home's Statistics shelf.
Rectangle {
    id: card

    property string title: ""
    property string iconName: ""
    // content centred in a card taller than it
    property bool centred: false
    readonly property real padding: Theme.spacingL
    readonly property real headerHeight: titleRow.visible ? titleRow.height : 0
    default property alias content: body.data

    implicitHeight: cardColumn.implicitHeight + padding * 2
    // a step above the pane, like the library cards
    color: SettingsMetrics.rowColor
    radius: Theme.cornerRadiusL

    Column {
        id: cardColumn
        x: card.padding
        y: card.centred ? (card.height - height) / 2 : card.padding
        width: parent.width - card.padding * 2
        spacing: Theme.spacingM

        Row {
            id: titleRow
            spacing: Theme.spacingS
            visible: card.title !== ""

            DIcon {
                anchors.verticalCenter: parent.verticalCenter
                visible: card.iconName !== ""
                name: card.iconName
                size: Theme.iconSize
                color: Theme.primary
            }

            StyledText {
                anchors.verticalCenter: parent.verticalCenter
                text: card.title
                font.pixelSize: Theme.fontSizeLarge
                font.weight: Theme.fontWeightMedium
                color: Theme.surfaceText
            }
        }

        Column {
            id: body
            width: parent.width
        }
    }
}
