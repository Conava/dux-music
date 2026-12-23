import QtQuick
import Quickshell

// A dialog or sheet built the first time it is used, so the page it belongs to opens without it. It needs a `host` or
// `parent` of its own.
LazyLoader {
    function get(): QtObject {
        active = true;
        return item;
    }
}
