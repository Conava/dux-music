# YouTube Music end to end against the fake server (fakeytmusic.py): nothing of it shows before a library exists, the
# sign-in dialog takes pasted cookies, the saved library syncs, a catalog album found by search plays through the
# loopback proxy, a like shows in Favorites at once and reaches the service, a playlist edit reaches it, Start radio,
# streams refused with the bot check (the reason on screen, few requests, playback back by itself), a recommendation
# shelf and Explore, the live album kept and saved through the window (the icon button, the page menu, the picked,
# cancelled and fixed folders, Stop downloading, Open folder), an offline rule and a save rule give copies and tagged files, and an expired
# session asks to sign in again. Needs YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
# headless-timeout: 900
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
# the library's id once it is added
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
# libfield EXPR: an expression on the YouTube Music library's entry `l` of libraries.list
libfield() { rpc libraries.list '{}' | jsonq "[$1 for l in d if l['kind'] == 'ytmusic'][0]"; }
in_settings() { [ "$(ask shown "$1")" -ge 1 ]; }
shelf_titled() { ask props ShelfHeader title | grep -q "\"$1\""; }
chip_shown() { ask props TagChip tag | grep -q "\"$1\""; }
has_track() { rpc browse.tracks "{\"library\":\"$lib\",\"limit\":500}" | grep -q "\"$1\""; }
is_playing() { [ "$(rpc player.status '{}' | jsonq 'd["state"]')" = playing ]; }
position() { rpc player.status '{}' | jsonq 'd["position"]'; }
position_over() { python3 -I -c 'import sys; sys.exit(not float(sys.argv[1]) > float(sys.argv[2]))' "$(position)" "$1"; }
rows() { ask props TrackRow track | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)))'; }
rows_are() { [ "$(rows)" -ge "$1" ]; }
online_found() { ask props .searchGroup online | grep -q '"[^"]'; }
pick_main() { [ "$(ask pickMain "$1")" = true ]; }
shelf_filled() { ask shelves | grep -q '^recommendation shown [1-9]'; }
copies() { [ "$(rpc cache.list "{\"library\":\"$lib\"}" | jsonq 'len(d)')" -ge "$1" ]; }
# the writer's temporary files start with a dot
saved() { find "$W/saved" -name '*.opus' -not -name '.*' | wc -l; }
saved_file() { find "$W/saved" -name "$1" -not -name '.*' | head -1; }
saved_are() { [ "$(saved)" -ge "$1" ]; }
state_is() { [ "$(ytstate "$1")" = True ]; }
# the source reuses a library snapshot younger than 15 s, so a rescan right after a change may miss it: ask again every 16 s
rescan_at=0
rescanned() {
    local now
    now=$(date +%s)
    if [ $((now - rescan_at)) -ge 16 ]; then
        rescan_at=$now
        rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
    fi
    "$@"
}

# 1. before the library exists
ui go search
settle 1
ui focusSearch
wtype night
settle 1.5
fact "Search has no online results" "$(ask props SearchPage catalogActive)" "[false]"
fact "no library offers the catalog, recommendations or Explore" "$(ask onlineLibraries)" '{"catalog":[],"recommendations":[],"explore":[]}'
fact "the service saw no request" "$(ytstate 'd["calls"]')" "{}"

# 2. sign in with pasted cookies and add the library
ui settings libraries
settle 2
fact "Add library found" "$([ "$(ask press "Add library" 0)" -ge 1 ] && echo 1)" 1
settle 1
shot ytm-kinds
fact "the kind cards offer YouTube Music" "$([ "$(ask press "YouTube Music" -1)" -ge 1 ] && echo 1)" 1
wait_until "the Paste cookies button" 10 in_settings "Paste cookies"
fact "the Log in step takes no name" "$(in_settings "Name (optional)" && echo yes || echo no)" no
shot ytm-signin-step
# the clipboard holds no cookie, so the paste field opens
ask press "Paste cookies" 0 >/dev/null
settle 1
shot ytm-paste-step
wtype "SAPISID=headless; SID=x"
settle 0.5 150
fact "Import found" "$([ "$(ask press Import -1)" -ge 1 ] && echo 1)" 1
wait_until "Signed in as Headless" 30 in_settings "Signed in as Headless, headless@example.com"
shot ytm-signin-done
ask press Add -1 >/dev/null
wait_until "the library to be added" 30 has_library
wait_until "the Add pages step" 10 in_settings "Home shelves"
shot ytm-offer
ask press Skip -1 >/dev/null
settle 1
fact "Skip closes the dialog" "$(in_settings "Home shelves" && echo yes || echo no)" no
lib=$(library)
fact "library name" "$(libfield 'l["name"]')" "YouTube Music"
fact "library account" "$(libfield 'l["config"].get("account")')" "Headless"
fact "library identity" "$(libfield 'l["config"].get("username")')" "@headless"
synced() { [ "$(libfield 'l.get("synced", False)')" = True ]; }
wait_until "the first sync" 120 synced
fact "the session is not in the library list" "$(rpc libraries.list '{}' | grep -c SAPISID)" 0
fact "capabilities" "$(libfield 'sorted(set(l["capabilities"]) & {"playlistEdit", "favorites", "onlineCatalog", "recommendations", "explore", "radio", "saveFiles"})')" "['explore', 'favorites', 'onlineCatalog', 'playlistEdit', 'radio', 'recommendations', 'saveFiles']"
fact "the saved albums only" "$(rpc browse.albums "{\"library\":\"$lib\"}" | jsonq 'sorted(a["name"] for a in d)')" "['First Light', 'Night Signals']"
fact "artists of the library" "$(rpc browse.artists "{\"library\":\"$lib\"}" | jsonq 'sorted(a["name"] for a in d)')" "['Aurora Vale', 'Copper Lane']"
fact "playlists, the own one editable" "$(rpc playlists.list "{\"library\":\"$lib\"}" | jsonq 'sorted((p["name"], p["readOnly"]) for p in d)')" "[('Road Mix', False), ('Sunday Sessions', True)]"
fact "the catalog-only album is not in the library" "$(has_track headless401 && echo yes || echo no)" no
# the kind allows one library: its card is greyed out and can't be chosen
ask press "Add library" 0 >/dev/null
settle 1
fact "the YouTube Music card says Already added" "$(in_settings "Already added" && echo yes || echo no)" yes
shot ytm-already-added
ask press "YouTube Music" -1 >/dev/null
settle 1
fact "a greyed card stays on the cards" "$(in_settings "Music folder" && echo yes || echo no)" yes
fact "a greyed card opens no Log in" "$(in_settings "Paste cookies" && echo yes || echo no)" no
wtype -k Escape
settle 1
fact "Escape closes the dialog" "$(in_settings "Music folder" && echo yes || echo no)" no
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
fact "the daemon refuses a second YouTube Music library" "$(rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" | grep -o kindAdded | head -1)" kindAdded
ui closeSettings
ui go albums
settle 3
shot ytm-albums

# a library artist opens the live page, not the local one
artist=UCheadlessCopper0002
ui open artist "$lib:$artist"
wait_until "the artist page" 15 ask_is "artist/$lib:$artist" route
live_done() { [ "$(ask props ArtistPage liveDone)" = "[true]" ]; }
wait_until "the live artist answer" 30 live_done
# the songs come with an answer of their own
artist_songs() { ask props ArtistPage shownSongs | grep -q '"id"'; }
wait_until "the artist's songs" 15 artist_songs
settle 1
fact "a library artist shows the live page" "$(ask props ArtistPage liveOnly)" "[true]"
shot ytm-artist

# 3. catalog search: the service's results join the groups of their kind, with its badge
ui go search
settle 1
ui focusSearch
wtype -M ctrl -k a -m ctrl
wtype night
wait_until "the online search results" 30 online_found
settle 1
shot ytm-search
search_groups() { ask props .searchGroup modelData | python3 -I -c 'import json, sys; print(" ".join("online " + g.split("@")[0] if "@" in g else g for g in json.load(sys.stdin)))'; }
fact "the service's albums are a group of their own" "$(search_groups | grep -c 'online albums')" 1
fact "the badge shows the service" "$(ask props LibraryBadge kind | python3 -I -c 'import json, sys; print(sorted(set(json.load(sys.stdin))))')" "['ytmusic']"
fact "the search reached the service" "$(ytstate '"search" in d["calls"]')" True

# the catalog-only album opens as a live page and plays through the proxy
album=MPREb_headlessNightGarden
ui open album "$lib:$album"
wait_until "the live album page" 15 ask_is "album/$lib:$album" route
wait_until "the live album's tracks" 30 rows_are 3
settle 1
shot ytm-album-live
playing_from='{"kind":"album","library":"'"$lib"'","id":"'"$album"'","name":"Night Garden"}'
rpc player.play "{\"tracks\":[{\"library\":\"$lib\",\"id\":\"headless401\"},{\"library\":\"$lib\",\"id\":\"headless402\"},{\"library\":\"$lib\",\"id\":\"headless403\"}],\"index\":0,\"origin\":$playing_from}" >/dev/null
wait_until "playback of the catalog track" 30 is_playing
wait_until "the position to advance" 30 position_over 1.5
wait_until "the position to keep advancing" 20 position_over "$(awk -v p="$(position)" 'BEGIN { print p + 1.5 }')"
fact "the playing track" "$(rpc player.status '{}' | jsonq 'd["track"]["title"]')" Greenhouse
fact "the media came through the range parameter" "$(ytstate '"mediaRangeHeader" not in d["calls"] and d["calls"].get("media", 0) > 0')" True
shot ytm-playing

# 4. a liked catalog song is in Favorites and the library at once, and still there after the next sync
favorite() { rpc marks.favorites '{}' | jsonq '"'"$1"'" in [t["id"] for t in d["tracks"]]'; }
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless401\",\"favorite\":true}" >/dev/null
fact "the like in Favorites before a sync" "$(favorite headless401)" True
fact "the liked song as a library row before a sync" "$(has_track headless401 && echo yes || echo no)" yes
wait_until "the like at the service" 30 state_is '"headless401" in d["liked"]'
last_scan() { libfield 'l.get("lastScan", 0)'; }
scanned_after() { [ "$(last_scan)" -gt "$1" ]; }
scan_before=$(last_scan)
rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
wait_until "the sync after the like" 90 scanned_after "$scan_before"
fact "the like in Favorites after a sync" "$(favorite headless401)" True

# 4b. one query with matches on both sides: the libraries' songs and the service's are groups of their own, the
# libraries' first, and an artist both hold shows once, with its library's badge
ui go search
settle 1
ui focusSearch
wtype -M ctrl -k a -m ctrl
wtype violet
wait_until "the online results for violet" 30 online_found
settle 1
artist_tiles() { ask props MediaTile item | python3 -I -c 'import json, sys; k = json.loads(sys.argv[1]); print([(a["name"], a.get("live", False)) for kind, a in zip(k, json.load(sys.stdin)) if kind == "artist"])' "$(ask props MediaTile kind)"; }
artist_badges() { ask props MediaTile showLibrary | python3 -I -c 'import json, sys; k = json.loads(sys.argv[1]); print([b for kind, b in zip(k, json.load(sys.stdin)) if kind == "artist"])' "$(ask props MediaTile kind)"; }
fact "the artist shows once" "$(artist_tiles)" "[('Violet Ember', False)]"
fact "and carries the badge" "$(artist_badges)" "[True]"
fact "the groups by fit, the libraries' before the service's" "$(search_groups)" "top tracks online tracks albums artists"
shot ytm-search-mixed
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=700,y=1000})" >/dev/null
settle 2
fact "the artist shows in a narrow window" "$(artist_tiles)" "[('Violet Ember', False)]"
shot ytm-search-mixed-narrow
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2

