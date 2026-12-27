# YouTube Music's pages against the fake server (fakeytmusic.py): the full search page loads page after page of songs
# and albums and lists the artists, a live artist shows its subscribers and top-song plays, Popular reorders its albums
# and Subscribe reaches the service, All songs lists every song once in both sorts and Play queues them all, a page
# that is leaving never reads the next route's id as its own kind, a pinned library page is the fixed YouTube Music page (the
# library row, then the mixes, new releases, trending, Discover mix and moods and genres, in that order, without a pen button; a route to a mood opens it) across a window restart, and Sync favorites off drops the
# library's likes from Favorites at once, keeps the followed artists and keeps a new heart off the service until it is on again, and each service
# shelf's title on Home opens its page with everything the service offers (Discover reads the rest of its mix through
# the continuation), Back returns to Home at the offset it was left at, and the page leaves with its library, and a mix opens
# with its songs or says why it can't. The fake
# runs as the bigger account (its "more" file), so every shelf has more items than Home shows. Needs YTM=1; run it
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
aurora=UCheadlessAurora0001

# 1. the full search page: "le" finds 12 songs and 5 albums, which the fake answers 5 and 3 at a time, so all of them
# shown means the later pages loaded; and 2 artists, which fit one page of 3
loaded() { propq CatalogSearchPage items 'len(d[0])'; }
# loaded_all N: N results and no page left to load
loaded_all() { [ "$(loaded)" = "$1" ] && [ "$(ask props CatalogSearchPage cursor)" = '[""]' ] && [ "$(ask props CatalogSearchPage loading)" = '[false]' ]; }
ui go search
settle 1
ui focusSearch
wtype le
settle 1.5
ui open catalogSearch "$lib/tracks"
wait_until "the full search page" 10 ask_is "catalogSearch/$lib/tracks" route
wait_until "the 12 songs of three pages" 30 loaded_all 12
fact "a row per song, each once" "$(row_ids | python3 -I -c 'import sys; ids = eval(sys.stdin.read()); print(len(ids), len(set(ids)))')" "12 12"
shot search-songs
clickunder catalogSearchFilter Albums
wait_until "the 5 albums of two pages" 30 loaded_all 5
fact "a tile per album" "$(propq MediaTile kind 'd.count("album")')" 5
shot search-albums
clickunder catalogSearchFilter Artists
wait_until "the 2 artists" 30 loaded_all 2
fact "the artists" "$(propq CatalogSearchPage items 'sorted(a["name"] for a in d[0])')" "['Aurora Vale', 'Violet Ember']"
shot search-artists

# 2. a live artist: subscribers, top-song plays, Subscribe, Popular
ui open artist "$lib:$aurora"
wait_until "the artist page" 15 ask_is "artist/$lib:$aurora" route
live_done() { [ "$(ask props ArtistPage liveDone)" = "[true]" ]; }
wait_until "the live artist answer" 30 live_done
releases_are() { [ "$(ask props ArtistPage releaseShown)" = "[\"$1\"]" ]; }
wait_until "the releases newest first" 30 releases_are newest
settle 1.5
fact "the hero shows the subscribers" "$(propq StyledText text 'd.count("17K subscribers")')" 1
fact "each top song shows its plays" "$(propq TrackRow sortText 'd')" "['512K plays', '98K plays', '12K plays']"
wait_until "the All songs carousel" 30 propq_is 9 ArtistPage shownSongs 'len(d[0])'
settle 1
shot artist
subscribed() { [ "$(ytstate "'$aurora' in d['subscriptions']")" = "$1" ]; }
fact "the fake has the artist subscribed" "$(ytstate "'$aurora' in d['subscriptions']")" True
clicknamed Subscribed
wait_until "the unsubscribe at the service" 15 subscribed False
named() { [ -n "$(ask namedAll "$1")" ]; }
wait_until "the Subscribe button" 10 named Subscribe
clicknamed Subscribe
wait_until "the subscribe at the service" 15 subscribed True
wait_until "the Subscribed button" 10 named Subscribed
albums() { propq ArtistPage shownReleaseAlbums '[a.get("title") or a.get("name") for a in d[0]]'; }
fact "the albums newest first" "$(albums)" "['Morning Tide', 'Second Wind', 'First Light']"
# the sort menus sit below the top songs: wheel down until the first one is on screen
read -r wx wy < <(winat)
for _ in 1 2 3 4 5 6 7 8; do
    read -r _ sy _ sh < <(ask namedAll "Sort by: Newest first" | head -1)
    [ -n "$sy" ] && [ "$sy" -gt 120 ] && [ $((sy + sh)) -lt 880 ] && break
    pointer m "$((wx + 800))" "$((wy + 500))"
    pointer w 3
    settle 1
