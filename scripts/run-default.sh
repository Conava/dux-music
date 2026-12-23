#!/usr/bin/env bash
# make run-default: the dev window as on a first start. The player's own config, data, state and cache dirs start
# empty on every run; the libraries are copied from the real library.db (their passwords stay in the keyring), and
# everything else under the XDG dirs (the shell's colors and settings, fonts, mpv) is the real one, linked in. The
# real player dirs are only read. With --no-libraries (make run-setup) no library.db is copied, so the window opens
# the first-run setup; a server or YouTube Music added there stores its secret in the real keyring, and it stays there.
set -euo pipefail
shopt -s nullglob dotglob
libraries=1
if [ "${1:-}" = --no-libraries ]; then
    libraries=
    shift
fi
binary=$1
shell_dir=$2
root=$3

rm -rf "$root"
for kind in config data state cache; do
    case $kind in
    config) real=${XDG_CONFIG_HOME:-$HOME/.config} ;;
    data) real=${XDG_DATA_HOME:-$HOME/.local/share} ;;
    state) real=${XDG_STATE_HOME:-$HOME/.local/state} ;;
    cache) real=${XDG_CACHE_HOME:-$HOME/.cache} ;;
    esac
    mkdir -p "$root/$kind"
    for entry in "$real"/*; do
        # dplayer is the player's old name: the app would take a link to it for data to move over, and use the real files (legacy)
        case ${entry##*/} in
        dmusic | dplayer) ;; # legacy
        *) ln -s "$entry" "$root/$kind/" ;;
        esac
    done
done
real_data=${XDG_DATA_HOME:-$HOME/.local/share}/dmusic
[ -d "$real_data" ] || real_data=${real_data%/*}/dplayer # legacy
mkdir -p "$root/data/dmusic"
if [ -n "$libraries" ]; then
    for f in "$real_data"/library.db "$real_data"/library.db-wal "$real_data"/library.db-shm; do
        if [ -e "$f" ]; then cp "$f" "$root/data/dmusic/"; fi
    done
fi

# the copied library.db would otherwise mark the start as a used install, without the default download rule
DMUSIC_NEW_INSTALL=1 XDG_CONFIG_HOME=$root/config XDG_DATA_HOME=$root/data XDG_STATE_HOME=$root/state XDG_CACHE_HOME=$root/cache \
    exec "$binary" show -c "$shell_dir"