# 5. a playlist rename and an added track reach the service
own=$(rpc playlists.list "{\"library\":\"$lib\"}" | jsonq '[p["id"] for p in d if not p["readOnly"]][0]')
rpc playlists.update "{\"library\":\"$lib\",\"id\":\"$own\",\"name\":\"Road Trip\",\"add\":[\"headless103\"]}" >/dev/null
wait_until "the playlist edit at the service" 30 state_is "d['playlists']['$own']['name'] == 'Road Trip' and d['playlists']['$own']['tracks'][-1][1] == 'headless103'"

# 6. Start radio plays the radio with the radio origin
ui startRadio "$lib" headless401 Greenhouse
radio_queued() { [ "$(rpc queue.list '{}' | jsonq 'len(d["items"])')" -ge 12 ]; }
wait_until "the radio in the queue" 30 radio_queued
fact "the radio's origin" "$(rpc queue.list '{}' | jsonq 'd["origin"]["kind"]')" radio
fact "the radio starts with its seed" "$(rpc queue.list '{}' | jsonq 'd["items"][0]["track"]["id"]')" headless401

# 6b. the service refuses every stream as a bot: the reason shows, the queue stays where it is, further plays and
# lookups ahead ask next to nothing, and a play works again soon after the service does, without a restart
player_calls() { ytstate 'd["calls"].get("player", 0)'; }
said() { ask notices | grep -q "YouTube refused this connection"; }
play_code() { rpc player.play "{\"tracks\":[{\"library\":\"$lib\",\"id\":\"headless203\"},{\"library\":\"$lib\",\"id\":\"headless303\"}],\"index\":0}" | python3 -I -c 'import json, sys; print(json.load(sys.stdin).get("code", "plays"))'; }
plays_again() { [ "$(play_code)" = plays ]; }
touch "$W/ytm/block"
calls_before=$(player_calls)
ui startRadio "$lib" headless203 Refused
wait_until "the reason on screen" 30 said
settle 0.5
shot ytm-refused
fact "one notice for one refused play" "$(ask notices | grep -c "YouTube refused this connection")" 1
fact "a refused play stops on its track" "$(rpc player.status '{}' | jsonq '(d["state"], d["index"])')" "('stopped', 0)"
fact "the code" "$(play_code)" botCheck
for _ in 1 2 3 4 5 6; do play_code >/dev/null; done
asked=$(($(player_calls) - calls_before))
fact "8 refused plays ask the player 5 times at most" "$([ "$asked" -le 5 ] && echo yes || echo "$asked")" yes
rm "$W/ytm/block"
wait_until "playback once the service answers again" 20 plays_again
wait_until "the track to play" 20 is_playing

