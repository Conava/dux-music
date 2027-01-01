import QtQuick
import qs.Common
import qs.Modules.Settings
import qs.Services
import qs.DCommon.Widgets

// A Home shelf in edit mode: an outlined frame with a bar of its own (drag handle, name, Type, Style, hide, remove)
// over the live shelf. Outside edit mode it is only the shelf. The shelf goes in as the child; the frame sizes
// itself from `bodyHeight`, the visible height of that child.
Item {
    id: root

    property bool editing: false
    property string title: ""
    property string subtitle: ""
    // the online service all of the shelf comes from, ""
    property string badge: ""
    property string iconName: ""
    property bool known: true
    property bool hidden: false
    // why Home leaves a shelf out that isn't hidden, "" when it shows it
    property string note: ""
    property bool hasStyle: false
    property real bodyHeight: 0
    // set by Home during a drag: how far from its place in the column the frame is drawn, eased unless it follows the
    // pointer
    property real offset: 0
    property bool follows: false
    // drawn over the others, from the start of its drag until another one starts
    property bool lifted: false
    readonly property bool dragging: handleDrag.active
    default property alias content: body.data
    readonly property real padding: editing ? Theme.spacingM : 0
    readonly property real barHeight: editing ? bar.height + Theme.spacingS : 0

    signal dragStarted
    // translation is the pointer's move since the press, sceneY where it is now
    signal dragMoved(real translation, real sceneY)
    signal dragEnded
    signal dragCanceled
    // a key step on the handle: -1 up, 1 down
    signal stepRequested(int delta)
    signal typeRequested
    signal styleRequested
    signal hideToggled(bool hidden)
    signal removeRequested

    implicitHeight: padding * 2 + barHeight + Math.max(bodyHeight, editing && (hidden || note !== "" || !known) ? Theme.spacingL : 0)
    height: implicitHeight
    z: lifted ? 1 : 0
    transform: Translate {
        y: root.offset
    }

    Behavior on offset {
        enabled: !root.follows && Theme.animationsEnabled
        NumberAnimation {
            duration: Theme.expressiveDurations.expressiveDefaultSpatial
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
        }
    }

    // moves the frame without easing
    function jump(to) {
        const was = follows;
        follows = true;
        offset = to;
        follows = was;
    }

    Rectangle {
        anchors.fill: parent
        visible: root.editing
        radius: Theme.groupedListOuterRadius
        color: root.dragging ? Theme.surfaceContainerLow : "transparent"
        border.width: Theme.outlineWidth
        border.color: root.dragging ? Theme.primary : Theme.outlineVariant
    }

    Row {
        id: bar
        visible: root.editing
        // disabling drops the keyboard focus, which hiding alone leaves on a handle or button
        enabled: root.editing
        x: root.padding
        y: root.padding
        width: parent.width - root.padding * 2
        height: Theme.buttonHeightS
        spacing: Theme.spacingS

        Item {
            id: handle
            width: Theme.iconSizeLarge
            height: parent.height
            activeFocusOnTab: true
            Accessible.role: Accessible.Button
            Accessible.name: I18n.tr("Move %1", "accessible name of a home shelf's drag handle, %1 is the shelf").arg(root.title)
            Keys.onUpPressed: root.stepRequested(-1)
            Keys.onDownPressed: root.stepRequested(1)

            Rectangle {
                anchors.fill: parent
                radius: height / 2
                color: Theme.secondaryContainer
                opacity: hover.hovered || handleDrag.active || handle.activeFocus ? 1 : 0

                Behavior on opacity {
                    enabled: Theme.animationsEnabled
                    NumberAnimation {
                        duration: Theme.expressiveDurations.expressiveFastEffects
                    }
                }
            }

            DIcon {
                anchors.centerIn: parent
                name: "drag_indicator"
                size: Theme.iconSize
                color: hover.hovered || handleDrag.active ? Theme.onSecondaryContainer : Theme.surfaceVariantText
            }

            // the hand shows before the press: a drag handler's own cursor only applies once it is dragging
            HoverHandler {
                id: hover
                cursorShape: handleDrag.active ? Qt.ClosedHandCursor : Qt.OpenHandCursor
            }

            DragHandler {
                id: handleDrag
                target: null
                xAxis.enabled: false
                // a cancelled grab reports inactive before canceled, so the end waits for that
                function end() {
                    if (!active)
                        root.dragEnded();
                }
                onActiveChanged: {
                    if (!active) {
                        Qt.callLater(handleDrag.end);
                        return;
                    }
                    handle.forceActiveFocus(Qt.MouseFocusReason);
                    root.dragStarted();
                }
                onCanceled: root.dragCanceled()
                onTranslationChanged: if (active)
                    root.dragMoved(translation.y, centroid.scenePosition.y)
            }
        }

        Column {
            width: Math.max(0, parent.width - handle.width - actions.width - (tag.visible ? tag.width + parent.spacing : 0) - parent.spacing * 2)
            anchors.verticalCenter: parent.verticalCenter

            StyledText {
                width: parent.width
                text: root.known ? root.title : I18n.tr("Not available in this version", "editor row of an element saved by a newer version")
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: root.hidden || root.note !== "" || !root.known ? Theme.surfaceVariantText : Theme.surfaceText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
            }

            StyledText {
                width: parent.width
                visible: text !== ""
                text: root.hidden ? I18n.tr("Hidden", "home shelf in edit mode: not shown on Home") : root.note || root.subtitle
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.surfaceVariantText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
            }
        }

        ServiceTag {
            id: tag
            objectName: "shelfBadge"
            anchors.verticalCenter: parent.verticalCenter
            visible: root.badge !== ""
            text: root.badge
            iconName: OnlineCatalogService.serviceIcon
        }

        Row {
            id: actions
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingS

            DButton {
                visible: root.known
                text: I18n.tr("Type", "home edit mode: change what a shelf shows")
                iconName: "swap_horiz"
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: root.typeRequested()
            }

            DButton {
                visible: root.known && root.hasStyle
                text: I18n.tr("Style", "home edit mode: a shelf's layout and size")
                iconName: "tune"
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: root.styleRequested()
            }

            DIconButton {
                visible: root.known
                iconName: root.hidden ? "visibility_off" : "visibility"
                tooltipText: root.hidden ? I18n.tr("Show", "home edit mode: show a hidden shelf") : I18n.tr("Hide", "home edit mode: hide a shelf")
                Accessible.name: tooltipText
                onClicked: root.hideToggled(!root.hidden)
            }

            DIconButton {
                iconName: "delete"
                tooltipText: I18n.tr("Remove", "home edit mode: remove a shelf")
                Accessible.name: tooltipText
                onClicked: root.removeRequested()
            }
        }
    }

    Item {
        id: body
        x: root.padding
        y: root.padding + root.barHeight
        width: parent.width - root.padding * 2
        height: root.bodyHeight
        opacity: root.hidden ? 0 : 1
    }

    // the shelf under the bar is a picture of what Home shows: nothing in it reacts
    MouseArea {
        anchors.fill: body
        visible: root.editing
        acceptedButtons: Qt.AllButtons
        onWheel: wheel => wheel.accepted = false
    }
}
