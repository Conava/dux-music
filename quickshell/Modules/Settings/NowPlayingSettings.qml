pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Modules
import qs.DCommon.Widgets

// Now playing: previews of the player and the full view, which open their own pages, and what applies to both.
Item {
    id: root

    // "bar" (the player) | "view" (the full view) | "" (SettingsWindow sets it for "nowplaying/bar")
    property string subPage: ""

    // sub-views the settings search opens
    readonly property var subViews: ["bar", "view"]
    readonly property string subTitle: subPage === "bar" ? playerTitle : subPage === "view" ? viewTitle : ""
    readonly property var playerLooks: ["floating", "card"]
    readonly property var viewLayouts: ["side", "bar"]
    readonly property var seekbarStyles: ["slider", "bar"]
    readonly property var seekHandles: ["bar", "dot"]
    readonly property string playerTitle: I18n.tr("Player", "now playing surface: the player at the bottom or side")
    readonly property string viewTitle: I18n.tr("Full view", "now playing settings: name of the full view's preview")
    // room around the floating player for its shadow
    readonly property real previewPadding: UiConfig.floatingLook ? Theme.spacingL : 0
    // the width the player has in the window; height 0 = its own
    readonly property size previewSize: Qt.size(UiConfig.floatingLook ? PlayerMetrics.floatingMaxWidth + previewPadding * 2 : PlayerMetrics.compactBreakpoint, 0)
    readonly property size viewPreviewSize: Qt.size(PlayerMetrics.fullPreviewWidth, PlayerMetrics.fullPreviewHeight)
    // the floating player has none of these buttons
    readonly property string cardOnly: UiConfig.floatingLook ? I18n.tr("Choose the Card look first.", "why a player option is greyed out") : ""

    // a page this version doesn't have opens the overview
    function openSubView(id) {
        subPage = subViews.indexOf(id) >= 0 ? id : "";
    }

    function goBack() {
        subPage = "";
    }

    // the preview on top of a page of its own
    component PreviewPanel: Rectangle {
        id: panel

        property alias preview: picture.preview
        property alias previewSize: picture.previewSize
        property alias asynchronous: picture.asynchronous

        width: parent?.width ?? 0
        height: picture.height + SettingsMetrics.rowPaddingV * 2
        radius: Theme.cornerRadiusL
        color: SettingsMetrics.rowColor

        SurfaceCard.Preview {
            id: picture
            x: SettingsMetrics.rowPaddingH
            y: SettingsMetrics.rowPaddingV
            width: parent.width - SettingsMetrics.rowPaddingH * 2
            height: Math.min(implicitHeight, Theme.listItemHeight * 5.5)
        }
    }

    SettingsPage {
        visible: root.subPage === ""

        Grid {
            id: previews
            readonly property bool stacked: width < SettingsMetrics.previewsSideBySideMinWidth
            readonly property real cardWidth: stacked ? width : (width - columnSpacing) / 2
            width: parent.width
            columns: stacked ? 1 : 2
            columnSpacing: Theme.spacingS
            rowSpacing: Theme.spacingS

            SurfaceCard {
                objectName: "playerCard"
                width: previews.cardWidth
                title: root.playerTitle
                summary: UiConfig.floatingLook ? I18n.tr("Floating", "player look option") : I18n.tr("Card", "player look option")
                preview: barPreview
                previewSize: root.previewSize
                onClicked: root.subPage = "bar"
            }

            SurfaceCard {
                objectName: "fullViewCard"
                width: previews.cardWidth
                title: root.viewTitle
                summary: UiConfig.sideLayout ? I18n.tr("Side panel", "full view layout: lyrics and queue in panels beside the player") : I18n.tr("Bottom bar", "full view layout: every control in a bar at the bottom")
                preview: fullPreview
                previewSize: root.viewPreviewSize
                // it takes several frames to build
                asynchronous: true
                onClicked: root.subPage = "view"
            }
        }

        SettingsCard {
            SettingsRow {
                title: I18n.tr("Reset all now playing", "now playing settings action")
                keywords: "defaults"
                iconName: "restart_alt"
                clickable: true
                onClicked: (resetDialog.get() as ConfirmDialog).ask()
            }
        }

        // last: its handle and wave rows come and go with the style
        SettingsCard {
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
    }

    OnDemand {
        id: resetDialog

        ConfirmDialog {
            host: root
            title: I18n.tr("Reset now playing?", "reset now playing confirmation title")
            supportingText: I18n.tr("This will reset the player and the full view to their defaults.", "reset now playing confirmation")
            confirmText: I18n.tr("Reset", "button that restores the defaults")
            onConfirmed: UiConfig.resetNowPlaying()
        }
    }

    Loader {
        anchors.fill: parent
        active: root.subPage === "bar"
        sourceComponent: SettingsPage {
            PreviewPanel {
                preview: barPreview
                previewSize: root.previewSize
            }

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

                SettingsToggleRow {
                    text: I18n.tr("Album name", "now playing setting: the album beside the artist")
                    keywords: "player track record"
                    checked: UiConfig.nowPlaying.showAlbum
                    onToggled: value => UiConfig.setNowPlaying({
                            "showAlbum": value
                        })
                }

                SettingsToggleRow {
                    text: I18n.tr("Add to playlist button", "now playing setting")
                    description: root.cardOnly
                    keywords: "player save"
                    enabled: !UiConfig.floatingLook
                    checked: UiConfig.nowPlaying.showAddToPlaylist
                    onToggled: value => UiConfig.setNowPlaying({
                            "showAddToPlaylist": value
                        })
                }

                SettingsToggleRow {
                    text: I18n.tr("Device button", "now playing setting: the playback device picker's button")
                    description: root.cardOnly
                    keywords: "player output speaker cast"
                    enabled: !UiConfig.floatingLook
                    checked: UiConfig.nowPlaying.showDevice
                    onToggled: value => UiConfig.setNowPlaying({
                            "showDevice": value
                        })
                }

                SettingsToggleRow {
                    text: I18n.tr("Volume control", "now playing setting")
                    description: root.cardOnly
                    keywords: "player loudness slider mute"
                    enabled: !UiConfig.floatingLook
                    checked: UiConfig.nowPlaying.showVolume
                    onToggled: value => UiConfig.setNowPlaying({
                            "showVolume": value
                        })
                }
            }
        }
    }

    Loader {
        anchors.fill: parent
        active: root.subPage === "view"
        sourceComponent: SettingsPage {
            PreviewPanel {
                objectName: "fullViewPreview"
                preview: fullPreview
                previewSize: root.viewPreviewSize
                asynchronous: true
            }

            SettingsCard {
                SettingsButtonGroupRow {
                    text: I18n.tr("Full view layout", "now playing setting")
                    keywords: "expanded player side bar lyrics queue panels"
                    model: [I18n.tr("Side panel", "full view layout: lyrics and queue in panels beside the player"), I18n.tr("Bottom bar", "full view layout: every control in a bar at the bottom")]
                    currentIndex: root.viewLayouts.indexOf(UiConfig.nowPlaying.layout)
                    onSelectionChanged: (index, selected) => {
                        if (selected)
                            UiConfig.setNowPlaying({
                                "layout": root.viewLayouts[index]
                            });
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

            // last: only the bottom bar has it
            SettingsCard {
                visible: !UiConfig.sideLayout

                SettingsRow {
                    title: I18n.tr("Full view controls", "now playing setting")
                    keywords: "dock bar bottom card integrated flush"

                    FullViewCards {}
                }
            }
        }
    }

    Component {
        id: barPreview
        Item {
            implicitHeight: previewBar.implicitHeight + root.previewPadding * 2

            NowPlayingBar {
                id: previewBar
                x: root.previewPadding
                y: root.previewPadding
                width: parent.width - root.previewPadding * 2
                floating: UiConfig.floatingLook
            }
        }
    }

    Component {
        id: fullPreview
        FullViewPreview {}
    }
}
