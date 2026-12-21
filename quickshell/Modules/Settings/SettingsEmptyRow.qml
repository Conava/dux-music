import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// What an empty list of a settings group shows: one row of centered muted text. `title` is the text.
SettingsRow {
    id: root

    titleShown: false
    searchable: false

    body: StyledText {
        width: parent.width
        text: root.title
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
        horizontalAlignment: Text.AlignHCenter
    }
}
