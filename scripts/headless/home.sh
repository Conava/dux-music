# headless-timeout: 600
# Home shelves: crossing the compact width (where the header has no
# search field and Home shows its own search box, never with the top bar) or changing an unrelated layout setting
# leaves the shelves as they are. A new layout's Home runs in the default order. With YTM=1 it also restarts the window with a YouTube Music
# library present and fails when the setup card draws at any moment of the start. The default shelves keep their looks
# (Recently added and Recently played as lists in columns, Most played ranked in columns of five, one column on a narrow
# window), and a lead tile has its two rows of small tiles beside it with 41, 3, 2 and 1 items, also on a narrow window.
# The page top stays in place when Home scrolls, History's Statistics button opens the statistics and the Playlists
# title opens Library on its Playlists tab. A failed Recently added request hides the shelf and its page offers Try
# again. Fails when either breaks.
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
# facts_digits_are N: the digits of the Continue card's facts line are N
facts_digits_are() { [ "$(ask objectText continueFacts | tr -dc '0-9')" = "$1" ]; }
shelf() { ask shelves | grep "^$1 " | head -1; }
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 2
}

window_gone() { ! ask route; }
no_socket() { [ -z "$(ls "$XDG_RUNTIME_DIR"/dmusic*.sock 2>/dev/null)" ]; }
# the daemon and the window start again: nothing is cached anywhere but in the files
start_again() {
    settle 3 300
    dp quit >/dev/null 2>&1
    wait_until "the window to quit" 20 window_gone
    wait_until "the daemon to quit" 20 no_socket
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_for_daemon
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    settle 2
}
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1600 1000
go home
expect "a new layout's Home order" "$(ask homeShelves | tr -d '\n')" "search continue favoriteTracks recentlyAdded suggested:newReleases mostPlayed serviceShelf:mixes playlists suggested:discover"

# with no library offering it, the default service shelf shows as a setup card; its X removes it, Undo brings it back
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
expect "the X removes the service shelf" "$(services)" 0
wait_until "the Undo toast" 5 undo_shown
clicknamed Undo
settle 1
expect "Undo brings it back" "$(services)" 1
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

state=$(shelf search | cut -d' ' -f2)
expect "wide: home hides its search field" "${state:-hidden}" hidden
check "wide: the header has the search field" test -n "$(ask rect headerSearchField)"
resize 700 900
expect "compact: home shows its search field" "$(shelf search | cut -d' ' -f2)" shown
check "compact: the header has no search field" test -z "$(ask rect headerSearchField)"
expect "compact: Search is an entry" "$(ask navEntries | tr ' ' '\n' | grep -cx page:search)" 1
shot compact
resize 1600 1000
state=$(shelf search | cut -d' ' -f2)
expect "wide again: home hides its search field" "${state:-hidden}" hidden
# the top bar has Search as an entry, so Home never shows the field, narrow or wide
ui navStyle bar
ui pref navBarPosition '"top"'
settle 1.5
resize 700 900
expect "top bar, compact: home shows no search field" "$(shelf search | cut -d' ' -f2)" hidden
shot compact-top-bar
resize 1600 1000
expect "top bar, wide: home shows no search field" "$(shelf search | cut -d' ' -f2)" hidden
ui navStyle auto
ui pref navBarPosition '"bottom"'
settle 1.5
ui pageOptions tracks '{"lines":["format"]}'
settle 1

# Most played from seeded plays: ten tracks of ten albums, the first heard 12 times, the next 11, ...
rpc browse.tracks "{\"library\":\"$library\",\"limit\":10,\"sort\":\"title\"}" | python3 -I -c '
import json, sys, time
d = json.load(sys.stdin)
now = int(time.time())
print(json.dumps([[now - i * 3600 - n * 60, t] for i, t in enumerate(d.get("result", d)["tracks"]) for n in range(12 - i)]))' | seed_plays
ui refreshStats
rows() { ask shelfBoxes "$1" | tail -n +2; }
look_of() { ask shelfBoxes "$1" | head -1 | cut -d' ' -f3; }
distinct() { sort -un | wc -l | tr -d ' '; }
many() { [ "$(rows "$1" | wc -l)" -ge "$2" ]; }
wait_until "Most played to show the seeded plays" 20 many mostPlayed 10
settle 1

# list in columns: three rows in each column the width allows
for type in recentlyAdded; do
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

