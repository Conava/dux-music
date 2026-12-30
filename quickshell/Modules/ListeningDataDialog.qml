import QtQuick
import qs.Common
import qs.Services

// Confirms deleting this device's listening data.
ConfirmDialog {
    title: I18n.tr("Delete local data?", "delete plays and history confirmation title")
    supportingText: I18n.tr("This will delete all plays, history, play counts and recent searches on this device. It also removes the option to undo past restores. Favorites, ratings and server play counts are not deleted.", "delete plays and history confirmation")
    confirmText: I18n.tr("Delete", "button that deletes something")
    onConfirmed: PlayerService.clearHistory()
}
