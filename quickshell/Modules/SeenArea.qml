pragma ComponentBehavior: Bound

import QtQuick
import qs.Services

// Tells SuggestionService what to look at: a section of suggestions, and the views whose scrolling moves it. An
// Item because a pointer handler under a QtObject crashes on setting its parent.
Item {
    id: seen

    // the section whose tiles count, null for a page's view alone
    property Item area: null
    // "" counts nothing
    property string shelfId: ""
    // the section's items or {type, item} entries, in their order
    property var entries: []
    // a page with one list: its section is in row 0
    property bool single: false
    property Flickable view: null
    property Flickable otherView: null

    readonly property bool shown: area?.visible ?? false
    readonly property real offset: (view?.contentX ?? 0) + (view?.contentY ?? 0) + (otherView?.contentX ?? 0) + (otherView?.contentY ?? 0)
    // a resize brings tiles into view as scrolling does
    readonly property size viewSize: Qt.size(view?.width ?? 0, view?.height ?? 0)

    onOffsetChanged: SuggestionService.poke()
    onViewSizeChanged: SuggestionService.poke()
    onShownChanged: SuggestionService.poke()
    onEntriesChanged: SuggestionService.poke()
    onShelfIdChanged: SuggestionService.register(shelfId)

    // a carousel takes the wheel before the page and the window see it; a handler takes one direction
    component SeenWheel: WheelHandler {
        parent: seen.view ?? seen
        enabled: !SuggestionService.touched
        acceptedDevices: PointerDevice.Mouse | PointerDevice.TouchPad
        blocking: false
        onWheel: SuggestionService.input()
    }
    SeenWheel {}
    SeenWheel {
        orientation: Qt.Horizontal
    }

    Component.onCompleted: {
        SuggestionService.watch(seen);
        SuggestionService.poke();
    }
    Component.onDestruction: SuggestionService.unwatch(seen)
}
