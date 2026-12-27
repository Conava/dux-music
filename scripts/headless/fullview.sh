# headless-timeout: 1500
# The full view's side panel layout, the default, and the bottom sheet every layout has in a narrow window. The player's
# toggles open the lyrics or the queue after it, and with both open the lyrics before it, remembered over a close. At 2400,
# 1920, 1440 and 1180 px the player with no, one and both panels is centred as one block and keeps its size; one panel is
# wider than each of two and never narrows as the window grows; at 1000 px one panel takes the other's place. The lyrics
# change sides without crossing the player and keep their line and their scroll position. The title opens the album in both layouts. Narrow, for the side panel and both forms of the bottom bar:
# the sheet from the player's toggles, closed by the lit toggle, the dimmed player, the handle, a drag and Escape, its
# focus, and the queue's wheel and row drag in it; a resize between the forms moves nothing. Then lyrics with nothing to
# show, a track without an album, right to left, light and Ambient mode, the Customize menu with its cards by mouse and
# keys, lyrics off and Settings > Now playing with its Player and Full view pages. In light, the window, the panel
# and a queue row differ in colour, with and without the cover's colours.
failed=0
SETTLE=1.2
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
cap() {
    local x y w h
    read -r x y w h < <(hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music")
print(*c["at"], *c["size"])')
    grim -g "$x,$y ${w}x$h" "$W/out/$1.png"
}
size() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle
}
panes() { ask viewPanes | tr -d '\n'; }
view() { ask nowPlaying | tr -d '\n'; }
art() { ask viewArt | tr -d '\n'; }
rectw() { ask rect "$1" | cut -d' ' -f1-4; }
shows() { if [ -n "$(rectw "$1")" ]; then echo yes; else echo no; fi; }
toggle() {
    ui element "$1" view
    settle
}
patch() {
    ui nowPlayingPatch "$1"
    settle
}
# control NAME: "X Y W H" of a control of the player, by its accessible name
control() { ask controlsIn fullControls | awk -v n="$1" '$1 ~ "^" n { print $2, $3, $4, $5; exit }'; }
# beside A B: 1 when A ends before B starts
beside() {
    local ax aw bx
    read -r ax _ aw _ <<<"$1"
    read -r bx _ <<<"$2"
    [ -n "$ax" ] && [ -n "$bx" ] && [ "$((ax + aw))" -le "$bx" ] && echo 1
}
# outside W H: the controls that reach over the window's edges, or a line when there are too few of them
outside() {
    ask controlsIn fullControls | awk -v w="$1" -v h="$2" '
        { n++ } $2 < 0 || $3 < 0 || $2 + $4 > w || $3 + $5 > h
        END { if (n < 8) print "only " n + 0 " controls" }'
}
# lit: which of the player's lyrics and queue toggles are on
lit() { ask togglesOn fullControls | tr -d '\n'; }

