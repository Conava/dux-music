pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Common
import qs.DCommon.Widgets
import "../Services/SearchPopup.js" as SearchPopupLogic

// What a link pasted into a search field names, under the field. It takes no focus; the field hands it Enter and Escape.
Item {
    id: root

    required property DSearchField field
    // closed by Escape or a pick, until the text changes or the field is entered again
    property bool dismissed: false
    readonly property string text: field.text.trim()
    readonly property bool linked: SearchPopupLogic.isLink(text)
    readonly property var rows: linked ? [SearchPopupLogic.openRow(SearchService.link)] : []
    readonly property bool shown: field.inputFocused && field.visible && field.enabled && !dismissed && rows.length > 0

    readonly property real rowHeight: Theme.buttonHeightS
    readonly property real padding: Theme.spacingS

    onTextChanged: {
        dismissed = false;
        if (field.inputFocused)
            SearchService.update(text);
    }
    onShownChanged: place()

    Connections {
        target: root.field

        function onInputFocusedChanged() {
            if (root.field.inputFocused) {
                root.dismissed = false;
                SearchService.update(root.text);
            }
        }
    }
    Component.onCompleted: {
        if (field.inputFocused)
            SearchService.update(text);
    }

    function pick() {
        if (rows[0]?.state !== "ready")
            return;
        const reply = SearchService.link;
        dismissed = true;
        field.text = "";
        PlayerService.search("");
        field.setFocus(false);
        Router.openLink(reply);
    }

    function linkTitle(row) {
        switch (row.state) {
        case "ready":
            return row.title;
        case "loading":
            return I18n.tr("Loading…", "search popup while a pasted link is read");
        case "linkNoLibrary":
            return I18n.tr("Add a YouTube Music library to open this link.", "search popup");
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

            Column {
                id: list
                width: view.width

                Repeater {
                    model: root.rows.length

                    delegate: Rectangle {
                        id: line
                        required property int index
                        readonly property var row: root.rows[index] ?? ({})
                        readonly property string label: root.linkTitle(row)
                        readonly property string detail: row.state === "ready" ? [root.linkType(row), row.artist].filter(s => s !== "").join(", ") : ""

                        width: list.width
                        height: root.rowHeight
                        radius: Theme.cornerRadiusL
                        color: row.state === "ready" || pointer.containsMouse ? Theme.surfaceContainerHighest : "transparent"
                        Accessible.role: Accessible.ListItem
                        Accessible.name: detail !== "" ? label + ", " + detail : label
                        Accessible.onPressAction: root.pick()

                        MouseArea {
                            id: pointer
                            anchors.fill: parent
                            hoverEnabled: true
                            cursorShape: Qt.PointingHandCursor
                            onClicked: root.pick()
                        }

                        DIcon {
                            id: icon
                            anchors.left: parent.left
                            anchors.leftMargin: Theme.spacingM
                            anchors.verticalCenter: parent.verticalCenter
                            name: line.row.icon ?? "link"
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
                            anchors.right: parent.right
                            anchors.rightMargin: Theme.spacingM
                            anchors.verticalCenter: parent.verticalCenter
                            width: Math.min(implicitWidth, line.width / 2)
                            text: line.detail
                            elide: Text.ElideRight
                            font.pixelSize: Theme.fontSizeSmall
                            color: Theme.surfaceVariantText
                        }
                    }
                }
            }
        }
    }
}
