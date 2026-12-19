# dmusic restart: the daemon restarts cleanly on a new socket, the window returns from the same tree with the queue
# and track, and a hidden player restarts without a window. Playback carries on when the player can play, a paused
# player stays paused, and quit leaves no socket. Legs the player can't run (no mpv or sound server) are skipped and noted in facts.txt.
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

dp quit >/dev/null 2>&1
wait_until "the socket to go after quit" 15 no_socket
expect "quit leaves no socket" "$(socket)" ""

[ "$failed" = 0 ]
