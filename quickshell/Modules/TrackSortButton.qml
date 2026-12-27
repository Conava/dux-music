pragma ComponentBehavior: Bound

import QtQuick
import QtQml
import qs.Common
import qs.DCommon.Widgets

// The sort control of a list that has no column header: the direction flips on a click, the key comes from
// the menu. Both go through the list's sortRequested, like the header cells. Hidden while the list shows its header.
DSplitButton {
    id: root

    // a TrackList, or what stands for one: sortEntries, sortKey, descending, sortMenu, sortRequested
    property var list: null
    readonly property string current: list?.sortEntries.find(e => e.key === list.sortKey)?.label ?? ""
    // wide enough for the longest key label, so the button keeps its size when the key changes
    property real labelWidth: 0

    visible: list?.sortMenu ?? false
    width: Math.min(maximumWidth, Math.ceil(labelWidth) + metrics.leadingSpace + metrics.trailingSpace + metrics.iconSize + metrics.iconSpacing + spacing + trailingWidth)
    size: "xs"
    variant: "tonal"
    wrapText: false
    iconName: list?.descending ? "arrow_downward" : "arrow_upward"
    text: current === "" ? I18n.tr("Sort by", "view options section") : I18n.tr("Sort by: %1", "track list sort button, %1 is the sort key").arg(current)
    // a random order has no direction to flip
    menuOnly: list?.sortKey === ""
    expanded: dropdown.menuVisible
    tooltipText: list?.descending ? I18n.tr("Ascending", "sort direction") : I18n.tr("Descending", "sort direction")
    menuTooltipText: I18n.tr("Sort by", "view options section")
    onClicked: list?.sortRequested(list.sortKey)
    onMenuClicked: {
        dropdown.currentValue = current;
        dropdown.openDropdownMenu();
    }

    function measure() {
        let widest = 0;
        for (let i = 0; i < probes.count; i++)
            widest = Math.max(widest, (probes.objectAt(i) as TextMetrics)?.advanceWidth ?? 0);
        labelWidth = widest;
    }

    Instantiator {
        id: probes
        model: root.list?.sortEntries ?? []
        onObjectAdded: root.measure()
        onObjectRemoved: root.measure()

        delegate: TextMetrics {
            required property var modelData
            text: I18n.tr("Sort by: %1", "track list sort button, %1 is the sort key").arg(modelData.label)
            font.family: Theme.fontFamily
            font.pixelSize: root.labelSize
            font.weight: Theme.fontWeightMedium
            onAdvanceWidthChanged: root.measure()
        }
    }

    DDropdown {
        id: dropdown
        showTrigger: false
        popupAnchorItem: root.trailingButton
        focusReturnTarget: root.trailingButton
        popupWidth: Math.min(root.maximumWidth, Theme.fieldDefaultWidth)
        options: (root.list?.sortEntries ?? []).map(e => e.label)
        // the current key again would only flip the direction
        onValueChanged: value => {
            const key = root.list?.sortEntries[options.indexOf(value)]?.key;
            if (key !== undefined && key !== root.list.sortKey)
                root.list.sortRequested(key);
        }
    }
}
