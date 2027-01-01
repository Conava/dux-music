import QtQuick

// A view's claim on libraries' recommendations: an answer the daemon is still working on is asked for again only while
// a view that shows it is `active`.
QtObject {
    id: root

    property var libraries: []
    property bool active: false
    // a string, so another list of the same libraries changes nothing
    readonly property string wanted: active ? libraries.join("\n") : ""
    property string _held: ""

    onWantedChanged: _sync(wanted)
    Component.onCompleted: _sync(wanted)
    Component.onDestruction: _sync("")

    function _sync(next) {
        if (next === _held)
            return;
        const before = _held;
        _held = next;
        OnlineCatalogService.watchRecommendations(before, -1);
        OnlineCatalogService.watchRecommendations(next, 1);
    }
}
