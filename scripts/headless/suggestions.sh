# Counting suggestions (YTM=1): Home with service shelves, one of them below the window. After a second at rest the
# tiles in view count as shown, once; opening an album and playing a track from the shelves counts for them; tiles
# past the end of a carousel and the shelf below the window are not counted until they come into view. Then: an exact
# count and the carousel's arrow, a resize, pages covered by the full player, edit mode or the side panel, the wheel over a carousel as the only
# input, a radio started from a suggestion and a track queued from one, a recommendation feed and Explore, closing the
# window with its button and quitting from the command line. Saving the queue and Undo record no adds by hand. A
# song blocked from a tile's menu leaves the shelf and is disliked in the account, Undo takes both back, and a blocked
# song shows dimmed in the queue and in Settings.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
check() {
    local name=$1
    shift
    if "$@"; then fact "ok   $name"; else fail "$name"; fi
}
jsonq() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))' "$1"; }
query() {
    python3 -I -c 'import sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=10)
print("\n".join(" ".join(str(c) for c in r) for r in db.execute(sys.argv[2])))' "$XDG_DATA_HOME/dmusic/history.db" "$1"
}
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 1.5
}
[ -n "${YTM:-}" ] || { echo "run with YTM=1"; exit 1; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1600 1000
touch "$W/ytm/more" "$W/ytm/manypicks"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
has_ytm() { [ "$(rpc libraries.list '{}' | jsonq 'any(l["kind"] == "ytmusic" for l in d)')" = True ]; }
wait_until "the YouTube Music library to be added" 30 has_ytm
library=$(rpc libraries.list '{}' | jsonq 'next(l["id"] for l in d if l["kind"] == "ytmusic")')

# the shelves under test: releases (albums), the service's Quick picks (songs) and Mixes for you
shelf_json() { # ID SHELF
    case $2 in
    newReleases) type=suggested options='"shelf":"newReleases"' ;;
    quick-picks) type=recommendation options="\"source\":\"$library\",\"feed\":\"quick-picks\"" ;;
    *) type=serviceShelf options="\"source\":\"\",\"shelf\":\"$2\"" ;;
    esac
    printf '{"id":"%s","type":"%s","hidden":false,"placement":"auto","options":{%s,"layout":"carousel","size":"m"}}' "$1" "$type" "$options"
}
filler() { # ID: a local shelf that takes room and is no suggestion
    printf '{"id":"%s","type":"recentlyAdded","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"l"}}' "$1"
}
go stats
ui surface home "{\"zones\":{\"shelves\":[$(shelf_json s-new newReleases),$(shelf_json s-discover quick-picks),$(filler f1),$(filler f2),$(shelf_json s-mixes mixes)]}}"
settle 1
go home
filled() { [ "$(ask shelfGeometry | wc -l)" -ge 3 ] && [ -z "$(ask shelfGeometry | grep ' waiting$')" ]; }
wait_until "the shelves to fill" 30 filled
# the last shelf to arrive restarts the second at rest
sleep 3
# nobody has touched the page yet: leaving it sends nothing
go stats
settle 1
expect "nothing is counted without input" "$(query 'SELECT count(*) FROM suggestions')" 0
go home
wait_until "the shelves again" 30 filled
# input: the pointer moves over the window
move() {
    local wx wy
    read -r wx wy <<<"$(winat)"
    pointer m "$((wx + 300))" "$((wy + 300))"
    sleep 0.3
    pointer m "$((wx + 320))" "$((wy + 310))"
}
move
sleep 3
shot suggestions-home

