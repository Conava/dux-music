# Dux Player

A music player for Linux in the style of [Dux Shell](https://github.com/duxlabs-dev/dux-shell). 
It is intended for use within the Dux Shell and picks up its settings and theming, but can be run and configured standalone.
Dux Player plays local libraries and streams from Navidrome, Subsonic and Jellyfin servers and from YouTube Music.

> **Status: 0.0.1-alpha.** Early Development Version

![Home in the Bento style](docs/screenshots/home.png)

![Full view in the Bento style](docs/screenshots/now-playing.png)

![Synced lyrics beside the player](docs/screenshots/lyrics.png)

<details>
<summary>More screenshots</summary>

Bottom bar and side panel, Bento and Material styles:

![Bottom bar and side panel in the Bento and Material styles](docs/screenshots/bars.png)

Full view, Material style:

![Full view in the Material style](docs/screenshots/now-playing-material.png)

Home with other shelves and layout:

![Home in the Material style with other shelves](docs/screenshots/home-custom.png)

Tracks page with custom columns:

![Tracks page with custom columns](docs/screenshots/tracks.png)

Page editor:

![The page editor](docs/screenshots/page-editor.png)

A customized full view:

![A customized full view](docs/screenshots/now-playing-custom.png)

Supported libraries and outputs:

![Supported libraries and outputs](docs/screenshots/sources.png)

</details>

Pages, columns and the full view can be customized.

## Features
- First-run setup, shown while no library exists: Libraries (Next waits for the first one), Pages and shelves, Appearance (style, system, light or dark mode, palette and cover color), Optional dependencies with what is installed and its version, and Playback. Finish opens the app (Start playing queues the whole library shuffled and stays paused)
- Local libraries (several folders in one library, with or without their subfolders; indexed and watched) and any number of server libraries; Jellyfin also signs in with Quick Connect, so no password is stored
- Adding a library refuses a folder that doesn't exist or is already in a library, and a server account that is already added; a server address without `https://` or `http://` is tried with both, and a server that can't be reached during a sync shows Server unreachable with Try again
- Files without an ALBUMARTIST tag are grouped by album title within their folder: one artist on every track is the album's artist, a lead artist with guests ("feat.", "&") keeps the album under the lead, and mixed artists or a COMPILATION tag make it a Various Artists album. Files without an ALBUM tag form an album named after their folder. Favorites, ratings and plays follow a regrouped album
- Genres are merged across case and accents ("Rock" and "rock" are one genre) and split on ";" and on several GENRE tags; "/" is kept, as in R&B/Soul
- Search ignores case and accents ("bjork" finds Björk), finds each word in any field ("daft lose" finds "Lose Yourself Tonight" by Daft Robots) and ranks exact, then starting, then contained matches first, titles above albums and artists
- App search groups its results with a Top result first and Settings last; a group opens as its own page, and the arrow keys and Enter move through the results
- Album track lists show each track's artist; server tracks show a cloud only while their server is down
- YouTube Music: Add library offers a card per kind, and YouTube Music logs in by copying the session from a signed-in browser (a Firefox-family or Chromium-family profile), through the default browser (at once when it is already signed in, otherwise on the sign-in page it opens), or by pasting cookies. An Add pages step then offers its pages for the navigation. The saved songs, likes, albums, artists and playlists sync like a server library, and Sync favorites on the library's settings page keeps the app's likes and the account's likes in step. Home gets three shelves (Mixes for you, Discover, New from followed artists), with one Set up card in their place until a YouTube Music library exists. Search also asks YouTube Music for songs, albums, artists and playlists outside the library, in the app search and on a full search page with type chips. Artist pages are live: subscriber count and plays on top songs (shown with an English system language only), Subscribe, All songs, and Albums and Singles sorted Newest first or Popular. Start radio and Explore (trending songs, new releases, music videos, moods and genres from the account; the Albums list holds saved albums) come from the same service. Likes and edits to own playlists go to the account, tracks stream through a local proxy, and offline rules keep copies. Only one YouTube Music library can be added. The Log in step also offers Without account: search, artist, album and playlist pages, Start radio, Explore and playback work, hearts stay in the app, and the saved library with its sync, own playlists, the three Home shelves, Subscribe and Sync favorites wait for a login, which the library's settings page and the Home card offer later; the same library then syncs and keeps its hearts.
- Save to folders (Settings → Downloads) writes tracks as tagged Opus or AAC files with the cover into a folder, as `Artist/Album/NN Title`: a rule for liked songs, a playlist, an album, an artist or a whole library saves what is there now and what a later sync brings, and a track, album or playlist menu saves once. Available for libraries that can stream a file format, which for now is YouTube Music
- Local playlists that mix tracks from any library, plus server native playlists; add a track to several at once and see which ones hold it
- Downloads in Settings keep server tracks on the device: rules for favorites, recently or most played tracks and everything cover all servers or one, rules for an album, artist or playlist cover that one; a size limit, and the next song preloads. Favorites and ratings set while a server is unreachable are sent once it is back
- Each server library's downloaded tracks are listed in Downloads, where a track can be deleted, or deleted and excluded so no rule downloads it again until Download again
- Server catalogs are kept on the device once a first sync finishes: browsing and search are instant and work while the server is unreachable, where tracks without a cached copy show that they can't play. Checked every 15 minutes, read in full when the server reports a change (at most hourly), at least daily, and on Rescan; the sync waits on a metered connection unless started by hand
- Gapless playback, crossfade, volume normalization, skipping leading and trailing silence, equalizer several outputs at once
- Optional synced lyrics with word-by-word fill, in the full view and as one line in the bar, on by default, with a choice of source (each with what the timing match to the audio found and changed) and a timing offset per song of up to ±10 s that holds for the lyrics it was set against (also `dplayer lyrics offset 2` to set it, `+0.5` or `-0.5` to move it; a signed number always moves it), scrobbling (to ListenBrainz, Last.fm and the server), casting through [dux-cast](https://github.com/Conava/dux-cast)
- A library has its own page with sections edited like Home (Edit page, Add section, drag to reorder); pin it as a navigation entry in Settings → Pages
- Settings sits at the bottom of the navigation rail, and at the foot of the empty Search page where there is no rail; Quit Dux Player is the last row of Settings → General
- Back and forward through the pages with Alt+Left and Alt+Right or the mouse side buttons; each page returns to where you had scrolled
- Keeps playing with the window closed; MPRIS, a tray icon and a CLI (`dplayer play`, `dplayer next`, …) for keybinds
- MPRIS shows the playback speed as Rate and sets it from 0.5 to 2 when the player can change speed (mpv); the speed set there is saved like the one in the app
- `dplayer mute`, `dplayer repeat` and `dplayer continue` refuse an unknown argument and name the valid ones; `dplayer volume` takes 0 to 100 (up to 130 with Allow volume above 100% in Settings → Playback) and says when it capped a level; `dplayer queue` names where the queue came from and each track's library
- Phones can control the player over the network through KDE Connect or GSConnect (through MPRIS), until a LAN remote exists
- `dplayer watch` and `dplayer status --format` for status bars and scripts
- `dplayer play <folder>` skips files it can't read and says how many
- Save the queue as a new local playlist from the queue menu (Add to playlist…), or with `dplayer queue save <name>`
- Play history is kept for 1, 3 or 6 months, 1 or 5 years, or forever, set in Settings → Playback
- Optional Discord Rich Presence for the playing track, off by default, with templates for its two lines and the image's tooltip, the album cover from Last.fm or MusicBrainz in place of the app logo (off by default) and a preview of the card, in Settings → Integrations
- `dplayer continue similar|random|off` sets how the current queue continues when it runs out, like the queue header's switch
- `dplayer sleep after <number>` stops when a queue entry ends, numbered as `dplayer queue` lists it; a rule behind the current track is dropped unless repeat all is on, and while casting the receiver gets the queue only up to that entry
- Text templates for a now-playing line and for custom columns in track lists; each column has its own title, Sort by field and width (small, medium or large, or drag the border between two columns; Length takes the three sizes only)
- Filter rules for track, album and artist pages: match all or any of a list of conditions on fields such as genre, library, rating, year, length, plays, date added and last played
- Stop after a chosen queue entry and shuffle by album
- When the queue ends it stops or continues with random or similar tracks, 5 tracks at a time; similar picks by the artists, genres and playlists of the whole session and the server's similar tracks, familiar, balanced or adventurous, in Settings → Playback
- The queue marks tracks you added and tracks it added by itself; Play next lines tracks up in the order you add them
- Keep a single song on the device for offline play, from its menu; `dplayer keep library:id…` and `dplayer unkeep library:id…` do the same from the CLI
- When a track has no lyrics, the full view can fall back to the cover
- Now-playing bar, side panel and full view in Bento or Material design, with arrangeable elements, also in lines above and below the seekbar, a customizable home page and track lists, custom pages with their own rules, columns, limit, random order, grouping and icon, and searchable settings
- Density sets the spacing of lists, tiles, sections and navigation; Color from the cover is off, for now playing only or for the whole app, in Settings → Appearance, and gives neutral colors for grey, black or white covers; the Opacity switch reveals Background and Foreground sliders for the window
- Home shelves include Speed dial (shuffle all and pinned entries) and Genres (chips for the genres with the most albums); Library is a navigation entry with Albums, Artists, Tracks and Genres tabs
- Statistics is a navigation entry, hidden until shown in Settings → Pages: this device's plays per local day, top artists and genres over the last 7, 14 or 30 days (IPC method `history.stats`, `days` 1 to 366, default 7)
- Settings → Pages: Page header (Plain or Cover tint, for album, artist and playlist pages), Album page (Stacked or Side by side on wide pages), Letter index (a jump column beside name-sorted lists, on by default) and, in a playlists page's edit mode, Collection tiles
- Player look in Settings → Now playing: Card, Attached or Floating; Floating is a pill with the cover in a progress ring, the title, favorite, the lyrics and queue panels and the transport; the ring or the title opens the full view. Floating applies to the bottom bar
- Elements can sit Across the top of the bar, and the play button can Show label
- The queue header shows Playing from and the Continue playing switch, which uses the random or similar mode from Settings (similar when that is off); switching it off stops continuing for the current queue only (IPC `queue.continue` with mode `off`). Clear in the queue header offers Undo.
- The full view can show a Blurred cover background; its card has Lyrics and queue tabs and opens with the last used pane, and with title bars on it keeps the window's top bar
- Without title bars (Settings → Appearance → Title bars) the settings window has a handle to move it and a close button, and on narrow windows Back returns to the section list
- Style follows Dux Shell when it runs: animation speed, corner radius, ripple, elevation, blur and focus ring. Without it, animations last 250 ms and corners follow Hyprland's rounding, else the default
- The header shows the search field on wide windows and a button below the compact width; without title bars Search is an entry of the navigation rail. The bar or side panel choice is remembered across restarts

## Requirements

- dux-qt-base (`libdux-qt-base.so.0`), the Dux build of [Quickshell](https://quickshell.org) that runs the UI. When it is not installed, `make` builds it from the `dux-qt-base` submodule and embeds it in `dplayer`, which needs CMake, Ninja and its [build dependencies](https://github.com/duxlabs-dev/dux-qt-base/blob/master/BUILD.md#dependencies). A build with the runtime embedded uses its own copy, one without it uses the installed library. `QTBASE=0` or `QTBASE=1` forces either way, and `make dist` always builds with `QTBASE=0`.
- Recommended: mpv 0.38 or newer. Without it a built-in player plays FLAC, MP3, Ogg Vorbis, Opus, WAV, AIFF, AAC (M4A, M4B, MP4, raw ADTS) and WebM or MKA with Opus through PulseAudio or PipeWire (pipewire-pulse), but not ALAC, WavPack, APE or Musepack files; it has no crossfade, speed control, equalizer or several outputs at once, and can't seek in a track the server converts while it plays
- Go 1.27 to build
- Optional: yt-dlp (only used when YouTube refuses the in-process stream of a YouTube Music track; deno as well for age-restricted tracks), ffmpeg (loudness and silence measurement, matching lyrics timing to the audio), PipeWire with WirePlumber (multiple outputs, equalizer, system volume), a Secret Service keyring (server passwords and sign-in tokens), `cast-helper` 0.2.0 or newer (casting), the Discord desktop client (Rich Presence), a CJK font such as Noto Sans CJK (Chinese, Japanese and Korean text)

The setup and Settings → About list the optional programs that are installed, with their versions.

## Build and run

```sh
git clone --recursive https://github.com/Conava/dux-player
cd dux-player
make          # builds dplayer, with dux-qt-base embedded when none is installed
make run      # build and run against the QML in this checkout, with hot reload
make run-default  # the same with a first start's settings and the real libraries; the real config stays as it is
make run-setup    # the same with no libraries, so the first-run setup opens; a server or YouTube Music added there stores its secret in the real keyring
```

To install it as a regular application for your user:

```sh
make build
make install PREFIX=~/.local
```

Install system-wide:

```sh
make build
make install
```

`make help` to list every target.

## Keyboard

These keys are fixed. Space, the arrows and F leave a text field or a control reached with Tab to that control.

| | |
|---|---|
| Space, Ctrl+Space | Play or pause. Ctrl+Space also works in a text field. |
| Left, Right | Seek back or forward 5 seconds. |
| Ctrl+Left, Ctrl+Right | Previous or next track. |
| F | Open or close the full now playing view. |
| Ctrl+, | Open the settings. |
| Escape | Close the dialog, menu or view opened last. |
| Alt+Left, Alt+Right | Back or forward through the pages. |
| Mouse side buttons | Back or forward through the pages. |

Search this page (Ctrl+F) and Search everything (Ctrl+Shift+F) can be changed in Settings → General → Keyboard shortcuts, which also lists the fixed keys.

## Text templates

The Text element of the now-playing surfaces, the Custom text line of track lists and `dplayer status --format` share one syntax:

| | |
|---|---|
| `%field%` | The field's value. An unknown name stays as typed. |
| `%a\|b%` | The first of the fields with a value. |
| `[ … ]` | Printed only if a field inside has a value: `%album%[ (%year%)]`. |
| `'…'` | Literal text, for `%`, `[`, `]` and `\|`. `''` is an apostrophe. |

Fields: `title`, `artist`, `artists`, `album`, `albumartist`, `composer`, `genre`, `year`, `tracknumber`, `discnumber`, `duration`, `rating`, `playcount`, `library`, `format`, `bitrate`, `added`, and `playingfrom` for the playing track. The CLI adds `state` (`playing`, `paused`, `stopped`).

## Scripts and status bars

`dplayer status --format '%artist% - %title%'` prints one line. `dplayer watch --format '…'` prints one on every track or play state change until Ctrl+C, and exits with an error when the daemon stops; without `--format` each line is a JSON event. Neither starts the player: with no daemon running they print nothing and fail, so a bar that retries picks the player up once it runs. A waybar module:

```json
"custom/dplayer": {
    "exec": "dplayer watch --format '[%artist% - %title%]'",
    "restart-interval": 5
}
```

## Troubleshooting

The daemon logs to `~/.local/state/dplayer/daemon.log` and the window to `ui.log` next to it, including mpv's warnings and the mpv version found at startup. To watch it live, run `dplayer quit`, then `dplayer daemon` in a terminal, and open the window.

A clone without `--recursive` has no `dux-qml-common`: run `git submodule update --init`.

## Online services

Dux Player only contacts the servers you add, except for these features, each of which can be turned off in Settings:

- **Artist information:** artist names are sent to MusicBrainz, Wikidata and Wikipedia, and to fanart.tv once you add your own API key. Last.fm gets them too, through the app's built-in API key or your own. Biographies from Wikipedia are available under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
- **Lyrics:** on by default. Title, artist and length of the playing track, of the next track while lyrics are open, and of downloaded tracks are sent to the enabled lyrics providers. Turn lyrics off in Settings → Lyrics and no provider is contacted. Matching lyrics timing to the audio runs on this device and sends nothing.
- **Scrobbling:** played tracks are sent to ListenBrainz or Last.fm when you connect an account, and server libraries also report them to their server. Each library turns either destination off in its settings. Last.fm uses the app's built-in API account; if you prefer, enter your own [API account](https://www.last.fm/api/account/create).
- **YouTube Music:** a YouTube Music library sends the session's requests to music.youtube.com and youtube.com: the saved library and playlists, Home, likes and playlist edits, plus lyrics. Searches, artist pages and an artist's songs list are sent without the session; album and playlist pages, Start radio, Explore, its categories and the Home shelves use it. Audio streams are fetched anonymously from *.googlevideo.com, and covers come from googleusercontent.com, ggpht.com and ytimg.com. yt-dlp, when installed and used as a fallback, contacts YouTube itself; for an age-restricted track it is given the library's session (a private cookie file that is deleted right after) and needs deno. Signing in from a browser reads that browser's cookie database, and for Chromium-based browsers its key from the system keyring; only the account's cookies are kept, in the system keyring. A library added without an account sends no session at all and stores nothing in the keyring. Without such a library nothing is sent. YouTube Music support uses the same private interface as its web app. Google's terms don't allow other clients, so an account could be restricted; use it at your own risk.
- **Discord Rich Presence:** off by default (Settings → Integrations). When on, the text its templates make from the playing track (by default the title, artist and album) is sent to the Discord desktop client over its local socket, which shows them on your Discord profile. Nothing is sent when Discord isn't running. With Show album cover on, the album and its artist are also sent to Last.fm (through the app's built-in API key or your own) and, when Last.fm has no cover, to MusicBrainz and the Cover Art Archive; the cover's public address then goes to Discord.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

MIT, see [LICENSE](LICENSE). 
Tag reading and writing uses [TagLib](https://taglib.org) (LGPL-2.1) through [go-taglib](https://github.com/sentriz/go-taglib). 
dux-qt-base (LGPL-3.0-only), a build of [Quickshell](https://quickshell.org), runs the UI and is embedded in the binary when `make` builds it.
The built-in player uses [flac](https://github.com/mewkiz/flac) (public domain), [go-mp3](https://github.com/hajimehoshi/go-mp3) (Apache-2.0), [oggvorbis](https://github.com/jfreymuth/oggvorbis) (MIT), [gopus](https://github.com/thesyncim/gopus) (BSD-3-Clause), [aac](https://github.com/gen2brain/aac) (MIT, copyright gen2brain and Karpelès Lab Inc.) and [pulse](https://github.com/jfreymuth/pulse) (MIT). 
The YouTube Music client follows the approach of [Prune](https://github.com/bbedward/prune) (MIT) for the private web interface and for resolving streams without a browser. Its notice is in `assets/LICENSE.prune`. 
`make install` puts the license text of every dependency, dux-qt-base included when it is embedded, in `share/licenses/dux-player/THIRD_PARTY_LICENSES`.
