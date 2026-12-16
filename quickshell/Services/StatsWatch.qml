import QtQuick

// A view's claim on one statistics range of StatsService: while `active`, the range is kept up to date. Letting go
// (inactive, another range, destroyed) stops the requests for it.
QtObject {
    id: root

    property int days: 0
    property bool active: false
    // a failed request says nothing
    property bool quiet: false

    // the range currently held, 0 for none
    property int _held: 0
    // the quietness the held range was claimed with
    property bool _heldQuiet: false
    // false until creation has bound days and active: a half-bound claim would ask for the wrong range
    property bool _ready: false

    onDaysChanged: _sync()
    onActiveChanged: _sync()
    Component.onCompleted: {
        _ready = true;
        _sync();
    }
    Component.onDestruction: {
        if (_held > 0)
            StatsService.unwatchStats(_held, _heldQuiet);
    }

    function _sync() {
        if (!_ready)
            return;
        const wanted = active && days > 0 ? days : 0;
        if (wanted === _held)
            return;
        if (_held > 0)
            StatsService.unwatchStats(_held, _heldQuiet);
        _held = wanted;
        _heldQuiet = quiet;
        if (wanted > 0)
            StatsService.watchStats(wanted, quiet);
    }
}
