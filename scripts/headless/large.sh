# headless-timeout: 560
# headless-timing
# headless-loadprobe
# 100,000 tracks written straight into the index: how soon the track list shows and is complete, how long the window
# stops answering while it loads, what a search costs and what the window and daemon hold.
# The load limits (all in 10 s, stall 400 ms) only guard against getting worse. The goals are 3 s and 50 ms.
count=${LARGE_COUNT:-100000}
failed=0
fact() { echo "$1" >>"$W/out/facts.txt"; }
# pss PID: the process's share of memory in MB
pss() { awk '/^Pss:/ { printf "%d", $2 / 1024 }' "/proc/$1/smaps_rollup"; }
window_pid() { hyprctl -j clients | python3 -I -c 'import json, sys; print(next(c["pid"] for c in json.load(sys.stdin) if c["title"] == "Dux Music"))'; }
daemon_pid() {
    local sock
    sock=$(ls "$socket_dir"/dmusic-*.sock | head -1)
    sock=${sock##*dmusic-}
    echo "${sock%.sock}"
}
# median ms of 7 calls of METHOD PARAMS
rpc_ms() {
    python3 -I - "$1" "$2" "$socket_dir" <<'P'
import glob, json, os, socket, sys, time
s = socket.socket(socket.AF_UNIX)
s.connect(sorted(glob.glob(sys.argv[3] + "/dmusic*.sock"))[-1])
f = s.makefile("rwb")
f.readline()
times = []
for n in range(7):
    started = time.monotonic()
    f.write(json.dumps({"id": n + 1, "method": sys.argv[1], "params": json.loads(sys.argv[2])}).encode() + b"\n")
    f.flush()
    while json.loads(f.readline()).get("id") != n + 1:
        pass
    times.append((time.monotonic() - started) * 1000)
print(round(sorted(times)[3]))
P
}

mkdir -p "$W/big"
library=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Big\",\"folders\":[\"$W/big\"]}" | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["id"])')
settle 3
# the daemon rereads nothing it finds in its index, so the rows go in while it is stopped
qs kill -p "$W/tree" >/dev/null
dp quit >/dev/null
sleep 1
python3 -I "$W/scripts/readme_music.py" large "$XDG_DATA_HOME/dmusic/library.db" "$library" "$W/big" "$count" || exit 1
DMUSIC_SHELL_DIR="$W/tree" dmusic-dev status >/dev/null 2>&1
wait_for_daemon
dmusic-dev show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
wait_until "the window" 40 ask route
settle 5
go home
settle 3

window=$(window_pid)
daemon=$(daemon_pid)
total=$((count + 8))
# the window builds the navigation's pages ahead, and the Library one asks for every track
for _ in $(seq 1 600); do
    read -r first all longest over held < <(ask loadState)
    [ "${all:--1}" != -1 ] && [ "${held:-0}" -ge "$total" ] && break
    sleep 0.25
done
fact "loaded $held tracks, $over waits over 50 ms"
within "first rows" "$([ "$first" != -1 ] && echo "$first")" 300
within "all tracks, sorted" "$([ "$all" != -1 ] && echo "$all")" 10000
within "longest wait while loading" "$longest" 400
ui loadStart "$total"
go tracks
settle 2
read -r _ _ longest _ _ < <(ask loadState)
fact "opening Tracks: longest wait $longest ms"
fact "all loaded: window $(pss "$window") MB, daemon $(pss "$daemon") MB"
shot tracks-loaded

fact "page of 500: $(rpc_ms browse.tracks "{\"library\":\"$library\",\"offset\":0,\"limit\":500}") ms"
for query in e am "amber river" cafe 1975 zzzz; do
    within "daemon search '$query'" "$(rpc_ms browse.search "{\"library\":\"$library\",\"query\":\"$query\",\"limit\":50}")" 50
done

# typing into the page's own search, which filters in the window
ui focusSearch
settle 1
ui loadStart "$total"
wtype a
settle 3 200
read -r _ _ longest _ _ < <(ask loadState)
fact "page search, first letter: longest wait $longest ms"
ui loadStart "$total"
for letter in m b e r; do
    wtype "$letter"
    settle 3 200
done
read -r _ _ longest over _ < <(ask loadState)
fact "page search, four more letters: longest wait $longest ms, $over over 50 ms"
shot tracks-search
wtype -k Escape
settle 2
ui loadStart "$total"
go albums
go tracks
settle 2
read -r _ _ longest _ _ < <(ask loadState)
fact "back to the loaded list: longest wait $longest ms"
fact "end: window $(pss "$window") MB, daemon $(pss "$daemon") MB"

save_ui_log
[ "$failed" = 0 ]
