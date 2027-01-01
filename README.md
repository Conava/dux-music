# Dux Music _(dmusic)_

![Dux Music showing recently played albums and the current track](docs/screenshots/home.png)

[![GitHub release](https://img.shields.io/github/v/release/duxlabs-dev/dux-music?style=for-the-badge&labelColor=101418&color=9ccbfb)](https://github.com/duxlabs-dev/dux-music/releases)
[![AUR version](https://img.shields.io/aur/version/dux-music?style=for-the-badge&labelColor=101418&color=9ccbfb&label=AUR)](https://aur.archlinux.org/packages/dux-music)
[![CI](https://img.shields.io/github/actions/workflow/status/duxlabs-dev/dux-music/ci.yml?style=for-the-badge&labelColor=101418&branch=master&label=CI)](https://github.com/duxlabs-dev/dux-music/actions/workflows/ci.yml)
[![MIT license](https://img.shields.io/github/license/duxlabs-dev/dux-music?style=for-the-badge&labelColor=101418&color=b9c8da)](LICENSE)

Local files, Subsonic, Jellyfin and YouTube Music in one music player.

Queue an album from Navidrome, a song from YouTube Music and whatever's in your Music folder. If you already have a copy of a song on disk, Dux Music plays that one first.

`dmusic` picks up your colors from DMS if it's running. It works fine on its own too.

## Install

Install [the package for your distro](https://duxlabs.dev/docs/dmusic/installation) or grab a [release](https://github.com/duxlabs-dev/dux-music/releases). To build from source and install just for your user, run

```sh
git clone --recurse-submodules https://github.com/duxlabs-dev/dux-music.git
cd dux-music
make
make install PREFIX="$HOME/.local"
```

### Dependencies

We recommend mpv 0.38 or newer for playback. If you don't have mpv, the built-in player handles common formats. A Secret Service keyring lets you save server logins.

### Requirements

Building from source needs Go 1.27.5 or newer and GNU Make (`gmake` on FreeBSD). If [dux-qt-runtime](https://github.com/duxlabs-dev/dux-qt-runtime) isn't installed, `make` builds it too. You'll need its [build dependencies](https://github.com/duxlabs-dev/dux-qt-runtime/blob/master/BUILD.md#dependencies) in that case.

## Usage

### CLI

```sh
dmusic
```

Add a folder or a server, put something on and close the window. Playback keeps going. You can bind any of these in your compositor.

```sh
dmusic toggle
dmusic next
dmusic mini
dmusic sleep 30
```

`dmusic quit` stops the player. See the [full feature list](docs/FEATURES.md), [queue](docs/screenshots/now-playing.png) and [playlist view](docs/screenshots/playlist.png).

## Privacy and online services

Settings → Privacy lets you turn off lookups for lyrics, artwork and recommendations. The filter for known AI songs downloads its list separately. See [what gets sent where](docs/PRIVACY.md).

YouTube Music support uses the web app's private interface. Using it can put your account at risk.

## Credits

Dux Music reads tags with TagLib. `make install` includes third-party licenses in `share/licenses/dux-music/THIRD_PARTY_LICENSES`.

## Contributing

Questions go in [Discussions](https://github.com/duxlabs-dev/dux-music/discussions). PRs are welcome. Discuss larger changes first, run `make check` and write the PR yourself. See [CONTRIBUTING.md](CONTRIBUTING.md).

## License

[MIT](LICENSE)

Copyright © 2027 Dux Labs<br>
Copyright © 2026–2027 Marlon Kranz