look light
settle 1
shot default-shelves-light
look dark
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

# a 760 px column with long titles, a second library for the badge: the title gets at least half the row, and the
# hover buttons take no width
mkdir -p "$W/second"
silence "Another one" "Second Artist" "Second Album" "$W/second/1.flac"
second=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Second\",\"folders\":[\"$W/second\"]}" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)["id"])')
resize 916 900
settle 1.5
title_of() { rows mostPlayed | awk -v r="$1" '$7 == r {print $9}'; }
width_of() { rows mostPlayed | awk -v r="$1" '$7 == r {print $4}'; }
expect "760 px column: one column" "$(rows mostPlayed | awk '{print $2}' | distinct)" 1
check "760 px column: the title gets at least half the row" test "$(title_of 3)" -ge "$(($(width_of 3) / 2))"
titlew=$(title_of 3)
shot ranked-760-plain
read -r px py <<<"$(ask shelfRowPoint mostPlayed 3)"
read -r wx wy <<<"$(winat)"
pointer m "$((wx + px - 100))" "$((wy + py))"
settle 1
shot ranked-760-hover
expect "760 px column: hover leaves the title's width" "$(title_of 3)" "$titlew"
# the hover buttons take input only while they show
hover_buttons() { # prints "enabled" counts of Play next / Add to queue
    python3 -I -c 'import json, sys; t = json.loads(sys.argv[1]); e = json.loads(sys.argv[2]); print(sum(1 for a, b in zip(t, e) if a in ("Play next", "Add to queue") and b), sum(1 for a in t if a in ("Play next", "Add to queue")))' "$(ask props DActionButton tooltipText)" "$(ask props DActionButton enabled)"
}
expect "hovered row: its two hover buttons take input (enabled, built)" "$(hover_buttons)" "2 2"
pointer m 5 5
settle 0.5
expect "pointer away: no hover button takes input (enabled, built)" "$(hover_buttons)" "0 2"
# a clicked hover button keeps the focus: with the pointer gone the row's end looks as before the hover
row_end() { # NAME: a shot of the third row's last 200 px
    grim -g "$((wx + px + $(width_of 3) / 2 - 200)),$((wy + py - 20)) 200x40" "$W/out/$1.png"
}
row_end end-rest
pointer m "$((wx + px - 100))" "$((wy + py))"
settle 1
read -r bx by < <(ask namedAll "Play next" | awk -v y="$py" '$2 < y && $2 + $4 > y {print int($1 + $3 / 2), int($2 + $4 / 2); exit}')
click "$((wx + bx))" "$((wy + by))"
settle 1
pointer m 5 5
settle 2
row_end end-after-click
differing=$(magick compare -metric AE -fuzz 3% "$W/out/end-rest.png" "$W/out/end-after-click.png" null: 2>&1 | awk '{print int($1)}')
expect "after a click on Play next and leaving, the row's end is as before" "$differing" 0
# Tab still shows them, on a row the pointer hasn't been over
reached=0
for _ in $(seq 1 30); do
    wtype -k Tab
    settle 0.3
    reached=$(hover_buttons | awk '{print $1}')
    [ "$reached" = 2 ] && break
done
shot end-keyboard
expect "keyboard focus still shows the hover buttons" "$reached" 2
# columns of about 500 and 1000 px: a long title keeps its minimum, and the width that holds two columns splits them
for w in 660 1160; do
    resize $w 900
    settle 1.5
    columns=$(rows mostPlayed | awk '{print $2}' | distinct)
    fact "most played at a $w px window: $columns column(s), row width $(width_of 3), title $(title_of 3)"
    check "$w px window: the title keeps its minimum" test "$(title_of 3)" -ge 128
    shot ranked-$w
