# headless-timeout: 540
# The refresh button of Home and of YouTube Music's page (YTM=1, fake YouTube Music). Home: while YouTube holds its
# answer the button is busy and the old tiles stay; then the app's own shelves, the favorites samples and the service's
# mixes show other things, no shelf has fewer tiles, moves or changes height, and the scroll offset stays. A new window
# draws another favorites sample. The library page's button does the same for its mixes and Discover mix, and dmusic
# suggestions refresh draws the app's own again.
failed=0
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: wanted '$3', got '$2'" | tee -a "$W/out/facts.txt"
}
jsonq() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))' "$1"; }
[ -n "${YTM:-}" ] || { echo "run with YTM=1"; exit 1; }

window_gone() { ! ask route; }
restart_window() {
    qs kill -p "$W/tree" >/dev/null
    wait_until "the window to quit" 20 window_gone
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_until "the window" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.resize({x=1400,y=900})' >/dev/null
    wait_until "the catalog" 30 ask_is true catalogLoaded
    settle 2
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1400,y=900})' >/dev/null
settle 2
touch "$W/ytm/more"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
lib() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic" and l.get("synced")] or [""])[0]'; }
synced() { [ -n "$(lib)" ]; }
wait_until "the first sync" 120 synced
lib=$(lib)

# artists heard in part lately, liked long ago and never, and more favorites than a row shows
for i in $(seq 0 39); do
    dir="$W/music/Band $i/Record $i"
    mkdir -p "$dir"
    for n in 1 2 3; do
        ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((200 + i * 20 + n)):duration=30" -metadata title="Song $i.$n" -metadata artist="Band $i" \
            -metadata album="Record $i" -metadata genre="Dream pop" -metadata track="$n" "$dir/$n.flac" </dev/null
    done
done
local_library=$(rpc libraries.list '{}' | jsonq 'next(l["id"] for l in d if l["kind"] == "local")')
rpc libraries.scan "{\"library\":\"$local_library\"}" >/dev/null
all_tracks() { rpc browse.tracks "{\"library\":\"$local_library\"}"; }
scanned() { [ "$(all_tracks | jsonq 'len(d["tracks"] if isinstance(d, dict) else d)')" -ge 128 ]; }
wait_until "the made-up artists" 60 scanned
all_tracks | python3 -I -c '
import json, sys, time
d = json.load(sys.stdin)["result"]
tracks = {t["title"]: t for t in (d["tracks"] if isinstance(d, dict) else d)}
now, day = int(time.time()), 86400
plays = [[now - ago * day - i * 60, tracks[f"Song {i}.{n}"], "album"] for i in range(4) for n in (1, 2) for ago in (1, 3, 6, 9, 12)]
plays += [[now - ago * day - i * 60, tracks[f"Song {i}.{n}"], "album"] for i in range(4, 34) for n in (1, 2) for ago in range(180, 240, 8)]
json.dump(plays, sys.stdout)' | seed_plays
for id in $(all_tracks | jsonq '" ".join([t["id"] for t in (d["tracks"] if isinstance(d, dict) else d) if t["title"].startswith("Song ")][60:100])'); do
    rpc marks.setFavorite "{\"library\":\"$local_library\",\"kind\":\"track\",\"id\":\"$id\",\"favorite\":true}" >/dev/null
done
for id in $(all_tracks | jsonq '" ".join(sorted({t["albumId"] for t in (d["tracks"] if isinstance(d, dict) else d) if t["title"].startswith("Song ")})[:20])'); do
    rpc marks.setFavorite "{\"library\":\"$local_library\",\"kind\":\"album\",\"id\":\"$id\",\"favorite\":true}" >/dev/null
done
# a daemon reads the seeded history when it starts
dp quit >/dev/null 2>&1
wait_until "the window to quit" 20 window_gone
no_socket() { [ -z "$(ls "$XDG_RUNTIME_DIR"/dmusic*.sock 2>/dev/null)" ]; }
wait_until "the daemon to quit" 20 no_socket
dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
wait_for_daemon
wait_until "the window" 30 ask route
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1400,y=900})' >/dev/null
wait_until "the catalog" 30 ask_is true catalogLoaded

