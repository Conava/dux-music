import QtQuick
import qs.Common
import qs.DCommon.Widgets

DFlickable {
    id: root

    default property alias content: column.data
    property alias spacing: column.spacing
    property real contentMaxWidth: SettingsMetrics.contentMaxWidth
    property alias bottomPadding: column.bottomPadding

    // the view reaches this far past the column on both sides, so a focus ring at the column's edge isn't clipped; whole pixels, or the content blurs
    readonly property real ringRoom: Math.ceil(Theme.focusRingOffset + Theme.focusRingWidth)

    // builds every SettingsSection, also those the setup hides: the settings search reads and opens their rows
    property bool buildAll: false
    onBuildAllChanged: buildSections()

    // a page's own sections come and go with the setup; one inside a row stays
    readonly property int wantedSections: column.children.filter(c => c.isSettingsSection === true && c.wanted).length
    property bool completed: false
    // sections below the window are still to be built
    property bool building: false
    Component.onCompleted: {
        completed = true;
        buildSections();
    }
    onWantedSectionsChanged: buildSections()

    // the first one, in the page's order, that isn't built yet
    function nextSection(item) {
        for (const child of item.children) {
            const section = child.isSettingsSection === true;
            const next = section && !child.active ? (child.wanted || buildAll ? child : null) : nextSection(child);
            if (next)
                return next;
        }
        return null;
    }

    // Columns, rows and grids place their items before the next frame; the heights are needed in this one.
    function layOut(item) {
        for (const child of item.children) {
            if (child.visible)
                layOut(child);
        }
        item.forceLayout?.();
    }

    // where a section that isn't built yet will start: an empty item isn't placed
    function sectionTop(section) {
        let end = 0;
        for (const c of section.parent.children) {
            if (c === section)
                break;
            if (c.visible && c.height > 0)
                end = c.y + c.height;
        }
        return section.parent.mapToItem(column, 0, end).y;
    }

    // Top down, as far as the window reaches; the frames after the first one build the rest.
    function buildSections() {
        if (!completed)
            return;
        let next = nextSection(column);
        while (next) {
            if (!buildAll) {
                layOut(column);
                if (sectionTop(next) >= contentY + height)
                    break;
            }
            next.active = true;
            next = nextSection(column);
        }
        building = next !== null;
    }

    FrameAnimation {
        running: root.building
        onTriggered: {
            if (currentFrame < 2)
                return;
            const next = root.nextSection(column);
            if (next)
                next.active = true;
            else
                root.building = false;
        }
    }

    anchors.fill: parent
    anchors.leftMargin: -ringRoom
    anchors.rightMargin: -ringRoom
    clip: true
    contentHeight: column.height + Theme.spacingXL
    contentWidth: width

    Column {
        id: column
        topPadding: Theme.spacingXS
        width: Math.min(root.contentMaxWidth, parent.width - root.ringRoom * 2)
        bottomPadding: SettingsMetrics.pagePaddingV
        anchors.horizontalCenter: parent.horizontalCenter
        spacing: Theme.spacingL
    }
}
