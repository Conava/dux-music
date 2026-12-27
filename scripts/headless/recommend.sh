# headless-online-notice
# headless-timeout: 720
# Recommendations and the switches for what is recorded and sent (YTM=1): an installation from before the switches is
# asked until Done, which alone confirms; the page Online Services & Data Collection dark, light and narrow,
# its one switch turning off everything online and bringing back only what was on, each switch reaching the daemon. Then a
# seeded history of made-up artists: the shelves with data show with a reason per item and those without don't, new
# releases of the account just connected among them, More like has another song in a new window, the
# counts carry reason, seed and ranking, Block artist and Suggest less of this artist act at once and come back with
# Undo, Settings lists a blocked artist, the shelves stay without similar artists from online, and nothing is stored
# with the history off.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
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
setting() { rpc settings.get '{}' | jsonq "d['settings'].get('$1')"; }
setting_is() { [ "$(setting "$1")" = "$2" ]; }
seen() { rpc services.seen '{}' | jsonq 'd["seen"]'; }
shown() { [ -n "$(ask rect "$1")" ]; }
gone() { ! shown "$1"; }
checked() { ask objectProp "$1" checked | tr -d '\n'; }
providers_on() { rpc lyrics.providers '{}' | jsonq 'sum(p["enabled"] for p in d if p["id"] != "server")'; }
[ -n "${YTM:-}" ] || { echo "run with YTM=1"; exit 1; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1300 900
ui pref settingsWindow '"inline"'

window_gone() { ! ask route; }
no_socket() { [ -z "$(ls "$XDG_RUNTIME_DIR"/dmusic*.sock 2>/dev/null)" ]; }
restart_app() {
    dp quit >/dev/null 2>&1
    wait_until "the window to quit" 20 window_gone
    wait_until "the daemon to quit" 20 no_socket
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_for_daemon
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    resize 1300 1000
    wait_until "the catalog" 30 ask_is true catalogLoaded
}

# 1. the one-time notice
wait_until "the notice" 15 shown choiceSimilarArtists
expect "nothing is confirmed while the notice shows" "$(seen)" False
expect "no YouTube Music row without its library" "$(ask rect choiceOnlineSearch)$(ask rect choiceReportPlays)" ""
shot notice
resize 480 900
shot notice-narrow
resize 1300 900
wtype -k Return
settle 1
expect "a stray Enter confirms nothing" "$(seen) $(shown choiceSimilarArtists && echo shown)" "False shown"
wtype -k Escape
wait_until "Escape to close the notice" 10 gone choiceSimilarArtists
expect "Escape confirms nothing" "$(seen)" False
restart_app
resize 1300 900
wait_until "the notice again at the next start" 15 shown choiceSimilarArtists
clicknamed Done
wait_until "the notice to go" 10 gone choiceSimilarArtists
expect "Done confirms it" "$(seen)" True

ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null

# 2. the settings page
scroll_to_end() { # the row sits below the fold
    pointer "$(printf 'm %s %s\nw 30' "$((wx + 800))" "$((wy + 500))")"
    settle 1.5
}
ui settings online
wait_until "the page" 10 shown allOnlineRow
wait_until "the rows of the YouTube Music library" 20 shown onlineSearchRow
settle 1
shot settings-dark
expect "plays to YouTube Music start off" "$(checked reportPlaysRow)" false
expect "the check for new releases starts on" "$(checked checkReleasesRow)" true
expect "skipping parts without music starts off" "$(ask objectProp skipNonMusicLink trailingBadge | tr -d '\n')" '"Off"'

# what has its settings elsewhere has no switch here, only a link to the page with it
toggles() { ask props DToggle text | jsonq '" / ".join(d)'; }
expect "the switches that live only here are there" "$(toggles | grep -c 'Similar artists')" 1
expect "no switch for a linked feature" "$(toggles | grep -oE 'Online lyrics|Look up artist info online|Discord Rich Presence|Show album cover|Scrobbling|Sync play queue|Skip parts without music' | tr '\n' ' ')" ""
page_is() { [ "$(ask settingsPage)" = "$1" ]; }
lands() { # LINK PAGE [ROW...]: the rows the page must show
    local link=$1 page=$2 row
    shift 2
    ui settings online
    wait_until "the page" 10 shown allOnlineRow
    ask settingsReveal "$link" >/dev/null
    settle 0.5
    clickrect "$link"
    wait_until "$link to open the page $page" 10 page_is "$page"
    for row in "$@"; do
        wait_until "$row on the page $page" 10 shown "$row"
    done
    settle 1
    shot "linked-$link"
}
lands lyricsLink lyrics onlineLyricsRow
lands artistInfoLink integrations artistInfoRow artistKeyRow
lands discordLink integrations discordRow discordCoverRow
lands scrobblingLink scrobble
lands skipNonMusicLink playback skipNonMusicRow
ui settings online
wait_until "the page" 10 shown allOnlineRow
settle 1
read -r x y w h _ <<<"$(ask rect allOnlineRow)"
read -r wx wy <<<"$(winat)"
pointer "$(printf 'm %s %s\nw 30' "$((wx + x + w / 2))" "$((wy + y + h / 2))")"
settle 1
shot settings-end
pointer "w -30"
settle 1
providers=$(providers_on)
clickrect allOnlineRow
wait_until "everything online to go off" 10 setting_is similarArtistsOnline False
settle 1
shot settings-off
for key in artistInfoOnline similarArtistsOnline onlineSearch checkNewReleases discordPresence reportPlays skipNonMusic; do
    expect "$key with online services off" "$(setting "$key")" False
done
expect "lyrics providers with online services off" "$(providers_on)" 0
expect "lyrics files still show" "$(setting lyrics)" True
expect "the history is still recorded" "$(setting recordHistory)" True
expect "a row says it can't be used" "$(ask rect similarArtistsRow | awk '{print $5}')" false
for link in lyricsLink artistInfoLink discordLink scrobblingLink skipNonMusicLink; do
    expect "$link still opens and reads off" "$(ask rect "$link" | awk '{print $5}') $(ask objectProp "$link" trailingBadge | tr -d '\n')" 'true "Off"'
done
ui settings integrations
wait_until "the Integrations page" 10 shown artistKeyRow
expect "the keys wait for the switch" "$(ask rect artistKeyRow | awk '{print $5}') $(ask objectProp artistKeyRow subtitle | tr -d '\n')" 'false "Turn on artist info first."'
settle 1
shot integrations-off
ui settings online
wait_until "the page" 10 shown allOnlineRow
settle 1
clickrect allOnlineRow
wait_until "what was on to come back" 10 setting_is similarArtistsOnline True
settle 1
expect "the lyrics providers are back" "$(providers_on)" "$providers"
expect "what was off stays off" "$(setting reportPlays) $(setting skipNonMusic)" "False False"
expect "Discord comes back" "$(setting discordPresence)" True

read -r wx wy <<<"$(winat)"
scroll_to_end
shot settings-data
clickrect recordHistoryRow
wait_until "the history to stop" 10 setting_is recordHistory False
expect "suggestion activity needs the history" "$(ask rect recordSuggestionsRow | awk '{print $5}')" false
clickrect recordHistoryRow
wait_until "the history to go on" 10 setting_is recordHistory True
pointer "w -30"
settle 1.5

look light
settle 1
shot settings-light
resize 480 900
shot settings-narrow
resize 1300 900
look dark

# a play reaches the account only once it is switched on
lib=$(rpc libraries.list '{}' | jsonq 'next(l["id"] for l in d if l["kind"] == "ytmusic")')
reported() { ytstate '" ".join(k + ":" + v for k, v in d["reports"])'; }
reason_is() { [ "$(rpc playreport.status '{}' | jsonq 'd["reason"]')" = "$1" ]; }
play_song() { rpc player.play "{\"tracks\":[{\"library\":\"$lib\",\"id\":\"$1\"}],\"index\":0}" >/dev/null; }
to_report_row() {
    ask settingsReveal reportPlaysRow >/dev/null
    settle 1
}
row_shot() { # NAME
    ui settings online
    wait_until "the page" 10 shown reportPlaysRow
    settle 1
    to_report_row
    shot "$1"
}
read -r wx wy <<<"$(winat)"
to_report_row
clickrect reportPlaysRow
wait_until "reporting to be on" 10 setting_is reportPlays True

# the account list names nobody: nothing is sent, and the row says so
touch "$W/ytm/nolist"
play_song headless401
wait_until "the account to be doubted" 60 reason_is uncertain
expect "nothing is sent to an account in doubt" "$(reported)" ""
row_shot settings-uncertain
dp stop >/dev/null 2>&1
rm "$W/ytm/nolist"
restart_app
read -r wx wy <<<"$(winat)"

play_song headless401
start_arrived() { [[ "$(reported)" == "playback:headless401 watchtime:headless401"* ]]; }
wait_until "the play to be reported" 60 start_arrived
dp stop >/dev/null 2>&1
history_read() { [ "$(ytstate 'd["calls"].get("historyReads", 0)')" = 2 ]; }
wait_until "the history to be read before and after" 20 history_read
expect "nothing speaks against it" "$(rpc playreport.status '{}' | jsonq 'd["reason"]')" ""
fact "reports: $(reported)"
row_shot settings-reporting

# a refused session
touch "$W/ytm/refuse"
play_song headless402
wait_until "the session to be refused" 60 reason_is signedOut
row_shot settings-signed-out
dp stop >/dev/null 2>&1
rm "$W/ytm/refuse"
to_report_row
clickrect reportPlaysRow
wait_until "reporting to be off" 10 setting_is reportPlays False

# 3. a history of made-up artists: four played in part lately, eight liked long ago, twenty never heard
expect "a Home nobody changed holds no suggestions beyond the default two" "$(ask homeShelves | tr ' ' '\n' | grep '^suggested' | tr '\n' ' ')" "suggested:newReleases suggested:discover "
artists=(Glasshouse Tidewater "Paper Lanterns" "Amber Fields" "Mira Quell" "Low Harbour" "Northbound Static" "Velvet Pines" "Salt Meridian" "Copper Finch"
    "Hollow Coast" "Juniper Vale" "Quiet Engines" "Marble Sundays" "Fern Atlas" "Lumen Drift" "Orchard Nine" "Silver Causeway" "Winter Arcade" "Yellow Bureau"
    "Chalk Harbor" "Dovetail" "Echo Orchard" "Faded Maps" "Granite Choir" "Hazel Radio" "Indigo Porch" "Kite Season" "Linen Skies" "Moth Parade" "Neon Heron" "Oak Signal")
for i in "${!artists[@]}"; do
    dir="$W/music/${artists[$i]}/Album $i"
    mkdir -p "$dir"
    for n in 1 2 3; do
        ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((200 + i * 20 + n)):duration=30" -metadata title="Song $i.$n" -metadata artist="${artists[$i]}" \
            -metadata album="Album $i" -metadata genre="Dream pop" -metadata date=2020 -metadata track="$n" "$dir/$n.flac" </dev/null
    done
done
local_library=$(rpc libraries.list '{}' | jsonq 'next(l["id"] for l in d if l["kind"] == "local")')
rpc libraries.scan "{\"library\":\"$local_library\"}" >/dev/null
all_tracks() { rpc browse.tracks "{\"library\":\"$local_library\"}"; }
track_count() { all_tracks | jsonq 'len(d["tracks"] if isinstance(d, dict) else d)'; }
scanned() { [ "$(track_count)" -ge 104 ]; }
wait_until "the made-up artists" 60 scanned
all_tracks | python3 -I -c '
import json, sys, time
d = json.load(sys.stdin)["result"]
tracks = {t["title"]: t for t in (d["tracks"] if isinstance(d, dict) else d)}
now, day = int(time.time()), 86400
plays = [[now - ago * day - i * 60, tracks[f"Song {i}.{n}"], "album"] for i in range(4) for n in (1, 2) for ago in (1, 3, 6, 9, 12)]
plays += [[now - ago * day - i * 60, tracks[f"Song {i}.{n}"], "album"] for i in range(4, 12) for n in (1, 2) for ago in range(180, 240, 8)]
json.dump(plays, sys.stdout)' | seed_plays
restart_app
expect "the notice shows once" "$(ask rect choiceSimilarArtists)" ""

suggested() { # SHELF...: a Home of these shelves
    local json= which
    for which in "$@"; do
        json="$json${json:+,}{\"id\":\"s-$which\",\"type\":\"suggested\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"shelf\":\"$which\",\"layout\":\"carousel\",\"size\":\"m\"}}"
    done
    ui surface home "{\"zones\":{\"shelves\":[$json]}}"
}
shelf_shown() { ask shelves | grep -q "^suggested:$1 shown [1-9]"; }
suggested keepListening because discover newReleases forgotten timeOfDay weekly
go home
for which in keepListening because discover newReleases forgotten; do
    # what the new account's artists released is read a minute or two after a start
    wait_until "the shelf $which" 150 shelf_shown "$which"
done
settle 2
ask shelves | cut -d' ' -f1-3 >>"$W/out/facts.txt"
expect "a shelf without data isn't there" "$(ask shelves | grep -c '^suggested:timeOfDay hidden')" 1
expect "Discover has songs only" "$(rpc recs.home '{}' | jsonq 'sorted({i["kind"] for s in d["shelves"] if s["id"] == "discover" for i in s["items"]})')" "['track']"
expect "and none that is a favorite or was played" "$(rpc recs.home '{}' | jsonq '[i["title"] for s in d["shelves"] if s["id"] == "discover" for i in s["items"] if i.get("favorite") or i.get("playCount")]')" "[]"
check_text() { [ "$(ask mainShown "$1")" -ge 1 ]; }
wait_until "the shelves on screen" 5 check_text "Keep listening"
for repeated in "Played lately" "Similar" "Not played yet" "Not played lately"; do
    expect "no card repeats its shelf: $repeated" "$(ask mainShown "$repeated" | tr -d '\n')" 0
done
seed_name() { rpc recs.home '{}' | jsonq 'next((s["seed"]["name"] for s in d["shelves"] if s["id"] == "because"), "")'; }
seed=$(seed_name)
expect "the shelf is named after its seed" "$(ask mainShown "More like $seed" | tr -d '\n')" 1
shot home-dark
ui scrollToEnd
settle 1.5
shot home-dark-end
look light
settle 1
shot home-light-end
resize 480 1000
shot home-narrow
resize 1300 1000
look dark

# what was seen carries why it was there
suggested discover because
settle 2
read -r wx wy <<<"$(winat)"
pointer m "$((wx + 300))" "$((wy + 800))"
sleep 0.3
pointer m "$((wx + 320))" "$((wy + 810))"
sleep 3
go stats
seen_stored() { [ -n "$(query 'SELECT 1 FROM suggestions WHERE shelf = "recs-discover"')" ]; }
wait_until "the suggestions to be stored" 15 seen_stored
expect "each names the ranking" "$(query 'SELECT count(*) FROM suggestions WHERE shelf IN ("recs-discover", "recs-because") AND policy = 0')" 0
expect "and its reason and seed" "$(query 'SELECT DISTINCT reason, seed_kind, seed_id != "" FROM suggestions WHERE shelf = "recs-because"')" "because track 1"

# 4. less of an artist and none at all, both with Undo
go home
settle 1
hidden() { rpc blocked.list '{}' | jsonq 'len(d["artists"])'; }
hidden_is() { [ "$(hidden)" = "$1" ]; }
on_home() { ask shelves | grep -q "$1"; }
off_home() { ! on_home "$1"; }
undo_shown() { [ -n "$(ask namedAll Undo)" ]; }
undo_gone() { ! undo_shown; }
menu_has() { ask menuEntries | grep -q "\"$1\""; }
menu_closed() { [ "$(ask menuEntries)" = "[]" ]; }
open_tile_menu() {
    read -r px py tile _ < <(ask tilePoint track "")
    rclick "$((wx + px))" "$((wy + py))"
    wait_until "the menu" 10 menu_has "$1"
    settle 0.6
}
choose() { # LABEL: a row of the open menu, by its place among the entries, with the keyboard
    local at
    at=$(ask menuEntries | python3 -I -c 'import json, sys; print([e["text"] for e in json.load(sys.stdin)].index(sys.argv[1]))' "$1")
    for _ in $(seq 0 "$at"); do wtype -k Down; done
    wtype -k Return
    wait_until "the menu to close" 5 menu_closed
}
open_tile_menu "Block artist"
shot menu
choose "Block artist"
wait_until "the artist's tile to go" 10 off_home "$tile"
wait_until "the daemon to block the artist" 10 hidden_is 1
shot blocked
clicknamed Undo
wait_until "the artist to come back" 15 on_home "$tile"
wait_until "Undo to unblock at the daemon" 10 hidden_is 0
wait_until "the toast to go" 10 undo_gone
open_tile_menu "Suggest less of this artist"
choose "Suggest less of this artist"
wait_until "the toast" 5 undo_shown
wait_until "less of the artist today" 15 off_home "$tile"
expect "less doesn't block" "$(hidden)" 0
clicknamed Undo
wait_until "the suggestion to come back" 15 on_home "$tile"
wait_until "the toast to go" 10 undo_gone
open_tile_menu "Block artist"
choose "Block artist"
wait_until "the artist blocked again" 10 off_home "$tile"
wait_until "the daemon to block it again" 10 hidden_is 1
ui settings online
wait_until "the page" 10 shown allOnlineRow
name=$(rpc blocked.list '{}' | jsonq 'd["artists"][0]["artist"]')
wait_until "the blocked artist in Settings" 10 check_text "$name"
read -r wx wy <<<"$(winat)"
pointer m "$((wx + 800))" "$((wy + 600))"
for _ in 1 2 3 4 5 6; do pointer w 5; sleep 0.1; done
settle 1
shot settings-blocked
clicknamed Unblock
wait_until "the artist unblocked" 10 hidden_is 0

# 5. without the online source the shelves still come from the library
rpc settings.set '{"similarArtistsOnline":false}' >/dev/null
restart_app
go home
wait_until "Discover without similar artists" 60 shelf_shown discover
wait_until "More like without similar artists" 60 shelf_shown because
again=$(seed_name)
[ -n "$again" ] && [ "$again" != "$seed" ] && fact "ok   another window has another song: $seed, then $again" || fail "the new window has More like '$again' again"

# 6. off means off: with the history off nothing heard or seen is stored, with it on the same steps are
counts() { query 'SELECT (SELECT count(*) FROM listens), (SELECT sum(shown) FROM suggestions)'; }
listen_and_look() {
    dp play "$W/music/Glasshouse" >/dev/null
    sleep 3
    dp next >/dev/null
    go stats
    settle 1
    go home
    pointer m "$((wx + 300))" "$((wy + 800))"
    sleep 0.3
    pointer m "$((wx + 320))" "$((wy + 810))"
    sleep 3
    go stats
    sleep 2
}
before=$(counts)
listen_and_look
check_more() { [ "${1% *}" -lt "${2% *}" ] && [ "${1#* }" -lt "${2#* }" ]; }
check_more "$before" "$(counts)" && fact "ok   the history grows while it is on" || fail "the history doesn't grow while it is on: $before, $(counts)"
dp stop >/dev/null 2>&1
rpc settings.set '{"recordHistory":false}' >/dev/null
sleep 1
before=$(counts)
listen_and_look
expect "nothing is recorded with the history off" "$(counts)" "$before"

[ "$failed" = 0 ]