# 7. a recommendation shelf from Add shelf, and Explore
fact "libraries with recommendations and Explore" "$(ask onlineLibraries)" "{\"catalog\":[\"$lib\"],\"recommendations\":[\"$lib\"],\"explore\":[\"$lib\"]}"
ui edit home
settle 2
# the Add shelf tile ends the page
pointer m 1280 900
for _ in 1 2 3 4 5 6; do
    pointer w 40
    sleep 0.2
done
settle 1
clicknamed "Add shelf"
settle 1
wait_until "the Quick picks row of Add shelf" 30 pick_main "Quick picks"
settle 1
shot ytm-add-shelf
clicknamed Done
wait_until "the Quick picks shelf on Home" 30 shelf_filled
settle 2
shot ytm-home
ui go explore
wait_until "Explore's trending songs" 30 shelf_titled "Trending"
wait_until "Explore's moods" 30 chip_shown Chill
settle 2
shot ytm-explore

# 8. an offline rule on the own playlist copies its tracks through the proxy
rpc cache.addRule "{\"library\":\"$lib\",\"kind\":\"playlist\",\"id\":\"$own\"}" >/dev/null
wait_until "the copies of the playlist" 120 copies 4
fact "copies by the playlist rule" "$(rpc cache.list "{\"library\":\"$lib\"}" | jsonq 'len(d)')" 4