done
check "the wider window splits into two columns" test "$columns" -eq 2
resize 916 900
settle 1.5
ui pref language '"ar"'
settle 2
shot ranked-760-rtl
expect "760 px column in RTL: the title keeps its width" "$(title_of 3)" "$titlew"
ui pref language '""'
settle 2
rpc libraries.remove "{\"library\":\"$second\"}" >/dev/null
resize 1600 1000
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

    # a service shelf is in its place at its final size from the first frame: with the service held back, every online
    # shelf waits with placeholders, and nothing moves or changes height once the answers come
    shelf_json() { # ID SHELF LAYOUT SIZE
        printf '{"id":"%s","type":"serviceShelf","hidden":false,"placement":"auto","options":{"source":"","shelf":"%s","layout":"%s","size":"%s"}}' "$1" "$2" "$3" "$4"
    }
    waiting_surface="{\"zones\":{\"shelves\":[$(shelf_json w-carousel mixes carousel m),$(shelf_json w-lead mixes lead m),$(shelf_json w-grid mixes grid m),$(shelf_json w-list mixes list m),$(shelf_json w-small mixes carousel s),{\"id\":\"w-local\",\"type\":\"recentlyAdded\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"layout\":\"carousel\",\"size\":\"s\"}}]}}"
    # a library added anew has nothing cached, in the daemon or in the window
    ui surface home '{"zones":{"shelves":[]}}'
    settle 1
    rpc libraries.remove "{\"library\":\"$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "ytmusic"][0]')\"}" >/dev/null
    echo FEmusic >"$W/ytm/hold"
    ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
    rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
    wait_until "the YouTube Music library to be added again" 30 has_ytm
    ui forgetHomeShelves
    ui surface home "$waiting_surface"
    settle 1.5
    go home
    sleep 1
    before=$(ask shelfGeometry)
    fact "waiting: $(echo "$before" | tr '\n' '|')"
    expect "waiting: every online shelf is there, in its place" "$(echo "$before" | grep -c ' waiting$')" 5
    shot waiting-dark
    look light
    settle 1
    shot waiting-light
    look dark
    rm -f "$W/ytm/hold"
    all_filled() { [ -z "$(ask shelfGeometry | grep ' waiting$')" ] && [ "$(ask shelfGeometry | wc -l)" -ge 5 ]; }
    wait_until "the online shelves to fill" 30 all_filled
    settle 1.5
    after=$(ask shelfGeometry)
    fact "filled: $(echo "$after" | tr '\n' '|')"
    shot waiting-filled
    expect "filled: no shelf moved or changed height" "$(echo "$after" | awk '{print $1, $2, $3}' | tr '\n' '|')" "$(echo "$before" | awk '{print $1, $2, $3}' | tr '\n' '|')"
    ui resetSurface home
    settle 1.5

    # a shelf that was empty last time reserves nothing at the next start, so nothing moves when the answer comes
    touch "$W/ytm/nofollow"
    ui surface home '{"zones":{"shelves":[]}}'
    settle 1
    rpc libraries.remove "{\"library\":\"$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "ytmusic"][0]')\"}" >/dev/null
    ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
    rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
    wait_until "the YouTube Music library to be added once more" 30 has_ytm
    empty_surface="{\"zones\":{\"shelves\":[{\"id\":\"e-new\",\"type\":\"suggested\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"shelf\":\"newReleases\",\"layout\":\"carousel\",\"size\":\"m\"}},$(shelf_json e-mixes mixes carousel m),{\"id\":\"e-local\",\"type\":\"recentlyAdded\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"layout\":\"carousel\",\"size\":\"s\"}}]}}"
    ui surface home "$empty_surface"
    settle 1.5
    go home
    answered() { [ -z "$(ask shelfGeometry | grep ' waiting$')" ] && ask shelfGeometry | grep -q '^e-mixes '; }
    wait_until "the shelves to be answered" 60 answered
    expect "an empty shelf takes no room" "$(ask shelfGeometry | grep -c '^e-new ')" 0
    sleep 2
    # the daemon and the window start again with the service held back: the empty shelf reserves nothing, the other one waits
    echo FEmusic >"$W/ytm/hold"
    start_again
    go home
    sleep 1
    first=$(ask shelfGeometry)
    fact "restarted: $(echo "$first" | tr '\n' '|')"
    expect "after a restart the empty shelf still takes no room" "$(echo "$first" | grep -c '^e-new ')" 0
    check "after a restart the other shelf waits" test "$(echo "$first" | grep -c '^e-mixes .* waiting$')" -eq 1
    rm -f "$W/ytm/hold"
    wait_until "the shelves to fill" 60 answered
    settle 1.5
    expect "after the answer nothing moved" "$(ask shelfGeometry | awk '{print $1, $2, $3}' | tr '\n' '|')" "$(echo "$first" | awk '{print $1, $2, $3}' | tr '\n' '|')"
    rm -f "$W/ytm/nofollow"

    # in edit mode a shelf of only the service's content carries its badge, and an empty shelf shows outlines
    own_json() { # ID TYPE OPTIONS
        printf '{"id":"%s","type":"%s","hidden":false,"placement":"auto","options":%s}' "$1" "$2" "$3"
    }
    ui surface home "{\"zones\":{\"shelves\":[$(own_json b-new suggested '{"shelf":"newReleases"}'),$(own_json b-mixes serviceShelf '{"source":"","shelf":"mixes"}'),$(own_json b-discover suggested '{"shelf":"discover"}'),$(own_json b-because suggested '{"shelf":"because"}'),$(own_json b-keep keepListening '{}')]}}"
    go home
    settle 2
    check "outside edit mode no shelf has a badge" test -z "$(ask rect shelfBadge)"
    ui edit home
    settle 2
    expect "edit mode: New from followed artists and Mixes for you have the badge" "$(ask countObjects shelfBadge)" 2
    check "edit mode: an empty shelf shows outlines" test "$(ask countObjects shelfOutline)" -ge 1
    shot edit-shelves
    look light
    settle 1
    shot edit-shelves-light
    look dark
    go search
    ui resetSurface home
    settle 1.5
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

