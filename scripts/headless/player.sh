# headless-timeout: 900
# The player's looks and options end to end: the floating player (size, place, page ends, fill, open area), the seekbar's styles in the docked bar and the full view, the queue's ⋮ with Clear and
# Undo, and the full view's bottom bar layout: the lyrics and queue toggles and the area, Ambient mode and Card or Integrated
# controls from Settings and from ⋮ > Customize, the narrow layout, lyrics with nothing to show, right to left, and long
# title and artist lines that run round. Last, the side panel opening and closing by itself.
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
# openpane PANE: the full view open with that pane in its area ("" for none), through the toggles, so it is remembered
openpane() {
    local now
    ui expand true
    settle
    now=$(ask viewPane | tr -d '\n')
    [ "$now" != "$1" ] && ui element "${1:-$now}" view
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
# a track whose title, four artists and album are each too long for one line
long="$W/music/Long Lines/Long Album"
long_album="The Collected Recordings Of A Very Long Album Name From The Northern Lights Orchestra, Deluxe Anniversary Edition With Bonus Tracks"
mkdir -p "$long"
magick -size 600x600 -seed 3 "plasma:#e86f3a-#2a0f17" -blur 0x24 "$long/cover.png"
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$long/cover.png" -map 0 -map 1 -t 120 -c:v copy \
    -disposition:v attached_pic -metadata title="A Remarkably Long Song Title That Keeps Going Well Past The Edge Of Any Column" \
    -metadata album="$long_album" -metadata track=1 "$long/1.flac"
metaflac --set-tag="ARTIST=The Northern Lights Orchestra" --set-tag="ARTIST=Second Featured Singer With A Long Name" \
    --set-tag="ARTIST=Third Guest Who Also Sings" --set-tag="ARTIST=A Fourth Contributor" "$long/1.flac"
rpc libraries.scan "{\"library\":\"$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(d[0]["id"])')\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Album 30" | tr -d '\n')" ] && [ -n "$(ask albumId "$long_album" | tr -d '\n')" ] && break
    sleep 0.2
done
sleep 2

# a window taller than the output hangs off it, and clicks on its header miss: HEADLESS_SCALE=1.5 leaves 900 px
tall=$(hyprctl -j monitors | python3 -I -c 'import json, sys; m = json.load(sys.stdin)[0]; print(min(1000, int(m["height"] / m["scale"]) - 20))')
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=$tall})" >/dev/null
settle 1
ui look dark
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
# the pill's row: cover, title, then ⋮, the heart, shuffle, previous, play and next; lyrics and queue have no button on it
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
holds "floating: ⋮, heart, shuffle, previous, next from left to right" "$([ -n "$hx$mx$sx$vx$nx" ] && [ "$mx" -lt "$hx" ] && [ "$hx" -lt "$sx" ] && [ "$sx" -lt "$vx" ] && [ "$vx" -lt "$nx" ] && echo 1)" "$hx $mx $sx $vx $nx"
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
fixed="repeat volume goToArtist goToAlbum addToPlaylist sleep speed device details"
open_menu
expect "floating: the ⋮ menu is the fixed list" "$ids" "$fixed"
grim "$W/out/floating-menu.png"
close_menu
# Volume is in the ⋮: it names the level and opens the other players' volume panel, all by keyboard
level() { rpc player.status '{}' | python3 -I -c 'import json, sys; print(round(json.load(sys.stdin)["result"]["volume"]))'; }
loud=$(level)
open_menu
expect "floating: the volume entry names the level" "$(ask menuEntries | python3 -I -c 'import json, sys; print(next((e["text"] for e in json.load(sys.stdin) if e["id"] == "volume"), ""))')" "Volume: $loud%"
wtype -k Down
wtype -k Down
wtype -k Return
panel_shown() { [ -n "$(ask rect volumePanel)" ]; }
wait_until "the volume panel" 5 panel_shown
settle 1
grim "$W/out/floating-volume.png"
wtype -k Left
quieter() { [ "$(level)" -lt "$loud" ]; }
wait_until "the arrow to turn it down" 5 quieter
wtype -k Escape
panel_gone() { ! panel_shown; }
wait_until "Escape to close the panel" 5 panel_gone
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
    hyprctl dispatch "hl.dsp.window.resize({x=$ww,y=$tall})" >/dev/null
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
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=$tall})" >/dev/null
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
# that click goes to the page under the pill, where it can start another queue
dp play "$W/music/Lyric Test" >/dev/null
sleep 1
dp pause >/dev/null
rpc player.seek '{"position":20}' >/dev/null
sleep 1
before=$(status position)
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