shelf() { # ID TYPE OPTIONS
    echo "{\"id\":\"$1\",\"type\":\"$2\",\"hidden\":false,\"placement\":\"auto\",\"options\":{$3\"layout\":\"carousel\",\"size\":\"m\"}}"
}
ui surface home "{\"zones\":{\"shelves\":[$(shelf s-albums favoriteAlbums ''),$(shelf s-fav favoriteTracks ''),$(shelf s-mixes serviceShelf '"shelf":"mixes",'),$(shelf s-disc suggested '"shelf":"discover",'),$(shelf s-forgot suggested '"shelf":"forgotten",'),$(shelf s-new suggested '"shelf":"newReleases",')]}}"
go home

# ids NAME [N]: the item ids of the Nth (first) shelf line of that type, as many as a row shows
ids() { ask shelves | awk -v name="$1" -v nth="${2:-1}" '$1 == name && ++seen == nth { print $4 }' | cut -d, -f1-12; }
all_filled() { [ "$(ask shelves | awk '$2 == "shown" && $3 > 0' | wc -l)" = "$1" ] && ! ask shelfGeometry | grep -q waiting; }
wait_until "the six shelves" 150 all_filled 6
ask shelves >>"$W/out/facts.txt"
busy() { ask objectProp refreshButton busy | tr -d '\n'; }
idle() { [ "$(busy)" = false ]; }
boxes() { ask shelfGeometry | awk '{print $2, $3}' | tr '\n' ' '; }
offset() { ask offset | tr -d '\n'; }
settle 3
shot home-albums
read -r wx wy <<<"$(winat)"
pointer "$(printf 'm %s %s\nw 4' "$((wx + 700))" "$((wy + 500))")"
settle 3
at=$(offset)
expect "Home is scrolled" "$([ "${at%%.*}" -gt 0 ] && echo yes)" yes
for name in favoriteAlbums favoriteTracks serviceShelf suggested:discover suggested:forgotten suggested:newReleases; do
    declare "before_${name//[^a-zA-Z]/_}=$(ids "$name")"
done
boxes_before=$(boxes)
# tiles in each shelf of the page; fewer WHAT BEFORE AFTER prints the shelves that lost some
counts() { ask shelves | awk '{print $1, $3}'; }
fewer() { paste -d' ' <(echo "$1") <(echo "$2") | awk '$4 + 0 < $2 + 0 {printf "%s %d->%d ", $1, $2, $4}'; }
counts_before=$(counts)
shot home-before
expect "the button rests" "$(busy)" false

echo FEmusic_mixed_for_you >"$W/ytm/hold"
clickrect refreshButton
is_busy() { [ "$(busy)" = true ]; }
wait_until "the button to be busy" 5 is_busy
sleep 1
expect "the held shelf keeps its tiles" "$(ids serviceShelf)" "$before_serviceShelf"
expect "no shelf waits or goes" "$(all_filled 6 && echo all)" all
shot home-busy
rm "$W/ytm/hold"
wait_until "the answers" 60 idle
settle 3
shot home-after
for name in favoriteAlbums favoriteTracks serviceShelf suggested:discover suggested:forgotten suggested:newReleases; do
    var="before_${name//[^a-zA-Z]/_}"
    expect "$name shows other things" "$([ "$(ids "$name")" != "${!var}" ] && echo yes)" yes
done
expect "no shelf moved or changed its height" "$(boxes)" "$boxes_before"
expect "the offset stays" "$(offset)" "$at"
expect "no shelf of Home has fewer tiles" "$(fewer "$counts_before" "$(counts)")" ""
ask shelves | cut -d' ' -f1-3 >>"$W/out/facts.txt"

# a new window draws the favorites again, and nothing else does
sample=$(ids favoriteTracks)
go history
go home
expect "the sample stays while the window is open" "$(ids favoriteTracks)" "$sample"
restart_window
wait_until "Home in the new window" 60 all_filled 6
expect "a new window draws another sample" "$([ "$(ids favoriteTracks)" != "$sample" ] && echo yes)" yes

# the button is free again when a shelf left the page while it waited, without a failure told, and when the account's
# answers were dropped. The wait is past what the daemon keeps a click from asking again.
sleep 30
held_click() {
    echo FEmusic_mixed_for_you >"$W/ytm/hold"
    clickrect refreshButton
    wait_until "the button to be busy" 5 is_busy
}
told=$(ask notices)
held_click
ui surface home "{\"zones\":{\"shelves\":[$(shelf s-fav favoriteTracks '')]}}"
rm "$W/ytm/hold"
wait_until "the button to be free after its shelf left" 60 idle
expect "and nothing is said to have failed" "$(ask notices)" "$told"
ui surface home "{\"zones\":{\"shelves\":[$(shelf s-fav favoriteTracks ''),$(shelf s-mixes serviceShelf '"shelf":"mixes",')]}}"
wait_until "Home's shelves" 60 all_filled 2
sleep 30
held_click
rpc libraries.setOptions "{\"library\":\"$lib\",\"hideAI\":false}" >/dev/null
wait_until "the button to be free after the account's answers were dropped" 20 idle
rm "$W/ytm/hold"
wait_until "Home's shelves" 60 all_filled 2

