import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// Asks what to do with tracks the playlist has already. Enter skips them, Escape adds nothing.
WindowDialog {
    id: root

    readonly property var question: PlaylistService.duplicateQuestion
    // kept while the dialog fades out
    property var shown: null

    onQuestionChanged: {
        if (question)
            shown = question;
    }
    opened: question !== null
    // the dialog would give the focus back to the button used last, and Enter must skip
    onOpenedChanged: {
        if (opened)
            Qt.callLater(() => skip.forceActiveFocus());
    }
    title: I18n.tr("Add to “%1”?", "title of the question before adding tracks a playlist already has, %1 is the playlist").arg(shown?.name ?? "")
    supportingText: {
        if (!shown)
            return "";
        if (shown.title)
            return I18n.tr("“%1” is already in the playlist.", "%1 is a track title").arg(shown.title);
        return I18n.tr("%1 of %2 tracks are already in the playlist.", "%1 and %2 are counts of tracks").arg(shown.doubled).arg(shown.count);
    }
    onRejected: PlaylistService.answerDuplicates("")
    onAccepted: PlaylistService.answerDuplicates("skip")

    actions: [
        DButton {
            text: I18n.tr("Add anyway", "add a track to a playlist although it has it already")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: PlaylistService.answerDuplicates("add")
        },
        DButton {
            id: skip
            text: root.shown?.doubled === 1 ? I18n.tr("Skip it", "leave out the one track the playlist has already") : I18n.tr("Skip them", "leave out the tracks the playlist has already")
            onClicked: PlaylistService.answerDuplicates("skip")
        }
    ]
}