# 1b. Card: its bar opens lyrics and queue, so the header has no panel button and the panel no switcher. Where the bar
# lacks a button for one (nothing playing, a compact window, a removed element) both stay.
shows_() { [ -n "$(rectw "$1")" ] && echo 1 || echo 0; }
panel_controls() { echo "$(shows_ headerPanel) $(shows_ panelSwitcher) $(shows_ panelClose)"; }
on_bar() { # LABEL: a real click on the bar's button
    local x y w h wx wy by
    read -r _ by _ _ < <(ask barRect)
    read -r x y w h < <(ask namedAll "$1" | awk -v y="$by" '$2 >= y' | head -1)
    read -r wx wy < <(winat)
    click "$((wx + ${x%.*} + ${w%.*} / 2))" "$((wy + ${y%.*} + ${h%.*} / 2))"
}
expect "card: no panel button in the header" "$(shows_ headerPanel)" 0
on_bar Queue
wait_until "the bar's button to open the queue" 10 ask_is queue panel
settle 1
expect "card: the panel has its close button, no switcher" "$(panel_controls)" "0 0 1"
cap card-panel-queue
on_bar Lyrics
wait_until "the bar's button to swap to the lyrics" 10 ask_is lyrics panel
settle 1
expect "card: the lyrics panel has no switcher either" "$(panel_controls)" "0 0 1"
cap card-panel-lyrics
# the ⋮ of either view shares the close button's row, at the same place
midx() { echo $(($(num "$1" 1) + $(num "$1" 3) / 2)); }
midy() { echo $(($(num "$1" 2) + $(num "$1" 4) / 2)); }
ends_before_close() { [ "$(($(num "$1" 1) + $(num "$1" 3)))" -le "$(num panelClose 1)" ] && echo 1; }
close_at=$(rectw panelClose)
more_at="$(midx lyricsSource) $(midy lyricsSource)"
expect "card: the lyrics ⋮ is level with the close button" "$(midy lyricsSource)" "$(midy panelClose)"
on_bar Queue
wait_until "the bar's button to swap to the queue" 10 ask_is queue panel
settle 1
expect "card: the close button stays put between the views" "$(rectw panelClose)" "$close_at"
expect "card: the queue's ⋮ is where the lyrics' one is" "$(midx queueMore) $(midy queueMore)" "$more_at"
holds "card: the queue's ⋮ ends before the close button" "$(ends_before_close queueMore)" "$(rectw queueMore) | $close_at"
# selecting: a row's cover is its checkbox; the second row's, down from the ⋮
read -r px _ < <(rectw sidePanel)
wclick "$((px + 80))" "$(($(midy queueMore) + 146))"
settle 1
read -r sx sy sw sh < <(ask namedAll "Select all")
holds "card, selecting: the actions end before the close button, in its row" "$([ -n "$sx" ] && [ "$((${sx%.*} + ${sw%.*}))" -le "$(num panelClose 1)" ] && [ "$((${sy%.*} + ${sh%.*} / 2))" = "$(midy panelClose)" ] && echo 1)" "$sx $sy $sw $sh | $(rectw panelClose)"
cap card-panel-selecting
wtype -k Escape
settle 1
# the keyboard: from the close button Tab goes on into the queue
ui focusItem panelClose
wtype -k Tab
settle 0.5
expect "card: Tab from the close button stays in the panel" "$(ask focusWithin sidePanel) $(ask focusWithin panelClose)" "true false"
clickrect queueMore
wait_until "the queue's menu" 5 menu_open
ask menuTrigger "Edit queue rows" >/dev/null
settle 1.5
cap card-panel-edit
wtype -k Escape
settle 1.5
ui pref language '"ar"'
settle 1.5
holds "card, rtl: the close button is at the left, the ⋮ right of it" "$([ "$(($(num panelClose 1) + $(num panelClose 3)))" -le "$(num queueMore 1)" ] && [ "$(midy queueMore)" = "$(midy panelClose)" ] && echo 1)" "close $(rectw panelClose), more $(rectw queueMore)"
cap card-panel-rtl
ui pref language '""'
settle 1.5
clickrect panelClose
wait_until "a click on the close button to close the panel" 10 ask_is "" panel
on_bar Lyrics
wait_until "the lyrics again" 10 ask_is lyrics panel
settle 1
ui playerLook floating
settle 1.5
expect "floating, panel open: the header button and the switcher are back" "$(panel_controls)" "1 1 1"
holds "floating: the lyrics ⋮ is below the switcher" "$([ "$(num lyricsSource 2)" -ge "$(($(num panelSwitcher 2) + $(num panelSwitcher 4)))" ] && echo 1)" "$(rectw lyricsSource) | $(rectw panelSwitcher)"
ui playerLook card
settle 1.5
expect "card, panel open: both are gone again" "$(panel_controls)" "0 0 1"
narrow() { hyprctl dispatch "hl.dsp.window.resize({x=700,y=$tall})" >/dev/null && settle 1.5; }
widen() { hyprctl dispatch "hl.dsp.window.resize({x=1600,y=$tall})" >/dev/null && settle 1.5; }
before=$(ask focused)
narrow
expect "card, compact: the bar has no buttons, so both stay" "$(panel_controls)" "1 1 1"
expect "card, turning compact: the focus is on the switcher" "$(ask focusWithin panelSwitcher)" true
cap card-panel-compact
widen
expect "card, widening: the focus is back where it was" "$(ask focused)" "$before"
ui reduceMotion true
before=$(ask focused)
narrow
expect "card, turning compact with reduce motion: the focus is on the switcher" "$(ask focusWithin panelSwitcher)" true
widen
expect "card, widening with reduce motion: the focus is back where it was" "$(ask focused)" "$before"
ui reduceMotion false
# the header button that opened the panel is gone once the window widens
ui act pane ""
narrow
ui focusItem headerPanel
wtype -k Return
wait_until "Enter on the header button to open the panel" 10 ask_is lyrics panel
settle 1
widen
expect "card, widening a panel the header opened: the focus is in the panel" "$(ask focusWithin sidePanel)" true
ui act pane ""
# nothing playing: no bar, so the header button is the way to the queue
rpc queue.clear '{}' >/dev/null
settle 1.5
expect "card, nothing playing: the header has the panel button" "$(shows_ headerPanel)" 1
clickrect headerPanel
wait_until "the header button to open the panel" 10 ask_is lyrics panel
settle 1
expect "card, nothing playing: the panel has the switcher" "$(panel_controls)" "1 1 1"
cap card-panel-idle
dp play "$W/music/Lyric Test" >/dev/null
settle 1.5
expect "card, playing again: both are gone" "$(panel_controls)" "0 0 1"
ui act pane ""
settle 1

