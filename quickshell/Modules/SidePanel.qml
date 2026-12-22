pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// The main window's side panel beside the pages: the queue or the lyrics (Router.panel).
Item {
    id: root

    // in the order of the bar's buttons; both always offered here, as the bar's buttons open either
    readonly property var views: UiConfig.panes
    readonly property var labels: ({
            "queue": {
                "text": I18n.tr("Queue", "the play queue: panel, toggle"),
                "icon": "queue_music"
            },
            "lyrics": {
                "text": I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab"),
                "icon": "lyrics"
            }
        })

    // off while the player's bar has both buttons
    property bool switchable: true
    // without it the close button shares the pane's first row
    readonly property real cornerWidth: switchable ? 0 : close.width + close.anchors.rightMargin
    readonly property real cornerCentre: switcher.y + switcher.height / 2

    // keeps the closed pane on screen while the panel slides away
    readonly property string routed: Router.panel
    property string shown: routed !== "" ? routed : "queue"

    onRoutedChanged: {
        if (routed !== "")
            shown = routed;
    }

    function takeFocus() {
        if (switcher.visible)
            switcher.requestFocus(false);
        else
            close.forceActiveFocus(Qt.TabFocusReason);
    }

    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    DButtonGroup {
        id: switcher
        objectName: "panelSwitcher"
        visible: root.switchable
        anchors.top: parent.top
        anchors.topMargin: Theme.spacingL
        anchors.horizontalCenter: parent.horizontalCenter
        size: "small"
        checkEnabled: false
        model: root.views.map(v => root.labels[v])
        currentIndex: root.views.indexOf(root.shown)
        onSelectionChanged: (index, selected) => {
            if (selected)
                Router.panel = root.views[index];
        }
    }

    DActionButton {
        id: close
        objectName: "panelClose"
        // above the panes, which reach up beside it without the switcher
        z: 1
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingM
        anchors.verticalCenter: switcher.verticalCenter
        iconName: "close"
        tooltipText: I18n.tr("Close panel", "side panel close button")
        Accessible.name: tooltipText
        onClicked: Router.panel = ""
    }

    PaneSwap {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: root.switchable ? switcher.bottom : parent.top
        anchors.bottom: parent.bottom
        anchors.topMargin: root.switchable ? Theme.spacingS : 0
        current: root.shown
        order: root.views
        sources: ({
                "lyrics": lyrics,
                "queue": queue
            })
    }

    Component {
        id: queue
        QueueList {
            cornerWidth: root.cornerWidth
            cornerCentre: root.cornerCentre
        }
    }

    Component {
        id: lyrics
        LyricsView {
            cornerWidth: root.cornerWidth
            cornerCentre: root.cornerCentre
        }
    }
}
