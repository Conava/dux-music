pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules.Settings
import qs.Services
import qs.DCommon.Widgets

// A bottom sheet of grouped choices. sections: [{title, items: [{label, icon, value, done, badge, reason}]}]; badge
// names the online service an item comes from. "done" items
// are already in place and say so through doneFormat (%1 is the label). reason: another row text that says why the
// item can't be picked. With multiple set, rows are checkboxes
// over `chosen` and the sheet stays open.
DBottomSheet {
    id: root

    property var sections: []
    property string doneFormat: "%1"
    property bool multiple: false
    property var chosen: []

    signal picked(var value)

    readonly property var hostWindow: Window.window

    // like the dialogs: over the whole window in the window's tone, so the rows stand as cards on it
    property Item host: null
    surfaceColor: Theme.hostSurface
    z: Theme.zSheet
    topMargin: Math.round(height * 0.3)
    onDismissRequested: opened = false
    onActiveChanged: Router.showSheet(root, active)
    Component.onCompleted: host = parent
    // a page that goes leaves no sheet behind
    readonly property bool hostShown: host?.visible ?? true
    onHostShownChanged: {
        if (!hostShown)
            opened = false;
    }
    // out of the window before the page's context goes, as in WindowDialog
    Component.onDestruction: {
        Router.showSheet(root, false);
        if (host !== null)
            parent = null;
    }

    // the window's own content, not its content item: the sheet covers the pages and stays under the toasts
    readonly property Item overWindow: {
        const top = host?.Window.window?.contentItem ?? null;
        let item = host;
        while (top && item?.parent && item.parent !== top)
            item = item.parent;
        return top ? item : null;
    }
    readonly property Binding _hostParent: Binding {
        target: root
        property: "parent"
        when: root.overWindow !== null && root.overWindow !== root
        value: root.overWindow
    }

    readonly property EscapeLayer _escapeLayer: EscapeLayer {
        owner: root
        active: root.opened
        handlesKey: true
    }

    Repeater {
        // no rows while the sheet is closed, or the page it waits on would build them all
        model: root.active ? root.sections : []

        Column {
            id: section
            required property var modelData
            width: parent.width
            spacing: Theme.groupedListGap
            visible: modelData.items.length > 0

            StyledText {
                width: parent.width
                topPadding: Theme.spacingS
                bottomPadding: Theme.spacingS
                text: section.modelData.title
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: Theme.primary
                horizontalAlignment: Text.AlignLeft
            }

            Repeater {
                model: section.modelData.items

                DListItem {
                    id: row
                    required property var modelData
                    required property int index
                    readonly property bool ticked: root.chosen.indexOf(modelData.value) >= 0
                    width: section.width
                    enabled: !modelData.done && !modelData.reason
                    surfaceColor: SettingsMetrics.rowColor
                    firstInGroup: index === 0
                    lastInGroup: index === section.modelData.items.length - 1
                    Accessible.name: modelData.badge ? Phrases.join(modelData.label, modelData.badge) : modelData.label
                    Accessible.role: root.multiple ? Accessible.CheckBox : Accessible.ListItem
                    Accessible.checkable: root.multiple
                    Accessible.checked: ticked
                    onClicked: {
                        root.picked(modelData.value);
                        if (!root.multiple)
                            root.opened = false;
                    }

                    Item {
                        id: icon
                        anchors.left: parent.left
                        anchors.leftMargin: Theme.spacingL
                        anchors.verticalCenter: parent.verticalCenter
                        width: Theme.iconSize
                        height: width
                        // an item of a library shows that library's logo, as on track origins
                        readonly property bool logo: !root.multiple && (row.modelData.library ?? "") !== ""

                        DIcon {
                            anchors.centerIn: parent
                            visible: !icon.logo
                            name: root.multiple ? row.ticked ? "check_box" : "check_box_outline_blank" : row.modelData.icon ?? "add"
                            filled: row.ticked
                            size: Theme.iconSize
                            color: row.ticked ? Theme.primary : row.contentColor
                        }

                        LibraryBadge {
                            anchors.centerIn: parent
                            visible: icon.logo
                            libraryId: row.modelData.library ?? ""
                            size: Theme.iconSize
                            color: row.contentColor
                        }
                    }

                    ServiceTag {
                        id: badge
                        anchors.right: parent.right
                        anchors.rightMargin: Theme.spacingL
                        anchors.verticalCenter: parent.verticalCenter
                        visible: (row.modelData.badge ?? "") !== ""
                        text: row.modelData.badge ?? ""
                        iconName: OnlineCatalogService.serviceIcon
                    }

                    StyledText {
                        anchors.left: icon.right
                        anchors.leftMargin: Theme.spacingL
                        anchors.right: badge.visible ? badge.left : parent.right
                        anchors.rightMargin: Theme.spacingL
                        anchors.verticalCenter: parent.verticalCenter
                        text: row.modelData.done ? root.doneFormat.arg(row.modelData.label) : row.modelData.reason || row.modelData.label
                        font.pixelSize: Theme.fontSizeMedium
                        color: row.contentColor
                        elide: Text.ElideRight
                        // a reason has to be readable, and two lines still fit the row
                        wrapMode: row.modelData.reason ? Text.Wrap : Text.NoWrap
                        maximumLineCount: 2
                        horizontalAlignment: Text.AlignLeft
                    }
                }
            }
        }
    }
}
