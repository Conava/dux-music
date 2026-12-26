import QtQuick
import qs.Common
import qs.Services

// Confirms deleting this device's listening data.
ConfirmDialog {
    title: I18n.tr("Delete local data?", "delete plays and history confirmation title")
    supportingText: I18n.tr("Deletes plays, history, play counts and recent searches on this device. Favorites, ratings and server play counts stay. Also deletes the undo copies.", "delete plays and history confirmation")
    confirmText: I18n.tr("Delete", "button that deletes something")
    onConfirmed: PlayerService.clearHistory()
}
