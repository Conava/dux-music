import QtQuick

// A view's claim on the offline cache's status: it follows the changes only while a view is `active`.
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
        SettingsService.watchCache(on);
    }
}
