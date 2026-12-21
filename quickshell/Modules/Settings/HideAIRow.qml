import QtQuick
import qs.Common
import "HideAIText.js" as HideAIText

// The switch for hiding AI-generated music of an online library; the caller sets what it needs to apply it.
SettingsToggleRow {
    readonly property string sentence: I18n.tr("Uses YouTube's AI labels and the %1 blocklist.", "setting description: what decides which songs count as AI-generated; %1 is the name of a public blocklist")

    text: I18n.tr("Hide known AI songs", "setting: leave AI-generated songs and artists out of an online service's suggestions and search")
    description: HideAIText.html(sentence)
    subtitleFormat: Text.StyledText
    keywords: "ai slop generated artificial music hide AI-generated music"
    Accessible.description: HideAIText.plain(sentence)
    onSubtitleLinkActivated: link => Qt.openUrlExternally(link)
}
