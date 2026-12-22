import QtQuick
import Quickshell
import qs.Common
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// A shell command to run in a terminal, shown one argument per line, with its Copy button.
Column {
    id: root

    // the command as copied
    property string command: ""
    // its arguments, so a line only breaks between them
    property var words: []
    property bool copyable: command !== ""

    width: parent?.width ?? 0
    spacing: Theme.spacingS

    Rectangle {
        width: parent.width
        height: commandText.implicitHeight + Theme.spacingM * 2
        radius: Theme.cornerRadiusS
        color: Theme.surfaceContainerHighest

        StyledText {
            id: commandText
            x: Theme.spacingM
            y: Theme.spacingM
            width: parent.width - Theme.spacingM * 2
            isMonospace: true
            text: root.words.join(" \\\n    ")
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.onSurface
            wrapMode: Text.Wrap
            Accessible.name: root.command
        }
    }

    DButton {
        text: I18n.tr("Copy", "copy a config snippet")
        iconName: "content_copy"
        variant: "tonal"
        enabled: root.copyable
        onClicked: {
            Quickshell.clipboardText = root.command;
            Router.notify(I18n.tr("Copied", "toast after text was copied to the clipboard"));
        }
    }
}
