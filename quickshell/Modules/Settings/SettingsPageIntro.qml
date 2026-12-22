import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// The line under a settings page's title that says what the page is for. With textFormat Text.StyledText an <a href>
// is a link to a settings page.
StyledText {
    id: root
    width: parent?.width ?? 0
    font.pixelSize: Theme.fontSizeMedium
    color: Theme.surfaceVariantText
    wrapMode: Text.WordWrap
    horizontalAlignment: Text.AlignLeft
    linkColor: Theme.primary
    onLinkActivated: link => Router.openSettings(link)

    HoverHandler {
        enabled: root.hoveredLink !== ""
        cursorShape: Qt.PointingHandCursor
    }
}
