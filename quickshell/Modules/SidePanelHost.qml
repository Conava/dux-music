pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services

// The side panel beside the page, or over it with a scrim on a compact window.
Item {
    id: host

    required property bool compact
    required property bool appShown
    // the page area's width in a window at the compact breakpoint, where the rail is narrow or gives way to a bar
    required property real compactMax
    // whether the panel shows its own lyrics and queue switcher
    required property bool switchable
    required property real fade

    readonly property real paneWidth: sideHost.width
    readonly property real reveal: sideHost.reveal
    readonly property real overlayMix: sideHost.overlayMix
    readonly property bool overlay: sideHost.overlay
    readonly property bool covering: sideHost.covering
    readonly property bool shown: sideHost.shown
    readonly property real dockedFull: sideHost.dockedFull

    function focusPanel() {
        sideHost.focusPanel();
    }

    // the side panel moves like the rail widening
    component SideMotion: NumberAnimation {
        duration: Theme.expressiveDurations.large
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.emphasized
    }

    Rectangle {
        anchors.fill: parent
        visible: sideHost.overlayMix > 0 && sideHost.reveal > 0
        radius: PlayerMetrics.paneRadius
        color: Theme.scrimColor
        opacity: Theme.scrimAlpha * sideHost.reveal * sideHost.overlayMix

        MouseArea {
            anchors.fill: parent
            enabled: sideHost.overlay
            onClicked: Router.panel = ""
        }
    }

    Rectangle {
        id: sideHost
        objectName: "sidePanelHost"
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        // covering the page, it ends above the pill
        anchors.bottomMargin: Router.pageEndInset * overlayMix
        // a compact window has no room beside the page, so the panel covers it. One the app opened is closed instead
        readonly property bool overlay: host.compact && !Router.panelAuto
        readonly property bool covering: overlay && Router.panel !== ""
        readonly property Component wanted: !host.appShown ? null : Router.panel !== "" ? panelComponent : null
        // keeps the outgoing panel on screen while the host closes
        property Component held: null
        readonly property Component content: wanted ?? held
        readonly property real dockedFull: PlayerMetrics.queueWidth
        // the content's width, apart from reveal: the panel slides in instead of reflowing as it grows
        readonly property real fullWidth: dockedFull + (coverWidth - dockedFull) * overlayMix
        readonly property bool shown: wanted !== null
        // animated instead of the width, so resizing the window doesn't make the panel trail behind
        property real reveal: shown && panelLoader.status === Loader.Ready ? 1 : 0
        // animated instead of the width for the same reason
        property real overlayMix: overlay ? 1 : 0
        // capped at the widest compact one, so widening settles beside the page without first growing
        readonly property real coverWidth: Math.min(parent.width, host.compactMax) - PlayerMetrics.compactPanelPeek
        property Item returnFocus: null

        width: (dockedFull + (coverWidth - dockedFull) * overlayMix) * reveal
        visible: shown || reveal > 0
        opacity: host.fade
        radius: PlayerMetrics.paneRadius
        color: SettingsMetrics.paneColor
        clip: true

        onWantedChanged: {
            if (wanted)
                held = wanted;
        }

        onCoveringChanged: {
            if (covering) {
                returnFocus = Window.activeFocusItem;
                // turning compact shows the panel's switcher in the same turn
                Qt.callLater(sideHost.focusPanel);
            } else if (Router.panel !== "") {
                // widened: that hides the header's panel button in the same turn
                Qt.callLater(sideHost.keepFocus);
            } else if (returnFocus) {
                // at once: a page field focused right after closing keeps the focus
                returnFocus.forceActiveFocus();
                returnFocus = null;
            }
        }

        function focusPanel() {
            if (covering)
                (panelLoader.item as SidePanel)?.takeFocus();
        }

        function keepFocus() {
            if (covering)
                return;
            if (returnFocus?.visible)
                returnFocus.forceActiveFocus();
            else
                (panelLoader.item as SidePanel)?.takeFocus();
            returnFocus = null;
        }

        readonly property EscapeLayer _escapeLayer: EscapeLayer {
            owner: sideHost
            active: sideHost.covering
            onEscaped: Router.panel = ""
        }

        Behavior on reveal {
            enabled: Theme.animationsEnabled && !Router.panelPlacing
            SideMotion {}
        }

        Behavior on overlayMix {
            enabled: Theme.animationsEnabled && sideHost.reveal > 0
            SideMotion {}
        }

        Loader {
            id: panelLoader
            // built off the main thread while closed (reveal waits for it)
            asynchronous: sideHost.reveal === 0 && !Router.panelPlacing
            anchors.left: parent.left
            anchors.top: parent.top
            height: sideHost.height
            width: sideHost.fullWidth
            active: sideHost.shown || sideHost.reveal > 0
            sourceComponent: sideHost.content
            onLoaded: {
                if (sideHost.covering)
                    (item as SidePanel)?.takeFocus();
            }
        }
    }

    Component {
        id: panelComponent
        SidePanel {
            objectName: "sidePanel"
            switchable: host.switchable
        }
    }
}