done
clicknamed "Sort by: Newest first"
settle 1
shot artist-sort-menu
wtype -k Down
wtype -k Down
wtype -k Return
wait_until "the releases by popularity" 30 releases_are popular
fact "Popular orders the albums by their songs' plays" "$(albums)" "['Second Wind', 'Morning Tide', 'First Light']"
fact "the daemon's popular order" "$(albums)" "$(rpc catalog.artistReleases "{\"library\":\"$lib\",\"id\":\"$aurora\",\"sort\":\"popular\"}" | jsonq '[a["name"] for a in d if a.get("releaseType") != "single"]')"
shot artist-popular

# 3. All songs: every song once in both sorts, Play queues them all
newest="['headless501', 'headless601', 'headless602', 'headless201', 'headless202', 'headless203', 'headless101', 'headless102', 'headless103']"
by_plays="['headless202', 'headless501', 'headless203', 'headless601', 'headless101', 'headless602', 'headless102', 'headless103', 'headless201']"
every_song="['headless101', 'headless102', 'headless103', 'headless201', 'headless202', 'headless203', 'headless501', 'headless601', 'headless602']"
ui open artistSongs "$lib:$aurora"
rows_are() { [ "$(row_ids)" = "$1" ]; }
wait_until "All songs newest first" 20 rows_are "$newest"
fact "newest first holds every song once" "$(row_ids | python3 -I -c 'import sys; print(sorted(eval(sys.stdin.read())))')" "$every_song"
shot songs-newest
clicknamed "Sort by: Newest first"
settle 1
wtype -k Down
wtype -k Down
wtype -k Return
wait_until "All songs by plays" 20 rows_are "$by_plays"
fact "most played holds every song once" "$(row_ids | python3 -I -c 'import sys; print(sorted(eval(sys.stdin.read())))')" "$every_song"
fact "the sort reached the daemon" "$(rpc catalog.artistSongs "{\"library\":\"$lib\",\"id\":\"$aurora\",\"sort\":\"plays\"}" | jsonq '[t["id"] for t in d["items"]]')" "$by_plays"
shot songs-plays
clicknamed Play
wait_until "playback" 20 playing
queued_all() { [ "$(rpc player.status '{}' | jsonq 'd["length"]')" = 9 ]; }
wait_until "the whole list in the queue" 10 queued_all
fact "Play queues every song from the first row" "$(rpc player.status '{}' | jsonq '[d["length"], d["index"], d["track"]["id"]]')" "[9, 0, 'headless202']"
fact "the queue is the list in order" "$(rpc queue.list '{}' | jsonq '[i["track"]["id"] for i in d["items"]]')" "$by_plays"
dp pause >/dev/null 2>&1

# a Play still waiting for its list gives way to a song picked meanwhile
violet=UCheadlessViolet0003
now_playing() { rpc player.status '{}' | jsonq 'd["track"]["id"]'; }
echo songsar3 >"$W/ytm/hold"
ui open artistSongs "$lib:$violet"
wait_until "Violet Ember's songs page" 15 ask_is "artistSongs/$lib:$violet" route
settle 1
clicknamed Play
# the click lands before the pick is made
settle 1
before=$(now_playing)
ui act play 0
picked() { [ "$(now_playing)" != "$before" ]; }
wait_until "the pick" 15 picked
pick=$(now_playing)
rm "$W/ytm/hold"
violet_rows() { [ "$(row_ids)" != "[]" ]; }
wait_until "Violet Ember's songs" 20 violet_rows
settle 3
fact "a song picked while Play waits for the list stays" "$(now_playing)" "$pick"
dp pause >/dev/null 2>&1

