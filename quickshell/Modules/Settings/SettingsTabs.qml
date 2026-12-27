pragma Singleton

import QtQuick
import Quickshell
import qs.Common

// The settings window's pages: id, sidebar group, accent, label, hint and icon.
Singleton {
    readonly property var tabs: [
        {
            "id": "libraries",
            "group": 0,
            "accent": "green",
            "label": I18n.tr("Sources", "the music sources: page, settings tab, section, Library tab, folder path"),
            "hint": I18n.tr("Folders and servers", "settings sidebar tab hint"),
            "icon": "library_music",
            "keywords": "library libraries"
        },
        {
            "id": "downloads",
            "group": 0,
            "accent": "green",
            "label": I18n.tr("Downloads", "the offline downloads: page, settings tab"),
            "hint": I18n.tr("Cache and music files", "settings sidebar tab hint"),
            "icon": "download"
        },
        {
            "id": "general",
            "group": 1,
            "accent": "purple",
            "label": I18n.tr("General", "settings sidebar tab label"),
            "hint": I18n.tr("Background and windows", "settings sidebar tab hint"),
            "icon": "tune"
        },
        {
            "id": "appearance",
            "group": 1,
            "accent": "purple",
            "label": I18n.tr("Appearance", "settings sidebar tab label"),
            "hint": StyleSource.following ? I18n.tr("Following Dux Shell", "settings sidebar tab hint") : I18n.tr("Theme, shape and motion", "settings sidebar tab hint"),
            "icon": "palette"
        },
        {
            "id": "pages",
            "group": 1,
            "accent": "purple",
            "label": I18n.tr("Pages", "settings sidebar tab label"),
            "hint": I18n.tr("Navigation and page layout", "settings sidebar tab hint"),
            "icon": "dashboard_customize"
        },
        {
            "id": "nowplaying",
            "group": 1,
            "accent": "purple",
            "label": I18n.tr("Now playing", "settings sidebar tab label"),
            "hint": I18n.tr("Layout and controls", "settings sidebar tab hint"),
            "icon": "play_circle"
        },
        {
            "id": "playback",
            "group": 2,
            "accent": "blue",
            "label": I18n.tr("Playback", "settings sidebar tab label"),
            "hint": I18n.tr("Equalizer and crossfade", "settings sidebar tab hint"),
            "icon": "graphic_eq"
        },
        {
            "id": "lyrics",
            "group": 2,
            "accent": "blue",
            "label": I18n.tr("Lyrics", "song lyrics: page, toggle, settings tab"),
            "hint": I18n.tr("Providers and display", "settings sidebar tab hint"),
            "icon": "lyrics"
        },
        {
            "id": "scrobble",
            "group": 2,
            "accent": "blue",
            "label": I18n.tr("Scrobbling", "scrobbling: feature and settings tab"),
            "hint": I18n.tr("ListenBrainz and Last.fm", "settings sidebar tab hint"),
            "icon": "podcasts"
        },
        {
            "id": "devices",
            "group": 2,
            "accent": "blue",
            "label": I18n.tr("Playback device", "playback device: settings tab, button, dialog"),
            "hint": I18n.tr("Outputs, casting and sync", "settings sidebar tab hint"),
            "icon": "speaker"
        },
        {
            "id": "integrations",
            "group": 2,
            "accent": "blue",
            "label": I18n.tr("Integrations", "settings sidebar tab label"),
            "hint": I18n.tr("Discord and artist info", "settings sidebar tab hint"),
            "icon": "extension"
        },
        {
            "id": "online",
            "group": 2,
            "accent": "blue",
            "label": I18n.tr("Privacy", "settings sidebar tab label"),
            // the page's own title, where the sidebar's label is short
            "title": I18n.tr("Online Services & Data Collection", "setup step title: online services and the listening history"),
            "hint": I18n.tr("Online services and data", "settings sidebar tab hint"),
            "icon": "shield"
        },
        {
            "id": "about",
            "group": 3,
            "accent": "pink",
            "label": I18n.tr("About", "settings sidebar tab label"),
            "hint": I18n.tr("Version, license and credits", "settings sidebar tab hint"),
            "icon": "info"
        }
    ]
}
