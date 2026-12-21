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
    readonly property bool needsChoice: list.length > 0 && current === null
    // the listing failed, not that the kind has no accounts to list
    property bool failed: false
    readonly property var current: list.find(a => pickedId !== "" ? a.id === pickedId : a.selected) ?? null
    // the account chosen since the list was read
    property string pickedId: ""

    // "Name, email@example.com", the name alone when the service gives no email
    function label(account) {
        return account.email ? account.name + ", " + account.email : account.name;
    }
    // a choice is being applied
    property bool switching: false
    property int requestId: 0
    // moves when the stored library's account changed, also from its sign-in dialog or another client
    readonly property int revision: libraryId !== "" ? OnlineCatalogService.accountRevision(libraryId) : 0

    function reload() {
        const id = ++requestId;
        loaded = false;
        if (!active || kind === "" || libraryId === "" && ticket === "") {
            list = [];
            pickedId = "";
            failed = false;
            return;
        }
        const self = root;
        OnlineCatalogService.accounts(kind, libraryId, ticket, reply => {
            if (id !== self.requestId)
                return;
            self.failed = !!reply.error && reply.code !== "noAccounts";
            self.list = reply.error ? [] : reply;
            // a list read before the daemon took the choice still has the old mark
            if (!self.switching)
                self.pickedId = "";
            self.loaded = true;
        });
    }

    // Marks the account at once, as the daemon acts as it well before it answers; a refusal reads the list again.
    // then(reply) once the daemon answered.
    function choose(account, then) {
        if (switching || account.id === current?.id)
            return;
        switching = true;
        // a listing asked for earlier would bring the old mark back
        requestId++;
        loaded = true;
        pickedId = account.id;
        const self = root;
        OnlineCatalogService.setAccount(kind, libraryId, ticket, account.id, reply => {
            self.switching = false;
            if (reply.error) {
                self.pickedId = "";
                self.reload();
            }
            then?.(reply);
        });
    }

    // after the bindings of a change in several properties settled, so one request goes out
    onActiveChanged: Qt.callLater(reload)
    onKindChanged: Qt.callLater(reload)
    onLibraryIdChanged: Qt.callLater(reload)
    onTicketChanged: Qt.callLater(reload)
    onRevisionChanged: Qt.callLater(reload)
}