# the page top stays where it is while Home scrolls, History has a Statistics button, and the Playlists title opens
# Library on its Playlists tab
grid() { echo "{\"id\":\"$1\",\"type\":\"$2\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"layout\":\"grid\",\"size\":\"l\"}}"; }
ui surface home "{\"zones\":{\"shelves\":[$(grid a recentlyAdded),$(grid b recentlyAdded),$(grid c recentlyAdded)]}}"
settle 1.5
go home
pointer m 1278 720
sleep 0.2
pointer m 1280 720
sleep 0.5
clock_y() { ask namedAll History | head -1 | cut -d' ' -f2; }
top_y=$(clock_y)
check "Home's page top shows" test -n "$top_y"
pointer w 8
settle 1 150
check "Home scrolled" test "$(ask offset | tr -d '\n' | cut -d. -f1)" -gt 100
expect "Home's page top stays put after scrolling" "$(clock_y)" "$top_y"
shot home-scrolled
ui resetSurface home
settle 1.5
go home
clicknamed History
wait_until "the clock button to open History" 10 ask_is "history/" route
settle 1
shot history-top
clicknamed Statistics
wait_until "History's Statistics button to open the statistics" 10 ask_is "stats/" route
settle 1

mkdir -p "$W/music/Plain Artist/Plain Album"
silence "Plain Song" "Plain Artist" "Plain Album" "$W/music/Plain Artist/Plain Album/1.flac"
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Plain Album" | tr -d '\n')" ] && break
    sleep 0.2
done
rpc localPlaylists.create '{"name":"Home Playlist"}' >/dev/null
ui surface home '{"zones":{"shelves":[{"id":"pl","type":"playlists","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"m"}}]}}'
settle 1.5
go home
playlists_shown() { [ "$(shelf playlists | cut -d' ' -f2)" = shown ]; }
wait_until "the Playlists shelf" 15 playlists_shown
# without its own entry Playlists is a tab of Library
ui navPages "home favorites collection"
ui act libraryTab albums
clicknamed "Playlists, see all"
wait_until "the Playlists title to open Library" 10 ask_is "collection/" route
settle 1
expect "the Playlists title shows Library's Playlists tab" "$(ask prefValue libraryTab | tr -d '\n')" '"playlists"'
shot library-playlists-from-home
ui navPages "home favorites playlists collection"
ui resetSurface home
settle 1.5
go home