# click_control NAME: a real click on a control of the player
click_control() {
    local x y w h
    read -r x y w h < <(control "$1")
    wclick "$((x + w / 2))" "$((y + h / 2))"
    settle
}
# drag X Y DX DY: press at a window point, move there in steps, let go
drag() {
    local wx wy i
    read -r wx wy < <(winat)
    pointer m "$((wx + $1))" "$((wy + $2))"
    sleep 0.1
    pointer d
    for i in $(seq 1 10); do
        pointer m "$((wx + $1 + $3 * i / 10))" "$((wy + $2 + $4 * i / 10))"
        sleep 0.03
    done
    pointer u
    settle
}
# block W [NAME...]: "LEFT RIGHT GAP..." of the player and the open panels in a window W wide, or of the named ones in
# that order: the outer margins, then the gaps between
block() {
    local w=$1 name
    shift
    for name in "${@:-fullLyrics fullPlayer fullQueue}"; do
        for name in $name; do rectw "$name"; done
    done | awk 'NF' | awk -v w="$w" '{ gaps = NR > 1 ? gaps " " ($1 - end) : ""; if (NR == 1) left = $1; end = $1 + $3 } END { print left, w - end gaps }'
}
# balanced W NAME...: 1 when the named ones show alone, in that order from the left, with equal outer margins and the
# panels' gap of 32 px between them
balanced() {
    local w=$1 open
    shift
    open=$(for name in fullLyrics fullPlayer fullQueue; do [ -n "$(rectw "$name")" ] && echo "$name"; done | sort | tr '\n' ' ')
    [ "$open" = "$(printf '%s\n' "$@" | sort | tr '\n' ' ')" ] || return
    block "$w" "$@" | awk '{ ok = $1 == $2 && $1 >= 24; for (i = 3; i <= NF; i++) ok = ok && $i == 32; print ok ? 1 : 0 }'
}
state() { ask nowPlayingState | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(*(d[k] for k in sys.argv[1:]))' "$@"; }
# openings: every "START END" openness of the two sides seen in the first reads of the side layout
openings() {
    local n=0 start
    for _ in $(seq 60); do
        start=$(ask props FullViewSide startOpenness | tr -d '[]\n')
        [ -z "$start" ] && continue
        echo "$start $(ask props FullViewSide endOpenness | tr -d '[]\n')"
        n=$((n + 1))
        [ "$n" = 6 ] && break
    done | sort -u | tr '\n' ';'
}

dir="$W/music/Lyric Test/Fixture"
mkdir -p "$dir"
magick -size 600x600 -seed 7 "plasma:#6366f1-#0f172a" -blur 0x24 "$dir/cover.png"
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$dir/cover.png" -map 0 -map 1 -t 120 -c:v copy \
    -disposition:v attached_pic -metadata title="Synced Track" -metadata artist="Lyric Test" -metadata album="Fixture" \
    -metadata track=1 "$dir/1.flac"
for i in $(seq 2 4 110); do
    printf '[%02d:%02d.00]Verse line at second %d of the fixture\n' $((i / 60)) $((i % 60)) "$i"
done >"$dir/1.lrc"
rpc libraries.scan "{\"library\":\"$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(d[0]["id"])')\"}" >/dev/null
fixture_known() { [ -n "$(ask albumId Fixture | tr -d '\n')" ]; }
wait_until "the lyrics fixture" 20 fixture_known

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
size 1440 900
ui look dark
go home
dp play "$W/music" >/dev/null
sleep 1
dp play "$dir" >/dev/null
sleep 1
dp seek 30 >/dev/null
dp pause >/dev/null

# 1. Nothing open at first; the player's toggles open one panel after it, both around it, and close them again
expand true
settle
expect "a fresh profile has the side panel layout with nothing open" "$(state layout) [$(panes)] $(shows fullLyrics) $(shows fullQueue)" "side [] no no"
holds "the player has both toggles" "$([ -n "$(control Lyrics)" ] && [ -n "$(control Queue)" ] && echo 1)" "lyrics $(control Lyrics), queue $(control Queue)"
# groups: the second row's controls from the left, "|" where two are further apart than a control is wide
groups() {
    ask controlsIn fullControls | sort -k3,3n -k2,2n | awk '$1 ~ /^(Volume|Sleep|Addtoplaylist|Lyrics|Queue)/ { sub(/[^A-Za-z].*/, "", $1); print $2, $4, $1 }' |
        sort -n | awk '{ printf "%s%s", (NR == 1 ? "" : (($1 - end > $2) ? " | " : " ")), $3; end = $1 + $2 }'
}
buttons="Volume Sleeptimer Addtoplaylist | Lyrics Queue"
expect "the second row groups the lyrics and queue on their own" "$(groups)" "$buttons"
click_control Lyrics
expect "the lyrics toggle opens the lyrics" "$(panes) lit $(lit)" "lyrics lit Lyrics"
holds "the lyrics alone are after the player" "$(beside "$(rectw fullPlayer)" "$(rectw fullLyrics)")" "player $(rectw fullPlayer), lyrics $(rectw fullLyrics)"
click_control Queue
expect "the queue toggle opens the queue beside them" "$(panes) lit $(lit)" "lyrics queue lit Lyrics Queue"
holds "the queue is after the player, the lyrics before it" "$([ "$(beside "$(rectw fullLyrics)" "$(rectw fullPlayer)")$(beside "$(rectw fullPlayer)" "$(rectw fullQueue)")" = 11 ] && echo 1)" "lyrics $(rectw fullLyrics), player $(rectw fullPlayer), queue $(rectw fullQueue)"
holds "the queue's header shows" "$([ -n "$(rectw queueMore)" ] && echo 1)" "queueMore"
expand false
settle
expand true
settle
expect "the view reopens with both" "$(panes)" "lyrics queue"
click_control Lyrics
expect "a lit toggle closes its own panel" "$(panes) $(shows fullLyrics) $(shows fullQueue)" "queue no yes"
click_control Lyrics
click_control Queue
holds "the lyrics are after the player again once the queue closes" "$(balanced 1440 fullPlayer fullLyrics)" "$(block 1440 fullPlayer fullLyrics)"
click_control Lyrics
expect "the last one leaves the player alone" "[$(panes)] $(shows fullLyrics) $(shows fullQueue)" "[] no no"

# 2. The composition: the player and the open panels are one centred block, and only its place changes with them
# on_line: 1 when the current line stands in the middle of the lyrics
on_line() { ask lyricsPlace | awk '{ print ($1 == $2 && $3 >= -4 && $3 <= 4) ? 1 : 0 }'; }
form() { echo "$(rectw fullPlayer | cut -d' ' -f2-4), cover $(art | cut -d' ' -f2-4)"; }
for wh in "2400 1200" "1920 1080" "1440 900" "1180 820"; do
    read -r ww hh <<<"$wh"
    size "$ww" "$hh"
    alone=$(form)
    holds "$ww: the player alone is centred" "$(balanced "$ww" fullPlayer)" "$(block "$ww")"
    cap "wide-$ww-none"
    toggle lyrics
    lone=$(rectw fullLyrics | cut -d' ' -f3)
    holds "$ww: player and lyrics are centred together" "$(balanced "$ww" fullPlayer fullLyrics)" "$(block "$ww" fullPlayer fullLyrics)"
    expect "$ww: the lyrics leave the player's size" "$(form)" "$alone"
    holds "$ww: the lyrics are on their line" "$(on_line)" "$(ask lyricsPlace)"
    cap "wide-$ww-lyrics"
    toggle lyrics
    toggle queue
    holds "$ww: player and queue are centred together" "$(balanced "$ww" fullPlayer fullQueue)" "$(block "$ww")"
    expect "$ww: the queue leaves the player's size" "$(form)" "$alone"
    expect "$ww: the queue alone is as wide as the lyrics alone" "$(rectw fullQueue | cut -d' ' -f3)" "$lone"
    cap "wide-$ww-queue"
    toggle lyrics
    pair=$(rectw fullLyrics | cut -d' ' -f3)
    holds "$ww: all three are centred, the lyrics first" "$(balanced "$ww" fullLyrics fullPlayer fullQueue)" "$(block "$ww")"
    expect "$ww: both leave the player's size" "$(form)" "$alone"
    expect "$ww: both panels are as wide" "$(rectw fullQueue | cut -d' ' -f3)" "$pair"
    holds "$ww: one alone is at least as wide as the player, and as one of two" "$([ "$lone" -ge "$(rectw fullPlayer | cut -d' ' -f3)" ] && [ "$lone" -ge "$pair" ] && echo 1)" "alone $lone, of two $pair, player $(rectw fullPlayer | cut -d' ' -f3)"
    holds "$ww: the lyrics beside both are on their line" "$(on_line)" "$(ask lyricsPlace)"
    cap "wide-$ww-both"
    toggle queue
    toggle lyrics
done
# at 1080 there is still room for two, below that one takes the other's place
size 1080 800
toggle queue
toggle lyrics
holds "1080: both panels show, all three centred" "$(balanced 1080 fullLyrics fullPlayer fullQueue)" "$(block 1080)"
cap wide-1080-both
size 1000 800
expect "1000: only the last opened shows" "$(panes) lit $(lit)" "lyrics lit Lyrics"
holds "1000: it is centred with the player" "$(balanced 1000 fullPlayer fullLyrics)" "$(block 1000 fullPlayer fullLyrics)"
cap wide-1000-lyrics
# one panel gets no narrower as the window grows
toggle lyrics
toggle lyrics
widths=
for ww in 1000 1020 1031 1032 1033 1040 1070 1100 1180 1300 1440 1700 1920; do
    size "$ww" 1080
    [ "$(panes)" = lyrics ] || fail "$ww: wanted the lyrics alone, got $(panes)"
    widths+="$ww:$(rectw fullLyrics | cut -d' ' -f3) "
done
holds "one panel never narrows from 1000 to 1920" "$(tr ' ' '\n' <<<"$widths" | awk -F: 'NF > 1 { if ($2 < last) bad = 1; last = $2 } END { print bad ? 0 : 1 }')" "$widths"
size 1000 800
toggle queue
expect "1000: the other toggle switches" "$(panes) $(shows fullLyrics) lit $(lit)" "queue no lit Queue"
holds "1000: the queue is centred with the player" "$(balanced 1000 fullPlayer fullQueue)" "$(block 1000)"
cap wide-1000-queue
# glide TYPE: toggles a panel with the animations ten times slower and prints where the player is until it rests
glide() {
    ui animationDuration 2500
    ask props FullViewSide playerOffset | tr -d '[]\n'
    ui element "$1" view
    for _ in $(seq 25); do
        echo " $(ask props FullViewSide playerOffset | tr -d '[]\n')"
    done | tr -d '\n'
    ui animationDuration 250
    settle 4
    echo " $(ask props FullViewSide playerOffset | tr -d '[]\n')"
}
# smooth PLACES: 1 when they go one way, start where the player was and pass places in between
smooth() {
    python3 -I -c '
import sys
p = [float(v) for v in sys.argv[1].split()]
way = p[-1] - p[0]
steps = [(b - a) * (1 if way > 0 else -1) for a, b in zip(p, p[1:])]
between = {v for v in p if min(p[0], p[-1]) < v < max(p[0], p[-1])}
print(1 if way and min(steps) >= -0.01 and abs(p[1] - p[0]) < abs(way) / 2 and len(between) >= 3 else 0)' "$1"
}
was=$(rectw fullPlayer)
moves=$(glide lyrics)
expect "1000: the player stays as one panel takes the other's place" "$(tr ' ' '\n' <<<"$moves" | awk 'NF' | sort -u | wc -l) $(rectw fullPlayer)" "1 $was"
size 1440 900
moves=$(glide queue)
holds "1440: the player glides to the middle as the second panel opens" "$(smooth "$moves")" "$moves"
# landed: the slowed change is over; its last, slow part moves less than a pixel, which settle takes for rest
at_rest() { ask props FullViewSide startOpenness | grep -qE '^\[[01]\]'; }
landed() {
    settle 4
    wait_until "the panels to rest" 10 at_rest
}
# crossing NAME: watches the lyrics while they change sides, ten times slower. They must be gone where they jump and
# keep one width on each side; "ok" or what went wrong
crossing() {
    ui animationDuration 2500
    ui trackLyrics true
    ui element queue view
    landed
    ui trackLyrics false
    ui animationDuration 250
    ask lyricsTrack >"$W/out/$1.json"
    python3 -I - "$W/out/$1.json" <<'E'
import json, sys
s = json.load(open(sys.argv[1]))
wrong = []
if len(s) < 20: wrong.append(f"{len(s)} samples")
sides = [f["side"] for f in s]
if sum(a != b for a, b in zip(sides, sides[1:])) != 1: wrong.append("side changes: " + str(sides))
for side in set(sides):
    widths = {f["width"] for f in s if f["side"] == side}
    if len(widths) != 1: wrong.append(f"widths at {side}: {widths}")
for a, b in zip(s, s[1:]):
    if a["side"] != b["side"] and max(a["opacity"], b["opacity"]) > 0.35: wrong.append(f"jumps at opacity {a['opacity']}, {b['opacity']}")
if any(f["overlap"] > 0 and f["opacity"] > 0 for f in s): wrong.append("over the player")
print("; ".join(wrong) or "ok")
E
}
expect "1440: the lyrics fade over to the end as the queue closes" "$(crossing to-end)" ok
holds "1440: on their line" "$(on_line)" "$(ask lyricsPlace)"
expect "1440: and to the start as it opens" "$(crossing to-start)" ok
holds "1440: still on their line" "$(on_line)" "$(ask lyricsPlace)"
# a second toggle halfway goes back, and lands where it began
for step in 0.3 0.9; do
    ui animationDuration 2500
    was="$(rectw fullLyrics), $(rectw fullQueue), $(rectw fullPlayer)"
    ui element queue view
    sleep "$step"
    cap "turn-$step"
    ui element queue view
    landed
    ui animationDuration 250
    settle
    expect "1440: turned back after $step s, both are where they were" "$(rectw fullLyrics), $(rectw fullQueue), $(rectw fullPlayer)" "$was"
    holds "1440: and seen" "$([ "$(ask objectProp fullLyrics shownOpacity | tr -d '\n')" = 1 ] && [ "$(ask objectProp fullQueue shownOpacity | tr -d '\n')" = 1 ] && echo 1)" "lyrics $(ask objectProp fullLyrics shownOpacity), queue $(ask objectProp fullQueue shownOpacity)"
done
# scrolled away by hand, the line in the middle stays there
read -r x y w h < <(rectw fullLyrics)
read -r wx wy < <(winat)
pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
sleep 0.2
pointer w 6
settle
row() { ask lyricsPlace | cut -d' ' -f2; }
kept=$(row)
holds "1440: the wheel scrolls the lyrics away from their line" "$([ "$(on_line)" = 0 ] && echo 1)" "$(ask lyricsPlace)"
toggle queue
expect "1440: they keep their scroll position at the end" "$(row)" "$kept"
toggle queue
expect "1440: and back at the start" "$(row)" "$kept"
ui animationDuration 0
toggle queue
holds "no animations: the lyrics are at the end at once" "$(balanced 1440 fullPlayer fullLyrics)" "$(block 1440 fullPlayer fullLyrics)"
toggle queue
holds "no animations: and at the start" "$(balanced 1440 fullLyrics fullPlayer fullQueue)" "$(block 1440)"
ui animationDuration 250
settle
# stills of the change, for the eye
for way in end start; do
    ui animationDuration 2500
    ui element queue view
    for at in 1 2 3 4 5; do
        sleep 0.15
        cap "side-$way-$at"
    done
    landed
    ui animationDuration 250
done
# from room for two to room for one: the player is in place at once, as nothing animates in a resize
ui animationDuration 2500
hyprctl dispatch 'hl.dsp.window.resize({x=1000,y=800})' >/dev/null
one_left() { [ "$(panes)" = queue ]; }
wait_until "room for one panel" 10 one_left
expect "resize: the one that stays is in place at once" "$(openings)" "0 1;"
hyprctl dispatch 'hl.dsp.window.resize({x=1440,y=900})' >/dev/null
two_back() { [ "$(panes)" = "lyrics queue" ]; }
wait_until "room for both panels" 10 two_back
expect "resize: and both are, with room for them again" "$(openings)" "1 1;"
ui animationDuration 250
settle 4
size 1000 1300
read -r _ my _ mh < <(rectw viewMore)
read -r _ ay _ _ < <(art)
read -r _ cy _ ch < <(rectw fullControls)
above=$((ay - my - mh - 16)) below=$((1300 - 24 - cy - ch))
holds "tall: cover, title and controls are centred as one block" "$([ "$above" -gt 24 ] && [ "$((above - below))" -le 1 ] && [ "$((below - above))" -le 1 ] && echo 1)" "above $above, below $below"
cap wide-tall
size 1440 900

# 3. The title opens the album, there is no album line
for form in side bar; do
    patch "{\"layout\":\"$form\"}"
    expect "$form: no album line under the title" "$(ask props MediaSubtitle line | tr -d '\n')" '["artists"]'
    clickrect fullTitle
    settle
    expect "$form: a click on the title opens the album" "$(view) $(ask route | tr -d '\n')" "false album/$(ask albumId Fixture | tr -d '\n')"
    go home
    expand true
    settle
    ui focusTab fullTitle
    settle
    cap "title-focus-$form"
    wtype -k Return
    settle
    expect "$form: Enter on the title opens the album" "$(view) $(ask route | tr -d '\n')" "false album/$(ask albumId Fixture | tr -d '\n')"
    go home
    expand true
    settle
done
patch '{"layout":"side"}'
toggle lyrics
toggle lyrics

# 4. Both panels open when the Bottom bar takes over: its area shows one, only that toggle is lit and it empties the area
expect "bottom bar: both panels are open before it" "$(panes)" "queue lyrics"
patch '{"layout":"bar"}'
expect "bottom bar: takes over with one pane" "$(panes) lit $(lit)" "lyrics lit Lyrics"
cap bar-takeover
patch '{"layout":"side"}'
expect "side panel: both are back when nothing changed" "$(panes) lit $(lit)" "queue lyrics lit Lyrics Queue"
patch '{"layout":"bar"}'
toggle queue
expect "bottom bar: the other toggle swaps the pane" "$(panes) lit $(lit)" "queue lit Queue"
toggle queue
expect "bottom bar: the active toggle empties the area" "[$(panes)] lit $(lit)" "[] lit "
rpc queue.clear '{}' >/dev/null
wait_until "the emptied queue to close the view" 5 ask_is false nowPlaying
dp play "$dir" >/dev/null
sleep 1
dp seek 30 >/dev/null
dp pause >/dev/null
patch '{"layout":"side"}'
expand true
settle
toggle queue
toggle lyrics
expect "side panel: both are open again" "$(panes)" "queue lyrics"

# Both panels are in place from the first frame, opened with the view and when the Bottom bar gives way. The animations
# run ten times slower meanwhile, so a panel sliding in is still on its way when it is read.
expand false
settle
ui animationDuration 2500
ui expand true
expect "side panel: both panels open with the view without sliding in" "$(openings)" "1 1;"
ui animationDuration 250
settle 4
patch '{"layout":"bar"}'
ui animationDuration 2500
ui nowPlayingPatch '{"layout":"side"}'
expect "side panel: both panels are in place when the bottom bar gives way" "$(openings)" "1 1;"
ui animationDuration 250
settle 4


# 5. Narrow: lyrics and queue in one bottom sheet, whatever the layout and its option
sheet_top() { rectw fullSheet | cut -d' ' -f2; }
focus() { ask focusObject | tr -d '\n'; }
focus_name() { ask focusName | tr -d '\n'; }
# in a window wider than the player's widest column too, the sheet leaves the player where it is
size 880 900
[ -n "$(panes)" ] && toggle "$(panes)"
alone=$(rectw fullPlayer)
for pane in lyrics queue; do
    toggle "$pane"
    expect "880: the sheet on the $pane leaves the player in place" "$(panes) $(shows fullSheet) $(rectw fullPlayer)" "$pane yes $alone"
done
toggle queue
size 640 900
[ -n "$(panes)" ] && toggle "$(panes)"
for form in side card integrated; do
    case $form in
    side) patch '{"layout":"side"}' ;;
    *) patch "{\"layout\":\"bar\",\"controls\":\"$form\"}" ;;
    esac
    expect "narrow $form: the player alone" "[$(panes)] $(shows fullSheet)" "[] no"
    expect "narrow $form: every control is inside the window" "$(outside 640 900)" ""
    cap "narrow-$form"
    click_control Queue
    read -r x y w h < <(rectw fullSheet)
    read -r vx vy vw vh < <(rectw fullScrim)
    holds "narrow $form: the queue toggle opens the sheet over the player" "$([ "$(panes)" = queue ] && [ "$x $w $((y + h))" = "0 640 900" ] && [ "$((h * 100 / vh))" -ge 73 ] && [ "$((h * 100 / vh))" -le 75 ] && [ -n "$(art)" ] && echo 1)" "sheet $x $y $w $h, view $vx $vy $vw $vh"
    expect "narrow $form: the toggle is lit" "$(lit)" Queue
    expect "narrow $form: the focus is in the sheet" "$(focus)" fullTabs
    cap "narrow-$form-queue"
    clickunder fullTabs Lyrics
    settle
    expect "narrow $form: a tab switches to the lyrics" "$(panes) $(lit)" "lyrics Lyrics"
    cap "narrow-$form-lyrics"
    toggle queue
    expect "narrow $form: the other toggle switches the tab" "$(panes) $(shows fullSheet)" "queue yes"
    toggle queue
    expect "narrow $form: the lit toggle closes the sheet" "[$(panes)] $(shows fullSheet) $(focus_name)" "[] no Queue"
    click_control Lyrics
    wclick 320 "$((vy + 60))"
    settle
    expect "narrow $form: a click on the dimmed player closes it" "[$(panes)] $(view)" "[] true"
    click_control Lyrics
    clickrect fullSheetHandle
    settle
    expect "narrow $form: a click on the handle closes it" "[$(panes)] $(view)" "[] true"
    click_control Lyrics
    drag 320 "$((y + 24))" 0 "$((h / 5))"
    expect "narrow $form: a short drag snaps back" "$(panes) $(sheet_top)" "lyrics $y"
    drag 320 "$((y + 24))" 0 "$((h / 2))"
    expect "narrow $form: a drag past a third closes it" "[$(panes)] $(shows fullSheet)" "[] no"
    click_control Queue
    drag 200 "$((y + 68))" 0 "$((h / 2))"
    expect "narrow $form: the tab strip drags it too" "[$(panes)] $(view)" "[] true"
    click_control Queue
    wtype -k Escape
    settle
    expect "narrow $form: Escape closes the sheet, not the view" "[$(panes)] $(view) $(focus_name)" "[] true Queue"
