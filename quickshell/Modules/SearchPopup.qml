pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Common
import qs.DCommon.Widgets
import qs.Widgets
import "../Services/SearchPopup.js" as SearchPopupLogic

// The list under a search field: the last searches, suggestions while typing, or what a pasted link names. It takes no
// focus; the field hands it the arrows, Enter and Escape.
Item {
    id: root

    required property DSearchField field
    // closed by Escape or a pick, until the text changes or the empty field is entered again
    property bool dismissed: false
    // closed because the Search page's answer to the text came, which the list would cover; Down opens it again
    property bool covering: false
    // -1: the field itself
    property int index: -1

    readonly property string text: field.text.trim()
    readonly property bool linked: SearchPopupLogic.isLink(text)
    readonly property var rows: {
        if (linked)
            return [SearchPopupLogic.openRow(SearchService.link)];
        const list = SearchPopupLogic.rows(text, SearchService.recent, SearchService.own, SearchService.online);
        if (text === "" && list.length > 0)
            list.push({
                "kind": "clear",
                "text": I18n.tr("Clear recent searches", "button under the last searches"),
                "icon": "delete"
            });
        return list;
    }
    readonly property bool shown: field.inputFocused && field.visible && field.enabled && !dismissed && !covering && rows.length > 0

    readonly property real rowHeight: Theme.buttonHeightS
    readonly property real padding: Theme.spacingS

    // the results, or that nothing matches
    readonly property bool answered: !linked && text !== "" && Router.page === "search" && PlayerService.searchDone && PlayerService.searchQuery.trim() === text
    onAnsweredChanged: {
        // not from under a row the arrows or the pointer are on
        if (answered && index < 0 && !popupHovered.hovered)
            covering = true;
    }

    function reopen() {
        if (!covering || dismissed || rows.length === 0)
            return false;
        covering = false;
        return shown;
    }

    onTextChanged: {
        dismissed = false;
        // elsewhere the list opens with the typing; on the Search page it stays away once the results took over
        if (Router.page !== "search" || text === "" || linked)
            covering = false;
        // `linked` may not have followed the text yet
        index = SearchPopupLogic.isLink(text) ? 0 : -1;
        if (field.inputFocused)
            SearchService.update(text);
    }
    onRowsChanged: index = Math.max(linked ? 0 : -1, Math.min(index, rows.length - 1))
    // the list belongs to the page it opened over; typing moves to the search page and keeps it
    readonly property string route: Router.route
    onRouteChanged: {
        if (Router.page !== "search")
            dismissed = true;
    }
    onShownChanged: place()

    Connections {
        target: root.field

        function onInputFocusedChanged() {
            if (root.field.inputFocused) {
                // back in a field with a search, Down goes to its results again
                root.dismissed = root.text !== "" && !root.linked;
                root.covering = false;
                root.index = root.linked ? 0 : -1;
                if (root.text === "")
                    SearchService.loadRecent();
                SearchService.update(root.text);
            } else {
                SearchService.stop();
            }
        }
    }
    Component.onCompleted: {
        if (field.inputFocused)
            SearchService.update(text);
    }

    function move(delta) {
        index = SearchPopupLogic.step(index, delta, rows.length);
        view.reveal(index);
    }

    function removeHighlighted() {
        const row = rows[index];
        if (row?.kind !== "recent")
            return false;
        SearchService.forget(row.text);
        return true;
    }

    function pick(at) {
        const row = rows[at];
        if (!row)
            return;
        if (row.kind === "clear") {
            SearchService.clearRecent();
            return;
        }
        if (row.kind === "link") {
            if (row.state !== "ready")
                return;
            const reply = SearchService.link;
            dismissed = true;
            field.text = "";
            PlayerService.search("");
            field.setFocus(false);
            Router.openLink(reply);
            return;
        }
        dismissed = true;
        index = -1;
        SearchService.remember(row.text);
        SearchService.settle(row.text);
        field.text = row.text;
        dismissed = true;
        PlayerService.search(row.text);
        if (Router.page !== "search")
            Router.go("search");
    }

    function linkTitle(row) {
        switch (row.state) {
        case "ready":
            return row.title;
        case "loading":
            return I18n.tr("Loading…", "search popup while a pasted link is read");
        case "linkNoLibrary":
            return I18n.tr("Add a YouTube Music source to open this link.", "search popup");
        case "linkNotFound":
            return I18n.tr("This link is private or doesn't exist.", "search popup");
        case "linkUnsupported":
            return I18n.tr("This link can't be opened.", "search popup");
        }
        return I18n.tr("Couldn't open the link", "search popup when the service doesn't answer");
    }

    function linkType(row) {
        switch (row.type) {
        case "track":
            return I18n.tr("Play song", "search popup, what Enter does with a pasted song link");
        case "album":
            return I18n.tr("Open album", "search popup, what Enter does with a pasted album link");
        case "artist":
            return I18n.tr("Open artist", "search popup, what Enter does with a pasted artist link");
        case "playlist":
            return I18n.tr("Open playlist", "search popup, what Enter does with a pasted playlist link");
        }
        return "";
    }

    // the card sits over the whole window, so no page or list clips it
    property point origin
    property real space: 0

    function place() {
        const over = card.parent;
        if (!shown || !over)
            return;
        const at = field.mapToItem(over, 0, field.height + Theme.spacingXS);
        origin = Qt.point(Math.round(at.x), Math.round(at.y));
        space = over.height - origin.y - Theme.spacingM;
    }

    Connections {
        target: root.popupCard.parent
        enabled: root.shown

        function onWidthChanged() {
            Qt.callLater(root.place);
        }

        function onHeightChanged() {
            Qt.callLater(root.place);
        }
    }
    Connections {
        target: root.field
        enabled: root.shown

        function onWidthChanged() {
            Qt.callLater(root.place);
        }

        function onYChanged() {
            Qt.callLater(root.place);
        }
    }

    readonly property EscapeLayer _escapeLayer: EscapeLayer {
        owner: root.field
        active: root.shown
        onEscaped: {
            root.dismissed = true;
            root.index = -1;
        }
    }

    readonly property Item popupCard: ElevationShadow {
        id: card
        objectName: "searchPopup"
        parent: root.field.Window.window?.contentItem ?? root
        z: Theme.zToast
        x: root.origin.x
        y: root.origin.y
        width: root.field.width
        height: Math.max(0, Math.min(root.space, root.rows.length * root.rowHeight + root.padding * 2))
        visible: root.shown
        level: Style.elevationLevel2
        fallbackOffset: Style.spacingXS
        targetRadius: Theme.cornerRadiusL
        targetColor: Theme.surfaceContainer
        borderColor: Theme.outlineMedium
        borderWidth: Style.layerOutlineWidth
        shadowEnabled: Style.elevationEnabled && Style.popoutElevationEnabled
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true
        Accessible.role: Accessible.List
        Accessible.name: I18n.tr("Search", "header button")

        HoverHandler {
            id: popupHovered
        }

        // presses between the rows stay here
        MouseArea {
            anchors.fill: parent
            acceptedButtons: Qt.AllButtons
        }

        DFlickable {
            id: view
            anchors.fill: parent
            anchors.margins: root.padding
            contentWidth: width
            contentHeight: list.height
            clip: true
            fadeEdges: false

            function reveal(at) {
                const top = at * root.rowHeight;
                if (at >= 0 && top < contentY)
                    contentY = top;
                else if (top + root.rowHeight > contentY + height)
                    contentY = top + root.rowHeight - height;
            }

            Column {
                id: list
                width: view.width

                Repeater {
                    model: root.rows.length

                    delegate: Rectangle {
                        id: line
                        required property int index
                        readonly property var row: root.rows[index] ?? ({})
                        readonly property bool isLink: row.kind === "link"
                        readonly property string label: isLink ? root.linkTitle(row) : row.text ?? ""
                        readonly property string detail: isLink && row.state === "ready" ? [root.linkType(row), row.artist].filter(s => s !== "").join(", ") : ""

                        width: list.width
                        height: root.rowHeight
                        radius: Theme.cornerRadiusL
                        color: root.index === index || pointer.containsMouse ? Theme.surfaceContainerHighest : "transparent"
                        Accessible.role: Accessible.ListItem
                        Accessible.name: detail !== "" ? label + ", " + detail : label
                        Accessible.selected: root.index === index
                        Accessible.onPressAction: root.pick(line.index)

                        MouseArea {
                            id: pointer
                            anchors.fill: parent
                            hoverEnabled: true
                            cursorShape: Qt.PointingHandCursor
                            onClicked: root.pick(line.index)
                        }

                        DIcon {
                            id: icon
                            anchors.left: parent.left
                            anchors.leftMargin: Theme.spacingM
                            anchors.verticalCenter: parent.verticalCenter
                            name: line.row.icon ?? "search"
                            size: Theme.iconSizeSmall
                            color: Theme.surfaceVariantText
                        }

                        StyledText {
                            anchors.left: icon.right
                            anchors.leftMargin: Theme.spacingM
                            anchors.right: type.left
                            anchors.rightMargin: Theme.spacingS
                            anchors.verticalCenter: parent.verticalCenter
                            text: line.label
                            elide: Text.ElideRight
                            color: Theme.surfaceText
                        }

                        StyledText {
                            id: type
                            anchors.right: remove.left
                            anchors.rightMargin: text === "" ? 0 : Theme.spacingS
                            anchors.verticalCenter: parent.verticalCenter
                            width: Math.min(implicitWidth, line.width / 2)
                            text: line.detail
                            elide: Text.ElideRight
                            font.pixelSize: Theme.fontSizeSmall
                            color: Theme.surfaceVariantText
                        }

                        DIconButton {
                            id: remove
                            anchors.right: parent.right
                            anchors.verticalCenter: parent.verticalCenter
                            visible: line.row.kind === "recent"
                            width: visible ? implicitWidth : 0
                            iconName: "close"
                            focusPolicy: Qt.NoFocus
                            Accessible.name: I18n.tr("Remove", "Remove")
                            onClicked: SearchService.forget(line.row.text)
                        }
                    }
                }
            }
        }
    }
}
