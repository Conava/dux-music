import QtQuick
import qs.Common
import qs.DCommon.Widgets

// One line of feedback at the bottom of the window: a failed command, what a mixed selection skipped, a
// removal with its Undo button, or news with a button of its own.
Rectangle {
    id: root
    objectName: "snackbar"

    // room for what sits at the window's bottom edge
    property real bottomInset: 0
    // the Settings window's snackbar; it shows notices only while that window has the focus
    property bool inSettings: false
    readonly property string notice: Router.notice
    readonly property bool showing: notice !== "" && inSettings === Router.settingsFocused
    // offset below its resting place while hidden; separate from bottomInset, which follows the bar's own motion
    property real rise: showing ? 0 : PlayerMetrics.listRise
    readonly property bool undoable: Router.noticeUndo !== null
    // room for an open bottom sheet in this window; follows the sheet's own slide and drag
    readonly property real sheetInset: {
        let inset = 0;
        for (const sheet of Router.sheets) {
            if (!parent || sheet.hostWindow !== Window.window)
                continue;
            inset = Math.max(inset, parent.height - sheet.mapToItem(parent, 0, sheet.surfaceTop).y);
        }
        return inset;
    }
    // room for the page's button at the bottom
    readonly property real fabInset: {
        let inset = 0;
        for (const fab of Router.fabs) {
            if (!parent || fab.hostWindow !== Window.window)
                continue;
            inset = Math.max(inset, parent.height - fab.parent.mapToItem(parent, 0, fab.y).y);
        }
        return inset;
    }

    // keeps the text while it fades out
    onNoticeChanged: {
        if (notice !== "")
            label.text = notice;
    }
    onShowingChanged: {
        if (showing)
            label.text = notice;
    }

    // a hidden window can keep Window.active, so Settings would hold the notices after it closes
    Binding {
        target: Router
        property: "settingsFocused"
        value: root.Window.active && root.Window.visibility !== Window.Hidden && root.Window.visibility !== Window.Minimized
        when: root.inSettings
    }

    anchors.horizontalCenter: parent.horizontalCenter
    anchors.bottom: parent.bottom
    anchors.bottomMargin: Math.min(Math.max(bottomInset, sheetInset, fabInset) + Theme.spacingL + rise, parent.height - height - Theme.spacingL)
    width: Math.min(parent.width - Theme.spacingL * 2, label.implicitWidth + Theme.spacingL * 2 + (undoButton.visible ? undoButton.width + Theme.spacingS : 0))
    height: Theme.fieldHeightLarge
    radius: Theme.cornerRadiusXS
    color: Theme.inverseSurface
    opacity: showing ? 1 : 0
    visible: opacity > 0
    Accessible.role: Accessible.AlertMessage
    Accessible.name: label.text

    Behavior on opacity {
        enabled: Theme.animationsEnabled
        NumberAnimation {
            duration: root.showing ? Theme.expressiveDurations.normal : Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: root.showing ? Theme.expressiveCurves.emphasizedDecel : Theme.expressiveCurves.emphasizedAccel
        }
    }

    Behavior on rise {
        enabled: Theme.animationsEnabled
        NumberAnimation {
            duration: root.showing ? Theme.expressiveDurations.normal : Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: root.showing ? Theme.expressiveCurves.emphasizedDecel : Theme.expressiveCurves.emphasizedAccel
        }
    }

    StyledText {
        id: label
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingL
        anchors.verticalCenter: parent.verticalCenter
        width: Math.min(implicitWidth, root.width - Theme.spacingL * 2 - (undoButton.visible ? undoButton.width + Theme.spacingS : 0))
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.inverseOnSurface
        wrapMode: Text.NoWrap
        elide: Text.ElideRight
    }

    DButton {
        id: undoButton
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingXS
        anchors.verticalCenter: parent.verticalCenter
        visible: root.undoable
        text: Router.noticeActionLabel !== "" ? Router.noticeActionLabel : I18n.tr("Undo", "snackbar button that reverts a removal")
        buttonHeight: Theme.buttonHeightXS
        backgroundColor: "transparent"
        textColor: Theme.inversePrimary
        onClicked: Router.undo()
    }
}
