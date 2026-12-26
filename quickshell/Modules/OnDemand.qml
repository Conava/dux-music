import QtQuick
import Quickshell

// A dialog or sheet built the first time it is used, so the page it belongs to opens without it. It needs a `host` or
// `parent` of its own.
LazyLoader {
    id: root

    property var _waiting: null

    function get(): QtObject {
        active = true;
        return item;
    }

    // For code that runs as its page loads: the loader builds nothing until a turn after that, so get() is still null.
    function whenBuilt(use: var): void {
        if (get())
            use(item);
        else
            _waiting = use;
    }

    onItemChanged: {
        const use = _waiting;
        if (!item || !use)
            return;
        _waiting = null;
        use(root.item);
    }
}
