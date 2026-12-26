import QtQuick
import qs.Common
import qs.Services
import "../Services/SearchPopup.js" as SearchPopup

// Home's search over everything, large, in the launcher's look: typing opens the search page with the query.
ScopedSearch {
    global: true
    width: parent?.width ?? 0
    height: Theme.listItemHeight
    font.pixelSize: Theme.fontSizeLarge
    placeholderText: I18n.tr("Search albums, artists and tracks", "search field placeholder")
    onTextEdited: {
        if (text.trim() === "")
            return;
        PlayerService.search(text);
        if (!SearchPopup.isLink(text))
            Router.go("search");
    }
}