# a slow shelf: the other pages' buttons are free, Home's frees itself after 20 s
sleep 30
held_click
ui open library "$lib"
wait_until "the library page" 15 ask_is "library/$lib" route
settle 1
expect "another page's button isn't blocked" "$(busy)" false
go home
expect "Home's still waits" "$(busy)" true
wait_until "the button to be free while its shelf is still held" 25 idle
rm "$W/ytm/hold"

# the daemon's command
drawn() { rpc recs.home '{}' | jsonq '[i["id"] for s in d["shelves"] if s["id"] == "discover" for i in s["items"]]'; }
before=$(drawn)
expect "the command answers" "$(dp suggestions refresh 2>&1)" "Drew new suggestions"
expect "and draws another Discover" "$([ "$(drawn)" != "$before" ] && echo yes)" yes

# Discover's title opens the whole selection, which its own button draws anew; a tile plays through it from there
ui surface home "{\"zones\":{\"shelves\":[$(shelf s-disc suggested '"shelf":"discover",')]}}"
go home
wait_until "Discover alone" 60 all_filled 1
listed() { ask props ServiceShelfPage entries | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(" ".join(e["item"]["id"] for e in d[0]) if d else "")'; }
whole() { rpc recs.home '{}' | jsonq '" ".join(i["id"] for s in d["shelves"] if s["id"] == "discover" for i in s["items"])'; }
more_history() { [ "$(ask namedAll "Discover, see all" | wc -l)" -ge 1 ]; }
wait_until "the title's link" 10 more_history
clicknamed "Discover, see all"
wait_until "Discover's page" 15 ask_is "serviceShelf/suggested:discover" route
has_songs() { [ -n "$(listed)" ]; }
wait_until "its songs" 30 has_songs
settle 3
expect "the page lists the whole selection in order" "$(listed)" "$(whole)"
shot discover-page
first=$(listed)
read -r px py clicked _ < <(ask tilePoint track "")
wclick "$px" "$py"
queued() { rpc queue.list '{}' | jsonq 'len(d["items"])'; }
whole_queued() { [ "$(queued)" -ge "$(wc -w <<<"$first")" ]; }
wait_until "a tile to play through the list" 15 whole_queued
expect "from the tile clicked" "$(rpc player.status '{}' | jsonq 'd["track"]["id"]')" "$clicked"
dp pause >/dev/null
clickrect refreshButton
wait_until "the answers" 60 idle
settle 3
expect "the page's button draws another Discover in place" "$([ "$(listed)" != "$first" ] && echo yes)" yes
expect "and the page shows it" "$(listed)" "$(whole)"
shot discover-page-after
ui back
wait_until "Home again" 15 ask_is "home/" route

# YouTube Music's page: mixes and the Discover mix come in another order, the Trending chart doesn't
ui open library "$lib"
wait_until "the library page" 15 ask_is "library/$lib" route
page_filled() { [ "$(ask shelves | awk '$1 ~ /^(mixes|new-from-artists|new-releases|trending|discover)$/ && $3 > 0' | wc -l)" = 5 ] && ! ask shelfGeometry | grep -q waiting; }
wait_until "its shelves" 60 page_filled
settle 3
for name in mixes discover trending; do declare "page_$name=$(ids "$name")"; done
page_boxes=$(boxes)
page_counts=$(counts)
ask shelves | cut -d' ' -f1-3 >>"$W/out/facts.txt"
shot library-before
clickrect refreshButton
wait_until "the answers" 60 idle
settle 3
shot library-after
expect "Mixed for you comes in another order" "$([ "$(ids mixes)" != "$page_mixes" ] && echo yes)" yes
expect "the Discover mix comes in another order" "$([ "$(ids discover)" != "$page_discover" ] && echo yes)" yes
expect "the chart keeps its order" "$(ids trending)" "$page_trending"
expect "no shelf of the page moved" "$(boxes)" "$page_boxes"
expect "no shelf of the page has fewer tiles" "$(fewer "$page_counts" "$(counts)")" ""

[ "$failed" = 0 ]
