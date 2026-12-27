<div align="center">
  <img src="assets/dev.duxlabs.music.svg" alt="Dux Music" width="140">

# Dux Music

**Local files, your own server and YouTube Music, in one player.**

<a href="https://github.com/Conava/dux-music/releases"><img alt="Release 0.1.0-beta1" src="https://img.shields.io/badge/release-0.1.0--beta1-e0a030"></a>
<a href="https://aur.archlinux.org/packages/dux-music"><img alt="AUR version" src="https://img.shields.io/aur/version/dux-music?label=AUR&color=1793d1"></a>
<a href="https://github.com/Conava/dux-music/actions/workflows/ci.yml"><img alt="CI" src="https://img.shields.io/github/actions/workflow/status/Conava/dux-music/ci.yml?branch=master&label=CI"></a>
<a href="https://github.com/duxlabs-dev/dux-shell"><img alt="Made for Dux Shell" src="https://img.shields.io/badge/made%20for-Dux%20Shell-8b5cf6"></a>
<a href="LICENSE"><img alt="MIT license" src="https://img.shields.io/badge/license-MIT-3da639"></a>

<a href="#installation">Install</a> &nbsp;|&nbsp; <a href="docs/FEATURES.md">All features</a> &nbsp;|&nbsp; <a href="CONTRIBUTING.md">Contributing</a>

<img src="docs/screenshots/hero-dark.png" alt="Dux Music, public beta: the full view with synced lyrics, the YouTube Music page and a playlist in a narrow window">

</div>

