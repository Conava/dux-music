# dmusic restart: the daemon restarts cleanly on a new socket, the window returns from the same tree with the queue
# and track, and a hidden player restarts without a window. Playback carries on when the player can play, a paused
# player stays paused, and quit leaves no socket. Legs the player can't run (no mpv or sound server) are skipped and noted in facts.txt.
# With YTM=1 also a paused track whose stream takes 2 s to look up, with the equalizer on: that starts a new mpv while the lookup runs.
failed=0
expect() {
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $3" >>"$W/out/facts.txt"
    else
        echo "FAIL $1: wanted '$3', got '$2'" | tee -a "$W/out/facts.txt"
        failed=1
    fi
}
skip() { echo "skip $1: $2" | tee -a "$W/out/facts.txt"; }
status() { rpc player.status '{}' | python3 -I -c 'import json, sys; r = json.load(sys.stdin)["result"]; print((r.get("track") or {}).get("title", "") if sys.argv[1] == "title" else r.get(sys.argv[1], ""))' "$1"; }
window() { rpc ui.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["running"])'; }
socket() { ls "$XDG_RUNTIME_DIR"/dmusic-*.sock 2>/dev/null | head -1; }
is_state() { [ "$(status state)" = "$1" ]; }
no_window() { [ "$(window)" = False ]; }
no_socket() { [ -z "$(socket)" ]; }
# either it plays or the player reports why it can't
answered() { is_state playing || [ -n "$(status error)" ]; }
queue() { echo "$(status index)/$(status length) $(status title)"; }

dp play "$W/music" >/dev/null 2>&1
wait_until "the play to start or fail" 10 answered
can_play=0
is_state playing && can_play=1
[ "$can_play" = 1 ] || skip "playback" "the player can't play here ($(status backend): $(status error))"
dp next >/dev/null 2>&1
settle 1
queue=$(queue)
title=$(status title)
expect "a track to restart with" "${title:+yes}" "yes"
old=$(socket)

dp restart >"$W/out/restart.log" 2>&1
expect "restart exits cleanly" "$?" "0"
[ -n "$(socket)" ] && [ "$(socket)" != "$old" ] && new=new || new=same
expect "a new daemon serves the socket" "$new" "new"
wait_for "the window's headless IPC target after the restart" 30 ask route
settle 2
expect "the window is back" "$(window)" "True"
expect "the queue and track survive" "$(queue)" "$queue"
if [ "$can_play" = 1 ]; then
    wait_until "playback after the restart" 10 is_state playing
    expect "playback carries on" "$(status state)" "playing"
fi
shot restarted

[ "$can_play" = 1 ] && dp pause >/dev/null
qs kill -p "$W/tree" >/dev/null
wait_until "the window to close" 10 no_window
old=$(socket)
dp restart >>"$W/out/restart.log" 2>&1
expect "a hidden player restarts cleanly" "$?" "0"
[ -n "$(socket)" ] && [ "$(socket)" != "$old" ] && new=new || new=same
expect "a hidden player restarts too" "$new" "new"
# Nothing to wait on; a window would already be up by now.
sleep 2
expect "no window when none was open" "$(window)" "False"
expect "the queue and track survive a hidden restart" "$(queue)" "$queue"
[ "$can_play" = 1 ] && expect "paused stays paused" "$(status state)" "paused"

if [ -z "${YTM:-}" ]; then
    skip "a slow stream with the equalizer" "needs YTM=1"
else
    result() { python3 -I -c 'import json, sys; d = json.load(sys.stdin).get("result"); print(eval(sys.argv[1]))' "$1"; }
    synced() { [ "$(rpc libraries.list '{}' | result '[l.get("synced") for l in d if l["kind"] == "ytmusic"]')" = "[True]" ]; }
    ready() { [ "$(status loading)" != True ] && is_state "$1"; }
    equalizer() { [ "$(rpc devices.list '{}' | result 'd["equalizer"]')" = "$1" ]; }
    # the equalizer runs in PipeWire; the built-in player has the private one already
    want=needsMpv
    [ "${DMUSIC_BACKEND:-}" = builtin ] || { want=on; . "$(dirname "$LIB")/audio.sh"; }
    ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | result 'd["ticket"]')
    library=$(rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" | result 'd["id"]')
    wait_until "the first sync" 60 synced
    rpc settings.set '{"equalizer":{"enabled":true}}' >/dev/null
    dp restart >>"$W/out/restart.log" 2>&1
    wait_until "the equalizer" 20 equalizer "$want"
    rpc player.play "{\"album\":\"$library:MPREb_headlessFirstLight\"}" >/dev/null
    wait_until "the stream to play" 30 ready playing
    rpc player.seek '{"position":5}' >/dev/null
    sleep 1.5
    dp pause >/dev/null
    echo 2000 >"$W/ytm/slow"
    dp restart >>"$W/out/restart.log" 2>&1
    wait_until "the equalizer after the restart" 20 equalizer "$want"
    loaded() { [ "$(status loading)" != True ]; }
    wait_until "the slow stream" 20 loaded
    rm -f "$W/ytm/slow"
    sleep 1
    second() { printf '%.1f' "$(status position)"; }
    at=$(second)
    sleep 2
    expect "a slow stream stays paused with the equalizer on" "$(status state)" "paused"
    expect "it doesn't move" "$(second)" "$at"
    expect "it is where it was paused" "$(python3 -I -c 'import sys; print(5 <= float(sys.argv[1]) <= 8)' "$at")" "True"
    dp resume >/dev/null
    wait_until "the slow stream to play on" 20 ready playing
fi

dp quit >/dev/null 2>&1
wait_until "the socket to go after quit" 15 no_socket
expect "quit leaves no socket" "$(socket)" ""

[ "$failed" = 0 ]
