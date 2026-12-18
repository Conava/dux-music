# The player's looks and options end to end: the floating player (size, place, page ends, fill, open area), the seekbar across
# the bar, the labelled play button, the queue header's switch, Clear and Undo, the pane tabs and the blurred background.
# GAP_MAX (default 80 ms) is the longest frame gap allowed while the full view morphs; the worst gaps go to
# facts.txt. Screenshots land in the output folder.
failed=0
GAP_MAX=${GAP_MAX:-80}
SETTLE=0.8
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
holds() { # NAME CONDITION-RESULT(1|0) DETAIL
    if [ "$2" = 1 ]; then fact "ok   $1 ($3)"; else fail "$1 ($3)"; fi
}
gaps() {
    local worst
    worst=$(tr ' ' '\n' <"$W/out/$1.frames" | sort -n | tail -1)
    fact "gap $1: worst ${worst:--} ms of $(wc -w <"$W/out/$1.frames") frames"
    if [ -z "$worst" ]; then fail "gap $1: no frames"; elif [ "$worst" -gt "$GAP_MAX" ]; then fail "gap $1: $worst ms over $GAP_MAX"; fi
}
leg() { # NAME CMD...: frames around CMD, then the check
    local name=$1
    frames "$@"
    gaps "$name"
}
# status FIELD: a field of the daemon's player status
status() { rpc player.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"][sys.argv[1]])' "$1"; }
# rectw NAME: "X Y W H" of an item, "" when none shows
rectw() { ask rect "$1" | cut -d' ' -f1-4; }
# num NAME INDEX: a field of the item's rect
num() { rectw "$1" | cut -d' ' -f"$2"; }
# crop NAME FROM X Y W H
crop() { magick "$W/out/$2.png" -crop "$5x$6+$3+$4" +repage -strip "$W/out/$1.png"; }
# cap NAME: a shot of the main window
cap() {
    local x y w h
    read -r x y w h < <(hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music")
print(*c["at"], *c["size"])')
    grim -g "$x,$y ${w}x$h" "$W/out/$1.png"
}
wheel() { pointer w "$1"; settle 1 150; }
# openpane PANE: the full view open with that pane
openpane() {
    ui expand true
    settle
    # toggling the element of the pane that already shows would close it
    if [ "$1" = queue ]; then
        [ -z "$(rectw queueClear)" ] && ui element queue view
    else
        { [ -z "$(rectw paneTabs)" ] || [ -n "$(rectw queueClear)" ]; } && ui element "$1" view
    fi
    settle
}

# Generated music: a lyrics fixture, and many small albums so Albums scrolls. Zulu Album sorts last by title.
dir="$W/music/Lyric Test/Fixture"
mkdir -p "$dir"
magick -size 600x600 -seed 7 "plasma:#6366f1-#0f172a" -blur 0x24 "$dir/cover.png"
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$dir/cover.png" -map 0 -map 1 -t 120 -c:v copy \
    -disposition:v attached_pic -metadata title="Synced Track" -metadata artist="Lyric Test" -metadata album="Fixture" \
    -metadata track=1 "$dir/1.flac"
{
    for i in $(seq 2 4 110); do
        printf '[%02d:%02d.00]Verse line at second %d of the fixture\n' $((i / 60)) $((i % 60)) "$i"
    done
} >"$dir/1.lrc"
for i in $(seq -w 1 30) Zulu; do
    mkdir -p "$W/music/Filler $i/Album $i"
    echo "$W/music/Filler $i/Album $i/1.flac|Song $i|Filler $i|$([ "$i" = Zulu ] && echo "Zulu Album" || echo "Album $i")"
done | xargs -P 8 -I{} bash -c 'IFS="|" read -r f t a b <<<"$1"; ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 30 -metadata title="$t" -metadata artist="$a" -metadata album="$b" -metadata track=1 "$f"' _ {}
rpc libraries.scan "{\"library\":\"$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(d[0]["id"])')\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Album 30" | tr -d '\n')" ] && break
    sleep 0.2
done
sleep 2

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 1
ui look dark bento
ui pageOptions albums '{"sort":"title"}'
go home
dp play "$W/music/Lyric Test" >/dev/null
sleep 2
# one open and close first: the page text switches its antialiasing after the first cycle
expand true
expand false

# 1. Floating: size and place, the page's end above the pill, its fill grows, a click outside its buttons opens the full view and seeks nowhere
ui playerLook floating
settle 1.5
go home
read -r bx by bw bh < <(ask barRect)
expect "floating: pill height is the token" "$bh" 64
holds "floating: pill is at most 720 wide" "$([ "$bw" -le 720 ] && echo 1)" "$bw"
read -r px py pw ph _ < <(ask rect kept:home/)
holds "floating: pill is centred on the content pane" "$([ -n "$px" ] && [ "$(((bx + bw / 2) - (px + pw / 2)))" -ge -3 ] && [ "$(((bx + bw / 2) - (px + pw / 2)))" -le 3 ] && echo 1)" "pill centre $((bx + bw / 2)), pane centre $((px + pw / 2))"
cap floating-home
# the pill's row: cover, title with the heart, then ⋮, shuffle, previous, play and next; lyrics and queue have no button on it
# on_pill LABEL: "X Y", the centre of the pill's item with that name, "" when it has none
on_pill() { ask namedUnder floatingPlayer "$1"; }
holds "floating: the pill has a heart" "$([ -n "$(on_pill Favorite)" ] && echo 1)" "$(ask namedAll Favorite | head -3 | tr '\n' ';')"
holds "floating: there is no Queue, Lyrics or panel button on the pill" "$([ -z "$(on_pill Queue)" ] && [ -z "$(on_pill Lyrics)" ] && [ -z "$(on_pill "Lyrics and queue")" ] && echo 1)" "$(on_pill Queue);$(on_pill "Lyrics and queue")"
# x of each part, left to right
read -r hx _ < <(on_pill Favorite)
read -r mx _ < <(on_pill More)
read -r sx _ < <(on_pill Shuffle)
read -r vx _ < <(on_pill Previous)
read -r nx _ < <(on_pill Next)
holds "floating: heart, ⋮, shuffle, previous, next from left to right" "$([ -n "$hx$mx$sx$vx$nx" ] && [ "$hx" -lt "$mx" ] && [ "$mx" -lt "$sx" ] && [ "$sx" -lt "$vx" ] && [ "$vx" -lt "$nx" ] && echo 1)" "$hx $mx $sx $vx $nx"
holds "floating: next ends at the pill's end" "$(read -r x _ < <(on_pill Next); [ "$((bx + bw - x))" -le 32 ] && echo 1)" "$(on_pill Next), pill $bx $bw"
# open_menu: opens the pill's ⋮ menu and sets ids to its entries' ids, one line. Not in a subshell: the first
# pointer call starts the pointer helper in the shell that makes it.
open_menu() {
    local x y
    read -r x y < <(on_pill More)
    wclick "$x" "$y"
    wait_until "the pill's menu" 5 menu_open
    ids=$(ask menuEntries | python3 -I -c 'import json, sys; print(" ".join(e["id"] for e in json.load(sys.stdin)))')
}
menu_open() { [ "$(ask menuEntries)" != "[]" ]; }
focus_left() { [ "$(ask focused)" != "$1" ]; }
close_menu() {
    wtype -k Escape
    wait_until "the pill's menu to leave" 5 ask_is 0 menusShown
}
fixed="repeat goToArtist goToAlbum addToPlaylist sleep speed device details"
open_menu
expect "floating: the ⋮ menu is the fixed list" "$ids" "$fixed"
grim "$W/out/floating-menu.png"
close_menu
# the panel toggle in the window header opens the view the panel showed last, and closes it
expect "floating: the header has the panel toggle" "$([ -n "$(ask rect headerPanel)" ] && echo 1)" 1
clickrect headerPanel
wait_until "the header toggle to open the queue" 10 ask_is queue panel
expect "floating: the header toggle opens the queue first" "$(ask panel)" queue
cap header-panel-open
clickrect headerPanel
wait_until "a second click to close it" 10 ask_is "" panel
expect "floating: a second click closes it" "$(ask panel)" ""
ui act pane lyrics
wait_until "the lyrics panel" 10 ask_is lyrics panel
settle 1.5
clickrect headerPanel
wait_until "the panel to close" 10 ask_is "" panel
settle 1.5
clickrect headerPanel
wait_until "the panel to open" 10 ask_is lyrics panel
expect "floating: it opens the view the panel showed last" "$(ask panel)" lyrics
clickrect headerPanel
wait_until "the next click to close it" 10 ask_is "" panel
expect "floating: the next click closes it" "$(ask panel)" ""
# without the header the ⋮ menu takes the toggle
ui titleBars false
settle 1.5
read -r bx by bw bh < <(ask barRect)
expect "floating: no header, no header toggle" "$(ask rect headerPanel)" ""
open_menu
expect "floating: without the header the ⋮ menu shows lyrics and queue" "$ids" "$fixed sidePanel"
grim "$W/out/floating-menu-no-header.png"
ask menuTrigger "Lyrics and queue" >/dev/null
wait_until "the menu entry to open the panel" 10 ask_is lyrics panel
expect "floating: the menu entry opens the panel" "$(ask panel)" lyrics
ui titleBars true
settle 1.5
clickrect headerPanel
wait_until "the header toggle to close the menu's panel" 10 ask_is "" panel
expect "floating: the header toggle closes the panel the menu opened" "$(ask panel)" ""
# narrower, shuffle goes into the ⋮ menu first, then the heart; the ⋮ and the three buttons stay. The queue beside
# the page narrows the pill further than the window's least width would.
ui act pane queue
settle 1
last=init
for ww in 1500 1300 1200 1150 1100 1060 1020 980 940 900 860; do
    hyprctl dispatch "hl.dsp.window.resize({x=$ww,y=1000})" >/dev/null
    settle 1
    read -r bx by bw bh < <(ask barRect)
    state="$([ -n "$(on_pill Shuffle)" ] && echo s)$([ -n "$(on_pill Favorite)" ] && echo h)"
    buttons="$([ -n "$(on_pill More)" ] && [ -n "$(on_pill Previous)" ] && [ -n "$(on_pill Next)" ] && echo 1)"
    fact "pill $bw wide: ${state:-none}"
    expect "floating: ⋮, previous and next stay at $bw" "$buttons" 1
    [ "$last" != init ] && [ "${#state}" -gt "${#last}" ] && fail "floating: $bw shows more than a wider pill ($last -> $state)"
    if [ "$state" != "$last" ]; then
        cap "floating-$bw-${state:-none}"
        open_menu
        close_menu
        case "$state" in
        sh) expect "floating: at $bw the menu has no favorite or shuffle" "$ids" "$fixed" ;;
        h) expect "floating: at $bw shuffle moved into the menu" "$ids" "shuffle $fixed" ;;
        "") expect "floating: at $bw the heart and shuffle moved into the menu" "$ids" "favorite shuffle $fixed" ;;
        *) fail "floating: at $bw the heart left before shuffle ($state)" ;;
        esac
    fi
    last=$state
