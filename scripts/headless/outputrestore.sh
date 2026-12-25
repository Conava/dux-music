# headless-timeout: 180
# Once a mixer has moved the app's stream, WirePlumber remembers that output for the app. A new stream of ours must
# still play on the default output and follow it: built-in player, then mpv, then mpv through the equalizer.
# Run as DMUSIC_BACKEND=builtin make headless SCENARIO=scripts/headless/outputrestore.sh
node_id() { pw-cli ls Node | awk -v n="\"$1\"" '/^\s*id /{gsub(",","",$2); id=$2} $1 == "node.name" && $3 == n {print id; exit}'; }
# linked NODE: the sink NODE plays into
linked() { pw-link -l | awk -v n="$1:" 'index($0, n) == 1 {getline; print $2; exit}' | cut -d: -f1; }
is_linked() { [ "$(linked "$1")" = "$2" ]; }
default_sink() { wpctl set-default "$(node_id "$1")"; }
# mixer_move NODE SINK: what a mixer does to move a running stream
mixer_move() {
    pw-metadata "$(node_id "$1")" target.object "$(pw-cli info "$(node_id "$2")" | sed -n 's/.*object.serial = "\([0-9]*\)".*/\1/p')" Spa:Id >/dev/null
    wait_until "$1 to be moved to $2" 10 is_linked "$1" "$2"
}
daemon_gone() { ! ls "$socket_dir"/dmusic*.sock >/dev/null 2>&1; }
# new_daemon BACKEND: a daemon with a new player, playing
new_daemon() {
    dp quit >/dev/null
    wait_until "the daemon to quit" 20 daemon_gone
    DMUSIC_BACKEND=$1 DMUSIC_SHELL_DIR="$W/tree" dmusic-dev status >/dev/null 2>&1
    wait_for_daemon || { echo "FAIL the daemon did not come back"; exit 1; }
    dp play "$W/music" >/dev/null
}
# follows WHAT NODE: NODE, remembered on headless_c, plays on the default and follows it
follows() {
    wait_until "$1 to be linked" 20 sh -c "pw-link -l | grep -q '^$2:'"
    sleep 1
    echo "$1: default headless_b, plays on $(linked "$2")"
    is_linked "$2" headless_b || { echo "FAIL $1 is not on the default output"; failed=1; }
    default_sink headless_a
    sleep 1
    echo "$1: default headless_a, plays on $(linked "$2")"
    is_linked "$2" headless_a || { echo "FAIL $1 does not follow the default output"; failed=1; }
}
# leg WHAT BACKEND NODE
leg() {
    default_sink headless_a
    wait_until "$1 to play on headless_a or where it was left" 20 sh -c "pw-link -l | grep -q '^$3:'"
    mixer_move "$3" headless_c
    default_sink headless_b
    new_daemon "$2"
    follows "$1" "$3"
}
failed=0

default_sink headless_a
dp play "$W/music" >/dev/null
leg "built-in player" builtin dmusic

# mpv on the private sound server instead of the run's silent output
printf '#!/bin/sh\nexec /usr/bin/mpv --ao=pipewire "$@"\n' >"$W/bin/mpv"
new_daemon mpv
sleep 1
pw-cli info "$(node_id dmusic)" | grep -q pipewire-pulse && { echo "FAIL mpv is not the player"; exit 1; }
leg mpv mpv dmusic

default_sink headless_a
rpc settings.set '{"equalizer":{"enabled":true}}' >/dev/null
leg equalizer mpv dmusic_eq.play

[ "$failed" = 0 ] || exit 1
echo "ok: outputrestore"
