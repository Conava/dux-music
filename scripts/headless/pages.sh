# headless-timeout: 600
# The pages, Home and navigation features end to end with real clicks: the Library entry, its tabs, their order, the
# page top that stays, Import and New playlist on the Playlists tab, the folded search field on a narrow window, the
# playing tile, shelf titles and arrows, the page header tint, Speed dial and Genre chips, the
# title-bars-off rail, the header search field (also on an online search page), a library's page and its sections, the
# Playlists page's collection tiles and the cover dialog's shape swatches. Needs
# SERVER=1: the Downloads tile shows only with a server.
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
# header_checked NAME: the header search field sits in the middle of the header, and the header has no more button
header_checked() {
    local hx hy hw hh fx fy fw fh off
    read -r hx hy hw hh _ <<<"$(ask rect windowHeader)"
    read -r fx fy fw fh _ <<<"$(ask rect headerSearchField)"
    off=$(((fx * 2 + fw) - (hx * 2 + hw)))
    check "$1: the header field is centered, within 1 px ($off/2 px off)" test "${off#-}" -le 2
    expect "$1: the header has no more button" "$(ask namedAll More | awk -v end="$((hy + hh))" 'NF && $2 < end' | wc -l)" 0
}
lt() { [ "$1" -lt "$2" ]; }
gt() { [ "$1" -gt "$2" ]; }
# fgt A B: A > B for decimals
fgt() { awk -v a="$1" -v b="$2" 'BEGIN { exit !(a > b) }'; }
count() { grep -c .; }
yesno() { "$@" && echo yes || echo no; }
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 2
}
# pixel SHOT X Y: "R G B" averaged over 6x6 px at a point relative to the main window
pixel() {
    local wx wy
    read -r wx wy < <(winat)
    python3 -I -c 'import sys
from PIL import Image
x, y = int(sys.argv[2]), int(sys.argv[3])
print(*Image.open(sys.argv[1]).convert("RGB").crop((x, y, x + 6, y + 6)).resize((1, 1), Image.BOX).getpixel((0, 0)))' "$W/out/$1.png" "$((wx + $2))" "$((wy + $3))"
}
# spread "R G B": how far apart the channels are, 0 for a grey
spread() { python3 -I -c 'import sys; v = [int(a) for a in sys.argv[1].split()]; print(max(v) - min(v))' "$1"; }
# apart "R G B" "R G B": the largest channel difference
apart() { python3 -I -c 'import sys; a = [int(v) for v in sys.argv[1].split()]; b = [int(v) for v in sys.argv[2].split()]; print(max(abs(x - y) for x, y in zip(a, b)))' "$1" "$2"; }
tone() { # tone FILE TITLE ARTIST ALBUM TRACK GENRE SECONDS
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((200 + $5 * 20)):duration=$7" -metadata title="$2" -metadata artist="$3" -metadata album="$4" -metadata track="$5" -metadata genre="$6" "$1" </dev/null
}
home_shelves() { # home_shelves TYPE:SIZE...: a Home with just these shelves
    local rows="" spec
    for spec in "$@"; do
        rows="$rows${rows:+,}{\"id\":\"${spec%%:*}\",\"type\":\"${spec%%:*}\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"layout\":\"carousel\",\"size\":\"${spec##*:}\"}}"
    done
    ui surface home "{\"zones\":{\"shelves\":[$rows]}}"
    settle 1.5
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

# One played album first: a play counts after half of a 40 s track, which is heard while the rest is generated.
mkdir -p "$W/music/Played Artist/Played Album"
tone "$W/music/Played Artist/Played Album/1.flac" "Played Track" "Played Artist" "Played Album" 1 Rock 40 || exit 1
rpc libraries.scan "{\"library\":\"$local_lib\"}" >/dev/null
settle_scan "Played Album"
rpc player.play "{\"album\":\"$(ask albumId "Played Album" | tr -d '\n')\"}" >/dev/null
play_start=$SECONDS

genres=(Rock Jazz Pop Folk)
n=0
for name in Aurora Bravo Cobalt Crimson Delta Echo Fjord Gamma Harbor Indigo Juniper Kilo Lantern Mosaic Nimbus Opal Prism Quartz Raven Sierra Slate Tundra Umbra Velvet Willow Xenon Yonder Zephyr; do
    mkdir -p "$W/music/Artist $name/$name"
    tone "$W/music/Artist $name/$name/1.flac" "$name One" "Artist $name" "$name" 1 "${genres[$((n % 4))]}" 3 || exit 1
    n=$((n + 1))
done
# a red and a grey cover: the page tint follows the colour, and a grey cover gives a neutral tint
ffmpeg -loglevel error -f lavfi -i color=c=0xC02020:s=240x240 -frames:v 1 "$W/music/Artist Crimson/Crimson/cover.png" </dev/null
ffmpeg -loglevel error -f lavfi -i color=c=0x808080:s=240x240 -frames:v 1 "$W/music/Artist Slate/Slate/cover.png" </dev/null
mkdir -p "$W/music/Long Artist/Long Album"
for i in $(seq -w 1 30); do
    tone "$W/music/Long Artist/Long Album/$i.flac" "Long $i" "Long Artist" "Long Album" "$((10#$i))" Jazz 2 || exit 1
done
rpc libraries.scan "{\"library\":\"$local_lib\"}" >/dev/null
settle_scan Zephyr "Long Album" Crimson Slate
sleep 3
# heard past half of the track, then paused: the album stays the queue's origin and the play counted
while [ $((SECONDS - play_start)) -lt 24 ]; do sleep 1; done
dp pause >/dev/null
crimson=$(ask albumId Crimson | tr -d '\n')
slate=$(ask albumId Slate | tr -d '\n')
long=$(ask albumId "Long Album" | tr -d '\n')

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
# the page top stays while the list scrolls under it
read -r wx wy < <(winat)
pointer m "$((wx + 900))" "$((wy + 600))"
sleep 0.3
pointer w 15
settle 1.5
check "the track list scrolled" fgt "$(ask offset)" 300
expect "the page top stays while the list scrolls" "$(ask rect pageTabs) $(ask rect scopedSearch)" "$tabs_at $field_at"
shot library-scrolled
clickunder pageTabs Albums
settle 2
expect "a picked tab starts at the top" "$(ask offset | cut -d. -f1)" 0
clickunder pageTabs Artists
settle 2
go home
clicknamed Library
settle 2
expect "Library reopens on the remembered tab" "$(ask topItem)" "Artist Aurora"
# a tab drops what was typed in the field
ui focusSearch
wtype Auro
settle 1
expect "the field filters the tab" "$(ask props BrowsePage filterText)" '["Auro"]'
clickunder pageTabs Albums
settle 2
expect "another tab starts unfiltered" "$(ask props BrowsePage filterText) $(ask objectText scopedSearch)" '[""] '
clicknamed "Aurora, Single, Artist Aurora"
settle 2
expect "an album opens from Library's Albums tab" "$(ask route | cut -d/ -f1)" album
expect "Library stays lit for the opened album" "$(ask navLit)" page:collection
shot library-album-lit
ui back
settle 1.5
# ---- Order and visibility of the tabs
sections() { # sections NAME...: the Library tabs, a leading - hides one
    local s out=
    for s in "$@"; do out="$out,{\"type\":\"${s#-}\",\"hidden\":$([ "$s" = "${s#-}" ] && echo false || echo true)}"; done
    ui pageOptions collection "{\"sections\":[${out#,}]}"
    settle 1.5
}
sections playlists artists -albums tracks
expect "the tabs follow the set order without the hidden one" "$(tabs_in_order)" "playlists artists tracks sources"
expect "the first tab shows when the open one is hidden" "$(tab_shown)" '["playlists"]'
clickunder pageTabs Artists
settle 1.5
clicknamed "Page options"
settle 1.5
shot library-options
wtype -k Escape
settle 1.5
expect "the options sheet leaves the shown tab" "$(tab_shown)" '["artists"]'
sections tracks albums artists playlists

# overlaps: how many headings and rows of the shown list lie over the one before them
overlaps() {
    { ask props .section section; ask props .section y; ask props .section height; ask props MediaRow y; ask props MediaRow height; } | python3 -I -c 'import json, sys
names, hy, hh, ry, rh = [json.loads(l) for l in sys.stdin]
# the view itself has a section property too, and it holds no text
b = sorted([(y, h) for n, y, h in zip(names, hy, hh) if isinstance(n, str)] + list(zip(ry, rh)))
print(sum(y + h > n[0] + 0.5 for (y, h), n in zip(b, b[1:])))'
}
# ---- Import and New playlist on the Playlists tab
clickunder pageTabs Playlists
settle 1.5
expect "without a local playlist no heading for them" "$(ask mainShown "On this device")" 0
expect "Import is there without the heading" "$(ask namedAll Import | count)" 1
expect "and not beside the server's heading" "$(ask namedUnder sectionHeading Import)" ""
shot library-playlists-no-local
playlist=$(rpc localPlaylists.create '{"name":"Evening"}' | jsonq 'd["id"]')
settle 2
expect "one Import button" "$(ask namedAll Import | count)" 1
expect "headings and rows don't overlap after a playlist joins" "$(overlaps)" 0
expect "the local playlists have their heading" "$(ask mainShown "On this device")" 1
check "Import stands beside it" test -n "$(ask namedUnder sectionHeading Import)"
shot library-playlists-grouped
clicknamed Import
settle 1.5
expect "Import asks for the file" "$(ask mainShown "Import playlist")" 1
wtype -k Escape
settle 1
ui pageOptions playlists '{"layout":"grid"}'
settle 1.5
expect "a grid has no headings" "$(ask mainShown "On this device")" 0
expect "Import is above a grid" "$(ask namedAll Import | count)" 1
shot library-playlists-grid
ui pageOptions playlists '{"layout":"list"}'
settle 1.5
clickrect newPlaylist
settle 1.5
check "New playlist opens its dialog" gt "$(ask mainShown "New playlist")" 1
wtype -k Escape
settle 1
rpc localPlaylists.delete "{\"id\":\"$playlist\"}" >/dev/null
settle 1.5
expect "the heading goes with the last local playlist" "$(ask mainShown "On this device")" 0
clickunder pageTabs Artists
settle 2
expect "the next tab keeps no heading of the playlists" "$(ask mainShown "On Server")" 0
clickunder pageTabs Playlists
settle 1.5

# ---- The page's search field folds into a button on a narrow window
resize 640 900
check "narrow: the search button shows" test -n "$(ask rect searchButton)"
expect "narrow: the title isn't cut" "$(ask mainShown Library)" 2
tabs_at=$(ask rect pageTabs)
shot library-narrow
clickrect searchButton
settle 1
check "the button opens the field over the title" gt "$(ask rect scopedSearch | cut -d' ' -f3)" 500
expect "the tabs stay while the field is open" "$(ask rect pageTabs)" "$tabs_at"
wtype Serv
settle 1
shot library-narrow-search
expect "the field takes the keys" "$(ask objectText scopedSearch)" Serv
wtype -k Escape
settle 1
expect "Escape clears the field" "$(ask objectText scopedSearch)" ""
expect "the cleared field stays open" "$(ask rect searchButton)" ""
wtype -k Escape
settle 1
check "a second Escape folds it" test -n "$(ask rect searchButton)"
ui focusSearch
settle 1
wtype Mi
settle 1
expect "the search shortcut's focus opens it" "$(ask objectText scopedSearch)" Mi
clickunder pageTabs Tracks
settle 1.5
check "a tab folds it again" test -n "$(ask rect searchButton)"
resize 1600 1000

ui navPages "home favorites playlists collection"

# ---- Columns line up across local and server rows
go tracks
settle 1.5
cols=$(ask columnXs Album album)
shot tracks-columns
hx=$(grep '^header ' <<<"$cols" | cut -d' ' -f2)
lx=$(grep -v '^header ' <<<"$cols" | grep "^$local_lib " | head -1 | cut -d' ' -f2)
sx=$(grep -v '^header ' <<<"$cols" | grep "^$lib " | head -1 | cut -d' ' -f2)
check "Tracks shows a local and a server row with the Album header ($(tr '\n' ';' <<<"$cols"))" test -n "$hx" -a -n "$lx" -a -n "$sx"
check "the Album cell is at the same x on a local and a server row ($lx, $sx)" test "${lx:-0}" -ge "$((${sx:-0} - 1))" -a "${lx:-0}" -le "$((${sx:-0} + 1))"
check "the Album cell is under its header ($hx, $sx)" test "${sx:-0}" -ge "$((${hx:-0} - 20))" -a "${sx:-0}" -le "$((${hx:-0} + 20))"

# ---- Page header tint
ui pref pageHeader '"tint"'
ui open album "$crimson"
settle 2.5
read -r shown sat <<<"$(ask tint)"
expect "a red cover tints the page" "$shown" shown
check "the red tint is saturated ($sat)" fgt "$sat" 0.3
shot tint-red
red=$(pixel tint-red 800 90)
ui open album "$slate"
settle 2.5
read -r shown sat <<<"$(ask tint)"
expect "a grey cover tints the page" "$shown" shown
check "the grey tint is neutral ($sat)" fgt 0.08 "$sat"
shot tint-grey
grey=$(pixel tint-grey 800 90)
ui pref pageHeader '"plain"'
settle 2
expect "Plain draws no tint" "$(ask tint)" ""
shot tint-plain
plain=$(pixel tint-plain 800 90)
check "the red tint changes the header's pixels ($red against $plain)" gt "$(apart "$red" "$plain")" 10
check "the grey tint adds no hue ($grey against $red)" gt "$(spread "$red")" "$(($(spread "$grey") + 8))"
ui pref pageHeader '"tint"'

# ---- Home: the playing tile, shelf titles and arrows
# the one album in Favorite albums, so its row fits and the playing tile is in it
rpc marks.setFavorite "{\"library\":\"$local_lib\",\"kind\":\"album\",\"id\":\"$(ask albumId "Played Album" | tr -d "\n" | cut -d: -f2)\",\"favorite\":true}" >/dev/null
resize 1600 1000
home_shelves favoriteAlbums:m recentlyAdded:s
go home
expect "the album the queue plays from has the plate" "$(ask playingTiles | tr ';' '\n' | sort -u)" "Played Album"
shot home-playing
home_shelves favoriteAlbums:m
expect "no arrows when the row fits" "$(ask rect shelfNext)" ""
home_shelves favoriteAlbums:m recentlyAdded:s
read -r _ _ _ _ prev <<<"$(ask rect shelfPrev)"
read -r _ _ _ _ next <<<"$(ask rect shelfNext)"
expect "the first arrow starts disabled" "$prev" false
expect "the next arrow starts enabled" "$next" true
x0=$(ask carouselX)
clickrect shelfNext
settle 1.2
x1=$(ask carouselX)
check "next moves the row ($x0 -> $x1)" gt "$x1" "$x0"
read -r _ _ _ _ prev <<<"$(ask rect shelfPrev)"
expect "previous is enabled after paging" "$prev" true
shot home-arrows
for _ in $(seq 1 12); do
    read -r _ _ _ _ next <<<"$(ask rect shelfNext)"
    [ "$next" = true ] || break
    clickrect shelfNext
    settle 1
done
expect "the last page disables next" "$next" false
shot home-arrows-end
for _ in $(seq 1 12); do
    read -r _ _ _ _ prev <<<"$(ask rect shelfPrev)"
    [ "$prev" = true ] || break
    clickrect shelfPrev
    settle 1
done
expect "paging back disables previous" "$prev" false
expect "paging back returns to the start" "$(ask carouselX)" 0
resize 740 900
expect "a compact window of 740 shows no arrows" "$(ask rect shelfNext)" ""
resize 640 900
expect "a window of the minimum width shows no arrows" "$(ask rect shelfNext)" ""
resize 1600 1000
clicknamed "Recently added, see all"
settle 2
expect "the shelf title opens its page" "$(ask route)" "albums/recent"
ui back
settle 1.5

# ---- Genre chips and Speed dial
home_shelves genreChips:m speedDial:m
go home
shot home-chips
clicknamed Jazz
settle 2
route=$(ask route)
expect "a genre chip opens its genre" "$(echo "$route" | cut -d/ -f1)" genre
genre=${route#genre/}
ui back
settle 1.5
ui pinFirst genre "$genre"
ui pinFirst playlist "$lib:pl-1"
for _ in 1 2 3 4 5 6 7 8; do ui pinFirst view ""; done
sleep 1.5
tiles=$(ask dialTiles)
expect "Speed dial starts with Shuffle all" "$(echo "$tiles" | head -1 | cut -d' ' -f1-2)" "Shuffle all"
check "pinned entries come before the recent albums" test "$(echo "$tiles" | grep -n "^Server Mix" | cut -d: -f1)" -lt "$(echo "$tiles" | grep -n "^Played Album" | cut -d: -f1)"
check "the pinned genre is a tile" grep -q "^Jazz " <<<"$tiles"
check "the recently played album is a tile" grep -q "^Played Album " <<<"$tiles"
expect "cover-less tiles keep one size" "$(echo "$tiles" | grep "^First " | awk '{print $(NF-2), $(NF-1)}' | sort -u | wc -l)" 1
expect "a pinned custom page has no art" "$(echo "$tiles" | grep "^First " | awk '{print $NF}' | sort -u)" false
shot home-speed-dial
rm -f "$W/out/rows.txt"
for size in s m l; do
    home_shelves speedDial:$size
    resize 700 900
    tiles=$(ask dialTiles)
    echo "$size $(echo "$tiles" | awk '{print $(NF-3)}' | sort -u | wc -l)" >>"$W/out/rows.txt"
    shot "speed-dial-$size"
    resize 1600 1000
done
expect "Speed dial rows by size on a narrow window" "$(tr '\n' ' ' <"$W/out/rows.txt")" "s 1 m 2 l 3 "
home_shelves speedDial:m genreChips:m
resize 1600 1000
go home
clicknamed "Shuffle all"
settle 2
status=$(rpc player.status '{}')
expect "Shuffle all plays" "$(echo "$status" | jsonq 'd["state"]')" playing
expect "Shuffle all shuffles" "$(echo "$status" | jsonq 'd["shuffle"]')" True
check "Shuffle all queues the whole library" gt "$(echo "$status" | jsonq 'd["length"]')" 40
dp pause >/dev/null

# ---- The rail with title bars on and off
go home
home_shelves favoriteAlbums:m
read -r _ dy _ dh _ <<<"$(ask rect railDestinations)"
read -r _ sy _ _ _ <<<"$(ask rect railSettings)"
check "with title bars on the rail has Settings below its destinations ($sy)" gt "${sy:--1}" "$((${dy:-0} + ${dh:-0} - 1))"
shot rail-titlebar
ui titleBars false
settle 2
shot rail-no-titlebar
read -r _ sy _ sh _ <<<"$(ask rect railSettings)"
check "with title bars off the rail has Settings at the bottom ($sy)" gt "${sy:-0}" 700
# Search has its own rail entry above Settings, whatever the pages above it
clickunder railSearchEntry Search
settle 1.5
expect "the rail's Search entry opens search" "$(ask route | cut -d/ -f1)" search
go home
settle 1
# Tab from the search field around to Settings, then open it
focus=
for _ in $(seq 1 40); do
    wtype -k Tab
    sleep 0.25
    focus=$(ask focusName)
    [ "$focus" = Settings ] && break
done
expect "the rail's Settings is reachable with Tab" "$focus" Settings
ui titleBars true
settle 1.5

# ---- Header search: the field in the middle of a wide window, none on a narrow one
go albums
settle 1
read -r fx fy fw _ <<<"$(ask rect headerSearchField)"
check "wide: the header has the search field" test -n "$fx"
shot header-field-wide
header_checked "wide"
wclick "$((fx + fw / 2))" "$((fy + 10))"
settle 0.5 150
wtype Zeph
settle 1.5
expect "typing in the header field opens search" "$(ask route | cut -d/ -f1)" search
shot header-field-search
# narrowed while typing: the search page's own field shows with the query and goes on taking the keys
resize 700 900
expect "narrow: the header field gives way" "$(ask rect headerSearchField)" ""
expect "narrow: the search page's field keeps the query" "$(ask objectText scopedSearch)" Zeph
wtype yr
settle 1
expect "narrow: the search page's field took the focus" "$(ask objectText scopedSearch)" Zephyr
shot header-narrow
# widened again: the header field shows and takes over the focus
resize 1600 1000
headerFieldShows() { [ -n "$(ask rect headerSearchField)" ]; }
wait_until "the header field shows when widened" 5 headerFieldShows
settle 1
wtype x
settle 1
expect "widened: the header field took the focus" "$(ask objectText headerSearchField)" Zephyrx
# on an online library's search page the header field is that page's field; any library opens the route
server=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]')
ui open catalogSearch "$server/tracks"
wait_until "the online search page" 10 ask_is "catalogSearch/$server/tracks" route
settle 1
read -r fx fy fw _ <<<"$(ask rect headerSearchField)"
wclick "$((fx + fw / 2))" "$((fy + 10))"
settle 0.5 150
wtype Night
settle 1
expect "typing in the header field keeps the online search page" "$(ask route)" "catalogSearch/$server/tracks"
resize 700 900
settle 1
resize 1600 1000
go home

# ---- A library's page: its sections, a title opening the full list, then a section removed and added back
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
# the sheet's toggle row stands lowest of the rows named like the section
sheet_toggle() {
    read -r tx ty tw th < <(ask namedAll "$1" | sort -n -k2 | tail -1)
    wclick "$((tx + tw / 2))" "$((ty + th / 2))"
    settle 1.5
}
clicknamed "Page options"
settle 1.5
sheet_toggle Playlists
wtype -k Escape
settle 1.5
check "Playlists shows once its toggle is on" test -n "$(yof "Playlists, see all")"
clicknamed "Page options"
settle 1.5
sheet_toggle Albums
shot library-options-sheet
wtype -k Escape
settle 1.5
expect "a section turned off leaves the page" "$(yof "Albums, see all")" ""
clicknamed "Page options"
settle 1.5
sheet_toggle Albums
wtype -k Escape
settle 1.5
check "the section comes back" test -n "$(yof "Albums, see all")"
shot library-page-edited
go home

# ---- Light, right-to-left and compact variants: stills to read, plus the facts that can be checked
hover() { # hover NAME: the pointer rests on the named rect
    local x y w h e wx wy
    read -r x y w h e < <(ask rect "$1")
    [ -n "$x" ] || return 1
    read -r wx wy < <(winat)
    pointer m "$((wx + x + w / 2 - 2))" "$((wy + y + h / 2))"
    sleep 0.2
    pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
    sleep 1.5
}
variant() { # variant TAG: the page features in the current theme, language and window
    local t=$1
    ui pref pageHeader '"tint"'
    ui pageOptions albums '{"sort":"title"}'
    go albums
    shot "v-$t-albums"
    ui open album "$crimson"
    settle 2.5
    shot "v-$t-tint-red"
    ui pref pageHeader '"plain"'
    settle 2
    shot "v-$t-tint-plain"
    ui pref pageHeader '"tint"'
    home_shelves favoriteAlbums:m recentlyAdded:s
    go home
    shot "v-$t-shelf-start"
    local read1 read2
    read1=$(ask rect shelfPrev)
    read2=$(ask rect shelfNext)
    fact "variant $t: shelf prev '$read1' next '$read2'"
    clickrect shelfNext
    settle 1.2
    shot "v-$t-shelf-paged"
    fact "variant $t: carouselX after next $(ask carouselX), prev '$(ask rect shelfPrev)'"
    home_shelves genreChips:m speedDial:m
    go home
    shot "v-$t-speed-dial"
    ui pref navStyle '"rail"'
    settle 1
    hover railDestinations && shot "v-$t-rail-hover"
    ui pref navStyle '"auto"'
    go collection
    settle 2
    local i
    for i in 1 2 3 4 5 6 7 8; do
        wtype -k Tab
        settle 0.4 150
        fact "variant $t: focus after Tab $i: $(ask focusName)"
        [ "$i" -ge 3 ] && shot "v-$t-tabs-$i"
    done
}
ui pref themeMode '"light"'
settle 1
variant light
ui pref themeMode '"dark"'
ui pref language '"ar"'
settle 2
header_checked "rtl"
shot header-rtl
variant rtl
resize 700 900
variant compact-rtl
ui pref language '""'
settle 2
variant compact
resize 1600 1000
go home

# ---- Collection tiles on the Playlists page, then without a server
go playlists
settle 1.5
expect "no collection tiles by default" "$(ask namedAll Favorites | count)" 1
clicknamed "Page options"
settle 1.5
# the row is an extra, below the columns
pointer m 1280 900
pointer w 30
sleep 0.3
clicknamed "Collection tiles"
settle 1
shot collection-edit
wtype -k Escape
settle 1.5
expect "the Favorites tile shows once Collection tiles is on" "$(ask namedAll Favorites | count)" 2
expect "the Downloads tile shows with a server library" "$(ask namedAll Downloads | count)" 1
shot collection-tiles
clicknamed Favorites 2
settle 1.5
expect "a collection tile opens its page" "$(ask route)" "favorites/"
ui back
settle 1.5
# ---- The cover dialog's shape swatches: the accent shape is artShapeRatio of its tile, not the whole tile
cover_list=$(rpc localPlaylists.create '{"name":"Cover shapes"}' | jsonq 'd["id"]')
ui open playlist ":$cover_list"
settle 1.5
ui act playlistMenu cover
settle 1.5
shot cover-shapes
ratios=$(ask placeholderRatios)
fact "placeholder ratios: $ratios"
check "a placeholder's shape is artShapeRatio of its tile" python3 -I -c 'import json, sys
r = json.loads(sys.argv[1])
sys.exit(not r or any(abs(x - 0.46) > 0.03 for x in r))' "$ratios"
# picking a color, then a shape, stores both and closes the dialog
clicknamed green
settle 0.5
clicknamed heart
settle 1.5
expect "a picked color and shape reach the daemon" "$(rpc localPlaylists.get "{\"id\":\"$cover_list\"}" | jsonq 'd["cover"].get("accent", "") + " " + d["cover"].get("shape", "")')" "green heart"
ui back
settle 1.5
ui open playlist ":$cover_list"
settle 1.5
expect "the colored cover stays after reopening the playlist" "$(ask props AlbumArt accent | python3 -I -c 'import json,sys; print("green" in json.load(sys.stdin))')" True
ui back
settle 1.5
# ---- A server that goes down shows the cloud on its rows, and the columns still line up
go tracks
settle 1.5
expect "no cloud on a row while the server is up" "$(ask namedAll "Server unreachable" | count)" 0
kill "${SERVER_PIDS##* }"
rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
server_down() { rpc libraries.list '{}' | jsonq "[l for l in d if l['id'] == '$lib'][0]['available']" | grep -qx False; }
wait_until "the server library marked unreachable" 60 server_down
settle 2
cols=$(ask columnXs Album album)
shot tracks-server-down
check "a server row shows the cloud while its server is down" test "$(ask namedAll "Server unreachable" | count)" -gt 0
lx=$(grep -v '^header ' <<<"$cols" | grep "^$local_lib " | head -1 | cut -d' ' -f2)
sx=$(grep -v '^header ' <<<"$cols" | grep "^$lib " | head -1 | cut -d' ' -f2)
check "the Album cell is at the same x with the server down ($lx, $sx)" test -n "$lx" -a -n "$sx" -a "${lx:-0}" -ge "$((${sx:-0} - 1))" -a "${lx:-0}" -le "$((${sx:-0} + 1))"
ui back
settle 1.5

rpc libraries.remove "{\"library\":\"$lib\"}" >/dev/null
sleep 3
expect "the Downloads tile goes without a server" "$(ask namedAll Downloads | count)" 0
expect "the other tiles stay" "$(ask namedAll Favorites | count)" 2
clicknamed "Page options"
settle 1.5
# the row is an extra, below the columns
pointer m 1280 900
pointer w 30
sleep 0.3
clicknamed "Collection tiles"
settle 1
wtype -k Escape
settle 1.5
expect "the tiles go when Collection tiles is off" "$(ask namedAll Favorites | count)" 1

# ---- Folders, release types and disc titles
release() { # release DIR FILE TITLE ALBUM TRACK TAG=VALUE...
    local dir=$1 file=$2 title=$3 album=$4 track=$5 tags=() t
    shift 5
    for t in "$@"; do tags+=(-metadata "$t"); done
    mkdir -p "$dir"
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((300 + track * 20)):duration=3" -metadata title="$title" \
        -metadata artist="Kind Artist" -metadata album="$album" -metadata track="$track" "${tags[@]}" "$dir/$file" </dev/null || exit 1
}
shelf="$W/music/0 Shelf/Kind Artist"
for t in 1 2; do
    release "$shelf/Long Player" "1-$t.flac" "Side One $t" "Long Player" "$t" disc=1 DISCSUBTITLE="The Studio Takes" DATE=2011 ORIGINALDATE=1971-04-02
    release "$shelf/Long Player" "2-$t.flac" "Side Two $t" "Long Player" "$t" disc=2 DISCSUBTITLE="Demos" DATE=2011 ORIGINALDATE=1971-04-02
done
release "$shelf/Short Player" 1.flac "Short One" "Short Player" 1 RELEASETYPE=ep DATE=1974
release "$shelf/On Stage" 1.flac "Stage One" "On Stage" 1 RELEASETYPE=album RELEASETYPE=live DATE=1976
release "$shelf/Collected" 1.flac "Collected One" "Collected" 1 RELEASETYPE=compilation DATE=1980
rpc libraries.scan "{\"library\":\"$local_lib\"}" >/dev/null
settle_scan "Long Player" "Short Player" "On Stage" Collected

go home
clicknamed Library
settle 1.5
# one source, on this computer: the tab is Folders and shows its folders, no card to get through first
tab() { [ -n "$(ask namedUnder pageTabs "$1")" ]; }
clickunder pageTabs Folders
listed() { [ -n "$(ask namedAll "$1")" ]; }
wait_until "the source's folders" 20 listed "0 Shelf, 1 folder"
settle 1
expect "the tab shows the folders, not a card" "$(ask props SourcesPage tab) $(ask rects sourceCard)" '["sources"] '
expect "no tab is called Sources" "$(tab Sources && echo shown)" ""
shot folders-tab
clicknamed "0 Shelf, 1 folder"
wait_until "the shelf's folders" 20 listed "Kind Artist, 4 folders"
settle 1
wtype -k BackSpace
wait_until "Backspace to go up" 20 listed "0 Shelf, 1 folder"
settle 1
wtype -k BackSpace
settle 1.5
expect "Backspace at the top leads into no list" "$(ask rects sourceCard)$(listed "0 Shelf, 1 folder" && echo ' folders')" " folders"
# a second source brings the cards back, on the page left open; removing it takes them away again
mkdir -p "$W/second/Two"
cp "$shelf/Short Player/1.flac" "$W/second/Two/1.flac"
second=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Second\",\"folders\":[\"$W/second\"]}" | jsonq 'd["id"]')
cards_are() { [ "$(ask rects sourceCard | grep -c .)" = "$1" ]; }
wait_until "two source cards" 30 cards_are 2
expect "with two sources the tab is Sources" "$(tab Sources && echo shown)" shown
settle 1
shot sources-two
rpc libraries.remove "{\"library\":\"$second\"}" >/dev/null
wait_until "the folders again" 30 listed "0 Shelf, 1 folder"
expect "one source again, no card" "$(ask rects sourceCard)" ""
expect "and the tab is Folders" "$(tab Folders && echo shown)" shown
# several folders in the one source: its top lists them, with play for all of them
roots=$(rpc libraries.list '{}' | jsonq '__import__("json").dumps([l for l in d if l["id"] == "'"$local_lib"'"][0]["config"]["folders"])')
rpc libraries.update "{\"library\":\"$local_lib\",\"folders\":$(python3 -I -c 'import json, sys; print(json.dumps(json.loads(sys.argv[1]) + [sys.argv[2]]))' "$roots" "$W/second")}" >/dev/null
# the folder shown stays; the source's name now leads up to the list of its folders
local_name=$(rpc libraries.list '{}' | jsonq '[l["name"] for l in d if l["id"] == "'"$local_lib"'"][0]')
crumb() { [ "$(ask namedUnder sourcesPage "$local_name" | grep -c .)" -ge 1 ] && [ "$(ask props SourcesPage single)" = "[false]" ]; }
wait_until "the step up" 30 crumb
settle 1
clickunder sourcesPage "$local_name"
wait_until "the second folder at the top" 30 listed "second, 1 folder"
settle 1
shot folders-roots
total=$(rpc browse.tracks "{\"library\":\"$local_lib\",\"limit\":1}" | jsonq 'd["total"]')
queued() { [ "$(rpc queue.list '{}' | jsonq 'len(d["items"])')" = "$total" ]; }
clickunder sourcesPage Play
wait_until "Play to take every folder's tracks" 15 queued
dp pause >/dev/null 2>&1
rpc libraries.update "{\"library\":\"$local_lib\",\"folders\":$roots}" >/dev/null
wait_until "the one folder again" 30 listed "0 Shelf, 1 folder"
settle 1
shot folders-top
clicknamed "0 Shelf, 1 folder"
wait_until "the shelf's folders" 20 listed "Kind Artist, 4 folders"
settle 1
clicknamed "Kind Artist, 4 folders"
wait_until "the artist's folders" 20 listed "Long Player, 4 tracks"
settle 1
expect "one folder per release" "$(ask namedAll "Long Player, 4 tracks" | count)" 1
shot folders-artist
clicknamed "Long Player, 4 tracks"
settle 1.5
expect "the folder's tracks are listed" "$(ask props SourcesPage path | grep -c 'Long Player')" 1
shot folders-album
ui back
settle 1

ui open artist "$(ask artistId "Kind Artist" | tr -d '\n')"
settle 2.5
for heading in Albums "EPs and singles" "Live albums" Compilations; do
    check "the artist page has $heading" test "$(ask mainShown "$heading")" -ge 1
done
shot artist-releases
ui open album "$(ask albumId "Long Player" | tr -d '\n')"
settle 2.5
expect "a disc shows its title" "$(ask mainShown "Disc 1: The Studio Takes")" 1
shot album-discs

[ "$failed" = 0 ]