done
holds "floating: the narrowest pill moved both" "$([ -z "$last" ] && echo 1)" "${last:-none}"
ui act pane ""
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 1.5
read -r bx by bw bh < <(ask barRect)
# quick clicks on Next: Qt takes every second one as a double-click
read -r nx ny nw nh < <(ask namedAll Next | awk -v y="$by" '$2 >= y' | head -1)
dp play "$W/music" >/dev/null
sleep 1
before=$(status index)
if [ -n "$nx" ]; then
    read -r wx wy < <(winat)
    pointer m "$((wx + ${nx%.*} + ${nw%.*} / 2 - 2))" "$((wy + ${ny%.*} + ${nh%.*} / 2))"
    sleep 0.1
    pointer m "$((wx + ${nx%.*} + ${nw%.*} / 2))" "$((wy + ${ny%.*} + ${nh%.*} / 2))"
    sleep 0.3
    for _ in 1 2 3 4; do
        pointer c
        sleep 0.12
    done
    sleep 1.5
fi
expect "floating: four quick clicks on Next skip four tracks" "$(($(status index) - before))" 4
dp play "$W/music/Lyric Test" >/dev/null
sleep 1
go albums
read -r wx wy < <(winat)
pointer m "$((wx + 898))" "$((wy + 500))"
sleep 0.2
pointer m "$((wx + 900))" "$((wy + 500))"
sleep 0.5
wheel 20
wheel 20
read -r _ ty _ th < <(ask namedAll "Zulu Album, Single, Filler Zulu" | tail -1)
read -r bx by bw bh < <(ask barRect)
holds "floating: the last album ends above the pill" "$([ -n "$ty" ] && [ "$((ty + th))" -le "$by" ] && echo 1)" "tile bottom $((ty + th)), pill top $by"
cap floating-albums-end
go home
read -r rx ry rw rh _ < <(ask rect floatingOpen)
read -r bx by bw bh < <(ask barRect)
go tracks
settle 1
read -r wx wy < <(winat)
song() { dp ipc player.status | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print((d.get("result", d).get("track") or {}).get("title"))'; }
before=$(song)
pointer m "$((wx + bx + 100))" "$((wy + by + bh + 4))"
sleep 0.2
pointer d
pointer u
settle 0.5
holds "floating: a click below the player does nothing" "$([ -n "$before" ] && [ "$(song)" = "$before" ] && [ "$(ask route)" = "tracks/" ] && echo 1)" "$before, then $(song), on $(ask route)"
go home
settle 1
read -r rx ry rw rh _ < <(ask rect floatingOpen)
holds "floating: the open area shows" "$([ -n "$rx" ] && echo 1)" "$rx $ry $rw $rh"
read -r bx by bw bh < <(ask barRect)
# a shot has a pixel per device pixel, the window's boxes are logical: scale them (the window is 1600 wide)
fillbox() { # NAME SHOT
    local iw
    iw=$(magick identify -format %w "$W/out/$2.png")
    crop "$1" "$2" "$((bx * iw / 1600))" "$((by * iw / 1600))" "$((bw * iw / 1600))" "$((bh * iw / 1600))"
}
cap f-a
fillbox fill-a f-a
sleep 3
cap f-b
fillbox fill-b f-b
if cmp -s "$W/out/fill-a.png" "$W/out/fill-b.png"; then fail "floating: the fill did not grow in three seconds"; else fact "ok   floating: the fill grows while playing"; fi
# a click in the free area opens the full view and leaves the position alone; a drag across it too
dp pause >/dev/null
rpc player.seek '{"position":20}' >/dev/null
sleep 1
before=$(status position)
read -r wx wy < <(winat)
# the whole pill beneath its buttons opens the full view: the strip above the buttons, the title, the end cap
opens_full() { # NAME X Y
    click "$((wx + $2))" "$((wy + $3))"
    settle 1
    expect "floating: a click on $1 opens the full view" "$(ask viewOpen)" true
    expect "floating: a click on $1 leaves the position alone" "$(status position)" "$before"
    ui expand false
    settle 1
}
opens_full "the strip above the buttons" "$((rx + rw / 2))" "$((ry + 3))"
opens_full "the title" "$((rx + 150))" "$((ry + rh / 2))"
opens_full "the end cap" "$((rx + rw - 6))" "$((ry + rh / 2))"
click "$((wx + rx + 150))" "$((wy + ry + rh / 2))"
settle 1
cap floating-full
leg floating-close ui expand false
pointer m "$((wx + rx + rw / 2))" "$((wy + ry + rh / 2))"
sleep 0.2
pointer d
pointer m "$((wx + rx + rw - 30))" "$((wy + ry + rh / 2))"
pointer u
settle 1
expect "floating: a drag across it leaves the position alone" "$(status position)" "$before"
ui expand false
settle 1
click "$((wx + rx + 3))" "$((wy + ry + 3))"
settle 1
expect "floating: a click in the corner, outside the pill's curve" "$(ask viewOpen)" false
# the keyboard: Tab reaches the pill, the arrows leave the position alone, Enter opens the full view
ui focusSearch
# each Tab waits for the focus to move, so a late key can't carry it past the pill unseen
reached=no
for _ in $(seq 1 60); do
    from=$(ask focused)
    wtype -k Tab
    wait_until "Tab to move the focus" 5 focus_left "$from"
    [ "$(ask focusObject | tr -d '\n')" = floatingOpen ] && {
        reached=yes
        break
    }
done
expect "floating: Tab reaches the pill" "$reached" yes
for k in Left Right; do
    wtype -k "$k"
    sleep 0.2
done
expect "floating: the arrows on the pill leave the position alone" "$(status position)" "$before"
wtype -k Return
wait_until "Enter to open the full view" 5 ask_is true viewOpen
expect "floating: Enter on the pill opens the full view" "$(ask viewOpen)" true
ui expand false
settle 1
dp resume >/dev/null
ui expand false
ui playerLook card
settle 1.5

# 2. Seekbar across: the zone spans the bar and a click in it seeks
dp pause >/dev/null
rpc player.seek '{"position":0}' >/dev/null
elem() { printf '{"type":"%s","hidden":false,"placement":"auto","options":{}}' "$1"; }
ui surface bar "{\"zones\":{\"seek\":[],\"across\":[$(elem elapsed),$(elem seekbar),$(elem duration)]}}"
settle 1.5
read -r ax ay aw ah _ < <(ask rect barAcross)
read -r bx by bw bh < <(ask barRect)
holds "across: the line spans the bar's width" "$([ -n "$ax" ] && [ "$aw" -ge $((bw - 80)) ] && echo 1)" "line $aw, bar $bw"
cap across
wclick "$((ax + aw * 3 / 4))" "$((ay + ah / 2))"
settle 1
fraction=$(python3 -I -c 'import sys; print(1 if 0.6 <= float(sys.argv[1]) / float(sys.argv[2]) <= 0.85 else 0)' "$(status position)" "$(status duration)")
holds "across: a click at 75% seeks" "$fraction" "position $(status position) of $(status duration)"
ui resetSurface bar

# 3. Labelled play: its width holds across play and pause
ui surface bar "{\"zones\":{\"controls\":[$(elem previous),{\"type\":\"playPause\",\"hidden\":false,\"placement\":\"auto\",\"options\":{\"label\":true}},$(elem next)]}}"
settle 1.5
dp pause >/dev/null
sleep 1
paused=$(num playPause 3)
cap label-paused
dp resume >/dev/null
sleep 1
playing=$(num playPause 3)
cap label-playing
holds "label: the play button has a width" "$([ -n "$paused" ] && [ "$paused" -gt 0 ] && echo 1)" "$paused"
expect "label: width is the same playing and paused" "$playing" "$paused"
ui resetSurface bar

# 4. Queue header: the switch turns continuing on and off, Clear empties the queue but the current track
rpc queue.continue '{"mode":"off"}' >/dev/null
openpane queue
cap queue-header
expect "queue: continuing starts off" "$(status continuing)" False
clickrect continueSwitch
settle 1
expect "queue: the switch turns continuing on" "$(status continuing)" True
clickrect continueSwitch
settle 1
expect "queue: the switch turns it off again" "$(status continuing)" False
holds "queue: the header shows Clear" "$([ -n "$(rectw queueClear)" ] && echo 1)" "queueClear"
# order: the current index and the queue's track ids
order() { rpc queue.list '{}' | python3 -I -c 'import json, sys; r = json.load(sys.stdin)["result"]; print(r["index"], [i["track"]["id"] for i in r["items"]])'; }
rpc queue.jump '{"index":2}' >/dev/null
settle 1
whole=$(order)
count=$(rpc queue.list '{}' | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)["result"]["items"]))')
holds "queue: the queue to clear has several entries" "$([ "$count" -gt 3 ] && echo 1)" "$count entries"
clickrect queueClear
settle 1
expect "queue: Clear keeps only the current track" "$(status length)" 1
holds "queue: Clear offers Undo" "$([ -n "$(ask namedAll Undo)" ] && echo 1)" "no Undo button"
cap queue-cleared
clicknamed Undo
settle 1
queue_is() { [ "$(status length)" = "$1" ]; }
wait_until "queue: Undo brings the entries back" 5 queue_is "$count"
expect "queue: Undo restores the order and the current track" "$(order | sed 's/^[0-9]* //')" "${whole#* }"
expect "queue: Undo keeps the playing entry" "$(status index)" "${whole%% *}"
clickrect queueClear
settle 1
expect "queue: Clear again keeps only the current track" "$(status length)" 1
ui expand false
dp play "$W/music" >/dev/null
sleep 1

