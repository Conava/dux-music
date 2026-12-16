import QtQuick
import qs.Common
import qs.Services
import qs.Widgets

// The cover in transit between the player's cover and the full view's, standing in for both while the surface
// moves. progress 0 is on `from`, 1 on `to`; its shape turns from a circle into the target's.
Item {
    id: root

    property Item from: null
    property DArtShape to: null
    property real progress: 0
    // how far the target's place is trusted: a view that isn't built yet leaves the cover on its source
    property real aim: 0

    property rect start
    property rect end
    readonly property real k: progress * aim

    function place(item: Item): rect {
        const a = mapFromItem(item, 0, 0);
        const b = mapFromItem(item, item.width, item.height);
        return Qt.rect(a.x, a.y, b.x - a.x, b.y - a.y);
    }

    // follows whatever moves, the page's pill and the view's own entry included
    function follow(): void {
        if (from)
            start = place(from);
        end = to && to.visible && to.width > 0 ? place(to) : start;
    }

    Component.onCompleted: follow()

    FrameAnimation {
        running: true
        onTriggered: root.follow()
    }

    DArtShape {
        x: root.start.x + (root.end.x - root.start.x) * root.k
        y: root.start.y + (root.end.y - root.start.y) * root.k
        width: root.start.width + (root.end.width - root.start.width) * root.k
        height: width
        shape: root.to?.shape ?? "rounded"
        morph: root.k * (root.to?.morph ?? 1)
        spin: root.to?.spin ?? 0
        radius: root.end.width > 0 ? (root.to?.radius ?? 0) / root.end.width * width : 0
        // a view with no cover to land on lets it go with the pill
        opacity: root.to === null || (root.to.visible && root.to.width > 0) ? 1 : 0

        Behavior on opacity {
            enabled: Theme.animationsEnabled
            NumberAnimation {
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
            }
        }

        AlbumArt {
            anchors.fill: parent
            radius: 0
            item: PlayerService.current
        }
    }
}