# Continue listening is a card from the first frame. With nothing ever played it shows the first track of a shuffle
# over every library, staged: nothing is loaded or played, and Home doesn't say "Continue listening". An emptied queue
# stays empty and the card then offers Shuffle, in the same size.
rpc history.clear '{}' >/dev/null
ui resetSurface home
settle 1.5
go home
geo() { ask shelfBoxes "$1" | head -1; }
card() { ask rect continueCard | cut -d' ' -f2-4; }
status_of() { rpc player.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"].get(sys.argv[1], ""))' "$1"; }
libs_in_queue() { rpc queue.list '{}' | python3 -I -c 'import json, sys; items = json.load(sys.stdin)["result"]["items"]; print(len({(i.get("track") or i).get("library") for i in items}), len(items))'; }
queued() { [ "$(libs_in_queue | cut -d" " -f2)" -gt 0 ]; }
wait_until "the first track to be staged" 20 queued
settle 1.5
read -r _ h0 _ _ <<<"$(geo continue)"
below0=$(geo recentlyAdded | cut -d' ' -f4)
card0=$(card)
check "continue: the card shows a track, no Shuffle button" test -z "$(ask rect continueShuffle)"
check "continue: its Play button shows" test -n "$(ask rect continuePlay)"
expect "continue: nothing plays" "$(status_of state)" stopped
texts() { python3 -I -c 'import json, sys; t = json.loads(sys.argv[1]); print(sum(1 for x in t if x == "Start playing"), sum(1 for x in t if x == "Continue listening"))' "$(ask props StyledText text)"; }
read -r said_start said_continue <<<"$(texts)"
check "continue: Home says Start playing" test "$said_start" -ge 1
expect "continue: nothing on Home says Continue listening" "$said_continue" 0
shot continue-first-track
resize 520 900
settle 1
card_narrow=$(card)
shot continue-first-track-narrow
resize 1600 1000
settle 1
is_playing() { [ "$(status_of state)" = playing ]; }
clickrect continuePlay
wait_until "Play to start" 15 is_playing
settle 2
dp pause >/dev/null
settle 1
read -r _ h1 _ _ <<<"$(geo continue)"
expect "continue: the card is as tall once it plays" "$h1" "$h0"
expect "continue: the card's size is unchanged" "$(card)" "$card0"
expect "continue: the shelf below stays put" "$(geo recentlyAdded | cut -d' ' -f4)" "$below0"
expect "continue: the queue was shuffled" "$(status_of shuffle)" True
shot continue-resume
resize 520 900
settle 1
expect "continue: the stacked card is as tall" "$(card)" "$card_narrow"
resize 1600 1000
settle 1

# a queue the user emptied stays empty, and the card offers Shuffle in the same size
rpc queue.clear '{}' >/dev/null
settle 2
check "continue: with the queue emptied the card offers Shuffle" test -n "$(ask rect continueShuffle)"
sleep 3
expect "continue: the emptied queue is not filled again" "$(libs_in_queue | cut -d" " -f2)" 0
expect "continue: the emptied queue is no longer fresh" "$(status_of fresh)" False
expect "continue: the card's size is unchanged when emptied" "$(card)" "$card0"
shot continue-shuffle
# the count is what the shuffle draws over: every enabled library that can shuffle, a synced catalog included
total=$(rpc libraries.list '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d); print(sum(l.get("trackCount", 0) for l in d if l["enabled"] and "randomTracks" in l["capabilities"]))')
expect "continue: the count is every track that shuffles" "$(ask objectText continueFacts | tr -dc '0-9')" "$total"
# the count follows the libraries that are on, and with none on the button is disabled with a reason
if [ -n "${YTM:-}" ]; then
    ytm_id=$(rpc libraries.list '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d); print([l["id"] for l in d if l["kind"] == "ytmusic"][0])')
    local_id=$(rpc libraries.list '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d); print([l["id"] for l in d if l["kind"] == "local"][0])')
    local_tracks=$(rpc libraries.list '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d); print(sum(l["trackCount"] for l in d if l["kind"] == "local"))')
    rpc libraries.setEnabled "{\"library\":\"$ytm_id\",\"enabled\":false}" >/dev/null
    wait_until "the card to count one library" 15 facts_digits_are "$local_tracks"
    fact "ok   continue: with YouTube Music off the count is the local tracks: $local_tracks"
    rpc libraries.setEnabled "{\"library\":\"$local_id\",\"enabled\":false}" >/dev/null
    settle 1.5
    case "$(ask rect continueShuffle)" in *false) fact "ok   continue: with no library on the button is disabled" ;; *) fail "continue: the button is enabled with no library on" ;; esac
    expect "continue: the reason names no number" "$(ask objectText continueFacts | tr -dc '0-9')" ""
    rpc libraries.setEnabled "{\"library\":\"$local_id\",\"enabled\":true}" >/dev/null
    rpc libraries.setEnabled "{\"library\":\"$ytm_id\",\"enabled\":true}" >/dev/null
    wait_until "the card to count both again" 20 facts_digits_are "$total"
