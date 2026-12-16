pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets
import qs.Modules.Settings

// The row buttons, the ⋮ menu and the right-click menu of one media type, shared by every page that lists it.
Column {
    id: root

    // a media type; "" or one this version doesn't know shows nothing
    property string itemType: ""
    // the view around the editor, which scrolls while an element is dragged to its edge
    property Flickable flickable: null
    // where the add picker opens
    required property Item sheetHost
    readonly property var item: itemType !== "" ? UiConfig.item(itemType) : null
    readonly property var zoneMeta: itemType !== "" ? UiConfig.zonesOf(itemType) : []
    readonly property string title: {
        switch (itemType) {
        case "track":
            return I18n.tr("Track buttons and menus", "page edit mode section shared by every page of the type");
        case "album":
            return I18n.tr("Album buttons and menus", "page edit mode section shared by every page of the type");
        case "artist":
            return I18n.tr("Artist buttons and menus", "page edit mode section shared by every page of the type");
        case "playlist":
            return I18n.tr("Playlist buttons and menus", "page edit mode section shared by every page of the type");
        case "genre":
            return I18n.tr("Genre buttons and menus", "page edit mode section shared by every page of the type");
        case "queue":
            return I18n.tr("Queue buttons and menus", "page edit mode section shared by every page of the type");
        }
        return "";
    }

    function zonesCopy() {
        return JSON.parse(JSON.stringify(item.zones));
    }

    function writeItem(zones) {
        const patch = {
            "zones": zones
        };
        if (item.contextSameAsMenu)
            delete zones.context;
        UiConfig.setItem(itemType, patch);
    }

    function actionRow(inst) {
        if (!UiConfig.isKnown(inst.type))
            return {
                "title": inst.type,
                "icon": "help",
                "subtitle": I18n.tr("Not available in this version", "an element saved by a newer version of the app"),
                "dimmed": true,
                "hideable": false
            };
        return {
            "title": UiConfig.actionLabel(itemType, inst.type),
            "icon": UiConfig.actionIcon(itemType, inst.type),
            "hidden": inst.hidden,
            "hideable": inst.type !== "spacer" && inst.type !== "divider"
        };
    }

    function moveAction(fromZone, fromIndex, toZone, toIndex) {
        const zones = zonesCopy();
        const inst = zones[fromZone]?.[fromIndex];
        if (!inst)
            return;
        if (fromZone !== toZone && !UiConfig.accepts(itemType, toZone, zones[toZone] ?? [], inst.type)) {
            zoneEditor.revision++;
            Router.notify(I18n.tr("%1 can't go in %2", "toast when an element is dropped on a zone that doesn't take it; %1 is the element, %2 the zone").arg(UiConfig.actionLabel(itemType, inst.type)).arg(zoneMeta.find(z => z.id === toZone)?.label ?? toZone));
            return;
        }
        zones[fromZone].splice(fromIndex, 1);
        zones[toZone].splice(toIndex, 0, inst);
        writeItem(zones);
    }

    function removeAction(zone, index) {
        const before = zonesCopy();
        const inst = before[zone]?.[index];
        if (!inst)
            return;
        const label = UiConfig.isKnown(inst.type) ? UiConfig.actionLabel(itemType, inst.type) : inst.type;
        const type = itemType;
        const zones = zonesCopy();
        zones[zone].splice(index, 1);
        writeItem(zones);
        Router.offerUndo(I18n.tr("Removed %1", "toast after removing an element from a now-playing surface, %1 is the element").arg(label), () => UiConfig.setItem(type, {
                "zones": before
            }));
    }

    function hideAction(zone, index, hidden) {
        const zones = zonesCopy();
        if (!zones[zone]?.[index])
            return;
        zones[zone][index].hidden = hidden;
        writeItem(zones);
    }

    function pickAction(zone) {
        const present = (item.zones[zone] ?? []).map(i => i.type);
        addSheet.zone = zone;
        addSheet.title = I18n.tr("Add element", "button under a zone in a layout editor");
        addSheet.sections = [
            {
                "title": zoneMeta.find(z => z.id === zone)?.label ?? "",
                "items": UiConfig.typesFor(itemType, zone).map(t => ({
                            "label": t.label,
                            "icon": t.icon,
                            "value": t.type,
                            "done": t.type !== "spacer" && t.type !== "divider" && present.indexOf(t.type) >= 0
                        }))
            }
        ];
        addSheet.opened = true;
    }

    function addAction(zone, type) {
        const zones = zonesCopy();
        zones[zone] = (zones[zone] ?? []).concat([
            {
                "type": type,
                "hidden": false,
                "placement": "auto",
                "options": {}
            }
        ]);
        writeItem(zones);
    }

    width: parent?.width ?? 0
    visible: item !== null
    spacing: Theme.spacingM

    Repeater {
        model: root.itemType !== "" ? UiConfig.problems(root.itemType) : []

        StyledText {
            required property string modelData
            width: parent.width
            text: "⚠ " + modelData
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.error
            wrapMode: Text.WordWrap
            horizontalAlignment: Text.AlignLeft
        }
    }

    SettingsGroup {
        SettingsToggleRow {
            text: I18n.tr("Right-click shows the ⋮ menu", "page edit mode: the right-click menu follows the ⋮ menu")
            checked: root.item?.contextSameAsMenu ?? true
            onToggled: value => UiConfig.setItem(root.itemType, {
                    "contextSameAsMenu": value
                })
        }
    }

    DZoneEditor {
        id: zoneEditor
        property int revision: 0
        flickable: root.flickable
        rowColor: SettingsMetrics.rowColor
        zones: {
            // a refused move rebuilds the rows it left
            const it = revision >= 0 ? root.item : null;
            if (!it)
                return [];
            return root.zoneMeta.map(z => {
                const following = z.id === "context" && it.contextSameAsMenu;
                return {
                    "id": z.id,
                    "label": z.label,
                    "note": following ? I18n.tr("Same as the ⋮ menu", "page edit mode: the right-click menu zone while it follows") : "",
                    "disabled": following,
                    "addable": !following,
                    "rows": (it.zones[z.id] ?? []).map(inst => root.actionRow(inst))
                };
            });
        }
        onMoved: (fromZone, fromIndex, toZone, toIndex) => root.moveAction(fromZone, fromIndex, toZone, toIndex)
        onRemoved: (zone, index) => root.removeAction(zone, index)
        onHiddenToggled: (zone, index, hidden) => root.hideAction(zone, index, hidden)
        onAddRequested: zone => root.pickAction(zone)
    }

    DButton {
        text: I18n.tr("Reset buttons and menus", "page edit mode: restores the shared rows and menus of a type")
        backgroundColor: "transparent"
        textColor: Theme.primary
        onClicked: UiConfig.resetItem(root.itemType)
    }

    PickerSheet {
        id: addSheet
        property string zone: ""
        parent: root.sheetHost
        doneFormat: I18n.tr("%1 (added)", "picker entry already in place, %1 is its name")
        onPicked: value => root.addAction(zone, value)
    }
}
