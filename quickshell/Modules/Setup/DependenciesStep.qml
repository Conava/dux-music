pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.Modules.Settings
import qs.DCommon.Widgets

// Every entry is optional: what it is for, whether it was found and its version.
SetupStep {
    id: root

    readonly property bool checking: SettingsService.componentsChecking
    readonly property bool answered: SettingsService.components.length > 0
    // the first check has ended, with or without an answer
    property bool settled: false
    readonly property bool failed: settled && !answered
    readonly property bool pending: !answered && !failed
    readonly property var entries: SettingsService.components.concat([
        {
            "id": "dux-shell",
            "status": StyleSource.detected ? "ok" : "missing"
        }
    ])
    readonly property string cardTitle: I18n.tr("Optional dependencies", "setup step: the external programs the player can use")

    onCheckingChanged: {
        if (!checking)
            settled = true;
    }
    Component.onCompleted: SettingsService.checkComponents()

    // measures a row so the loading state holds about the height of the finished card (seven components and the shell, in one or two columns)
    ComponentRow {
        id: probe
        visible: false
        modelData: ({
                "id": "mpv",
                "status": "ok"
            })
    }

    Item {
        width: root.width
        height: (root.wide ? 4 : 8) * (probe.height + Theme.groupedListGap)
        visible: root.pending || root.failed

        DLoadingIndicator {
            anchors.centerIn: parent
            size: Theme.iconSizeLarge
            visible: root.pending
        }

        StyledText {
            anchors.centerIn: parent
            visible: root.failed
            text: I18n.tr("Couldn't check the dependencies", "setup step, when the list of installed programs can't be read")
            color: Theme.surfaceVariantText
        }
    }

    // two columns while the window is wide, so the eight entries fit the default window without scrolling
    Item {
        id: card
        objectName: "dependenciesCard"
        width: root.width
        height: label.height + columns.height
        visible: root.answered

        readonly property int perColumn: root.wide ? Math.ceil(root.entries.length / 2) : root.entries.length

        SectionLabel {
            id: label
            width: parent.width
            text: root.cardTitle
        }

        Row {
            id: columns
            anchors.top: label.bottom
            width: parent.width
            spacing: Theme.groupedListGap

            Repeater {
                model: root.wide ? 2 : 1

                SettingsGroup {
                    id: column
                    required property int index
                    width: root.wide ? (columns.width - columns.spacing) / 2 : columns.width

                    Repeater {
                        model: root.entries.slice(column.index * card.perColumn, (column.index + 1) * card.perColumn)

                        ComponentRow {
                            objectName: "component-" + modelData.id
                            optional: true
                        }
                    }
                }
            }
        }
    }
}
