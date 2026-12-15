# Home shelves: Random albums takes in albums a scan adds, and crossing the compact width (where the header's search
# field gives way to a button and Home shows its own search box) or changing an unrelated layout setting leaves the
# shelves as they are (Random albums keeps its order). A new layout's Home runs in the default order. With YTM=1 it also restarts the window with a YouTube Music
# library present and fails when the setup card draws at any moment of the start. Fails when either breaks.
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
expect "a new layout's Home order" "$(ask homeShelves | tr -d '\n')" "search continue favoriteTracks serviceShelf:new-from-artists recentlyAdded serviceShelf:mixes recentlyPlayed mostPlayed serviceShelf:discover playlists randomAlbums"
expect "one album before the scan" "$(shelf randomAlbums | cut -d' ' -f3)" 1

# with no library offering them, the three default service shelves show as one setup card; its X removes all three,
# Undo brings them back
services() { ask shelves | grep -c "^serviceShelf${1:+ $1}"; }
undo_shown() { [ -n "$(ask namedAll Undo)" ]; }
expect "one setup card for the service shelves" "$(services shown)" 1
check "the setup card shows" test -n "$(ask rect serviceSetupCard)"
shot setup-card
resize 700 900
shot setup-card-compact
resize 1600 1000
clickrect serviceSetupRemove
settle 1
expect "the X removes the three service shelves" "$(services)" 0
wait_until "the Undo toast" 5 undo_shown
clicknamed Undo
settle 1
expect "Undo brings the three back" "$(services)" 3
expect "and one setup card" "$(services shown)" 1

for i in $(seq -w 1 40); do
    mkdir -p "$W/music/Artist $i/Album $i"
    silence "Song $i" "Artist $i" "Album $i" "$W/music/Artist $i/Album $i/1.flac"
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
expect "random albums after the scan" "$(shelf randomAlbums | cut -d' ' -f3)" 41
shot scanned

random=$(shelf randomAlbums)
state=$(shelf search | cut -d' ' -f2)
expect "wide: home hides its search field" "${state:-hidden}" hidden
check "wide: the header has the search field" test -n "$(ask rect headerSearchField)"
resize 700 900
expect "compact: home shows its search field" "$(shelf search | cut -d' ' -f2)" shown
check "compact: the header has the search button" test -n "$(ask rect headerSearchButton)"
check "compact: the header has no search field" test -z "$(ask rect headerSearchField)"
expect "compact: random albums kept its order" "$(shelf randomAlbums)" "$random"
shot compact
resize 1600 1000
state=$(shelf search | cut -d' ' -f2)
expect "wide again: home hides its search field" "${state:-hidden}" hidden
check "wide again: the header has no search button" test -z "$(ask rect headerSearchButton)"
expect "wide again: random albums kept its order" "$(shelf randomAlbums)" "$random"
ui pageOptions tracks '{"lines":["format"]}'
settle 1
expect "another page's options: random albums kept its order" "$(shelf randomAlbums)" "$random"

# a reload that keeps the album count (one removed, one added) still shows the new album
gone=$(ask albumId "Album 01" | tr -d '\n')
rm -rf "$W/music/Artist 01"
mkdir -p "$W/music/Artist 99/Album 99"
silence "Song 99" "Artist 99" "Album 99" "$W/music/Artist 99/Album 99/1.flac"
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Album 99" | tr -d '\n')" ] && break
    sleep 0.2
done
sleep 3
new=$(ask albumId "Album 99" | tr -d '\n')
expect "random albums count after swapping an album" "$(shelf randomAlbums | cut -d' ' -f3)" 41
case "$(shelf randomAlbums)" in *"$new"*) fact "ok   random albums has the new album" ;; *) fail "random albums lacks the new album" ;; esac
case "$(shelf randomAlbums)" in *"$gone"*) fail "random albums still has the removed album" ;; *) fact "ok   random albums dropped the removed album" ;; esac

# a user signed in to YouTube Music never sees the setup card, not even before the daemon's library list arrives
if [ -n "${YTM:-}" ]; then
    jsonq() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))' "$1"; }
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

# a shelf arrow lands at once with reduce motion on, and glides with it off
ui surface home '{"zones":{"shelves":[{"id":"recentlyAdded","type":"recentlyAdded","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"s"}}]}}'
settle 1.5
go home
for rm in false true; do
    ui reduceMotion $rm
    settle 0.5 150
    for _ in 1 2 3 4 5 6 7 8; do
        read -r _ _ _ _ prev <<<"$(ask rect shelfPrev)"
        [ "$prev" = true ] || break
        clickrect shelfPrev
        settle 1
    done
    clickrect shelfNext
    sleep 0.1
    now=$(ask carouselX)
    sleep 1.5
    settled=$(ask carouselX)
    fact "reduce motion $rm: carouselX right after the click $now, settled $settled"
    if [ "$rm" = true ]; then
        [ "${settled%.*}" -gt 0 ] && expect "reduce motion: the arrow lands at once" "$now" "$settled" || fail "reduce motion: the arrow did not move the row"
    fi
done
ui reduceMotion false

[ "$failed" = 0 ]
