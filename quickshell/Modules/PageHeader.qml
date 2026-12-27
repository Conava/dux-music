import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

Item {
    id: root

    property string title: ""
    property string subtitle: ""
    property bool showBack: Router.canGoBack
    // the page's own search field; "" for none. searchEdited reports what the user types.
    property string searchPlaceholder: ""
    property string searchText: ""
    // The pen button emits editRequested: most pages open their options sheet, Home starts its edit mode and owns
    // `editing`, which it sets from editRequested and done; Cancel goes to Router itself
    property bool editable: false
    property bool editing: false
    // the page's tabs, [{value, text}]; fewer than two show none
    property var tabs: []
    property string currentTab: ""
    readonly property bool tabsShown: tabs.length > 1 && !editing
    // the tabs stand beside the search field from this width, in a row of their own below it, and fill that row on a
    // narrow header. The width alone decides, so they can't jump with what else the header holds.
    readonly property real tabsInlineWidth: 950
    readonly property real tabsFillWidth: 560
    readonly property real searchFieldWidth: 600
    readonly property bool tabsInline: width >= tabsInlineWidth
    readonly property bool tabsBelow: tabsShown && !tabsInline
    // on a narrow header the search field is a button that opens it over the title, until it is left empty
    readonly property bool searchShown: searchPlaceholder !== "" && !editing
    readonly property bool searchFolds: width < searchFieldWidth
    readonly property bool searchOpen: searchShown && searchFolds && (searchField.inputFocused || searchField.text !== "")
    property real searchReveal: searchOpen ? 1 : 0
    readonly property bool searchOver: searchFolds && searchReveal > 0

    // Buttons of the page's list that stand in the top line while it has room for them: the owner gives the width they
    // take, puts them into extras and shows them by extraFits.
    property real extraWidth: 0
    readonly property real extraRoom: width - (showBack ? backButton.width + Theme.spacingS : 0) - Math.max(titleText.implicitWidth, subtitleText.implicitWidth) - Theme.spacingM - (tabsShown && tabsInline ? tabGroup.width + Theme.spacingS : 0) - (searchShown ? searchSlot.width + Theme.spacingS : 0) - (editable ? penButton.width + Theme.spacingS : 0) - (pageActions.width > 0 ? pageActions.width + Theme.spacingS : 0)
    readonly property bool extraFits: extraWidth > 0 && !editing && extraRoom >= extraWidth + Theme.spacingS
    property alias extras: extraRow.data

    signal tabPicked(string tab)
    signal searchEdited(string text)
    signal editRequested
    signal resetRequested
    signal done
    default property alias actions: pageActions.data

    // Escape and the clear button assign the field's text, which would end a binding
    onSearchTextChanged: {
        if (searchField.text !== searchText)
            searchField.text = searchText;
    }

    width: parent?.width ?? 0
    implicitHeight: topLine.height + (tabsBelow ? tabsLine.height + Theme.spacingM : 0)
    LayoutMirroring.enabled: I18n.isRtl
    LayoutMirroring.childrenInherit: true

    readonly property EscapeLayer _escapeLayer: EscapeLayer {
        owner: root
        active: root.editing
        onEscaped: root.done()
    }

    Behavior on searchReveal {
        enabled: Theme.animationsEnabled
        NumberAnimation {
            duration: Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
        }
    }

    Item {
        id: topLine
        width: parent.width
        height: Math.max(PlayerMetrics.pageHeaderHeight, textColumn.implicitHeight + Theme.spacingM * 2)

        DWindowDragZone {
            anchors.fill: parent
            visible: controls !== null
            controls: Router.windowDragControls
            doubleClickMaximizes: StyleSource.windowLayout !== "hidden"
        }

        DIconButton {
            id: backButton
            anchors.left: parent.left
            anchors.verticalCenter: parent.verticalCenter
            visible: root.showBack
            opacity: root.searchOver ? 1 - root.searchReveal : 1
            iconName: "arrow_back"
            rotation: I18n.isRtl ? 180 : 0
            Accessible.name: I18n.tr("Back", "page header back button")
            tooltipText: Accessible.name
            onClicked: Router.back()
        }

        Column {
            id: textColumn
            anchors.left: backButton.visible ? backButton.right : parent.left
            anchors.leftMargin: backButton.visible ? Theme.spacingS : 0
            anchors.right: actionRow.left
            anchors.rightMargin: Theme.spacingM
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingXXS
            opacity: root.searchOver ? 1 - root.searchReveal : 1

            StyledText {
                id: titleText
                width: parent.width
                text: root.title
                font.pixelSize: Theme.fontSizeXXLarge
                color: Theme.surfaceText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                id: subtitleText
                width: parent.width
                text: root.subtitle
                visible: text !== ""
                font.pixelSize: Theme.fontSizeMedium
                color: Theme.surfaceVariantText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        // the open field stands over these; a press beside it must not reach them
        MouseArea {
            z: 1
            anchors.fill: parent
            visible: root.searchOpen
            acceptedButtons: Qt.AllButtons
        }

        Row {
            id: actionRow
            z: 2
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingS

            // first, so that a tab with buttons of its own leaves the tabs and the search field where they are
            Row {
                id: extraRow
                anchors.verticalCenter: parent.verticalCenter
                visible: root.extraFits
                opacity: root.searchOver ? 1 - root.searchReveal : 1
                spacing: Theme.spacingS
            }

            Item {
                id: tabsSlot
                anchors.verticalCenter: parent.verticalCenter
                visible: root.tabsShown && root.tabsInline
                width: tabGroup.width
                height: tabGroup.height
            }

            Item {
                id: searchSlot
                z: 1
                anchors.verticalCenter: parent.verticalCenter
                visible: root.searchShown
                width: root.searchFolds ? searchButton.width : PlayerMetrics.scopedSearchWidth
                height: searchField.height

                // Folded, the field stays the Tab stop and what the search shortcut focuses: the focus opens it.
                ScopedSearch {
                    id: searchField
                    x: root.searchOver ? -(actionRow.x + searchSlot.x) : 0
                    width: root.searchOver ? topLine.width : searchSlot.width
                    opacity: root.searchFolds ? root.searchReveal : 1
                    placeholderText: root.searchPlaceholder
                    onTextChanged: root.searchEdited(text)
                }

                DIconButton {
                    id: searchButton
                    objectName: "searchButton"
                    anchors.verticalCenter: parent.verticalCenter
                    visible: root.searchFolds && !root.searchOpen
                    opacity: 1 - root.searchReveal
                    focusPolicy: Qt.NoFocus
                    variant: "tonal"
                    iconName: "search"
                    tooltipText: root.searchPlaceholder
                    Accessible.name: root.searchPlaceholder
                    onClicked: searchField.forceActiveFocus()
                }
            }

            Row {
                id: pageActions
                anchors.verticalCenter: parent.verticalCenter
                visible: !root.editing
                opacity: root.searchOver ? 1 - root.searchReveal : 1
                spacing: Theme.spacingS
            }

            DIconButton {
                id: penButton
                anchors.verticalCenter: parent.verticalCenter
                visible: root.editable && !root.editing
                opacity: root.searchOver ? 1 - root.searchReveal : 1
                variant: "tonal"
                iconName: "edit"
                tooltipText: I18n.tr("Page options", "tooltip of the pen button in a page header")
                Accessible.name: I18n.tr("Page options", "tooltip of the pen button in a page header")
                onClicked: root.editRequested()
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.editing
                text: I18n.tr("Cancel", "dialog dismiss button")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: Router.cancelEdit()
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.editing
                text: I18n.tr("Reset", "button that restores the defaults")
                backgroundColor: "transparent"
                textColor: Theme.primary
                onClicked: root.resetRequested()
            }

            DButton {
                anchors.verticalCenter: parent.verticalCenter
                visible: root.editing
                text: I18n.tr("Done", "edit mode finish button")
                iconName: "check"
                onClicked: root.done()
            }
        }
    }

    Item {
        id: tabsLine
        anchors.top: topLine.bottom
        width: parent.width
        height: tabGroup.height
        visible: root.tabsBelow
    }

    DButtonGroup {
        id: tabGroup
        objectName: "pageTabs"
        readonly property bool fills: !root.tabsInline && root.width < root.tabsFillWidth
        // beside the search field half the header stays for the title and the buttons
        readonly property real room: root.tabsInline ? root.width / 2 : root.width
        parent: root.tabsInline ? tabsSlot : tabsLine
        anchors.left: parent.left
        visible: root.tabsShown
        fillWidth: fills
        width: fills ? parent.width : implicitWidth
        maximumWidth: fills || naturalWidth > room ? room : -1
        model: root.tabs.map(t => t.text)
        currentIndex: root.tabs.findIndex(t => t.value === root.currentTab)
        Accessible.role: Accessible.PageTabList
        onSelectionChanged: (index, selected) => {
            if (selected && root.tabs[index].value !== root.currentTab)
                root.tabPicked(root.tabs[index].value);
        }
        onChildrenChanged: Qt.callLater(tabGroup.describe)
        onCurrentIndexChanged: Qt.callLater(tabGroup.describe)

        // the group names its buttons radio buttons
        function describe() {
            for (const child of children) {
                const tab = child as StyledButton;
                if (!tab)
                    continue;
                tab.Accessible.role = Accessible.PageTab;
                tab.Accessible.selected = tab.checked;
            }
        }
    }
}
