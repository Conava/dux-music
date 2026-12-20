pragma ComponentBehavior: Bound

import QtQuick
import qs.Services

// The accounts a signed-in session holds, for a stored library or a sign-in ticket, and the choice between them.
// Nothing is requested while `active` is false.
QtObject {
    id: root

    property string kind: ""
    // the stored library, or "" while a sign-in ticket is used
    property string libraryId: ""
    property string ticket: ""
    property bool active: false

    property var list: []
    // the list answered for the current session
    property bool loaded: false
    // several accounts and none picked yet, as a new sign-in leaves them
    readonly property bool needsChoice: list.length > 0 && !list.some(a => a.selected)
    // the listing failed, not that the kind has no accounts to list
    property bool failed: false
    readonly property var current: list.find(a => a.selected) ?? null

    // "Name, email@example.com", the name alone when the service gives no email
    function label(account) {
        return account.email ? account.name + ", " + account.email : account.name;
    }
    // a choice is being applied
    property bool switching: false
    property int requestId: 0

    function reload() {
        const id = ++requestId;
        loaded = false;
        if (!active || kind === "" || libraryId === "" && ticket === "") {
            list = [];
            failed = false;
            return;
        }
        const self = root;
        OnlineCatalogService.accounts(kind, libraryId, ticket, reply => {
            if (id !== self.requestId)
                return;
            self.failed = !!reply.error && reply.code !== "noAccounts";
            self.list = reply.error ? [] : reply;
            self.loaded = true;
        });
    }

    // then(reply) once the daemon answered; the list is read again either way
    function choose(account, then) {
        if (switching || account.selected)
            return;
        switching = true;
        const self = root;
        OnlineCatalogService.setAccount(kind, libraryId, ticket, account.id, reply => {
            self.switching = false;
            self.reload();
            then?.(reply);
        });
    }

    // after the bindings of a change in several properties settled, so one request goes out
    onActiveChanged: Qt.callLater(reload)
    onKindChanged: Qt.callLater(reload)
    onLibraryIdChanged: Qt.callLater(reload)
    onTicketChanged: Qt.callLater(reload)
}