# 8b. Add to cache and Download to folder on the live album, through the window: a held listing stands for a
# service that doesn't answer
source "$(dirname "$SCENARIO")/transfer.sh"
slow_on() { echo "$album" >"$W/ytm/hold"; }
slow_off() { rm -f "$W/ytm/hold"; }
keep_waits() { [[ "$(keep)" == Waiting* ]]; }
stall_on() { echo 4000 >"$W/ytm/slowmedia"; }
stall_off() { rm -f "$W/ytm/slowmedia"; }
transfer_journey album "$album" 3

# 9. a save rule for the favorites writes tagged files with covers: the 2 liked songs, the liked radio seed and the
# tracks of the 2 saved albums, 8 files
mkdir -p "$W/saved"
rpc save.addRule "{\"library\":\"$lib\",\"kind\":\"favorites\",\"folder\":\"$W/saved\"}" >/dev/null
wait_until "the saved files" 120 saved_are 8
fact "files for the likes and the saved albums" "$(saved)" 8
fact "an album track is named Artist/Album/NN Title" "$([ -s "$W/saved/Copper Lane/Night Signals/02 Late Train.opus" ] && echo yes || echo no)" yes
neon=$(saved_file '*Neon Rain.opus')
fact "the liked song is in its artist and album folder" "$(echo "$neon" | sed "s|^$W/saved/||; s|/[^/]*\$||")" "Copper Lane/Night Signals"
if command -v ffprobe >/dev/null; then
    fact "the file's title tag" "$(ffprobe -v error -show_entries format_tags=title:stream_tags=title -of default=nw=1:nk=1 "$neon" | head -1)" "Neon Rain"
    fact "the file has a cover" "$(ffprobe -v error -show_entries stream=codec_type -of csv=p=0 "$neon" | grep -c video | sed 's/^[1-9].*/yes/')" yes
