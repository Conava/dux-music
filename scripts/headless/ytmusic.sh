# YouTube Music against the fake server (fakeytmusic.py): sign in with pasted cookies, the library syncs, a catalog album
# found by search plays through the loopback proxy, an artist's page lists only the artist's own playlists and one of
# them opens, a like and a playlist edit reach the service, an expired session asks to sign in again, no cookie in a
# log. Needs YTM=1.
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
has_track() { rpc browse.tracks "{\"library\":\"$lib\",\"limit\":500}" | grep -q "\"$1\""; }
is_playing() { [ "$(rpc player.status '{}' | jsonq 'd["state"]')" = playing ]; }
position() { rpc player.status '{}' | jsonq 'd["position"]'; }
position_over() { python3 -I -c 'import sys; sys.exit(not float(sys.argv[1]) > float(sys.argv[2]))' "$(position)" "$1"; }
rows() { ask props TrackRow track | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)))'; }
rows_are() { [ "$(rows)" -ge "$1" ]; }
online_found() { ask props .searchGroup online | grep -q '"[^"]'; }
# the writer's temporary files start with a dot
saved() { find "$W/saved" -name '*.opus' -not -name '.*' | wc -l; }
state_is() { [ "$(ytstate "$1")" = True ]; }
# the source reuses a library snapshot younger than 15 s, so a rescan right after a change may miss it: ask again every 16 s
rescan_at=0

# 2. sign in with pasted cookies and add the library
ui settings libraries
settle 2
fact "Add source found" "$([ "$(ask press "Add source" 0)" -ge 1 ] && echo 1)" 1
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
fact "the saved albums only" "$(rpc browse.albums "{\"library\":\"$lib\"}" | jsonq 'sorted(a["name"] for a in d)')" "['First Light', 'Night Signals']"
fact "artists of the library" "$(rpc browse.artists "{\"library\":\"$lib\"}" | jsonq 'sorted(a["name"] for a in d)')" "['Aurora Vale', 'Copper Lane']"
fact "playlists, the own one editable" "$(rpc playlists.list "{\"library\":\"$lib\"}" | jsonq 'sorted((p["name"], p["readOnly"]) for p in d)')" "[('Road Mix', False), ('Sunday Sessions', True)]"
fact "the catalog-only album is not in the library" "$(has_track headless401 && echo yes || echo no)" no
ui closeSettings

# 3. catalog search: the service's results join the groups of their kind, with its badge
ui go search
settle 1
ui focusSearch
wtype -M ctrl -k a -m ctrl
wtype night
wait_until "the online search results" 30 online_found
settle 1
shot ytm-search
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

# an artist's page lists the artist's own playlists, and one opens
artist=UCheadlessAurora0001
# the other shelves come from later requests and push the playlists down
shelves_in() { for s in "All songs" "EPs and singles" "Aurora Vale Essentials"; do [ -n "$(ask textPoint "$s")" ] || return 1; done; }
ui open artist "$lib:$artist"
wait_until "the artist's shelves" 45 shelves_in
read -r wx wy < <(winat)
pointer m "$((wx + 600))" "$((wy + 400))"
pointer w 30
settle 1
shot ytm-artist-playlists
fact "the featured playlist is left out" "$(ask textPoint "Late Night Mix")" ""
read -r x y < <(ask textPoint "Aurora Vale Essentials")
wclick "$x" "$y"
wait_until "the playlist's page" 15 ask_is "playlist/$lib:OLAK5uy_songsar1headless" route
settle 1
shot ytm-artist-playlist-open

# 4. a liked catalog song is in Favorites and the library at once, and still there after the next sync
favorite() { rpc marks.favorites '{}' | jsonq '"'"$1"'" in [t["id"] for t in d["tracks"]]'; }
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless401\",\"favorite\":true}" >/dev/null
fact "the like in Favorites before a sync" "$(favorite headless401)" True
fact "the liked song as a library row before a sync" "$(has_track headless401 && echo yes || echo no)" yes
wait_until "the like at the service" 30 state_is '"headless401" in d["liked"]'
# 5. a playlist rename and an added track reach the service
own=$(rpc playlists.list "{\"library\":\"$lib\"}" | jsonq '[p["id"] for p in d if not p["readOnly"]][0]')
rpc playlists.update "{\"library\":\"$lib\",\"id\":\"$own\",\"name\":\"Road Trip\",\"add\":[\"headless103\"]}" >/dev/null
wait_until "the playlist edit at the service" 30 state_is "d['playlists']['$own']['name'] == 'Road Trip' and d['playlists']['$own']['tracks'][-1][1] == 'headless103'"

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
