pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// One online library's group in app search: a few songs as rows, then one row each of albums and artists. The title
// and the sub-labels open the library's full search. `result` is the library's entry of OnlineCatalogService.search,
// or null while none came.
Column {
    id: root

    required property string libraryName
    property string libraryId: ""
    property var result: null
    property bool loading: false
    property var trackLines: ["artist", "album"]
    property var trackLineOptions: ({})

    readonly property bool failed: result?.error !== undefined
    readonly property var tracks: result?.tracks ?? []
    readonly property bool hasResults: !failed && ["tracks", "albums", "artists"].some(k => (result?.[k] ?? []).length > 0)
    readonly property int songRows: 4
    readonly property real tileCell: PlayerMetrics.shelfArtSize + PlayerMetrics.tileInset * 2 + Theme.spacingXS
    // as many tiles as fit the width in one row
    readonly property CountWidth countWidth: CountWidth {
        item: root
    }
    readonly property int tilesPerRow: Math.max(1, Math.floor((countWidth.width + PlayerMetrics.tileInset * 2 + Theme.spacingXS) / tileCell))
    readonly property var albumEntries: (result?.albums ?? []).slice(0, tilesPerRow)
    readonly property var artistEntries: (result?.artists ?? []).slice(0, tilesPerRow)
    readonly property var albumOptions: UiConfig.pageOptions("albums", "")
    readonly property var shownTracks: tracks.slice(0, songRows)
    // an empty answer shows nothing; the page says "Nothing matches" when no section has anything
    readonly property bool shown: loading || failed || hasResults

    // the keyboard's lines in app search: each song row, then the album tiles and the artist tiles as one line each
    function lines(): var {
        if (!hasResults)
            return [];
        const items = repeater => {
            const all = [];
            for (let i = 0; i < repeater.count; i++) {
                const item = repeater.itemAt(i);
                if (item?.visible)
                    all.push(item);
            }
            return all;
        };
        return items(trackRows).map(row => [row]).concat([items(albumRow), items(artistRow)].filter(line => line.length > 0));
    }

    function openSearch(type) {
        Router.go("catalogSearch", libraryId + "/" + type);
    }

    // a link with a trailing chevron that flips in RTL
    component LinkLabel: Item {
        id: link

        property alias text: label.text
        property alias font: label.font
        property alias color: label.color
        property real topPadding: 0

        signal activated

        implicitWidth: label.width + chevron.width
        implicitHeight: topPadding + label.implicitHeight

        LinkText {
            id: label
            anchors.left: parent.left
            y: link.topPadding
            width: Math.min(implicitWidth, root.width - chevron.width)
            onActivated: link.activated()
        }

        DIcon {
            id: chevron
            anchors.left: label.right
            anchors.verticalCenter: label.verticalCenter
            name: "chevron_right"
            rotation: I18n.isRtl ? 180 : 0
            size: label.font.pixelSize
            color: label.color

            MouseArea {
                anchors.fill: parent
                cursorShape: Qt.PointingHandCursor
                onClicked: link.activated()
            }
        }
    }

    width: parent?.width ?? 0
    spacing: PlayerMetrics.sectionSpacing
    visible: shown

    LinkLabel {
        topPadding: Theme.spacingM
        text: root.libraryName
        font.pixelSize: Theme.fontSizeXLarge
        font.weight: Theme.fontWeightMedium
        color: Theme.surfaceText
        onActivated: root.openSearch("tracks")
    }

    Row {
        visible: root.loading && !root.hasResults && !root.failed
        spacing: Theme.spacingM

        DLoadingIndicator {
            anchors.verticalCenter: parent.verticalCenter
            size: Theme.iconSizeLarge
        }

        StyledText {
            anchors.verticalCenter: parent.verticalCenter
            text: I18n.tr("Loading", "something still waiting for data: the play button, a list")
            font.pixelSize: Theme.fontSizeMedium
            color: Theme.surfaceVariantText
        }
    }

    StyledText {
        width: parent.width
        visible: root.failed
        text: I18n.tr("Couldn't search %1", "toast when searching a library fails, %1 is the library").arg(root.libraryName)
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.surfaceVariantText
        horizontalAlignment: Text.AlignLeft
    }

    Column {
        id: trackSection
        width: parent.width
        visible: root.shownTracks.length > 0
        spacing: PlayerMetrics.sectionSpacing

        LinkLabel {
            text: I18n.tr("Songs", "online catalog search: the songs section and its filter")
            font.pixelSize: Theme.fontSizeLarge
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            onActivated: root.openSearch("tracks")
        }

        Column {
            width: parent.width
            spacing: Theme.groupedListGap

            Repeater {
                id: trackRows
                model: root.shownTracks

                TrackRow {
                    required property var modelData
                    required property int index
                    width: trackSection.width
                    track: modelData
                    showArt: true
                    lines: root.trackLines
                    lineOptions: root.trackLineOptions
                    firstInGroup: index === 0
                    lastInGroup: index === root.shownTracks.length - 1
                    onActivated: PlayerService.playTracks(PlayerService.refsOf(root.tracks), index, {
                        "type": "search"
                    })
                }
            }
        }
    }

    Column {
        width: parent.width
        visible: root.albumEntries.length > 0
        spacing: Theme.spacingS

        LinkLabel {
            text: UiConfig.typeLabel("albums")
            font.pixelSize: Theme.fontSizeLarge
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            onActivated: root.openSearch("albums")
        }

        Row {
            x: -PlayerMetrics.tileInset
            spacing: Theme.spacingXS

            Repeater {
                id: albumRow
                model: root.albumEntries

                MediaTile {
                    required property var modelData
                    width: PlayerMetrics.shelfArtSize + PlayerMetrics.tileInset * 2
                    kind: "album"
                    item: modelData
                    lines: root.albumOptions.lines
                    lineOptions: root.albumOptions.lineOptions ?? ({})
                }
            }
        }
    }

    Column {
        width: parent.width
        visible: root.artistEntries.length > 0
        spacing: Theme.spacingS

        LinkLabel {
            text: UiConfig.typeLabel("artists")
            font.pixelSize: Theme.fontSizeLarge
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            onActivated: root.openSearch("artists")
        }

        Row {
            x: -PlayerMetrics.tileInset
            spacing: Theme.spacingXS

            Repeater {
                id: artistRow
                model: root.artistEntries

                MediaTile {
                    required property var modelData
                    width: PlayerMetrics.shelfArtSize + PlayerMetrics.tileInset * 2
                    kind: "artist"
                    item: modelData
                }
            }
        }
    }
}
