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
    // Hyprland leaves the keyboard here under an open dropdown, so every Shortcut would beat its popup. Its trigger holds the focus.
    readonly property bool dropdownOpen: (keyItem?.parent as DDropdown)?.menuOpen ?? false
    readonly property bool canSeek: PlayerService.seekable && PlayerService.duration > 0
    readonly property real volumeStep: 0.05

    // whether the action's key works now. A plain key is left to a field, and to a control reached by Tab
    function takes(action, sequence) {
        if (sequence === "" || action.pages && root.playerOnly)
            return false;
        if (Shortcuts.isPlain(sequence) && !(root.plainKeys && (!root.onSlider || !Shortcuts.isCursorKey(sequence))))
            return false;
        if (root.typing && action.needs !== "search" && Shortcuts.editsText(sequence))
            return false;
        switch (action.needs) {
        case "player":
            if (!root.playerKeys)
                return false;
            break;
        case "app":
            if (!root.appShown || root.dialogOpen)
                return false;
            break;
        case "search":
            if (!root.appShown || root.inlineSettingsOpen)
                return false;
            break;
        }
        switch (action.id) {
        case "seekBack":
        case "seekForward":
            return root.canSeek;
        // with no track the view would hide the page over nothing
        case "fullView":
            return Router.nowPlayingOpen || PlayerService.current !== null;
        case "favorite":
            return PlayerService.current !== null && PlayerService.current.pending !== true;
        case "back":
            return Router.canGoBack || Router.nowPlayingOpen;
        case "forward":
            return Router.canGoForward;
        case "searchPage":
            return Router.pageSearch !== null;
        }
        return true;
    }

    function run(id) {
        switch (id) {
        case "playPause":
            PlayerService.toggle();
            break;
        // left is back in right-to-left layouts too, as on the seekbar
        case "seekBack":
            PlayerService.seek(PlayerService.livePosition() - 5);
            break;
        // the end itself would skip the track, as on the seekbar
        case "seekForward":
            PlayerService.seek(Math.max(PlayerService.livePosition(), Math.min(PlayerService.livePosition() + 5, PlayerService.duration * 0.99)));
            break;
        case "previous":
            PlayerService.previous();
            break;
        case "next":
            PlayerService.next();
            break;
        case "volumeUp":
            PlayerService.setVolume(PlayerService.volume + root.volumeStep);
            break;
        case "volumeDown":
            PlayerService.setVolume(PlayerService.volume - root.volumeStep);
            break;
        case "shuffle":
            PlayerService.toggleShuffle();
            break;
        case "repeat":
            PlayerService.cycleRepeat();
            break;
        case "favorite":
            toggleFavorite(PlayerService.current);
            break;
        case "fullView":
            Router.nowPlayingOpen ? Router.nowPlayingOpen = false : Router.openNowPlaying("");
            break;
        case "miniPlayer":
            root.miniRequested();
            break;
        case "settings":
            Router.openSettings("");
            break;
        case "back":
            Router.back();
            break;
        case "forward":
            Router.forward();
            break;
        case "searchPage":
            Router.pageSearch.forceActiveFocus();
            break;
        case "searchAll":
            Router.searchEverything();
            break;
        }
    }

    function toggleFavorite(track) {
        const why = PlayerService.whyNot("favorite", track);
        if (why !== "")
            PlayerService.notice(why);
        else
            PlayerService.setFavorite("track", track, CatalogService.withMarks(track)?.favorite !== true);
    }

    Repeater {
        model: Shortcuts.actions

        Item {
            id: binding
            required property var modelData
            readonly property string sequence: Shortcuts.key(modelData.id)

            Shortcut {
                // Qt tells the keypad's Enter apart from Return
                sequences: binding.sequence === "" ? [] : binding.sequence.endsWith("Return") ? [binding.sequence, binding.sequence.replace(/Return$/, "Enter")] : [binding.sequence]
                enabled: root.takes(binding.modelData, binding.sequence)
                autoRepeat: binding.modelData.repeats === true
                onActivated: root.run(binding.modelData.id)
            }

            // the keyboard's own Back and Forward key, whatever the binding is
            Shortcut {
                sequences: binding.modelData.also ? [binding.modelData.also] : []
                enabled: root.takes(binding.modelData, binding.modelData.also ?? "")
                autoRepeat: binding.modelData.repeats === true
                onActivated: root.run(binding.modelData.id)
            }
        }
    }

    // the platform's own key, unless the settings shortcut is the same one: two would cancel out
    Shortcut {
        sequences: [StandardKey.Preferences]
        enabled: portableText !== Shortcuts.key("settings")
        onActivated: Router.openSettings("")
        Component.onCompleted: Shortcuts.preferences = portableText
    }

    Shortcut {
        sequence: "Ctrl+Space"
        enabled: root.appShown
        onActivated: PlayerService.toggle()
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
}
