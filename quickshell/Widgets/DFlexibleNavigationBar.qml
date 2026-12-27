pragma ComponentBehavior: Bound

import QtQuick
import qs.DCommon.Common
import qs.DCommon.Widgets
import "../DCommon/Common/WheelInput.js" as WheelInput

// M3 Expressive's flexible navigation bar: the same entries with the label beside the icon, under it or left out. Same
// model and signal as DNavigationBar ([{text, icon, action}], currentIndex, activated). Picking the form is up to the
// owner: widthsOf says what each entry of a list takes with its label beside the icon, whatever the bar shows.
FocusScope {
    id: root

    property var model: []
    property int currentIndex: -1
    // "inline": icon and label in one pill, "inlineIcons": the same pills without labels, both as wide as their entries;
    // "stacked": the label under the indicator, "stackedIcons": the indicators alone, both sharing the bar's width
    property string form: "inline"
    // between inline entries
    property real spacing: Style.spacingXS
    // an inline entry without its label
    property real iconEntryWidth: Style.minimumTouchTargetSize
    property string tooltipSide: "bottom"
    // the icon, the indicator of the stacked forms and the pill of the inline ones; a bar can ask for larger ones
    property real iconSize: Style.iconSize
    property real indicatorWidth: Style.navigationIndicatorWidth
    property real indicatorHeight: Style.navigationIndicatorHeight
    property real pillHeight: Style.buttonHeightS
    // at least this high, whatever the form
    property real minHeight: 0
    // what stands on the surface behind the bar; the owner sets them when that surface asks for more contrast
    property color mutedColor: Style.onSurfaceVariant
    property color selectedLabelColor: Style.secondary
    property color pillColor: Style.selectedContainer

    signal activated(int index)

    readonly property int count: model.length
    readonly property bool stacked: form === "stacked" || form === "stackedIcons"
    readonly property bool labelled: form === "inline" || form === "stacked"
    // room around the entries so the clipped view doesn't cut their focus ring
    readonly property real ringRoom: Style.focusRingOffset + Style.focusRingWidth
    readonly property real labelMaxWidth: 148
    readonly property real stackedMaxWidth: 120
    readonly property var labelWidths: labelWidthsOf(model)
    readonly property var itemWidths: widthsOf(model)
    readonly property real stackedWidth: Math.max(form === "stacked" ? 0 : Style.minimumTouchTargetSize, Math.min(stackedMaxWidth, (width - ringRoom * 2) / Math.max(1, count)))
    // the entry a key would act on: an action the keyboard moved to, else the selected entry
    property int highlighted: -1
    readonly property int keyIndex: highlighted >= 0 ? highlighted : currentIndex >= 0 ? currentIndex : firstPage(-1, 1)

    function labelWidthsOf(entries: var): var {
        // the metrics function doesn't tell a binding about a new font
        void metrics.font;
        return entries.map(e => Math.min(labelMaxWidth, Math.ceil(metrics.advanceWidth(e.text))));
    }

    function widthsOf(entries: var): var {
        return labelWidthsOf(entries).map(w => Style.spacingM + iconSize + Style.spacingS + w + Style.spacingL);
    }

    function isAction(index: int): bool {
        return model[index]?.action === true;
    }

    // The next entry that isn't an action from `from` on, around the ends; -1 without one. Selection follows the arrow
    // keys, and arrowing past an action must not run it.
    function firstPage(from: int, step: int): int {
        for (let i = 1; i <= count; i++) {
            const index = ((from + step * i) % count + count) % count;
            if (!isAction(index))
                return index;
        }
        return -1;
    }

    function select(index: int): void {
        highlighted = -1;
        if (index >= 0)
            activated(index);
    }

    // Home and End reach an action too, which Enter then runs
    function moveToEnd(index: int): void {
        if (isAction(index))
            highlighted = index;
        else
            select(index);
    }

    function reveal(): void {
        row.forceLayout();
        const item = entries.itemAt(keyIndex);
        const most = Math.max(0, view.contentWidth - view.width);
        if (!item) {
            view.contentX = I18n.isRtl ? most : 0;
            return;
        }
        const at = row.x + item.x;
        view.contentX = Math.max(0, Math.min(most, at - ringRoom, Math.max(view.contentX, at + item.width + ringRoom - view.width)));
    }

    implicitWidth: row.implicitWidth + ringRoom * 2
    implicitHeight: Math.max(minHeight, form === "stacked" ? Math.max(Style.navigationHeight, Style.navigationVerticalPadding * 2 + indicatorHeight + Style.spacingXS + Math.ceil(stackedMetrics.height)) : form === "stackedIcons" ? Style.minimumTouchTargetSize : Style.buttonHeightM)
    activeFocusOnTab: true
    // the row turns itself around, and a mirrored window would turn it back
    LayoutMirroring.enabled: false
    LayoutMirroring.childrenInherit: true
    Accessible.role: Accessible.PageTabList

    onCurrentIndexChanged: {
        highlighted = -1;
        revealTimer.restart();
    }
    onHighlightedChanged: revealTimer.restart()
    onWidthChanged: revealTimer.restart()
    onFormChanged: revealTimer.restart()
    onModelChanged: {
        highlighted = -1;
        revealTimer.restart();
    }
    onActiveFocusChanged: {
        if (!activeFocus)
            highlighted = -1;
    }

    Keys.onPressed: event => {
        if (count === 0 || event.modifiers & (Qt.ControlModifier | Qt.AltModifier | Qt.MetaModifier))
            return;
        switch (event.key) {
        case Qt.Key_Left:
        case Qt.Key_Right:
            const step = (event.key === Qt.Key_Right) !== I18n.isRtl ? 1 : -1;
            select(firstPage(highlighted >= 0 || currentIndex >= 0 ? keyIndex : step > 0 ? -1 : count, step));
            break;
        case Qt.Key_Home:
            moveToEnd(0);
            break;
        case Qt.Key_End:
            moveToEnd(count - 1);
            break;
        case Qt.Key_Return:
        case Qt.Key_Enter:
        case Qt.Key_Space:
            if (event.isAutoRepeat || keyIndex < 0)
                return;
            activated(keyIndex);
            break;
        default:
            return;
        }
        event.accepted = true;
    }

    FontMetrics {
        id: metrics
        font.family: Style.fontFor("ui")
        font.pixelSize: Style.fontSizeMedium
        font.weight: Style.fontWeightMedium
    }

    FontMetrics {
        id: stackedMetrics
        font.family: Style.fontFor("ui")
        font.pixelSize: Style.fontSizeSmall
        font.weight: Style.fontWeightMedium
    }

    Timer {
        id: revealTimer
        interval: 0
        onTriggered: root.reveal()
    }

    DFlickable {
        id: view
        anchors.fill: parent
        horizontal: true
        wheelEnabled: false
        showScrollBar: false
        fadeEdges: false
        contentWidth: Math.max(width, row.implicitWidth + root.ringRoom * 2)
        contentHeight: height
        interactive: contentWidth > width
        clip: interactive

        // a mouse wheel turns only one way, so it scrolls this row as well
        WheelHandler {
            enabled: view.interactive
            onWheel: event => {
                view.contentX = Math.max(0, Math.min(view.contentWidth - view.width, view.contentX - WheelInput.anyAxisDelta(event)));
                event.accepted = true;
            }
        }

        Row {
            id: row
            x: (view.contentWidth - implicitWidth) / 2
            height: view.height
            spacing: root.stacked ? 0 : root.spacing
            layoutDirection: I18n.isRtl ? Qt.RightToLeft : Qt.LeftToRight

            Repeater {
                id: entries
                model: root.model

                StyledButton {
                    id: entry
                    required property var modelData
                    required property int index
                    readonly property bool selected: root.currentIndex === index
                    readonly property color contentColor: selected ? Style.onSelectedContainer : root.mutedColor

                    width: root.stacked ? root.stackedWidth : root.labelled ? root.itemWidths[index] ?? 0 : root.iconEntryWidth
                    height: row.height
                    focusPolicy: Qt.NoFocus
                    Accessible.role: modelData.action === true ? Accessible.Button : Accessible.PageTab
                    Accessible.name: modelData.text
                    Accessible.selected: selected
                    onClicked: {
                        root.highlighted = -1;
                        root.activated(index);
                    }

                    Rectangle {
                        id: pill
                        anchors.horizontalCenter: parent.horizontalCenter
                        y: root.form === "stacked" ? (parent.height - root.implicitHeight) / 2 + Style.navigationVerticalPadding : (parent.height - height) / 2
                        width: root.stacked ? Math.min(parent.width, root.indicatorWidth) : parent.width
                        height: root.stacked ? root.indicatorHeight : root.pillHeight
                        radius: Style.fullRadius(width, height)
                        color: entry.selected ? root.pillColor : "transparent"

                        Behavior on color {
                            enabled: !Style.reduceMotion
                            DColorAnim {}
                        }

                        StateLayer {
                            control: entry
                            stateColor: entry.selected ? Style.onSelectedContainer : Style.onSurface
                            tooltipText: root.labelled && !side.truncated && !under.truncated ? null : entry.modelData.text
                            tooltipSide: root.tooltipSide
                        }

                        FocusRing {
                            visible: root.activeFocus && root.keyIndex === entry.index
                        }

                        Row {
                            anchors.centerIn: parent
                            spacing: Style.spacingS

                            DBrandIcon {
                                anchors.verticalCenter: parent.verticalCenter
                                name: entry.modelData.icon
                                brand: entry.modelData.brand ?? ""
                                size: root.iconSize
                                filled: entry.selected
                                color: entry.contentColor
                            }

                            StyledText {
                                id: side
                                anchors.verticalCenter: parent.verticalCenter
                                visible: root.form === "inline"
                                width: root.labelWidths[entry.index] ?? 0
                                text: entry.modelData.text
                                font.pixelSize: Style.fontSizeMedium
                                font.weight: Style.fontWeightMedium
                                color: entry.contentColor
                                wrapMode: Text.NoWrap
                            }
                        }
                    }

                    StyledText {
                        id: under
                        visible: root.form === "stacked"
                        x: Style.spacingXXS
                        y: pill.y + pill.height + Style.spacingXS
                        width: parent.width - Style.spacingXXS * 2
                        text: entry.modelData.text
                        font.pixelSize: Style.fontSizeSmall
                        font.weight: Style.fontWeightMedium
                        horizontalAlignment: Text.AlignHCenter
                        wrapMode: Text.NoWrap
                        color: entry.selected ? root.selectedLabelColor : root.mutedColor
                    }
                }
            }
        }
    }
}