fi
clickrect continueShuffle
wait_until "the shuffle to start" 15 is_playing
dp pause >/dev/null
# without YTM=1 the one local library is all there is
want_libs=1
[ -n "${YTM:-}" ] && want_libs=2
expect "continue: Shuffle queued tracks of $want_libs librar$([ "$want_libs" = 1 ] && echo y || echo ies)" "$(libs_in_queue | cut -d" " -f1)" "$want_libs"
settle 1.5
check "continue: the card resumes after Shuffle" test -z "$(ask rect continueShuffle)"

# Recently added holds what came in together: an album as the album, a song that came alone as the song, also one
# new in an older album, which keeps its own place. The page its title opens lists the same.
resize 1600 1000
for l in $(rpc libraries.list '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d); print(" ".join(l["id"] for l in d))'); do
    rpc libraries.setEnabled "{\"library\":\"$l\",\"enabled\":false}" >/dev/null
done
# aged AGE ARTIST ALBUM TITLE
aged() {
    mkdir -p "$W/fresh/$2/$3"
    silence "$4" "$2" "$3" "$W/fresh/$2/$3/$4.flac"
    touch -d "$1 ago" "$W/fresh/$2/$3/$4.flac"
}
aged "30 days" "Old Band" "Old Album" "Old One"
aged "30 days" "Old Band" "Old Album" "Old Two"
aged "3 days" "Whole Band" "Whole Album" "Part One"
aged "3 days" "Whole Band" "Whole Album" "Part Two"
aged "2 days" "Lone Band" "Lone Single" "Lone Song"
aged "1 day" "Old Band" "Old Album" "New Song"
fresh=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Fresh\",\"folders\":[\"$W/fresh\"]}" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)["id"])')
rpc libraries.scan "{\"library\":\"$fresh\"}" >/dev/null
# what the daemon answers, "type:name" in its order
recent() {
    rpc browse.recent '{}' | python3 -I -c 'import json, sys
d = json.load(sys.stdin)
print(",".join(e["type"] + ":" + (e["track"]["title"] if e["type"] == "track" else e["album"]["name"]) for e in d.get("result", d)["items"]))'
}
want="track:New Song,track:Lone Song,album:Whole Album,album:Old Album"
listed() { [ "$(recent)" = "$want" ]; }
wait_until "the four entries" 30 listed
expect "recently added: songs, albums and their order" "$(recent)" "$want"
ui surface home '{"zones":{"shelves":[{"id":"added","type":"recentlyAdded","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"m"}}]}}'
go home
four() { [ "$(shelf recentlyAdded | cut -d' ' -f3)" = 4 ]; }
wait_until "the shelf's four entries" 15 four
settle 1.5
for name in "New Song" "Lone Song" "Whole Album" "Old Album"; do
    expect "shelf: $name shows once" "$(ask mainShown "$name")" 1
done
expect "shelf: the single's album is not a tile" "$(ask mainShown "Lone Single")" 0
shot recent-shelf
# the page before anything of the list plays, or the player shows that name too
clicknamed "Recently added, see all"
settle 2
expect "the title opens the page" "$(ask route)" "albums/recent"
for name in "New Song" "Lone Song" "Whole Album" "Old Album"; do
    expect "page: $name shows once" "$(ask mainShown "$name")" 1
done
shot recent-page
go home
settle 1.5
rpc queue.clear '{}' >/dev/null
clicknamed Shuffle
wait_until "the shelf's shuffle" 15 is_playing
expect "shelf: Shuffle queues the songs and the albums' tracks" "$(libs_in_queue | cut -d" " -f2)" 6
dp pause >/dev/null
clicknamed "Recently added, see all"
settle 2
# clicktile KIND TITLE: a click on the middle of that tile's art
clicktile() {
    local x y _
    read -r x y _ < <(ask tilePoint "$1" "$2")
    [ -n "$x" ] && wclick "$x" "$y"
}
rpc queue.clear '{}' >/dev/null
dp pause >/dev/null
clicktile track "Lone Song"
wait_until "the clicked song to play" 15 is_playing
# the queue's songs the click asked for, without what autoplay appends
picked() { rpc queue.list '{}' | python3 -I -c 'import json, sys; print(",".join((i.get("track") or i)["title"] for i in json.load(sys.stdin)["result"]["items"] if not i.get("auto")))'; }
expect "page: a click plays the listed songs from that one" "$(picked)" "New Song,Lone Song"
dp pause >/dev/null
clicktile album "Whole Album"
settle 2
expect "page: a click on an album opens it" "$(ask route | cut -d/ -f1)" album
shot recent-album

