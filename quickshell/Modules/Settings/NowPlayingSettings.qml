pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets

// Now playing: the player look and seekbar, previews of the player and the full view, the full view's options.
Item {
    id: root

    // "bar": the player's editor is open (SettingsWindow sets it for "nowplaying/bar")
    property string subPage: ""

    // sub-views the settings search opens
    readonly property var subViews: ["bar"]
    readonly property string subTitle: (editor.item as SurfaceEditor)?.title ?? ""
    readonly property var playerLooks: ["floating", "card"]
    readonly property var viewLayouts: ["side", "bar"]
    readonly property var seekbarStyles: ["slider", "bar"]
    readonly property var seekHandles: ["bar", "dot"]
    readonly property string playerTitle: I18n.tr("Player", "now playing surface: the player at the bottom or side")
    // the width the player has in the window; height 0 = its own
    readonly property size previewSize: Qt.size(UiConfig.floatingLook ? PlayerMetrics.floatingMaxWidth : PlayerMetrics.compactBreakpoint, 0)

    function summary() {
        const surface = UiConfig.surface("bar");
        const count = Object.keys(surface.zones).reduce((n, z) => n + surface.zones[z].filter(i => !i.hidden).length, 0);
        return count === 1 ? I18n.tr("1 element", "now playing surface summary, singular") : I18n.tr("%1 elements", "now playing surface summary, plural").arg(count);
    }

    // an editor this version no longer has opens the overview
    function openSubView(id) {
        subPage = subViews.indexOf(id) >= 0 ? id : "";
    }

    function goBack() {
        subPage = "";
    }

    function resetAll() {
        UiConfig.resetSurface("bar");
        UiConfig.setNowPlaying({
            "playerLook": "floating",
            "layout": "side",
            "sidePanes": "tabs",
            "ambient": false,
            "controls": "card",
            "seekbar": "slider",
            "seekHandle": "bar",
            "seekWavy": true
        });
    }

    SettingsPage {
        id: overview
        visible: root.subPage === ""

        SettingsCard {
            SettingsButtonGroupRow {
                text: I18n.tr("Player look", "now playing setting")
                keywords: "bar bottom side panel lyrics queue pane flat background floating pill mini progress"
                model: [I18n.tr("Floating", "player look option"), I18n.tr("Card", "player look option")]
                currentIndex: root.playerLooks.indexOf(UiConfig.nowPlaying.playerLook)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        UiConfig.setNowPlaying({
                            "playerLook": root.playerLooks[index]
                        });
                }
            }

            SettingsButtonGroupRow {
                text: I18n.tr("Seekbar", "bar setting")
                keywords: "progress position slider bar style full view"
                model: [I18n.tr("Slider", "seekbar style option: a thin line with a handle"), I18n.tr("Bar", "seekbar style option: a thick bar that fills up")]
                currentIndex: root.seekbarStyles.indexOf(UiConfig.nowPlaying.seekbar)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        UiConfig.setNowPlaying({
                            "seekbar": root.seekbarStyles[index]
                        });
                }
            }

            SettingsButtonGroupRow {
                visible: UiConfig.seekSlider
                text: I18n.tr("Handle", "now playing setting: the shape of the seekbar's handle")
                keywords: "seekbar slider thumb knob round"
                model: [I18n.tr("Bar", "seekbar handle option: an upright bar"), I18n.tr("Dot", "seekbar handle option: a round handle")]
                currentIndex: root.seekHandles.indexOf(UiConfig.nowPlaying.seekHandle)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        UiConfig.setNowPlaying({
                            "seekHandle": root.seekHandles[index]
                        });
                }
            }

            SettingsToggleRow {
                visible: UiConfig.seekSlider
                text: I18n.tr("Wavy", "now playing setting: the seekbar's played part is a wave")
                keywords: "seekbar slider wave squiggly animated"
                checked: UiConfig.seekWavy
                onToggled: value => UiConfig.setNowPlaying({
                        "seekWavy": value
                    })
            }
        }

        // both in sight while the options above change
        Grid {
            id: previews
            readonly property bool stacked: width < SettingsMetrics.previewsSideBySideMinWidth
            readonly property real cardWidth: stacked ? width : (width - columnSpacing) / 2
            width: parent.width
            columns: stacked ? 1 : 2
            columnSpacing: Theme.spacingS
            rowSpacing: Theme.spacingS

            SurfaceCard {
                id: playerCard
                width: previews.cardWidth
                title: root.playerTitle
                summary: root.summary()
                warning: UiConfig.problems("bar")[0] ?? ""
                preview: barPreview
                previewSize: root.previewSize
                onClicked: root.subPage = "bar"
            }

            Rectangle {
                id: viewCard
                width: previews.cardWidth
                height: previews.stacked ? viewContent.height + SettingsMetrics.rowPaddingV * 2 : playerCard.height
                radius: playerCard.topLeftRadius
                color: SettingsMetrics.rowColor
                Accessible.role: Accessible.Graphic
                Accessible.name: viewTitle.text

                Column {
                    id: viewContent
                    x: SettingsMetrics.rowPaddingH
                    y: SettingsMetrics.rowPaddingV
                    width: parent.width - SettingsMetrics.rowPaddingH * 2
                    spacing: Theme.spacingM

                    SurfaceCard.Preview {
                        id: viewPreview
                        objectName: "fullViewPreview"
                        width: parent.width
                        height: playerCard.previewHeight
                        // built after the page's first frame, so the page opens no slower for it
                        property bool ready: false
                        preview: ready ? fullPreview : null
                        previewSize: Qt.size(PlayerMetrics.fullPreviewWidth, PlayerMetrics.fullPreviewHeight)

                        FrameAnimation {
                            running: viewPreview.showing && !viewPreview.ready
                            onTriggered: {
                                if (currentFrame > 1)
                                    viewPreview.ready = true;
                            }
                        }
                    }

                    StyledText {
                        id: viewTitle
                        width: parent.width
                        text: I18n.tr("Full view", "now playing settings: name of the full view's preview")
                        font.pixelSize: Theme.fontSizeMedium
                        font.weight: Theme.fontWeightMedium
                        elide: Text.ElideRight
                        horizontalAlignment: Text.AlignLeft
                        Accessible.ignored: true
                    }
                }
            }
        }

        SettingsCard {
            SettingsButtonGroupRow {
                text: I18n.tr("Full view layout", "now playing setting")
                keywords: "expanded player side bar"
                model: [I18n.tr("Side panel", "full view layout: lyrics and queue in panels beside the player"), I18n.tr("Bottom bar", "full view layout: every control in a bar at the bottom")]
                currentIndex: root.viewLayouts.indexOf(UiConfig.nowPlaying.layout)
                onSelectionChanged: (index, selected) => {
                    if (selected)
                        UiConfig.setNowPlaying({
                            "layout": root.viewLayouts[index]
                        });
                }
            }

            SettingsRow {
                visible: UiConfig.sideLayout
                title: I18n.tr("Lyrics and queue", "now playing setting: how the full view's side panels are opened")
                keywords: "full view side panel one two panels tabs buttons"

                FullViewCards {}
            }

            SettingsRow {
                visible: !UiConfig.sideLayout
                title: I18n.tr("Full view controls", "now playing setting")
                keywords: "dock bar bottom card integrated flush"

                FullViewCards {
                    controls: true
                }
            }

            SettingsToggleRow {
                text: I18n.tr("Ambient mode", "now playing setting: the blurred cover behind the full view")
                description: I18n.tr("Blurs the cover behind the full view.", "now playing setting description")
                keywords: "blur cover background backdrop full view"
                checked: UiConfig.ambientMode
                onToggled: value => UiConfig.setNowPlaying({
                        "ambient": value
                    })
            }
        }

        SettingsCard {
            SettingsRow {
                title: I18n.tr("Reset all now playing", "now playing settings action")
                keywords: "defaults"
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
        supportingText: I18n.tr("Resets the player and the full view.", "reset now playing confirmation")
        confirmText: I18n.tr("Reset", "button that restores the defaults")
        onConfirmed: root.resetAll()
    }

    Loader {
        id: editor
        anchors.fill: parent
        active: root.subPage === "bar"
        sourceComponent: SurfaceEditor {
            surfaceId: "bar"
            title: root.playerTitle
            preview: barPreview
            previewSize: root.previewSize
        }
    }

    Component {
        id: barPreview
        NowPlayingBar {
            floating: UiConfig.floatingLook
        }
    }

    Component {
        id: fullPreview
        FullViewPreview {}
    }
}