# 5. Tabs and background: the Queue tab, Last used, blur. The tabs need a track with lyrics.
dp play "$W/music/Lyric Test" >/dev/null
sleep 1
openpane lyrics
cap tabs-lyrics
clickunder paneTabs Queue
settle 1
holds "tabs: the Queue segment shows the queue" "$([ -n "$(rectw queueClear)" ] && echo 1)" "queueClear"
cap tabs-queue
ui expand false
settle 1
ui expand true
settle 1.5
holds "tabs: Last used reopens the queue" "$([ -n "$(rectw queueClear)" ] && echo 1)" "queueClear"
ui expand false
# the generated filler tracks have no cover, and the background shows only with one
dp play "$W/music/Lyric Test" >/dev/null
ui nowPlayingPatch '{"background":"blur"}'
settle 2
leg blur-open ui expand true
holds "background: the blurred cover is behind the full view" "$([ -n "$(rectw fullBackground)" ] && echo 1)" "fullBackground"
cap background-blur
leg blur-close ui expand false
ui nowPlayingPatch '{"background":"plain"}'

# 6. Lyrics: a track change with reduce motion still draws
dp play "$W/music/Lyric Test" >/dev/null
sleep 1
rpc player.seek '{"position":12}' >/dev/null
openpane lyrics
settle 2
cap lyrics-blur
rows=$(ask lyricsRows | wc -w)
holds "lyrics: lines are drawn" "$([ "$rows" -gt 3 ] && echo 1)" "$((rows - 1)) rows"
ui reduceMotion true
settle 0.5 150
rpc player.next '{}' >/dev/null
sleep 2
cap lyrics-reduced
holds "lyrics: the view survives a track change with reduced motion" "$([ "$(ask viewOpen)" = true ] && echo 1)" "viewOpen"
ui reduceMotion false
ui expand false
# 7. Full view blur background: the lyric text against the blurred cover, dark and light, dark and bright cover; and the
# pane tabs sit the same distance from the pane's edge in the lyrics and the queue
contrast() { # contrast SHOT: WCAG ratio of the strongest text in the right half of the window to the background around it
    python3 -I -c '
import sys
from PIL import Image
im = Image.open(sys.argv[1]).convert("RGB")
w, h = im.size
im = im.crop((w // 2, h // 6, w - 8, h - h // 6))
lin = lambda c: ((c / 255 / 12.92) if c / 255 <= 0.03928 else (((c / 255) + 0.055) / 1.055) ** 2.4)
lum = lambda p: 0.2126 * lin(p[0]) + 0.7152 * lin(p[1]) + 0.0722 * lin(p[2])
px = list(im.getdata())
ls = sorted(lum(p) for p in px)
bg = ls[len(ls) // 2]
far = sorted(ls, key=lambda v: -abs(v - bg))[: max(1, len(ls) // 300)]
fg = sum(far) / len(far)
a, b = max(fg, bg), min(fg, bg)
print(f"{(a + 0.05) / (b + 0.05):.2f}")' "$W/out/$1.png"
}
for tone_name in dark:"#0a0a14-#1c1c34" bright:"#fff7b8-#ffe45c"; do
    n=${tone_name%%:*}
    d="$W/music/Cover $n/Cover $n"
    mkdir -p "$d"
    magick -size 600x600 -seed 5 "plasma:${tone_name#*:}" -blur 0x24 "$d/cover.png"
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$d/cover.png" -map 0 -map 1 -t 120 -c:v copy \
        -disposition:v attached_pic -metadata title="Cover $n Track" -metadata artist="Cover $n" -metadata album="Cover $n" \
        -metadata track=1 "$d/1.flac"
    cp "$dir/1.lrc" "$d/1.lrc"
done
ui nowPlayingPatch '{"background":"blur"}'
for mode in dark light; do
    for n in dark bright; do
        ui look "$mode" bento
        dp play "$W/music/Cover $n" >/dev/null
        sleep 1.5
        rpc player.seek '{"position":12}' >/dev/null
        dp pause >/dev/null
        openpane lyrics
        settle 2.5
        cap "contrast-$mode-$n-lyrics"
        lyr_x=$(num paneTabs 1)
        ui element queue view
        settle 1.5
        cap "contrast-$mode-$n-queue"
        fact "contrast $mode mode, $n cover: lyrics $(contrast "contrast-$mode-$n-lyrics"):1, queue $(contrast "contrast-$mode-$n-queue"):1; pane tabs x lyrics $lyr_x queue $(num paneTabs 1)"
        expect "pane tabs: the same inset in the lyrics and the queue ($mode, $n)" "$(num paneTabs 1)" "$lyr_x"
        ui element lyrics view
        ui expand false
        settle 1
    done
done
ui nowPlayingPatch '{"background":"plain"}'
ui look dark bento

exit $failed