dp pause >/dev/null
rpc player.seek '{"position":0}' >/dev/null

# 2b. The seekbar's styles, in the docked bar and the full view: a click and a drag seek in each, the size is the same in
# each, and only the wavy slider moves, while playing and without reduce motion. The floating player keeps its look.
seekdrag() { # FROM TO: a drag along the seekbar, in percent of its width
    local wx wy x y w h i
    read -r wx wy < <(winat)
    read -r x y w h < <(rectw mediaSeekbar)
    pointer m "$((wx + x + w * $1 / 100))" "$((wy + y + h / 2))"
    sleep 0.1
    pointer d
    for i in $(seq 1 8); do
        pointer m "$((wx + x + w * ($1 * (8 - i) + $2 * i) / 800))" "$((wy + y + h / 2))"
        sleep 0.03
    done
    pointer u
    settle 1
}
seekat() { # PERCENT: 1 when the position is there, within 2 percent of the track
    python3 -I -c 'import sys; at, of, want = map(float, sys.argv[1:]); print(1 if abs(at / of * 100 - want) <= 2 else 0)' "$(status position)" "$(status duration)" "$1"
}
wavemoves() { # 1 when the wave drifts, 0 when it lies still or isn't there
    local before
    before=$(ask props M3WaveProgress phase | tr -d ' \n')
    sleep 0.5
    [ "$(ask props M3WaveProgress phase | tr -d ' \n')" != "$before" ] && echo 1 || echo 0
}
go tracks
for place in docked full; do
    [ "$place" = full ] && ui expand true && settle 1.5
    sizes=""
    for style in bar-wavy dot-wavy bar-straight dot-straight solid; do
        case $style in
        solid) ui nowPlayingPatch '{"seekbar":"bar"}' ;;
        *) ui nowPlayingPatch "{\"seekbar\":\"slider\",\"seekHandle\":\"${style%-*}\",\"seekWavy\":$([ "${style#*-}" = wavy ] && echo true || echo false)}" ;;
        esac
        settle 1
        sizes+="$(rectw mediaSeekbar)|$(ask barRect | tr -d '\n')|$(rectw fullControls)"$'\n'
        read -r x y w h < <(rectw mediaSeekbar)
        wclick "$((x + w / 4))" "$((y + h / 2))"
        settle 1
        holds "seekbar $place $style: a click at 25% seeks" "$(seekat 25)" "position $(status position)"
        seekdrag 25 60
        holds "seekbar $place $style: a drag to 60% seeks" "$(seekat 60)" "position $(status position)"
        expect "seekbar $place $style: paused, nothing moves" "$(wavemoves)" 0
        cap "seek-$place-$style-paused"
        dp resume >/dev/null
        sleep 1
        expect "seekbar $place $style: the wave while playing" "$(wavemoves)" "$([ "${style#*-}" = wavy ] && echo 1 || echo 0)"
        cap "seek-$place-$style"
        dp pause >/dev/null
        settle 1
    done
    expect "seekbar $place: one size in every style" "$(sort -u <<<"${sizes%$'\n'}" | wc -l)" 1
done
ui nowPlayingPatch '{"seekbar":"slider","seekHandle":"bar","seekWavy":true}'
dp resume >/dev/null
ui reduceMotion true
sleep 1
expect "seekbar: with reduce motion the wave lies still" "$(wavemoves)" 0
ui reduceMotion false
dp pause >/dev/null

# 2c. Stopped with a current track (as after a start), the full view's seekbar takes a drag and play starts there
dp stop >/dev/null
settle 1
expect "stopped: nothing plays" "$(status state)" stopped
seekdrag 10 70
holds "stopped: a drag to 70% seeks" "$(seekat 70)" "position $(status position)"
expect "stopped: a seek starts nothing" "$(status state)" stopped
cap seek-stopped
dp resume >/dev/null
wait_until "play to start" 10 test "$(status state)" = playing
holds "stopped: play starts at the seek" "$(python3 -I -c 'import sys; print(1 if float(sys.argv[1]) / float(sys.argv[2]) >= 0.68 else 0)' "$(status position)" "$(status duration)")" "position $(status position) of $(status duration)"
dp pause >/dev/null
ui expand false
ui playerLook floating
settle 1.5
expect "floating: no seekbar of its own" "$(rectw mediaSeekbar)" ""
read -r bx by bw bh < <(ask barRect)
cap seek-floating-slider
fillbox seek-pill-slider seek-floating-slider
ui nowPlayingPatch '{"seekbar":"bar"}'
settle 1
cap seek-floating-bar
fillbox seek-pill-bar seek-floating-bar
if cmp -s "$W/out/seek-pill-slider.png" "$W/out/seek-pill-bar.png"; then fact "ok   floating: the seekbar's style changes nothing"; else fail "floating: the pill looks different with another seekbar style"; fi
ui nowPlayingPatch '{"seekbar":"slider"}'
ui playerLook card
settle 1.5

# 4. Queue: the header holds the count and its ⋮, whose menu offers Clear queue after a divider while there are two or
# more entries; Clear keeps the playing entry and offers Undo
dp play "$W/music" >/dev/null
sleep 1
openpane queue
cap queue-header
holds "queue: the header has its ⋮" "$([ -n "$(rectw queueMore)" ] && echo 1)" "queueMore"
# queue_menu: opens the queue's ⋮ menu and sets ids to its entries' ids
queue_menu() {
    clickrect queueMore
    wait_until "the queue's menu" 5 menu_open
    ids=$(ask menuEntries | python3 -I -c 'import json, sys; print(" ".join(e["id"] for e in json.load(sys.stdin)))')
}
# order: the current index and the queue's track ids
order() { rpc queue.list '{}' | python3 -I -c 'import json, sys; r = json.load(sys.stdin)["result"]; print(r["index"], [i["track"]["id"] for i in r["items"]])'; }
rpc queue.jump '{"index":2}' >/dev/null
settle 1
whole=$(order)
count=$(status length)
holds "queue: the queue to clear has several entries" "$([ "$count" -gt 3 ] && echo 1)" "$count entries"
queue_menu
expect "queue: the ⋮ menu with $count entries" "$ids" "edit add keep clear"
# keep: "on|off enabled|disabled" of the open menu's Keep playing
keep() { ask menuEntries | python3 -I -c 'import json, sys; e = next(e for e in json.load(sys.stdin) if e["id"] == "keep"); print("on" if e["on"] else "off", "enabled" if e["enabled"] else "disabled")'; }
auto_continue() { rpc settings.get '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["settings"]["autoContinue"])'; }
expect "queue: Keep playing is on by default" "$(keep)" "on enabled"
cap queue-menu
ask menuTrigger "Clear queue" >/dev/null
settle 1
expect "queue: Clear keeps only the current track" "$(status length)" 1
expect "queue: Clear stops continuing" "$(status continuing)" False
holds "queue: Clear offers Undo" "$([ -n "$(ask namedAll Undo)" ] && echo 1)" "no Undo button"
cap queue-cleared
clicknamed Undo
settle 1
queue_is() { [ "$(status length)" = "$1" ]; }
wait_until "queue: Undo brings the entries back" 5 queue_is "$count"
expect "queue: Undo restores the order and the current track" "$(order | sed 's/^[0-9]* //')" "${whole#* }"
expect "queue: Undo has it continue again" "$(status continuing)" True
expect "queue: Undo keeps the playing entry" "$(status index)" "${whole%% *}"
# the toasts move to the Settings window while it has the focus, and back once it is closed
ui settings appearance
wait_until "Settings to take the focus" 10 ask_is true settingsFocused
ui closeSettings
wait_until "Settings to close" 10 ask_is "" settingsPage
settle
ui removeFromQueue 3
wait_until "the entry to leave after Settings" 5 queue_is $((count - 1))
settle
holds "the Undo toast shows in the main window after Settings closed" "$([ -n "$(ask namedAll Undo)" ] && echo 1)" "no Undo button"
clicknamed Undo
wait_until "Undo to bring it back" 5 queue_is "$count"
queue_menu
ask menuTrigger "Clear queue" >/dev/null
settle 1
expect "queue: Clear again keeps only the current track" "$(status length)" 1
queue_menu
expect "queue: with one entry the menu has no Clear queue" "$ids" "edit add keep"
expect "queue: after Clear queue, Keep playing shows off" "$(keep)" "off enabled"
ask menuTrigger "Keep playing" >/dev/null
settle 1
expect "queue: switching it on lifts the queue's own choice" "$(status continuing) $(auto_continue)" "True similar"
cap queue-keep-on
queue_menu
expect "queue: and the menu shows it on" "$(keep)" "on enabled"
ask menuTrigger "Keep playing" >/dev/null
settle 1
expect "queue: switching it off switches the setting off" "$(status continuing) $(auto_continue)" "False off"
rpc settings.set '{"autoContinue":"random"}' >/dev/null
rpc settings.set '{"autoContinue":"off"}' >/dev/null
settle 0.5
queue_menu
ask menuTrigger "Keep playing" >/dev/null
settle 1
expect "queue: on again takes what was chosen before" "$(auto_continue)" random
rpc settings.set '{"autoContinue":"similar"}' >/dev/null
dp repeat all >/dev/null
settle 1
queue_menu
expect "queue: with repeat on, Keep playing is disabled" "$(keep)" "off disabled"
cap queue-keep-repeat
close_menu
dp repeat off >/dev/null
ui expand false
dp play "$W/music" >/dev/null
sleep 1
expect "queue: a new queue continues as the setting says" "$(status continuing)" True

# 5. The full view's bottom bar layout (fullview.sh has the side panel one). Its area: the lyrics toggle shows the lyrics, the queue toggle swaps them for the queue, the active
# toggle empties the area and the title block moves down beside the cover; the view reopens with the last choice
dp play "$W/music/Lyric Test" >/dev/null
sleep 1
dp pause >/dev/null
ui nowPlayingPatch '{"layout":"bar"}'
openpane ""
pane() { ask viewPane | tr -d '\n'; }
ui element lyrics view
settle 1.5
expect "area: the lyrics toggle shows the lyrics" "$(pane)" lyrics
holds "area: the area shows" "$([ -n "$(rectw fullArea)" ] && echo 1)" "fullArea"
rows=$(ask lyricsRows | wc -w)
holds "area: lyric lines are drawn in it" "$([ "$rows" -gt 3 ] && echo 1)" "$((rows - 1)) rows"
cap area-lyrics
ui element queue view
settle 1.5
expect "area: the queue toggle swaps in the queue" "$(pane)" queue
holds "area: the queue's header shows" "$([ -n "$(rectw queueMore)" ] && echo 1)" "queueMore"
open_y=$(num fullTitle 2)
cap area-queue
ui expand false
settle 1
ui expand true
settle 1.5
expect "area: the view reopens with the queue" "$(pane)" queue
ui element queue view
settle 1.5
expect "area: the active toggle empties the area" "$(pane)" ""
expect "area: the empty area is gone" "$(rectw fullArea)" ""
empty_y=$(num fullTitle 2)
holds "area: with the area empty the title moves down beside the cover" "$([ -n "$open_y" ] && [ -n "$empty_y" ] && [ "$empty_y" -gt $((open_y + 40)) ] && echo 1)" "title y $open_y open, $empty_y empty"
cap area-empty
ui expand false
settle 1
ui expand true
settle 1.5
expect "area: the view reopens empty" "$(pane)" ""

# 6. Ambient mode: the blurred cover fills the view from the window's top edge, under the header; off, it goes. Then
# the same through ⋮ > Customize, and the ⋮ menu's entries.
ui nowPlayingPatch '{"ambient":true}'
settle 1.5
read -r gx gy gw gh < <(rectw fullBackground)
read -r _ hy _ _ < <(rectw windowHeader)
holds "ambient: the blurred cover is behind the full view" "$([ -n "$gx" ] && echo 1)" "fullBackground $gx $gy $gw $gh"
holds "ambient: it reaches up to the window's top, under the header" "$([ -n "$gy" ] && [ -n "$hy" ] && [ "$gy" -le "$hy" ] && echo 1)" "backdrop top $gy, header top $hy"
cap ambient-on
ui nowPlayingPatch '{"ambient":false}'
settle 1.5
expect "ambient: off leaves no backdrop" "$(rectw fullBackground)" ""
menu_has() { ask menuEntries | grep -qF "\"$1\""; }
# customize ENTRY: ⋮ > Customize > ENTRY (or the card of that value), then Escape: the menu stays open
customize() {
    clickrect viewMore
    wait_until "the view's menu" 5 menu_has Customize
    ask menuTrigger Customize >/dev/null
    wait_until "the Customize menu" 5 menu_has Back
    settle
    [ "$2" = shot ] && cap customize-menu
    if menu_has "$1"; then
        ask menuTrigger "$1" >/dev/null
    else
        local x y w h
        read -r x y w h < <(ask menuRect "fullViewCards-$1")
        wclick "$((x + w / 2))" "$((y + h / 2))"
        settle
    fi
    wtype -k Escape
    wait_until "the Customize menu to leave" 5 ask_is 0 menusShown
    settle 1.5
}
clickrect viewMore
wait_until "the view's menu" 5 menu_open
expect "menu: the view's ⋮ entries" "$(ask menuEntries | python3 -I -c 'import json, sys; print(" ".join(e["id"] for e in json.load(sys.stdin)))')" "goToArtist goToAlbum sleep speed details customize"
cap view-menu
close_menu
customize "Ambient mode" shot
holds "ambient: ⋮ > Customize turns it on" "$([ -n "$(rectw fullBackground)" ] && echo 1)" "$(ask nowPlayingState)"
cap customize-ambient
customize "Ambient mode"
expect "ambient: ⋮ > Customize turns it off" "$(rectw fullBackground)" ""

# 7. Controls: Card is a container inset from the window's sides and bottom, Integrated a flush bar; both from ⋮ >
# Customize. At the window's least width the transport takes its own row and every control stays inside the window.
win_size() { hyprctl -j clients | python3 -I -c 'import json, sys; c = next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music"); print(*c["size"])'; }
# play_gap: the space between the play button and the window's bottom edge
play_gap() {
    local ww wh
    read -r ww wh < <(win_size)
    ask controlsIn fullControls | awk -v wh="$wh" '$1 == "Play" || $1 == "Pause" { print wh - ($3 + $5); exit }'
}
inset() { ask objectProp fullControls outerInset | tr -d '\n'; }
customize card
card_gap=$(play_gap)
holds "controls: Card is inset from the window's edges" "$(awk -v v="$(inset)" 'BEGIN { print (v > 0) ? 1 : 0 }')" "inset $(inset)"
cap controls-card
customize integrated
expect "controls: Integrated is set" "$(ask nowPlayingState | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["controls"])')" integrated
expect "controls: Integrated is flush" "$(inset)" 0
flush_gap=$(play_gap)
holds "controls: the play button sits lower in the flush bar" "$([ -n "$card_gap" ] && [ -n "$flush_gap" ] && [ "$flush_gap" -lt "$card_gap" ] && echo 1)" "gap to the bottom $card_gap card, $flush_gap integrated"
cap controls-integrated
# inside W H: fails for each control of fullControls outside the window
inside() {
    ask controlsIn fullControls | awk -v w="$1" -v h="$2" -v at="$3" '
        { n++ } $2 < 0 || $3 < 0 || $2 + $4 > w || $3 + $5 > h { print "outside at " at ": " $0; bad++ }
        END { if (n < 8) print "only " n " controls at " at }'
}
for form in integrated card; do
    ui nowPlayingPatch "{\"controls\":\"$form\"}"
    hyprctl dispatch "hl.dsp.window.resize({x=640,y=$((tall < 900 ? tall : 900))})" >/dev/null
    settle 1.5
    read -r ww wh < <(win_size)
    out=$(inside "$ww" "$wh" "$ww x $wh, $form")
    holds "controls: at ${ww}px ($form) every control is inside the window" "$([ -z "$out" ] && echo 1)" "${out:-$(ask controlsIn fullControls | wc -l) controls}"
    ask controlsIn fullControls >>"$W/out/controls-narrow-$form.txt"
    play_y=$(ask controlsIn fullControls | awk '$1 == "Play" || $1 == "Pause" { print $3; exit }')
    queue_y=$(ask controlsIn fullControls | awk '$1 == "Queue" { print $3; exit }')
    holds "controls: narrow, the transport has its own row above the groups ($form)" "$([ -n "$play_y" ] && [ -n "$queue_y" ] && [ "$play_y" -lt "$queue_y" ] && echo 1)" "play y $play_y, queue y $queue_y"
    cap "controls-narrow-$form"
done

# 8. Lyrics with nothing to show: wide, the message shows in the area (fullview.sh has the narrow window's sheet)
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=$tall})" >/dev/null
settle 1.5
# a generated filler track: no lyrics, no cover
dp play "$W/music/Filler 01" >/dev/null
sleep 1
dp pause >/dev/null
openpane lyrics
no_lyrics_said() { ask props LyricsView message | grep -q '[a-z]'; }
wait_until "the message in the area" 10 no_lyrics_said
holds "wide: lyrics with nothing to show open the area for the message" "$([ -n "$(rectw fullArea)" ] && echo 1)" "fullArea"
cap wide-no-lyrics
openpane ""

