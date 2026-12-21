import QtQuick
import qs.Common

// A setting that is off or on, picked from two small pictures of what it does.
SettingsRow {
    id: root

    property string text: ""
    property string description: ""
    property bool on: false
    property Component offPicture: null
    property Component onPicture: null
    // the cards are found as "<cardName>-off" and "<cardName>-on"
    property alias cardName: cards.objectName

    signal picked(bool on)

    title: text
    subtitle: description

    PictureCards {
        id: cards
        name: root.text
        columns: 2
        spacing: Theme.spacingS
        cardWidth: SettingsMetrics.choiceCardWidth
        cardColor: Theme.surfaceContainerHighest
        cardOutline: Theme.outlineVariant
        cardOutlineWidth: Theme.outlineWidth
        pictureHeight: SettingsMetrics.choicePictureHeight
        current: root.on ? "on" : "off"
        choices: [
            {
                "value": "off",
                "label": I18n.tr("Off", "option that turns something off"),
                "picture": root.offPicture
            },
            {
                "value": "on",
                "label": I18n.tr("On", "option that turns something on"),
                "picture": root.onPicture
            }
        ]
        onPicked: value => root.picked(value === "on")
    }
}