done
patch '{"layout":"side"}'
click_control Queue
toggle queue

# by keys alone: Enter on the toggle, the arrows on the tabs, the handle by Tab, and nothing of the player behind
wtype -M shift -k Tab -m shift
wtype -k Tab
expect "keys: Tab reaches the queue toggle" "$(focus_name)" Queue
wtype -k Return
settle
expect "keys: Enter on the toggle opens the sheet on its tabs" "$(panes) $(focus)" "queue fullTabs"
wtype -k Left
settle
expect "keys: Left picks the lyrics" "$(panes)" lyrics
wtype -k Right
settle
wtype -M shift -k Tab -m shift
settle
expect "keys: Shift+Tab reaches the handle" "$(focus) $(focus_name)" "fullSheetHandle Close lyrics and queue"
cap narrow-handle-focus
stops=
for _ in $(seq 1 40); do
    wtype -k Tab
    stops+="$(focus_name);"
done
holds "keys: Tab goes through the queue and the window's controls" "$(grep -q 'Remove from queue.*;Close;' <<<"$stops" && echo 1)" "$stops"
holds "keys: Tab reaches nothing of the player or its header" "$(grep -qE '(^|;)(Play|Pause|Previous|Next|Shuffle|Volume|Add to playlist|Lyrics|Close now playing)[^;]*;' <<<"$stops" || echo 1)" "$stops"
ui focusTab fullSheetHandle
wtype -k Return
settle
expect "keys: Enter on the handle closes the sheet and gives the focus back" "[$(panes)] $(focus_name)" "[] Queue"
# without animations the player is disabled as the sheet opens, before the focus moves
ring() { ask objectProp fullTabs visualFocus | tr -d '\n'; }
place() { rpc player.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["position"])'; }
ui animationDuration 0
wtype -M shift -k Tab -m shift
wtype -k Tab
expect "no animations: Tab reaches the queue toggle" "$(focus_name)" Queue
at=$(place)
wtype -k Return
settle
expect "no animations: Enter opens the sheet with the ring on its tabs" "$(panes) $(focus) $(ring)" "queue fullTabs true"
wtype -k Left
settle
expect "no animations: Left picks the lyrics and doesn't seek" "$(panes) $(place)" "lyrics $at"
wtype -k Escape
settle
expect "no animations: Escape gives the focus back" "[$(panes)] $(focus_name)" "[] Queue"
ui animationDuration 250

