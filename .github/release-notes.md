Dux Music is in public beta. Expect rough edges, and please [report them](https://github.com/duxlabs-dev/dux-music/issues).

## Good to know

- YouTube Music support uses the same private interface as its web app. Google's terms don't allow other clients, so an account could be restricted.
- Casting needs [cast-helper](https://github.com/Conava/cast-helper) 0.5.0 or newer. DLNA and Sonos are new and have only been tested with simulated devices so far.
- After replacing an installed build, `dmusic restart` switches the running player to the new one.

## Downloads

- `dux-music-<version>.tar.gz` is the source with submodules and Go modules, and builds offline.
- `dmusic-<version>-x86_64.tar.gz` and `dmusic-<version>-aarch64.tar.gz` are prebuilt `usr/` trees. They need [dux-qt-runtime](https://github.com/duxlabs-dev/dux-qt-runtime) installed, and without it the window doesn't open. [mpv](https://mpv.io) is recommended.
- `SHA256SUMS` holds the checksums.
