import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

Column {
    id: root

    property string title: ""
    // one line under the title
    property string description: ""
    // for the settings search index (scripts/settings_index.py): synonyms the title doesn't contain
    property string keywords: ""
    // why the card is hidden in this setup, for the settings search
    property string unavailableReason: ""
    readonly property bool isSettingsCard: true
    default property alias content: contentGroup.data
    property alias headerActions: sectionLabel.actions
    readonly property bool hasHeader: title !== ""

    width: parent?.width ?? 0
    spacing: 0

    SectionLabel {
        id: sectionLabel
        width: parent.width
        text: root.title
        visible: root.hasHeader
    }

    StyledText {
        width: parent.width
        visible: root.description !== ""
        text: root.description
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        bottomPadding: Theme.spacingS
        wrapMode: Text.WordWrap
        horizontalAlignment: Text.AlignLeft
    }

    SettingsGroup {
        id: contentGroup
        width: parent.width
    }
}
