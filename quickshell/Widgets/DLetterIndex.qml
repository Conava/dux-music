pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets

// A column of letters that jumps to the first item of a letter in a list sorted by name. `model` is a list of
// {letter, first}; letters without items (first < 0) are dimmed and do nothing. When the height can't hold every
// letter, an even subset shows with a dot between groups; a dot picks the nearest letter that has items.
// The buttons take no focus: the list stays the keyboard target. The letter of the row at `position` is bold and
// zoomed; letters near the pointer grow like a dock's icons.
// Pressing anywhere on the column and dragging follows the pointer letter by letter, dots included, and past the ends
// or beside the column while held. The wheel over the column scrolls `view` the way it does over the view itself.
Item {
    id: root
    objectName: "letterIndex"

    property var model: []
    // the list row at the top of the view
    property int position: -1
    // the list or grid the letters scroll; it takes the wheel over the column
    property var view: null

    signal picked(int first)

    readonly property real itemWidth: Style.buttonHeightXS
    readonly property real itemHeight: Style.iconSize
    readonly property real itemGap: Style.spacingXXS
    readonly property int slots: Math.max(1, Math.floor((height + itemGap) / (itemHeight + itemGap)))
    readonly property var entries: layout(model, slots)
    readonly property bool animates: !Style.reduceMotion
    // the entry whose letter holds `position`: the last one starting at or before it
    readonly property int positionedAt: {
        let found = -1;
        for (let i = 0; i < model.length; i++) {
            const first = model[i].first;
            if (first < 0)
                continue;
            if (first > position)
                break;
            found = i;
        }
        return found;
    }
    // The letter last jumped to stays current while the view rests where the jump put it: the end of a list can't
    // bring the last letters to the top, so the row there names another letter.
    property int jumpedTo: -1
    property real jumpedY: 0
    property bool jumpSettled: false
    readonly property bool jumpHolds: jumpedTo >= 0 && (dragging || !jumpSettled || Math.abs((view?.contentY ?? 0) - jumpedY) < 2)
    // the letter under the pointer while dragging
    property int pointed: -1
    readonly property int currentAt: dragging && pointed >= 0 ? pointed : jumpHolds ? jumpedTo : positionedAt
    readonly property string currentLetter: model[currentAt]?.letter ?? ""
    readonly property real currentScale: 1.3
    readonly property real hoverScale: 0.5
    // how far from the pointer, in cells, a letter still grows
    readonly property real hoverReach: 2
    // Escape ends it for the rest of the press, whatever the handler still holds
    property bool cancelled: false
    readonly property bool dragging: drag.active && !cancelled
    readonly property real pointerY: dragging ? drag.centroid.position.y : hover.point.position.y
    // eases the zoom in and out as the pointer arrives and leaves; while over the column it follows the pointer
    property real hoverAmount: hover.hovered || dragging ? 1 : 0
    Behavior on hoverAmount {
        enabled: root.animates
        NumberAnimation {
            duration: Style.expressiveDurations.expressiveFastSpatial
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
        }
    }

    implicitWidth: itemWidth
    implicitHeight: Math.max(0, model.length * (itemHeight + itemGap) - itemGap)

    // [{dot, at}]: every letter when they fit, else k letters spread over the model with a dot (at the middle of
    // the span it stands for) between neighbours.
    function layout(letters, count) {
        const total = letters.length;
        const out = [];
        if (total <= count) {
            for (let i = 0; i < total; i++)
                out.push({
                    dot: false,
                    at: i
                });
            return out;
        }
        const shown = Math.max(1, Math.floor((count + 1) / 2));
        let previous = -1;
        for (let i = 0; i < shown; i++) {
            const at = shown === 1 ? 0 : Math.round(i * (total - 1) / (shown - 1));
            if (previous >= 0)
                out.push({
                    dot: true,
                    at: Math.floor((previous + at) / 2)
                });
            out.push({
                dot: false,
                at: at
            });
            previous = at;
        }
        return out;
    }

    // the model index of the letter nearest `at` that has items, -1 when none does
    function nearestIndex(at) {
        for (let d = 0; d < model.length; d++) {
            for (const i of [at - d, at + d]) {
                if (i >= 0 && i < model.length && model[i].first >= 0)
                    return i;
            }
        }
        return -1;
    }

    // the letter at height `y` of the column, a dot standing for its neighbours; ends clamp
    function letterAt(y) {
        if (entries.length === 0)
            return -1;
        const row = Math.floor(y / (itemHeight + itemGap));
        return nearestIndex(entries[Math.max(0, Math.min(entries.length - 1, row))].at);
    }

    function jump(index) {
        if (index < 0)
            return;
        picked(model[index].first);
        jumpedTo = index;
        jumpSettled = false;
        Qt.callLater(() => {
            jumpedY = view?.contentY ?? 0;
            jumpSettled = true;
        });
    }

    // at most one jump per frame, none while the pointer stays on its letter
    function follow() {
        const index = letterAt(drag.centroid.position.y);
        if (index < 0 || index === pointed)
            return;
        pointed = index;
        jump(index);
    }

    onModelChanged: jumpedTo = -1

    DragHandler {
        id: drag
        target: null
        dragThreshold: 0
        grabPermissions: PointerHandler.CanTakeOverFromItems
        onActiveChanged: {
            root.pointed = -1;
            root.cancelled = false;
            if (active)
                root.follow();
        }
    }

    // Escape ends a drag; losing the pointer ends it through the handler
    Shortcut {
        sequence: "Escape"
        enabled: root.dragging
        onActivated: root.cancelled = true
    }

    FrameAnimation {
        running: root.dragging
        onTriggered: root.follow()
    }

    WheelHandler {
        enabled: root.view !== null && root.view.wheelEnabled
        acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
        onWheel: event => root.view.forwardWheel(event)
        onActiveChanged: {
            if (!active)
                root.view.forwardWheelEnd();
        }
    }

    HoverHandler {
        id: hover
    }

    Column {
        id: column
        anchors.horizontalCenter: parent.horizontalCenter
        spacing: root.itemGap

        Repeater {
            model: root.entries

            StyledButton {
                id: cell
                required property var modelData
                readonly property var item: root.model[cell.modelData.at]
                readonly property bool dot: cell.modelData.dot
                readonly property bool current: !cell.dot && cell.modelData.at === root.currentAt
                readonly property real nearness: Math.max(0, 1 - Math.abs(root.pointerY - cell.y - cell.height / 2) / (cell.height * root.hoverReach))
                property real currentZoom: cell.current ? root.currentScale : 1
                Behavior on currentZoom {
                    enabled: root.animates
                    NumberAnimation {
                        duration: Style.expressiveDurations.expressiveFastSpatial
                        easing.type: Easing.BezierSpline
                        easing.bezierCurve: Style.expressiveCurves.expressiveFastSpatial
                    }
                }

                width: root.itemWidth
                height: root.itemHeight
                radius: Style.fullRadius(cell.width, cell.height)
                color: "transparent"
                focusPolicy: Qt.NoFocus
                enabled: cell.dot || (cell.item?.first ?? -1) >= 0
                Accessible.role: Accessible.Button
                Accessible.ignored: cell.dot
                Accessible.name: cell.dot ? "" : I18n.tr("Jump to %1", "letter index button, %1 is a letter").arg(cell.item?.letter ?? "")
                onClicked: root.jump(cell.dot ? root.nearestIndex(cell.modelData.at) : cell.modelData.at)

                StateLayer {
                    control: cell
                    stateColor: Style.primary
                }

                StyledText {
                    visible: !cell.dot
                    anchors.centerIn: parent
                    text: cell.item?.letter ?? ""
                    font.pixelSize: Style.fontSizeSmall
                    font.weight: cell.current ? Style.fontWeightBold : Style.fontWeightMedium
                    color: !cell.enabled ? Style.onSurface_38 : cell.current ? Style.primary : Style.onSurfaceVariant
                    scale: Math.max(cell.currentZoom, 1 + root.hoverScale * root.hoverAmount * cell.nearness * (cell.enabled ? 1 : 0))
                }

                Rectangle {
                    visible: cell.dot
                    anchors.centerIn: parent
                    width: Style.spacingXS
                    height: width
                    radius: width / 2
                    color: Style.onSurface_38
                }
            }
        }
    }
}