# the queue's own scrolling and row dragging inside the sheet
dp play "$W/music" >/dev/null
sleep 1
dp pause >/dev/null
click_control Queue
order() { rpc queue.list '{}' | python3 -I -c 'import json, sys; print([i["track"]["id"] for i in json.load(sys.stdin)["result"]["items"]])'; }
scrolled() { ask props .originY contentY | tr -d '\n'; }
top=$(sheet_top)
read -r wx wy < <(winat)
pointer m "$((wx + 300))" "$((wy + 700))"
sleep 0.2
before=$(scrolled)
pointer w 5
settle
holds "the wheel scrolls the queue, not the sheet" "$([ "$(scrolled)" != "$before" ] && [ "$(sheet_top)" = "$top" ] && echo 1)" "$before -> $(scrolled)"
pointer w -9
settle
before=$(order)
read -r x y < <(ask handleUnder fullArea)
drag "$x" "$y" 0 140
holds "dragging a row reorders the queue, not the sheet" "$([ "$(order)" != "$before" ] && [ "$(sheet_top)" = "$top" ] && [ "$(panes)" = queue ] && echo 1)" "sheet at $(sheet_top)"
cap narrow-queue-dragged

# a resize across the breakpoint keeps it open in the other form, in place from the first frame
ui animationDuration 2500
hyprctl dispatch 'hl.dsp.window.resize({x=1440,y=900})' >/dev/null
wide_now() { [ -n "$(rectw fullQueue)" ]; }
wait_until "the panel in the wide form" 10 wide_now
expect "resize: the panel is in place at once" "$(panes) $(openings)" "queue 0 1;"
hyprctl dispatch 'hl.dsp.window.resize({x=640,y=900})' >/dev/null
narrow_now() { [ -n "$(rectw fullSheet)" ]; }
wait_until "the sheet in the narrow form" 10 narrow_now
expect "resize: and the sheet, back in the narrow form" "$(panes) $(ask props FullViewSheet openness | tr -d '\n')" "queue [1]"
ui animationDuration 250
settle 4
expand false
settle
ui animationDuration 2500
ui expand true
wait_until "the sheet with the view" 10 narrow_now
expect "the sheet opens with the view, without sliding in" "$(ask props FullViewSheet openness | tr -d '\n')" "[1]"
ui animationDuration 250
settle 4
wtype -k Tab
settle
expect "the first Tab in the opened view goes to the sheet's tabs" "$(focus) $(ring)" "fullTabs true"

