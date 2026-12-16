# headless-timeout: 600
# The pages, Home and navigation features end to end with real clicks: the playing tile, shelf titles and arrows, the
# Library entry and its tabs, the letter index, the page header tint, the album page side by side, Speed dial and Genre
# chips, the rail menu button and the title-bars-off rail, the header search field or button (also on an online search
# page), a library's page and its sections, the three Pages style rows, the Playlists page's collection tiles and the
# cover dialog's shape swatches. Needs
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
    expect "$1: the header has no more button" "$(ask namedAll More | awk -v end="$((hy + hh))" '$2 < end' | wc -l)" 0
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
# pick_option LABEL PREF WANTED OTHER: a real click in the settings window sets the app setting; it still does after the
# setting changed by other means (a row whose binding broke would think the option is still selected)
pick_option() {
    local point
    point=$(ask settingsPoint "$1" 0)
    [ -n "$point" ] || {
        fail "settings row '$1' shows"
        return
    }
    wclick ${point% *} ${point#* } "Dux Player Settings"
    settle 0.8 150
    expect "clicking '$1' sets $2" "$(ask prefValue "$2")" "$3"
    ui pref "$2" "$4"
    settle 0.8 150
    wclick ${point% *} ${point#* } "Dux Player Settings"
    settle 0.8 150
    expect "clicking '$1' again after $2 changed" "$(ask prefValue "$2")" "$3"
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
expect "the default navigation has no Library entry" "$(yesno grep -q page:collection <<<"$(ask navEntries)")" no
ui pinFirst page collection
settle 1
go home
clicknamed Library
settle 2
expect "the Library entry opens its page" "$(ask route)" "collection/"
expect "Library opens on Albums" "$(ask prefValue libraryTab)" '"albums"'
shot library-albums
clickunder libraryTabs Artists
settle 2
expect "the Artists tab is remembered" "$(ask prefValue libraryTab)" '"artists"'
expect "the Artists tab lists artists" "$(ask topItem)" "Artist Aurora"
shot library-artists
go home
clicknamed Library
settle 2
expect "Library reopens on the remembered tab" "$(ask topItem)" "Artist Aurora"
clickunder libraryTabs Albums
settle 2
expect "the Albums tab is remembered" "$(ask prefValue libraryTab)" '"albums"'
ui open album "$long"
settle 2
expect "an album opened with Albums in the navigation lights Albums" "$(ask navLit)" page:albums
ui pinFirst page albums
ui unpinFirst
settle 1
expect "Albums leaves the navigation" "$(yesno grep -q page:albums <<<"$(ask navEntries)")" no
go collection
settle 1.5
clicknamed "Aurora, Single, Artist Aurora"
settle 2
expect "an album opens from Library's Albums tab" "$(ask route | cut -d/ -f1)" album
expect "Library lights for the opened album when Albums isn't in the navigation" "$(ask navLit)" page:collection
shot library-album-lit

# ---- Letter index, on the Albums page and the Tracks page
ui pageOptions albums '{"sort":"title"}'
ui pref letterIndex false
go albums
settle 2
header=$(ask rect scopedSearch)
expect "no letter index while the setting is off" "$(ask rect letterIndex)" ""
ui pref letterIndex true
settle 2
check "the letter index shows when the setting is on and the list is sorted by name" test -n "$(ask rect letterIndex)"
expect "the index leaves the page header where it was" "$(ask rect scopedSearch)" "$header"
before=$(ask namedAll "Mosaic, Single, Artist Mosaic" | head -1 | cut -d' ' -f2)
shot letters-albums
clicknamed "Jump to M"
settle 1.5
after=$(ask namedAll "Mosaic, Single, Artist Mosaic" | head -1 | cut -d' ' -f2)
check "a letter click brings its first album to the top ($before -> $after)" test "${after:-9999}" -lt 330 -a "${after:-0}" -gt 20
expect "the letter of the top row is the current one" "$(ask props .currentLetter currentLetter)" '["M"]'
shot letters-jumped
read -r lx ly lw lh < <(ask namedAll "Jump to P" | head -1)
read -r wx wy < <(winat)
fact "hover at $lx $ly in the window at $wx $wy"
pointer m "$((wx + ${lx%.*} + ${lw%.*} / 2))" "$((wy + ${ly%.*} + ${lh%.*} / 2))"
sleep 0.6
shot letters-hover
check "the letters near the pointer grow" fgt "$(ask props .currentLetter hoverAmount | tr -d '[]')" 0.9
pointer m 5 5
expect "the index doesn't show for a sort that isn't by name" "$(ui pageOptions albums '{"sort":"added"}'; settle 1.5; ask rect letterIndex)" ""
ui pageOptions albums '{"sort":"title"}'
settle 1.5
check "the index shows again by name" test -n "$(ask rect letterIndex)"
check "a tall window lists every letter" test -n "$(ask namedAll "Jump to B")"
resize 1600 560
check "a short window drops letters" test -z "$(ask namedAll "Jump to B")"
check "a short window keeps the last letter" test -n "$(ask namedAll "Jump to Z")"
shot letters-short
resize 1600 1000
go tracks
settle 1.5
# the taller header leaves room for a subset of the letters, so M is only a dot here
clicknamed "Jump to L"
settle 1.5
expect "a letter click on the Tracks page puts its first track at the top" "$(ask topItem | cut -c1)" "L"
# the checks on the bar read a bar under the list, which the floating look doesn't have
ui playerLook card
# ---- Dragging the letter index: the list follows the pointer through letters and dots, past both ends and beside the
# bar, the wheel over the bar scrolls like the wheel over the list, and nothing stays held
go tracks
resize 1600 700
read -r wx wy < <(winat)
cells=$(ask letterCells)
fact "letter cells: $(tr '\n' ';' <<<"$cells")"
check "the Tracks page shows letters and dots" test "$(grep -c '^dot' <<<"$cells")" -gt 0 -a "$(grep -c '^letter' <<<"$cells")" -gt 4
cx=$(awk 'NR == 1 {print $3}' <<<"$cells")
# letter_y N: the window y of entry N (1 based)
letter_y() { awk -v n="$1" 'NR == n {print $4}' <<<"$cells"; }
ncells=$(wc -l <<<"$cells")
top_letter() { ask topItem | cut -c1; }
state() { ask letterState; }
# held_on LETTER: dragging, with LETTER current
held_is() { [ "$(state)" = "true $1" ]; }
reached() { [ "$(top_letter)" = "$1" ] || [ "$(ask atEnd)" = true ]; }
ui letterJumpsStart
ui timedFrom main
pointer m "$((wx + cx - 2))" "$((wy + $(letter_y 2)))"
sleep 0.1
pointer m "$((wx + cx))" "$((wy + $(letter_y 2)))"
sleep 0.3
pointer d
sleep 0.2
visited=''
for n in $(seq 3 "$ncells"); do
    line=$(sed -n "${n}p" <<<"$cells")
    kind=${line%% *}
    want=$(cut -d' ' -f2 <<<"$line")
    # a letter without items (#) hands over to the nearest one that has some
    [ "$want" = "#" ] && want=A
    pointer m "$((wx + cx))" "$((wy + $(letter_y "$n")))"
    wait_until "$kind $want to be current while dragging" 5 held_is "$want"
    # the last letters can't reach the top of a list that ends first
    wait_until "the list to put $want at the top or at its end" 5 reached "$want"
    visited="$visited $want"
done
fact "dragged through:$visited"
last=$(ask letterState | cut -d' ' -f2)
# past the bottom end and beside the bar, still held
pointer m "$((wx + cx))" "$((wy + $(letter_y "$ncells") + 120))"
wait_until "the last letter past the bottom end" 5 held_is "$last"
pointer m "$((wx + cx - 350))" "$((wy + $(letter_y "$ncells") + 120))"
sleep 0.4
expect "the drag goes on beside the bar" "$(state)" "true $last"
# back up past the top end: the first letter that has items
pointer m "$((wx + cx - 350))" "$((wy + $(letter_y 1) - 150))"
wait_until "the first letter past the top end" 5 held_is A
wait_until "the list at the top" 5 reached A
shot letters-dragged
pointer m "$((wx + cx))" "$((wy + $(letter_y 12)))"
sleep 0.4
held=$(state)
pointer u
sleep 0.6
expect "releasing ends the drag" "$(cut -d' ' -f1 <<<"$(state)")" false
topnow=$(ask topItem)
pointer m "$((wx + cx))" "$((wy + $(letter_y 5)))"
sleep 0.6
expect "the list stays where the release left it" "$(ask topItem)" "$topnow"
jumps=$(ask letterJumpsStop)
frames=$(ask timedStop)
nframes=$(wc -w <<<"$frames")
njumps=$(wc -w <<<"$jumps")
fact "drag: $njumps jumps in $nframes frames ($jumps)"
check "no more jumps than frames ($njumps jumps, $nframes frames)" test "$njumps" -le "$nframes"
check "no jump to the letter the list is already at ($jumps)" test -z "$(tr ' ' '\n' <<<"$jumps" | uniq -d)"
# Escape ends a drag; the pointer moving on afterwards leaves the list alone
pointer m "$((wx + cx))" "$((wy + $(letter_y 8)))"
sleep 0.2
pointer d
pointer m "$((wx + cx))" "$((wy + $(letter_y 9)))"
wait_until "a drag to start" 5 test "$(cut -d' ' -f1 <<<"$(state)")" = true
wtype -k Escape
sleep 0.4
expect "Escape ends the drag" "$(cut -d' ' -f1 <<<"$(state)")" false
topnow=$(ask topItem)
pointer m "$((wx + cx))" "$((wy + $(letter_y 14)))"
sleep 0.5
expect "nothing follows the pointer after Escape" "$(ask topItem)" "$topnow"
pointer u
sleep 0.3
# the wheel over the bar scrolls as far as over the list
clicknamed "Jump to H"
settle 1
off=$(ask offset)
pointer m "$((wx + 500))" "$((wy + 500))"
sleep 0.3
pointer w 2
sleep 0.8
over_list=$(python3 -I -c 'import sys; print(round(float(sys.argv[2]) - float(sys.argv[1]), 1))' "$off" "$(ask offset)")
pointer w -2
sleep 0.8
expect "the wheel over the list returns" "$(ask offset)" "$off"
pointer m "$((wx + cx - 2))" "$((wy + $(letter_y 6)))"
sleep 0.2
pointer m "$((wx + cx))" "$((wy + $(letter_y 6)))"
sleep 0.3
pointer w 2
sleep 0.8
over_bar=$(python3 -I -c 'import sys; print(round(float(sys.argv[2]) - float(sys.argv[1]), 1))' "$off" "$(ask offset)")
fact "wheel over the list moved $over_list, over the bar $over_bar"
check "the wheel over the bar scrolls the list ($over_bar)" fgt "$over_bar" 0
expect "the wheel over the bar scrolls as far as over the list" "$over_bar" "$over_list"
ui playerLook floating
pointer m 5 5
resize 1600 1000

# ---- Columns line up across local and server rows
go tracks
settle 1.5
clicknamed "Jump to F"
settle 1.5
cols=$(ask columnXs Album album)
shot tracks-columns
hx=$(grep '^header ' <<<"$cols" | cut -d' ' -f2)
lx=$(grep -v '^header ' <<<"$cols" | grep "^$local_lib " | head -1 | cut -d' ' -f2)
sx=$(grep -v '^header ' <<<"$cols" | grep "^$lib " | head -1 | cut -d' ' -f2)
check "Tracks shows a local and a server row with the Album header ($(tr '\n' ';' <<<"$cols"))" test -n "$hx" -a -n "$lx" -a -n "$sx"
check "the Album cell is at the same x on a local and a server row ($lx, $sx)" test "${lx:-0}" -ge "$((${sx:-0} - 1))" -a "${lx:-0}" -le "$((${sx:-0} + 1))"
check "the Album cell is under its header ($hx, $sx)" test "${sx:-0}" -ge "$((${hx:-0} - 20))" -a "${sx:-0}" -le "$((${hx:-0} + 20))"
ui pref letterIndex false
settle 1.5
expect "no letter index when the setting goes off" "$(ask rect letterIndex)" ""

# ---- Page header tint
ui pref pageHeader '"tint"'
ui pref albumLayout '"stacked"'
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

# ---- Album page side by side
ui pref albumLayout '"sideBySide"'
ui open album "$long"
settle 2.5
read -r hx hy hw hh <<<"$(ask heroRect)"
check "side by side: the card is narrower than the page ($hw)" lt "$hw" 720
read -r wx wy < <(winat)
pointer m "$((wx + 900))" "$((wy + 600))"
sleep 0.3
pointer w 12
settle 1.5
scrolled=$(printf '%.0f' "$(ask offset)")
check "the tracks scroll ($scrolled)" gt "$scrolled" 0
read -r _ hy2 _ <<<"$(ask heroRect)"
expect "the card stays while the tracks scroll" "$hy2" "$hy"
shot album-side-by-side
ui pref albumLayout '"stacked"'
ui open album "$long"
settle 2.5
read -r _ sy _ <<<"$(ask heroRect)"
pointer m "$((wx + 900))" "$((wy + 600))"
sleep 0.3
pointer w 12
settle 1.5
read -r _ sy2 _ <<<"$(ask heroRect)"
check "stacked: the cover scrolls away with the tracks ($sy -> $sy2)" lt "$sy2" "$sy"
ui pref albumLayout '"sideBySide"'
settle 2
resize 2400 1200
read -r _ _ w2400 _ <<<"$(ask heroRect)"
resize 2000 1200
read -r _ _ w2000 _ <<<"$(ask heroRect)"
expect "the card width is capped" "$w2000" "$w2400"
check "the capped card is at most 480 wide ($w2400)" lt "$w2400" 481
shot album-wide
resize 1000 1000
read -r _ _ w1000 _ <<<"$(ask heroRect)"
check "under the breakpoint the album stacks ($w1000)" gt "$w1000" 600
resize 700 900
read -r _ _ w700 _ <<<"$(ask heroRect)"
check "a compact window stacks ($w700)" gt "$w700" 450
resize 1600 1000
read -r _ _ w1600 _ <<<"$(ask heroRect)"
check "back to the wide window the card returns ($w1600)" lt "$w1600" 720
clicknamed "Edit page"
settle 1.5
expect "edit mode stacks: no side card" "$(ask heroRect)" ""
read -r gx _ <<<"$(ask namedAll "Group by disc" | head -1)"
check "edit mode: the editor takes the page's width ($gx)" lt "${gx:-9999}" 400
shot album-edit
clicknamed Done
settle 1.5
ui pref albumLayout '"stacked"'

# ---- Home: the playing tile, shelf titles and arrows
resize 1600 1000
home_shelves recentlyPlayed:m recentlyAdded:s
go home
expect "the album the queue plays from has the plate" "$(ask playingTiles | tr ';' '\n' | sort -u)" "Played Album"
shot home-playing
home_shelves recentlyPlayed:m
expect "no arrows when the row fits" "$(ask rect shelfNext)" ""
home_shelves recentlyPlayed:m recentlyAdded:s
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

# ---- Rail menu and the title-bars-off rail
go home
home_shelves recentlyPlayed:m
read -r _ _ railw _ <<<"$(ask rect railDestinations)"
clickrect railMenu
settle 1.5
read -r _ _ labelw _ <<<"$(ask rect railDestinations)"
check "the menu button shows labels ($railw -> $labelw)" gt "$labelw" "$railw"
expect "Automatic keeps the setting" "$(ask prefValue navStyle)" '"auto"'
expect "the labels are remembered" "$(ask prefValue autoRailLabels)" true
shot rail-labels
resize 700 900
expect "a narrow window keeps the bar under Automatic" "$(ask rect railMenu)" ""
resize 1600 1000
clickrect railMenu
settle 1.5
expect "the button hides the labels again" "$(ask prefValue autoRailLabels)" false
ui pref navStyle '"rail"'
settle 1
clickrect railMenu
settle 1.5
expect "with Rail the button switches to Rail with labels" "$(ask prefValue navStyle)" '"railLabels"'
clickrect railMenu
settle 1.5
expect "and back to Rail" "$(ask prefValue navStyle)" '"rail"'
ui pref navStyle '"auto"'
read -r _ dy _ dh _ <<<"$(ask rect railDestinations)"
read -r _ sy _ _ _ <<<"$(ask rect railSettings)"
check "with title bars on the rail has Settings below its destinations ($sy)" gt "${sy:--1}" "$((${dy:-0} + ${dh:-0} - 1))"
shot rail-titlebar
ui titleBars false
settle 2
shot rail-no-titlebar
read -r _ sy _ sh _ <<<"$(ask rect railSettings)"
check "with title bars off the rail has Settings at the bottom ($sy)" gt "${sy:-0}" 700
# the custom pages pinned above push Search past the rail's end
read -r wx wy < <(winat)
read -r rx ry rw rh _ <<<"$(ask rect railDestinations)"
pointer m "$((wx + rx + rw / 2))" "$((wy + ry + rh / 2))"
pointer w 20
settle 1 150
clickunder railDestinations Search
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

# ---- Header search: the field beside the title on a wide window, the button on a narrow one
go albums
settle 1
read -r fx fy fw _ <<<"$(ask rect headerSearchField)"
check "wide: the header has the search field" test -n "$fx"
expect "wide: the header has no search button" "$(ask rect headerSearchButton)" ""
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
check "narrow: the header has the search button" test -n "$(ask rect headerSearchButton)"
expect "narrow: the search page's field keeps the query" "$(ask objectText scopedSearch)" Zeph
wtype yr
settle 1
expect "narrow: the search page's field took the focus" "$(ask objectText scopedSearch)" Zephyr
shot header-button-narrow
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
go albums
settle 1
clickrect headerSearchButton
settle 1.5
expect "narrow: the search button opens search" "$(ask route | cut -d/ -f1)" search
resize 1600 1000
go home

# ---- A library's page: its sections, a title opening the full list, then a section removed and added back
yof() { ask namedAll "$1" | head -1 | cut -d' ' -f2; }
ui open library "$server"
wait_until "the library page" 10 ask_is "library/$server" route
settle 1.5
shot library-page
for s in Albums Artists Tracks Playlists; do
    check "the library page shows $s" test -n "$(yof "$s, see all")"
done
clicknamed "Artists, see all"
settle 1.5
expect "a section title opens the library's list" "$(ask route)" "libraryList/$server/artists"
shot library-list-artists
ui back
wait_until "back on the library page" 10 ask_is "library/$server" route
settle 1
clicknamed "Edit page"
settle 1
clicknamed "Remove Albums"
settle 1.5
expect "a removed section leaves the editor" "$(ask namedAll "Remove Albums")" ""
clicknamed "Add section"
settle 1.5
shot library-add-section
read -r ax ay aw ah < <(ask namedAll Albums | tail -1)
wclick "$((ax + aw / 2))" "$((ay + ah / 2))"
settle 1.5
clicknamed Done
settle 1.5
check "the section comes back after the last one shown" gt "$(yof "Albums, see all")" "$(yof "Playlists, see all")"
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
    ui pref albumLayout '"stacked"'
    ui pref letterIndex true
    ui pageOptions albums '{"sort":"title"}'
    go albums
    shot "v-$t-letters"
    ui pref letterIndex false
    ui open album "$crimson"
    settle 2.5
    shot "v-$t-tint-red"
    ui pref pageHeader '"plain"'
    settle 2
    shot "v-$t-tint-plain"
    ui pref pageHeader '"tint"'
    ui pref albumLayout '"sideBySide"'
    ui open album "$long"
    settle 2.5
    shot "v-$t-album-card"
    ui pref albumLayout '"stacked"'
    home_shelves recentlyPlayed:m recentlyAdded:s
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
    go home
    clicknamed Library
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

# ---- Settings, Pages, Style: real clicks, and each row keeps working after its setting changed elsewhere
ui settings pages
settle 2.5
pick_option Plain pageHeader '"plain"' '"tint"'
pick_option "Cover tint" pageHeader '"tint"' '"plain"'
pick_option "Side by side" albumLayout '"sideBySide"' '"stacked"'
pick_option Stacked albumLayout '"stacked"' '"sideBySide"'
pick_option "Letter index" letterIndex true false
shot settings-style
ui pref letterIndex false

# ---- Collection tiles on the Playlists page, then without a server
go playlists
settle 1.5
expect "no collection tiles by default" "$(ask namedAll Favorites | count)" 1
clicknamed "Edit page"
settle 1.5
clicknamed "Collection tiles"
settle 1
shot collection-edit
clicknamed Done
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
clicknamed "Jump to F"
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
clicknamed "Edit page"
settle 1.5
clicknamed "Collection tiles"
settle 1
clicknamed Done
settle 1.5
expect "the tiles go when Collection tiles is off" "$(ask namedAll Favorites | count)" 1

[ "$failed" = 0 ]
