# headless-timeout: 600
# Home shelves: Random albums takes in albums a scan adds, and crossing the compact width (where the header's search
# field gives way to a button and Home shows its own search box) or changing an unrelated layout setting leaves the
# shelves as they are (Random albums keeps its order). A new layout's Home runs in the default order. With YTM=1 it also restarts the window with a YouTube Music
# library present and fails when the setup card draws at any moment of the start. The default shelves keep their looks
# (Recently added and Recently played as lists in columns, Most played ranked in columns of five, one column on a narrow
# window), and a lead tile has its two rows of small tiles beside it with 41, 3, 2 and 1 items, also on a narrow window.
# Fails when either breaks.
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

# Most played and Recently played from seeded plays: ten tracks of ten albums, the first heard 12 times, the next 11, ...
python3 -I - "$XDG_DATA_HOME/dplayer/history.db" "$(rpc browse.tracks "{\"library\":\"$library\",\"limit\":10,\"sort\":\"title\"}" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d); print(json.dumps(d["tracks"]))')" <<'P'
import json, sqlite3, sys, time
db = sqlite3.connect(sys.argv[1], timeout=10)
now = int(time.time())
for i, t in enumerate(json.loads(sys.argv[2])):
    for n in range(12 - i):
        db.execute("INSERT INTO plays VALUES (?, ?, ?, ?, ?)", (t["library"], t["id"], t.get("albumId", ""), now - i * 3600 - n * 60, json.dumps(t)))
db.commit()
P
ui refreshStats
rows() { ask shelfBoxes "$1" | tail -n +2; }
look_of() { ask shelfBoxes "$1" | head -1 | cut -d' ' -f3; }
distinct() { sort -un | wc -l | tr -d ' '; }
many() { [ "$(rows "$1" | wc -l)" -ge "$2" ]; }
wait_until "Most played to show the seeded plays" 20 many mostPlayed 10
wait_until "Recently played to show the seeded plays" 20 many recentlyPlayed 6
settle 1

# list in columns: three rows in each column the width allows
for type in recentlyAdded recentlyPlayed; do
    expect "$type: a list" "$(look_of $type)" list
    columns=$(rows $type | awk '{print $2}' | distinct)
    expect "$type: three rows in a column" "$(rows $type | awk '{print $3}' | distinct)" 3
    expect "$type: as many rows as the columns hold" "$(rows $type | wc -l)" $((columns * 3))
    check "$type: columns on a wide window" test "$columns" -ge 2
done
shot default-shelves-wide

# ranked: the order runs down the first column, then the second; the count ends the row
expect "most played: ranked" "$(look_of mostPlayed)" ranked
expect "most played: two columns of five" "$(rows mostPlayed | wc -l)" 10
rank() { rows mostPlayed | awk -v r="$1" '$7 == r'; }
read -r _ x1 y1 _ <<<"$(rank 1)"
read -r _ x5 y5 _ <<<"$(rank 5)"
read -r _ x6 y6 _ <<<"$(rank 6)"
expect "most played: rank 5 is in rank 1's column" "$x5" "$x1"
check "most played: rank 5 is below rank 1" test "$y5" -gt "$y1"
check "most played: rank 6 starts the second column" test "$x6" -gt "$x1"
expect "most played: rank 6 is level with rank 1" "$y6" "$y1"
expect "most played: the first rank's plays" "$(rank 1 | awk '{print $8}')" 12_plays
expect "most played: the tenth rank's plays" "$(rank 10 | awk '{print $8}')" 3_plays

look light m3e
settle 1
shot default-shelves-light
look dark m3e
# right to left: the first column and the lead tile are on the right
ui pref language '"ar"'
settle 2
read -r _ x1 _ <<<"$(rank 1)"
read -r _ x6 _ <<<"$(rank 6)"
check "rtl: the ranked list starts at the right" test "$x1" -gt "$x6"
shot default-shelves-rtl
ui pref language '""'
settle 2

