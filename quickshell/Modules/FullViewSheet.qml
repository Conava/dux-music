pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Templates as T
import qs.Common
import qs.DCommon.Widgets

// The narrow full view's lyrics and queue: a bottom sheet with their tabs over the dimmed player, in the look and motion
// of DBottomSheet, which has no room for tabs above its scrolling content. It fills the view; the owner opens and closes it.
Item {
    id: root

    property bool open: false
    property bool wide: false
    property bool animated: false
    // takes the focus back when what opened the sheet is gone
    property Item home: null

    readonly property var tabs: UiConfig.lyricsOn ? ["lyrics", "queue"] : ["queue"]
    readonly property real openness: Math.max(0, Math.min(1, slide.value))
    // up over the player's controls, and staying
    readonly property bool covers: open && openness === 1

    property Item _opener: null
    property int _openerReason: Qt.OtherFocusReason
    // read as the sheet opens: the opener loses it once the player under the sheet is disabled
    property bool _openerByKeys: false

    signal dismissed

    function takeFocus(reason: int): void {
        const target = tabBar.visible ? tabBar : handle;
        target.forceActiveFocus(reason);
    }

    function _moveFocus(): void {
        if (open) {
            takeFocus(_openerByKeys ? Qt.TabFocusReason : Qt.PopupFocusReason);
            return;
        }
        const back = _opener?.visible && _opener.enabled ? _opener : home;
        back?.forceActiveFocus(_openerReason);
        _opener = null;
    }

    visible: open || openness > 0
    Accessible.role: Accessible.Dialog
    Accessible.name: I18n.tr("Lyrics and queue", "window header button showing the lyrics and queue beside the pages")

    onOpenChanged: {
        // the view opening with the sheet up keeps the focus itself
        if (parent?.visible) {
            if (open) {
                _opener = Window.activeFocusItem;
                _openerReason = (_opener as T.Control)?.focusReason ?? Qt.OtherFocusReason;
                _openerByKeys = (_opener as T.Control)?.visualFocus ?? false;
            }
            Qt.callLater(_moveFocus);
        }
        slide.open = open;
    }

    FullViewOpenness {
        id: slide
        form: root.wide ? 1 : 0
        animated: root.animated
        duration: Theme.expressiveDurations.expressiveDefaultSpatial
        curve: Theme.expressiveCurves.expressiveDefaultSpatial
    }

    Rectangle {
        objectName: "fullScrim"
        anchors.fill: parent
        color: Theme.backdropColor
        opacity: Theme.scrimAlpha * root.openness
    }

    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.AllButtons
        hoverEnabled: true
        onClicked: root.dismissed()
        onWheel: wheel => wheel.accepted = true
    }

    Rectangle {
        id: surface
        objectName: "fullSheet"
        y: Math.round(root.height - height * root.openness)
        width: parent.width
        height: Math.round(root.height * PlayerMetrics.fullSheetShare)
        topLeftRadius: Theme.cornerRadiusXL
        topRightRadius: Theme.cornerRadiusXL
        // it hides what is under it, whatever the window's opacity
        color: Theme.withAlpha(ArtColors.cardColor, 1)
        border.width: Theme.layerOutlineWidth
        border.color: Theme.outlineMedium
        enabled: root.open

        MouseArea {
            anchors.fill: parent
            acceptedButtons: Qt.AllButtons
            hoverEnabled: true
            onWheel: wheel => wheel.accepted = true
        }

        Column {
            id: grip
            objectName: "fullSheetGrip"
            width: parent.width

            StyledButton {
                id: handle
                objectName: "fullSheetHandle"
                width: parent.width
                height: Theme.minimumTouchTargetSize
                color: "transparent"
                Accessible.name: I18n.tr("Close lyrics and queue", "full view: the bottom sheet's handle")
                onClicked: root.dismissed()

                Rectangle {
                    anchors.centerIn: parent
                    width: Theme.bottomSheetHandleWidth
                    height: Theme.bottomSheetHandleHeight
                    radius: Theme.fullRadius(width, height)
                    color: handle.hovered || handle.visualFocus ? Theme.surfaceVariantText : Theme.onSurfaceVariant_40

                    FocusRing {
                        visible: handle.visualFocus
                    }
                }
            }

            DTabBar {
                id: tabBar
                objectName: "fullTabs"
                x: Theme.spacingL
                width: parent.width - Theme.spacingL * 2
                visible: root.tabs.length > 1
                tabHeight: Theme.buttonHeightS
                showIcons: false
                showDivider: false
                model: root.tabs.map(type => ({
                            "text": UiConfig.elementLabel(type)
                        }))
                currentIndex: Math.max(0, root.tabs.indexOf(Router.lastViewPane))
                onTabClicked: index => Router.setViewPanes([root.tabs[index]])
            }

            DragHandler {
                target: null
                xAxis.enabled: false
                onCentroidChanged: {
                    if (active)
                        slide.hold(1 - Math.max(0, centroid.scenePosition.y - centroid.scenePressPosition.y) / surface.height);
                }
                onGrabChanged: transition => {
                    switch (transition) {
                    case PointerDevice.UngrabExclusive:
                        if (1 - slide.value >= PlayerMetrics.fullSheetDismissShare)
                            root.dismissed();
                        else
                            slide.settle();
                        return;
                    case PointerDevice.CancelGrabExclusive:
                        slide.settle();
                        return;
                    }
                }
            }
        }

        FullViewPanes {
            objectName: "fullArea"
            y: grip.height + Theme.spacingXS
            width: parent.width
            height: Math.max(0, parent.height - y)
            // it moves with the sheet, which it stays in until that is gone
            open: root.visible
            current: Router.lastViewPane
            onCard: true
        }
    }
}
