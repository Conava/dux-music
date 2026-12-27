import qs.Common

// Says on History and Statistics that no plays are recorded, with a link to the setting.
EmptyState {
    text: I18n.tr("Listening history is off.", "History and Statistics while plays aren't recorded")
    actionText: I18n.tr("Settings", "navigation rail entry")
    onActionClicked: Router.openSettings("online")
}
