<div align="center">
  <img src="assets/dev.duxlabs.music.svg" alt="Dux Music" width="160">

# Dux Music

</div>

Dux Music is a music player for Linux with the look and feel of [Dux Shell](https://github.com/duxlabs-dev/dux-shell). 
It brings the music on your disk, on your Navidrome, Subsonic or Jellyfin server and in your YouTube Music account together in one place, so a single playlist can hold tracks from all of them.
Playback runs in a background daemon: close the window and the music keeps going, under the control of MPRIS, the tray icon or a keybind.
Inside Dux Shell it takes the shell's colors, corners and motion to feel right at home, but works on any other desktop too!

> **Status:** 0.1.0 beta. Expect rough edges, and please [report them](https://github.com/Conava/dux-music/issues).

- Local folders, Subsonic and Jellyfin servers and YouTube Music all in one application. And in one playlist if you like.
- Server libraries that work offline: the catalog stays on the device, and Keep on this device (by hand or by rule) keeps copies of tracks, albums, playlists and artists available
- Save to folder: tracks, albums, playlists and artists of a server (the original files) or YouTube Music, with or without an account (tagged Opus or AAC), as ordinary music files, into a folder picked each time or a fixed one (the downloads folder to begin with)
- Synced lyrics for every song
- A navigation rail or bar, at the top or bottom, that folds Tracks, Albums, Artists and Playlists into Library when it runs short of room
- Lots of customization options to play your music your way
- Gapless playback, crossfade, volume normalization and an equalizer
- A `dmusic` command for every action, so keybinds work with no window open
- Casting to a Chromecast, scrobbling to ListenBrainz and Last.fm, and play statistics

See the [full feature list](docs/FEATURES.md) for details, the keyboard shortcuts and the text template syntax.

## Screenshots

![Home in the Bento style](docs/screenshots/home.png)

![Full view with synced lyrics](docs/screenshots/lyrics.png)

<!-- screenshot: album page with Cover tint, Side by side -->
<!-- screenshot: floating player pill over a page -->

![The player looks, and the queue beside the pages as a card and attached](docs/screenshots/bars.png)

<!-- screenshot: YouTube Music artist page -->
<!-- screenshot: Statistics page -->
<!-- screenshot: the player on a Dux Shell desktop -->

![Tracks page with custom columns](docs/screenshots/tracks.png)

![The page editor](docs/screenshots/page-editor.png)

## Installation

On Arch Linux, install one of the AUR packages with an AUR helper, for example `yay -S dux-music`:

| Package | |
|---|---|
| `dux-music` | Builds the latest release |
| `dux-music-bin` | The latest release, prebuilt |
| `dux-music-git` | Builds the latest `master` |

From source, with Go 1.27 and dux-qt-runtime installed:

```sh
git clone --recursive https://github.com/Conava/dux-music
cd dux-music
make build
make install PREFIX=~/.local    # or `sudo make install` for /usr/local
```

`make run` starts the player from the checkout with hot reload, and `make help` lists every target. A clone without `--recursive` needs `git submodule update --init`.

Where dux-qt-runtime isn't installed, `make build` builds it from its submodule and embeds it in `dmusic`, which needs CMake, Ninja and its [build dependencies](https://github.com/duxlabs-dev/dux-qt-runtime/blob/master/BUILD.md#dependencies). `QTRUNTIME=0` or `QTRUNTIME=1` forces either way. `make run-setup` starts with no libraries, so the first-run setup opens. A server or YouTube Music account added there keeps its secret in the real keyring.

## Running

`dmusic` opens the window. Every other command talks to the running player and starts it hidden when it isn't running:

```sh
dmusic toggle             # play or pause
dmusic next
dmusic volume +5
dmusic shuffle favorites
dmusic sleep 30           # stop in 30 minutes
dmusic quit               # stop playback and the player
dmusic restart            # restart after an update; the window and playback carry on
```

That makes compositor keybinds one line each, in Hyprland for example:

```ini
bind = SUPER, P, exec, dmusic toggle
bind = SUPER, bracketright, exec, dmusic next
bind = SUPER, bracketleft, exec, dmusic previous
```

`dmusic --help` lists every command. The shell's media controls and playerctl reach the player over MPRIS, and `dmusic watch` feeds status bars (a [waybar example](docs/FEATURES.md#scripts-and-status-bars)).

The daemon logs to `~/.local/state/dmusic/daemon.log` and the window to `ui.log` beside it. To watch the log live, run `dmusic quit`, then `dmusic daemon` in a terminal, and open the window.

## Requirements

- [dux-qt-runtime](https://github.com/duxlabs-dev/dux-qt-runtime) (`libdux-qt-runtime.so.0`), or CMake and Ninja for `make` to build it in
- mpv 0.38 or newer, recommended. Without it a built-in player plays the common formats (not ALAC, WavPack, APE or Musepack) with no crossfade, speed control, equalizer or several outputs.
- Go 1.27 to build
- Optional: yt-dlp (YouTube Music fallback), Deno (YouTube Music tracks that need the login, through yt-dlp), ffmpeg (loudness, silence and lyrics timing), PipeWire with WirePlumber (several outputs, equalizer, system volume), a Secret Service keyring (passwords and sign-in tokens), `cast-helper` 0.2.0 or newer (casting), the Discord desktop client (Rich Presence), a CJK font such as Noto Sans CJK

The first-run setup and Settings > About list the optional programs that are installed, with their versions.

## Privacy and online services

Dux Music only contacts the servers you add, apart from the features below. Each of them can be turned off in Settings.

- **Artist information:** artist names go to MusicBrainz, Wikidata, Wikipedia and Last.fm (with the app's built-in API key or your own), and to fanart.tv once you add your own API key. Biographies from Wikipedia are available under [CC BY-SA 4.0](https://creativecommons.org/licenses/by-sa/4.0/).
- **Lyrics** (on by default): title, artist and length of the playing track, of the next track while lyrics are open, and of downloaded tracks go to the enabled lyrics providers. With lyrics off in Settings > Lyrics, no provider is contacted. Matching lyrics timing to the audio runs on this device and sends nothing.
- **Scrobbling:** played tracks go to ListenBrainz or Last.fm once you connect an account, and server libraries also report them to their server. Each library can turn either destination off in its settings. Last.fm uses the app's built-in API account, or your own [API account](https://www.last.fm/api/account/create).
- **YouTube Music:** nothing is sent until you add a YouTube Music library. It then sends requests with your session to music.youtube.com and youtube.com for the saved library and playlists, Home, likes, playlist edits and lyrics, and for album and playlist pages, Start radio, Explore, its categories and the Home shelves. Searches, artist pages and an artist's songs list go without the session. Audio streams are fetched anonymously from *.googlevideo.com, covers come from googleusercontent.com, ggpht.com and ytimg.com, and yt-dlp, when installed and used as a fallback, contacts YouTube itself. Signing in from a browser reads that browser's cookie database (for Chromium-based browsers also its key from the system keyring), and only the account's cookies are kept, in the system keyring, with the name of the browser profile. When YouTube no longer accepts the kept cookies, that profile is read again to sign in anew. When the playing or the next track is age-restricted, or YouTube refuses the connection (a bot check or a rate limit, common on a VPN), yt-dlp gets the session as a private cookie file, deleted right after; cookies YouTube renewed in it are kept. The same goes for an age-restricted track that is downloaded or saved to a folder, one a minute at most. All other downloads go without the session. A library added without an account sends no session and stores nothing in the keyring; playlists, albums and artists it keeps or saves by a rule are read again when the app starts and every 12 hours.
- **YouTube Music risk:** the app uses the same private interface as YouTube Music's web app. Google's terms don't allow other clients, so an account could be restricted. Use it at your own risk.
- **Discord Rich Presence** (off by default, Settings > Integrations): the text its templates make from the playing track (title, artist and album by default) goes to the Discord desktop client over its local socket, and Discord shows it on your profile. Nothing is sent when Discord isn't running. With Show album cover on, the album and its artist also go to Last.fm (with the app's built-in API key or your own) and, when Last.fm gives no cover, to MusicBrainz and the Cover Art Archive. With Covers from the server on, nothing goes to Last.fm or MusicBrainz: Jellyfin and YouTube Music give the cover's address, and a Subsonic server gives one only when it hands out public image links, as Navidrome does. Servers on the local network and local files show the logo. Either way the cover's public address goes to Discord; a server's cover also shows the server's address.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License and credits

MIT, see [LICENSE](LICENSE). `make install` puts the license text of every dependency in `share/licenses/dux-music/THIRD_PARTY_LICENSES`.

- UI runtime: [dux-qt-runtime](https://github.com/duxlabs-dev/dux-qt-runtime) (LGPL-3.0-only), a build of [Quickshell](https://quickshell.org), embedded in `dmusic` when `make` builds it
- Tag reading and writing: [TagLib](https://taglib.org) (LGPL-2.1) through [go-taglib](https://github.com/sentriz/go-taglib)
- Built-in player: [flac](https://github.com/mewkiz/flac) (public domain), [go-mp3](https://github.com/hajimehoshi/go-mp3) (Apache-2.0), [oggvorbis](https://github.com/jfreymuth/oggvorbis) (MIT), [gopus](https://github.com/thesyncim/gopus) (BSD-3-Clause), [aac](https://github.com/gen2brain/aac) (MIT, copyright gen2brain and Karpelès Lab Inc.) and [pulse](https://github.com/jfreymuth/pulse) (MIT)
- YouTube Music client: follows the approach of [Prune](https://github.com/bbedward/prune) (MIT) for the private web interface and for resolving streams without a browser. Its notice is in `assets/LICENSE.prune`.
