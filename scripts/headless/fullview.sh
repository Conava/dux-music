# The full view: the lyrics and queue toggles open and close their panels, remembered over a close; one panel takes the
# other's place in a small window; the Bottom bar shows one at a time; the title opens the album; narrow, the bottom
# sheet opens from the toggles and closes by the dimmed player and Escape.
failed=0
SETTLE=1
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
size() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle
}
panes() { ask viewPanes | tr -d '\n'; }
view() { ask nowPlaying | tr -d '\n'; }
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
# click_control NAME: a real click on a control of the player, by its accessible name
click_control() {
    local x y w h
    read -r x y w h < <(ask controlsIn fullControls | awk -v n="$1" '$1 ~ "^" n { print $2, $3, $4, $5; exit }')
    wclick "$((x + w / 2))" "$((y + h / 2))"
    settle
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
dp play "$dir" >/dev/null
dp seek 30 >/dev/null
dp pause >/dev/null

# 1. The toggles
expand true
settle
expect "nothing open at first" "[$(panes)] $(shows fullLyrics) $(shows fullQueue)" "[] no no"
click_control Lyrics
expect "the lyrics toggle opens the lyrics" "$(panes) $(shows fullLyrics)" "lyrics yes"
click_control Queue
expect "the queue toggle opens the queue beside them" "$(panes) $(shows fullQueue)" "lyrics queue yes"
shot wide-both
expand false
settle
expand true
settle
expect "the view reopens with both" "$(panes)" "lyrics queue"
click_control Lyrics
expect "a lit toggle closes its own panel" "$(panes) $(shows fullLyrics) $(shows fullQueue)" "queue no yes"
click_control Lyrics
size 1000 800
expect "small: only the last opened shows" "$(panes)" lyrics
click_control Queue
expect "small: the other toggle switches" "$(panes) $(shows fullLyrics)" "queue no"
shot small-queue
size 1440 900

# 2. The Bottom bar: one pane at a time
patch '{"layout":"bar"}'
toggle lyrics
expect "bottom bar: the lyrics" "$(panes)" lyrics
toggle queue
expect "bottom bar: the other toggle swaps the pane" "$(panes)" queue
shot bar-queue
toggle queue
expect "bottom bar: the active toggle empties the area" "[$(panes)]" "[]"
patch '{"layout":"side"}'

# 3. The title opens the album
clickrect fullTitle
settle
expect "a click on the title opens the album" "$(view) $(ask route | tr -d '\n')" "false album/$(ask albumId Fixture | tr -d '\n')"
go home
expand true
settle

# 4. Narrow: lyrics and queue in one bottom sheet
size 640 900
[ -n "$(panes)" ] && toggle "$(panes)"
expect "narrow: the player alone" "[$(panes)] $(shows fullSheet)" "[] no"
click_control Queue
expect "narrow: the queue toggle opens the sheet" "$(panes) $(shows fullSheet)" "queue yes"
shot narrow-queue
clickunder fullTabs Lyrics
settle
expect "narrow: a tab switches to the lyrics" "$(panes)" lyrics
read -r _ vy _ _ < <(rectw fullScrim)
wclick 320 "$((vy + 60))"
settle
expect "narrow: a click on the dimmed player closes it" "[$(panes)] $(view)" "[] true"
click_control Queue
wtype -k Escape
settle
expect "narrow: Escape closes the sheet, not the view" "[$(panes)] $(view)" "[] true"

[ "$failed" = 0 ]