# 9. Right to left: the cover on the right, the title beside it on the left, the control groups mirrored and the
# transport in its usual order
ui pref language '"ar"'
dp play "$W/music/Lyric Test" >/dev/null
sleep 1
dp pause >/dev/null
openpane queue
settle 2
read -r ax _ aw _ < <(ask viewArt)
read -r tx _ tw _ < <(rectw fullTitle)
holds "rtl: the cover stands right of the title" "$([ -n "$ax" ] && [ -n "$tx" ] && [ "$ax" -ge $((tx + tw)) ] && echo 1)" "cover x $ax, title $tx+$tw"
control_x() { ask controlsIn fullControls | awk -v n="$1" '$1 ~ "^" n { print $2; exit }'; }
vx=$(control_x Volume)
qx=$(control_x Queue)
holds "rtl: volume, device and add to playlist move to the right, lyrics and queue to the left" "$([ -n "$vx" ] && [ -n "$qx" ] && [ "$vx" -gt "$qx" ] && echo 1)" "volume x $vx, queue x $qx"
px=$(control_x Previous)
nx=$(control_x Next)
holds "rtl: the transport keeps its order" "$([ -n "$px" ] && [ -n "$nx" ] && [ "$px" -lt "$nx" ] && echo 1)" "previous $px, next $nx"
read -r mx _ < <(rectw viewMore)
holds "rtl: the ⋮ is on the left" "$([ -n "$mx" ] && [ "$mx" -lt 400 ] && echo 1)" "viewMore x $mx"
cap rtl-full-queue
openpane ""
ui pref language '""'
settle 1.5

