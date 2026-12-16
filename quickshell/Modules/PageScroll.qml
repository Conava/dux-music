import QtQuick
import QtQuick.Controls
import qs.Services

// Sits next to a page's scrolling view: makes it the one Router saves offsets from, starts a new route at the top
// and puts back the offset on back and forward. An Item because a pointer handler under a QtObject crashes on setting its parent.
Item {
    id: scroll

    required property Flickable view
    // where the view belongs, -1 for nowhere. Held until the user scrolls, so late rows and headers still land right.
    property real pending: -1
    property bool ready: false
    property bool placing: false
    // The editor of Edit page stands above the list, which stays at the top while it is built. Its growth moves the
    // view's origin, so a move that came with another origin than the last placement's isn't the user's.
    readonly property bool editing: Router.editing
    property real placedOrigin: 0
    // the editor is going: the view may be left outside the shorter content
    property bool clamping: false

    readonly property string route: Router.route
    readonly property real viewY: view?.contentY ?? 0
    readonly property real viewOrigin: view?.originY ?? 0
    readonly property real viewContent: view?.contentHeight ?? 0
    readonly property real viewHeight: view?.height ?? 0
    readonly property bool userMoving: (view?.moving ?? false) || (view?.ScrollBar.vertical?.pressed ?? false)
    // the header's field only sets the query
    readonly property string filter: PlayerService.searchQuery + "\n" + ((Router.pageSearch as ScopedSearch)?.text ?? "")

    // the wheel never sets `moving`
    readonly property WheelHandler _wheel: WheelHandler {
        parent: scroll.view
        acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
        blocking: false
        onWheel: scroll.release()
    }

    // Home and the kept pages stay built while hidden: they only follow the route while they show, and register
    // again on return. "" for a page that is rebuilt on each visit.
    function keptRoute(): string {
        for (let p = view; p; p = p.parent) {
            if (p.objectName.startsWith("kept:"))
                return p.objectName.slice(5);
        }
        return "";
    }

    // the list of a page's tab that isn't the one showing
    function inHiddenTab(): bool {
        for (let p = view; p; p = p.parent) {
            if (p.objectName === "hiddenTab")
                return true;
        }
        return false;
    }

    function room() {
        return view.contentHeight + view.bottomMargin - view.height;
    }

    // the user scrolls: the view goes nowhere on its own
    function release() {
        pending = -1;
        clamping = false;
    }

    function apply() {
        // a page on its way out still sees the route change
        if (Router.pageScroll !== scroll || pending < 0 && !clamping)
            return;
        const at = pending < 0 ? view.contentY - view.originY : pending;
        placing = true;
        placedOrigin = view.originY;
        view.contentY = view.originY + Math.max(0, Math.min(at, room()));
        placing = false;
    }

    // a hidden kept page is never the one Router saves offsets from
    onEditingChanged: {
        if (!ready || Router.pageScroll !== scroll)
            return;
        clamping = !editing;
        if (editing)
            pending = 0;
        Qt.callLater(apply);
    }

    onRouteChanged: {
        if (!ready || inHiddenTab())
            return;
        const kept = keptRoute();
        if (kept !== "") {
            if (Router.route !== kept)
                return;
            Router.pageScroll = scroll;
        }
        pending = Router.restoreOffset;
        if (pending < 0)
            view.contentY = view.originY;
        else
            Qt.callLater(apply);
    }
    onUserMovingChanged: {
        if (userMoving)
            release();
    }
    // a route change resets the field too, and that isn't the user's
    onFilterChanged: {
        if (ready && Router.restoreOffset < 0)
            pending = -1;
    }
    // a layout clamp lands on a bound, so only a move between the bounds counts here
    onViewYChanged: {
        if (!ready || placing)
            return;
        if (editing && pending === 0 && view.originY !== placedOrigin)
            return;
        const y = view.contentY - view.originY;
        if (y > 1 && y < room() - 1)
            pending = -1;
    }
    onViewOriginChanged: Qt.callLater(apply)
    onViewContentChanged: Qt.callLater(apply)
    onViewHeightChanged: Qt.callLater(apply)

    Component.onCompleted: {
        // a kept page built ahead of its visit waits for it
        const kept = keptRoute();
        if (kept !== "" && kept !== Router.route || inHiddenTab()) {
            ready = true;
            return;
        }
        Router.pageScroll = scroll;
        // a kept page builds asynchronously, after the route change has cleared restoreOffset
        pending = editing ? 0 : kept !== "" ? Router.arrivalOffset : Router.restoreOffset;
        ready = true;
        Qt.callLater(apply);
    }
    Component.onDestruction: {
        if (Router.pageScroll === scroll)
            Router.pageScroll = null;
    }
}