# 3a. the Artists page leads with the artists followed on the service: a Subscriptions section above the list, every
# followed artist once, also those without an album in the library. Its title opens all of them, a tile opens the
# artist and Back returns, Subscribe and Unsubscribe change the section at once, filtering the page steps it
# aside, its edit switch hides it for good, and a library that is off has none.
followed="['Amber Quay', 'Aurora Vale', 'Birch Row', 'Cinder Park', 'Dusk Harbor', 'Ember Pier', 'Fern Gate', 'Gold Basin', 'Harbor Moss', 'Ivory Cove', 'Jade Orchard', 'Kiln Fern', 'Lunar Moth', 'Moss Garden']"
without_birch=${followed/\'Birch Row\', /}
birch=UCheadlessMore02
# the first of the Shelf-named items (ShelfHeader and the like have no items) that holds some
subs() { propq Shelf items 'sorted(a["name"] for a in next((x for x in d if x), []))'; }
subs_are() { [ "$(subs)" = "$1" ]; }
page_items() { propq BrowsePage items 'sorted(a["name"] for a in d[0]) if d else []'; }
page_items_are() { [ "$(page_items)" = "$1" ]; }
go artists
wait_until "the Subscriptions section" 30 subs_are "$followed"
settle 1
fact "the section holds the followed artists" "$(subs)" "$followed"
fact "the list below stays the library's artists" "$(page_items)" "['Aurora Vale', 'Copper Lane', 'Test Artist']"
fact "a heading names the list" "$(ask mainShown "All artists")" 1
shot artists-subscriptions
# Library's Artists tab has the same section, and the tabs stay where they are when it shows
go collection
settle 1.5
library_tabs=$(ask rect pageTabs)
clickunder pageTabs Artists
wait_until "the Subscriptions section in Library" 15 subs_are "$followed"
settle 1
fact "Library's Artists tab lists the library's artists" "$(page_items)" "['Aurora Vale', 'Copper Lane', 'Test Artist']"
fact "a heading names the list in Library" "$(ask mainShown "All artists")" 1
fact "the tabs stay in place" "$(ask rect pageTabs)" "$library_tabs"
shot library-artists-subscriptions
clickunder pageTabs Albums
settle 1.5
fact "the section goes with the tab" "$(subs)" "[]"
ui back
wait_until "the Artists page after Library" 15 ask_is "artists/" route
settle 1
clicknamed "Subscriptions, see all"
wait_until "all subscriptions" 15 ask_is "artists/subscribed" route
wait_until "every followed artist" 15 page_items_are "$followed"
fact "the section is not on its own page" "$(subs)" "[]"
settle 1
shot artists-subscribed-page
ui back
wait_until "the Artists page after Back" 15 ask_is "artists/" route
wait_until "the section after Back" 15 subs_are "$followed"
clicknamed "Birch Row"
wait_until "the artist page of a followed artist with no album" 15 ask_is "artist/$lib:$birch" route
wait_until "the Subscribed button" 30 named Subscribed
ui back
wait_until "the Artists page after the artist" 15 ask_is "artists/" route
settle 1
wait_until "the section after the artist" 15 subs_are "$followed"
# Unsubscribe on the artist's page: the section has changed by the time Back shows the page
ui open artist "$lib:$birch"
wait_until "the artist page again" 15 ask_is "artist/$lib:$birch" route
wait_until "the Subscribed button again" 30 named Subscribed
settle 1.5
shot artist-followed
clicknamed Subscribed
wait_until "the Subscribe button" 10 named Subscribe
ui back
settle 1
fact "an unsubscribed artist leaves the section at once" "$(subs)" "$without_birch"
wait_until "the unsubscribe at the service" 15 state_is "'$birch' not in d['subscriptions']"
shot artists-unsubscribed
ui open artist "$lib:$birch"
wait_until "the artist page for Subscribe" 15 ask_is "artist/$lib:$birch" route
wait_until "the Subscribe button for Birch Row" 30 named Subscribe
settle 1.5
clicknamed Subscribe
wait_until "the Subscribed button" 10 named Subscribed
ui back
settle 1
fact "a subscribed artist joins the section at once" "$(subs)" "$followed"
wait_until "the subscribe at the service" 15 state_is "'$birch' in d['subscriptions']"
# an artist the library's list lacks (found by search) joins the section when subscribed on its own page and leaves
# when unsubscribed; the service follows both
violet=UCheadlessViolet0003
with_violet=$(python3 -I -c 'import sys; print(sorted(eval(sys.argv[1]) + ["Violet Ember"]))' "$followed")
ui open artist "$lib:$violet"
wait_until "the artist page of an artist outside the list" 15 ask_is "artist/$lib:$violet" route
wait_until "the Subscribe button of Violet Ember" 30 named Subscribe
settle 1.5
clicknamed Subscribe
wait_until "the Subscribed button of Violet Ember" 10 named Subscribed
ui back
settle 1
fact "a new subscription joins the section at once" "$(subs)" "$with_violet"
wait_until "Violet Ember at the service" 15 state_is "'$violet' in d['subscriptions']"
shot artists-new-subscription
ui open artist "$lib:$violet"
wait_until "the artist page of Violet Ember again" 15 ask_is "artist/$lib:$violet" route
wait_until "the Subscribed button of Violet Ember again" 30 named Subscribed
settle 1.5
clicknamed Subscribed
wait_until "the Subscribe button of Violet Ember again" 10 named Subscribe
ui back
settle 1
fact "an unsubscribed artist outside the list leaves the section" "$(subs)" "$followed"
wait_until "Violet Ember gone from the service" 15 state_is "'$violet' not in d['subscriptions']"
# filtering steps the section aside; clearing the field brings it back
ui focusSearch
wtype Aur
wait_until "the section to step aside while filtering" 10 subs_are "[]"
fact "no heading for the list while filtering" "$(ask mainShown "All artists")" 0
shot artists-filtering
wtype -k BackSpace -k BackSpace -k BackSpace
wait_until "the section after the filter is cleared" 10 subs_are "$followed"
# the page's options sheet: its switch hides the section for good
sheet_toggle() { # the sheet's row stands lowest of the rows named like a section heading
    local tx ty tw th
    read -r tx ty tw th < <(ask namedAll "$1" | sort -n -k2 | tail -1)
    wclick "$((tx + tw / 2))" "$((ty + th / 2))"
    settle 1
}
clicknamed "Page options"
settle 1.5
shot artists-options
sheet_toggle Subscriptions
wtype -k Escape
settle 1
fact "the switch hides the section" "$(subs)" "[]"
clicknamed "Page options"
settle 1.5
sheet_toggle Subscriptions
wtype -k Escape
wait_until "the section after the switch is on again" 10 subs_are "$followed"
# a library that is off has no section
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":false}" >/dev/null
wait_until "the section to leave with its library" 15 subs_are "[]"
rpc libraries.setEnabled "{\"library\":\"$lib\",\"enabled\":true}" >/dev/null
wait_until "the section with the library back" 60 subs_are "$followed"

# 3b. a page that is leaving never reads the next route's id as its own kind: album -> artist, All songs -> album ->
# Back, playlist -> album
second=MPREb_headlessSecondWind
ui open album "$lib:$second"
wait_until "the album page" 15 ask_is "album/$lib:$second" route
settle 1
ui open artist "$lib:$aurora"
wait_until "the artist page after the album" 15 ask_is "artist/$lib:$aurora" route
wait_until "the live artist answer after the album" 30 live_done
ui open artistSongs "$lib:$aurora"
wait_until "All songs again" 20 rows_are "$newest"
ui open album "$lib:$second"
wait_until "the album page from All songs" 15 ask_is "album/$lib:$second" route
settle 1
ui back
wait_until "All songs after Back" 20 rows_are "$newest"
ui open playlist "$lib:PLheadlessSunday000001"
wait_until "the playlist page" 15 ask_is "playlist/$lib:PLheadlessSunday000001" route
settle 1
ui open album "$lib:$second"
wait_until "the album page from the playlist" 15 ask_is "album/$lib:$second" route
settle 2
fact "no page read another kind's id" "$(ytstate 'd["misreads"]')" "[]"
# the daemon refuses some ids before they reach the fake, and the window logs the refusal
save_ui_log
fact "no catalog read failed" "$(grep -c '\] catalog\.' "$W/out/ui.log")" 0

# 3c. the service shelves' pages: each title on Home opens a page with everything the service offers for the shelf (more
# than the 12 tiles of a Home row), Discover's rest through the mix's continuation, and Back returns to Home at the
# offset it was left at. Only Mixes for you stands on Home, below two tall grids that make it scroll; the other two
# pages open by their route.
near() { awk "BEGIN { d = $1 - $2; exit !(d < 2 && d > -2) }"; }
offset() { ask offset | tr -d '\n'; }
offset_is() { near "$(offset)" "$1"; }
svc() { echo "{\"id\":\"$1\",\"type\":\"serviceShelf\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"shelf\":\"$1\",\"layout\":\"grid\",\"size\":\"l\"}}"; }
local_json() { echo "{\"id\":\"$1\",\"type\":\"$1\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"layout\":\"grid\",\"size\":\"l\"}}"; }
own_new='{"id":"own-new","type":"suggested","hidden":false,"placement":"auto","options":{"shelf":"newReleases","layout":"grid","size":"l"}}'
ui surface home "{\"zones\":{\"shelves\":[$(local_json recentlyAdded),$(local_json favoriteTracks),$own_new,$(svc mixes)]}}"
go home
settle 2
shelves_filled() { [ "$(ask shelves | awk '$1 == "serviceShelf" && $3 > 0' | wc -l)" = 1 ]; }
wait_until "the service shelf" 60 shelves_filled
read -r wx wy < <(winat)
pointer m "$((wx + 800))" "$((wy + 500))"
# see_all TITLE: wheels Home until the shelf's title link shows, notes the offset in $left, then clicks the link
see_all() {
    for _ in $(seq 1 40); do
        read -r _ sy _ sh < <(ask namedAll "$1, see all" | head -1)
        [ -n "$sy" ] && [ "$sy" -gt 120 ] && [ $((sy + sh)) -lt 880 ] && break
        pointer w 3
        settle 1 150
    done
    left=$(offset)
    clicknamed "$1, see all"
}
page_ready() { [ "$(propq ServiceShelfPage entries 'len(d[0])')" = "$1" ] && [ "$(ask props ServiceShelfPage cursor)" = '[""]' ] && [ "$(ask props ServiceShelfPage loading)" = '[false]' ]; }
shelf_rpc() { rpc catalog.homeShelf "{\"library\":\"$lib\",\"id\":\"$1\"${2:+,\"cursor\":\"$2\"}}"; }
for entry in "New from followed artists|new-from-artists" "Mixes for you|mixes" "Discover|discover"; do
    title=${entry%|*}
    id=${entry#*|}
    first=$(shelf_rpc "$id")
    want=$(jsonq 'len(d["items"])' <<<"$first")
    cursor=$(jsonq 'd.get("cursor", "")' <<<"$first")
    fact "$title has more than a Home row shows" "$([ "$want" -gt 12 ] || [ -n "$cursor" ] && echo yes || echo no)" yes
    if [ -n "$cursor" ]; then
        while [ -n "$cursor" ]; do
            more=$(shelf_rpc "$id" "$cursor")
            want=$((want + $(jsonq 'len(d["items"])' <<<"$more")))
            cursor=$(jsonq 'd.get("cursor", "")' <<<"$more")
        done
    fi
    if [ "$id" != discover ]; then
        see_all "$title"
    else
        left=$(offset)
        ui open serviceShelf "$lib/$id"
    fi
    wait_until "the $title page" 15 ask_is "serviceShelf/$lib/$id" route
    wait_until "everything the service offers for $title" 30 page_ready "$want"
    fact "$title: every item once" "$(propq ServiceShelfPage entries 'len({e["item"]["id"] for e in d[0]}) == len(d[0])')" True
    fact "$title: the page holds more than a Home row" "$([ "$want" -gt 12 ] && echo yes || echo no)" yes
    shot "shelf-$id"
    ui back
    wait_until "Home after $title" 15 ask_is "home/" route
    wait_until "Home at the offset $title left it at" 10 offset_is "$left"
done
ui resetSurface home

# 3d. a mix opens from its tile with its title, cover and tracks although the service never ends its list, and plays
# from the page and from the tile's button. A mix the service doesn't answer for shows it is loading, then the reason
# and Try again; none of these ever reads "Local playlist".
shown() { ask mainShown "$1" | tr -d '\n'; }
visible_now() { [ "$(shown "$1")" -ge 1 ]; }
# the page shows the header from the click, so its data is in when it stops loading
on_service() { visible_now "Playlist on YouTube Music" && [ "$(propq PlaylistPage loading 'd[0]')" = False ]; }
# tile NAME: the middle of the mix's tile in the list, relative to the window
tile() { ask namedAll "$1" | head -1; }
tile_shown() { [ -n "$(tile "$1")" ]; }
queue_is() { [ "$(rpc player.status '{}' | jsonq '[d["length"], d["track"]["id"]]')" = "$1" ]; }
mix=RDTMAK5uy_headlessMyMix1
ui open serviceShelf "$lib/mixes"
wait_until "the mix tile" 30 tile_shown "My Mix 1, Playlist"
settle 1
clicknamed "My Mix 1, Playlist"
wait_until "the mix page" 10 ask_is "playlist/$lib:$mix" route
fact "a loading mix isn't called local" "$(shown "Local playlist")" 0
wait_until "the mix, whose list never ends" 12 on_service
fact "the mix page has its title" "$(propq PlaylistPage playlist '[p["name"] for p in d]')" "['My Mix 1']"
fact "the mix lists its first hundred songs" "$(propq PlaylistPage tracks 'len(d[0])')" 100
fact "the mix carries its own cover" "$(propq PlaylistPage playlist '"/image/mixart" in d[0]["coverId"]')" True
settle 2
shot mix-page
clicknamed Play
wait_until "the mix to play from its page" 20 queue_is "[100, 'headless101']"
wait_until "playback of the mix" 20 playing
dp pause >/dev/null 2>&1
ui back
wait_until "the mix tile after Back" 15 tile_shown "My Mix 3, Playlist"
settle 1
read -r tx ty tw _ < <(tile "My Mix 3, Playlist")
read -r wx wy < <(winat)
pointer m "$((wx + tx + tw / 2))" "$((wy + ty + tw / 2))"
button_shown() { [ -n "$(ask namedAll "$1")" ]; }
wait_until "the tile's play button" 10 button_shown "Play My Mix 3"
settle 1
clicknamed "Play My Mix 3"
wait_until "the mix to play from its tile" 20 queue_is "[100, 'headless201']"
dp pause >/dev/null 2>&1
echo headlessMyMix2 >"$W/ytm/hold"
clicknamed "My Mix 2, Playlist"
wait_until "the held mix's page" 10 ask_is "playlist/$lib:RDTMAK5uy_headlessMyMix2" route
settle 1
fact "a mix without an answer yet isn't called local" "$(shown "Local playlist")" 0
fact "it shows that it is loading" "$(propq PlaylistPage loading 'd[0]')" True
shot mix-loading
wait_until "the reason the mix didn't load" 45 visible_now "Couldn't load the playlist"
fact "the failed mix isn't called local" "$(shown "Local playlist")" 0
fact "the failed mix names the reason" "$(shown "Server unreachable")" 1
shot mix-failed
rm "$W/ytm/hold"
clicknamed "Try again"
wait_until "the mix after Try again" 12 on_service
fact "Try again loads the mix" "$(propq PlaylistPage tracks 'len(d[0])')" 100
cut_toasts() { ask notices | grep -c "Some tracks couldn't be loaded"; }
fact "a mix that reached its hundred songs isn't called cut" "$(cut_toasts)" 0
# the Discover Mix opens with its songs and no toast (its pages are the other scenario's)
ui open playlist "$lib:RDTMAK5uy_headlessDiscover"
wait_until "the Discover Mix" 25 on_service
settle 1
fact "the Discover Mix lists its songs" "$(propq PlaylistPage tracks 'len(d[0]) > 0')" True
fact "no toast for a mix that loaded" "$(cut_toasts)" 0
# an own playlist the service doesn't answer for: the page says so, without a toast on top
echo VLPLheadlessRoadMix >"$W/ytm/hold"
ui open playlist "$lib:PLheadlessRoadMix00001"
wait_until "the reason the own playlist didn't load" 45 visible_now "Couldn't load the playlist"
fact "the own playlist names the reason" "$(shown "Server unreachable")" 1
fact "no toast repeats what the page shows" "$(load_toasts)" 0
shot playlist-failed
# an empty file holds nothing
echo >"$W/ytm/hold"
clicknamed "Try again"
own_loaded() { propq_is 3 PlaylistPage tracks 'len(d[0])'; }
wait_until "the own playlist after Try again" 12 own_loaded

# 4. the library page pinned: the fixed sections, also after a window restart
sections() { propq LibraryHomePage listed '[s["type"] for s in d[0]]'; }
ui settings pages
settle 2
ask press "Add" 0 >/dev/null
settle 1
fact "the Add entry sheet lists the library" "$(ask pick "YouTube Music")" true
pinned() { ask navEntries | tr ' ' '\n' | grep -qx "library:$lib"; }
wait_until "the library's navigation entry" 10 pinned
ui closeSettings
settle 1
# the rail calls the library by the service's short name; the page keeps the full one
clicknamed "YT Music"
wait_until "the library page" 10 ask_is "library/$lib" route
fact "the page's title" "$(propq PageHeader title '[t for t in d if "YouTube Music" in t]')" "['YouTube Music']"
settle 2
curated="['library', 'mixes', 'new-from-artists', 'new-releases', 'trending', 'discover', 'moods']"
fact "the fixed sections" "$(sections)" "$curated"
fact "the shelves have their titles" "$(propq ShelfHeader title '[t for t in ["Your library", "Mixed for you", "New from followed artists", "New releases", "Trending", "Discover mix", "Moods and genres"] if t in d]')" "['Your library', 'Mixed for you', 'New from followed artists', 'New releases', 'Trending', 'Discover mix', 'Moods and genres']"
fact "the library row's buttons" "$(propq LibraryRow tiles '[t["kind"] for t in d[0]]')" "['favorites', 'albums', 'playlists', 'artists']"
fact "the library row's buttons say their counts" "$(propq LibraryRow tiles 'all(t["count"] > 0 for t in d[0])')" True
fact "Artists counts the followed artists" "$(propq LibraryRow tiles '[t["count"] for t in d[0] if t["kind"] == "artists"]')" "[$(ytstate 'len(d["subscriptions"])')]"
fact "New releases leads and Trending is ranked" "$(propq Shelf shelf 'sorted(set((o.get("shelf"), o.get("layout")) for o in [(s or {}).get("options") or {} for s in d] if o.get("shelf") in ("new-releases", "trending")))')" "[('new-releases', 'lead'), ('trending', 'ranked')]"
shot library-page
# the Artists button opens the followed artists, and the All filter adds the library's others without a duplicate
clicknamed "Artists, 14 artists"
wait_until "the library's artists list" 15 ask_is "libraryList/$lib/artists" route
wait_until "the followed artists" 15 page_items_are "$followed"
settle 1.5
shot library-artists-followed
clickunder artistScope All
all_artists="$(python3 -I -c 'import sys; print(sorted(eval(sys.argv[1]) + ["Copper Lane"]))' "$followed")"
wait_until "all the library's artists" 15 page_items_are "$all_artists"
fact "All lists the followed artists and the library's others once each" "$(page_items)" "$all_artists"
settle 1.5
shot library-artists-all
ui back
wait_until "the library page after the artists list" 10 ask_is "library/$lib" route
settle 1
# a wide window: the row's buttons keep their width
hyprctl dispatch 'hl.dsp.window.resize({x=2400,y=1300})' >/dev/null
settle 1.5
shot library-page-wide
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 1.5
# Moods and genres closes the page: two rows of bubbles at most
ui scrollToEnd
settle 1.5
shot library-moods
# a mood chip opens that mood on the Explore page
ui open explore "$lib/params_chill"
wait_until "the mood the route names" 15 propq_is Chill ExplorePage category 'd[0]["name"]'
shot explore-mood
ui open library "$lib"
wait_until "the library page again" 10 ask_is "library/$lib" route
settle 2
fact "no Couldn't load toast before the restart" "$(load_toasts)" 0
# a mix opened right after the start loads even while the service leaves the library's own playlists unanswered
echo FEmusic_liked_playlists >"$W/ytm/hold"
restart_window
ui open playlist "$lib:$mix"
settle 1
fact "a mix opened at the start isn't called local" "$(shown "Local playlist")" 0
wait_until "the mix without the library's playlists" 45 on_service
fact "that mix lists its songs" "$(propq PlaylistPage tracks 'len(d[0])')" 100
rm "$W/ytm/hold"
ui open library "$lib"
wait_until "the library page after the restart" 10 ask_is "library/$lib" route
settle 2
fact "the sections after a window restart" "$(sections)" "$curated"
shot library-restarted

# 5. Sync favorites off: Favorites drops the library's likes at once, a new heart stays in the app; on sends it
fav_rows() { propq TrackRow track "sorted(t['id'] for t in d if t.get('library') == '$lib')"; }
fav_rows_are() { [ "$(fav_rows)" = "$1" ]; }
favorite_ids() { rpc marks.favorites '{}' | jsonq "sorted(t['id'] for t in d['tracks'] if t['library'] == '$lib')"; }
go favorites
wait_until "the service's likes in Favorites" 30 fav_rows_are "['headless201', 'headless301']"
ui settings "libraries/$lib"
wait_until "the Sync favorites switch" 15 ask_is 1 toggleOn "Sync favorites"
ask press "Sync favorites" 0 >/dev/null
wait_until "Sync favorites off" 15 ask_is 0 toggleOn "Sync favorites"
fact "the library's option" "$(libfield 'l.get("syncFavorites")')" False
wait_until "Favorites to drop the library's likes" 15 fav_rows_are "[]"
shot favorites-sync-off
# the followed artists are no likes: the Artists button and the section keep them, and an artist subscribed in the app
# joins them without reaching the service
copper=UCheadlessCopper0002
with_copper=$(python3 -I -c 'import sys; print(sorted(eval(sys.argv[1]) + ["Copper Lane"]))' "$followed")
ui closeSettings
ui open library "$lib"
wait_until "the library page with Sync favorites off" 15 ask_is "library/$lib" route
artists_tile() { propq LibraryRow tiles '[t["count"] for t in d[0] if t["kind"] == "artists"]'; }
artists_tile_is() { [ "$(artists_tile)" = "$1" ]; }
wait_until "the Artists button and its count with Sync favorites off" 15 artists_tile_is "[$(ytstate 'len(d["subscriptions"])')]"
settle 1.5
shot library-sync-off
go artists
wait_until "the section with Sync favorites off" 15 subs_are "$followed"
ui open artist "$lib:$copper"
wait_until "the artist page of Copper Lane" 15 ask_is "artist/$lib:$copper" route
wait_until "the Subscribe button of Copper Lane" 30 named Subscribe
settle 1.5
clicknamed Subscribe
wait_until "the Subscribed button of Copper Lane" 10 named Subscribed
ui back
settle 1
fact "an artist subscribed in the app joins the section" "$(subs)" "$with_copper"
fact "it stays off the service" "$(ytstate "'$copper' in d['subscriptions']")" False
shot artists-sync-off
go favorites
likes_before=$(ytstate 'd["calls"].get("like/like", 0)')
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless202\",\"favorite\":true}" >/dev/null
wait_until "the new heart in Favorites" 15 fav_rows_are "['headless202']"
last_scan=$(libfield 'l.get("lastScan", 0)')
scanned_after() { [ "$(libfield 'l.get("lastScan", 0)')" -gt "$1" ]; }
rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
wait_until "a sync with Sync favorites off" 90 scanned_after "$last_scan"
fact "the heart stays in the app through a sync" "$(favorite_ids)" "['headless202']"
fact "the heart stayed off the service" "$(ytstate 'd["liked"]')" "['headless201', 'headless301']"
fact "no like was sent" "$(ytstate 'd["calls"].get("like/like", 0)')" "$likes_before"
ui settings "libraries/$lib"
wait_until "the Sync favorites switch, off" 15 ask_is 0 toggleOn "Sync favorites"
ask press "Sync favorites" 0 >/dev/null
wait_until "Sync favorites on" 15 ask_is 1 toggleOn "Sync favorites"
wait_until "the heart at the service" 60 state_is '"headless202" in d["liked"]'
wait_until "the service's likes back in Favorites" 60 fav_rows_are "['headless201', 'headless202', 'headless301']"
shot favorites-sync-on
# turning it on sends the app's heart as a subscription, and the section holds it with the service's
wait_until "the artist hearted in the app at the service" 60 state_is "'$copper' in d['subscriptions']"
last_scan=$(libfield 'l.get("lastScan", 0)')
rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
wait_until "a sync with Sync favorites on" 90 scanned_after "$last_scan"
go artists
wait_until "the section with Sync favorites back on" 60 subs_are "$with_copper"
fact "the section holds the service's subscriptions and the sent heart" "$(subs)" "$with_copper"
shot artists-sync-on
fact "no Couldn't load toast in the restarted window" "$(load_toasts)" 0

# 6. a service shelf's page leaves with its library
ui open serviceShelf "$lib/mixes"
wait_until "the Mixes for you page" 15 ask_is "serviceShelf/$lib/mixes" route
rpc libraries.remove "{\"library\":\"$lib\"}" >/dev/null
off_shelf_page() { case "$(ask route)" in serviceShelf/*) return 1 ;; esac; }
wait_until "the page to leave with its library" 15 off_shelf_page
shot shelf-page-gone
[ "$failed" = 0 ]