# 10. Long lines: the title and the artists run round while playing, rest when paused and with reduce
# motion, and an artist link takes a click while it moves
offsets() { echo "$(ask props DScrollingText scrollOffset | tr -d '\n') $(ask props MediaSubtitle offset | tr -d '\n')"; }
# moved A B: 1 when the title and the artists have a different offset in B than in A
moved() {
    python3 -I -c '
import json, sys
a, b = (s.split(" ", 1) for s in sys.argv[1:3])
title = [x != y for x, y in zip(json.loads(a[0]), json.loads(b[0]))]
lines = [x != y for x, y in zip(json.loads(a[1]), json.loads(b[1]))]
print(1 if any(title) and any(lines) else 0)' "$1" "$2"
}
dp play "$W/music/Long Lines" >/dev/null
openpane ""
# past the hold at the start
sleep 3
first=$(offsets)
cap long-a
sleep 1
second=$(offsets)
cap long-b
holds "long: title and artists run round while playing" "$(moved "$first" "$second")" "$first -> $second"
# a click on the second artist's name, near its start, while the line moves: the link under the full view's title
read -r tx ty _ _ < <(rectw fullTitle)
read -r lx ly lw lh < <(ask namedAll "Second Featured Singer With A Long Name" | awk -v ty="$ty" '$2 > ty && $2 < ty + 250' | head -1)
holds "long: the second artist's link shows" "$([ -n "$lx" ] && echo 1)" "$(ask namedAll "Second Featured Singer With A Long Name" | tr '\n' ';')"
moving=$(offsets)
if [ -n "$lx" ]; then
    # the line fades at its ends, and its start may have moved out of the column
    cx=$((lx + 40 > tx + 40 ? lx + 40 : tx + 40))
    wclick "$cx" "$((ly + lh / 2))"
    settle 1.5
