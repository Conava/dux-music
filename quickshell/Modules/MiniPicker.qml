pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Common as DC
import qs.DCommon.Widgets
import qs.Widgets

// Add to playlist inside the mini player: the playlists of the add to playlist dialog in a popup above its button.
// Fills the window, so a press outside closes it.
FocusScope {
    id: root

    // the popup grows from it and gives the focus back to it
    required property DActionButton button
    // what stays free below the popup
    required property real bottomSpace
    property bool opened: false
    property bool naming: false
    // Registers all four before the first resize. Qt before 6.8.5 and 6.9.3 crashes when the list's scrollbar is the
    // first to read x and y while the width changes (QTBUG-138056).
    readonly property rect geometry: Qt.rect(x, y, width, height)

    function open() {
        naming = false;
        view.contentY = 0;
        opened = true;
        list.refresh();
        if (Theme.animationsEnabled)
            grow.restart();
        // later: the rows exist once the popup is visible
        Qt.callLater(focusFirst);
    }

    function close() {
        if (!opened)
            return;
        const held = activeFocus;
        opened = false;
        naming = false;
        if (held)
            button.forceActiveFocus(Qt.TabFocusReason);
    }

    // opened by the pointer, the first row has the focus without showing it
    function focusFirst() {
        step(content, true, button.visualFocus ? Qt.TabFocusReason : Qt.PopupFocusReason);
    }

    // to the next or previous row, staying in the popup
    function step(from, forward, reason) {
        let item = from;
        for (let tries = 0; item && tries < 64; tries++) {
            item = item.nextItemInFocusChain(forward);
            for (let p = item; p; p = p.parent) {
                if (p === content) {
                    item.forceActiveFocus(reason);
                    const at = item.mapToItem(content, 0, 0);
                    view.revealRange(at.y, at.y + item.height);
                    return;
                }
            }
        }
    }

    function create() {
        const name = nameField.text.trim();
        if (name === "" || PlayerService.current === null)
            return;
        PlaylistService.createPlaylist(name, "", id => list.load(id), [PlayerService.current], "");
        naming = false;
        Qt.callLater(focusFirst);
    }

    enabled: opened

    readonly property string trackKey: PlayerService.currentKey
    onTrackKeyChanged: close()

    readonly property EscapeLayer _escapeLayer: EscapeLayer {
        owner: root
        active: root.opened
        onEscaped: root.close()
    }

    // Tab goes round the rows instead of to the controls behind the popup
    Keys.onTabPressed: step(Window.activeFocusItem, true, Qt.TabFocusReason)
    Keys.onBacktabPressed: step(Window.activeFocusItem, false, Qt.BacktabFocusReason)
    Keys.onUpPressed: step(Window.activeFocusItem, false, Qt.TabFocusReason)
    Keys.onDownPressed: step(Window.activeFocusItem, true, Qt.TabFocusReason)

    // a press outside closes and does nothing else
    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.AllButtons
        onPressed: root.close()
    }

    Item {
        id: popup
        objectName: "miniPicker"

        readonly property real edge: Theme.spacingL
        // the button's far side from the window's right edge, which the popup lines up with
        // read again on each open and resize, since mapToItem doesn't update by itself
        readonly property real buttonInset: root.opened && root.width > 0 ? root.width - root.button.mapToItem(root, root.button.width, 0).x : 0

        width: Math.min(PlayerMetrics.miniPickerWidth, root.width - edge * 2)
        height: Math.min(content.implicitHeight + heading.height + Theme.spacingXS * 2, root.height - root.bottomSpace - edge)
        x: root.width - width - Math.max(edge, Math.min(buttonInset, root.width - edge - width))
        y: root.height - root.bottomSpace - height
        opacity: root.opened ? 1 : 0
        // from the moment it opens, or its rows can't take the focus
        visible: root.opened || opacity > 0

        transform: Scale {
            id: scaling
            origin.x: popup.width - (popup.buttonInset + root.button.width / 2 - (root.width - popup.x - popup.width))
            origin.y: popup.height
            yScale: xScale
        }

        NumberAnimation {
            id: grow
            target: scaling
            property: "xScale"
            from: PlayerMetrics.miniPickerEnterScale
            to: 1
            duration: Theme.expressiveDurations.expressiveFastSpatial
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.expressiveFastSpatial
        }

        Behavior on opacity {
            enabled: Theme.animationsEnabled
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: root.opened ? Theme.expressiveCurves.expressiveEffects : Theme.expressiveCurves.emphasizedAccel
            }
        }

        DC.ElevationShadow {
            anchors.fill: surface
            level: Theme.elevationLevel3
            fallbackOffset: Theme.spacingXS
            targetRadius: surface.radius
            targetColor: surface.color
            shadowEnabled: Theme.elevationEnabled
        }

        Rectangle {
            id: surface
            anchors.fill: parent
            radius: Theme.cornerRadiusL
            color: Theme.surfaceContainerHigh
        }

        // nothing under the popup takes a click or the wheel
        MouseArea {
            anchors.fill: parent
            acceptedButtons: Qt.AllButtons
            onWheel: event => event.accepted = true
        }

        StyledText {
            id: heading
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.margins: Theme.spacingXS
            leftPadding: Theme.spacingM
            rightPadding: Theme.spacingM
            topPadding: Theme.spacingS
            bottomPadding: Theme.spacingS
            text: I18n.tr("Add to playlist", "selection bar action")
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            horizontalAlignment: Text.AlignLeft
            elide: Text.ElideRight
        }

        DFlickable {
            id: view
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: heading.bottom
            anchors.bottom: parent.bottom
            anchors.margins: Theme.spacingXS
            anchors.topMargin: 0
            clip: true
            contentWidth: width
            contentHeight: content.implicitHeight

            Column {
                id: content
                width: view.width
                spacing: Theme.groupedListGap

                DTextField {
                    id: nameField
                    width: parent.width
                    visible: root.naming
                    outlined: true
                    leftIconName: "add"
                    labelText: I18n.tr("Name", "a name: field label, sort key")
                    onAccepted: root.create()
                }

                PlaylistPickList {
                    id: list
                    width: parent.width
                    // nothing to tick while the popup is away
                    tracks: popup.visible && PlayerService.current ? [PlayerService.current] : []
                    newRowShown: !root.naming
                    rowHeight: PlayerMetrics.miniPickerRowHeight
                    rowColor: "transparent"
                    onNewRequested: {
                        root.naming = true;
                        nameField.text = "";
                        nameField.forceActiveFocus();
                    }
                }
            }
        }
    }
}