read -r px py album _ < <(ask tilePoint album "")
check "an album tile is in view" test -n "$album"
# leaving the page sends what was seen
wclick "$px" "$py"
settle 2
case "$(ask route)" in album/*) fact "ok   the album page opened: $(ask route)" ;; *) fail "the album page did not open: $(ask route)" ;; esac
has_rows() { [ -n "$(query 'SELECT 1 FROM suggestions WHERE shelf = "feed-quick-picks"')" ]; }
wait_until "the suggestions to be stored" 10 has_rows
query 'SELECT shelf, kind, id, artist, shown, opened, played, passed, "row", position FROM suggestions ORDER BY shelf, position' >>"$W/out/facts.txt"
expect "the others of the opened shelf were passed over" "$(query 'SELECT count(*) FROM suggestions WHERE shelf = "recs-newReleases" AND passed = 0')" 1
expect "another shelf wasn't" "$(query 'SELECT count(*) FROM suggestions WHERE shelf = "feed-quick-picks" AND passed > 0')" 0
expect "the shelves stand in rows 0 and 1" "$(query 'SELECT DISTINCT shelf, "row" FROM suggestions ORDER BY "row"' | tr '\n' ' ')" "recs-newReleases 0 feed-quick-picks 1 "

expect "the opened album" "$(query 'SELECT shelf, shown, opened, played FROM suggestions WHERE opened > 0')" "recs-newReleases 1 1 0"
expect "everything seen was counted once" "$(query 'SELECT DISTINCT shown FROM suggestions')" 1
expect "the shelf below the window is not counted" "$(query 'SELECT count(*) FROM suggestions WHERE shelf = "mixes"')" 0
expect "the local shelves are not counted" "$(query 'SELECT count(*) FROM suggestions WHERE library NOT IN (SELECT library FROM suggestions WHERE shelf = "feed-quick-picks")')" 0
seen=$(query 'SELECT count(*) FROM suggestions WHERE shelf = "feed-quick-picks"')
expect "the positions seen are the first ones" "$(query 'SELECT min(position), max(position) FROM suggestions WHERE shelf = "feed-quick-picks"')" "0 $((seen - 1))"

# a play on the page the shelf opened is stored with the shelf, so it joins the suggestion
is_playing() { dp ipc player.status | grep -q '"state": *"playing"'; }
clicknamed "Play"
wait_until "the album to play from its page" 15 is_playing
# a second heard is enough to be stored
sleep 3
# the listen is written once another play replaces it
dp play "$W/music" >/dev/null
# suggestions heard from their own shelf: a track however it was started, the rest by what was played from them
heard_after() {
    query 'SELECT DISTINCT g.shelf, g.kind FROM suggestions g JOIN sources s ON s.shelf = g.shelf
        JOIN listens l ON l.source = s.id JOIN tracks t ON t.id = l.track
        WHERE (g.kind = '\''track'\'' AND t.library = g.library AND t.track_id = g.id
            OR g.kind != '\''track'\'' AND s.kind = g.kind AND s.library = g.library AND s.ref = g.id)
            AND l.flags & 1 = 0'
}
joined() { [ -n "$(heard_after)" ]; }
wait_until "the listen to be stored" 15 joined
expect "the album played after it was suggested" "$(heard_after)" "recs-newReleases album"
dp pause >/dev/null

go home
settle 1
move
sleep 2
# playing a track from the shelf counts for it
read -r px py track _ < <(ask tilePoint track "")
check "a track tile is in view" test -n "$track"
wclick "$px" "$py"
wait_until "the track to play" 15 is_playing
dp pause >/dev/null
# scrolling the page down brings the last shelf into view
read -r wx wy <<<"$(winat)"
pointer m "$((wx + 800))" "$((wy + 500))"
for _ in 1 2 3 4 5 6 7 8; do pointer w 5; sleep 0.1; done
settle 1
move
sleep 2
shot suggestions-scrolled
go stats
mixes_stored() { [ -n "$(query 'SELECT 1 FROM suggestions WHERE shelf = "mixes"')" ]; }
wait_until "the last shelf to be counted" 10 mixes_stored
expect "the played track" "$(query 'SELECT shelf, opened, played FROM suggestions WHERE played > 0')" "feed-quick-picks 0 1"
expect "a second visit counts again, once" "$(query 'SELECT max(shown) FROM suggestions WHERE shelf = "recs-newReleases"')" 2
expect "mixes have no artist" "$(query 'SELECT DISTINCT kind, artist FROM suggestions WHERE shelf = "mixes"')" "playlist "
artists=$(rpc history.suggestedArtists '{"days":1}' | jsonq 'sum(a["shown"] for a in d)')
check "totals per artist answer: $artists shown" test "$artists" -gt 0


# one shelf from here on, on a window where its ninth tile is well under half visible
surface() { ui surface home "{\"zones\":{\"shelves\":[$1]}}"; }
forget() { rpc history.clear '{}' >/dev/null; settle 1; }
shown_rows() { query 'SELECT count(*) FROM suggestions WHERE shown > 0'; }
has_shown() { [ "$(shown_rows)" -gt 0 ]; }
# leaves Home so what it showed is sent
leave() {
    go stats
    settle 1
}
home_filled() {
    go home
    wait_until "the shelves of Home" 30 filled_one
    sleep 2
}
filled_one() { [ -n "$(ask shelfGeometry)" ] && [ -z "$(ask shelfGeometry | grep ' waiting$')" ]; }
resize 1560 1000
surface "$(shelf_json s-discover quick-picks)"
forget
home_filled
move
sleep 2
shot suggestions-arrow-before
leave
wait_until "the first tiles" 10 has_shown
expect "the tiles of the carousel at least half in view" "$(query 'SELECT count(*), min(position), max(position) FROM suggestions')" "8 0 7"
forget
home_filled
move
sleep 2
clicknamed Next
sleep 3
shot suggestions-arrow-after
leave
wait_until "the tiles after the arrow" 10 has_shown
expect "the arrow brought the rest into view" "$(query 'SELECT count(*), max(position) FROM suggestions')" "10 9"
# the row stays scrolled: its first tiles are inside the window, under the rail, but not in the carousel
forget
home_filled
move
sleep 2
shot suggestions-arrow-back
leave
wait_until "the tiles of the scrolled row" 10 has_shown
expect "tiles scrolled out of the carousel are not counted" "$(query 'SELECT count(*), min(position), max(position) FROM suggestions')" "8 2 9"

# a resize brings the shelf below into view without scrolling
resize 1600 650
surface "$(shelf_json s-discover quick-picks),$(shelf_json s-mixes mixes)"
forget
home_filled
move
sleep 2
resize 1600 1200
sleep 2
leave
wait_until "the shelves after the resize" 10 has_shown
expect "the shelf the resize brought into view" "$(query 'SELECT DISTINCT shelf FROM suggestions ORDER BY shelf' | tr '\n' ' ')" "feed-quick-picks mixes "
resize 1600 1000

# a page under the full player isn't seen
surface "$(shelf_json s-discover quick-picks)"
dp play "$W/music" >/dev/null
wait_until "music for the full player" 15 is_playing
dp pause >/dev/null
forget
home_filled
expand true
move
sleep 2
expand false
leave
expect "nothing is counted behind the full player" "$(shown_rows)" 0

# nor a page in edit mode, or under a compact window's side panel
forget
ui edit home
settle 1
move
sleep 2
leave
expect "nothing is counted in edit mode" "$(shown_rows)" 0
forget
resize 700 900
home_filled
ui act pane queue
settle 1
move
sleep 2
ui act pane ""
leave
expect "nothing is counted behind the side panel" "$(shown_rows)" 0
forget
home_filled
move
sleep 2
leave
wait_until "the same window without the panel" 10 has_shown
resize 1600 1000

# the wheel over a carousel is the only input: the pointer rests there before the page comes back
forget
home_filled
read -r px py track _ < <(ask tilePoint track "")
read -r wx wy <<<"$(winat)"
for way in w h; do
    leave
    pointer m "$((wx + px))" "$((wy + py))"
    sleep 0.3
    forget
    home_filled
    expect "a resting pointer is no input ($way)" "$(shown_rows)" 0
    pointer "$way" 1
    sleep 2.5
    leave
    wait_until "the tiles after the wheel over a carousel ($way)" 10 has_shown
done

# a radio started from a suggestion takes it up: the others were passed over, it wasn't
forget
home_filled
move
sleep 2
read -r px py track title < <(ask tilePoint track "")
read -r wx wy <<<"$(winat)"
rclick "$((wx + px))" "$((wy + py))"
menu_open() { ask menuEntries | grep -q '"Start radio"'; }
wait_until "the track's menu" 10 menu_open
ui menuTrigger "Start radio"
radio_queued() { dp ipc queue.list | grep -q '"kind": *"radio"'; }
wait_until "the radio" 15 radio_queued
check "the radio's origin names the shelf" grep -q '"shelf": *"feed-quick-picks"' <<<"$(dp ipc queue.list)"
wait_until "the radio to play" 15 is_playing
sleep 3
dp play "$W/music" >/dev/null
dp pause >/dev/null
leave
wait_until "the radio's suggestions" 10 has_shown
wait_until "the radio's listen to be stored" 15 joined
expect "the radio joins the track it was started from" "$(heard_after)" "feed-quick-picks track"
expect "the radio's song was played" "$(query 'SELECT played, passed FROM suggestions WHERE id = "'"$track"'" OR "'"$library"':" || id = "'"$track"'"')" "1 0"
expect "the others were passed over" "$(query 'SELECT count(*) FROM suggestions WHERE passed = 0')" 1

# Add to queue from a suggestion: the queued track says where it came from, the queue doesn't
forget
dp play "$W/music" >/dev/null
wait_until "music to queue behind" 15 is_playing
dp pause >/dev/null
home_filled
move
sleep 2
read -r px py track title < <(ask tilePoint track "")
rclick "$((wx + px))" "$((wy + py))"
wait_until "the track's menu again" 10 menu_open
ui menuTrigger "Add to queue"
queued_at() { dp ipc queue.list | jsonq 'next((n for n, i in enumerate(d["items"]) if i["track"]["id"] == "'"$track"'" and i.get("origin", {}).get("shelf") == "feed-quick-picks"), "")'; }
has_queued() { [ -n "$(queued_at)" ]; }
wait_until "the queued track with its shelf" 10 has_queued
expect "the queue's own origin has no shelf" "$(dp ipc queue.list | jsonq '"shelf" in d["origin"]')" False
leave
wait_until "the queued track's suggestion" 10 has_shown
rpc queue.jump "{\"index\":$(queued_at)}" >/dev/null
wait_until "the queued track to play" 15 is_playing
sleep 3
dp play "$W/music" >/dev/null
wait_until "the queued track's listen" 15 joined
expect "the queued track joins its suggestion" "$(heard_after)" "feed-quick-picks track"
dp pause >/dev/null

# a recommendation feed counts under its own id, and Explore's rows have theirs
surface "{\"id\":\"s-feed\",\"type\":\"recommendation\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"source\":\"$library\",\"feed\":\"quick-picks\",\"layout\":\"list\",\"size\":\"m\"}}"
forget
home_filled
move
sleep 3
shot suggestions-feed
leave
wait_until "the feed's tracks" 10 has_shown
expect "the feed's shelf id" "$(query 'SELECT DISTINCT shelf FROM suggestions')" "feed-quick-picks"
forget
go explore
explore_rows() { [ -n "$(ask tiles)" ]; }
wait_until "Explore's tiles" 20 explore_rows
move
sleep 3
shot suggestions-explore
leave
wait_until "Explore's suggestions" 10 has_shown
query 'SELECT DISTINCT shelf FROM suggestions' >>"$W/out/facts.txt"
expect "Explore's rows have ids of their own" "$(query 'SELECT count(*) FROM suggestions WHERE shelf NOT IN ("explore-charts", "explore-new-releases")')" 0
expect "both of its sections were seen" "$(query 'SELECT count(DISTINCT shelf) FROM suggestions')" 2

# the queue saved from its menu, and a removal taken back, are no adds by hand
forget
dp play "$W/music" >/dev/null
wait_until "music to save" 15 is_playing
dp pause >/dev/null
clickrect headerPanel
wait_until "the queue panel" 10 ask_is queue panel
settle 1
clickrect queueMore
queue_menu_open() { ask menuEntries | grep -q 'Add to playlist'; }
wait_until "the queue's menu" 10 queue_menu_open
ui menuTrigger "Add to playlist…"
new_row() { [ -n "$(ask namedAll 'New playlist')" ]; }
wait_until "the add dialog" 10 new_row
settle 1
clicknamed "New playlist"
settle 1
wtype "fromqueue"
wtype -k Return
saved() { [ -n "$(ask playlistId fromqueue | tr -d '\n')" ]; }
wait_until "the saved playlist" 10 saved
list=$(ask playlistId fromqueue | tr -d '\n')
ui loadPlaylist "$list"
settle 1
reactions() { query "SELECT count(*) FROM reactions WHERE what = 'playlist'"; }
reactions_are() { [ "$(reactions)" = "$1" ]; }
expect "saving the queue records no adds" "$(reactions)" 0
ui removeFirstFromPlaylist "$list"
wait_until "the removal to be recorded" 10 reactions_are 1
clicknamed Undo
wait_until "Undo to take the removal back" 10 reactions_are 0
settle 1
expect "and it records no add" "$(reactions)" 0
clickrect headerPanel
wait_until "the panel to close" 10 ask_is "" panel

# blocking a song from its tile
surface "$(shelf_json s-discover quick-picks)"
home_filled
move
sleep 2
read -r px py track title < <(ask tilePoint track "")
read -r wx wy <<<"$(winat)"
shown() { [ -n "$(ask rect "$1")" ]; }
blocked_songs() { rpc blocked.list '{}' | jsonq 'len(d["songs"])'; }
blocked_are() { [ "$(blocked_songs)" = "$1" ]; }
disliked() { ytstate '" ".join(d.get("disliked", []))'; }
disliked_is() { [ "$(disliked)" = "$1" ]; }
tile_there() { ask tiles | grep -qF -- "$title"; }
tile_gone() { ! tile_there; }
rclick "$((wx + px))" "$((wy + py))"
block_offered() { ask menuEntries | grep -q '"Block song"'; }
wait_until "the menu with Block song" 10 block_offered
settle 0.6
shot block-menu
ui menuTrigger "Block song"
wait_until "the daemon to block it" 10 blocked_are 1
wait_until "the tile to leave the suggestion shelf" 10 tile_gone
wait_until "the dislike in the account" 15 disliked_is "${track##*:}"
shot block-toast
clicknamed Undo
wait_until "Undo to unblock" 10 blocked_are 0
wait_until "the dislike to be taken back" 15 disliked_is ""
wait_until "the tile to be back" 10 tile_there
dp play "$W/music" >/dev/null
wait_until "music in the queue" 15 is_playing
dp pause >/dev/null
second=$(dp ipc queue.list | jsonq 'd["items"][1]["track"]')
rpc blocked.addSong "$(python3 -I -c 'import ast, json, sys
t = ast.literal_eval(sys.argv[1])
print(json.dumps({"library": t["library"], "id": t["id"], "title": t["title"], "artist": t.get("artist", "")}))' "$second")" >/dev/null
clickrect headerPanel
wait_until "the queue panel" 10 ask_is queue panel
settle 1
shot block-queue
clickrect headerPanel
wait_until "the panel to close again" 10 ask_is "" panel
# inline, so the clicks below reach it
ui pref settingsWindow '"inline"'
ui settings online
wait_until "the settings page" 10 shown allOnlineRow
read -r wx wy <<<"$(winat)"
pointer m "$((wx + 800))" "$((wy + 600))"
for _ in 1 2 3 4 5 6; do pointer w 5; sleep 0.1; done
settle 1
shot block-settings
clicknamed Unblock
wait_until "Unblock in Settings" 10 blocked_are 0
clickrect settingsBack
settings_closed() { ! shown allOnlineRow; }
wait_until "the settings to close" 10 settings_closed
ui pref settingsWindow '"window"'
go home

# songs an earlier version hid are moved to the daemon, and the window's list goes
# the space keeps the IPC call from unwrapping the list
ui pref hiddenItems " [{\"library\":\"$library\",\"id\":\"headless-old\",\"name\":\"Old\",\"artist\":\"Gone\"}]"
moved() { [ "$(blocked_songs)" = 1 ] && [ "$(ask prefValue hiddenItems | tr -d '\n ')" = "[]" ]; }
wait_until "the old hidden list to move" 15 moved
rpc blocked.removeSong "{\"library\":\"$library\",\"id\":\"headless-old\"}" >/dev/null

# the window's own button ends the visit before the window goes: what was seen, played and passed over is stored
surface "$(shelf_json s-discover quick-picks)"
forget
home_filled
move
sleep 2
read -r px py track _ < <(ask tilePoint track "")
wclick "$px" "$py"
wait_until "the track to play" 15 is_playing
dp pause >/dev/null
expect "nothing is sent yet" "$(shown_rows)" 0
clicknamed Close
window_gone() { ! hyprctl -j clients | grep -q '"title": "Dux Music"'; }
wait_until "the window to close" 10 window_gone
wait_until "what the last visit saw" 10 has_shown
# the click queued the row, so none of the others was passed over
expect "the last visit's play, and its neighbours not passed over" "$(query 'SELECT sum(played), sum(passed), count(*) > 1 FROM suggestions')" "1 0 1"

# quitting from the command line with the window open keeps the last visit too
dp show >/dev/null
window_back() { ! window_gone && [ "$(ask route 2>/dev/null)" != "" ]; }
wait_until "the window again" 30 window_back
resize 1600 1000
forget
home_filled
move
sleep 2
read -r px py track _ < <(ask tilePoint track "")
wclick "$px" "$py"
wait_until "the track to play before quitting" 15 is_playing
dp pause >/dev/null
expect "nothing is sent before the quit" "$(shown_rows)" 0
began=$(date +%s%N)
dp quit
fact "note quit with an open window took $((($(date +%s%N) - began) / 1000000)) ms"
expect "the play and the tiles seen after a quit by CLI" "$(query 'SELECT sum(played), sum(passed), count(*) > 1 FROM suggestions')" "1 0 1"

[ "$failed" = 0 ]
