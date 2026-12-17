import QtQuick

// A count read from `width + Router.pageWidthAhead` changes once when the rail or side panel starts to move, not on every frame. The
// two move separately, so the sum is read once both have landed. For counts and layout flips that rebuild or reflow
// what a page shows; sizes follow the width.
QtObject {
    id: count

    required property Item item
    readonly property real wanted: item ? item.width + (item.visible ? Router.pageWidthAhead : 0) : 0
    property real width: wanted

    function land(): void {
        if (!item)
            return;
        width = wanted;
    }

    onWantedChanged: {
        if (Math.abs(wanted - width) < 0.5)
            return;
        if (Router.pageWidthAhead === 0)
            width = wanted;
        else
            Qt.callLater(count.land);
    }
    Component.onCompleted: width = wanted
}
