pragma Singleton
pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import qs.Common
import "Shortcuts.js" as Table

// The window's shortcuts as the user has them, over the table in Shortcuts.js. SettingsData.shortcuts holds what
// differs from the defaults.
Singleton {
    id: root

    // the platform's Preferences key, set by the window that binds it
    property string preferences: ""

    readonly property var actions: Table.actions
    readonly property var bindings: Table.resolve(SettingsData.shortcuts, preferences)
    readonly property bool anyChanged: actions.some(a => changed(a.id))

    readonly property string unusable: I18n.tr("Not a key combination", "why a keyboard shortcut can't be used")

    // scripts/settings_index.py reads these labels for the settings search
    readonly property var labels: ({
            "playPause": I18n.tr("Play or pause", "keyboard shortcut name"),
            "seekBack": I18n.tr("Seek back", "keyboard shortcut name"),
            "seekForward": I18n.tr("Seek forward", "keyboard shortcut name"),
            "previous": I18n.tr("Previous track", "keyboard shortcut name"),
            "next": I18n.tr("Next track", "keyboard shortcut name"),
            "volumeUp": I18n.tr("Volume up", "keyboard shortcut name"),
            "volumeDown": I18n.tr("Volume down", "keyboard shortcut name"),
            "shuffle": I18n.tr("Shuffle", "keyboard shortcut name"),
            "repeat": I18n.tr("Repeat", "keyboard shortcut name"),
            "favorite": I18n.tr("Favorite", "keyboard shortcut name"),
            "fullView": I18n.tr("Full view", "keyboard shortcut name"),
            "miniPlayer": I18n.tr("Mini player", "keyboard shortcut name"),
            "settings": I18n.tr("Settings", "keyboard shortcut name"),
            "back": I18n.tr("Back", "keyboard shortcut name"),
            "forward": I18n.tr("Forward", "keyboard shortcut name"),
            "searchPage": I18n.tr("Search this page", "keyboard shortcut name"),
            "searchAll": I18n.tr("Search everything", "keyboard shortcut name")
        })

    function key(id) {
        return bindings[id] ?? "";
    }

    function defaultKey(id) {
        return actions.find(a => a.id === id).key;
    }

    function changed(id) {
        return key(id) !== defaultKey(id);
    }

    function isPlain(sequence) {
        return Table.isPlain(sequence);
    }

    function isCursorKey(sequence) {
        return Table.isCursorKey(sequence);
    }

    function editsText(sequence) {
        return Table.editsText(sequence);
    }

    // why id can't take sequence, or ""
    function problem(id, sequence) {
        const found = Table.problem(SettingsData.shortcuts, id, sequence, preferences);
        if (!found)
            return "";
        switch (found.why) {
        case "invalid":
            return unusable;
        case "modifier":
            return I18n.tr("Include Ctrl, Alt or Super", "why a keyboard shortcut can't be used");
        }
        return I18n.tr("Already used by %1", "why a keyboard shortcut can't be used, %1 is the other shortcut").arg(found.other ? labels[found.other] : I18n.tr("Dux Music", "app name"));
    }

    // "" when saved, else the reason it wasn't
    function set(id, sequence) {
        const why = problem(id, sequence);
        if (why === "")
            SettingsData.shortcuts = Table.change(SettingsData.shortcuts, id, sequence);
        return why;
    }

    function reset(id) {
        return set(id, defaultKey(id));
    }

    function resetAll() {
        SettingsData.shortcuts = Table.clear(SettingsData.shortcuts);
    }
}