fi
holds "long: the link took the click while moving" "$([ "$moving" != "$first" ] && echo 1)" "$moving"
holds "long: the click opens the artist's page" "$(ask route | grep -q '^artist/' && echo 1)" "$(ask route)"
expand true
dp pause >/dev/null
sleep 0.5
first=$(offsets)
sleep 1
expect "long: paused, the lines rest" "$(offsets)" "$first"
dp resume >/dev/null
ui reduceMotion true
sleep 1
first=$(offsets)
sleep 1
expect "long: with reduce motion the lines rest" "$(offsets)" "$first"
cap long-reduced
ui reduceMotion false
dp pause >/dev/null
ui expand false

# The side panel by itself: with a song playing it opens where the window has room, unless the user closed it
# narrow W: the window that wide, at the same height
narrow() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$tall})" >/dev/null
    settle 1.5
}
panel_is() { wait_until "$1" 10 ask_is "$2" panel; expect "$1" "$(ask panel)" "$2"; }
closed() { ask prefValue panelClosed | tr -d '\n'; }
no_window() { [ "$(rpc ui.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["running"])')" = False ]; }
reopen_window() {
    qs kill -p "$W/tree" >/dev/null
    wait_until "the window to close" 10 no_window
    dp show -c "$W/tree" >>"$W/out/show.log" 2>&1 &
    wait_until "the window again" 30 ask route
    hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
}
ui playerLook floating
narrow 1600
dp play "$W/music" >/dev/null
settle 1
panel_is "auto: a closed panel stays closed while a song plays" ""
ui pref panelView '"lyrics"'
view=$(ask prefValue panelView | tr -d '\n')
ask focusItem headerPanel >/dev/null
had_focus=$(ask focused)
ui pref panelClosed false
panel_is "auto: it opens on the remembered view" "$(tr -d '"' <<<"$view")"
expect "auto: opening leaves the remembered view" "$(ask prefValue panelView | tr -d '\n')" "$view"
expect "auto: opening takes no focus" "$(ask focused)" "$had_focus"
expect "auto: a later opening slides in" "$(ask panelOpenedAt | tr -d '\n')" 0
settle 1.5
read -r _ _ sw _ < <(rectw sidePanel)
expect "auto: docked at its own width" "$sw" 380
cap auto-open
dp pause >/dev/null
settle 1
panel_is "auto: pausing keeps it" "$(tr -d '"' <<<"$view")"
narrow 1200
panel_is "auto: a window without room closes it" ""
expect "auto: that isn't remembered as the user's" "$(closed)" false
cap auto-narrow
narrow 1600
panel_is "auto: widening brings it back, paused too" "$(tr -d '"' <<<"$view")"
narrow 740
panel_is "auto: a compact window closes it rather than covering the page" ""
expect "auto: no overlay is left" "$(rectw sidePanel)" ""
cap auto-compact
narrow 1600
dp resume >/dev/null
panel_is "auto: and back from compact" "$(tr -d '"' <<<"$view")"

