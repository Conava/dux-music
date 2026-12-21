# headless-timeout: 1500
# The full view's side panel layout, the default, and the bottom sheet every layout has in a narrow window. Measured at
# 2400, 1920, 1440 and 1180 px: the player in the window's centre with no, one and two panels, each panel in the middle of its
# free space; near 950 px one panel and the player share the width; a tall window centres the player's block. One panel: the
# header button and the selector. Two panels: a toggle each, both remembered over a close. Narrow, for both of them and the
# bottom bar: the sheet from the player's toggles, closed by the lit toggle, the dimmed player, the handle, a drag and
# Escape, its focus, and the queue's wheel and row drag in it; a resize between the forms moves nothing. Then lyrics with
# nothing to show, right to left, light and Ambient mode, the Customize menu with its cards by mouse and keys, lyrics off
# and the same choices in Settings > Now playing. The measured positions go to measured.txt.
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
measured() { echo "$*" >>"$W/out/measured.txt"; }
# centred W: 1 when the player's margins to a window W wide are the same
centred() { awk -v w="$1" '{ print ($1 == w - $1 - $3) ? 1 : 0 }' <<<"$(rectw fullPlayer)"; }
# gaps_of PANEL W: "INNER OUTER", the panel's distance to the player and to the window's edge
gaps_of() {
    local px pw x w
    read -r px _ pw _ < <(rectw fullPlayer)
    read -r x _ w _ < <(rectw "$1")
    if [ "$x" -gt "$px" ]; then echo "$((x - px - pw)) $(($2 - x - w))"; else echo "$((px - x - w)) $x"; fi
}
# mid PANEL W: 1 when the panel is in the middle of its free space, with the least gap on both sides
mid() { awk '{ print ($1 == $2 && $1 >= 24) ? 1 : 0 }' <<<"$(gaps_of "$1" "$2")"; }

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

# 1. One panel: nothing open at first, the header button shows the panel at the end side, the selector switches it
expand true
settle
expect "a fresh profile has the side panel layout with one panel" "$(ask nowPlayingState | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d["layout"], d["sidePanes"])')" "side tabs"
expect "one panel: closed at first" "$(panes) $(shows fullPanel)" " no"
holds "one panel: the player has no lyrics or queue button" "$([ -z "$(control Lyrics)$(control Queue)" ] && echo 1)" "$(ask controlsIn fullControls | wc -l) controls"
cap one-closed
clickrect viewPanel
settle
expect "one panel: the header button opens the lyrics" "$(panes)" lyrics
cap one-lyrics
clickunder fullTabs Queue
settle
expect "one panel: the selector switches to the queue" "$(panes)" queue
holds "one panel: the queue's header shows" "$([ -n "$(rectw queueMore)" ] && echo 1)" "queueMore"
cap one-queue
ui focusTab fullTabs
wtype -k Left
settle
expect "one panel: Left selects the lyrics" "$(panes)" lyrics
clickunder fullTabs Queue
settle
clickrect viewPanel
settle
expect "one panel: the header button closes the panel" "$(panes) $(shows fullPanel)" " no"
clickrect viewPanel
settle
expect "one panel: and opens it on the last pane" "$(panes)" queue
expand false
settle
expand true
settle
expect "one panel: the view reopens with it" "$(panes)" queue