# a failed request: the shelf takes no room, the page says so, and Try again asks again. The window starts anew, with
# nothing loaded, while a table the list reads is missing.
table() { python3 -I -c 'import sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=10)
db.execute("ALTER TABLE %s RENAME TO %s" % (sys.argv[2], sys.argv[3]))' "$XDG_DATA_HOME/dmusic/library.db" "$1" "$2"; }
table playlist_added playlist_gone
start_again
go home
settle 1.5
expect "failed: the shelf takes no room" "$(ask shelfGeometry | grep -c '^added ')" 0
ui open albums recent
settle 1.5
expect "failed: the page says so" "$(ask mainShown "Couldn't load Recently added")" 1
shot recent-failed
table playlist_gone playlist_added
clicknamed "Try again"
settle 2
expect "failed: Try again loads the list" "$(ask mainShown "New Song")" 1
shot recent-retried

# a press acts on the tile it was made on: Recently played reorders while the button is down
playing() { rpc player.status '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d); print((d.get("track") or {}).get("title", "")[:7])'; }
played() { shelf recentTracks | cut -d' ' -f4 | cut -d, -f1; }
# heard N: a counted play of Held N, newer than every one before, which moves it to the front of Recently played
# ahead of every play seeded above
heard_at=$(($(date +%s) + 100))
heard() {
    heard_at=$((heard_at + 1))
    rpc browse.tracks "{\"library\":\"$held\",\"limit\":1000}" | python3 -I -c 'import json, sys
d = json.load(sys.stdin)
print(json.dumps([[int(sys.argv[2]), next(t for t in d.get("result", d)["tracks"] if t["title"].startswith(sys.argv[1]))]]))' "Held $1" "$heard_at" | seed_plays
    ui refreshStats
}
# songs long enough to still play when they are looked at
for n in 02 03 04; do
    mkdir -p "$W/held/$n"
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 60 -metadata title="Held $n" -metadata artist="Held" -metadata album="Held $n" "$W/held/$n/1.flac" </dev/null
done
# a library of their own: the steps above leave none on
held=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Held\",\"folders\":[\"$W/held\"]}" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)["id"])')
rpc libraries.scan "{\"library\":\"$held\"}" >/dev/null
for n in 02 03 04; do wait_until "Held $n in the library" 30 eval "[ -n \"\$(ask albumId 'Held $n' | tr -d '\\n')\" ]"; done
ui surface home '{"zones":{"shelves":[{"id":"pressed","type":"recentTracks","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"m"}}]}}'
go home
# the song pressed is one whose place the new play changes
for button in c:03 r:02; do
    song="Held ${button#*:}" button=${button%:*}
    for n in 02 03 04; do heard "$n"; done
    settle 1.5
    read -r x y _ <<<"$(ask tilePoint track "$song")"
    read -r wx wy <<<"$(winat)"
    newest=$(played)
    pointer m "$((wx + x))" "$((wy + y))"
    sleep 0.3
    # a right-click is no tap once it has been held for 800 ms
    if [ "$button" = c ]; then pointer d; else pointer D; fi
    heard 02
    sleep 0.3
    expect "$button: the shelf keeps its order while the button is down" "$(played)" "$newest"
    shot "pressed-$button"
    if [ "$button" = c ]; then
        pointer u
        sleep 2
        expect "a click plays the tile it was made on" "$(playing)" "$song"
        settle 1
        expect "released: the shelf follows" "$([ "$(played)" != "$newest" ] && echo yes)" yes
    else
        pointer U
        settle 1
        # the menu belongs to the pressed song until it closes
        expect "the menu: the shelf keeps its order while it is open" "$(played)" "$newest"
        # its first entry is Play next
        key_menu() { wtype -k "$1"; settle 0.5 150; }
        key_menu Down
        key_menu Return
        settle 1
        next=$(rpc queue.list '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin)["result"]; print(d["items"][d["index"] + 1]["track"]["title"][:7])')
        expect "a right-click acts on the tile it was made on" "$next" "$song"
        expect "the menu closed: the shelf follows" "$([ "$(played)" != "$newest" ] && echo yes)" yes
    fi
done
pointer m 5 5
ui resetSurface home

[ "$failed" = 0 ]