Dux Music is a music player for Linux in the look and feel of [Dux Shell](https://github.com/duxlabs-dev/dux-shell). It takes the shell's colors, corners and motion when the shell runs, and looks just as good on Hyprland, Niri, KDE Plasma or GNOME without it.

> [!NOTE]
> **Public beta.** 0.1.0-beta1 is the first public release. Expect rough edges, and please [report them](https://github.com/Conava/dux-music/issues).

## Why Dux Music

- **One library from everywhere.** Folders on disk, Navidrome, Subsonic, Jellyfin and YouTube Music side by side, bringing together all your music in one app.
- **Your own file first.** A streamed song that is also on disk or on your server plays from there, and its menu lets you pick.
- **YouTube Music.** Your saved library, Discover, New from followed artists, live artist pages, radio and lyrics, with an account or without one. AI-generated music is hidden unless you turn that off.
- **Music you keep.** Cache servers and YouTube Music for offline playback, or download any album, playlist or artist as tagged files into your own folders.
- **Goes on where another device stopped.** With a (Open)Subsonic server that keeps the play queue, Home offers the queue left on another device.
- **Plays without the window.** A background daemon keeps the music going, under MPRIS, the tray icon or a keybind. A mini player with the cover, lyrics and queue stands in for the window.
- **Yours to arrange.** Home shelves, page columns, navigation, player layout and palette all change to fit how you listen.

## Screenshots

![Home with its shelves](docs/screenshots/home.png)

<p>
<img src="docs/screenshots/youtube-music.png" alt="YouTube Music with Discover and New from followed artists" width="49%">
<img src="docs/screenshots/playlist.png" alt="Playlist page tinted by its cover, with the player docked at the bottom" width="49%">
</p>

<details>
<summary><b>More screenshots</b></summary>

![The same windows with light and dark swapped](docs/screenshots/hero-light.png)

![New from followed artists](docs/screenshots/youtube-music-new-releases.png)

![Tracks page](docs/screenshots/tracks.png)

![Navigation styles in Settings](docs/screenshots/navigation-settings.png)

![The player looks](docs/screenshots/bars.png)

![Full view](docs/screenshots/now-playing.png)

</details>

## Highlights

- **Every source, one search.** Search ignores case and accents and asks YouTube Music for what the library lacks. Results from every source land in one list, best match first.
- **Links both ways.** Paste a YouTube Music link into search, or run `dmusic open <link>`, and copy the link of any song, album, artist or playlist back out.
- **Shared playlists.** Make your own YouTube Music playlists public or unlisted, and send a link that lets friends add to them.
- **Download to folder.** Albums, playlists and artists from a server or YouTube Music become tagged Opus, AAC or original files with covers, filed as `Artist/Album/NN Title`.
- **Synced lyrics.** By word or syllable, in the full view, as large karaoke text or as one line in the player, from lyrics files, the music files themselves or several providers, with the timing matched to the audio and, if wanted, a reading in Latin letters for Korean, Chinese, Cyrillic and Greek.
- **Sound.** Gapless playback, crossfade, loudness normalization, an equalizer with a preset per output and headphone correction, and several outputs at once. Intros and talking in music videos can be skipped, as marked by SponsorBlock.
- **Discovery.** When the queue ends it goes on with similar tracks. Mixes, Discover, Explore, and moods and genres come from YouTube Music, whose radios play the song rather than its music video.
- **By folder, too.** Local libraries also browse by their folders, with play and shuffle for everything below one.
- **Block** a song or an artist and it stops coming up by itself; with Sync favorites on, a blocked song is also disliked on YouTube Music.
- **Yours to arrange.** Home shelves, page columns, custom pages, the navigation and the player, with text lines from a template, all change to fit how you listen.
- **Bring playlists along.** Import a Spotify account export or a CSV list, check the uncertain matches, and sort playlists into folders.
- **Backup.** Settings, libraries, playlists, favorites and history go into one file, by hand or on a schedule, and come back whole or in parts, with undo. Logins stay out.
- **Connected.** Chromecast, DLNA and Sonos, ListenBrainz and Last.fm scrobbling, hearts to ListenBrainz, Discord Rich Presence, MPRIS, an HTTP or SOCKS5 proxy and a `dmusic` command for every action.
- **English and German,** following the system language or chosen in Settings > General.

The [full feature list](docs/FEATURES.md) has the details, the keyboard shortcuts and the text template syntax.

## Installation

On Arch Linux, install one of the AUR packages with an AUR helper, for example `yay -S dux-music`:

| Package | |
|---|---|
| `dux-music` | Builds the latest release |
| `dux-music-bin` | The latest release, prebuilt |
| `dux-music-git` | Builds the latest `master` |

On Nix, try it without installing:

```sh
nix run github:Conava/dux-music
```

For NixOS, add the flake as an input:

```nix
{
  inputs.dux-music.url = "github:Conava/dux-music";
}
```

Then add the package in your configuration:

```nix
{ inputs, pkgs, ... }:
{
  environment.systemPackages = [
    inputs.dux-music.packages.${pkgs.stdenv.hostPlatform.system}.default
  ];
}
```

The flake's `nixConfig` offers the duxlabs binary cache, which skips building dux-qt-runtime. The package embeds it and includes mpv, ffmpeg, yt-dlp, Deno and the PipeWire tools. `dux-music.override { withMpv = false; }` drops one, and `withFfmpeg`, `withYtDlp`, `withDeno` and `withPipewireTools` do the same for the others.

From source:

```sh
git clone --recursive https://github.com/Conava/dux-music
cd dux-music
make && sudo make install
```

`make install PREFIX=~/.local` installs for your user only, without `sudo`. `sudo make uninstall` (or `make uninstall` with the same `PREFIX`) removes it again.

### Flatpak

Dux Music isn't on Flathub yet. `make flatpak` builds the Flatpak from your working tree, including uncommitted changes, and installs it for your user:

```sh
flatpak install --user flathub org.flatpak.Builder
make flatpak
flatpak run io.github.conava.DuxMusic
```

The first build also installs the KDE 6.11 runtime and SDK. The package bundles dux-qt-runtime, an audio-only mpv, yt-dlp and Deno. Folders are picked through the desktop's file chooser, and [FEATURES.md](docs/FEATURES.md#flatpak) lists what differs inside the sandbox.

## Running

`dmusic` opens the window. Every other command talks to the running player and starts it hidden when it isn't running:

```sh
dmusic toggle             # play or pause
dmusic mini               # the mini player
dmusic next
dmusic volume +5
dmusic shuffle favorites
dmusic sleep 30           # stop in 30 minutes
dmusic open --queue URL   # queue what a YouTube Music link names
dmusic quit               # stop playback and the player
dmusic restart            # restart after an update; the window and playback carry on
```

> [!TIP]
> Every action works with no window open, so a compositor keybind is all it takes. In Hyprland, for example:
>
> ```ini
> bind = SUPER, P, exec, dmusic toggle
> bind = SUPER, bracketright, exec, dmusic next
> bind = SUPER, bracketleft, exec, dmusic previous
> ```

`dmusic --help` lists every command. The shell's media controls and playerctl reach the player over MPRIS, and `dmusic watch` feeds status bars (a [waybar example](docs/FEATURES.md#scripts-and-status-bars)).

Logs go to `~/.local/state/dmusic/`: `daemon.log` for the player, `ui.log` for the window.

## Requirements

- [dux-qt-runtime](https://github.com/duxlabs-dev/dux-qt-runtime). Without it, `make` builds it from the submodule into `dmusic`, which needs CMake, Ninja and its [build dependencies](https://github.com/duxlabs-dev/dux-qt-runtime/blob/master/BUILD.md#dependencies).
- Go 1.27 to build.
- [mpv](https://mpv.io) 0.38 or newer, recommended. Without it a built-in player plays the common formats, with no ALAC, WavPack, APE or Musepack, crossfade, speed control, equalizer or several outputs.

Optional, picked up when installed:

| Program | Adds |
|---|---|
| A Secret Service keyring (GNOME Keyring, KeePassXC) | Saved server passwords and sign-in tokens |
| PipeWire with WirePlumber | Several outputs, the equalizer, system volume |
| ffmpeg | Loudness and silence measurement, lyrics timing |
| yt-dlp | YouTube Music tracks YouTube won't stream directly |
| Deno | Lets yt-dlp read YouTube's player |
| [dux-cast](https://github.com/Conava/dux-cast)'s `cast-helper` 0.2.0 or newer | Casting to a Chromecast, and with a newer version to DLNA and Sonos devices |
| Discord desktop client | Rich Presence |
| A CJK font such as Noto Sans CJK | Chinese, Japanese and Korean titles |

## Privacy and online services

Dux Music talks to the servers you add and, for the features below, to a few services. Settings > Privacy turns each one off, or all of them at once. Discord Rich Presence and its album cover are on in a new installation and send nothing before the setup or the notice about online services is confirmed.

| Service | When | What is sent | Why |
|---|---|---|---|
| Your Subsonic or Jellyfin server | While the library exists | Your login and requests; to (Open)Subsonic also the queue of that server's tracks and the position (Sync play queue, on by default) | Browse, stream, sync, scrobble and continue on another device |
| YouTube Music | Once you add it | Requests, with your session when signed in | Library, Home shelves, search, suggestions while typing and streams |
| MusicBrainz, Wikidata, Wikipedia, fanart.tv (with your own key) | Opening an artist | The artist's name | Biography and pictures |
| ListenBrainz, MusicBrainz | Similar artists for suggestions, after the notice about online services is confirmed (on by default) | The artist's MusicBrainz id, or the name to look it up | Suggestions |
| YouTube Music history | When turned on (off by default) | Which parts of which songs were heard, with your session | Plays in your YouTube history |
| Lyrics providers | Playing a track (on by default) | Title, artist and length | Synced lyrics |
| ListenBrainz, Last.fm | Once you connect an account | The tracks you play | Scrobbling |
| Discord (on this device) | While Discord runs (on in a new installation) | The playing track's title, artist and album | Rich Presence |
| MusicBrainz, Cover Art Archive | While Discord runs, for Rich Presence's album cover | Artist and album; YouTube Music tracks use their own public cover instead | The cover on the Discord card |

Passwords and sign-in tokens stay in the system keyring. Sign in to YouTube Music uses a browser window with a temporary profile, so that login survives a logout in the everyday browser. A login shared from a browser ends with a logout there. Only the account's cookies are kept. The [privacy details](docs/PRIVACY.md) list every address and case.

> [!WARNING]
> YouTube Music support uses the same private interface as its web app. Google's terms don't allow other clients, so an account could be restricted. Use it at your own risk.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md).

## License and credits

MIT, see [LICENSE](LICENSE). Dux Music runs on [dux-qt-runtime](https://github.com/duxlabs-dev/dux-qt-runtime) (LGPL-3.0-only, a build of [Quickshell](https://quickshell.org)) and reads tags with [TagLib](https://taglib.org) (LGPL-2.1). The YouTube Music client follows the approach of [Prune](https://github.com/bbedward/prune) (MIT). `make install` puts the license of every dependency in `share/licenses/dux-music/THIRD_PARTY_LICENSES`.
