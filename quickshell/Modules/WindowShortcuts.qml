pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Templates as T
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/EscapeStack.js" as Escape

// The window's shortcuts, and what leaves their keys to a field, a control or a popup.
Item {
    id: root

    required property bool appShown
    required property bool inlineSettingsOpen
    required property bool railOpen
    required property bool closesOnEscape
    // the window's focus item
    required property Item keyItem

    signal closeRequested
    signal miniRequested
    // the mini player, which has no pages to search or step through
    property bool playerOnly: false

    // a dialog, sheet or volume panel is open in this window: it owns the keys and the mouse buttons
    readonly property bool dialogOpen: root.railOpen || Escape.top(Router.escapeLayers, l => (l.handlesKey || (l.owner as VolumePanel) !== null) && l.owner.visible && l.owner.Window.window === root.Window.window) !== null

    // Player keys: a Shortcut fires before the focused item, so `enabled` is what leaves a key to a field or to a control reached by Tab
    readonly property bool typing: (keyItem as TextInput) !== null || (keyItem as TextEdit) !== null
    readonly property bool onSlider: keyItem?.Accessible.role === Accessible.Slider
    // Tab gives a control visualFocus and a click doesn't; items that aren't Controls only take focus from Tab
    readonly property bool keyboardHeld: (keyItem as T.Control)?.visualFocus ?? keyItem?.activeFocusOnTab ?? false
    readonly property bool playerKeys: !dialogOpen && !typing && root.appShown
    readonly property bool plainKeys: playerKeys && (onSlider || !keyboardHeld)
    readonly property bool arrowKeys: plainKeys && !onSlider
    // Hyprland leaves the keyboard here under an open dropdown, so every Shortcut would beat its popup. Its trigger holds the focus.
    readonly property bool dropdownOpen: (keyItem?.parent as DDropdown)?.menuOpen ?? false
    readonly property bool canSeek: PlayerService.seekable && PlayerService.duration > 0

    Shortcut {
        sequence: UiConfig.shortcut("searchPage")
        enabled: Router.pageSearch !== null && root.appShown && !root.inlineSettingsOpen && !root.playerOnly
        onActivated: Router.pageSearch.forceActiveFocus()
    }

    Shortcut {
        sequence: UiConfig.shortcut("searchAll")
        enabled: root.appShown && !root.inlineSettingsOpen && !root.playerOnly
        onActivated: Router.searchEverything()
    }

    Shortcut {
        sequences: [StandardKey.Preferences, "Ctrl+,"]
        onActivated: Router.openSettings("")
    }

    Shortcut {
        sequence: "Ctrl+Space"
        enabled: root.appShown
        onActivated: PlayerService.toggle()
    }

    Shortcut {
        sequence: "Space"
        enabled: root.plainKeys
        autoRepeat: false
        onActivated: PlayerService.toggle()
    }

    // left is back in right-to-left layouts too, as on the seekbar
    Shortcut {
        sequence: "Left"
        enabled: root.arrowKeys && root.canSeek
        onActivated: PlayerService.seek(PlayerService.livePosition() - 5)
    }

    Shortcut {
        sequence: "Right"
        enabled: root.arrowKeys && root.canSeek
        // the end itself would skip the track, as on the seekbar
        onActivated: PlayerService.seek(Math.max(PlayerService.livePosition(), Math.min(PlayerService.livePosition() + 5, PlayerService.duration * 0.99)))
    }

    Shortcut {
        sequence: "Ctrl+Left"
        enabled: root.playerKeys
        onActivated: PlayerService.previous()
    }

    Shortcut {
        sequence: "Ctrl+Right"
        enabled: root.playerKeys
        onActivated: PlayerService.next()
    }

    // with no track the view would hide the page over nothing
    Shortcut {
        sequence: "F"
        enabled: root.plainKeys && !root.playerOnly && (Router.nowPlayingOpen || PlayerService.current !== null)
        autoRepeat: false
        onActivated: Router.nowPlayingOpen ? Router.nowPlayingOpen = false : Router.openNowPlaying("")
    }

    // the only Escape shortcut: it closes whatever was opened or focused last (EscapeLayer), and with nothing
    // left to close, the window in the hidden layout
    Shortcut {
        readonly property var layer: Escape.top(Router.escapeLayers, l => l.owner.visible && l.owner.Window.window === root.Window.window)
        readonly property bool closing: layer === null && root.closesOnEscape && root.appShown && !root.typing && !root.dialogOpen && !root.dropdownOpen
        sequence: "Escape"
        enabled: layer !== null && !layer.handlesKey || closing
        onActivated: layer !== null ? layer.escaped() : root.closeRequested()
    }

    // to the mini player and back
    Shortcut {
        sequence: "Ctrl+M"
        enabled: root.appShown && !root.dialogOpen
        autoRepeat: false
        onActivated: root.miniRequested()
    }

    Shortcut {
        sequences: ["Alt+Left", "Back"]
        enabled: root.appShown && !root.dialogOpen && !root.playerOnly && (Router.canGoBack || Router.nowPlayingOpen)
        onActivated: Router.back()
    }

    Shortcut {
        sequences: ["Alt+Right", "Forward"]
        enabled: root.appShown && !root.dialogOpen && !root.playerOnly && Router.canGoForward
        onActivated: Router.forward()
    }
}
