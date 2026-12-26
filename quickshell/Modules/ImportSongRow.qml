pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// One song of an import: what the file names, the track it would become and, when opened, the choices and a search.
Column {
    id: root

    // {row, title, artist, candidates, pick}
    required property var song
    property bool open: false
    property bool firstInGroup: false
    property bool lastInGroup: false
    readonly property var match: song.candidates[song.pick] ?? null
    readonly property bool searching: ImportService.searching[song.row] === true

    signal toggled
    signal picked(int candidate)

    spacing: Theme.groupedListGap

    function about(track) {
        return Phrases.joinAll([track.artist, track.album]);
    }

    component TrackLine: Item {
        id: line
        property var track: null

        AlbumArt {
            id: art
            anchors.left: parent.left
            anchors.verticalCenter: parent.verticalCenter
            width: PlayerMetrics.rowArtSize
            height: width
            item: line.track
            radius: Theme.cornerRadiusS
        }

        Column {
            anchors.left: art.right
            anchors.leftMargin: Theme.spacingM
            anchors.right: badge.left
            anchors.rightMargin: Theme.spacingS
            anchors.verticalCenter: parent.verticalCenter
            spacing: Theme.spacingXXS

            StyledText {
                width: parent.width
                text: line.track?.title ?? ""
                font.pixelSize: Theme.fontSizeMedium
                font.weight: Theme.fontWeightMedium
                color: Theme.surfaceText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                width: parent.width
                text: line.track ? root.about(line.track) : ""
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.surfaceVariantText
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        LibraryBadge {
            id: badge
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            libraryId: line.track?.library ?? ""
        }
    }

    DListItem {
        id: head
        width: parent.width
        surfaceColor: PlayerMetrics.listRowColor
        implicitHeight: Theme.listItemTwoLineHeight
        firstInGroup: root.firstInGroup
        lastInGroup: root.lastInGroup && !root.open
        Accessible.name: Phrases.named(Phrases.named(root.song.title, root.song.artist), root.match ? Phrases.named(root.match.title, root.about(root.match)) : fallback.text)
        onClicked: root.toggled()

        Column {
            id: source
            anchors.left: parent.left
            anchors.leftMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            width: (parent.width - Theme.spacingL * 4 - arrow.width - expand.width) * 0.45
            spacing: Theme.spacingXXS

            StyledText {
                width: parent.width
                text: root.song.title
                font.pixelSize: Theme.fontSizeMedium
                color: head.contentColor
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }

            StyledText {
                width: parent.width
                text: root.song.artist
                font.pixelSize: Theme.fontSizeSmall
                color: head.supportingContentColor
                elide: Text.ElideRight
                wrapMode: Text.NoWrap
                horizontalAlignment: Text.AlignLeft
            }
        }

        DIcon {
            id: arrow
            anchors.left: source.right
            anchors.leftMargin: Theme.spacingM
            anchors.verticalCenter: parent.verticalCenter
            name: I18n.isRtl ? "arrow_back" : "arrow_forward"
            size: Theme.iconSizeSmall
            color: head.supportingContentColor
        }

        Item {
            anchors.left: arrow.right
            anchors.leftMargin: Theme.spacingM
            anchors.right: expand.left
            anchors.rightMargin: Theme.spacingM
            anchors.top: parent.top
            anchors.bottom: parent.bottom

            TrackLine {
                anchors.fill: parent
                visible: root.match !== null
                track: root.match
            }

            StyledText {
                id: fallback
                anchors.verticalCenter: parent.verticalCenter
                visible: root.match === null
                text: root.song.candidates.length > 0 ? I18n.tr("Left out", "import: a song that won't be imported") : I18n.tr("No match", "import: a song nothing was found for")
                font.pixelSize: Theme.fontSizeMedium
                color: head.supportingContentColor
            }
        }

        DIcon {
            id: expand
            anchors.right: parent.right
            anchors.rightMargin: Theme.spacingL
            anchors.verticalCenter: parent.verticalCenter
            name: root.open ? "expand_less" : "expand_more"
            size: Theme.iconSize
            color: head.contentColor
        }
    }

    Loader {
        width: parent.width
        active: root.open
        visible: active

        sourceComponent: Column {
            spacing: Theme.groupedListGap

            Repeater {
                model: root.song.candidates.length + 1

                DListItem {
                    id: choice
                    required property int index
                    readonly property var track: root.song.candidates[index] ?? null
                    readonly property int value: track ? index : -1
                    width: parent.width
                    surfaceColor: PlayerMetrics.listRowColor
                    implicitHeight: Theme.listItemTwoLineHeight
                    firstInGroup: false
                    lastInGroup: false
                    Accessible.role: Accessible.RadioButton
                    Accessible.name: track ? Phrases.named(track.title, root.about(track)) : leaveOut.text
                    Accessible.checked: root.song.pick === value
                    onClicked: root.picked(value)

                    DIcon {
                        id: radio
                        anchors.left: parent.left
                        anchors.leftMargin: Theme.spacingXL
                        anchors.verticalCenter: parent.verticalCenter
                        name: root.song.pick === choice.value ? "radio_button_checked" : "radio_button_unchecked"
                        size: Theme.iconSize
                        color: root.song.pick === choice.value ? Theme.primary : choice.contentColor
                    }

                    TrackLine {
                        anchors.left: radio.right
                        anchors.leftMargin: Theme.spacingL
                        anchors.right: parent.right
                        anchors.rightMargin: Theme.spacingL
                        anchors.top: parent.top
                        anchors.bottom: parent.bottom
                        visible: choice.track !== null
                        track: choice.track
                    }

                    StyledText {
                        id: leaveOut
                        anchors.left: radio.right
                        anchors.leftMargin: Theme.spacingL
                        anchors.verticalCenter: parent.verticalCenter
                        visible: choice.track === null
                        text: I18n.tr("Leave out", "import: don't import this song")
                        font.pixelSize: Theme.fontSizeMedium
                        color: choice.contentColor
                    }
                }
            }

            DTextField {
                width: parent.width
                outlined: true
                labelText: root.searching ? I18n.tr("Searching", "a search is running") : I18n.tr("Search by title or artist", "import: field that looks for another match of a song")
                // not disabled, which would drop the focus
                readOnly: root.searching
                onAccepted: {
                    if (!root.searching)
                        ImportService.search(root.song.row, text.trim());
                }
            }
        }
    }
}