# the count stays put when the row's buttons appear on hover; close-ups of the ranked rows, plain and hovered
crop() { # NAME: the band of Most played's rows
    read -r px py <<<"$(ask shelfRowPoint mostPlayed 2)"
    read -r wx wy <<<"$(winat)"
    magick "$W/out/$1.png" -crop "1450x330+$((wx + 110))+$((wy + py - 170))" +repage "$W/out/$1.png"
}
ui surface home '{"zones":{"shelves":[{"id":"mostplayed","type":"mostPlayed","hidden":false,"placement":"auto","options":{"layout":"ranked","size":"m"}}]}}'
settle 1.5
go home
wait_until "the ranked rows" 10 many mostPlayed 10
settle 1
read -r px py <<<"$(ask shelfRowPoint mostPlayed 2)"
read -r wx wy <<<"$(winat)"
fact "ranked row 2 at window point $px $py, window at $wx $wy"
before=$(rank 2 | awk '{print $2, $3, $4}')
shot ranked-plain
crop ranked-plain
pointer m "$((wx + px))" "$((wy + py))"
settle 1
shot ranked-hover
crop ranked-hover
expect "most played: hover leaves the row where it was" "$(rank 2 | awk '{print $2, $3, $4}')" "$before"
pointer m 5 5
resize 700 900
shot ranked-narrow
ui pref language '"ar"'
settle 2
shot ranked-narrow-rtl
ui pref language '""'
settle 2
resize 1600 1000
ui resetSurface home
settle 1.5
go home

resize 700 900
wait_until "the narrow shelves" 10 many mostPlayed 5
settle 1
expect "narrow: most played in one column of five" "$(rows mostPlayed | wc -l) $(rows mostPlayed | awk '{print $2}' | distinct)" "5 1"
expect "narrow: recently added in one column of three" "$(rows recentlyAdded | wc -l) $(rows recentlyAdded | awk '{print $2}' | distinct)" "3 1"
shot default-shelves-narrow
resize 1600 1000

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

# a lead tile: the first item large, the rest in two rows of small tiles beside it, as one scrolling shelf
lead() { # TYPE SOURCE
    ui surface home "{\"zones\":{\"shelves\":[{\"id\":\"lead\",\"type\":\"$1\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"source\":\"$2\",\"layout\":\"lead\",\"size\":\"m\"}}]}}"
    settle 1.5
    go home
    wait_until "the $1 shelf's tiles" 10 many "$1" 1
    settle 1
}
tiles() { rows "$1" | awk '$1 == "MediaTile"'; }
lead recentlyAdded ""
expect "lead: the layout" "$(look_of recentlyAdded)" lead
read -r _ lx ly lw lh _ <<<"$(tiles recentlyAdded | head -1)"
smalls=$(tiles recentlyAdded | tail -n +2)
expect "lead: two rows of small tiles" "$(echo "$smalls" | awk '{print $3}' | distinct)" 2
read -r _ sx sy sw sh _ <<<"$(echo "$smalls" | head -1)"
check "lead: the small tiles are beside the lead" test "$sx" -ge "$((lx + lw))"
check "lead: the lead is larger than a small tile" test "$lw" -gt "$((sw + 40))"
bottom=$(echo "$smalls" | awk '{b = $3 + $5; if (b > m) m = b} END {print m}')
check "lead: the lead is as tall as the two rows" test "$((bottom - ly - lh))" -le 2
shot lead-wide
ui pref language '"ar"'
settle 2
read -r _ lx _ lw _ _ <<<"$(tiles recentlyAdded | head -1)"
read -r _ sx _ sw _ _ <<<"$(tiles recentlyAdded | sed -n 2p)"
check "rtl: the lead tile is right of the small tiles" test "$lx" -gt "$sx"
shot lead-rtl
ui pref language '""'
settle 2
resize 700 900
settle 1
read -r _ lx ly lw lh _ <<<"$(tiles recentlyAdded | head -1)"
read -r _ sx sy sw sh _ <<<"$(tiles recentlyAdded | sed -n 2p)"
read -r shelfw _ <<<"$(ask shelfBoxes recentlyAdded | head -1)"
check "narrow lead: a column of small tiles shows beside it" test "$((sx + sw))" -le "$shelfw"
check "narrow lead: the lead keeps most of the width" test "$lw" -gt "$((sw + 40))"
shot lead-narrow
resize 1600 1000

# one, two and three items of a genre
for n in 1 2 3; do
    for i in $(seq 1 $n); do
        mkdir -p "$W/music/Few $n/Few $n.$i"
        ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 1 -metadata title="Few $n.$i" -metadata artist="Few $n" -metadata album="Few $n.$i" -metadata genre="Rare$n" -metadata track=1 "$W/music/Few $n/Few $n.$i/1.flac"
    done
done
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Few 3.3" | tr -d '\n')" ] && break
    sleep 0.2
done
for n in 1 2 3; do
    lead genre "Rare$n"
    expect "lead with $n item(s): its tiles" "$(tiles genre | wc -l)" "$n"
    if [ "$n" -gt 1 ]; then
        read -r _ lx _ lw _ _ <<<"$(tiles genre | head -1)"
        read -r _ sx _ <<<"$(tiles genre | sed -n 2p)"
        check "lead with $n items: the next tile follows the lead" test "$sx" -ge "$((lx + lw))"
    fi
    shot "lead-$n"
done


[ "$failed" = 0 ]
