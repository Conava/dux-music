# headless-timeout: 900
# A long YouTube Music playlist (the Discover Mix, pages of 10) opens with its first page and a loading row while the
# service holds the rest: when the rest never comes the songs stay with one toast, when it comes they join the list.
# An own playlist the fake pages (ownpage) shows no handles and can't be edited while it loads; Play, Shuffle and a row
# click (also in a sorted or searched view, also after leaving the page) queue the whole list; a read cut short stays cut
# through a refresh of the playlists, and a second read that fails ends as cut with its toast. Needs YTM=1.
# with both backends (DMUSIC_BACKEND=builtin).
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
# jsonq EXPR: evaluates a Python expression on the JSON reply `d` read from stdin
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
libfield() { rpc libraries.list '{}' | jsonq "[$1 for l in d if l['kind'] == 'ytmusic'][0]"; }
in_settings() { [ "$(ask shown "$1")" -ge 1 ]; }
state_is() { [ "$(ytstate "$1")" = True ]; }
# propq TYPE PROP EXPR: a Python expression over the JSON list of `ask props TYPE PROP` as `d`
propq() { ask props "$1" "$2" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$3"; }
propq_is() { [ "$(propq "$2" "$3" "$4")" = "$1" ]; }
row_ids() { propq TrackRow track '[t["id"] for t in d]'; }
playing() { [ "$(rpc player.status '{}' | jsonq 'd["state"]')" = playing ]; }
# restart_window: the window alone, the daemon keeps running
window_gone() { ! ask route; }
# the "Couldn't load" toasts this window showed: a failed load toasts once and is gone before a later step looks
load_toasts() { ask notices | grep -c "Couldn't load"; }
restart_window() {
    qs kill -p "$W/tree" >/dev/null
    wait_until "the window to quit" 20 window_gone
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
    settle 2
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
touch "$W/ytm/more"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 has_library
lib=$(library)
synced() { [ "$(libfield 'l.get("synced", False)')" = True ]; }
wait_until "the first sync" 120 synced
queue_ids() { rpc queue.list '{}' | python3 -I -c 'import json, sys; print([(i.get("track") or i)["id"] for i in json.load(sys.stdin)["result"]["items"]])'; }
queue_len() { rpc queue.list '{}' | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)["result"]["items"]))'; }
# the nth showing track row's title area, clicked
row_click() {
    local x y w h
    read -r x y w h <<<"$(ask trackRows | sed -n "$1p" | cut -d'|' -f2)"
    wclick "$((x + w / 2))" "$((y + h / 2))"
}
handles() { ask trackRows | awk -F'|' 'NF && $3 == 1' | wc -l; }
entry() { ask menuEntries | python3 -I -c 'import json, sys; e = [e for e in json.load(sys.stdin) if e["id"] == sys.argv[1]]; print(e[0]["enabled"], e[0]["description"] if e else "")' "$1"; }
queue_is_len() { [ "$(queue_len)" = "$1" ]; }
shown() { ask mainShown "$1" | tr -d '\n'; }
cut_toasts() { ask notices | grep -c "Some tracks couldn't be loaded"; }
# the Discover Mix comes in pages: the first shows with a loading row while the rest is held, then the rest joins it
# (or, when the service never answers, what loaded stays with one toast)
mix_partial() { [ "$(propq PlaylistPage loadingMore 'd[0]')" = True ] && [ "$(propq PlaylistPage tracks 'len(d[0])')" = 10 ]; }
mix_whole() { [ "$(propq PlaylistPage loadingMore 'd[0]')" = False ] && [ "$(propq PlaylistPage tracks 'len(d[0]) > 10')" = True ]; }
mix_cut() { [ "$(propq PlaylistPage loadingMore 'd[0]')" = False ] && [ "$(cut_toasts)" -ge 1 ]; }
echo 10 >"$W/ytm/playlistpage"
echo MIX-RDTMAK5uy_headlessDiscover >"$W/ytm/hold"
ui open playlist "$lib:RDTMAK5uy_headlessDiscover"
wait_until "the first page of the Discover Mix" 25 mix_partial
settle 1
fact "a mix in part isn't called cut yet" "$(cut_toasts)" 0
shot mix-partial
wait_until "the mix cut short" 60 mix_cut
fact "a mix cut short keeps what loaded" "$(propq PlaylistPage tracks 'len(d[0])')" 10
fact "one toast says so" "$(cut_toasts)" 1
shot mix-cut
ui go search
ui open playlist "$lib:RDTMAK5uy_headlessDiscover"
wait_until "the first page of the Discover Mix again" 25 mix_partial
# a search that finds only the first row: a click plays what it found, once the whole list is in
first_title=$(propq PlaylistPage tracks 'd[0][0]["title"]')
first_id=$(propq PlaylistPage tracks 'd[0][0]["id"]')
rpc queue.clear '{}' >/dev/null
clicknamed "Search in Discover Mix"
settle 0.5
wtype "$first_title"
settle 1.5
row_click 1
echo >"$W/ytm/hold"
wait_until "the rest of the Discover Mix" 30 mix_whole
whole=$(propq PlaylistPage tracks 'len(d[0])')
queue_starts() { [ "$(queue_ids | python3 -I -c 'import sys; print(eval(sys.stdin.read())[0])')" = "$1" ]; }
wait_until "the search's row to play" 20 queue_starts "$first_id"
idle() { [ "$(rpc player.status '{}' | jsonq 'd.get("loading")')" = False ]; }
wait_until "the start to finish" 20 idle
settle 1
fact "a search plays what it found, not the whole list" "$([ "$(queue_len)" -lt "$whole" ] && echo yes || echo no)" yes
rm "$W/ytm/playlistpage"

