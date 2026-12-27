import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import "../Common/Format.js" as Format

// The last queue, as it was left: where it came from, the current track, progress, resume. With nothing to resume
// it is the same card offering Shuffle for every track, so Home never gains a card when the first track plays.
Rectangle {
    id: root
    objectName: "continueCard"

    // the shelf's title, which also names the card: before anything was played it is not "Continue listening"
    readonly property string title: PlayerService.neverPlayed ? I18n.tr("Start playing", "setup welcome page button") : I18n.tr("Continue listening", "home shelf with the last queue")
    // a library page's card shuffles that library
    property string library: ""
    readonly property var track: PlayerService.current
    // what the card shows; it follows `track` once the pointer lets go
    property bool resuming: track !== null
    readonly property bool held: gate.pressed
    readonly property var libraries: CatalogService.libraries.filter(l => l.enabled && (library === "" || l.id === library))
    // the libraries the daemon can shuffle over (a synced catalog counts); one that can't is left out of the mix
    readonly property var shufflable: libraries.filter(l => CatalogService.hasCapability(l.id, "randomTracks"))
    readonly property int shufflableCount: shufflable.reduce((n, l) => n + (l.trackCount ?? 0), 0)
    // a server that draws its own random tracks can shuffle before its catalog is stored: nothing to count then
    readonly property bool countKnown: shufflable.every(l => !CatalogService.isRemote(l.id) || l.synced)
    readonly property bool canShuffle: shufflableCount > 0 || shufflable.some(l => CatalogService.isRemote(l.id) && !l.synced)
    readonly property var scanning: libraries.find(l => l.scanning) ?? null
    readonly property var broken: libraries.find(l => l.error !== "") ?? null
    readonly property var signedOut: libraries.find(l => l.anonymous) ?? null
    // why there is nothing to shuffle, with the reason the library page or the setup gives
    readonly property string shuffleFacts: {
        if (canShuffle)
            return countKnown ? Phrases.tracks(shufflableCount) : "\u00a0";
        if (scanning)
            return Phrases.libraryBusy(scanning);
        if (broken)
            return broken.error;
        if (signedOut)
            return I18n.tr("Sign in to %1 first.", "why an online service's setting is disabled, %1 is the service").arg(signedOut.name);
        return libraries.length > 0 ? I18n.tr("No tracks", "browse page empty state") : I18n.tr("Add a music folder or server.", "home empty state when no library is set up");
    }
    // nothing was ever queued: the first track of a shuffle over every library is staged, paused and not loaded
    property bool stageTried: false
    // once no library is still reading its tracks, so the shuffle isn't drawn over half of them
    readonly property bool wantsStage: library === "" && PlayerService.fresh && canShuffle && !scanning && !stageTried
    // later: stage() sets stageTried, which wantsStage reads
    onWantsStageChanged: Qt.callLater(stage)
    Component.onCompleted: Qt.callLater(stage)
    Connections {
        target: PlayerService
        function onFreshChanged() {
            if (!PlayerService.fresh)
                root.stageTried = false;
        }
    }

    function stage() {
        if (!wantsStage)
            return;
        stageTried = true;
        PlayerService.shuffleTracks([], {
            "type": "tracks",
            "shelf": "continue"
        }, false, "stage");
    }

    // asked again whenever the card comes into view with nothing playing
    readonly property bool asks: visible && (Window.window?.visible ?? true) && !PlayerService.playing
    onAsksChanged: if (asks)
        PlayerService.refreshRemoteQueue()
    readonly property var remote: {
        const q = PlayerService.remoteQueue;
        return !PlayerService.playing && q && (library === "" || q.library === library) ? q : null;
    }

    // set by a click until the shuffle has had time to start, so a second click doesn't start another
    property bool starting: false

    function shuffle() {
        if (!canShuffle || starting)
            return;
        starting = true;
        startGuard.restart();
        PlayerService.shuffleTracks([], library === "" ? {
            "type": "tracks",
            "shelf": "continue"
        } : {
            "type": "library",
            "id": library,
            "shelf": "continue"
        }, false);
    }

    // a resume that never starts gives the button back
    readonly property int startGuardDelay: 2000

    Timer {
        id: startGuard
        interval: root.startGuardDelay
        onTriggered: root.starting = false
    }

    // the text and art change in place: out quickly, in on the decelerating curve
    onTrackChanged: swap()
    onHeldChanged: if (!held)
        swap()

    function swap() {
        if (held || resuming === (track !== null))
            return;
        if (!Theme.animationsEnabled || !visible || !content.visible) {
            resuming = track !== null;
            return;
        }
        change.restart();
    }

    SequentialAnimation {
        id: change
        NumberAnimation {
            target: content
            property: "opacity"
            to: 0
            duration: Theme.expressiveDurations.expressiveEffects
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.emphasizedAccel
        }
        ScriptAction {
            script: root.resuming = root.track !== null
        }
        NumberAnimation {
            target: content
            property: "opacity"
            to: 1
            duration: Theme.expressiveDurations.normal
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Theme.expressiveCurves.emphasizedDecel
        }
    }

    TapHandler {
        id: gate
        acceptedButtons: Qt.LeftButton
    }

    width: parent?.width ?? 0
    // the narrowest text column worth showing beside the art; below it the text goes under the art
    readonly property real minTextWidth: 220
    readonly property real besideWidth: row.width - art.width - Theme.spacingXL
    readonly property bool stacked: besideWidth < minTextWidth

    implicitHeight: row.height + Theme.spacingL * 2
    radius: Theme.cornerRadiusXL
    color: Theme.primaryContainer
    Accessible.role: Accessible.Grouping
    Accessible.name: resuming ? title : I18n.tr("Shuffle all", "tracks page action")

    MouseArea {
        anchors.fill: parent
        enabled: !root.resuming && root.canShuffle && !root.starting
        cursorShape: Qt.PointingHandCursor
        onClicked: root.shuffle()
    }

    Item {
        id: content
        anchors.fill: parent

        Item {
            id: row
            x: Theme.spacingL
            y: Theme.spacingL
            width: parent.width - Theme.spacingL * 2
            height: root.stacked ? art.height + Theme.spacingXL + info.height : Math.max(art.height, info.height)

            AlbumArt {
                id: art
                anchors.left: parent.left
                width: PlayerMetrics.shelfArtSize
                height: width
                radius: Theme.cornerRadiusL
                item: root.track
                visible: root.resuming
            }

            Rectangle {
                anchors.fill: art
                visible: !root.resuming
                radius: Theme.cornerRadiusL
                color: Theme.primary

                DIcon {
                    anchors.centerIn: parent
                    name: "shuffle"
                    size: Theme.iconSizeLarge
                    color: Theme.onPrimary
                }
            }

            Column {
                id: info
                anchors.left: root.stacked ? parent.left : art.right
                anchors.leftMargin: root.stacked ? 0 : Theme.spacingXL
                width: root.stacked ? parent.width : root.besideWidth
                // beside the art: centered on it, but a taller column grows downwards, never above the card
                y: root.stacked ? art.height + Theme.spacingXL : Math.max(0, (art.height - height) / 2)
                spacing: Theme.spacingS

                // always a line, so the card is as tall with or without a queue
                StyledText {
                    width: parent.width
                    text: {
                        if (!root.resuming)
                            return I18n.tr("All sources", "library filter chip");
                        const label = UiConfig.contextLabel(PlayerService.playContext);
                        if (label === "")
                            return root.title;
                        return PlayerService.queueEdited ? I18n.tr("%1 · edited queue", "continue listening context, the queue was changed with play next or reordering").arg(label) : label;
                    }
                    font.pixelSize: Theme.fontSizeSmall
                    font.weight: Theme.fontWeightMedium
                    color: Theme.onPrimaryContainer
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                }

                StyledText {
                    width: parent.width
                    text: root.resuming ? root.track?.title ?? "" : I18n.tr("Shuffle all", "tracks page action")
                    font.pixelSize: Theme.fontSizeXLarge
                    font.weight: Theme.fontWeightMedium
                    color: Theme.onPrimaryContainer
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                }

                StyledText {
                    objectName: "continueFacts"
                    width: parent.width
                    text: root.resuming && root.track?.pending === true ? root.track.artist : root.resuming ? I18n.tr("%1 · track %2 of %3 · %4 / %5", "continue listening facts: artist · position in queue · elapsed / total").arg(root.track?.artist ?? "").arg(PlayerService.queueIndex + 1).arg(PlayerService.queue.length).arg(Format.duration(PlayerService.position)).arg(Format.duration(PlayerService.duration)) : root.shuffleFacts
                    font.pixelSize: Theme.fontSizeMedium
                    color: Theme.onPrimaryContainer
                    elide: Text.ElideRight
                    wrapMode: Text.NoWrap
                }

                Item {
                    width: parent.width
                    height: Theme.spacingL

                    MediaSeekbar {
                        anchors.fill: parent
                        visible: root.resuming
                        interactive: false
                        fillColor: Theme.onPrimaryContainer
                        // opaque: the wave's shader applies a see-through color's alpha twice
                        trackColor: Theme.blend(Theme.primaryContainer, Theme.onPrimaryContainer, 0.4)
                    }
                }

                // the resume buttons size the row; Shuffle sits over them
                Item {
                    width: parent.width
                    height: resumeButtons.height

                    DButton {
                        objectName: "continueShuffle"
                        visible: !root.resuming
                        text: I18n.tr("Shuffle", "button or mode that plays in random order")
                        iconName: "shuffle"
                        enabled: root.canShuffle && !root.starting
                        onClicked: root.shuffle()
                    }

                    Flow {
                        id: resumeButtons
                        width: parent.width
                        opacity: root.resuming ? 1 : 0
                        enabled: root.resuming
                        spacing: Theme.spacingS
                        topPadding: Theme.spacingXS

                        DButton {
                            objectName: "continuePlay"
                            text: PlayerService.playing ? I18n.tr("Pause", "transport button") : I18n.tr("Play", "button that starts playback")
                            // the other label's width too, so the button doesn't resize when it switches
                            reserveText: PlayerService.playing ? I18n.tr("Play", "button that starts playback") : I18n.tr("Pause", "transport button")
                            iconName: PlayerService.playing ? "pause" : "play_arrow"
                            onClicked: PlayerService.toggle()
                        }

                        DButton {
                            text: I18n.tr("Queue", "the play queue: panel, toggle")
                            iconName: "queue_music"
                            // a tonal container would melt into the primaryContainer card
                            backgroundColor: Theme.surface
                            textColor: Theme.primary
                            onClicked: Router.togglePanel("queue")
                        }
                    }
                }

                // another device's queue is only offered: nothing changes without the click
                Row {
                    width: parent.width
                    spacing: Theme.spacingM
                    topPadding: Theme.spacingS
                    visible: opacity > 0
                    opacity: root.remote ? 1 : 0

                    Behavior on opacity {
                        enabled: Theme.animationsEnabled
                        NumberAnimation {
                            duration: Theme.expressiveDurations.expressiveEffects
                        }
                    }

                    StyledText {
                        objectName: "continueRemoteText"
                        width: Math.min(implicitWidth, parent.width - remoteButton.width - parent.spacing)
                        anchors.verticalCenter: remoteButton.verticalCenter
                        text: root.remote ? I18n.tr("Other device: %1 · %2", "offer to continue another device's queue: track title · artist").arg(root.remote.track.title).arg(root.remote.track.artist ?? "") : ""
                        font.pixelSize: Theme.fontSizeMedium
                        color: Theme.onPrimaryContainer
                        elide: Text.ElideRight
                        wrapMode: Text.NoWrap
                    }

                    DButton {
                        id: remoteButton
                        objectName: "continueRemote"
                        text: I18n.tr("Continue", "button that takes over another device's play queue")
                        iconName: "devices"
                        backgroundColor: Theme.surface
                        textColor: Theme.primary
                        // still on screen while the row fades out
                        onClicked: if (root.remote)
                            PlayerService.takeRemoteQueue(root.remote.library)
                    }
                }
            }
        }
    }
}