# picking the other view in its own selector leaves it the app's panel
clickunder panelSwitcher Queue
panel_is "auto: its selector switches to the queue" queue
narrow 1200
panel_is "auto: switched, a window without room still closes it" ""
expect "auto: switched, that still isn't the user's" "$(closed)" false
narrow 1600
panel_is "auto: and widening brings it back on the queue" queue
clickunder panelSwitcher Lyrics
panel_is "auto: the selector switches back" lyrics
# lyrics turned off under it: the app's own closing, so it comes back on the queue
rpc settings.set '{"lyrics":false}' >/dev/null
left_lyrics() { ! ask_is lyrics panel; }
wait_until "the lyrics to leave the panel" 10 left_lyrics
expect "auto: turning lyrics off isn't the user closing it" "$(closed)" false
panel_is "auto: without lyrics it shows the queue" queue
rpc settings.set '{"lyrics":true}' >/dev/null
settle 1
ui pref panelView '"lyrics"'
ui act pane ""
ui pref panelClosed false
panel_is "auto: lyrics on again, it opens on them" lyrics

# the user's own closing and opening
clickrect headerPanel
panel_is "auto: the header closes it" ""
expect "auto: and that is remembered" "$(closed)" true
narrow 1200
narrow 1600
panel_is "auto: widening leaves a closed panel closed" ""
reopen_window
settle 2
panel_is "auto: a new window leaves it closed" ""
narrow 1600
clickrect headerPanel
wait_until "the header to open it" 10 ask_is false prefValue panelClosed
expect "auto: opening it forgets the closing" "$(closed)" false
narrow 1200
expect "auto: the user's panel stays in a narrower window" "$([ -n "$(ask panel)" ] && echo 1)" 1
narrow 1600

