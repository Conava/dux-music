import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Widgets

// Stands in for Home's service shelves until a library of the service exists.
Rectangle {
    id: root

    // the session kind to add: {kind, defaultName, ...}
    required property var sessionKind
    signal removeRequested

    readonly property string serviceName: sessionKind?.defaultName ?? ""

    objectName: "serviceSetupCard"
    width: parent?.width ?? 0
    implicitHeight: Math.max(badge.height, lines.height, logIn.height) + Theme.spacingM * 2
    radius: Theme.cornerRadiusXL
    color: Theme.chipSurface
    Accessible.role: Accessible.Grouping
    Accessible.name: title.text

    Rectangle {
        id: badge
        anchors.left: parent.left
        anchors.leftMargin: Theme.spacingL
        anchors.verticalCenter: parent.verticalCenter
        width: Theme.buttonHeightS
        height: width
        radius: Theme.fullRadius(width, height)
        color: Theme.tertiaryContainer

        DIcon {
            anchors.centerIn: parent
            name: OnlineCatalogService.serviceIcon
            filled: true
            size: Theme.iconSize
            color: Theme.onTertiaryContainer
        }
    }

    Column {
        id: lines
        anchors.left: badge.right
        anchors.leftMargin: Theme.spacingL
        anchors.right: logIn.left
        anchors.rightMargin: Theme.spacingL
        anchors.verticalCenter: parent.verticalCenter

        StyledText {
            id: title
            width: parent.width
            text: I18n.tr("Set up %1", "home card that offers to add an online library, %1 is the service").arg(root.serviceName)
            font.pixelSize: Theme.fontSizeMedium
            font.weight: Theme.fontWeightMedium
            color: Theme.surfaceText
            elide: Text.ElideRight
        }

        StyledText {
            width: parent.width
            text: I18n.tr("Adds mixes and new releases to Home.", "home card that offers to add an online library")
            font.pixelSize: Theme.fontSizeSmall
            color: Theme.surfaceVariantText
            wrapMode: Text.WordWrap
        }
    }

    DButton {
        id: logIn
        objectName: "serviceSetupLogIn"
        anchors.right: close.left
        anchors.rightMargin: Theme.spacingXS
        anchors.verticalCenter: parent.verticalCenter
        variant: "tonal"
        text: I18n.tr("Log in", "button that starts adding an online library by signing in")
        onClicked: Router.addLibrary(root.sessionKind?.kind ?? "")
    }

    DIconButton {
        id: close
        objectName: "serviceSetupRemove"
        anchors.right: parent.right
        anchors.rightMargin: Theme.spacingM
        anchors.verticalCenter: parent.verticalCenter
        iconName: "close"
        tooltipText: I18n.tr("Remove", "button that removes an item")
        Accessible.name: tooltipText
        onClicked: root.removeRequested()
    }
}