# the same resizes with the bottom bar: one pane at a time, opaque from the first frame
area() { echo "$(ask countObjects fullArea | tr -d '\n') $(ask objectProp fullArea opacity | tr -d '\n')"; }
bar_wide() { [ -n "$(rectw fullArea)" ] && [ -z "$(rectw fullSheet)" ]; }
patch '{"layout":"bar"}'
ui animationDuration 2500
hyprctl dispatch 'hl.dsp.window.resize({x=1440,y=900})' >/dev/null
wait_until "the area in the wide form" 10 bar_wide
expect "resize, bottom bar: the area is in place at once" "$(panes) $(area) $(ask props FullViewBar openness | tr -d '\n')" "queue 1 1 [1]"
cap resize-bar-wide
hyprctl dispatch 'hl.dsp.window.resize({x=640,y=900})' >/dev/null
wait_until "the sheet over the bottom bar" 10 narrow_now
expect "resize, bottom bar: and the sheet alone, back in the narrow form" "$(panes) $(area) $(ask props FullViewSheet openness | tr -d '\n')" "queue 1 1 [1]"
ui animationDuration 250
settle 4
patch '{"layout":"side"}'

# the least window: the cover gives way, the controls keep their size
size 640 480
cap low-sheet
wtype -k Escape
settle
for form in side bar; do
    patch "{\"layout\":\"$form\"}"
    expect "low $form: every control is inside the window" "$(outside 640 480)" ""
    read -r _ ay _ ah < <(art)
    read -r _ ty _ th < <(rectw fullTitle)
    read -r _ cy _ _ < <(rectw fullControls)
    holds "low $form: nothing overlaps" "$([ "$((ay + ah))" -le "$ty" ] && [ "$((ty + th))" -le "$cy" ] && echo 1)" "cover $ay+$ah, title $ty+$th, controls $cy"
    cap "low-$form"
done
patch '{"layout":"side"}'
size 640 900

# 6. Lyrics with nothing to show: the message in the sheet and in the panels
no_lyrics=$(find "$W/music" -name '*.flac' -not -path '*Lyric Test*' | sort | head -1)
dp play "$no_lyrics" >/dev/null
sleep 1
dp pause >/dev/null
toggle lyrics
no_lyrics_said() { ask props LyricsView message | grep -q '[a-z]'; }
wait_until "the message in the sheet" 10 no_lyrics_said
holds "narrow: the sheet says there are no lyrics, the cover stays" "$([ "$(shows fullSheet)" = yes ] && [ -n "$(art)" ] && echo 1)" "cover $(art)"
cap narrow-missing
size 1440 900
expect "side panel: no lyrics open the panel for the message" "$(shows fullLyrics)" yes
cap side-missing
dp play "$dir" >/dev/null
sleep 1
dp seek 30 >/dev/null
dp pause >/dev/null

