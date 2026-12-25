import QtQuick
import qs.Common
import qs.DCommon.Widgets

// A now-playing surface on the overview: a live preview, its name and a summary or its first problem.
DListItem {
    id: root

    property string title: ""
    // found by the settings search
    readonly property bool isSettingsEntry: true
    property string summary: ""
    property string warning: ""
    property Component preview: null
    // the size the preview is laid out at before scaling down
    property size previewSize: Qt.size(1, 1)

    readonly property real previewHeight: Theme.listItemHeight * 3.5

    surfaceColor: SettingsMetrics.rowColor
    implicitHeight: content.height + SettingsMetrics.rowPaddingV * 2
    Accessible.name: title
    Accessible.description: warning !== "" ? warning : summary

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
                    text: root.warning !== "" ? root.warning : root.summary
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

    // A live, scaled-down picture of a component laid out at previewSize; the editor uses it too. The component has no
    // parent item: it gets its window from the ShaderEffectSource, and no pointer, Tab stop or screen reader finds it.
    component Preview: Rectangle {
        id: area

        property Component preview: null
        property size previewSize: Qt.size(1, 1)
        // builds a heavy preview over several frames
        property alias asynchronous: previewLoader.asynchronous

        // false once the page has scrolled it out of sight
        readonly property bool inView: {
            for (let p = area.parent; p; p = p.parent) {
                const view = p as Flickable;
                if (!view)
                    continue;
                // read to follow scrolling and a changing page height, which move the picture
                view.contentY;
                view.contentHeight;
                const top = area.mapToItem(view, 0, 0).y;
                return top < view.height && top + area.height > 0;
            }
            return true;
        }
        // without a parent the component doesn't notice a hidden page
        readonly property bool showing: visible && Window.visibility !== Window.Minimized && Window.visibility !== Window.Hidden

        implicitHeight: width * previewLoader.height / previewLoader.width
        radius: Theme.cornerRadiusS
        color: Theme.surface
        clip: true
        Accessible.ignored: true

        ShaderEffectSource {
            readonly property real fit: Math.min(area.width / previewLoader.width, area.height / previewLoader.height)
            anchors.centerIn: parent
            width: previewLoader.width * fit
            height: previewLoader.height * fit
            mipmap: true
            smooth: true
            // hiding the source instead would leave parts of a picture built out of sight unbuilt
            live: area.showing && area.inView
            sourceItem: Loader {
                id: previewLoader
                // seekbars in the picture don't move on their own, which would redraw the window every frame
                readonly property bool stillPicture: true
                width: area.previewSize.width
                // height 0: the component's own height
                height: area.previewSize.height > 0 ? area.previewSize.height : Math.max(1, (item as Item)?.implicitHeight ?? 1)
                visible: area.showing
                sourceComponent: area.preview
            }
        }
    }
}
