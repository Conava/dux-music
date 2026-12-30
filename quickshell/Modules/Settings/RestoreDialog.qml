pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import "../../Services/Backup.js" as Backup

// What of a backup file to restore, and whether to replace or add to what is here.
WindowDialog {
    id: root

    property string path: ""
    property var parts: []
    property var ticked: ({})
    property bool adding: false
    // opened from the first setup step
    property bool setup: false
    readonly property real dropsFrom: BackupService.status.dropsFrom ?? 0
    readonly property var picked: Backup.modes(parts, ticked, adding)
    readonly property bool ready: Object.keys(picked).length > 0

    function ask(file, list) {
        path = file;
        parts = list;
        ticked = Backup.preselected(list, setup);
        adding = false;
        opened = true;
    }

    title: I18n.tr("Restore backup?", "restore confirmation title")
    supportingText: I18n.tr("The player will restart. Sources that the backup removes or changes may lose their login and cached tracks. Undoing the restore will not bring them back.", "restore confirmation")
    acceptEnabled: ready

    onRejected: opened = false
    onAccepted: {
        opened = false;
        BackupService.restore(path, picked);
    }

    actions: [
        DButton {
            text: I18n.tr("Cancel", "dialog dismiss button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: root.rejected()
        },
        DButton {
            text: I18n.tr("Restore", "restore confirm button")
            enabled: root.ready
            backgroundColor: Theme.errorContainer
            textColor: Theme.onErrorContainer
            onClicked: root.accepted()
        }
    ]

    DButtonGroup {
        anchors.horizontalCenter: parent.horizontalCenter
        model: [I18n.tr("Replace", "restore mode: the backup takes the place of the current data"), I18n.tr("Add", "restore mode: the backup is added to the current data")]
        currentIndex: root.adding ? 1 : 0
        onSelectionChanged: (index, selected) => {
            if (selected)
                root.adding = index === 1;
        }
    }

    StyledText {
        width: parent.width
        visible: root.dropsFrom > 0
        text: I18n.tr("The restore from %1 can no longer be undone after this.", "restore confirmation, %1 is date and time of the oldest of the copies that are kept").arg(Phrases.shortDateTime(new Date(root.dropsFrom * 1000)))
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }

    SettingsGroup {
        width: parent.width

        Repeater {
            model: root.parts

            SettingsToggleRow {
                id: partRow
                required property var modelData
                readonly property bool fixed: root.adding && !modelData.addable
                searchable: false
                objectName: "restore-" + modelData.id
                text: BackupService.partName(modelData.id)
                description: {
                    if (fixed)
                        return I18n.tr("Can only be replaced", "why a part of a backup can't be added");
                    if (modelData.id === "settings")
                        return "";
                    return I18n.tr("Backup: %1, here: %2", "number of entries of a part, in the backup file and on this device").arg(modelData.count).arg(modelData.current);
                }
                enabled: !fixed
                checked: !fixed && root.ticked[modelData.id] === true
                onToggled: value => root.ticked = Object.assign({}, root.ticked, {
                        [partRow.modelData.id]: value
                    })
            }
        }
    }

    StyledText {
        width: parent.width
        visible: !root.ready
        text: I18n.tr("Choose what to restore.", "why the restore button is unavailable")
        font.pixelSize: Theme.fontSizeSmall
        color: Theme.surfaceVariantText
        wrapMode: Text.WordWrap
    }
}
