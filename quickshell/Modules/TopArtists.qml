pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// The most played artists as one connected group of rows: rank, a ring filled by the share of the first, name and
// plays. A row opens the artist's page while that library is on.
Column {
    id: root

    // [{id, library, name, count}] from a statistics answer, most played first
    property var list: []
    // the Home shelf it is on, "" elsewhere
    property string shelfId: ""
    // 0 to 1: the rings fill to their share
    property real rise: 1

    spacing: Theme.groupedListGap

    Repeater {
        model: root.list

        DListItem {
            id: artistRow
            required property var modelData
            required property int index
            readonly property bool linked: modelData.id !== "" && CatalogService.enabledLibrary(modelData.library)
            // the catalog's own artist once it is loaded, else what the statistics know of it. Their id is
            // "library:artist", empty for an artist without one.
            readonly property var artist: CatalogService.artist(modelData.id) ?? ({
                    "id": modelData.id || modelData.library + ":?" + modelData.name,
                    "rawId": modelData.id.slice(modelData.id.indexOf(":") + 1),
                    "library": modelData.library,
                    "name": modelData.name
                })

            objectName: "statsArtist"
            width: root.width
            implicitHeight: PlayerMetrics.listRowHeight
            enabled: linked
            focusPolicy: linked ? Qt.StrongFocus : Qt.NoFocus
            surfaceColor: Theme.surfaceContainerHighest
            firstInGroup: index === 0
            lastInGroup: index === root.list.length - 1
            Accessible.role: linked ? Accessible.Link : Accessible.ListItem
            Accessible.name: Phrases.named(modelData.name, Phrases.plays(modelData.count))
            onClicked: Router.openArtist(modelData, undefined, root.shelfId)

            Row {
                anchors.fill: parent
                anchors.leftMargin: Theme.spacingM
                anchors.rightMargin: Theme.spacingM
                spacing: Theme.spacingM

                StyledText {
                    anchors.verticalCenter: parent.verticalCenter
                    width: Theme.spacingM
                    text: String(artistRow.index + 1)
                    font.pixelSize: Theme.fontSizeMedium
                    color: Theme.surfaceVariantText
                    horizontalAlignment: Text.AlignHCenter
                }

                DRingGauge {
                    anchors.verticalCenter: parent.verticalCenter
                    width: Theme.avatarSize
                    height: width
                    value: artistRow.modelData.count / Math.max(1, root.list[0]?.count ?? 0) * root.rise
                    trackColor: Theme.outlineVariant
                    strokeWidth: Theme.spacingXXS
                    animated: false

                    AlbumArt {
                        id: portrait
                        objectName: "statsArtistImage"
                        anchors.fill: parent
                        anchors.margins: Theme.spacingXS
                        visible: imageUrl !== "" && !bare
                        radius: Theme.fullRadius(width, height)
                        item: artistRow.artist
                        imageUrl: CatalogService.artistImageUrl(artistRow.artist)
                        placeholderIcon: "person"
                    }

                    StyledText {
                        anchors.centerIn: parent
                        visible: !portrait.visible
                        text: (Array.from(artistRow.modelData.name)[0] ?? "").toUpperCase()
                        font.pixelSize: Theme.fontSizeSmall
                        font.weight: Theme.fontWeightMedium
                        color: Theme.surfaceText
                    }
                }

                Column {
                    anchors.verticalCenter: parent.verticalCenter
                    width: parent.width - Theme.spacingM - Theme.avatarSize - parent.spacing * 2
                    spacing: Theme.spacingXXS

                    StyledText {
                        width: parent.width
                        text: artistRow.modelData.name
                        font.pixelSize: Theme.fontSizeMedium
                        color: Theme.surfaceText
                        elide: Text.ElideRight
                        wrapMode: Text.NoWrap
                        horizontalAlignment: Text.AlignLeft
                    }

                    StyledText {
                        width: parent.width
                        text: Phrases.plays(artistRow.modelData.count)
                        font.pixelSize: Theme.fontSizeSmall
                        color: Theme.surfaceVariantText
                        elide: Text.ElideRight
                        wrapMode: Text.NoWrap
                        horizontalAlignment: Text.AlignLeft
                    }
                }
            }
        }
    }
}
