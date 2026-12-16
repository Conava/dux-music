pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// One media type's buttons and menus: a row and both menus as they will look, then the zones that hold them.
Item {
    id: root

    property string itemType: ""
    // the row's item, null without one
    property var sample: null

    readonly property string title: editor.title
    // the settings search groups the rows of every type under its title
    readonly property string searchSection: title
    readonly property var item: itemType !== "" ? UiConfig.item(itemType) : null

    // a zone's actions as the menu lists them: the hidden ones gone, a divider only between two of them
    function menuEntries(zone) {
        const out = [];
        for (const inst of item?.zones[zone] ?? []) {
            if (inst.hidden || !UiConfig.isKnown(inst.type) || inst.type === "divider" && (out.length === 0 || out[out.length - 1] === "divider"))
                continue;
            out.push(inst.type);
        }
        if (out[out.length - 1] === "divider")
            out.pop();
        return out;
    }

    // a menu's entries as it will show them
    component MenuPicture: Column {
        id: menu

        property string title: ""
        property var entries: []
        // in place of the entries
        property string note: ""

        spacing: Theme.spacingS

        StyledText {
            width: parent.width
            text: menu.title
            font.pixelSize: Theme.fontSizeSmall
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceVariantText
            horizontalAlignment: Text.AlignLeft
        }

        StyledText {
            width: parent.width
            visible: menu.note !== ""
            text: menu.note
            font.pixelSize: Theme.fontSizeMedium
            color: Theme.surfaceText
            wrapMode: Text.WordWrap
            horizontalAlignment: Text.AlignLeft
        }

        Rectangle {
            width: parent.width
            height: rows.height + Theme.spacingXS * 2
            visible: menu.note === ""
            radius: Theme.cornerRadiusM
            color: SettingsMetrics.rowColor

            Column {
                id: rows
                y: Theme.spacingXS
                width: parent.width

                Repeater {
                    model: menu.entries

                    MenuEntryPicture {
                        required property string modelData
                        itemType: root.itemType
                        action: modelData
                    }
                }
            }
        }
    }

    SettingsPage {
        id: page

        Column {
            width: parent.width
            spacing: Theme.spacingM

            Column {
                width: parent.width

                SectionLabel {
                    text: I18n.tr("How it looks", "buttons and menus settings section: a sample row and both menus")
                }

                Loader {
                    objectName: "sampleRow"
                    width: parent.width
                    active: root.sample !== null
                    visible: active
                    sourceComponent: root.itemType === "track" ? trackSample : root.itemType === "queue" ? queueSample : mediaSample
                }
            }

            Grid {
                id: menus
                readonly property real menuWidth: (width - spacing * (columns - 1)) / columns
                width: parent.width
                columns: width >= SettingsMetrics.twoMenusWidth ? 2 : 1
                spacing: Theme.spacingM

                MenuPicture {
                    width: menus.menuWidth
                    title: UiConfig.zoneText(root.itemType, "menu")
                    entries: root.menuEntries("menu")
                    note: entries.length === 0 ? I18n.tr("No actions. Use Edit page to add some.", "an item menu with every action removed") : ""
                }

                MenuPicture {
                    width: menus.menuWidth
                    title: UiConfig.zoneText(root.itemType, "context")
                    entries: root.menuEntries("context")
                    note: {
                        if (root.item?.contextSameAsMenu)
                            return I18n.tr("Same as the ⋮ menu", "page edit mode: the right-click menu zone while it follows");
                        return entries.length === 0 ? I18n.tr("No actions. Use Edit page to add some.", "an item menu with every action removed") : "";
                    }
                }
            }
        }

        RowsMenusEditor {
            id: editor
            itemType: root.itemType
            flickable: page
            sheetHost: root
        }
    }

    Component {
        id: trackSample

        TrackRow {
            width: parent?.width ?? 0
            track: root.sample
            showArt: true
            preview: true
        }
    }

    Component {
        id: mediaSample

        MediaRow {
            width: parent?.width ?? 0
            kind: root.itemType
            item: root.sample
            preview: true
            lines: UiConfig.pageOptions(root.itemType + "s", "").lines
        }
    }

    // an entry needs its place in the queue to act, so this one is only drawn
    Component {
        id: queueSample

        SettingsGroup {
            SettingsRow {
                title: root.sample?.title ?? ""
                subtitle: root.sample?.artist ?? ""
                searchable: false
                leading: AlbumArt {
                    width: PlayerMetrics.rowArtSize
                    height: width
                    radius: Theme.cornerRadiusS
                    item: root.sample
                }

                TypeButtons {
                    itemType: "queue"
                    duration: root.sample?.duration ?? 0
                }
            }
        }
    }
}
