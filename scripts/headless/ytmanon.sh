# headless-timeout: 600
# YouTube Music without an account against the fake server (fakeytmusic.py in its anonymous mode, which answers 401
# to any request carrying a session): the Log in step offers Without account, which adds the library at once and
# stores no session; its Add pages step offers its navigation entry and Search only, and
# the entry switched off there leaves the navigation; search (group and full page, and what an empty result says with online search off), the artist, album
# and playlist pages, radio, Explore and playback work; the heart stays in the app and reaches no service, a save rule on
# favorites writes its file, an offline rule keeps a public playlist, and an album, a playlist and an artist are saved
# as files; Home shows no service shelf but the setup card, whose Log in opens the library's sign-in; Subscribe is dimmed and says why; then a login from that card turns the
# same library into the account's: it syncs, keeps its id and, with Sync favorites on, sends its
# earlier heart, and Subscribe reaches the service. The Artists page has no Subscriptions section before the login, and
# shows the account's subscriptions after it.
# Needs YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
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
# SAPISID's value is the fake's secret, too common a word to search the logs for; SID carries one that is
sid="sidcanary$(od -An -N6 -tx1 /dev/urandom | tr -d ' \n')"
cookie="SAPISID=headless; SID=$sid"
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
libfield() { rpc libraries.list '{}' | jsonq "[$1 for l in d if l['kind'] == 'ytmusic'][0]"; }
in_settings() { [ "$(ask shown "$1")" -ge 1 ]; }
yes_no() { "$@" && echo yes || echo no; }
state_is() { [ "$(ytstate "$1")" = True ]; }
# a Python expression over the JSON list of `ask props TYPE PROP` as `d`
propq() { ask props "$1" "$2" | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$3"; }
propq_is() { [ "$(propq "$2" "$3" "$4")" = "$1" ]; }
subs_are() { [ "$(subs)" = "$1" ]; }
subs() { propq Shelf items 'sorted(a["name"] for a in d[0]) if d else []'; }
shelf_titled() { ask props ShelfHeader title | grep -q "\"$1\""; }
chip_shown() { ask props TagChip tag | grep -q "\"$1\""; }
rows() { ask props TrackRow track | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)))'; }
rows_are() { [ "$(rows)" -ge "$1" ]; }
online_found() { ask props .searchGroup online | grep -q '"[^"]'; }
is_playing() { [ "$(rpc player.status '{}' | jsonq 'd["state"]')" = playing ]; }
position() { rpc player.status '{}' | jsonq 'd["position"]'; }
position_over() { python3 -I -c 'import sys; sys.exit(not float(sys.argv[1]) > float(sys.argv[2]))' "$(position)" "$1"; }
synced() { [ "$(libfield 'l.get("synced", False)')" = True ]; }
notices() { ask notices | grep -c "$1"; }
notice_shown() { [ "$(notices "$1")" -ge 1 ]; }
favorite() { rpc marks.favorites '{}' | jsonq '"headless401" in [t["id"] for t in d["tracks"]]'; }
has_favorite() { [ "$(favorite)" = True ]; }
not_anonymous() { [ "$(libfield '"anonymous" in l["config"]')" = False ]; }
# the home shelves of the service that draw something, and the setup cards
service_shelves() { ask shelves | grep -c '^serviceShelf shown [1-9]'; }
cards() { ask countObjects serviceSetupCard; }
filled() { [ "$(service_shelves)" = 1 ]; }
saved() { find "$W/saved" -name '*.opus' -not -name '.*' | wc -l; }
saved_are() { [ "$(saved)" -ge "$1" ]; }
named() { [ -n "$(ask namedAll "$1")" ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
touch "$W/ytm/anonymous"

# 1. Add source, YouTube Music, Without account
ui settings libraries
settle 2
ask press "Add source" 0 >/dev/null
settle 1
ask press "YouTube Music" -1 >/dev/null
wait_until "the Log in step" 10 in_settings "Paste cookies"
wait_until "Without account" 10 in_settings "Without account"
fact "the Log in step still offers the three ways in" "$(in_settings "Sign in to YouTube Music" && in_settings "Share a browser's login" && echo yes || echo no)" yes
settle 1
shot anon-login-step
ask press "Without account" -1 >/dev/null
wait_until "the library to be added" 30 has_library
lib=$(library)
wait_until "the Add pages step" 15 in_settings "Navigation pages"
fact "no Home shelves group, as they need an account" "$(yes_no in_settings "Home shelves")" no
fact "Search is offered" "$(yes_no in_settings "Search YouTube Music")" yes
settle 1
shot anon-offer
ask press "Source page" 0 >/dev/null
wait_until "the navigation entry switched off" 5 ask_is 0 toggleOn "Source page"
ask press Done -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown "Navigation pages"
fact "the library is marked as without account" "$(libfield 'l["config"].get("anonymous")')" True
fact "its hearts stay in the app" "$(libfield 'l["config"].get("syncFavorites")')" False
fact "no identity is kept" "$(libfield '"username" in l["config"] or "account" in l["config"]')" False
fact "the capabilities need no account" "$(libfield 'sorted(l["capabilities"])')" "['artistReleases', 'artistSongs', 'catalogPages', 'cover', 'details', 'explore', 'favorites', 'lyrics', 'onlineCatalog', 'ping', 'radio', 'recommendations', 'saveFiles', 'saveFormat', 'shareLinks']"
fact "no sync option without a service" "$(libfield '"syncFavorites" in l')" False
fact "the entry switched off stays out of the navigation" "$(ask navEntries | tr ' ' '\n' | grep -c "^library:$lib\$")" 0
fact "the library row says Without account" "$(propq SettingsRow subtitle '[s for s in d if "Without account" in s][:1]')" "['YouTube Music · Without account']"
shot anon-libraries
ui settings "libraries/$lib"
settle 2
shot anon-library-page
ui closeSettings
settle 1

# 2. search: the group in the app's search and the full page
ui go search
settle 1
ui focusSearch
wtype night
wait_until "the online search results" 30 online_found
settle 1
shot anon-search
fact "the online groups carry the library's name" "$(ask props ShelfHeader tagText | grep -c '"YouTube Music"')" 1
ui open catalogSearch "$lib/tracks"
wait_until "the full search page" 10 ask_is "catalogSearch/$lib/tracks" route
wait_until "songs on the full search page" 30 propq_is True CatalogSearchPage items 'len(d[0]) >= 3'
settle 1
shot anon-search-page

# with YouTube Music search off an empty result says so and leads to the switch
rpc settings.set '{"onlineSearch":false}' >/dev/null
ui go search
ui focusSearch
wtype -M ctrl -k a -m ctrl
wtype zzqx
search_off() { [ "$(ask mainShown "YouTube Music search is off." | tr -d '\n')" -gt 0 ]; }
wait_until "the empty result to say search is off" 15 search_off
settle 1
shot anon-search-off
clickrect searchOffSettings
wait_until "the Privacy page" 10 ask_is online settingsPage
settle 1.5
ui closeSettings
rpc settings.set '{"onlineSearch":true}' >/dev/null
wait_until "the hint to go" 10 ask_is 0 mainShown "YouTube Music search is off."

# 3. an artist page: top songs, its albums and the dimmed Subscribe button
aurora=UCheadlessAurora0001
ui open artist "$lib:$aurora"
wait_until "the artist page" 15 ask_is "artist/$lib:$aurora" route
live_done() { [ "$(ask props ArtistPage liveDone)" = "[true]" ]; }
wait_until "the live artist answer" 30 live_done
wait_until "the Subscribe button" 10 named Subscribe
settle 1.5
shot anon-artist
subscriptions=$(ytstate 'sorted(d["subscriptions"])')
clicknamed Subscribe
wait_until "the reason" 10 notice_shown "Sign in to subscribe."
fact "Subscribe says why it can't" "$(notices "Sign in to subscribe.")" 1
fact "no subscription reaches the service" "$(ytstate 'sorted(d["subscriptions"])') $(ytstate '"subscription/subscribe" in d["calls"]')" "$subscriptions False"

# an artist hearted in the app is no subscription: the Artists page has no Subscriptions section
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"artist\",\"id\":\"$aurora\",\"favorite\":true}" >/dev/null
go artists
settle 1.5
fact "no Subscriptions section without an account" "$(subs)" "[]"
shot anon-artists

# 4. an album page and playback through the proxy, with no session on any request
album=MPREb_headlessNightGarden
ui open album "$lib:$album"
wait_until "the album page" 15 ask_is "album/$lib:$album" route
wait_until "the album's tracks" 30 rows_are 3
settle 1
shot anon-album
origin='{"kind":"album","library":"'"$lib"'","id":"'"$album"'","name":"Night Garden"}'
# before the playback, which downloads the next tracks ahead: a copy from before the restriction would be kept
echo headless403 >"$W/ytm/aged"
rpc player.play "{\"tracks\":[{\"library\":\"$lib\",\"id\":\"headless401\"},{\"library\":\"$lib\",\"id\":\"headless402\"},{\"library\":\"$lib\",\"id\":\"headless403\"}],\"index\":0,\"origin\":$origin}" >/dev/null
wait_until "playback" 30 is_playing
wait_until "the position to advance" 30 position_over 1.5
fact "the playing track" "$(rpc player.status '{}' | jsonq 'd["track"]["title"]')" Greenhouse
fact "the media came through" "$(ytstate 'd["calls"].get("media", 0) > 0')" True
shot anon-playing
# a public playlist opens as a page too
fact "a public playlist opens" "$(rpc catalog.playlist "{\"library\":\"$lib\",\"id\":\"PLheadlessSunday000001\"}" | jsonq 'd["name"]')" "Sunday Sessions"
ui startRadio "$lib" headless401 Greenhouse
radio_queued() { [ "$(rpc queue.list '{}' | jsonq 'len(d["items"])')" -ge 12 ]; }
wait_until "the radio in the queue" 30 radio_queued
fact "the radio's origin" "$(rpc queue.list '{}' | jsonq 'd["origin"]["kind"]')" radio
ui go explore
wait_until "Explore's trending songs" 30 shelf_titled "Trending"
wait_until "Explore's moods" 30 chip_shown Chill
settle 2
shot anon-explore

# 5b. the same album through the window: kept and saved without an account, where an age-restricted track is left out
# and marked
source "$(dirname "$SCENARIO")/transfer.sh"
slow_on() { echo "$album" >"$W/ytm/hold"; }
slow_off() { rm -f "$W/ytm/hold"; }
stall_on() { echo 4000 >"$W/ytm/slowmedia"; }
stall_off() { rm -f "$W/ytm/slowmedia"; }
transfer_journey album "$album" 2 1

# 5c. marks in one list: a kept track, one that is only being saved, which has none, and one left out
rpc cache.keep "{\"tracks\":[\"$lib:headless401\",\"$lib:headless403\"],\"keep\":true}" >/dev/null
wait_until "the kept copy of the first track" 60 eq done track_state headless401
mkdir -p "$W/marks"
wait_until "the age-restricted track to be left out" 60 eq skipped track_state headless403
stall_on
rpc save.tracks "{\"tracks\":[\"$lib:headless402\"],\"folder\":\"$W/marks\"}" >/dev/null
back_to_page
wait_until "the second track to be saved" 30 eq active track_save_state headless402
settle 1
shot anon-marks
marks=$(ask props TransferMark text)
fact "a kept track is marked" "$(echo "$marks" | grep -o '"Cached"' | wc -l)" 1
fact "a track being saved to a folder is not" "$(echo "$marks" | grep -o '"[^"]\+"' | wc -l)" 2
fact "a left-out track says why" "$(echo "$marks" | grep -ci 'age-restricted')" 1
rm -f "$W/ytm/aged"
stall_off
wait_until "the second file" 60 eq 1 files "$W/marks"

# 5. a heart stays in the app: Favorites lists it, nothing reaches the service
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless401\",\"favorite\":true}" >/dev/null
wait_until "the heart in Favorites" 30 has_favorite
fact "the heart is in Favorites" "$(favorite)" True
fact "the service never heard of it" "$(ytstate '"headless401" in d["liked"] or "like/like" in d["calls"]')" False
# a save rule on favorites writes the file
mkdir -p "$W/saved"
rpc save.addRule "{\"library\":\"$lib\",\"kind\":\"favorites\",\"folder\":\"$W/saved\"}" >/dev/null
wait_until "the saved file of the heart" 120 saved_are 1
fact "one file for the heart" "$(saved)" 1
# an offline rule keeps a public playlist, and an album, a playlist and an artist are saved as files
state_of() { rpc "$1.state" "{\"items\":[{\"library\":\"$lib\",\"kind\":\"$2\",\"id\":\"$3\"}]}" | jsonq '"%s %s of %s" % (d["items"][0]["state"], d["items"][0]["done"], d["items"][0]["total"])'; }
whole() { state_of "$@" | python3 -I -c 'import sys; s, n, _, t = sys.stdin.read().split(); sys.exit(s != "done" or n != t or n == "0")'; }
rpc cache.addRule "{\"library\":\"$lib\",\"kind\":\"playlist\",\"id\":\"PLheadlessSunday000001\"}" >/dev/null
wait_until "the copies of the playlist" 120 whole cache playlist PLheadlessSunday000001
fact "the playlist is kept" "$(yes_no whole cache playlist PLheadlessSunday000001)" yes
for item in "album $album" "playlist PLheadlessSunday000001" "artist $aurora"; do
    read -r kind id <<<"$item"
    mkdir -p "$W/items/$kind"
    rpc save.item "{\"library\":\"$lib\",\"kind\":\"$kind\",\"id\":\"$id\",\"folder\":\"$W/items/$kind\"}" >/dev/null
    wait_until "the files of the $kind" 180 whole save "$kind" "$id"
    fact "the $kind is saved: $(state_of save "$kind" "$id")" "$(find "$W/items/$kind" -name '*.opus' | wc -l)" "$(state_of save "$kind" "$id" | cut -d' ' -f2)"
done

# 5c. the library's own page without an account: the log in card, new releases, trending and moods and genres; no
# library row, mixes or followed artists' releases
ui open library "$lib"
wait_until "the library page" 10 ask_is "library/$lib" route
settle 2
fact "the signed out sections" "$(propq LibraryHomePage listed '[s["type"] for s in d[0]]')" "['signIn', 'new-releases', 'trending', 'moods']"
fact "the page's log in card shows" "$(ask countObjects librarySignInCard)" 1
shot anon-library-home

# 6. Home: no service shelf draws, the setup card stays and its Log in opens the library's sign-in
go home
settle 2
fact "no service shelf draws" "$(service_shelves)" 0
fact "the setup card stays" "$(cards)" 1
shot anon-home
fact "nothing the account would carry reached the service" "$(ytstate '"sessionInAnonymous" in d["calls"]')" False
# the card stands at the mixes' place, below the fold
card_y() { ask rect serviceSetupLogIn | cut -d' ' -f2; }
read -r wx wy <<<"$(winat)"
pointer "m $((wx + 800)) $((wy + 500))"
last=
for _ in $(seq 15); do
    [ "$(card_y)" = "$last" ] && break
    last=$(card_y)
    pointer "w 10"
    settle 1
done
# a press while the page still settles at its end only stops it
settle 2
clickrect serviceSetupLogIn
wait_until "the library's Log in step" 15 in_settings "Paste cookies"
fact "Log in is the library's: Without account shows only as its state" "$(ask shown "Without account")" 1
settle 1
calm settings
shot anon-login-from-card

# 7. log in: the same library is the account's, syncs, and keeps the heart
rm -f "$W/ytm/anonymous"
wl-copy "$cookie"
ask press "Paste cookies" 0 >/dev/null
wait_until "Signed in as Headless" 30 in_settings "Signed in as Headless, headless@example.com"
ask press Save -1 >/dev/null
wait_until "the dialog to close" 10 ask_is 0 shown Change
wait_until "the library to be the account's" 30 not_anonymous
wait_until "the first sync" 120 synced
fact "the library keeps its id" "$(library)" "$lib"
fact "it is no longer without account" "$(libfield '"anonymous" in l["config"]')" False
fact "it knows its account" "$(libfield 'l["config"].get("account")')" Headless
fact "it syncs and can subscribe" "$(libfield 'sorted({"scan", "subscribe", "playlistEdit", "homeShelves"} & set(l["capabilities"]))')" "['homeShelves', 'playlistEdit', 'scan', 'subscribe']"
fact "the earlier heart stays" "$(favorite)" True
wait_until "the earlier heart at the service" 30 state_is '"headless401" in d["liked"]'
fact "the login sends the earlier heart" "$(ytstate '"headless401" in d["liked"]')" True
fact "Sync favorites is on" "$(libfield 'l.get("syncFavorites")')" True
fact "the session is not in the library list" "$(rpc libraries.list '{}' | grep -c SAPISID)" 0
shot anon-library-signed-in
ui closeSettings
go home
wait_until "the service shelf" 120 filled
fact "no setup card once it is the account's" "$(cards)" 0
shot anon-home-signed-in
go artists
wait_until "the account's subscriptions" 60 subs_are "['Aurora Vale']"
fact "the Subscriptions section stays with the sync on" "$(subs)" "['Aurora Vale']"
shot anon-artists-signed-in
ui open artist "$lib:$aurora"
wait_until "the artist page" 15 ask_is "artist/$lib:$aurora" route
wait_until "the live artist answer" 30 live_done
settle 1
fact "Subscribe no longer asks to log in" "$(notices "Sign in to subscribe.")" 1
subscribed() { [ "$(ytstate "'$aurora' in d['subscriptions']")" = "$1" ]; }
# the account follows the artist already: Subscribed undoes it at the service, Subscribe does it again
wait_until "the Subscribed button" 15 named Subscribed
clicknamed Subscribed
wait_until "the unsubscribe at the service" 15 subscribed False
wait_until "the Subscribe button" 10 named Subscribe
clicknamed Subscribe
wait_until "the subscribe at the service" 15 subscribed True
fact "Subscribe reaches the service once logged in" "$(subscribed True && echo yes || echo no)" yes

# 8. the cookie stays out of every log
save_ui_log
fact "no log holds the session cookie" "$(grep -rIl --exclude='*.png' -e SAPISID -e "$sid" "$W/out" "$XDG_STATE_HOME" 2>/dev/null | wc -l)" 0
[ "$failed" = 0 ]
