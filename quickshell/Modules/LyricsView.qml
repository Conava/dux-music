pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Common as DC
import qs.DCommon.Widgets
import qs.Widgets
import "../Common/LyricsModel.js" as LyricsModel

// Synced lyrics with a progressive word fill, modelled on the shell's LyricsOverlay.
FocusScope {
    id: root

    property var artScheme: null
    // a button of the owner's in the top end corner: the width it takes and its middle from the top
    property real cornerWidth: 0
    property real cornerCentre: 0
    // 0: the line size follows the view's size; else this, for a small view
    property real fixedLeadFontSize: 0
    property bool sourceShown: true
    property int leadWeight: Theme.fontWeightBold
    property real restingAlpha: PlayerMetrics.lyricsLineInactiveAlpha
    property real inactiveScale: PlayerMetrics.lyricsLineInactiveScale
    property real unsungAlpha: PlayerMetrics.lyricsRestAlpha
    property real edgeFadeMax: PlayerMetrics.lyricsEdgeFadeMax
    // rows kept built beyond the view, as a share of its height; they are built over several frames
    property real bufferRatio: 0.5
    // above and below the lines
    property real listInset: Theme.spacingL
    property bool following: true
    property real now: 0
    property bool animateFollow: false
    // back from hidden, where the clock ran on: the lines are put in place without motion
    property bool catchingUp: false
    property var heightCache: ({})
    property int centreItem: -1
    property real centreTime: -Infinity
    // the row in the middle while a new width wraps the lines anew, -1 when nothing holds the view there
    property int heldRow: -1
    // the rows lit together, more than one while voices overlap
    property var currentRows: []
    property int currentCentre: -1
    property real litTime: -Infinity
    // LyricsModel.followRows' block of rows the view is on
    property var followed: null
    // false while the row to follow isn't built: in a view that is still loading, the list gets its rows only later
    property bool placed: true
    // false until the first follow has put the view on its line: until then the rows stand at the top
    property bool positioned: false
    // a text measures 0 until its component is complete, so rows created with the view would stay 0 wide
    property bool canMeasure: false

    readonly property var accents: artScheme ? [artScheme.primary, artScheme.tertiary, artScheme.secondary] : [Theme.primary, Theme.tertiary, Theme.secondary]
    readonly property real textScale: UiConfig.lyricsTextSize === "s" ? PlayerMetrics.lyricsScaleS : UiConfig.lyricsTextSize === "l" ? PlayerMetrics.lyricsScaleL : 1
    readonly property LyricsController controller: LyricsController {
        // a minimized window still counts as visible to its items
        enabled: root.visible && root.Window.visibility !== Window.Minimized && root.Window.visibility !== Window.Hidden
        // already set as it goes off, since the clock may reach the lines before this does
        onEnabledChanged: {
            root.catchingUp = true;
            root.requestFollow(false);
        }
    }
    readonly property bool ready: controller.state === "ready"
    readonly property bool unsynced: ready && !controller.synced
    readonly property bool showFollow: ready && controller.synced && !following
    readonly property bool animationsEnabled: Theme.animationsEnabled
    readonly property bool playing: controller.playing
    readonly property real sampleTime: controller.sampleTime
    readonly property string trackKey: controller.trackKey
    readonly property var items: controller.synced ? LyricsModel.buildItems(controller.lines, PlayerMetrics.lyricsBreakGap) : LyricsModel.plainItems(controller.plainLines, controller.plainLatin)
    readonly property int trackedCentre: controller.synced ? LyricsModel.centreItem(items, sampleTime, controller.followIndex) : -1
    // only a word sweep or a break moves between the controller's cue ticks
    readonly property bool needsClock: currentRows.some(index => {
        const item = items[index];
        if (!item || item.kind === "plain")
            return false;
        if (item.kind === "break")
            return true;
        return animationsEnabled && UiConfig.lyricsWordSync && LyricsModel.sweeping(item, sampleTime, PlayerMetrics.lyricsSweepWindow);
    })
    readonly property bool userScrolling: transcript.isUserScrolling || transcript.dragging
    readonly property bool compact: width < PlayerMetrics.lyricsFollowLabelMinWidth
    readonly property real breakSize: Math.round(leadFontSize * PlayerMetrics.lyricsBreakIndicatorScale)
    // the ends leave room for half a single row line, so scrolling stops with the first or last line centred
    readonly property real endPadding: controller.synced ? Math.max(0, transcript.height / 2 - (leadFontMetrics.lineHeight + Theme.spacingS * 2) / 2) : Theme.spacingS
    readonly property real edgeFade: Math.min(transcript.height * PlayerMetrics.lyricsEdgeFadeRatio, edgeFadeMax)
    readonly property real leadFontSize: Math.round(textScale * (fixedLeadFontSize || Math.max(Theme.fontSizeXLarge, Math.min(Theme.fontSizeDisplay, transcript.height / PlayerMetrics.lyricsLeadHeightDivisor, transcript.width / PlayerMetrics.lyricsLeadWidthDivisor))))
    readonly property string message: PlayerService.lyricsMessage

    activeFocusOnTab: true
    Accessible.role: Accessible.Pane
    Accessible.name: I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab")
    // a position correction can set the clock back a moment just after the view moved on, which would scroll
    // back to the previous row and forward again
    onTrackedCentreChanged: {
        if (controller.synced && !controller.seeking && LyricsModel.isBackstep(centreItem, centreTime, trackedCentre, sampleTime, PlayerMetrics.lyricsFollowBackstepSlack))
            return;
        centreTime = sampleTime;
        centreItem = trackedCentre;
    }
    onCentreItemChanged: {
        syncCurrent();
        requestFollow(true);
    }
    Component.onCompleted: {
        canMeasure = true;
        centreItem = trackedCentre;
        syncCurrent();
    }
    onItemsChanged: {
        refetch.restart();
        if (items.length === 0)
            positioned = false;
        centreTime = -Infinity;
        centreItem = trackedCentre;
        currentCentre = -1;
        followed = null;
        syncCurrent();
        requestFollow(false);
    }
    Connections {
        target: root.controller
        function onLatinSwitching() {
            root.holdRow();
        }
    }
    onReadyChanged: requestFollow(false)
    onWidthChanged: {
        holdRow();
        requestFollow(false);
    }
    onLeadFontSizeChanged: requestFollow(false)
    onSampleTimeChanged: {
        if (!clock.running)
            now = sampleTime;
        syncCurrent();
    }
    onTrackKeyChanged: {
        following = true;
        scrollSpring.snapTo(transcript.contentY);
        transcript.stopMomentum();
        transcript.positionViewAtBeginning();
        requestFollow(false);
    }
    onUserScrollingChanged: {
        if (userScrolling)
            browse();
    }

    function syncCurrent() {
        // only a seek, or a clock set back as far as one, takes the view back up
        const back = controller.seeking || catchingUp || litTime - sampleTime >= PlayerMetrics.lyricsFollowBackstepSlack;
        const rows = controller.synced ? LyricsModel.sungRows(items, centreItem, sampleTime, PlayerMetrics.lyricsOverlapMin) : [];
        if (currentCentre === centreItem && rows.join() === currentRows.join())
            return;
        // a clock set back a moment would light a line again that just ended
        const relit = currentCentre === centreItem && rows.some(index => !currentRows.includes(index));
        if (relit && !back && sampleTime < litTime)
            return;
        litTime = sampleTime;
        currentCentre = centreItem;
        currentRows = rows;
        followed = LyricsModel.followRows(rows, back ? null : followed);
        requestFollow(true);
    }

    function browse() {
        following = false;
        scrollSpring.snapTo(transcript.contentY);
    }

    // for lyrics that follow no line: the rows still stand where the old width put them
    function holdRow() {
        if (heldRow >= 0 || !ready || controller.synced && following || transcript.atYBeginning)
            return;
        const middle = transcript.contentY + transcript.height / 2;
        for (let i = 0; i < transcript.count; i++) {
            if (transcript.itemAtIndex(i)?.y <= middle)
                heldRow = i;
        }
    }

    function resume() {
        following = true;
        forceActiveFocus(Qt.OtherFocusReason);
        requestFollow(true);
    }

    function requestFollow(animate) {
        animateFollow = animate && (followTimer.running ? animateFollow : true);
        followTimer.restart();
    }

    function followCurrent() {
        const animate = animateFollow && animationsEnabled && positioned;
        animateFollow = false;
        const held = heldRow;
        heldRow = -1;
        if (held >= 0 && held < transcript.count && !(controller.synced && following)) {
            transcript.stopMomentum();
            transcript.forceLayout();
            transcript.positionViewAtIndex(held, ListView.Center);
            return;
        }
        if (!ready || !controller.synced || !following || transcript.count === 0)
            return;
        transcript.stopMomentum();
        transcript.forceLayout();
        heightCache = {};
        let target = currentOffset();
        if (animate && !isNaN(target)) {
            if (!scrollSpring.running)
                scrollSpring.snapTo(transcript.contentY);
            scrollSpring.retarget(target);
            // a disabled spring takes the target at once and leaves the view where it is
            if (scrollSpring.running)
                return;
        }
        scrollSpring.snapTo(transcript.contentY);
        // rows far off are only laid out by moving there, so a jump lets the view place them
        if (isNaN(target) || Math.abs(target - transcript.contentY) > transcript.height) {
            transcript.positionViewAtIndex(newestRow(), ListView.Center);
            transcript.forceLayout();
            target = currentOffset();
        }
        placed = !isNaN(target) && transcript.itemAtIndex(newestRow()) !== null;
        if (placed) {
            transcript.contentY = target;
            positioned = true;
        }
    }

    // the same sum a row makes of its height, so a line without a row is placed exactly
    function itemHeight(index) {
        const item = items[index];
        if (!item)
            return 0;
        const layouts = item.kind === "line" ? LyricsModel.partLayouts(item.parts, transcript.width, leadFontMetrics, backgroundFontMetrics, Theme.spacingXS) : [];
        return LyricsModel.rowHeight(item, layouts, breakSize, Theme.spacingS, Theme.spacingXS);
    }

    function newestRow() {
        return followed?.last ?? Math.max(0, centreItem);
    }

    // NaN while no row is built
    function currentOffset() {
        const last = newestRow();
        const lastTop = rowTop(last);
        const firstTop = rowTop(followed?.first ?? last);
        return Math.round(LyricsModel.followOffset(firstTop, lastTop, lastTop + cachedHeight(last), transcript.height, edgeFade));
    }

    // counted from the row in the middle of the view, which is always laid out for real: the view keeps far off rows
    // such as the first one at a guessed y, and lines without a row have none
    function rowTop(index) {
        let anchorIndex = transcript.indexAt(transcript.width / 2, transcript.contentY + transcript.height / 2);
        let anchor = transcript.itemAtIndex(anchorIndex);
        if (!anchor) {
            anchorIndex = Math.max(0, centreItem);
            anchor = transcript.itemAtIndex(anchorIndex);
        }
        if (!anchor)
            return NaN;
        let y = anchor.y;
        if (index > anchorIndex) {
            for (let i = anchorIndex; i < index; i++)
                y += cachedHeight(i);
        } else {
            for (let i = index; i < anchorIndex; i++)
                y -= cachedHeight(i);
        }
        return y;
    }

    function cachedHeight(index) {
        if (!(index in heightCache))
            heightCache[index] = itemHeight(index);
        return heightCache[index];
    }

    function scrollBy(amount) {
        browse();
        transcript.stopMomentum();
        transcript.contentY = Math.max(transcript.originY, Math.min(transcript.maximumContentY, transcript.contentY + amount));
    }

    Keys.onPressed: event => {
        switch (event.key) {
        case Qt.Key_Up:
            scrollBy(-Theme.listItemHeight);
            break;
        case Qt.Key_Down:
            scrollBy(Theme.listItemHeight);
            break;
        case Qt.Key_PageUp:
            scrollBy(-transcript.height);
            break;
        case Qt.Key_PageDown:
            scrollBy(transcript.height);
            break;
        default:
            return;
        }
        event.accepted = true;
    }

    // a spring keeps its speed when the active line changes on the way, so the scroll bends towards the new line
    DC.SpringMotion {
        id: scrollSpring
        enabled: root.animationsEnabled
        stiffness: PlayerMetrics.lyricsScrollStiffness
        damping: PlayerMetrics.lyricsScrollDamping
        positionEpsilon: PlayerMetrics.lyricsScrollSettleDistance
        velocityEpsilon: PlayerMetrics.lyricsScrollSettleSpeed
        onValueChanged: {
            if (!running)
                return;
            transcript.contentY = value;
            const target = root.currentOffset();
            if (!isNaN(target))
                retarget(target);
        }
    }

    Timer {
        id: followTimer
        interval: 0
        onTriggered: {
            root.followCurrent();
            // coming back can look the lyrics up again; their rows are placed the same way
            if (!root.catchingUp || !root.controller.enabled || root.controller.pending)
                return;
            // the rows the view reuses at its new place take their state while nothing animates
            transcript.forceLayout();
            root.catchingUp = false;
        }
    }

    FrameAnimation {
        id: clock
        running: root.controller.enabled && root.ready && root.controller.synced && root.playing && root.needsClock
        // every frame, so a line lights on its cue
        onTriggered: root.controller.arrive()
        onRunningChanged: root.now = root.controller.currentTime()
    }

    // the fill has a soft edge, which hides its steps
    PacedMotion {
        running: clock.running
        onTriggered: root.now = root.controller.currentTime()
    }

    LyricsMeasure {
        id: leadFontMetrics
        font.pixelSize: root.leadFontSize
        font.weight: root.leadWeight
    }

    LyricsMeasure {
        id: backgroundFontMetrics
        font.pixelSize: Math.round(root.leadFontSize * Theme.fontSizeLarge / Theme.fontSizeXLarge)
        font.weight: Theme.fontWeightMedium
    }

    StyledText {
        id: heading
        anchors.top: parent.top
        anchors.topMargin: root.cornerWidth > 0 ? root.cornerCentre - height / 2 : Theme.spacingM
        anchors.horizontalCenter: parent.horizontalCenter
        width: parent.width - (root.cornerWidth > 0 ? (root.cornerWidth + sourceButton.width) * 2 : Theme.spacingM * 2)
        text: I18n.tr("Unsynced", "lyrics have no timestamps")
        color: Theme.onSurfaceVariant
        font.pixelSize: Theme.fontSizeSmall
        horizontalAlignment: Text.AlignHCenter
        visible: root.unsynced
    }

    DListView {
        id: transcript
        // a fade painted over the rows lets them show through a translucent window, cut off at the list's edge
        fadeEdges: false
        showScrollBar: false
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: heading.visible ? heading.bottom : parent.top
        anchors.bottom: parent.bottom
        anchors.margins: Theme.spacingL
        // rows don't scroll under the corner's buttons
        anchors.topMargin: root.cornerWidth > 0 && !heading.visible ? root.cornerCentre + sourceButton.height / 2 : root.listInset
        anchors.bottomMargin: root.listInset
        clip: true
        visible: root.ready
        opacity: root.positioned || !(root.controller.synced && root.following) ? 1 : 0
        reuseItems: true
        cacheBuffer: Math.max(0, Math.round(height * root.bufferRatio))
        model: root.canMeasure ? root.items : []
        add: null
        remove: null
        displaced: null
        move: null
        header: Item {
            width: transcript.width
            height: root.endPadding
        }
        footer: Item {
            width: transcript.width
            height: root.endPadding
        }
        onCountChanged: root.requestFollow(false)
        onHeightChanged: root.requestFollow(false)

        delegate: LyricsLine {
            id: line

            required property var modelData
            readonly property bool current: root.currentRows.indexOf(index) >= 0
            // a line still sung further back keeps its real fill
            readonly property bool live: current || Math.abs(index - root.centreItem) <= 1 || (index < root.centreItem && LyricsModel.heldEnd(modelData) > root.sampleTime)
            // from the row's outer edge, so it is gone before the list's clip can cut it
            readonly property real edgeDistance: Math.min(y - transcript.contentY, transcript.contentY + transcript.height - y - height)

            Component.onCompleted: {
                if (!root.placed)
                    root.requestFollow(false);
            }
            width: transcript.width
            opacity: root.edgeFade > 0 ? Math.max(0, Math.min(1, edgeDistance / root.edgeFade)) : 1
            item: modelData
            controller: root.controller
            accents: root.accents
            clock: {
                if (!root.controller.synced)
                    return -1;
                if (line.live)
                    return root.now;
                return line.index < root.centreItem ? Infinity : -1;
            }
            promoted: current
            synced: root.controller.synced
            following: root.following
            playing: root.playing
            animationsEnabled: root.animationsEnabled
            placing: root.catchingUp
            leadFontSize: root.leadFontSize
            restingAlpha: root.restingAlpha
            inactiveScale: root.inactiveScale
            unsungAlpha: root.unsungAlpha
            leadMetrics: leadFontMetrics
            backgroundMetrics: backgroundFontMetrics
            breakSize: root.breakSize
            // muted text thins out too far on a light surface
            dimColor: ArtColors.lightSurfaces ? root.artScheme?.surfaceText ?? Theme.surfaceText : root.artScheme?.surfaceVariantText ?? Theme.onSurfaceVariant
            onActivated: {
                root.following = true;
                root.forceActiveFocus(Qt.MouseFocusReason);
                // the centre line may be the one clicked, so nothing else would scroll back
                root.requestFollow(true);
                if (line.item.kind === "break")
                    root.controller.seekToTime(line.item.t);
                else
                    root.controller.seekToLine(line.item.line);
            }
        }
    }

    DIconButton {
        id: sourceButton
        objectName: "lyricsSource"
        anchors.top: parent.top
        anchors.right: parent.right
        anchors.margins: Theme.spacingS
        anchors.topMargin: root.cornerWidth > 0 ? root.cornerCentre - height / 2 : Theme.spacingS
        // centred where a smaller button would sit beside the corner's, as the queue's does
        anchors.rightMargin: root.cornerWidth > 0 ? root.cornerWidth + Theme.spacingXS - (width - Theme.buttonHeightXS) / 2 : Theme.spacingS
        visible: root.ready && root.sourceShown
        iconName: "more_vert"
        Accessible.name: I18n.tr("Lyrics provider", "button choosing which provider's lyrics a track uses")
        // opens with its list so it never grows: at once when it is fetched, else after the reply; a failed reply still opens it for the slider
        onClicked: {
            if (sourceMenu.choicesFor === sourceMenu.track) {
                sourceMenu.open(sourceButton);
                return;
            }
            // ids throw once this is destroyed; a captured object reads undefined, so the checks below drop the reply
            const menu = sourceMenu;
            const anchor = sourceButton;
            const track = menu.track;
            const show = reply => {
                if (menu.track !== track)
                    return;
                menu.take(reply);
                menu.open(anchor);
            };
            PlayerService.lyricsChoices(show, () => show(null));
        }
    }

    DMenu {
        id: sourceMenu

        // wide enough to hit each step of the slider
        minimumWidth: PlayerMetrics.lyricsMenuWidth
        readonly property string track: PlayerService.current ? PlayerService.current.library + ":" + PlayerService.current.id : ""
        property var choices: []
        // what the automatic pick uses and did, null when no source has lyrics
        property var picked: null
        // the track `choices` belong to
        property string choicesFor: ""
        // changes when the track or its lyrics do; fetched while the view shows, so the button opens at once
        readonly property string fetchKey: root.visible && root.ready && track !== "" ? track + "|" + shown + "|" + PlayerService.lyricsChosen + "|" + revision : ""
        // counts the lyrics that arrived, since a match to the audio can finish without another source
        property int revision: 0
        onFetchKeyChanged: {
            if (fetchKey === "")
                return;
            const key = fetchKey;
            const menu = sourceMenu;
            PlayerService.lyricsChoices(reply => {
                // an open menu keeps its entries; a reply then only changes their checks and info
                if (key !== menu.fetchKey || (menu.opened && reply.choices.map(c => c.source).join() !== menu.choices.map(c => c.source).join()))
                    return;
                menu.take(reply);
            }, null, true);
        }

        function take(reply) {
            choices = reply?.choices ?? [];
            picked = reply?.auto ?? null;
            choicesFor = track;
        }

        readonly property bool auto: !PlayerService.lyricsChosen
        readonly property string shown: PlayerService.lyrics?.source ?? ""
        readonly property var sources: [
            {
                "id": "",
                "text": I18n.tr("Automatic", "Automatic"),
                "info": pickedText(picked),
                "checked": auto
            }
        ].concat(choices.map(c => ({
                    "id": c.source,
                    "text": nameOf(c.source),
                    "info": timingText(c.timing),
                    "checked": !auto && c.source === shown
                })))
        function nameOf(source) {
            if (source === "sidecar")
                return I18n.tr("Lyrics file", "lyrics source: a file next to the track");
            if (source === "embedded")
                return I18n.tr("Embedded lyrics", "lyrics source: stored inside the music file itself");
            return choices.find(c => c.source === source)?.name ?? source;
        }

        function signed(seconds) {
            const rounded = Math.round(seconds * 10) / 10;
            return (rounded < 0 ? "\u2212" : "+") + Math.abs(rounded).toFixed(1);
        }

        function timingText(timing) {
            switch (timing) {
            case "syllable":
                return I18n.tr("Syllable-synced", "lyrics timing of a source");
            case "word":
                return I18n.tr("Word-synced", "lyrics timing of a source");
            case "line":
                return I18n.tr("Line-synced", "lyrics timing of a source");
            case "plain":
                return I18n.tr("Unsynced", "lyrics timing of a source");
            }
            return "";
        }

        // the automatic pick's source, its timing and what was done with it, as far as the daemon says
        function pickedText(pick) {
            const source = pick?.source ? pick.source === "sidecar" ? nameOf(pick.source) : pick.name || nameOf(pick.source) : "";
            const others = Array.isArray(pick?.with) ? pick.with.filter(name => typeof name === "string" && name !== "") : [];
            const sources = source !== "" && others.length > 0 ? I18n.tr("%1 with %2", "lyrics source and the others its lyrics were combined with, %2 can be a list of names").arg(source).arg(others.join(", ")) : source;
            return [sources, timingText(pick?.timing), matchText(pick)].filter(fact => fact !== "").join("\n");
        }

        function matchText(pick) {
            const moved = Math.abs(pick?.seconds ?? 0) >= 0.05;
            switch (pick?.match) {
            case "matched":
                if (pick.stretched === true)
                    return moved ? I18n.tr("Moved %1 s and stretched to match the audio", "automatic lyrics: what was done to their timing, %1 is signed seconds").arg(signed(pick.seconds)) : I18n.tr("Stretched to match the audio", "automatic lyrics: what was done to their timing");
                return moved ? I18n.tr("Moved %1 s to match the audio", "automatic lyrics: what was done to their timing, %1 is signed seconds").arg(signed(pick.seconds)) : I18n.tr("Matches the audio, not changed", "automatic lyrics: their timing was right");
            case "unsure":
                return I18n.tr("Not changed, no sure match", "automatic lyrics: the audio match was too weak to judge their timing");
            case "other-version":
                return I18n.tr("Lyrics of another version", "automatic lyrics: they belong to another recording of the song, so they show without timing");
            case "not-measured":
                return I18n.tr("Not changed, not measured", "automatic lyrics: their timing wasn't compared with the audio");
            case "file":
                return I18n.tr("Not changed", "automatic lyrics: the user's lyrics file shows as it is");
            }
            return "";
        }

        // what the user set until the daemon answers it, so an older answer doesn't move the slider back
        property real requested: NaN

        function send() {
            if (isNaN(requested))
                return;
            const menu = sourceMenu;
            const track = menu.track;
            const sent = requested;
            // a newer value is still on its way; it clears itself when answered
            PlayerService.setLyricsOffset(sent, () => {
                if (menu.track === track && menu.requested === sent)
                    menu.requested = NaN;
            });
        }

        // offered only for lyrics that have a reading
        readonly property var latinEntries: (PlayerService.lyrics?.latin?.length ?? 0) > 0 ? [
            {
                "divider": true
            },
            {
                "id": "latin",
                "text": I18n.tr("Latin letters", "switch showing a reading in Latin letters below lyrics in other scripts"),
                "checked": UiConfig.lyricsLatin
            }
        ] : []

        model: [
            {
                "id": "timing",
                "slider": true,
                "text": I18n.tr("Manual adjustment", "lyrics menu slider moving a track's lyrics earlier or later by hand"),
                "value": isNaN(requested) ? PlayerService.lyricsOffset : requested,
                "from": -PlayerMetrics.lyricsNudgeMax,
                "to": PlayerMetrics.lyricsNudgeMax,
                "stepSize": PlayerMetrics.lyricsNudgeStep,
                "unit": " " + I18n.tr("s", "unit suffix for seconds"),
                "resetValue": 0
            },
            {
                "divider": true
            }
        ].concat(sources, latinEntries)
        onOpenedChanged: {
            nudgeThrottle.stop();
            requested = NaN;
        }
        onTrackChanged: {
            nudgeThrottle.stop();
            requested = NaN;
        }
        // a drag sends at most every lyricsNudgeInterval, so the lyrics move along without flooding the daemon
        onValueMoved: (id, value) => {
            requested = value;
            if (!nudgeThrottle.running)
                nudgeThrottle.start();
        }
        onValueSet: (id, value) => {
            requested = value;
            nudgeThrottle.stop();
            send();
        }
        onTriggered: id => {
            if (id === "latin")
                UiConfig.setLyricsDisplay({
                    "latin": !UiConfig.lyricsLatin
                });
            else
                PlayerService.chooseLyrics(id);
        }

        // the slider's own changes arrive as new lyrics too, several a second
        Timer {
            id: refetch
            interval: PlayerMetrics.lyricsRefetchDelay
            onTriggered: sourceMenu.revision++
        }

        Timer {
            id: nudgeThrottle
            interval: PlayerMetrics.lyricsNudgeInterval
            onTriggered: sourceMenu.send()
        }
    }

    DButton {
        id: followButton
        readonly property string label: I18n.tr("Follow playback", "resume automatic scrolling of lyrics")

        anchors.horizontalCenter: parent.horizontalCenter
        anchors.bottom: parent.bottom
        anchors.bottomMargin: Theme.spacingL
        buttonHeight: Theme.buttonHeightXS
        visible: root.showFollow
        text: root.compact ? "" : label
        tooltipText: root.compact ? label : ""
        Accessible.name: label
        iconName: "my_location"
        backgroundColor: ArtColors.accentContainer
        textColor: ArtColors.onAccentContainer
        onClicked: root.resume()
    }

    LoadingIndicator {
        anchors.centerIn: parent
        visible: root.controller.pending
        contained: true
        Accessible.role: Accessible.ProgressBar
        Accessible.name: I18n.tr("Loading lyrics", "lyrics loading indicator")
    }

    StyledText {
        anchors.centerIn: parent
        width: parent.width - Theme.spacingL * 2
        visible: !root.ready && root.message !== ""
        text: root.message
        color: Theme.onSurfaceVariant
        font.pixelSize: Theme.fontSizeLarge
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.WordWrap
    }
}
