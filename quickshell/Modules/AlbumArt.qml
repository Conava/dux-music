pragma ComponentBehavior: Bound

import QtQuick
import QtQuick.Effects
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// An item's cover from the daemon; until it loads, or without one, the accent with a Material shape, or
// without an accent the placeholder icon. Once a picture of an item shows, one that replaces it takes over only
// when it has loaded.
Rectangle {
    id: root

    // a track, album or artist; its cover and accent
    property var item: null
    property string accent: item?.accent ?? ""
    property string shape: item?.shape ?? "circle"

    // an image found elsewhere (an artist's), in place of the item's cover
    property string imageUrl: ""
    property string placeholderIcon: "album"

    readonly property var pair: Theme.accent(accent)
    // nothing to show but the placeholder icon
    readonly property bool bare: source === "" && pair === null
    readonly property string wanted: imageUrl !== "" ? imageUrl : item ? PlayerService.coverUrl(item) : ""
    // the item the picture is of, and the last one that loaded for it
    readonly property string subject: item?.library ? item.library + ":" + (item.rawId ?? item.id ?? "") : ""
    property string keptSource: ""
    property string keptSubject: ""
    property string failedSource: ""
    readonly property bool keeping: subject !== "" && keptSubject === subject
    readonly property string source: keeping && (wanted === "" || wanted === failedSource) ? keptSource : wanted
    // Decoded in power-of-two steps, so resizing the window rarely reloads the cover; a reload keeps showing it.
    readonly property int decodeSize: Math.pow(2, Math.ceil(Math.log2(Math.max(width, height, 1) * Screen.devicePixelRatio)))
    property string readySource: ""
    // An Image has an implicit size only while it holds a picture, so a load over an emptied one shows the placeholder.
    readonly property bool showsCover: cover.status === Image.Ready || cover.status === Image.Loading && cover.implicitWidth > 0 && (keeping || readySource === cover.source.toString())

    // Now-playing art: a new cover replaces the old one by a blur hand-off, not a cut. Tiles and rows leave it off.
    property bool handoff: false
    // the source `cover` shows while handing off, and how blurred it is (1 fully)
    property string shown: ""
    property real blur: 0
    property bool swapPending: false
    property bool entering: false
    readonly property bool handingOff: swapPending || blurOut.running || blurIn.running

    // the old cover is gone and the new one decoded
    function land() {
        if (!swapPending || blurOut.running || next.status === Image.Loading || next.status === Image.Null)
            return;
        shown = source;
        swapPending = false;
        if (next.status !== Image.Ready)
            return settle();
        entering = true;
        blurIn.restart();
    }

    function unblur() {
        swapPending = false;
        blurOut.stop();
        blurIn.restart();
    }

    function settle() {
        blurOut.stop();
        blurIn.stop();
        swapPending = false;
        blur = 0;
    }

    // Written a step later: a cached picture is ready while `source` is still being set.
    function loaded(image) {
        if (image.status === Image.Error)
            Qt.callLater(root.fail, image.source.toString());
        else if (image.status === Image.Ready)
            Qt.callLater(root.keep, image.source.toString(), subject);
    }

    function fail(picture) {
        failedSource = picture;
    }

    function keep(picture, of) {
        keptSource = picture;
        keptSubject = of;
    }

    onSourceChanged: {
        if (!handoff)
            return;
        // back to the cover still showing: it sharpens again instead of jumping
        if (source === shown)
            return handingOff ? unblur() : settle();
        if (shown === "" || source === "" || !showsCover || !visible || !Theme.animationsEnabled) {
            settle();
            shown = source;
            return;
        }
        blurIn.stop();
        swapPending = true;
        blurOut.restart();
    }
    onHandoffChanged: {
        settle();
        shown = handoff ? source : "";
    }
    Component.onCompleted: if (handoff)
        shown = source

    // none under a cover: it would show along the rounded corners
    color: showsCover ? "transparent" : pair?.container ?? Theme.secondaryContainer
    radius: Theme.cornerRadiusM
    Accessible.ignored: true

    // Built on a later frame and only while shown: the shape costs about as much as the rest of the art. A Loader
    // resizes its item to its own size, so the Loader carries the shape's size.
    Loader {
        anchors.centerIn: parent
        width: Math.round(parent.width * PlayerMetrics.artShapeRatio)
        height: width
        active: !root.showsCover && root.pair !== null
        asynchronous: true

        sourceComponent: DMaterialShape {
            shape: root.shape
            color: root.pair?.onContainer ?? Theme.onSecondaryContainer
        }
    }

    Loader {
        anchors.centerIn: parent
        width: Math.round(parent.width * PlayerMetrics.artShapeRatio)
        height: width
        active: !root.showsCover && root.pair === null
        asynchronous: true

        sourceComponent: DIcon {
            name: root.placeholderIcon
            size: Math.round(root.width * PlayerMetrics.artShapeRatio)
            color: Theme.onSecondaryContainer
        }
    }

    Image {
        id: cover
        anchors.fill: parent
        visible: false
        source: root.handoff ? root.shown : root.source
        sourceSize.width: root.decodeSize
        sourceSize.height: root.decodeSize
        retainWhileLoading: true
        fillMode: Image.PreserveAspectCrop
        asynchronous: true
        cache: true
        onStatusChanged: {
            if (status === Image.Ready)
                root.readySource = cover.source.toString();
            root.loaded(cover);
        }
    }

    ShaderEffect {
        readonly property Image source: cover
        readonly property vector4d radii: Qt.vector4d(root.topLeftRadius, root.topRightRadius, root.bottomLeftRadius, root.bottomRightRadius)
        readonly property real zoom: root.entering ? 1 + PlayerMetrics.handoffScalePush * Math.max(0, root.blur) : 1
        readonly property size size: Qt.size(width, height)
        readonly property size pictureSize: Qt.size(cover.implicitWidth, cover.implicitHeight)

        anchors.fill: parent
        visible: root.showsCover
        opacity: 1 - 0.6 * Math.min(1, Math.max(0, root.blur))
        fragmentShader: Qt.resolvedUrl("../Shaders/qsb/cover.frag.qsb")
        layer.enabled: root.handingOff
        layer.effect: MultiEffect {
            blurEnabled: true
            blurMax: 32
            blur: Math.min(1, Math.max(0, root.blur))
        }
    }

    // decodes the incoming cover while the old one blurs out
    Image {
        id: next
        visible: false
        source: root.handoff ? root.source : ""
        sourceSize.width: root.decodeSize
        sourceSize.height: root.decodeSize
        asynchronous: true
        cache: true
        onStatusChanged: {
            root.loaded(next);
            root.land();
        }
    }

    NumberAnimation {
        id: blurOut
        target: root
        property: "blur"
        to: 1
        duration: Theme.expressiveDurations.expressiveEffects
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.expressiveEffects
        onFinished: root.land()
    }

    NumberAnimation {
        id: blurIn
        target: root
        property: "blur"
        to: 0
        duration: Theme.expressiveDurations.expressiveDefaultSpatial
        easing.type: Easing.BezierSpline
        easing.bezierCurve: Theme.expressiveCurves.expressiveDefaultSpatial
        onRunningChanged: if (!running)
            root.entering = false
    }
}
