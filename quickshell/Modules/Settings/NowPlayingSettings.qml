pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets

// Now playing: the player look, the style, the full view background, and a card per surface that opens its editor.
Item {
    id: root

    // a surface id: its editor is open (SettingsWindow sets it for "nowplaying/<surface>")
    property string subPage: ""

    readonly property var surfaces: ["bar", "fullBento", "fullM3e"]
    // one card for the full view: the layout of its current style
    readonly property var cards: ["bar", UiConfig.m3eStyle ? "fullM3e" : "fullBento"]
    readonly property var styleNames: [I18n.tr("Bento", "now playing player style"), I18n.tr("Material", "now playing player style")]
    // sub-views the settings search opens
    readonly property var subViews: surfaces
    readonly property string subTitle: (editor.item as SurfaceEditor)?.title ?? ""
    readonly property var playerLooks: ["floating", "card", "attached"]
    readonly property bool twoColumns: overview.width >= SettingsMetrics.overviewTwoColumnWidth

    function surfaceLabel(id) {
        switch (id) {
        case "fullBento":
            return I18n.tr("Full view · Bento", "now playing surface: the full view in the Bento style");
        case "fullM3e":
            return I18n.tr("Full view · Material", "now playing surface: the full view in the Material style");
        }
        return I18n.tr("Player", "now playing surface: the player at the bottom or side");
    }

    function previewOf(id) {
        switch (id) {
        case "fullBento":
            return bentoPreview;
        case "fullM3e":
            return m3ePreview;
        }
        return barPreview;
    }

    // the size a surface's preview is laid out at; height 0 = the component's own
    function previewSizeOf(id) {
        switch (id) {
        case "bar":
            return Qt.size(UiConfig.floatingLook ? PlayerMetrics.floatingMaxWidth : PlayerMetrics.compactBreakpoint, 0);
        }
        return Qt.size(PlayerMetrics.compactBreakpoint, PlayerMetrics.compactBreakpoint * 0.6);
    }

    function summaryOf(id) {
        const surface = UiConfig.surface(id);
        const count = Object.keys(surface.zones).reduce((n, z) => n + surface.zones[z].filter(i => !i.hidden).length, 0);
        return count === 1 ? I18n.tr("1 element", "now playing surface summary, singular") : I18n.tr("%1 elements", "now playing surface summary, plural").arg(count);
    }

    function openSubView(id) {
        subPage = id;
    }

    function goBack() {
        subPage = "";
    }

    function resetAll() {
        for (const id of surfaces)
            UiConfig.resetSurface(id);
        UiConfig.setNowPlaying({
            "style": "bento",
            "playerLook": "floating",
            "background": "plain"
        });
    }

    SettingsPage {
        id: overview
        visible: root.subPage === ""

        SettingsCard {
            SettingsButtonGroupRow {
                text: I18n.tr("Player look", "now playing setting")
                keywords: "bar bottom side panel lyrics queue pane flat background floating pill mini progress"
                description: I18n.tr("Floating stays at the bottom.", "player look description")
                model: [I18n.tr("Floating", "player look option"), I18n.tr("Card", "player look option"), I18n.tr("Attached", "player look option")]
                currentIndex: root.playerLooks.indexOf(UiConfig.nowPlaying.playerLook)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        UiConfig.setNowPlaying({
                            "playerLook": root.playerLooks[index]
                        });
                }
            }

            SettingsButtonGroupRow {
                text: I18n.tr("Style", "now playing setting")
                keywords: "bento material player side panel full view"
                model: root.styleNames
                currentIndex: UiConfig.playerStyles.indexOf(UiConfig.nowPlaying.style)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        UiConfig.setNowPlaying({
                            "style": UiConfig.playerStyles[index]
                        });
                }
            }

            SettingsButtonGroupRow {
                text: I18n.tr("Full view background", "now playing setting")
                keywords: "blur cover backdrop"
                model: [I18n.tr("Plain", "full view background option"), I18n.tr("Blurred cover", "full view background option")]
                currentIndex: UiConfig.fullBackgroundBlur ? 1 : 0
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        UiConfig.setNowPlaying({
                            "background": index === 1 ? "blur" : "plain"
                        });
                }
            }
        }

        Grid {
            id: cards
            width: parent.width
            columns: root.twoColumns ? 2 : 1
            spacing: Theme.spacingL

            Repeater {
                model: root.cards

                SurfaceCard {
                    required property string modelData
                    width: (cards.width - cards.spacing * (cards.columns - 1)) / cards.columns
                    title: root.surfaceLabel(modelData)
                    summary: root.summaryOf(modelData)
                    warning: UiConfig.problems(modelData)[0] ?? ""
                    preview: root.previewOf(modelData)
                    previewSize: root.previewSizeOf(modelData)
                    onClicked: root.subPage = modelData
                }
            }
        }

        SettingsCard {
            SettingsRow {
                title: I18n.tr("Reset all now playing", "now playing settings action")
                keywords: "defaults"
                subtitle: I18n.tr("Resets the player and both full views.", "reset now playing confirmation")
                iconName: "restart_alt"
                clickable: true
                onClicked: resetDialog.ask()
            }
        }
    }

    ConfirmDialog {
        id: resetDialog
        host: root
        title: I18n.tr("Reset now playing?", "reset now playing confirmation title")
        supportingText: I18n.tr("Resets the player and both full views.", "reset now playing confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: root.resetAll()
    }

    Loader {
        id: editor
        anchors.fill: parent
        active: root.surfaces.indexOf(root.subPage) >= 0
        sourceComponent: SurfaceEditor {
            surfaceId: root.subPage
            title: root.surfaceLabel(root.subPage)
            preview: root.previewOf(root.subPage)
            previewSize: root.previewSizeOf(root.subPage)
        }
    }

    Component {
        id: barPreview
        NowPlayingBar {
            floating: UiConfig.floatingLook
        }
    }

    Component {
        id: bentoPreview
        BentoPlayer {
            preview: true
        }
    }

    Component {
        id: m3ePreview
        M3EPlayer {
            preview: true
        }
    }
}