# 7. A track without an album: a plain title, and the cover and the column keep their size and place
with_album="$(art) $(rectw fullTitle)"
expect "the title is a link and a Tab stop" "$(ask objectProp fullTitle activeFocusOnTab | tr -d '\n')" true
ui focusTab fullTitle
ui dropAlbum
settle
expect "without an album the focused title hands the focus to the view" "$(focus_name)" NowPlayingView
expect "without an album it is neither" "$(ask objectProp fullTitle activeFocusOnTab | tr -d '\n')" false
expect "and the cover and the title keep their place" "$(art) $(rectw fullTitle)" "$with_album"
clickrect fullTitle
settle
expect "a click on it does nothing" "$(view)" true
cap side-no-album
dp play "$dir" >/dev/null
sleep 1

# 8. While a track plays, the seekbar rests under the narrow sheet
size 640 900
for form in side bar; do
    patch "{\"layout\":\"$form\"}"
    [ -z "$(panes)" ] && toggle queue
    dp resume >/dev/null
    sleep 1
    expect "narrow $form: no seekbar runs under the sheet" "$(ask props MediaSeekbar shown | tr -d ' \n')" "[]"
    wtype -k Escape
    settle
    expect "narrow $form: it runs again without it" "$(ask props MediaSeekbar shown | tr -d ' \n')" "[true]"
    dp seek 30 >/dev/null
    dp pause >/dev/null
done
patch '{"layout":"side"}'
toggle queue
size 1440 900

# 9. Right to left: the panels change sides, the transport keeps its order
ui pref language '"ar"'
settle 2
[ "$(panes)" = lyrics ] || toggle lyrics
[ "$(panes)" = lyrics ] || toggle queue
holds "rtl: the lyrics alone are left of the player, centred with it" "$(balanced 1440 fullLyrics fullPlayer)" "$(block 1440 fullLyrics fullPlayer)"
cap rtl-lyrics
read -r vx _ < <(ask controlsIn fullControls | awk '$1 ~ /[^ ]/ { print $2, $3 }' | sort -k2,2n -k1,1n | tail -1)
holds "rtl: volume and its group are on the right" "$([ "$vx" -gt "$(rectw fullPlayer | awk '{ print $1 + $3 / 2 }' | cut -d. -f1)" ] && echo 1)" "last control at $vx, player $(rectw fullPlayer)"
toggle queue
holds "rtl: queue, player, lyrics from the left" "$(balanced 1440 fullQueue fullPlayer fullLyrics)" "$(block 1440 fullQueue fullPlayer fullLyrics)"
cap rtl-both
size 1000 800
holds "rtl at 1000: the queue is left of the player, centred with it" "$(balanced 1000 fullQueue fullPlayer)" "$(block 1000 fullQueue fullPlayer)"
cap rtl-1000
size 1440 900
clickrect viewMore
settle
ask menuTrigger "$(ask menuEntries | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[-1]["text"])')" >/dev/null
settle 2
cap rtl-customize
wtype -k Escape
settle
size 640 900
cap rtl-narrow-sheet
toggle "$(panes)"
cap rtl-narrow
ui pref language '""'
size 1440 900

# 10. Light, and Ambient mode in both themes
ui look light
settle
toggle queue
toggle lyrics
cap light-two
patch '{"ambient":true}'
expect "ambient: the blurred cover is behind the layout" "$(shows fullBackground)" yes
cap light-ambient
size 640 900
cap light-ambient-sheet
patch '{"ambient":false}'
cap light-sheet
size 1440 900
patch '{"ambient":true}'
ui look dark
settle
cap dark-ambient
size 640 900
cap dark-ambient-sheet
size 1440 900
patch '{"ambient":false}'

# 11. Customize: opens in place of the ⋮ menu, stays open over every pick with its checks and entries in step, Back
# returns, Escape and a click outside close it
entries() {
    ask menuEntries | python3 -I -c 'import json, sys; print(" ".join(e["id"] + ("*" if e["on"] else "") for e in json.load(sys.stdin)))'
}
menu_has() { ask menuEntries | grep -qF "\"$1\""; }
pick() {
    ask menuTrigger "$1" >/dev/null
    settle
}
open_customize() {
    clickrect viewMore
    wait_until "the view's menu" 5 menu_has Customize
    ask menuTrigger Customize >/dev/null
    wait_until "the Customize menu" 5 menu_has Back
    settle
}
# in_window BOX W: 1 when the menu keeps its margin to both sides of a window W wide
in_window() { awk -v w="$2" '{ print ($1 >= 16 && $1 + $3 <= w - 16) ? 1 : 0 }' <<<"$1"; }
clickrect viewMore
wait_until "the view's menu" 5 menu_has Customize
settle
box=$(ask menuBox | tr -d '\n')
holds "the view's menu keeps its margin to the window's edge" "$(in_window "$box" 1440)" "menu $box in 1440"
cap menu-view
picker() { if ask props .overlayOpen overlayOpen | grep -q true; then echo open; else echo closed; fi; }
expect "no picker at first" "$(picker)" closed
ask menuTrigger "Playback device" >/dev/null
settle
expect "the device entry opens the picker" "$(picker)" open
cap device-picker
wtype -k Escape
settle
expect "Escape closes the picker, back in the view" "$(picker) $(view)" "closed true"
size 640 900
[ -n "$(panes)" ] && toggle "$(panes)"
clickrect viewMore
wait_until "the view's menu" 5 menu_has Customize
settle
box=$(ask menuBox | tr -d '\n')
holds "narrow: the view's menu keeps its margin to the window's edge" "$(in_window "$box" 640)" "menu $box in 640"
wtype -k Escape
settle
size 1440 900
# the window header's panel button rests while the view has its own, and nothing beside it moves
in_view=$(ask controlsIn windowHeader)
expect "the header's panel button is gone in the view" "$(ask objectProp headerPanel opacity | tr -d '\n')" 0
expand false
settle
expect "the header's panel button is back on the pages" "$(ask objectProp headerPanel opacity | tr -d '\n')" 1
holds "the header's buttons stayed in place" "$([ -n "$in_view" ] && [ "$(ask controlsIn windowHeader)" = "$in_view" ] && echo 1)" "$(wc -l <<<"$in_view") buttons"
expand true
settle
patch '{"controls":"card"}'
open_customize
expect "customize: the side panel's entries" "$(entries)" "back side* bar ambient"
cap menu-side
# click_card VALUE: a real click on a card of the open menu
click_card() {
    local x y w h
    read -r x y w h < <(ask menuRect "fullViewCards-$1")
    wclick "$((x + w / 2))" "$((y + h / 2))"
    settle
}
menu_width() { ask menuBox | cut -d' ' -f3; }
width=$(menu_width)
# from the top: Back, Side panel, Bottom bar, the cards
wtype -k Home
for _ in 1 2; do wtype -k Down; done
wtype -k Return
settle
expect "customize: Enter on Bottom bar picks it, its option joins the open menu" "$(state layout) $(entries) $(ask menusShown | tr -d '\n')" "bar back side bar* controls ambient 1"
holds "customize: the bottom bar shows" "$([ -n "$(control Playback)" ] && echo 1)" "device button $(control Playback)"
expect "customize: the menu keeps its width" "$(menu_width)" "$width"
cap menu-bar
wtype -k Down
wtype -k Right
settle
expect "customize: Down reaches the cards, Right picks Integrated" "$(state controls)" integrated
cap menu-cards-keys
click_card card
expect "customize: a click on Card picks it" "$(state controls) $(ask menusShown | tr -d '\n')" "card 1"
wtype -k Right
settle
expect "customize: the arrows go on from the clicked card" "$(state controls)" integrated
cap menu-bar-integrated
pick "Ambient mode"
expect "customize: stays open after Ambient mode" "$(entries) $(shows fullBackground)" "back side bar* controls ambient* yes"
pick "Ambient mode"
pick "Side panel"
expect "customize: Side panel takes the option away again" "$(state layout) $(entries) $(menu_width)" "side back side* bar ambient $width"
patch '{"controls":"card"}'
ask menuTrigger Back >/dev/null
wait_until "the view's menu again" 5 menu_has "Track details"
settle
expect "customize: Back returns to the view's menu" "$(entries)" "goToArtist goToAlbum sleep speed device details customize"
holds "customize: and it is on screen" "$([ "$(ask menusShown | tr -d '\n')" = 1 ] && echo 1)" "$(ask menusShown | tr -d '\n') menu"
cap menu-back
ask menuTrigger Customize >/dev/null
wait_until "Customize after Back" 5 menu_has Back
settle
wtype -k Escape
wait_until "Escape to close the menu" 5 ask_is 0 menusShown
expect "customize: Escape closes only the menu" "$(view)" true
open_customize
read -r ox oy < <(winat)
click "$((ox + 200))" "$((oy + 600))"
wait_until "a click outside to close the menu" 5 ask_is 0 menusShown
expect "customize: a click outside closes only the menu" "$(view)" true

