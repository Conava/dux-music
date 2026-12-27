# Starting something shows it at once, and a shelf that gains an album keeps the tiles it has. Against the fake YouTube Music, whose stream lookups (the "slow" file) and
# album browses (the "hold" file) can be held back, a tile's play button moves the playing plate, the bar, the queue
# and the context to the new pick within SEEN_MAX (400 ms), with the loading state on. Legs: the first start with
# nothing ever loaded and its tracks still unknown (the bar shows the album itself, no track marked, no heart); a
# stream lookup held back; a second start while the first's tracks are held, whose late answer changes nothing; Next
# while a start loads; a synced album's queue while its stream loads, and replaying the album whose first track
# plays; an empty playlist, which gives the old state back with a toast; a track row; and a refused start (the bot
# check), which ends on the failed track stopped as the daemon says. Needs YTM=1; run it with both backends
# (DMUSIC_BACKEND=builtin).
# headless-timeout: 600
failed=0
SEEN_MAX=${SEEN_MAX:-400}
SLOW=${SLOW:-4000}
fact() { echo "$1" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
if [ -z "${YTM:-}" ]; then
    fail "needs YTM=1"
    exit 1
fi
# jsonq EXPR: a Python expression on the JSON read from stdin as `d`; rjq on its "result"
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin)
print(eval(sys.argv[1]))' "$1"; }
rjq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
library() { rpc libraries.list '{}' | rjq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
synced() { [ "$(rpc libraries.list '{}' | rjq '[l.get("synced", False) for l in d if l["kind"] == "ytmusic"][0]')" = True ]; }
shelf_filled() { ask shelves | awk '$1 == "suggested:newReleases" && $3 > 0' | grep -q .; }
status() { rpc player.status '{}' | rjq "$1"; }
# window_state: what the window shows, as JSON: its pickState and the titles of the tiles with the plate
window_state() { python3 -I -c 'import json, sys
d = json.loads(sys.argv[1]); d["plates"] = [p for p in sys.argv[2].split(";") if p]; print(json.dumps(d))' "$(ask pickState)" "$(ask playingTiles)"; }
# label_of TITLE: the accessible name of the tile titled TITLE ("Title, Album, Artist")
label_of() { ask props MediaTile label | python3 -I -c 'import json, sys
print(next((l for l in json.load(sys.stdin) if l.startswith(sys.argv[1] + ", ")), ""))' "$1"; }
tile_shown() { [ -n "$(label_of "$1")" ]; }
# press_play TITLE: hovers the tile, presses its play button and notes the time
press_play() {
    local x y w h wx wy
    read -r x y w h < <(ask namedAll "$(label_of "$1")" | sed -n 1p)
    [ -n "$x" ] || {
        fail "no tile $1 (tiles: $(ask props MediaTile label))"
        return 1
    }
    read -r wx wy < <(winat)
    pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
    sleep 0.5
    read -r x y w h < <(ask namedAll "Play $1" | sed -n 1p)
    [ -n "$x" ] || {
        fail "no play button on $1"
        return 1
    }
    wclick "$((x + w / 2))" "$((y + h / 2))"
    CLICKED=$((${EPOCHREALTIME/./} / 1000))
}
# seen NAME EXPR: EXPR, a Python expression over the window's state `d`, holds SEEN_MAX ms after the click
seen() {
    local left=$((SEEN_MAX - (${EPOCHREALTIME/./} / 1000 - CLICKED)))
    [ "$left" -gt 0 ] && command sleep "$(awk -v m="$left" 'BEGIN { print m / 1000 }')"
    later "$1" "$2"
}
# later NAME EXPR: EXPR holds now
later() {
    local got
    got=$(window_state | jsonq "$2")
    if [ "$got" = True ]; then fact "ok   $1"; else fail "$1 ($2 is $got in $(window_state))"; fi
}
playing() { [ "$(status 'd["state"]')" = playing ] && [ "$(status 'd["loading"]')" = False ]; }
# the daemon keeps playing the old track until the new start's tracks are known
playing_album() { playing && [ "$(ask pickState | jsonq "d['key'] != '' and d['context'].endswith('$1')")" = True ]; }
stopped() { [ "$(status 'd["state"]')" = stopped ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
touch "$W/ytm/more"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | rjq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 has_library
wait_until "the first sync" 120 synced
# the shelf's order is random, so it stands alone as a grid that shows all its releases
ui surface home '{"zones":{"shelves":[{"id":"new","type":"suggested","hidden":false,"placement":"auto","options":{"shelf":"newReleases","layout":"grid","size":"m"}}]}}'
go home
wait_until "the service shelves" 60 shelf_filled
# the releases are read one artist at a time, and each one can reorder the shelf
tiles() { [ "$(ask props MediaTile label | jsonq 'len(d)')" = "$1" ]; }
wait_until "all the new releases" 90 tiles 14
settle 2
shot pick-home
queue_len() { ask pickState | jsonq 'len(d["queue"])'; }
rows_at_least() { [ "$(ask props TrackRow track | jsonq 'len(d)')" -ge "$1" ]; }
rows_marked() { ask props TrackRow isCurrent | jsonq 'd.count(True)'; }
notices_say() { ask notices | grep -c "$1"; }

# 0. a shelf that gains an album keeps the tiles it has: a new one under a resting pointer has no play button yet,
# and a click there opens the album instead
artist="{\"library\":\"$(library)\",\"artist\":\"Jade Orchard\"}"
rpc blocked.addArtist "$artist" >/dev/null
wait_until "the blocked artist's release to leave" 30 tiles 13
tile=$(ask tileObject "New Light 8")
rpc blocked.removeArtist "$artist" >/dev/null
wait_until "the release to come back" 30 tiles 14
[ -n "$tile" ] && [ "$(ask tileObject "New Light 8")" = "$tile" ] || fail "the shelf rebuilt its tiles when it gained an album"

# 1. the very first start, nothing ever loaded, its album's tracks held back: the album shows as playing, loading
echo NewLight01 >"$W/ytm/hold"
press_play "New Light 1"
seen "the plate is on the new album" "d['plates'] == ['New Light 1']"
seen "the bar shows the album itself, loading, with no track marked and no heart" "d['key'] == '' and d['title'] == 'New Light 1' and d['loading'] and d['pending'] and d['position'] == 0"
shot pick-unknown
rm -f "$W/ytm/hold"
wait_until "the first album to play" 60 playing
settle 1
first=$(ask pickState | jsonq 'd["key"]')
later "the first album carries the plate, its track is marked" "d['plates'] == ['New Light 1'] and d['key'] != '' and not d['pending'] and len(d['queue']) == 2 and d['queue'][0] == '$first'"

# 1b. a synced album (first after the start: a stream looked up before this one would be cached and not wait): its queue shows while its stream loads, and replaying it marks its first track
go albums
wait_until "the albums" 30 tile_shown "First Light"
settle 1
echo "$SLOW" >"$W/ytm/slow"
press_play "First Light"
seen "a synced album's plate and queue show at once" "d['plates'] == ['First Light'] and len(d['queue']) >= 2 and d['index'] == 0 and d['loading']"
rm -f "$W/ytm/slow"
wait_until "the synced album to play" 60 playing
settle 1
ui open album "$(library):MPREb_headlessFirstLight"
settle 1.5
shot pick-album
wait_until "the album page rows" 60 rows_at_least 2
settle 1.5
echo "$SLOW" >"$W/ytm/slow"
clicknamed "Play"
CLICKED=$((${EPOCHREALTIME/./} / 1000))
seen "replaying the album keeps its first track marked and its queue" "d['index'] == 0 and len(d['queue']) >= 2 and d['key'] != ''"
[ "$(rows_marked)" = 1 ] || fail "replaying the album marks $(rows_marked) rows, wanted 1"
rm -f "$W/ytm/slow"
wait_until "the replay to play" 60 playing
settle 1

# off the tiles: one the pointer rests on is read ahead, and New Light 6 must be unknown in 7b
pointer m 1280 1000
go home
settle 2
# 2. a start while the stream lookup is held back
echo "$SLOW" >"$W/ytm/slow"
press_play "New Light 2"
seen "the plate moved to the new album" "d['plates'] == ['New Light 2']"
seen "the bar shows another track, loading, from position 0" "d['key'] not in ('$first', '') and d['loading'] and d['position'] == 0"
seen "the queue and context are the new album's" "d['key'] in d['queue'] and len(d['queue']) == 2 and d['index'] == 0 and d['context'].startswith('album:')"
shot pick-loading
second=$(ask pickState | jsonq 'd["key"]')

# 3. a second start while the first loads wins; the first one's lookup ends without a trace
press_play "New Light 3"
seen "the second start has the plate at once" "d['plates'] == ['New Light 3']"
shown_track() { [ "$(ask pickState | jsonq "d['key'] not in ('$second', '') and d['loading']")" = True ]; }
wait_until "the second start's track to show, loading" 10 shown_track
third=$(ask pickState | jsonq 'd["key"]')
rm -f "$W/ytm/slow"
wait_until "the third album to play" 60 playing_album NewLight03
settle 1
later "the first start's late answer changes nothing" "d['plates'] == ['New Light 3'] and d['key'] == '$third' and not d['loading']"
[ "$(status 'd["track"]["id"]')" = "${third#*:}" ] || fail "the daemon plays another track than the window shows"

# 4. the tracks of a start that was replaced arrive late: they start nothing
echo NewLight04 >"$W/ytm/hold"
press_play "New Light 4"
command sleep 0.5
press_play "New Light 5"
wait_until "the newer start to play" 60 playing_album NewLight05
settle 1
fifth=$(ask pickState | jsonq 'd["key"]')
rm -f "$W/ytm/hold"
command sleep 4
later "the held start's tracks arriving late don't take over" "d['plates'] == ['New Light 5'] and d['key'] == '$fifth' and not d['loading']"
[ "$(status 'd["track"]["id"]')" = "${fifth#*:}" ] || fail "the daemon plays another track than the window shows after the late tracks"

# 5. Next while a start loads: the next entry shows, and it plays
album7="$(library):MPREb_headlessNewLight07"
ui open album "$album7"
settle 1.5
wait_until "the album page rows" 60 rows_at_least 2
settle 1.5
echo "$SLOW" >"$W/ytm/slow"
read -r px py < <(ask trackPoint)
wclick "$px" "$py"
command sleep 0.6
clicknamed "Next"
CLICKED=$((${EPOCHREALTIME/./} / 1000))
seen "Next shows the album's second track" "d['index'] == 1 and d['key'] == d['queue'][1]"
rm -f "$W/ytm/slow"
wait_until "the second track to play" 60 playing
settle 1
later "the second track plays, not paused" "d['index'] == 1 and d['state'] == 'playing' and not d['loading']"
[ "$(status 'd["index"]')" = 1 ] || fail "the daemon isn't on the second track"
shot pick-next

# 7. an empty playlist: the old state is back at once, with the reason
rpc playlists.create "{\"library\":\"$(library)\",\"name\":\"Blank List\"}" >/dev/null
go playlists
have_blank() { [ -n "$(ask playlistId 'Blank List')" ]; }
wait_until "the new playlist" 30 have_blank
before=$(ask pickState | jsonq 'd["key"]')
ui playPlaylist "$(ask playlistId 'Blank List')"
command sleep 2
later "an empty playlist leaves the playing track as it was" "d['key'] == '$before' and d['plates'] == [] and not d['loading'] and not d['pending'] and d['state'] == 'playing'"
[ "$(notices_say 'empty')" -ge 1 ] || fail "no toast says the playlist is empty: $(ask notices)"
shot pick-empty

# 7b. a newer start failing is undone at once, although an older lookup is still open
go home
settle 2
before=$(ask pickState | jsonq 'd["key"]')
echo NewLight06 >"$W/ytm/hold"
press_play "New Light 6"
command sleep 0.5
ui playPlaylist "$(ask playlistId 'Blank List')"
command sleep 2
later "the empty playlist's failure restores the track at once" "d['key'] == '$before' and not d['loading'] and not d['pending'] and d['state'] == 'playing' and d['context'].startswith('album:')"
rm -f "$W/ytm/hold"
command sleep 3
later "the older start's tracks arriving late change nothing" "d['key'] == '$before' and not d['pending']"

# 8. a track row of an album page marks itself at once, while its stream is still looked up
album9="$(library):MPREb_headlessNewLight09"
ui open album "$album9"
settle 1.5
shot pick-album9
wait_until "the album page rows" 60 rows_at_least 2
settle 1.5
before=$(ask pickState | jsonq 'd["key"]')
echo "$SLOW" >"$W/ytm/slow"
read -r px py < <(ask trackPoint)
wclick "$px" "$py"
CLICKED=$((${EPOCHREALTIME/./} / 1000))
seen "the row's track is the bar's" "d['key'] != '$before' and d['key'] != '' and d['key'] in d['queue']"
[ "$(rows_marked)" = 1 ] || fail "rows marked: $(ask props TrackRow isCurrent)"
shot pick-row
rm -f "$W/ytm/slow"
wait_until "the row's track to play" 60 playing

# 9. a refused start: the failed track shows, stopped, and the window agrees with the daemon (last: the library is
# held for a while after a refusal)
go home
settle 2
touch "$W/ytm/block"
press_play "New Light 6"
seen "a refused start shows its album first" "d['plates'] == ['New Light 6']"
wait_until "the refused start to end" 60 stopped
settle 1
later "the window ends on what the daemon says" "not d['loading'] and d['key'].endswith(':$(status 'd["track"]["id"]')')"
shot pick-refused
rm -f "$W/ytm/block"

fact "scenario took $SECONDS s"
[ "$failed" = 0 ]
