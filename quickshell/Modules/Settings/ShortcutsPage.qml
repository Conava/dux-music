pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// Every shortcut that can be changed, a row each.
SettingsPage {
    id: root

    // the row whose last key was refused, and why; cleared by the next try
    property string refusedId: ""
    property string refusal: ""

    function answer(id, why, field) {
        refusedId = why === "" ? "" : id;
        refusal = why;
        if (why !== "")
            field.shake();
    }

    Repeater {
        model: [
            {
                "id": "playback",
                "title": I18n.tr("Playback", "keyboard shortcut group")
            },
            {
                "id": "window",
                "title": I18n.tr("Window and pages", "keyboard shortcut group")
            },
            {
                "id": "search",
                "title": I18n.tr("Search", "keyboard shortcut group")
            }
        ]

        SettingsCard {
            id: group
            required property var modelData
            title: modelData.title

            Repeater {
                model: Shortcuts.actions.filter(a => a.group === group.modelData.id)

                SettingsRow {
                    id: row
                    required property var modelData
                    readonly property string actionId: modelData.id
                    readonly property string sequence: Shortcuts.key(actionId)

                    title: Shortcuts.labels[actionId]
                    keywords: "keyboard shortcut key " + sequence
                    subtitle: root.refusedId === actionId ? root.refusal : ""
                    subtitleColor: Theme.error

                    // keeps its place while there is nothing to reset
                    Item {
                        anchors.verticalCenter: parent.verticalCenter
                        width: reset.width
                        height: reset.height

                        DActionButton {
                            id: reset
                            objectName: "shortcutReset-" + row.actionId
                            iconName: "restart_alt"
                            visible: Shortcuts.changed(row.actionId)
                            tooltipText: I18n.tr("Reset", "Reset")
                            Accessible.name: tooltipText
                            Accessible.description: row.title
                            onClicked: root.answer(row.actionId, Shortcuts.reset(row.actionId), field)
                        }
                    }

                    DKeySequenceField {
                        id: field
                        objectName: "shortcut-" + row.actionId
                        anchors.verticalCenter: parent.verticalCenter
                        sequence: row.sequence
                        Accessible.description: row.title
                        onRecordingChanged: {
                            if (recording)
                                root.answer(row.actionId, "", field);
                        }
                        onRefused: root.answer(row.actionId, Shortcuts.unusable, field)
                        onCaptured: captured => root.answer(row.actionId, Shortcuts.set(row.actionId, captured), field)
                    }
                }
            }
        }
    }
}
