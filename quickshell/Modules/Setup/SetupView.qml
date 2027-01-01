pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.Modules
import qs.DCommon.Widgets
import qs.Widgets
import "../../Common/Layouts.js" as Layouts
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
    readonly property var labels: [I18n.tr("Sources", "the music sources: page, settings tab, section, Library tab, folder path"), I18n.tr("Privacy", "setup step: online services and the listening history"), I18n.tr("Interface", "setup step: which pages and Home shelves show"), I18n.tr("Appearance", "settings sidebar tab label"), I18n.tr("Dependencies", "setup step: the programs the player can use"), I18n.tr("Playback", "settings sidebar tab label")]
    // the friendlier title each step shows over its body; the stepper keeps the plain names
    readonly property var titles: [I18n.tr("Add your music", "setup step title: the libraries"), I18n.tr("Online Services & Data Collection", "setup step title: online services and the listening history"), I18n.tr("Make it yours", "setup step title: which pages and Home shelves show and the player look"), I18n.tr("Choose your style", "setup step title: colors and window style"), I18n.tr("Dependencies", "setup step: the programs the player can use"), I18n.tr("Play it your way", "setup step title: playback settings")]
    readonly property var parts: [librariesPart, onlinePart, pagesPart, appearancePart, dependenciesPart, playbackPart]

    function goTo(index: int): void {
        if (index === step || !Setup.reachable(step, index, libraryCount))
            return;
        // left forward, the question is answered as it stands
        if (index > step && step === Setup.steps.indexOf("online"))
            SettingsService.confirmServices();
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

    // a long step follows the keyboard down
    readonly property Item focusedItem: Window.activeFocusItem
    // a window that regains the focus hands it back to the same item, which must not scroll again
    property Item revealedItem: null
    onFocusedItemChanged: {
        if (!focusedItem || focusedItem === revealedItem)
            return;
        revealedItem = focusedItem;
        for (let p = focusedItem; p; p = p.parent) {
            if (p !== stage)
                continue;
            const at = focusedItem.mapToItem(body.contentItem, 0, 0);
            const ring = Theme.focusRingOffset + Theme.focusRingWidth;
            body.revealRange(at.y - ring, at.y + focusedItem.height + ring);
            return;
        }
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

    // the Interface step starts from the default pages and shelves, once; the user's changes after that stay
    property bool interfaceStarted: false
    // what that step keeps between visits about what it preselected of the online source: whether the user changed any
    // of it since, the ids of the shelves it added, and the source's page as the user set it, null untouched
    readonly property var serviceStart: ({
            "touched": false,
            "added": [],
            "page": null
        })

    function startInterface(): void {
        if (interfaceStarted)
            return;
        interfaceStarted = true;
        UiConfig.setNavigation(Setup.startNavigation(UiConfig.navigation));
        UiConfig.setHomeShelves(Layouts.setupHomeShelves(UiConfig.homeShelves()));
    }

    onShownChanged: if (shown >= Setup.steps.indexOf("pages"))
        startInterface()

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
        id: onlinePart
        OnlineStep {}
    }

    Component {
        id: pagesPart
        PagesStep {
            start: root.serviceStart
        }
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
            anchors.topMargin: Theme.spacingXL
            anchors.horizontalCenter: parent.horizontalCenter
            width: root.stageWidth
            text: root.titles[root.shown]
            horizontalAlignment: Text.AlignLeft
            font.pixelSize: PlayerMetrics.setupHeadingSize
            font.weight: Font.Medium
            color: Theme.surfaceText
            wrapMode: Text.WordWrap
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

            StyledText {
                objectName: "setupReason"
                anchors.left: parent.left
                anchors.right: buttons.left
                anchors.rightMargin: Theme.spacingM
                anchors.verticalCenter: parent.verticalCenter
                visible: root.blocked
                horizontalAlignment: Text.AlignLeft
                text: I18n.tr("Add a source to continue.", "setup footer reason while no library is added")
                color: Theme.hostTextVariant
                elide: Text.ElideRight
            }

            Row {
                id: buttons
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                spacing: Theme.spacingS

                DIconButton {
                    id: backButton
                    objectName: "setupBack"
                    anchors.verticalCenter: parent.verticalCenter
                    size: "m"
                    width: buttonSize
                    variant: "tonal"
                    iconName: I18n.isRtl ? "arrow_forward" : "arrow_back"
                    tooltipText: I18n.tr("Back", "dialog button that returns to the previous step")
                    Accessible.name: tooltipText
                    // the place stays, so the other button doesn't move on the first step
                    opacity: root.step > 0 ? 1 : 0
                    enabled: root.step > 0
                    onClicked: root.goTo(root.step - 1)
                }

                DIconButton {
                    id: nextButton
                    objectName: "setupNext"
                    anchors.verticalCenter: parent.verticalCenter
                    size: "m"
                    width: buttonSize
                    variant: "filled"
                    iconName: root.last ? "check" : I18n.isRtl ? "arrow_back" : "arrow_forward"
                    tooltipText: root.last ? I18n.tr("Finish", "setup button on the last step") : I18n.tr("Next", "setup button that opens the next step")
                    Accessible.name: tooltipText
                    enabled: root.canNext
                    onClicked: root.advance()
                }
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

    // from the first step on, so the covers are chosen and decoded long before the welcome page opens
    WelcomeArt {
        id: welcomeArt
    }

    Loader {
        anchors.fill: parent
        active: root.finished
        sourceComponent: WelcomePage {
            arts: welcomeArt.arts
        }
    }
}