# 2. The composition: a player that stays in the centre whatever is open, each panel in the middle of its free space
clickrect viewPanel
settle
for wh in "2400 1200" "1920 1080" "1440 900" "1180 820"; do
    read -r ww hh <<<"$wh"
    patch '{"sidePanes":"tabs"}'
    [ -n "$(panes)" ] && clickrect viewPanel
    size "$ww" "$hh"
    alone="$(rectw fullPlayer) $(art)"
    measured "$ww closed: player $(rectw fullPlayer), cover $(art)"
    holds "$ww: the player alone is centred" "$(centred "$ww")" "player $(rectw fullPlayer)"
    clickrect viewPanel
    settle
    measured "$ww one panel: player $(rectw fullPlayer), panel $(rectw fullPanel), gaps $(gaps_of fullPanel "$ww")"
    expect "$ww: one panel moves nothing of the player" "$(rectw fullPlayer) $(art)" "$alone"
    holds "$ww: the panel is in the middle of the free space" "$(mid fullPanel "$ww")" "gaps $(gaps_of fullPanel "$ww")"
    [ "$ww" = 2400 ] && holds "2400: the panel stops at 600 px, the gaps take the rest" "$([ "$(rectw fullPanel | cut -d' ' -f3)" = 600 ] && [ "$(gaps_of fullPanel 2400 | cut -d' ' -f1)" -gt 24 ] && echo 1)" "panel $(rectw fullPanel), gaps $(gaps_of fullPanel 2400)"
    cap "wide-$ww-one"
    patch '{"sidePanes":"buttons"}'
    while [ -n "$(panes)" ]; do toggle "$(panes | awk '{ print $NF }')"; done
    toggle queue
    first=$(rectw fullQueue)
    toggle lyrics
    measured "$ww two panels: lyrics $(rectw fullLyrics), player $(rectw fullPlayer), queue $(rectw fullQueue)"
    expect "$ww: both panels are open" "$(panes)" "queue lyrics"
    expect "$ww: two panels move nothing of the player" "$(rectw fullPlayer) $(art)" "$alone"
    expect "$ww: the second panel changes nothing about the first" "$(rectw fullQueue)" "$first"
    holds "$ww: each panel is in the middle of its free space" "$([ "$(mid fullLyrics "$ww")$(mid fullQueue "$ww")" = 11 ] && echo 1)" "gaps $(gaps_of fullLyrics "$ww"), $(gaps_of fullQueue "$ww")"
    cap "wide-$ww-two"
done
# too little room beside a centred player: one panel and the player share the width with the same outer margins
size 950 800
expect "950: only the last opened shows" "$(panes)" lyrics
cap wide-950-lyrics
patch '{"sidePanes":"tabs"}'
read -r px _ pw _ < <(rectw fullPlayer)
read -r x _ w _ < <(rectw fullPanel)
measured "950 one panel: player $(rectw fullPlayer), panel $(rectw fullPanel)"
holds "950: the player moves aside, with the panel's own margin" "$([ "$px" -ge 24 ] && [ "$px" = "$((950 - x - w))" ] && [ "$((px + pw + 24))" -le "$x" ] && echo 1)" "player $px+$pw, panel $x+$w"
cap wide-950-one
clickrect viewPanel
settle
measured "950 closed: player $(rectw fullPlayer)"
holds "950: the player alone is centred" "$(centred 950)" "player $(rectw fullPlayer)"
clickrect viewPanel
settle
# room for two panels, but not for one beside a centred player: the second one brings the player back to the centre
size 1080 800
patch '{"sidePanes":"buttons"}'
[ "$(panes)" = queue ] && toggle lyrics
[ "$(panes)" = lyrics ] && toggle queue
expect "1080: both panels show" "$(shows fullLyrics) $(shows fullQueue)" "yes yes"
holds "1080: and the player is centred between them" "$([ "$(centred 1080)$(mid fullLyrics 1080)$(mid fullQueue 1080)" = 111 ] && echo 1)" "player $(rectw fullPlayer), gaps $(gaps_of fullLyrics 1080), $(gaps_of fullQueue 1080)"
cap wide-1080-two
toggle lyrics
holds "1080: one of them moves it aside" "$([ "$(centred 1080)" = 0 ] && [ "$(cut -d' ' -f1 <<<"$(rectw fullPlayer)")" = "$(gaps_of fullQueue 1080 | cut -d' ' -f2)" ] && echo 1)" "player $(rectw fullPlayer), queue $(rectw fullQueue)"
patch '{"sidePanes":"tabs"}'
size 1000 1300
read -r _ my _ mh < <(rectw viewMore)
read -r _ ay _ _ < <(art)
read -r _ cy _ ch < <(rectw fullControls)
above=$((ay - my - mh - 16)) below=$((1300 - 24 - cy - ch))
holds "tall: cover, title and controls are centred as one block" "$([ "$above" -gt 24 ] && [ "$((above - below))" -le 1 ] && [ "$((below - above))" -le 1 ] && echo 1)" "above $above, below $below"
cap wide-tall
size 1440 900

