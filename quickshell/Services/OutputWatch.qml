import QtQuick

// A view's claim on the list of outputs, asked from the daemon once one is `active`: listing them starts mpv.
QtObject {
    id: root

    property bool active: false
    property bool _held: false

    onActiveChanged: _sync(active)
    Component.onCompleted: _sync(active)
    Component.onDestruction: _sync(false)

    function _sync(on) {
        if (on === _held)
            return;
        _held = on;
        OutputService.watchOutputs(on);
    }
}