# a window that starts with a song playing, and the full view over it
dp resume >/dev/null
reopen_window
wait_until "the panel of the new window" 10 ask_is "$(tr -d '"' <<<"$view")" panel
expect "auto: a new window with a song playing has it without motion" "$(ask panelOpenedAt | tr -d '\n')" 1
settle 2
cap auto-start
# back from the mini player at a start, what plays is known before the compositor has sized the window
qs kill -p "$W/tree" >/dev/null
wait_until "the window to close" 10 no_window
dp mini >>"$W/out/show.log" 2>&1 &
wait_until "the mini player" 30 ask route
settle 1
dp show >>"$W/out/show.log" 2>&1
wait_until "the panel back from the mini player" 10 ask_is "$(tr -d '"' <<<"$view")" panel
settle 1
expect "auto: back from the mini player at a start it stands there without motion" "$(ask panelOpenedAt | tr -d '\n')" 1
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
narrow 1600
element lyrics bar
panel_is "auto: the player's button closes it" ""
expand true
ui pref panelClosed false
settle 1
panel_is "auto: nothing opens under the full view" ""
expand false
panel_is "auto: it follows once the pages are back" lyrics
rpc queue.clear '{}' >/dev/null
panel_is "auto: an emptied queue closes it" ""
expect "auto: and that isn't the user's either" "$(closed)" false

exit $failed