# 3. Two panels: a toggle each in the player, both at once, remembered
size 1440 900
patch '{"sidePanes":"buttons"}'
[ -n "$(panes)" ] && toggle queue
expect "two panels: the header has no panel button" "$(shows viewPanel)" no
holds "two panels: the player has both toggles" "$([ -n "$(control Lyrics)" ] && [ -n "$(control Queue)" ] && echo 1)" "lyrics $(control Lyrics), queue $(control Queue)"
cap two-none
toggle lyrics
holds "two panels: lyrics open before the player" "$(beside "$(rectw fullLyrics)" "$(art)")" "lyrics $(rectw fullLyrics), cover $(art)"
cap two-lyrics
toggle queue
expect "two panels: the queue opens beside them" "$(panes)" "lyrics queue"
holds "two panels: the queue is after the player" "$(beside "$(art)" "$(rectw fullQueue)")" "cover $(art), queue $(rectw fullQueue)"
cap two-both
expand false
settle
expand true
settle
expect "two panels: the view reopens with both" "$(panes)" "lyrics queue"
toggle lyrics
expect "two panels: lyrics close on their own" "$(panes) $(shows fullLyrics) $(shows fullQueue)" "queue no yes"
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
expect "two panels: both are open again" "$(panes)" "queue lyrics"

# Both panels are in place from the first frame, opened with the view and when the Bottom bar gives way. The animations
# run ten times slower meanwhile, so a panel sliding in is still on its way when it is read.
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
expand false
settle
ui animationDuration 2500
ui expand true
expect "two panels: both panels open with the view without sliding in" "$(openings)" "1 1;"
ui animationDuration 250
settle 4
patch '{"layout":"bar"}'
ui animationDuration 2500
ui nowPlayingPatch '{"layout":"side"}'
expect "two panels: both panels are in place when the bottom bar gives way" "$(openings)" "1 1;"
ui animationDuration 250
settle 4


# 5. Narrow: lyrics and queue in one bottom sheet, whatever the layout and its option
sheet_top() { rectw fullSheet | cut -d' ' -f2; }
focus() { ask focusObject | tr -d '\n'; }
focus_name() { ask focusName | tr -d '\n'; }
size 640 900
[ -n "$(panes)" ] && toggle "$(panes)"
for form in tabs buttons card integrated; do
    case $form in
    tabs | buttons) patch "{\"layout\":\"side\",\"sidePanes\":\"$form\"}" ;;
    *) patch "{\"layout\":\"bar\",\"controls\":\"$form\"}" ;;
    esac
    expect "narrow $form: the player alone, without a panel button in the header" "[$(panes)] $(shows fullSheet) $(shows viewPanel)" "[] no no"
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
patch '{"layout":"side","sidePanes":"tabs"}'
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
wide_now() { [ -n "$(rectw fullPanel)" ]; }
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
expect "one panel: no lyrics open it for the message" "$(shows fullPanel)" yes
cap one-missing
patch '{"sidePanes":"buttons"}'
expect "two panels: and theirs" "$(shows fullLyrics)" yes
cap two-missing
patch '{"sidePanes":"tabs"}'
dp play "$dir" >/dev/null
sleep 1
dp seek 30 >/dev/null
dp pause >/dev/null

