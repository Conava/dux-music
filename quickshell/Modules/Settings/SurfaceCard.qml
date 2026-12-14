import QtQuick
import qs.Common
import qs.DCommon.Widgets
import qs.Widgets

// A now-playing surface on the overview: a live preview, its name and a summary or its first problem.
DListItem {
    id: root

    property string title: ""
    // found by the settings search
    readonly property bool isSettingsEntry: true
    property string summary: ""
    // shown instead of the summary, in the summary's colour
    property string note: ""
    property string warning: ""
    property Component preview: null
    // the size the preview is laid out at before scaling down
    property size previewSize: Qt.size(1, 1)

    readonly property real previewHeight: Theme.listItemHeight * 3.5

    surfaceColor: SettingsMetrics.rowColor
    implicitHeight: content.height + SettingsMetrics.rowPaddingV * 2
    Accessible.name: title
    Accessible.description: warning !== "" ? warning : (note !== "" ? note : summary)

    Column {
        id: content
        x: SettingsMetrics.rowPaddingH
        y: SettingsMetrics.rowPaddingV
        width: root.width - SettingsMetrics.rowPaddingH * 2
        spacing: Theme.spacingM

        Preview {
            width: parent.width
            height: root.previewHeight
            preview: root.preview
            previewSize: root.previewSize
        }

        Row {
            width: parent.width
            spacing: Theme.spacingS

            Column {
                width: parent.width - chevron.width - parent.spacing
                spacing: Theme.spacingXXS

                StyledText {
                    width: parent.width
                    text: root.title
                    font.pixelSize: Theme.fontSizeMedium
                    font.weight: Theme.fontWeightMedium
                    color: root.contentColor
                    elide: Text.ElideRight
                    horizontalAlignment: Text.AlignLeft
                }

                StyledText {
                    width: parent.width
                    text: root.warning !== "" ? root.warning : (root.note !== "" ? root.note : root.summary)
                    font.pixelSize: Theme.fontSizeSmall
                    color: root.warning !== "" ? Theme.error : root.supportingContentColor
                    wrapMode: Text.WordWrap
                    horizontalAlignment: Text.AlignLeft
                }
            }

            DIcon {
                id: chevron
                anchors.verticalCenter: parent.verticalCenter
                name: I18n.isRtl ? "chevron_left" : "chevron_right"
                size: Theme.iconSize
                color: root.supportingContentColor
            }
        }
    }

    // a live, non-interactive, scaled-down copy of a component laid out at previewSize; the editor uses it too
    component Preview: Rectangle {
        id: area

        property Component preview: null
        property size previewSize: Qt.size(1, 1)

        implicitHeight: width * previewLoader.height / previewLoader.width
        radius: Theme.cornerRadiusS
        color: Theme.surface
        clip: true
        Accessible.ignored: true

        // a clipped zero-size parent keeps the real component out of the pointer's reach
        Item {
            width: 0
            height: 0
            clip: true

            Loader {
                id: previewLoader
                width: area.previewSize.width
                // height 0: the component's own height
                height: area.previewSize.height > 0 ? area.previewSize.height : Math.max(1, (item as Item)?.implicitHeight ?? 1)
                sourceComponent: area.preview
            }
        }

        ShaderEffectSource {
            readonly property real fit: Math.min(area.width / previewLoader.width, area.height / previewLoader.height)
            anchors.centerIn: parent
            width: previewLoader.width * fit
            height: previewLoader.height * fit
            sourceItem: previewLoader
            hideSource: true
            mipmap: true
            smooth: true
        }
    }
}