# 12. Lyrics off: the queue alone, no lyrics toggle and no tabs
rpc settings.set '{"lyrics":false}' >/dev/null
settle
[ -z "$(panes)" ] && toggle queue
expect "lyrics off: the queue's panel stays" "$(panes) $(shows fullLyrics) $(shows fullQueue)" "queue no yes"
holds "lyrics off: the player has the queue toggle alone" "$([ -z "$(control Lyrics)" ] && [ -n "$(control Queue)" ] && echo 1)" "queue $(control Queue)"
cap lyrics-off-side
size 640 900
[ -z "$(panes)" ] && toggle queue
expect "lyrics off, narrow: the sheet holds the queue without tabs" "$(panes) $(shows fullSheet) $(shows fullTabs)" "queue yes no"
cap lyrics-off-sheet
size 1440 900
rpc settings.set '{"lyrics":true}' >/dev/null
expand false

# 13. Settings: the main page holds what both share; a click on a preview opens that one's page
setting() { ask shown "$1" | tr -d '\n'; }
settings_page() { # [SUBPAGE]: Settings > Now playing in a window tall enough for all of it
    ui settings "nowplaying${1:+/$1}"
    settle 2
    hyprctl dispatch 'hl.dsp.window.resize({x=1100,y=1300})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    settle 1
}
press() { # LABEL: a click on the settings window's row of that name
    local x y
    read -r x y < <(ask settingsPoint "$1" 0)
    wclick "$x" "$y" "Dux Music Settings"
    settle
}
sub() { ask settingsSub | tr -d '\n'; }
settings_page
holds "settings: the main page has the seekbar and no full view or player option" "$([ "$(setting Seekbar)" != 0 ] && [ "$(setting "Full view layout")" = 0 ] && [ "$(setting "Player look")" = 0 ] && echo 1)" "seekbar $(setting Seekbar), layout $(setting "Full view layout"), look $(setting "Player look")"
shot settings-main
read -r x y w h _ < <(ask rect playerCard)
wclick "$((x + w / 2))" "$((y + h / 3))" "Dux Music Settings"
settle 1.5
expect "settings: the player's card opens its page" "$(sub)" "Player"
for row in "Player look" "Album name" "Add to playlist button" "Device button" "Volume control"; do
    expect "settings: the player page has $row" "$(setting "$row")" 1
done
patch '{"playerLook":"floating"}'
settle
press "Volume control"
expect "settings: a floating player greys out the volume control" "$(state showVolume)" True
expect "settings: it says why" "$([ "$(setting "Choose the Card look first.")" != 0 ] && echo 1)" 1
shot settings-player-floating
patch '{"playerLook":"card"}'
settle 1.5
press "Volume control"
expect "settings: with a Card the switch takes the volume control away" "$(state showVolume)" False
press "Album name"
expect "settings: and adds the album name" "$(state showAlbum)" True
shot settings-player-card
patch '{"playerLook":"floating","showVolume":true,"showAlbum":false}'
settings_page
read -r x y w h _ < <(ask rect fullViewCard)
wclick "$((x + w / 2))" "$((y + h / 3))" "Dux Music Settings"
settle 2
expect "settings: the full view's card opens its page" "$(sub)" "Full view"
holds "settings: the side panel has no option of its own" "$([ "$(setting "Full view layout")" != 0 ] && [ "$(setting "Full view controls")" = 0 ] && echo 1)" "layout $(setting "Full view layout"), controls $(setting "Full view controls")"
shot settings-side
patch '{"layout":"bar"}'
holds "settings: the bottom bar's option shows" "$([ "$(setting "Full view controls")" != 0 ] && echo 1)" "controls $(setting "Full view controls")"
read -r x y w h _ < <(ask rect fullViewCards-integrated)
wclick "$((x + w / 2))" "$((y + h / 2))" "Dux Music Settings"
settle
expect "settings: a click on Integrated picks it" "$(state controls)" integrated
wtype -k Left
settle
expect "settings: Left picks Card" "$(state controls)" card
shot settings-bar
# the full view's preview: every option changes the picture, and the pointer and Tab pass it by
preview() { # NAME: a shot of the preview alone
    local wx wy x y w h
    read -r wx wy < <(winat "Dux Music Settings")
    read -r x y w h < <(rectw fullViewPreview)
    grim -g "$((wx + x)),$((wy + y)) ${w}x$h" "$W/out/$1.png"
}
patch '{"layout":"side","ambient":false,"seekbar":"slider","seekHandle":"bar","seekWavy":true}'
settle 2
preview preview-0
step=0
for option in '{"seekHandle":"dot"}' '{"seekbar":"bar"}' '{"ambient":true}' '{"layout":"bar"}' '{"controls":"integrated"}'; do
    patch "$option"
    settle 1.5
    step=$((step + 1))
    preview "preview-$step"
    if cmp -s "$W/out/preview-$((step - 1)).png" "$W/out/preview-$step.png"; then fail "settings: the preview ignores $option"; else fact "ok   settings: the preview follows $option"; fi
