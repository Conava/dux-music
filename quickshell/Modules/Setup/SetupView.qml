pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Setup.js" as Setup

// The first-run setup that stands in for the app while no library exists: a stepper, one step at a time and a
// footer, then the welcome page. Every step writes its settings as it goes.
FocusScope {
    id: root
    objectName: "setupView"

    // the step the stepper and footer show; `shown` follows it once the old step has faded out
    property int step: 0
    property int shown: 0
    property bool finished: false
    // +1 going forward, -1 back
    property int direction: 1

    readonly property int libraryCount: PlayerService.libraries.length
    readonly property bool compact: width < PlayerMetrics.compactBreakpoint
    readonly property bool last: step === Setup.steps.length - 1
    readonly property real columnWidth: Math.min(PlayerMetrics.setupWidth, width - 2 * PlayerMetrics.pagePadding)
    // the shown step's title and body take the width the step asks for; the stepper and footer keep the column
    readonly property real stageWidth: Math.min((stepLoader.item as SetupStep)?.wantedWidth || PlayerMetrics.setupWidth, width - 2 * PlayerMetrics.pagePadding)
    readonly property bool canNext: Setup.reachable(step, step + 1, libraryCount) || last
    readonly property bool blocked: step === 0 && libraryCount === 0
    readonly property var labels: [I18n.tr("Libraries", "the music libraries: page, settings tab, section"), I18n.tr("Interface", "setup step: which pages and Home shelves show"), I18n.tr("Appearance", "settings sidebar tab label"), I18n.tr("Dependencies", "setup step: the programs the player can use"), I18n.tr("Playback", "settings sidebar tab label")]
    readonly property var parts: [librariesPart, pagesPart, appearancePart, dependenciesPart, playbackPart]

    function goTo(index: int): void {
        if (index === step || !Setup.reachable(step, index, libraryCount))
            return;
        direction = index > step ? 1 : -1;
        step = index;
        if (Theme.animationsEnabled)
            swap.restart();
        else
            land();
    }

    // the new step takes the stage, from the top of the page
    function land(): void {
        shown = step;
        body.contentY = body.originY;
        stage.shift = swap.running ? root.direction * (I18n.isRtl ? -1 : 1) * PlayerMetrics.setupStepShift : 0;
        stage.opacity = swap.running ? 0 : 1;
        Qt.callLater(root.focusStep);
    }

    function focusStep(): void {
        (stepLoader.item as SetupStep)?.focusFirst();
    }

    // the footer's Next; the last step's Finish shows the welcome page
    function advance(): void {
        if (last) {
            finished = true;
            return;
        }
        goTo(step + 1);
    }

    onLastChanged: if (last)
        Router.prepareHome()

    Component.onCompleted: {
        Qt.callLater(root.focusStep);
        if (last)
            Router.prepareHome();
    }

    Component {
        id: librariesPart
        LibrariesStep {}
    }

    Component {
        id: pagesPart
        PagesStep {}
    }

    Component {
        id: appearancePart
        AppearanceStep {}
    }

    Component {
        id: dependenciesPart
        DependenciesStep {}
    }

    Component {
        id: playbackPart
        PlaybackStep {}
    }

    Item {
        id: frame
        anchors.fill: parent
        visible: !root.finished
        LayoutMirroring.enabled: I18n.isRtl
        LayoutMirroring.childrenInherit: true

        DStepper {
            id: stepper
            objectName: "setupStepper"
            anchors.top: parent.top
            anchors.topMargin: Theme.spacingL
            anchors.horizontalCenter: parent.horizontalCenter
            width: root.columnWidth
            model: root.labels
            currentIndex: root.step
            labelsShown: !root.compact
            reachable: index => Setup.reachable(root.step, index, root.libraryCount)
            onActivated: index => root.goTo(index)
        }

        // fixed above the scrolling body, so a long step scrolls under its own title
        StyledText {
            id: heading
            objectName: "setupHeading"
            anchors.top: stepper.bottom
            anchors.topMargin: Theme.spacingL
            anchors.horizontalCenter: parent.horizontalCenter
            width: root.stageWidth
            text: root.labels[root.shown]
            horizontalAlignment: Text.AlignLeft
            font.pixelSize: Theme.fontSizeXXLarge
            font.weight: Font.Medium
            color: Theme.surfaceText
            elide: Text.ElideRight
            opacity: stage.opacity
            transform: Translate {
                x: stage.shift
            }
            Accessible.role: Accessible.Heading
        }

        DFlickable {
            id: body
            objectName: "setupBody"
            anchors.top: heading.bottom
            anchors.topMargin: Theme.spacingM
            anchors.bottom: footer.top
            anchors.bottomMargin: Theme.spacingM
            anchors.left: parent.left
            anchors.right: parent.right
            clip: true
            contentWidth: width
            contentHeight: stage.height + Theme.spacingM

            Item {
                id: stage
                // how far the entering step still is from its place
                property real shift: 0
                x: (body.width - width) / 2
                width: root.stageWidth
                height: stepLoader.height
                transform: Translate {
                    x: stage.shift
                }

                Loader {
                    id: stepLoader
                    width: parent.width
                    sourceComponent: root.parts[root.shown]
                }

                Binding {
                    target: stepLoader.item
                    property: "viewportHeight"
                    value: body.height - Theme.spacingM
                    when: stepLoader.item !== null
                    restoreMode: Binding.RestoreNone
                }
            }
        }

        Item {
            id: footer
            anchors.bottom: parent.bottom
            anchors.bottomMargin: Theme.spacingL
            anchors.horizontalCenter: parent.horizontalCenter
            width: root.columnWidth
            height: Math.max(backButton.height, nextButton.height)

            DButton {
                id: backButton
                objectName: "setupBack"
                anchors.left: parent.left
                anchors.verticalCenter: parent.verticalCenter
                text: I18n.tr("Back", "dialog button that returns to the previous step")
                iconName: I18n.isRtl ? "arrow_forward" : "arrow_back"
                backgroundColor: "transparent"
                textColor: Theme.primary
                // the place stays, so the other buttons don't move on the first step
                opacity: root.step > 0 ? 1 : 0
                enabled: root.step > 0
                onClicked: root.goTo(root.step - 1)
            }

            StyledText {
                objectName: "setupReason"
                anchors.left: backButton.right
                anchors.right: nextButton.left
                anchors.margins: Theme.spacingM
                anchors.verticalCenter: parent.verticalCenter
                visible: root.blocked
                horizontalAlignment: Text.AlignHCenter
                text: I18n.tr("Add a library to continue.", "setup footer reason while no library is added")
                color: Theme.surfaceVariantText
                elide: Text.ElideRight
            }

            DButton {
                id: nextButton
                objectName: "setupNext"
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                readonly property string next: I18n.tr("Next", "setup button that opens the next step")
                readonly property string finish: I18n.tr("Finish", "setup button on the last step")
                text: root.last ? finish : next
                reserveText: root.last ? next : finish
                enabled: root.canNext
                onClicked: root.advance()
            }
        }

        // a step is replaced while it can't be seen: out on effects, in from the direction of travel
        SequentialAnimation {
            id: swap

            NumberAnimation {
                target: stage
                property: "opacity"
                to: 0
                duration: Theme.expressiveDurations.expressiveEffects
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Theme.expressiveCurves.emphasizedAccel
            }

            ScriptAction {
                script: root.land()
            }

            ParallelAnimation {
                NumberAnimation {
                    target: stage
                    property: "opacity"
                    from: 0
                    to: 1
                    duration: Theme.expressiveDurations.normal
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
                }

                NumberAnimation {
                    target: stage
                    property: "shift"
                    to: 0
                    duration: Theme.expressiveDurations.normal
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
                }
            }
        }
    }

    Loader {
        anchors.fill: parent
        active: root.finished
        sourceComponent: WelcomePage {}
    }
}
