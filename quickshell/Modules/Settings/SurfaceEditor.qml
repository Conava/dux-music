pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets

// The editor of one now-playing surface: its zones of elements, its problems, and an options dialog per element.
// The player's elements also set the side panel; with the Floating look the ones it can't show are marked.
Item {
    id: root

    required property string surfaceId
    property string title: ""
    property Component preview: null
    property size previewSize: Qt.size(1, 1)
    // the element whose options dialog is open
    property string optionsId: ""
    // opening another surface (Customize from a view) closes the last element's options
    onSurfaceIdChanged: optionsId = ""
    property int revision: 0

    readonly property var surface: UiConfig.surface(surfaceId) ?? ({
            "zones": {}
        })
    readonly property var zoneMeta: UiConfig.zonesOf(surfaceId)
    readonly property var problems: UiConfig.problems(surfaceId)
    readonly property bool floatingPlayer: surfaceId === "bar" && UiConfig.floatingLook
    readonly property var target: findInstance(optionsId)
    // reads revision so a refused move rebuilds the rows
    readonly property var editorZones: revision >= 0 ? zoneMeta.map(z => zoneModel(z)) : []

    function zoneInfo(zoneId) {
        return zoneMeta.find(z => z.id === zoneId) ?? null;
    }

    // what the zone accepts, by type: {type: {group, options}}
    function accepted(zoneId) {
        const out = {};
        for (const t of UiConfig.typesFor(surfaceId, zoneId))
            out[t.type] = t;
        return out;
    }

    function placeable(zone, entry) {
        return zone.overflows && entry !== undefined && ["transport", "buttons", "actions"].indexOf(entry.group) >= 0;
    }

    function hasOptions(zone, entry) {
        return placeable(zone, entry) || Object.keys(entry?.options ?? {}).some(k => k === "template" || Array.isArray(entry.options[k].values));
    }

    function summary(zone, entry, inst) {
        const parts = [];
        if (placeable(zone, entry))
            parts.push(optionsPage.placementLabel(inst.placement));
        for (const key of Object.keys(inst.options ?? {})) {
            if (typeof inst.options[key] === "boolean") {
                if (inst.options[key] && optionsPage.blocker(key, inst.options) === "")
                    parts.push(optionsPage.optionName(key));
            } else if (Array.isArray(entry?.options?.[key]?.values)) {
                parts.push(UiConfig.optionLabel(inst.options[key]));
            } else if (key === "template") {
                parts.push(inst.options.template);
            }
        }
        return parts.join(" · ");
    }

    // what the Floating look does with an element of the player, as a line under its name
    function floatingNote(zone, inst) {
        if (UiConfig.floatingLook && inst.type === "dock" && surfaceId !== "bar")
            return I18n.tr("Hidden with the floating player", "note under Move to side in a full view while the look is Floating");
        if (!floatingPlayer)
            return "";
        switch (UiConfig.floatingUse(zone.id, inst.type)) {
        case "none":
            return I18n.tr("Not shown by the floating player", "note under a player element the floating look has no place for");
        case "merged":
            return I18n.tr("Shown as the floating player's side panel button", "note under the lyrics or queue element of the player");
        case "fills":
            return I18n.tr("Shows the progress in the floating player", "note under the seekbar element of the player");
        }
        return "";
    }

    function rowOf(zone, types, inst) {
        if (!UiConfig.isKnown(inst.type))
            return {
                "title": inst.type,
                "icon": "help",
                "subtitle": I18n.tr("Not available in this version", "an element saved by a newer version of the app"),
                "dimmed": true,
                "hideable": false
            };
        const entry = types[inst.type];
        return {
            "title": UiConfig.elementLabel(inst.type),
            "icon": UiConfig.elementIcon(inst.type),
            "subtitle": [floatingNote(zone, inst), summary(zone, entry, inst)].filter(t => t !== "").join(" · "),
            "hidden": inst.hidden,
            "hideable": inst.type !== "spacer",
            "hasOptions": hasOptions(zone, entry)
        };
    }

    // these draw the seek zone in a fixed arrangement, so only showing or hiding its parts means anything
    function fixedSeek(zoneId) {
        return zoneId === "seek" && surfaceId.startsWith("full");
    }

    function zoneModel(zone) {
        const types = accepted(zone.id);
        const fixed = fixedSeek(zone.id);
        return {
            "id": zone.id,
            "label": zone.label,
            "note": fixed ? I18n.tr("Placed by the style. They can be shown or hidden.", "layout editor note on the seekbar row") : "",
            "disabled": false,
            "addable": !fixed,
            "closed": fixed,
            // anything else in that row, from an older layout, can still leave it
            "rows": (surface.zones[zone.id] ?? []).map(inst => Object.assign(rowOf(zone, types, inst), fixed && ["elapsed", "seekbar", "duration"].indexOf(inst.type) >= 0 ? {
                    "removable": false,
                    "movable": false
                } : {}))
        };
    }

    function findInstance(id) {
        if (id === "")
            return null;
        for (const zone of zoneMeta) {
            const list = surface.zones[zone.id] ?? [];
            const index = list.findIndex(i => i.id === id);
            if (index >= 0)
                return {
                    "zone": zone,
                    "index": index,
                    "instance": list[index],
                    "entry": accepted(zone.id)[list[index].type]
                };
        }
        return null;
    }

    function zonesCopy() {
        return JSON.parse(JSON.stringify(surface.zones));
    }

    function write(zones) {
        UiConfig.setSurface(surfaceId, {
            "zones": zones
        });
    }

    function move(fromZone, fromIndex, toZone, toIndex) {
        const zones = zonesCopy();
        const inst = zones[fromZone]?.[fromIndex];
        if (!inst)
            return;
        if (fromZone !== toZone && !UiConfig.accepts(surfaceId, toZone, zones[toZone] ?? [], inst.type)) {
            revision++;
            Router.notify(I18n.tr("%1 can't go in %2", "toast when an element is dropped on a zone that doesn't take it; %1 is the element, %2 the zone").arg(UiConfig.elementLabel(inst.type)).arg(zoneInfo(toZone)?.label ?? toZone));
            return;
        }
        zones[fromZone].splice(fromIndex, 1);
        zones[toZone].splice(toIndex, 0, inst);
        write(zones);
    }

    function setHidden(zone, index, hidden) {
        const zones = zonesCopy();
        if (!zones[zone]?.[index])
            return;
        zones[zone][index].hidden = hidden;
        write(zones);
    }

    function updateInstance(inst) {
        const found = findInstance(inst.id);
        if (!found)
            return;
        const zones = zonesCopy();
        zones[found.zone.id][found.index] = inst;
        write(zones);
    }

    function remove(zone, index) {
        const before = zonesCopy();
        const inst = before[zone]?.[index];
        if (!inst)
            return;
        const label = UiConfig.isKnown(inst.type) ? UiConfig.elementLabel(inst.type) : inst.type;
        const zones = zonesCopy();
        zones[zone].splice(index, 1);
        write(zones);
        Router.offerUndo(I18n.tr("Removed %1", "toast after removing an element from a now-playing surface, %1 is the element").arg(label), () => write(before));
    }

    function openPicker(zoneId) {
        const types = UiConfig.typesFor(surfaceId, zoneId);
        const groups = [["trackInfo", I18n.tr("Track info", "element picker group")], ["transport", I18n.tr("Playback", "element picker group: transport and seek")], ["buttons", I18n.tr("Buttons", "element picker group")], ["actions", I18n.tr("Track actions", "element picker group")], ["layout", I18n.tr("Layout", "element picker group: spacer and divider")]];
        addSheet.sections = groups.map(g => ({
                    "title": g[1],
                    "items": types.filter(t => (t.group === "seek" ? "transport" : t.group) === g[0]).map(t => ({
                                "label": t.label,
                                "icon": t.icon,
                                "value": t.type
                            }))
                }));
        addSheet.zoneId = zoneId;
        addSheet.opened = true;
    }

    function add(zoneId, type) {
        const zones = zonesCopy();
        zones[zoneId] = (zones[zoneId] ?? []).concat([
            {
                "type": type,
                "hidden": false,
                "placement": "auto",
                "options": {}
            }
        ]);
        write(zones);
    }

    // later: clearing it now would re-evaluate target inside its own update
    onTargetChanged: {
        if (!target && optionsId !== "")
            Qt.callLater(() => optionsId = "");
    }

    SettingsPage {
        id: page

        SurfaceCard.Preview {
            width: parent.width
            height: Math.min(implicitHeight, root.height / 3)
            preview: root.preview
            previewSize: root.previewSize
        }

        SettingsCard {
            visible: root.problems.length > 0

            Repeater {
                model: root.problems

                SettingsRow {
                    required property string modelData
                    title: modelData
                    searchable: false
                    iconName: "warning"
                    iconColor: Theme.error
                }
            }
        }

        SettingsCard {
            visible: root.surfaceId !== "bar"

            SettingsToggleRow {
                text: I18n.tr("Center title and artist", "now playing editor setting")
                checked: UiConfig.titleCentered(root.surfaceId)
                onToggled: value => UiConfig.setSurface(root.surfaceId, {
                        "zones": root.zonesCopy(),
                        "centerTitle": value
                    })
            }
        }

        SettingsPageIntro {
            text: I18n.tr("Drag to reorder or move between zones. Select an element for its options.", "now playing editor hint")
        }

        DZoneEditor {
            flickable: page
            rowColor: SettingsMetrics.rowColor
            zones: root.editorZones
            onMoved: (fromZone, fromIndex, toZone, toIndex) => root.move(fromZone, fromIndex, toZone, toIndex)
            onRemoved: (zone, index) => root.remove(zone, index)
            onHiddenToggled: (zone, index, hidden) => root.setHidden(zone, index, hidden)
            onOptionsRequested: (zone, index) => root.optionsId = root.surface.zones[zone][index].id
            onAddRequested: zone => root.openPicker(zone)
        }

        SettingsCard {
            SettingsRow {
                title: I18n.tr("Reset", "button that restores the defaults")
                searchable: false
                iconName: "restart_alt"
                clickable: true
                onClicked: resetDialog.ask()
            }
        }
    }

    PickerSheet {
        id: addSheet
        property string zoneId: ""
        title: I18n.tr("Add element", "button under a zone in a layout editor")
        onPicked: value => root.add(addSheet.zoneId, value)
    }

    ConfirmDialog {
        id: resetDialog
        host: root
        title: I18n.tr("Reset %1?", "reset one now-playing surface confirmation title, %1 is the surface").arg(root.title)
        supportingText: I18n.tr("Resets its elements.", "reset a now-playing surface confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: UiConfig.resetSurface(root.surfaceId)
    }

    ElementOptionsDialog {
        id: optionsPage
        host: root
        instance: root.target?.instance ?? null
        placeable: root.target ? root.placeable(root.target.zone, root.target.entry) : false
        schema: root.target?.entry?.options ?? ({})
        onEdited: inst => root.updateInstance(inst)
        onRejected: root.optionsId = ""
    }

    // a dialog that closes itself drops a plain binding of opened
    Binding {
        target: optionsPage
        property: "opened"
        value: root.target !== null
    }
}
