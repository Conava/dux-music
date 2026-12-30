import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets

// Who can see an own online playlist, and the link that lets others add to it.
WindowDialog {
    id: root

    readonly property var sharing: PlaylistService.sharing
    readonly property string visibility: PlaylistService.sharingVisibility
    readonly property var choices: ["private", "unlisted", "public"]
    readonly property bool linked: PlaylistService.inviteLink !== ""
    // kept while the dialog fades out
    property string name: ""

    onSharingChanged: {
        if (sharing)
            name = sharing.name;
    }
    opened: sharing !== null
    // the dialog would give the focus back to the button used last, which may publish the playlist
    onOpenedChanged: {
        if (opened)
            Qt.callLater(() => done.forceActiveFocus());
    }
    title: I18n.tr("Sharing of “%1”", "dialog title, %1 is a playlist").arg(name)
    supportingText: {
        if (PlaylistService.sharingUnread)
            return I18n.tr("Couldn't read the sharing settings", "playlist sharing dialog");
        if (visibility === "")
            return I18n.tr("Loading", "something still waiting for data: the play button, a list");
        return I18n.tr("Who can see the playlist", "label of the choice private, unlisted, public");
    }
    acceptEnabled: false
    onRejected: PlaylistService.stopSharing()

    Column {
        width: parent.width
        spacing: Theme.spacingL
        visible: root.visibility !== ""
        enabled: !PlaylistService.sharingBusy

        DButtonGroup {
            model: [I18n.tr("Private", "who can see a playlist: only its owner"), I18n.tr("Unlisted", "who can see a playlist: anyone with its address"), I18n.tr("Public", "who can see a playlist: everyone")]
            currentIndex: root.choices.indexOf(root.visibility)
            // an arrow key alone must not publish a playlist
            arrowKeysSelect: false
            onSelectionChanged: (index, selected) => {
                if (selected)
                    PlaylistService.setVisibility(root.choices[index]);
            }
        }

        StyledText {
            width: parent.width
            text: {
                if (root.visibility === "private")
                    return I18n.tr("Creating a link will change this playlist from private to unlisted.", "playlist sharing dialog");
                return root.linked ? I18n.tr("People with the link can add tracks.", "playlist sharing dialog") : I18n.tr("An invite link lets others add tracks.", "playlist sharing dialog");
            }
            color: Theme.surfaceVariantText
            font.pixelSize: Theme.fontSizeMedium
            wrapMode: Text.Wrap
            horizontalAlignment: Text.AlignLeft
        }

        Flow {
            width: parent.width
            spacing: Theme.spacingS

            DButton {
                text: root.linked ? I18n.tr("Copy link", "menu action that copies the web link of an item") : I18n.tr("Create link", "button that makes a playlist's invite link")
                iconName: root.linked ? "content_copy" : "add_link"
                reserveText: I18n.tr("Create link", "button that makes a playlist's invite link")
                onClicked: {
                    if (root.linked)
                        PlaylistService.copyInvite();
                    else
                        PlaylistService.createInvite();
                }
            }

            // a private playlist has no link to stop
            DButton {
                visible: root.visibility !== "private"
                text: I18n.tr("Withdraw link", "button that stops a playlist's invite link")
                backgroundColor: Theme.secondaryContainer
                textColor: Theme.onSecondaryContainer
                onClicked: PlaylistService.withdrawInvite()
            }
        }
    }

    actions: [
        DButton {
            id: done
            text: I18n.tr("Done", "edit mode finish button")
            backgroundColor: "transparent"
            textColor: Theme.primary
            onClicked: PlaylistService.stopSharing()
        }
    ]
}