else
    echo "skip the tag and cover of the saved file (no ffprobe)" >>"$W/out/facts.txt"
fi
# a like outside the saved albums is a new file
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless202\",\"favorite\":true}" >/dev/null
wait_until "the second like at the service" 30 state_is '"headless202" in d["liked"]'
wait_until "the file of the new like" 150 rescanned saved_are 9
fact "the new like's file" "$([ -n "$(saved_file '*Paper Kites.opus')" ] && echo yes || echo no)" yes

# 9b. a one-time save waits out a refusal with the reason on screen and finishes by itself once a track plays again;
# in AAC, as the Opus addresses of these tracks are known already
saving() { rpc save.status '{}' | jsonq "(d['running'] or {}).get('$1', '')"; }
save_waits() { [ "$(saving waiting)" = botCheck ]; }
saved_once() { [ "$(find "$W/once" -name '*.m4a' -not -name '.*' | wc -l)" = 3 ] && [ -z "$(saving total)" ]; }
mkdir -p "$W/once"
rpc save.setFormat '{"format":"aac"}' >/dev/null
touch "$W/ytm/block"
calls_before=$(player_calls)
rpc save.tracks "{\"tracks\":[\"$lib:headless203\",\"$lib:headless303\",\"$lib:headless202\"],\"folder\":\"$W/once\"}" >/dev/null
wait_until "the save to wait" 30 save_waits
ui settings downloads
wait_until "the reason in Downloads" 30 in_settings "Downloading paused"
settle 1
pointer m 1398 720
pointer m 1400 720
pointer w 60
settle 1
shot ytm-save-waits
fact "nothing is written while it waits" "$(find "$W/once" -type f | wc -l)" 0
# the second client is still held back since the refusal before
fact "three waiting tracks ask for one of them alone, once" "$(($(player_calls) - calls_before))" 1
# the rows say they wait, and a kept album's button too
rpc cache.addRule "{\"library\":\"$lib\",\"kind\":\"album\",\"id\":\"$album\"}" >/dev/null
TJ_KIND=album TJ_ID=$album
ui open album "$lib:$album"
for _ in $(seq 1 80); do
    keep_waits && break
    sleep 0.5
done
settle 1
shot ytm-keep-waits
echo "keep button while refused: $(keep)" >>"$W/out/facts.txt"
rpc cache.removeRule "{\"library\":\"$lib\",\"kind\":\"album\",\"id\":\"$album\"}" >/dev/null
ui go tracks
settle 2
shot ytm-save-waits-rows
ui settings downloads
settle 1
# only a play that asks the service ends the refusal, so it needs a song that nothing looked up ahead: one that joins the
# catalog now
for ext in webm m4a; do ln "$W/ytm/headless601.$ext" "$W/ytm/headlessAI2.$ext"; done
touch "$W/ytm/ai"
calls_before=$(player_calls)
rm "$W/ytm/block"
new_track_plays() { [ "$(rpc player.play "{\"tracks\":[{\"library\":\"$lib\",\"id\":\"headlessAI2\"}],\"index\":0}" | python3 -I -c 'import json, sys; print(json.load(sys.stdin).get("code", "plays"))')" = plays ]; }
wait_until "playback once the service answers again" 30 new_track_plays
fact "the play asked the service" "$([ "$(player_calls)" -gt "$calls_before" ] && echo yes || echo no)" yes
wait_until "the three files of the one-time save" 90 saved_once
fact "no hidden file is left" "$(find "$W/once" -name '.*' -type f | wc -l)" 0
if command -v ffprobe >/dev/null; then
    blue=$(find "$W/once" -name '*Blue Static.m4a')
    for tag in artist album album_artist track date; do
        fact "the saved file has the tag $tag" "$([ -n "$(ffprobe -v error -show_entries "stream_tags=$tag:format_tags=$tag" -of default=nw=1:nk=1 "$blue" | head -1)" ] && echo yes || echo no)" yes
    done
fi

# 10. an expired session asks to sign in again
touch "$W/ytm/refuse"
rpc libraries.retry "{\"library\":\"$lib\"}" >/dev/null
expired() { [ "$(libfield 'l.get("errorCode", "")')" = signInExpired ]; }
wait_until "the library to report the expired sign-in" 60 expired
ui settings "libraries/$lib"
wait_until "Sign in again on the library's page" 30 in_settings "Sign in again"
settle 1
shot ytm-expired

fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' SAPISID "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
