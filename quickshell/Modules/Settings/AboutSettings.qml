pragma ComponentBehavior: Bound

import QtQuick
import qs.Common
import qs.Services
import qs.DCommon.Widgets
import qs.Modules

// The sibling apps' about page, plus what the player is built on and the online services it talks to.
SettingsPage {
    id: root

    readonly property string githubUrl: "https://github.com/duxlabs-dev/dux-music"
    readonly property string docsUrl: "https://duxlabs.dev/docs/dmusic/"
    readonly property string kofiUrl: "https://ko-fi.com/duxlabs"
    readonly property string discordUrl: "https://discord.gg/ppWTpKmPgT"
    readonly property string redditUrl: "https://reddit.com/r/duxlabs"
    readonly property string licenseUrl: githubUrl + "/blob/master/LICENSE"
    readonly property string version: SettingsService.daemonBuild.version ?? ""
    readonly property int apiVersion: SettingsService.daemonBuild.apiVersion ?? 0
    readonly property string shortVersion: version.match(/^v?(\d+\.\d+)/)?.[1] ?? ""

    function host(url) {
        return url.replace(/^https?:\/\//, "").replace(/\/$/, "");
    }

    Component.onCompleted: SettingsService.checkComponents()

    component LogoImage: Image {
        width: Theme.iconSize
        height: Theme.iconSize
        sourceSize: Qt.size(Theme.iconSize, Theme.iconSize)
        smooth: true
        fillMode: Image.PreserveAspectFit
    }

    DHeroCard {
        brand: I18n.tr("Music", "about page hero, app name")
        caption: root.shortVersion !== "" ? "dmusic " + root.shortVersion : "dmusic"

        DButton {
            anchors.horizontalCenter: parent.horizontalCenter
            text: I18n.tr("Support %1", "about page hero button, opens the Ko-fi donation page, %1 is Dux Labs").arg("Dux Labs")
            iconName: "favorite"
            onClicked: Qt.openUrlExternally(root.kofiUrl)
        }
    }

    SettingsGroup {
        SettingsLinkRow {
            iconName: "menu_book"
            title: I18n.tr("Docs", "about page resource button")
            keywords: "documentation help manual"
            subtitle: root.host(root.docsUrl)
            url: root.docsUrl
        }

        SettingsLinkRow {
            iconName: "code"
            title: "GitHub"
            keywords: "source code repository issues bug report"
            subtitle: root.host(root.githubUrl)
            url: root.githubUrl
        }
    }

    SettingsCard {
        title: I18n.tr("Community", "about page card title, chat and community links")

        SettingsLinkRow {
            title: "Discord"
            keywords: "chat server community"
            subtitle: root.host(root.discordUrl)
            url: root.discordUrl
            leading: LogoImage {
                source: Qt.resolvedUrl("../../assets/discord.svg")
            }
        }

        SettingsLinkRow {
            title: "r/duxlabs"
            keywords: "reddit subreddit forum"
            subtitle: root.host(root.redditUrl)
            url: root.redditUrl
            leading: LogoImage {
                source: Qt.resolvedUrl("../../assets/reddit.svg")
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Runtime", "about page runtime section header")
        keywords: "dux-qt-runtime quickshell"

        SettingsRow {
            title: RuntimeInfo.name
            trailingBadge: RuntimeInfo.version
        }

        SettingsRow {
            visible: RuntimeInfo.revision !== ""
            title: I18n.tr("Revision", "about page runtime build revision")
            subtitle: RuntimeInfo.revision
            searchable: false
        }

        SettingsRow {
            visible: RuntimeInfo.library !== ""
            title: I18n.tr("Library", "about page runtime library path")
            searchable: false
            body: StyledText {
                width: parent.width
                text: RuntimeInfo.library
                textFormat: Text.PlainText
                font.pixelSize: Theme.fontSizeSmall
                color: Theme.surfaceVariantText
                wrapMode: Text.WrapAnywhere
            }
        }
    }

    SettingsCard {
        title: I18n.tr("Backend", "about page daemon section header")

        SettingsRow {
            title: I18n.tr("Version", "about page daemon version column label")
            keywords: "daemon release build commit"
            trailingBadge: root.version || "—"
        }

        SettingsRow {
            title: I18n.tr("API", "about page daemon api version column label")
            keywords: "daemon protocol"
            trailingBadge: root.apiVersion > 0 ? "v" + root.apiVersion : "—"
        }

        SettingsRow {
            title: I18n.tr("Status", "about page daemon status column label")
            keywords: "daemon connected offline socket"
            trailingBadge: DaemonBridge.connected ? I18n.tr("Connected", "about page daemon status value") : I18n.tr("Offline", "about page daemon status value")

            DBadge {
                anchors.verticalCenter: parent.verticalCenter
                color: DaemonBridge.connected ? Theme.success : Theme.error
            }
        }

        SettingsRow {
            title: I18n.tr("Socket", "about page daemon socket row label")
            keywords: "daemon path unix"
            subtitle: DaemonBridge.socketPath || "—"
        }
    }

    SettingsCard {
        title: I18n.tr("Installed components", "about page section: the external programs and services the player uses")
        keywords: "mpv ffmpeg yt-dlp pipewire wpctl wireplumber keyring secret service cast helper dependencies requirements missing programs"
        headerActions: DActionButton {
            iconName: "refresh"
            enabled: !SettingsService.componentsChecking
            tooltipText: I18n.tr("Check again", "about page action that checks the installed components again")
            Accessible.name: tooltipText
            onClicked: SettingsService.checkComponents()
        }

        Repeater {
            // the shell is optional, so it only lists when found
            model: StyleSource.detected ? SettingsService.components.concat([
                {
                    "id": "dux-shell",
                    "status": "ok"
                }
            ]) : SettingsService.components

            ComponentRow {}
        }
    }

    SettingsCard {
        title: I18n.tr("Credits", "about page section: the projects the player is made from")

        SettingsLinkRow {
            title: "Marlon Kranz"
            keywords: "Conava author developer"
            subtitle: I18n.tr("Creator", "about page credit: the person who made the player")
            url: "https://github.com/Conava"
        }

        SettingsLinkRow {
            title: "Dux Shell"
            subtitle: I18n.tr("Design system", "about page credit")
            url: "https://github.com/duxlabs-dev/dux-shell"
        }

        SettingsLinkRow {
            title: "dux-qml-common"
            subtitle: I18n.tr("UI components and theming", "about page credit")
            url: "https://github.com/duxlabs-dev/dux-qml-common"
        }

        SettingsLinkRow {
            title: "dux-go"
            subtitle: I18n.tr("Go libraries and lyrics engine", "about page credit")
            url: "https://github.com/duxlabs-dev/dux-go"
        }

        SettingsLinkRow {
            title: "mpv"
            subtitle: I18n.tr("Audio playback", "about page credit")
            url: "https://mpv.io"
        }

        SettingsLinkRow {
            title: I18n.tr("Built-in player", "about page credit: the playback used when mpv is missing")
            subtitle: "flac, go-mp3, oggvorbis, gopus, pulse"
            url: root.githubUrl + "#license"
        }

        SettingsLinkRow {
            title: "TagLib"
            subtitle: I18n.tr("Tag reading and writing (LGPL-2.1)", "about page credit")
            url: "https://taglib.org"
        }
    }

    SettingsCard {
        title: I18n.tr("Online services", "about page section")
        keywords: "privacy network"

        SettingsRow {
            title: I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab")
            subtitle: (SettingsService.lyricsProviders ?? []).filter(p => p.enabled && p.id !== "server").map(p => p.name).join(", ") || I18n.tr("Off", "option that turns something off")
        }

        SettingsLinkRow {
            title: "AiSList"
            subtitle: I18n.tr("Blocklist of AI-generated music (CC BY-NC 4.0)", "about page credit")
            url: "https://github.com/Override92/AiSList"
        }

        SettingsLinkRow {
            title: "SponsorBlock"
            subtitle: I18n.tr("Parts without music in videos (CC BY-NC-SA 4.0)", "about page credit")
            url: "https://sponsor.ajay.app"
        }

        SettingsLinkRow {
            title: "MusicBrainz"
            subtitle: I18n.tr("Artist identification", "about page credit")
            url: "https://musicbrainz.org"
        }

        SettingsLinkRow {
            title: "Wikidata / Wikipedia"
            subtitle: I18n.tr("Artist biographies (CC BY-SA)", "about page credit")
            url: "https://creativecommons.org/licenses/by-sa/4.0/"
        }

        SettingsRow {
            title: "fanart.tv"
            subtitle: I18n.tr("Artist images (requires an API key)", "about page credit")
        }

        SettingsRow {
            title: "ListenBrainz / Last.fm"
            subtitle: I18n.tr("Scrobbling (requires sign-in)", "about page credit")
        }
    }

    LinkText {
        anchors.horizontalCenter: parent.horizontalCenter
        text: I18n.tr("MIT License", "about page license footer link")
        font.pixelSize: Theme.fontSizeMedium
        color: Theme.primary
        onActivated: Qt.openUrlExternally(root.licenseUrl)
    }
}