# 7. A track without an album: the cover and the column keep their size and place
album_line() { ask props MediaSubtitle text | python3 -I -c 'import json, sys; print(json.load(sys.stdin))'; }
with_album="$(art) $(rectw fullTitle)"
lines=$(album_line)
ui dropAlbum
settle
holds "without an album its line is empty" "$([ "$(album_line)" != "$lines" ] && echo 1)" "$lines -> $(album_line)"
expect "and the cover and the title keep their place" "$(art) $(rectw fullTitle)" "$with_album"
cap one-no-album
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
holds "rtl one panel: left of the centred player, in the middle of its space" "$([ "$(beside "$(rectw fullPanel)" "$(art)")$(centred 1440)$(mid fullPanel 1440)" = 111 ] && echo 1)" "panel $(rectw fullPanel), player $(rectw fullPlayer)"
cap rtl-one
size 950 800
holds "rtl at 950: the player moves aside to the right" "$([ "$(beside "$(rectw fullPanel)" "$(art)")" = 1 ] && [ "$(cut -d' ' -f1 <<<"$(rectw fullPanel)")" = "$(awk '{ print 950 - $1 - $3 }' <<<"$(rectw fullPlayer)")" ] && echo 1)" "panel $(rectw fullPanel), player $(rectw fullPlayer)"
cap rtl-950
size 1440 900
patch '{"sidePanes":"buttons"}'
[ "$(panes)" = lyrics ] && toggle queue
[ "$(panes)" = queue ] && toggle lyrics
holds "rtl two panels: queue, player, lyrics from the left" "$([ "$(beside "$(rectw fullQueue)" "$(art)")$(beside "$(art)" "$(rectw fullLyrics)")" = 11 ] && echo 1)" "queue $(rectw fullQueue), cover $(art), lyrics $(rectw fullLyrics)"
cap rtl-two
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
patch '{"sidePanes":"tabs","ambient":false}'
cap light-sheet
size 1440 900
cap light-one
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
expect "customize: the side panel's entries" "$(entries)" "back side* bar form ambient"
cap menu-side
state() { ask nowPlayingState | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(*(d[k] for k in sys.argv[1:]))' "$@"; }
# click_card VALUE: a real click on a card of the open menu
click_card() {
    local x y w h
    read -r x y w h < <(ask menuRect "fullViewCards-$1")
    wclick "$((x + w / 2))" "$((y + h / 2))"
    settle
}
menu_size() { ask menuBox | cut -d' ' -f3,4; }
box=$(menu_size)
click_card buttons
expect "customize: a click on Two panels picks it, the menu stays" "$(state sidePanes) $(ask menusShown | tr -d '\n')" "buttons 1"
expect "customize: the view changed under it" "$(shows viewPanel)" no
cap menu-side-two
# from the top: Back, Side panel, Bottom bar, the cards
wtype -k Home
for _ in 1 2 3; do wtype -k Down; done
wtype -k Left
settle
expect "customize: Down reaches the cards, Left picks One panel" "$(state sidePanes)" tabs
cap menu-cards-keys
wtype -k Right
settle
expect "customize: Right picks Two panels" "$(state sidePanes)" buttons
wtype -k Up
wtype -k Return
settle
expect "customize: Up leaves the cards for the layouts" "$(state layout) $(entries)" "bar back side bar* form ambient"
holds "customize: the bottom bar shows" "$([ -n "$(control Playback)" ] && echo 1)" "device button $(control Playback)"
expect "customize: the menu keeps its size" "$(menu_size)" "$box"
cap menu-bar
click_card integrated
expect "customize: a click on Integrated picks it" "$(state controls) $(ask menusShown | tr -d '\n')" "integrated 1"
cap menu-bar-integrated
wtype -k Right
settle
expect "customize: the arrows go on from the clicked card" "$(state controls)" card
pick "Ambient mode"
expect "customize: stays open after Ambient mode" "$(entries) $(shows fullBackground)" "back side bar* form ambient* yes"
pick "Ambient mode"
pick "Side panel"
expect "customize: the side panel's own choice is kept" "$(state layout sidePanes) $(menu_size)" "side buttons $box"
click_card tabs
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

# 12. Lyrics off: the queue alone, no selector and no lyrics toggle
rpc settings.set '{"lyrics":false}' >/dev/null
settle
[ -z "$(panes)" ] && clickrect viewPanel && settle
expect "lyrics off: the panel shows the queue without a selector" "$(panes) $(shows fullTabs)" "queue no"
cap lyrics-off-one
patch '{"sidePanes":"buttons"}'
holds "lyrics off: the player has the queue toggle alone" "$([ -z "$(control Lyrics)" ] && [ -n "$(control Queue)" ] && echo 1)" "queue $(control Queue)"
cap lyrics-off-two
size 640 900
[ -z "$(panes)" ] && toggle queue
expect "lyrics off, narrow: the sheet holds the queue without tabs" "$(panes) $(shows fullSheet) $(shows fullTabs)" "queue yes no"
cap lyrics-off-sheet
size 1440 900
rpc settings.set '{"lyrics":true}' >/dev/null
patch '{"sidePanes":"tabs"}'
expand false

# 13. Settings: the layout and only its own option
setting() { ask shown "$1" | tr -d '\n'; }
settings_page() { # Settings > Now playing in a window tall enough for all of it
    ui settings nowplaying
    settle 2
    hyprctl dispatch 'hl.dsp.window.resize({x=1100,y=1300})' >/dev/null
    hyprctl dispatch 'hl.dsp.window.center({})' >/dev/null
    settle 1
}
settings_page
holds "settings: the side panel's option shows" "$([ "$(setting "Full view layout")" != 0 ] && [ "$(setting "Lyrics and queue")" != 0 ] && [ "$(setting "Full view controls")" = 0 ] && echo 1)" "layout $(setting "Full view layout"), panels $(setting "Lyrics and queue"), controls $(setting "Full view controls")"
shot settings-side
read -r x y w h _ < <(ask rect fullViewCards-buttons)
wclick "$((x + w / 2))" "$((y + h / 2))" "Dux Music Settings"
settle
expect "settings: a click on Two panels picks it" "$(state sidePanes)" buttons
wtype -k Left
settle
expect "settings: Left picks One panel" "$(state sidePanes)" tabs
patch '{"layout":"bar"}'
holds "settings: the bottom bar's option shows" "$([ "$(setting "Lyrics and queue")" = 0 ] && [ "$(setting "Full view controls")" != 0 ] && echo 1)" "panels $(setting "Lyrics and queue"), controls $(setting "Full view controls")"
shot settings-bar
# the full view's preview: every option changes the picture, and the pointer and Tab pass it by
preview() { # NAME: a shot of the preview alone
    local wx wy x y w h
    read -r wx wy < <(winat "Dux Music Settings")
    read -r x y w h < <(rectw fullViewPreview)
    grim -g "$((wx + x)),$((wy + y)) ${w}x$h" "$W/out/$1.png"
}
patch '{"layout":"side","sidePanes":"tabs","ambient":false,"seekbar":"slider","seekHandle":"bar","seekWavy":true}'
settle 2
preview preview-0
step=0
for option in '{"seekHandle":"dot"}' '{"seekbar":"bar"}' '{"sidePanes":"buttons"}' '{"ambient":true}' '{"layout":"bar"}' '{"controls":"integrated"}'; do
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
# Tab goes from the player's card on to the options below the previews
patch '{"layout":"side","sidePanes":"buttons","ambient":false,"seekbar":"slider","seekHandle":"bar","seekWavy":true}'
ui settingsFocusSearch
stops=""
for _ in $(seq 1 45); do
    wtype -k Tab
    sleep 0.08
    stops="$stops$(ask settingsFocusName | tr -d '\n')|"
done
holds "settings: Tab reaches the player's card and the options after it, nothing of the preview" "$(grep -q "|Player|" <<<"$stops" && ! grep -qE "Pause|Next|Previous|Shuffle|Position|Volume" <<<"$stops" && echo 1)" "$stops"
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
patch '{"layout":"bar","sidePanes":"tabs","ambient":false,"controls":"card","seekbar":"slider","seekHandle":"bar","seekWavy":true}'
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
for word in tabs buttons; do
    ui settingsFocusSearch
    wtype -M ctrl -k a -m ctrl
    wtype "$word"
    settle 2
    holds "settings: searching for \"$word\" finds the option" "$(ask settingsResults | grep -q "Lyrics and queue" && echo 1)" "$(ask settingsResults | tr '\n' ';')"
done

exit $failed
