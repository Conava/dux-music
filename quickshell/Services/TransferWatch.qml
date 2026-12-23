import QtQuick

// What a view shows of TransferService: the items ([{library, kind, id}]) and tracks ([{library, id}]) in view.
// It asks for them while `active`, and the service follows the daemon only while a watch exists. The service
// compares what is shown, so a new array with the same refs asks for nothing.
QtObject {
    id: root

    property var items: []
    property var tracks: []
    property bool active: true
    // whether the view shows which of the tracks are saved to a folder
    property bool saves: true
    // the key set the service last saw
    property string signature: ""

    // false until the creation has bound items, tracks and active: a half-bound watch would subscribe and let go again
    property bool _ready: false

    onItemsChanged: _sync()
    onTracksChanged: _sync()
    onActiveChanged: _sync()
    Component.onCompleted: {
        _ready = true;
        _sync();
    }
    Component.onDestruction: TransferService.unwatch(root)

    function _sync() {
        if (!_ready)
            return;
        if (active)
            TransferService.watch(root);
        else
            TransferService.unwatch(root);
    }
}
