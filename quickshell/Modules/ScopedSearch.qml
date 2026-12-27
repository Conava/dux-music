pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// A page's search field in the launcher's look, header-sized unless the page says otherwise. Escape clears it,
// then takes the focus away; the "Search this page" shortcut focuses the one showing; a press anywhere else takes the focus away.
DSearchField {
    id: root

    objectName: "scopedSearch"
    // false for a field outside the page (the header's), which the "Search this page" shortcut must not focus
    property bool pageField: true

    width: PlayerMetrics.scopedSearchWidth
    height: Theme.buttonHeightS
    textColor: Theme.onSurface
    font.pixelSize: Theme.fontSizeMedium
    backgroundColor: Theme.chipSurface
    normalBorderColor: Theme.outlineVariant
    // the search page is the one showing
    readonly property bool onSearchPage: Router.page === "search" && Router.searchResults !== null
    onVisibleChanged: claim()
    onEnabledChanged: claim()
    Component.onCompleted: claim()
    Component.onDestruction: {
        if (Router.pageSearch === root)
            Router.pageSearch = null;
    }

    // a field that searches everything, with recent searches, suggestions and pasted links under it
    property bool global: false
    readonly property SearchPopup popup: popupLoader.item as SearchPopup
    readonly property bool popupShown: popup?.shown ?? false

    Loader {
        id: popupLoader
        active: root.global

        sourceComponent: SearchPopup {
            field: root
        }
    }

    Keys.onDownPressed: event => {
        if (popupShown) {
            popup.move(1);
            return;
        }
        if (popup?.reopen()) {
            popup.move(1);
            return;
        }
        event.accepted = onSearchPage && Router.searchResults.enterResults();
    }

    Keys.onUpPressed: event => {
        if (popupShown)
            popup.move(-1);
        else
            event.accepted = false;
    }

    // the text input claims some of its editing keys, so "Search everything" on one of them never fires as a shortcut
    function searchesEverything(event) {
        const parts = Shortcuts.key("searchAll").toLowerCase().split("+");
        const key = ({
                "u": Qt.Key_U,
                "k": Qt.Key_K,
                "del": Qt.Key_Delete,
                "left": Qt.Key_Left,
                "right": Qt.Key_Right,
                "home": Qt.Key_Home,
                "end": Qt.Key_End
            })[parts.pop()];
        const held = event.modifiers & (Qt.ControlModifier | Qt.ShiftModifier | Qt.AltModifier | Qt.MetaModifier);
        return parts[0] === "ctrl" && event.key === key && held === (Qt.ControlModifier | (parts.includes("shift") ? Qt.ShiftModifier : 0));
    }

    // ahead of the text input, which would take these keys
    keyForwardTargets: [removeKeys]

    Item {
        id: removeKeys
        Keys.onPressed: event => {
            if (root.searchesEverything(event)) {
                Router.searchEverything();
                event.accepted = true;
            } else if ((event.key === Qt.Key_Delete || event.key === Qt.Key_Backspace) && root.popupShown)
                event.accepted = root.popup.removeHighlighted();
        }
    }

    onAccepted: {
        if (global)
            SearchService.settle(text);
        if (popupShown && popup.index >= 0) {
            popup.pick(popup.index);
            return;
        }
        // a link waiting for its answer keeps the popup, which shows it
        if (popup && !popup.linked) {
            popup.dismissed = true;
            SearchService.remember(text);
        }
        if (onSearchPage)
            Router.searchResults.enterResults();
    }

    // a click elsewhere drops a move into the results still waiting for them
    onInputFocusedChanged: {
        if (inputFocused)
            return;
        if (onSearchPage)
            Router.searchResults.cancelMove();
    }

    readonly property EscapeLayer _escapeLayer: EscapeLayer {
        owner: root
        active: root.inputFocused
        onEscaped: {
            if (root.onSearchPage)
                Router.searchResults.cancelMove();
            if (root.text !== "") {
                root.text = "";
                // cleared by Escape: the next one leaves the field rather than closing the recent searches
                if (root.popup)
                    root.popup.dismissed = true;
            } else
                root.setFocus(false);
        }
    }

    // a page fading out under the next one is disabled and gives up the field
    function claim() {
        if (visible && enabled && pageField)
            Router.pageSearch = root;
        else if (Router.pageSearch === root)
            Router.pageSearch = null;
    }

    // over the whole window while the field has focus; a press outside it drops the focus and goes on to
    // whatever is under it. A MouseArea sets an arrow cursor even while disabled, which here would cover every
    // cursor in the window; undefined unsets it.
    MouseArea {
        parent: root.Window.window?.contentItem ?? root
        anchors.fill: parent
        z: Theme.zToast + 1
        cursorShape: undefined
        enabled: root.inputFocused
        acceptedButtons: Qt.AllButtons
        // a scroll would move the field from under its list
        onWheel: wheel => {
            wheel.accepted = false;
            const card = root.popupShown ? root.popup.popupCard : null;
            if (card && !card.contains(mapToItem(card, wheel.x, wheel.y)))
                root.popup.dismissed = true;
        }
        onPressed: mouse => {
            mouse.accepted = false;
            const card = root.popupShown ? root.popup.popupCard : null;
            if (card && card.contains(mapToItem(card, mouse.x, mouse.y)))
                return;
            const p = mapToItem(root, mouse.x, mouse.y);
            if (p.x < 0 || p.y < 0 || p.x > root.width || p.y > root.height)
                root.setFocus(false);
        }
    }
}
