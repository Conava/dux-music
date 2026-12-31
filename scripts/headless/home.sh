# Home shelves: the default order, the service setup card's remove and Undo, Recently added after a scan, Most played
# from seeded plays, and a rescan that swaps one album for another. With YTM=1 also no setup card for a signed-in
# YouTube Music user, before or after the library list arrives.
failed=0
fact() {
    echo "$1" >>"$W/out/facts.txt"
}
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() {
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted $3, got $2"; fi
}
# check NAME COMMAND...: ok when the command succeeds
check() {
    local name=$1
    shift
    if "$@"; then fact "ok   $name"; else fail "$name"; fi
}
silence() { ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 1 -metadata title="$1" -metadata artist="$2" -metadata album="$3" -metadata track=1 "$4"; }
shelf() { ask shelves | grep "^$1 " | head -1; }
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 2
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1600 1000
go home
expect "a new layout's Home order" "$(ask homeShelves | tr -d '\n')" "search continue serviceShelf:feed favoriteTracks recentlyAdded suggested:newReleases mostPlayed serviceShelf:mixes playlists suggested:discover"

# with no library offering it, the default service shelf shows as a setup card; its X removes it, Undo brings it back
services() { ask shelves | grep -c "^serviceShelf${1:+ $1}"; }
undo_shown() { [ -n "$(ask namedAll Undo)" ]; }
expect "one setup card for the service shelves" "$(services shown)" 1
check "the setup card shows" test -n "$(ask rect serviceSetupCard)"
shot setup-card
clickrect serviceSetupRemove
settle 1
expect "the X removes the service shelves" "$(services)" 0
wait_until "the Undo toast" 5 undo_shown
clicknamed Undo
settle 1
expect "Undo brings it back" "$(services)" 2
expect "and its setup card" "$(services shown)" 1

for i in $(seq -w 1 40); do
    mkdir -p "$W/music/Artist $i/Album $i"
    silence "Song $i and a title much too long for the little room it used to get" "Artist $i" "Album $i" "$W/music/Artist $i/Album $i/1.flac"
done
library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)[0]["id"] if isinstance(d, dict) else d[0]["id"])')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
scanned=0
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Album 40" | tr -d '\n')" ] && scanned=1 && break
    sleep 0.2
done
[ "$scanned" = 0 ] && fail "the scan did not finish in 30 s"
sleep 3
expect "recently added after the scan" "$(shelf recentlyAdded | cut -d' ' -f3)" 41
shot scanned

# Most played from seeded plays: ten tracks of ten albums, the first heard 12 times, the next 11, ...
rpc browse.tracks "{\"library\":\"$library\",\"limit\":10,\"sort\":\"title\"}" | python3 -I -c '
import json, sys, time
d = json.load(sys.stdin)
now = int(time.time())
print(json.dumps([[now - i * 3600 - n * 60, t] for i, t in enumerate(d.get("result", d)["tracks"]) for n in range(12 - i)]))' | seed_plays
ui refreshStats
rows() { ask shelfBoxes "$1" | tail -n +2; }
many() { [ "$(rows "$1" | wc -l)" -ge "$2" ]; }
wait_until "Most played to show the seeded plays" 20 many mostPlayed 10
settle 1

shot default-shelves

# a reload that keeps the album count (one removed, one added) still shows the new album
# songid TITLE_START: the id of the first library's track of that title, as the shelves list it
songid() {
    rpc browse.tracks "{\"library\":\"$library\",\"limit\":1000}" | python3 -I -c 'import json, sys
d = json.load(sys.stdin)
print(next(t["id"] for t in d.get("result", d)["tracks"] if t["title"].startswith(sys.argv[1])))' "$1"
}
gone=$(songid "Song 01 ")
rm -rf "$W/music/Artist 01"
mkdir -p "$W/music/Artist 99/Album 99"
silence "Song 99" "Artist 99" "Album 99" "$W/music/Artist 99/Album 99/1.flac"
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Album 99" | tr -d '\n')" ] && break
    sleep 0.2
done
sleep 3
new=$(songid "Song 99")
expect "recently added count after swapping an album" "$(shelf recentlyAdded | cut -d' ' -f3)" 41
case "$(shelf recentlyAdded)" in *"$new"*) fact "ok   recently added has the new song" ;; *) fail "recently added lacks the new song" ;; esac
case "$(shelf recentlyAdded)" in *"$gone"*) fail "recently added still has the removed song" ;; *) fact "ok   recently added dropped the removed song" ;; esac

# a user signed in to YouTube Music never sees the setup card, not even before the daemon's library list arrives
if [ -n "${YTM:-}" ]; then
    jsonq() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))' "$1"; }
    # a bigger account, so every look of a service shelf fills its reserved room
    touch "$W/ytm/more"
    ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
    rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
    has_ytm() { [ "$(rpc libraries.list '{}' | jsonq 'any(l["kind"] == "ytmusic" for l in d)')" = True ]; }
    wait_until "the YouTube Music library to be added" 30 has_ytm
    # the start before the list arrives: nothing is served yet, and the card waits for the list
    go home
    settle 1
    ask forgetLibraries
    settle 1
    check "no setup card before the library list arrives" test -z "$(ask rect serviceSetupCard)"
    ask reloadLibraries
    settle 1
    check "no setup card once the list shows YouTube Music" test -z "$(ask rect serviceSetupCard)"
    shot signed-in-start

fi

[ "$failed" = 0 ]
