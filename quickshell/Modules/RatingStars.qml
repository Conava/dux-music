import QtQuick
import qs.Common
import qs.Services
import qs.Widgets

// Hidden unless the item's library stores ratings, which also covers a library list that hasn't arrived yet.
DRatingBar {
    id: root

    property string kind: "track"
    property var item: null
    readonly property string blocker: PlayerService.whyNot("rate", item)
    readonly property bool shown: !!item && item.pending !== true && blocker === ""

    rating: item?.rating ?? 0
    visible: shown
    onRated: stars => PlayerService.setRating(kind, item, stars)
}