done
was="$(panes)|$(view)|$(ask nowPlayingState | tr -d '\n')"
read -r x y w h _ < <(ask rect fullViewPreview)
for at in 25 50 75; do
    wclick "$((x + w * at / 100))" "$((y + h * 3 / 4))" "Dux Music Settings"
done
settle
expect "settings: clicks on the preview do nothing" "$(panes)|$(view)|$(ask nowPlayingState | tr -d '\n')" "$was"
# Tab goes through the page's options and passes the preview by
patch '{"layout":"side","ambient":false,"seekbar":"slider","seekHandle":"bar","seekWavy":true}'
ui settingsFocusSearch
stops=""
for _ in $(seq 1 45); do
    wtype -k Tab
    sleep 0.08
    stops="$stops$(ask settingsFocusName | tr -d '\n')|"
done
holds "settings: Tab reaches the options, nothing of the preview" "$(grep -q "Ambient mode" <<<"$stops" && ! grep -qE "Pause|Next|Previous|Shuffle|Position|Volume" <<<"$stops" && echo 1)" "$stops"
# the preview's open panels are its own
Q_before=$(panes)
ui closeSettings
expand true
settle
expect "after the preview the full view opens with its own panels" "$(panes)" "$Q_before"
holds "after the preview the full view's controls and cover show" "$([ -n "$(rectw fullControls)" ] && [ -n "$(art)" ] && echo 1)" "controls $(rectw fullControls), cover $(art)"
cap after-preview
expand false
settings_page
patch '{"layout":"bar","ambient":false,"controls":"card","seekbar":"slider","seekHandle":"bar","seekWavy":true}'
holds "settings: the slider's options show" "$([ "$(setting Handle)" != 0 ] && [ "$(setting Wavy)" != 0 ] && echo 1)" "handle $(setting Handle), wavy $(setting Wavy)"
patch '{"seekbar":"bar"}'
holds "settings: Bar has no options" "$([ "$(setting Seekbar)" != 0 ] && [ "$(setting Handle)" = 0 ] && [ "$(setting Wavy)" = 0 ] && echo 1)" "seekbar $(setting Seekbar), handle $(setting Handle), wavy $(setting Wavy)"
shot settings-seekbar-bar
patch '{"seekbar":"slider"}'
ui look light
settle 2
shot settings-light
ui look dark
for pair in seekbar:Seekbar wavy:Wavy knob:Handle; do
    word=${pair%:*}
    ui settingsFocusSearch
    wtype -M ctrl -k a -m ctrl
    wtype "$word"
    settle 2
    holds "settings: searching for \"$word\" finds ${pair#*:}" "$(ask settingsResults | grep -qx "nowplaying ${pair#*:}" && echo 1)" "$(ask settingsResults | tr '\n' ';')"
done
ui settingsFocusSearch
wtype -M ctrl -k a -m ctrl
wtype "lyrics panels"
settle 2
holds "settings: searching for \"lyrics panels\" finds the layout" "$(ask settingsResults | grep -qx "nowplaying Full view layout" && echo 1)" "$(ask settingsResults | tr '\n' ';')"

# 12. Light: the card stands out from the window and a queue row from the card, with and without cover colours
# pixel NAME X Y: "R G B" of that window point in a capture
pixel() { magick "$W/out/$1.png" -format '%[fx:int(255*p{'"$2,$3"'}.r)] %[fx:int(255*p{'"$2,$3"'}.g)] %[fx:int(255*p{'"$2,$3"'}.b)]' info:; }
# apart "R G B" "R G B": 1 when a channel differs enough to see the edge
apart() { awk -v a="$1" -v b="$2" 'BEGIN { split(a, x); split(b, y); for (i = 1; i <= 3; i++) { d = x[i] - y[i]; if (d >= 5 || d <= -5) seen = 1 } print seen + 0 }'; }
expand false
settle
covered="$W/music/Cover Test/Colours"
mkdir -p "$covered"
magick -size 600x600 -seed 3 "plasma:#f59e0b-#dc2626" -blur 0x24 "$covered/cover.png"
for i in 1 2 3; do
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$covered/cover.png" -map 0 -map 1 -t 60 -c:v copy \
        -disposition:v attached_pic -metadata title="Colour $i" -metadata artist="Cover Test" -metadata album="Colours" \
        -metadata track="$i" "$covered/$i.flac"
done
rpc libraries.scan "{\"library\":\"$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); d = d.get("result", d) if isinstance(d, dict) else d; print(d[0]["id"])')\"}" >/dev/null
covers_known() { [ -n "$(ask albumId Colours | tr -d '\n')" ]; }
wait_until "the covered album" 20 covers_known
dp play "$covered" >/dev/null
sleep 1
dp seek 5 >/dev/null
dp pause >/dev/null
ui closeSettings
ui look light
patch '{"layout":"side","ambient":false}'
expand true
settle
[ "$(panes)" = queue ] || { [ -n "$(panes)" ] && for pane in $(panes); do toggle "$pane"; done; toggle queue; }
for mode in off nowPlaying app; do
    ui artColorMode "$mode"
    settle 3
    cap "light-surfaces-$mode"
    read -r cx cy _ _ < <(rectw fullQueue)
    # the second row, the first one that isn't playing
    read -r rx ry rw rh < <(ask controlsIn fullQueue | awk '$4 > 300 { print $2, $3, $4, $5 }' | sort -k2,2n | sed -n 2p)
    window=$(pixel "light-surfaces-$mode" 8 "$((ry + rh / 2))")
    card=$(pixel "light-surfaces-$mode" "$((cx + 4))" "$((ry + rh / 2))")
    row=$(pixel "light-surfaces-$mode" "$((rx + rw / 2))" "$((ry + 6))")
    [ "$mode" = off ] && plain=$(ask artColor accent) || holds "light, cover colours $mode: they come from the cover" "$([ "$(ask artColor accent)" != "$plain" ] && echo 1)" "accent $(ask artColor accent), without $plain"
    holds "light, cover colours $mode: the card stands out from the window" "$(apart "$window" "$card")" "window $window, card $card"
    holds "light, cover colours $mode: a queue row stands out from the card" "$(apart "$card" "$row")" "card $card, row $row"
done
ui artColorMode off
ui look dark
settle
exit "$failed"