# an own playlist the service pages: no handles and no removal while it loads, and Play, Shuffle and a row click play
# the whole list
own="$lib:PLheadlessRoadMix00001"
touch "$W/ytm/ownpage"
echo 4 >"$W/ytm/ownpage"
open_own_partial() {
    restart_window
    echo CONT:own_ >"$W/ytm/hold"
    ui go search
    ui open playlist "$own"
    wait_until "the first page of the playlist" 25 own_partial
    settle 1
}
own_partial() { [ "$(propq PlaylistPage loadingMore 'd[0]')" = True ] && [ "$(propq PlaylistPage tracks 'len(d[0])')" = 4 ]; }
own_whole() { [ "$(propq PlaylistPage loadingMore 'd[0]')" = False ] && [ "$(propq PlaylistPage tracks 'len(d[0])')" = 8 ]; }
# a like drops the daemon's kept copy, so the next open pages again
drop_kept() {
    rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless401\",\"favorite\":true}" >/dev/null
    rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless401\",\"favorite\":false}" >/dev/null
}
open_own_partial
shot own-partial
fact "a loading playlist shows no handles" "$(handles)" 0
fact "a loading playlist isn't reorderable" "$(propq PlaylistPage reorderable 'd[0]')" False
read -r x y w h <<<"$(ask trackRows | sed -n 2p | cut -d'|' -f2)"
read -r wx wy < <(winat)
rclick "$((wx + x + w / 2))" "$((wy + y + h / 2))"
settle 1
fact "removing waits for the whole list" "$(entry removeFromPlaylist)" "False Wait until the playlist has loaded."
wtype -k Escape
settle 0.5
# a sorted view still loading: a click, then leaving the page, plays the whole list in that sort
clicknamed Title
settle 1
rpc queue.clear '{}' >/dev/null
row_click 3
sleep 1
ui go search
echo >"$W/ytm/hold"
wait_until "the whole queue after leaving" 30 queue_is_len 8
sorted_wanted=$(rpc playlists.get "{\"library\":\"$lib\",\"id\":\"PLheadlessRoadMix00001\"}" | jsonq '[t["id"] for t in sorted(d["tracks"], key=lambda t: t["title"].lower())]')
fact "a sorted click plays the whole list in that sort, though the page was left" "$(queue_ids)" "$sorted_wanted"

# Play and Shuffle while loading queue the whole list from its first row
drop_kept
open_own_partial
rpc queue.clear '{}' >/dev/null
clicknamed Title
settle 1
fact "the view is sorted by title" "$(propq PlaylistPage sortKey 'd[0]')" title
shot play-sorted
clicknamed Play
echo >"$W/ytm/hold"
wait_until "Play to queue the whole playlist" 30 queue_is_len 8
fact "Play in a sorted view queues the playlist's own order, as once loaded" "$(queue_ids)" "$(rpc playlists.get "{\"library\":\"$lib\",\"id\":\"PLheadlessRoadMix00001\"}" | jsonq '[t["id"] for t in d["tracks"]]')"
fact "Play starts at the first row" "$(queue_ids | python3 -I -c 'import sys; print(eval(sys.stdin.read())[0])')" "$(rpc playlists.get "{\"library\":\"$lib\",\"id\":\"PLheadlessRoadMix00001\"}" | jsonq 'd["tracks"][0]["id"]')"
dp pause >/dev/null 2>&1
drop_kept
open_own_partial
rpc queue.clear '{}' >/dev/null
clicknamed Shuffle
echo >"$W/ytm/hold"
wait_until "Shuffle to queue the whole playlist" 30 queue_is_len 8
dp pause >/dev/null 2>&1

# a read cut short: no handles, and the cut survives a refresh of the playlists
drop_kept
restart_window
echo CONT:own_ >"$W/ytm/hold"
ui open playlist "$own"
wait_until "the first page of the playlist" 25 own_partial
own_cut() { [ "$(propq PlaylistPage loadingMore 'd[0]')" = False ] && [ "$(propq PlaylistPage playlist 'd[0].get("cut")')" = True ]; }
wait_until "the playlist cut short" 100 own_cut
fact "a cut playlist isn't reorderable" "$(propq PlaylistPage reorderable 'd[0]')" False
read -r x y w h <<<"$(ask trackRows | sed -n 2p | cut -d'|' -f2)"
read -r wx wy < <(winat)
rclick "$((wx + x + w / 2))" "$((wy + y + h / 2))"
settle 1
fact "a cut playlist says how to load the rest" "$(entry removeFromPlaylist)" "False Open the playlist again to load the rest."
wtype -k Escape
settle 0.5
rpc playlists.create "{\"library\":\"$lib\",\"name\":\"Refresh Trigger\"}" >/dev/null
settle 3
fact "a refresh of the playlists keeps it cut" "$(propq PlaylistPage playlist 'd[0].get("cut")')" True
fact "a cut playlist still isn't reorderable after the refresh" "$(propq PlaylistPage reorderable 'd[0]')" False
echo >"$W/ytm/hold"

# the rest arrives but reading the whole list again fails: the page ends cut, with its toast
drop_kept
restart_window
echo CONT:own_ >"$W/ytm/hold"
ui open playlist "$own"
wait_until "the first page of the playlist" 25 own_partial
drop_kept
echo VLPLheadlessRoadMix >"$W/ytm/hold"
wait_until "the failed second read to end as cut" 150 own_cut
fact "a failed second read ends the loading" "$(propq PlaylistPage loadingMore 'd[0]')" False
echo >"$W/ytm/hold"
[ "$failed" = 0 ]
