import QtQuick
import qs.Modules.Settings

SetupStep {
    function focusFirst() {
        choices.focusFirst();
    }

    OnlineChoices {
        id: choices
    }
}
