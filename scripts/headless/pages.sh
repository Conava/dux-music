# Navigation with real clicks: the Library tabs and opening an album from them, New playlist, the header search field, a
# server library's page and its full list, and a server that goes down. Needs SERVER=1.
failed=0
fact() {
    echo "$1" >>"$W/out/facts.txt"
}
fail() {
    echo "FAIL $1" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # expect NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
# check NAME COMMAND...: ok when the command succeeds
check() {
    local name=$1
    shift
    if "$@"; then fact "ok   $name"; else fail "$name"; fi
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
gt() { [ "$1" -gt "$2" ]; }
count() { grep -c .; }
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 2
}
tone() { # tone FILE TITLE ARTIST ALBUM TRACK GENRE SECONDS
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((200 + $5 * 20)):duration=$7" -metadata title="$2" -metadata artist="$3" -metadata album="$4" -metadata track="$5" -metadata genre="$6" "$1" </dev/null
}
settle_scan() { # settle_scan ALBUM...: until every album shows in the UI
    local a
    for a in "$@"; do
        for _ in $(seq 1 80); do
            [ -n "$(ask albumId "$a" | tr -d '\n')" ] && break
            sleep 0.2
        done
    done
}
lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]' 2>/dev/null)
if [ -z "$lib" ]; then
    echo "FAIL no server library (run with SERVER=1)" | tee -a "$W/out/facts.txt"
    exit 1
fi
local_lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "local"][0]')
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1600 1000

for name in Aurora Bravo Cobalt; do
    mkdir -p "$W/music/Artist $name/$name"
    tone "$W/music/Artist $name/$name/1.flac" "$name One" "Artist $name" "$name" 1 Rock 3 || exit 1
done
rpc libraries.scan "{\"library\":\"$local_lib\"}" >/dev/null
settle_scan Aurora Bravo Cobalt

# ---- Library entry and its tabs
expect "the default navigation" "$(ask navEntries)" "page:home page:favorites page:playlists page:collection"
tab_shown() { ask props BrowsePage type; }
tabs_in_order() { ask props PageHeader tabs | jsonlist '" ".join(t["value"] for t in d[0])'; }
jsonlist() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$1"; }
go home
clicknamed Library
settle 2
expect "the Library entry opens its page" "$(ask route)" "collection/"
expect "Library opens on Tracks" "$(tab_shown)" '["tracks"]'
expect "no Playlists tab while Playlists has its own entry" "$(tabs_in_order)" "tracks albums artists sources"
ui navPages "home favorites collection"
settle 1
expect "the tabs in their default order" "$(tabs_in_order)" "tracks albums artists playlists sources"
tabs_at=$(ask rect pageTabs)
field_at=$(ask rect scopedSearch)
for t in Albums:albums Artists:artists Playlists:playlists Tracks:tracks; do
    clickunder pageTabs "${t%:*}"
    settle 2
    expect "the ${t%:*} tab lists its type" "$(tab_shown)" "[\"${t#*:}\"]"
    expect "the ${t%:*} tab is remembered" "$(ask prefValue libraryTab)" "\"${t#*:}\""
    expect "the page top stays in place on ${t%:*}" "$(ask rect pageTabs) $(ask rect scopedSearch)" "$tabs_at $field_at"
    expect "New playlist shows on the Playlists tab only (${t%:*})" "$(ask rect newPlaylist | count)" "$([ "${t%:*}" = Playlists ] && echo 1 || echo 0)"
    shot "library-${t#*:}"
done
clickunder pageTabs Albums
settle 2
clicknamed "Aurora, Single, Artist Aurora"
settle 2
expect "an album opens from Library's Albums tab" "$(ask route | cut -d/ -f1)" album
expect "Library stays lit for the opened album" "$(ask navLit)" page:collection
shot library-album-lit
ui back
settle 1.5
# ---- New playlist on the Playlists tab
clickunder pageTabs Playlists
settle 1.5
clickrect newPlaylist
settle 1.5
check "New playlist opens its dialog" gt "$(ask mainShown "New playlist")" 1
wtype -k Escape
settle 1

# ---- Header search
go albums
settle 1
read -r fx fy fw _ <<<"$(ask rect headerSearchField)"
check "the header has the search field" test -n "$fx"
wclick "$((fx + fw / 2))" "$((fy + 10))"
settle 0.5 150
wtype Auro
settle 1.5
expect "typing in the header field opens search" "$(ask route | cut -d/ -f1)" search
shot header-field-search
go home

server=$lib
# ---- A library's page: its sections and a title opening the full list
yof() { ask namedAll "$1" | head -1 | cut -d' ' -f2; }
ui open library "$server"
wait_until "the library page" 10 ask_is "library/$server" route
settle 1.5
shot library-page
for s in Albums Artists Tracks; do
    check "the library page shows $s" test -n "$(yof "$s, see all")"
done
expect "the library page hides Playlists by default" "$(yof "Playlists, see all")" ""
clicknamed "Artists, see all"
settle 1.5
expect "a section title opens the library's list" "$(ask route)" "libraryList/$server/artists"
shot library-list-artists
ui back
wait_until "back on the library page" 10 ask_is "library/$server" route
settle 1
go home

# ---- A server that goes down shows the cloud on its rows
go tracks
settle 1.5
expect "no cloud on a row while the server is up" "$(ask namedAll "Server unreachable" | count)" 0
kill "${SERVER_PIDS##* }"
rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
server_down() { rpc libraries.list '{}' | jsonq "[l for l in d if l['id'] == '$lib'][0]['available']" | grep -qx False; }
wait_until "the server library marked unreachable" 60 server_down
settle 2
shot tracks-server-down
check "a server row shows the cloud while its server is down" test "$(ask namedAll "Server unreachable" | count)" -gt 0

[ "$failed" = 0 ]
