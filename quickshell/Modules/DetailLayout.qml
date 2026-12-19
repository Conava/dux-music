pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// A detail page: the page top, the hero and the list under them. Stacked, the hero is the top of the list; side by
// side it is a card beside it. Both layouts share one page top and hero, so a switch keeps what is open and focused
// in them.
// The list goes into the content and starts with a DetailTop, which leaves the room for what is drawn here.
Item {
    id: root

    // what scrolls the page; a page can swap it
    required property Flickable view
    property alias pageTop: topSlot.data
    required property DetailHero hero
    property bool heroShown: true
    // the page's choice; `beside` is whether it applies at this width
    property bool sideBySide: false
    // a cover's colour for the page tint, "" for none
    property string tint: ""
    default property alias content: listSlot.data

    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property bool wide: countWidth.width >= PlayerMetrics.albumSideBySideMinWidth
    readonly property bool beside: sideBySide && wide && heroShown
    // the page top stays in place, else it leaves with the list
    readonly property bool fixed: beside
    readonly property real scroll: view ? view.contentY - view.originY : 0
    readonly property real cardWidth: Math.min(PlayerMetrics.albumPaneMaxWidth, Math.round((width - PlayerMetrics.pagePadding * 2) * PlayerMetrics.albumPaneRatio))
    readonly property real cardRoom: above.height - PlayerMetrics.pagePadding - Router.pageEndInset
    // the room the list's top leaves for the page top
    readonly property real room: fixed ? 0 : topSlot.height + PlayerMetrics.sectionSpacing
    // where the hero goes stacked; the DetailTop in use sets it
    property Item heroSlot: null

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
            wheelEnabled: interactive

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
        seed: root.tint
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
            visible: root.beside

            WheelHandler {
                acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
                onWheel: event => (root.view as DListView)?.forwardWheel(event)
                onActiveChanged: {
                    if (!active)
                        (root.view as DListView)?.forwardWheelEnd();
                }
            }
        }

        // a card taller than the page stops at its end
        Loader {
            id: cardLoader
            x: I18n.isRtl ? root.width - PlayerMetrics.pagePadding - width : PlayerMetrics.pagePadding
            y: Math.min(0, root.cardRoom - height)
            width: root.cardWidth
            height: Math.min(implicitHeight, root.cardRoom)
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
