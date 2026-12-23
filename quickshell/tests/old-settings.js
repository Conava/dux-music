// An old ui-settings.json shaped like a long-used install: every customization key edited.
module.exports = {
    "themeMode": "dark",
    "nowPlaying": {
        "start": "side",
        "style": "m3e",
        "layout": "artQueue",
        "showAlbum": false,
        "showAlbumInBar": true,
        "zones": {
            "top": ["volume", "lyrics", "device"],
            "seek": ["elapsed", "seekbar", "duration"],
            "controls": ["shuffle", "previous", "playPause", "next", "repeat"],
            "bottom": ["favorite", "queue", "speed"]
        }
    },
    "nowPlayingBar": {
        "zones": {
            "left": ["art", "info"],
            "controls": ["previous", "playPause", "next"],
            "seek": ["elapsed", "seekbar", "duration"],
            "right": ["queue", "lyrics", "volume", "expand"]
        }
    },
    "trackQuickActions": ["favorite", "playNext", "playlist"],
    "viewOptions": {
        "tracks": {
            "layout": "compact",
            "tileSize": "m",
            "lines": ["artist", "album", "library", "duration", "year"],
            "sort": "artist",
            "descending": true,
            "filters": {
                "library": "",
                "genre": "",
                "favorites": false
            }
        },
        "albums": {
            "layout": "list",
            "tileSize": "l",
            "lines": ["artist", "year"],
            "sort": "year",
            "descending": false,
            "filters": {
                "library": "lib1",
                "genre": "",
                "favorites": false
            }
        },
        "playlist": {
            "lines": ["artist", "duration"],
            "sort": "position",
            "descending": true
        },
        "favorites-albums": {
            "layout": "grid",
            "tileSize": "s",
            "sort": "added"
        }
    },
    "homeShelves": [{
            "id": "continue",
            "source": {
                "type": "continue"
            },
            "layout": "carousel",
            "size": "m"
        }, {
            "id": "shelf-1712345678901",
            "source": {
                "type": "playlist",
                "id": "local:7"
            },
            "layout": "list",
            "size": "l"
        }],
    "navigation": [{
            "key": "page:home",
            "kind": "page",
            "target": "home",
            "label": "",
            "hidden": false
        }, {
            "key": "playlist:local:7",
            "kind": "playlist",
            "target": "local:7",
            "label": "Road",
            "hidden": false
        }],
    "savedViews": [{
            "id": "view-1",
            "name": "Loud",
            "type": "albums",
            "options": {
                "layout": "grid",
                "sort": "year"
            }
        }],
    "artistView": "tracks"
};
