pragma ComponentBehavior: Bound

import QtQuick
import qs.Common

// General and its sub-page for the keyboard shortcuts.
Item {
    id: root

    // "" | "shortcuts"
    property string subPage: ""
    readonly property var subViews: ["shortcuts"]
    readonly property string subTitle: subPage === "shortcuts" ? I18n.tr("Keyboard shortcuts", "general settings section label") : ""
    // the header's button on the sub-page, "" for none
    readonly property string actionText: subPage === "shortcuts" && Shortcuts.anyChanged ? I18n.tr("Reset all", "keyboard shortcuts header button") : ""
    property alias buildAll: general.buildAll

    function openSubView(id, quiet) {
        subPage = id;
        if (!quiet && id !== "")
            (shortcuts.item as ShortcutsPage)?.forceActiveFocus();
    }

    function goBack() {
        subPage = "";
    }

    function runAction() {
        const page = shortcuts.item as ShortcutsPage;
        if (page)
            page.refusedId = "";
        Shortcuts.resetAll();
    }

    GeneralSettings {
        id: general
        visible: root.subPage === ""
        onShortcutsRequested: root.openSubView("shortcuts", false)
    }

    Loader {
        id: shortcuts
        anchors.fill: parent
        active: root.subPage === "shortcuts"
        sourceComponent: ShortcutsPage {}
    }
}
