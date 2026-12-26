//@ pragma Env QT_WAYLAND_DISABLE_WINDOWDECORATION=1
//@ pragma Env QSG_RENDER_LOOP=threaded
//@ pragma Env QT_QUICK_CONTROLS_STYLE=Material
// Qt 6.12's incremental GC can sweep the JS side of non-Item objects (SpringMotion in DTextField) while a nested component is still being created, leaving their functions undefined (QTBUG-152344).
//@ pragma Env QV4_GC_TIMELIMIT=0
//@ pragma UseQApplication
//@ pragma AppId io.github.conava.DuxMusic

pragma ComponentBehavior: Bound

import QtQuick
import Quickshell
import Quickshell.Wayland
import qs.Common
import qs.DCommon.Common as DC
import qs.Modules
import qs.Modules.Settings
import qs.Services

ShellRoot {
    id: root

    // the daemon sets it when it runs the embedded, read-only tree
    readonly property bool enableHotReload: Quickshell.env("DMUSIC_DISABLE_HOT_RELOAD") !== "1"

    Component.onCompleted: {
        Quickshell.watchFiles = enableHotReload;
        DC.Style.theme = Theme;
        DC.Style.settings = StyleSource;
        DC.I18n.backend = I18n;
        DC.Paths.backend = Paths;
        DC.Log.backend = Log;
        DC.Host.files = FilesService;
        DC.Host.ownWindowDecorations = Qt.binding(() => StyleSource.windowTitleBars);
        miniBuilt = miniShown;
        DaemonBridge.subscribeTopic("ui", e => {
            if (e.action === "show")
                root.show(e.window ?? "");
        });
        // the daemon holds a quit from the tray or CLI until this is answered
        DaemonBridge.subscribeTopic("quitting", () => SuggestionService.finish(() => DaemonBridge.acknowledge("quitting")));
    }

    // Closing the window keeps the daemon playing when "Keep running" is on; the UI process quits either way.
    function closeWindow() {
        // asked for again from now on, the daemon opens it anew once this process has ended
        DaemonBridge.call("ui.closing");
        SettingsData.flush();
        Router.flushUndo(() => SuggestionService.finish(() => Qt.quit()));
    }

    // The daemon stopping (CLI, tray or window menu) can arrive inside the settings write debounce
    Connections {
        target: DaemonBridge

        function onConnectedChanged() {
            if (!DaemonBridge.connected)
                SettingsData.flush();
        }
    }

    // The mini player stands in for the main window, which stays loaded and hidden. The daemon starts the UI with it
    // for `dmusic mini`.
    property bool miniWanted: Quickshell.env("DMUSIC_WINDOW") === "mini"
    readonly property bool miniShown: miniWanted && !Router.setupOpen
    // built on first use
    property bool miniBuilt: false
    onMiniShownChanged: {
        if (miniShown)
            miniBuilt = true;
        reportWindow();
    }

    // the daemon brings the same window back after a restart
    Connections {
        target: DaemonBridge
        function onConnectedChanged() {
            root.reportWindow();
        }
    }

    function reportWindow() {
        DaemonBridge.request("ui.window", {
            "window": miniShown ? "mini" : "main"
        });
    }

    function showMini() {
        if (miniShown || Router.setupOpen)
            return;
        mainWindow?.stepAside();
        miniWanted = true;
        Qt.callLater(() => (miniLoader.item as MiniWindow)?.takeFocus());
    }

    function showMain() {
        if (!miniWanted)
            return;
        miniWanted = false;
        mainWindow?.comeBack();
    }

    // window: "main", "mini", or "" to raise whichever is open (tray, MPRIS)
    function show(window) {
        if (window === "main")
            showMain();
        else if (window === "mini")
            showMini();
        raiseWindow();
    }

    LazyLoader {
        id: windowLoader
        active: true

        MainWindow {
            visible: !root.miniShown
            onCloseRequested: root.closeWindow()
            onMiniRequested: root.showMini()
        }
    }

    LazyLoader {
        id: miniLoader
        active: root.miniBuilt
        // started with the mini player, where showMini() never ran
        onItemChanged: Qt.callLater(() => (item as MiniWindow)?.takeFocus())

        MiniWindow {
            visible: root.miniShown
            onCloseRequested: root.closeWindow()
            onMainRequested: root.showMain()
        }
    }

    function raiseWindow() {
        const title = (miniShown ? miniLoader.item as MiniWindow : mainWindow)?.title ?? "";
        const own = (ToplevelManager.toplevels?.values ?? []).find(t => t.appId === WindowRuleService.appId && t.title === title);
        if (!own)
            return;
        if (own.minimized)
            own.minimized = false;
        own.activate();
    }

    // a link that opens a page needs the main window
    Connections {
        target: SearchService
        function onLinkRequested() {
            root.showMain();
        }
    }

    readonly property bool settingsInline: SettingsData.settingsWindow === "inline"
    readonly property MainWindow mainWindow: windowLoader.item as MainWindow
    readonly property SettingsWindow settingsWindow: settingsLoader.item as SettingsWindow

    // Inline settings need the main window, which is up only while the UI runs.
    function openSettings(page) {
        if (settingsInline && mainWindow) {
            mainWindow.openSettings(page);
            return;
        }
        settingsLoader.active = true;
        settingsWindow.open(page);
    }

    function moveSettings() {
        if (settingsInline && settingsWindow?.visible) {
            const page = settingsWindow.view.currentPage;
            settingsWindow.visible = false;
            mainWindow?.openSettings(page);
        } else if (!settingsInline && mainWindow?.inlineSettingsOpen) {
            const page = mainWindow.inlineSettings.currentPage;
            mainWindow.closeSettings();
            settingsLoader.active = true;
            settingsWindow.open(page);
        }
    }

    Connections {
        target: SettingsData
        // Deferred: the switch that changed it belongs to the settings being moved.
        function onSettingsWindowChanged() {
            Qt.callLater(root.moveSettings);
        }
    }

    Connections {
        target: Router
        function onSettingsRequested(page) {
            root.showMain();
            root.openSettings(page);
        }

        function onSettingsAtRequested(entry) {
            root.showMain();
            if (root.settingsInline && root.mainWindow) {
                root.mainWindow.openSettingsAt(entry);
                return;
            }
            settingsLoader.active = true;
            root.settingsWindow.openAt(entry);
        }

        function onRaiseRequested() {
            root.showMain();
            root.raiseWindow();
        }
    }

    // built once the main window is up and the event loop is idle, so the first open doesn't pay for it
    Timer {
        interval: 1
        running: windowLoader.item !== null && !root.settingsInline
        onTriggered: settingsLoader.active = true
    }

    LazyLoader {
        id: settingsLoader
        active: false

        // a child of the main window, so tiling compositors open it floating like a dialog
        SettingsWindow {
            parentWindow: windowLoader.item
        }
    }
}
