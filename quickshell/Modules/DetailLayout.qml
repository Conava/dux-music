pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// A detail page: the page top, the edit block, the hero and the list under them. Stacked, the hero is the top of the
// list; side by side it is a card beside it. Both layouts and edit mode share one page top, edit block and hero, so a
// switch keeps what is typed, open and focused in them.
// The list goes into the content and starts with a DetailTop, which leaves the room for what is drawn here.
Item {
    id: root

    // what scrolls the page; a page can swap it
    required property Flickable view
    property alias pageTop: topSlot.data
    property Component editor: null
    readonly property Item editorItem: editorLoader.item as Item
    required property DetailHero hero
    property bool heroShown: true
    // the page's choice; `beside` is whether it applies at this width
    property bool sideBySide: false
    property bool editing: false
    // a cover's colour for the page tint, "" for none
    property string tint: ""
    // how many rows the list has, so a card taller than them can still be scrolled into view while editing
    property int rowCount: 0
    default property alias content: listSlot.data

    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property bool wide: countWidth.width >= PlayerMetrics.albumSideBySideMinWidth
    readonly property bool beside: sideBySide && wide && heroShown
    // the page top stays in place, else it leaves with the list
    readonly property bool fixed: beside || editing
    readonly property real scroll: view ? view.contentY - view.originY : 0
    readonly property real cardWidth: Math.min(PlayerMetrics.albumPaneMaxWidth, Math.round((width - PlayerMetrics.pagePadding * 2) * PlayerMetrics.albumPaneRatio))
    readonly property real cardRoom: above.height - PlayerMetrics.pagePadding - Router.pageEndInset
    readonly property real editorHeight: editing ? editorLoader.height : 0
    // the room the list's top leaves for the page top or the edit block
    readonly property real room: fixed ? editorHeight : topSlot.height + PlayerMetrics.sectionSpacing
    // extra room at the list's end; counts every row at its least height, so it can only be too much
    readonly property real tail: beside && editing ? Math.max(0, cardLoader.height + PlayerMetrics.pagePadding - rowCount * PlayerMetrics.listRowHeight) : 0
    // where the hero goes stacked; the DetailTop in use sets it
    property Item heroSlot: null

    // side by side the page can be scrolled when Edit page opens, which would leave the edit block out of view
    onEditingChanged: {
        if (editing && view)
            view.contentY = view.originY;
    }

    component Card: Rectangle {
        readonly property alias slot: holder
        implicitHeight: holder.height + Theme.spacingXL * 2
        color: Theme.surfaceContainerHigh
        radius: Theme.cornerRadiusXL

        DFlickable {
            anchors.fill: parent
            anchors.margins: Theme.spacingXL
            clip: true
            contentHeight: holder.height
            interactive: contentHeight > height
            showScrollBar: interactive
            // while editing the card scrolls with the page
            wheelEnabled: interactive && !root.editing

            Item {
                id: holder
                width: parent.width
                height: root.hero.implicitHeight
            }
        }
    }

    Binding {
        target: root.hero
        property: "parent"
        value: root.beside ? (cardLoader.item as Card)?.slot ?? null : root.heroSlot
    }

    Binding {
        target: root.hero
        property: "card"
        value: root.beside
    }

    Binding {
        target: root.hero
        property: "maxHeight"
        value: root.beside ? root.cardRoom - Theme.spacingXL * 2 : 0
    }

    PageTint {
        seed: root.editing ? "" : root.tint
        scroll: root.fixed ? 0 : root.scroll
    }

    Item {
        id: topSlot
        z: 1
        x: PlayerMetrics.pagePadding
        y: root.fixed ? 0 : -root.scroll
        width: root.width - PlayerMetrics.pagePadding * 2
        height: childrenRect.height
    }

    // over the list, whose own width ends at the card
    Item {
        id: above
        z: 1
        y: topSlot.height
        width: root.width
        height: root.height - y
        visible: root.fixed
        clip: true

        // beside the list the wheel reaches no view
        Item {
            x: cardLoader.x
            width: cardLoader.width
            height: parent.height
            visible: root.beside && root.editing

            WheelHandler {
                acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
                onWheel: event => (root.view as DListView)?.forwardWheel(event)
                onActiveChanged: {
                    if (!active)
                        (root.view as DListView)?.forwardWheelEnd();
                }
            }
        }

        Loader {
            id: editorLoader
            x: PlayerMetrics.pagePadding
            y: -root.scroll
            width: root.width - PlayerMetrics.pagePadding * 2
            active: root.editing
            visible: active
            sourceComponent: root.editor
        }

        // below the edit block until that has scrolled away, then in place; a card taller than the page stops at its end
        Loader {
            id: cardLoader
            x: I18n.isRtl ? root.width - PlayerMetrics.pagePadding - width : PlayerMetrics.pagePadding
            y: Math.max(root.editorHeight - root.scroll, Math.min(0, root.cardRoom - height))
            width: root.cardWidth
            height: root.editing ? implicitHeight : Math.min(implicitHeight, root.cardRoom)
            active: root.beside
            visible: active
            sourceComponent: Card {}
        }
    }

    Item {
        id: listSlot
        readonly property real pane: root.beside ? root.cardWidth + Theme.spacingL : 0
        x: PlayerMetrics.pagePadding + (I18n.isRtl ? 0 : pane)
        y: root.fixed ? topSlot.height : 0
        width: root.width - PlayerMetrics.pagePadding * 2 - pane
        height: root.height - y
    }
}
