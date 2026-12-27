import QtQuick
import qs.Common

// The choices about online services and data collection that the setup and the one-time notice ask.
Column {
    id: root

    function focusFirst() {
        cards.focusFirst();
    }

    width: parent?.width ?? 0
    spacing: Theme.spacingM

    PrivacyCards {
        id: cards
        inForm: true
    }

    SettingsPageIntro {
        text: I18n.tr("Change later in Settings > Privacy.", "where the choices about online services are found again")
    }
}
