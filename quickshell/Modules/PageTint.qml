import QtQuick
import qs.Common
import "../Common/Scheme.js" as Scheme

// A fade from a cover's colour into the page at its top. `scroll` is how far the page's list has moved up, so
// the tint leaves with the header. Never takes input.
Item {
    id: root

    // a colour string; "" for none
    property string seed: ""
    property real scroll: 0

    readonly property bool shown: seed !== "" && UiConfig.pageTinted
    // the seed scheme's primaryContainer, which stays grey for a grey cover; kept while the tint fades out
    readonly property color tint: seed !== "" ? Scheme.primaryContainer(seed, Theme.isLightMode, true) : held
    property color held: "transparent"
    readonly property real gone: Math.min(1, Math.max(0, scroll) / PlayerMetrics.pageTintHeight)

    onTintChanged: {
        if (seed !== "")
            held = tint;
    }

    anchors.left: parent.left
    anchors.right: parent.right
    anchors.top: parent.top
    height: PlayerMetrics.pageTintHeight
    visible: fill.opacity > 0 && gone < 1
    enabled: false
    Accessible.ignored: true

    // a colour known when the page is built shows at once; one that arrives later fades in. The fade moves inside
    // the rectangle, so its corners stay on the page's rounded ones while the list scrolls.
    Rectangle {
        id: fill
        anchors.fill: parent
        radius: PlayerMetrics.paneRadius
        opacity: root.shown ? 1 : 0

        property color shade: root.tint

        // only a colour already showing cross-fades to the next
        Behavior on shade {
            enabled: Theme.animationsEnabled && fill.opacity > 0
            ColorAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }
        Behavior on opacity {
            enabled: Theme.animationsEnabled
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }
        gradient: Gradient {
            GradientStop {
                position: 0
                color: Qt.alpha(fill.shade, PlayerMetrics.pageTintAlpha * (1 - root.gone))
            }
            GradientStop {
                position: 1 - root.gone
                color: Qt.alpha(fill.shade, 0)
            }
        }
    }
}
