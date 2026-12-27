# headless-timeout: 640
# Synced lyrics: word fill, line-timed lines, instrumental breaks, follow, reduce motion and the timing menu by pointer
# and keys, in the full view's area and the side panel. A duet's overlapping lines stay lit and in view together, a line
# without an end doesn't, a short side panel keeps the newest of them in view, and playback never scrolls back up.
# Late in long lyrics with wrapped lines, the current line is in the middle after the view opens again and after other lyrics arrive.
# Paused, the open lyrics draw nothing.
# The first line starts after a long intro and a blank LRC line opens a gap at 0:21.
source "$(dirname "$SCENARIO")/lyricsfixture.sh"
# a duet whose lines overlap, one long line over short ones, a line without an end and two long ones at once
overlap="$music/Lyric Test/Overlap"
mkdir -p "$overlap"
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 120 -metadata title="Overlap Track" -metadata artist="Lyric Test" \
    -metadata album="Overlap" "$overlap/1.flac"
cat >"$overlap/1.ttml" <<'T'
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata>
<ttm:agent xml:id="a" type="person"><ttm:name type="full">First singer</ttm:name></ttm:agent>
<ttm:agent xml:id="b" type="person"><ttm:name type="full">Second singer</ttm:name></ttm:agent>
</metadata></head><body><div>
<p begin="20" end="23.2" ttm:agent="a"><span begin="20" end="21">Where </span><span begin="21" end="22">do we </span><span begin="22" end="23.2">go</span></p>
<p begin="21.4" end="22.8" ttm:agent="b"><span begin="21.4" end="22.8">Where now</span></p>
<p begin="23.2" end="25" ttm:agent="b"><span begin="23.2" end="25">Where to go</span></p>
<p begin="24.3" end="27.1" ttm:agent="a"><span begin="24.3" end="25.5">Sweet </span><span begin="25.5" end="27.1">child</span></p>
<p begin="25.1" end="26.7" ttm:agent="b"><span begin="25.1" end="26.7">Of mine</span></p>
<p begin="30" end="42" ttm:agent="a"><span begin="30" end="36">Hold this one long note </span><span begin="36" end="42">across the sea</span></p>
<p begin="31" end="32.5" ttm:agent="b"><span begin="31" end="32.5">Short one</span></p>
<p begin="33.5" end="35" ttm:agent="b"><span begin="33.5" end="35">Short two</span></p>
<p begin="36" end="37.5" ttm:agent="b"><span begin="36" end="37.5">Short three</span></p>
<p begin="46" ttm:agent="b">No end given</p>
<p begin="50" end="53" ttm:agent="a"><span begin="50" end="53">After it</span></p>
<p begin="60" end="72" ttm:agent="a"><span begin="60" end="72">A first long line that wraps over several rows of a narrow and short side panel, sung slowly by the first singer of the two</span></p>
<p begin="62" end="70" ttm:agent="b"><span begin="62" end="70">A second long line that wraps over several rows as well, sung over it by the second singer at the same time</span></p>
</div></body></tt>
T

# one line every 1.5 s, every fourth wraps; long.json and short.json are the results of sources with many and with few lines
long="$music/Lyric Test/Long"
mkdir -p "$long"
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 120 -metadata title="Long Track" -metadata artist="Lyric Test" \
    -metadata album="Long" "$long/1.flac"
python3 -I - "$long/1.lrc" "$W" <<'P'
import json, sys
def lines(step):
    wrap = " with so many more words that it wraps over two or three rows of the panel it is in"
    return [(2 + i * step, f"Line {i} of the long song" + (wrap if i % 4 == 0 else "")) for i in range(int(116 / step))]
open(sys.argv[1], "w").write("".join(f"[{int(t // 60):02d}:{t % 60:05.2f}]{x}\n" for t, x in lines(1.5)))
for name, step in ("long", 1.5), ("short", 5):
    json.dump({"found": True, "source": name, "synced": [{"t": t, "x": x} for t, x in lines(step)]}, open(f"{sys.argv[2]}/{name}.json", "w"))
P

json() { python3 -I -c "import json, sys; d = json.load(sys.stdin); d = d.get('result', d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))" "$1"; }
library=$(dp ipc libraries.list | json 'd[0]["id"]')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
sleep 5

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
geometry() {
    hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music")
print(sys.argv[1] % (*c["at"], *c["size"]))' "$1"
}
cap() {
    settle
    grim -g "$(geometry '%d,%d %dx%d')" "$W/out/$1.png"
}
# the player paused at a time, so what a shot shows doesn't depend on timing
at() {
    dp seek "$1" >/dev/null
    cap "$2"
}
lyrics_menu() { # a python expression over the lyricsMenu JSON as d
    python3 -I -c 'import json, sys; d = json.loads(sys.argv[2]); print(eval(sys.argv[1]))' "$1" "$(qs ipc -p "$W/tree" call headless lyricsMenu)"
}
fact() {
    if [ "$2" = "$3" ]; then echo "ok   $1: $2"; else echo "FAIL $1: wanted '$3', got '$2'"; fi >>"$W/out/facts.txt"
}
centre() { lyrics_menu '"%.1f %s" % (d["centre"]["t"], d["centre"]["text"])'; }
menu_click() { # a menu row by id, or the menu button
    local x y w h at
    read -r x y w h <<<"$(geometry '%d %d %d %d')"
    if [ "$1" = button ]; then at=$(lyrics_menu '"%d %d" % tuple(d["button"])'); else at=$(lyrics_menu '"%d %d" % tuple(d["rows"]["'"$1"'"])'); fi
    read -r mx my <<<"$at"
    click $((x + mx)) $((y + my))
    settle 1
}

dp play "$dir" >/dev/null
sleep 2
dp pause >/dev/null
look dark
expand true
element lyrics view
settle 2

at 4 intro-ring
at 8.1 word-fill
fact "paused in a word-timed line, nothing is drawn" "$(idleframes 1000)" 0
at 16 line-timed
at 19 rtl-fill
at 25 gap-ring
fact "paused in a break, nothing is drawn" "$(idleframes 1000)" 0

look light
at 8.1 light-fill
look dark

# scrolling away floats the follow button; clicking it comes back. The wheel turns over the area's middle.
at 12 before-scroll
read -r x y w h <<<"$(geometry '%d %d %d %d')"
read -r ax ay aw ah _ <<<"$(qs ipc -p "$W/tree" call headless rect fullLyrics)"
pointer m $((x + ax + aw / 2 - 2)) $((y + ay + ah / 2))
sleep 0.1
pointer m $((x + ax + aw / 2)) $((y + ay + ah / 2))
sleep 0.3
pointer w 3
cap follow-button
read -r fx fy <<<"$(lyrics_menu '"%d %d" % tuple(d["follow"])')"
click $((x + fx)) $((y + fy))
cap followed-again
fact "follow button resumes following" "$(lyrics_menu 'd["follow"]')" None
pointer m $((x + w - 20)) $((y + h / 2))

# the timing slider keeps the menu open; two steps later move every line by 1 s, so the line before is centred again
slider_at() { # screen point at a ratio of the slider's track
    local x y w h
    read -r x y w h <<<"$(geometry '%d %d %d %d')"
    lyrics_menu '"%d %d" % (round(d["slider"]["start"][0] + (d["slider"]["end"][0] - d["slider"]["start"][0]) * '"$1"') + '"$x"', d["slider"]["start"][1] + '"$y"')'
}
# the daemon's own bound
max=$(dp lyrics offset 100 | grep -oE '[0-9]+' | head -1)
dp lyrics offset 0 >/dev/null
dp seek 33.5 >/dev/null
sleep 1.5
fact "centred line" "$(centre)" "33.0 Verse line at second 33 of the fixture"
menu_click button
fact "menu opens with its sources" "$(lyrics_menu '"" in d["rows"] and "sidecar" in d["rows"]')" True
cap lyrics-menu
width=$(lyrics_menu 'd["width"]')
fact "no reset button at 0" "$(lyrics_menu 'd["reset"]')" None
wtype -k Home
settle 0.4 150
fact "Home reaches the slider" "$(lyrics_menu 'd["highlight"]')" timing
wtype -k Right
settle 1
fact "Right steps later" "$(lyrics_menu 'd["offset"]')" 0.5
fact "menu width at +0.5" "$(lyrics_menu 'd["width"]')" "$width"
cap lyrics-menu-half
wtype -k Right
settle 1
fact "menu open after two steps" "$(lyrics_menu 'd["open"]')" True
fact "offset after two steps" "$(lyrics_menu 'd["offset"]')" 1
fact "centred line 1 s later" "$(centre)" "30.0 Headlights on the empty road"
wtype -k Return
settle 0.5 150
fact "Enter on the slider keeps the menu" "$(lyrics_menu 'd["open"]')" True
fact "Enter on the slider keeps the timing" "$(lyrics_menu 'd["offset"]')" 1
cap lyrics-menu-nudged
# a real drag from the handle to a quarter, held while the daemon answers, then past the start
at_value() { slider_at "$(python3 -I -c 'import sys; print((float(sys.argv[1]) + 20) / 40)' "$1")"; }
fact "each step of the slider is 2 px wide" "$(lyrics_menu '(d["slider"]["end"][0] - d["slider"]["start"][0]) / 80 >= 1.95')" True
read -r px py <<<"$(at_value 1)"
pointer m $((px - 2)) "$py"
sleep 0.1
pointer m "$px" "$py"
sleep 0.3
pointer d
sleep 0.2
read -r qx qy <<<"$(at_value -5)"
for i in 1 2 3 4 5 6 7 8; do
    pointer m $((px + (qx - px) * i / 8)) "$py"
    sleep 0.03
done
sleep 0.8
fact "slider follows the pointer" "$(lyrics_menu 'd["slider"]["value"]')" -10
fact "lyrics follow during the drag" "$(lyrics_menu 'd["offset"]')" -5
read -r sx sy <<<"$(slider_at 0)"
for i in 1 2 3 4 5 6 7 8; do
    pointer m $((qx + (sx - 40 - qx) * i / 8)) "$py"
    sleep 0.03
done
sleep 0.3
pointer u
settle 1
fact "menu open after a drag" "$(lyrics_menu 'd["open"]')" True
fact "offset after a drag" "$(lyrics_menu 'd["offset"]')" "-$max"
fact "slider after a drag" "$(lyrics_menu 'd["slider"]["value"]')" "-$((max * 2))"
fact "menu width at -$max" "$(lyrics_menu 'd["width"]')" "$width"
fact "centred line $max s earlier" "$(centre)" "33.0 Verse line at second $((33 + max)) of the fixture"
cap lyrics-menu-min
fact "cli clamps" "$(dp lyrics offset -100)" "Lyrics timing -$max.0 s"
read -r x y w h <<<"$(geometry '%d %d %d %d')"
read -r mx my <<<"$(lyrics_menu '"%d %d" % tuple(d["reset"])')"
click $((x + mx)) $((y + my))
settle 1
fact "menu open after reset" "$(lyrics_menu 'd["open"]')" True
fact "offset after reset" "$(lyrics_menu 'd["offset"]')" 0
fact "slider after reset" "$(lyrics_menu 'd["slider"]["value"]')" 0
fact "centred line after reset" "$(centre)" "33.0 Verse line at second 33 of the fixture"
fact "no reset button after reset" "$(lyrics_menu 'd["reset"]')" None
read -r mx my <<<"$(at_value 0)"
pointer m "$mx" "$my"
sleep 0.2
pointer w 1
settle 1
fact "a notch of the wheel moves one step" "$(lyrics_menu 'abs(d["offset"])')" 0.5
pointer w -1
settle 1
fact "and a notch back undoes it" "$(lyrics_menu 'd["offset"]')" 0
read -r mx my <<<"$(lyrics_menu '"%d %d" % tuple(d["rows"][""])')"
pointer m $((x + mx - 2)) $((y + my))
sleep 0.1
pointer m $((x + mx)) $((y + my))
sleep 0.5
fact "hover moves the highlight off the slider" "$(lyrics_menu 'repr(d["highlight"])')" "''"
# the info icon at the end of a row shows its timing, for Automatic also what was done, as a tooltip and doesn't pick the source
info_hover() { # a source's id, "" for Automatic
    read -r ix iy <<<"$(lyrics_menu '"%d %d" % tuple(d["infos"]["'"${1-sidecar}"'"]["at"])')"
    pointer m $((x + ix - 2)) $((y + iy))
    sleep 0.1
    pointer m $((x + ix)) $((y + iy))
    sleep 1.5
}
reply() { # MATCH-JSON: the daemon's reply with that automatic pick
    qs ipc -p "$W/tree" call headless lyricsReply '{"choices":[{"source":"sidecar","timing":"word"},{"source":"lrclib","name":"LRCLIB","timing":"line"},{"source":"lyricsplus","name":"LyricsPlus","timing":"syllable"},{"source":"netease","name":"NetEase","timing":"plain"}],"auto":'"$1"'}' >/dev/null
    settle 0.5 150
}
auto_info() { lyrics_menu 'd["infos"].get("", {}).get("'"${1:-text}"'", "").replace("\n", " / ")'; }
fact "the daemon's own answer for a lyrics file" "$(auto_info)" "Lyrics file / Word-synced / Not changed"
fact "and the file's own info" "$(lyrics_menu 'd["infos"]["sidecar"]["text"]')" "Word-synced"
reply null
fact "a source's info is only its timing" "$(lyrics_menu '[d["infos"][k]["text"] for k in ("sidecar", "lrclib", "lyricsplus", "netease")]')" "['Word-synced', 'Line-synced', 'Syllable-synced', 'Unsynced']"
fact "without an automatic pick: no info" "$(auto_info)" ""
while IFS='|' read -r pick want; do
    reply "$pick"
    fact "automatic: $want" "$(auto_info)" "$want"
done <<'P'
{}|
{"source":"lyricsplus"}|LyricsPlus
{"source":"lyricsplus","name":"LyricsPlus","timing":"word","match":"matched","seconds":0.42}|LyricsPlus / Word-synced / Moved +0.4 s to match the audio
{"source":"lyricsplus","name":"LyricsPlus","timing":"syllable","match":"matched","seconds":-1.5,"stretched":true,"with":["LRCLIB","NetEase"]}|LyricsPlus with LRCLIB, NetEase / Syllable-synced / Moved −1.5 s and stretched to match the audio
{"source":"lrclib","name":"LRCLIB","timing":"line","match":"matched","seconds":0,"stretched":true}|LRCLIB / Line-synced / Stretched to match the audio
{"source":"lrclib","name":"LRCLIB","timing":"line","match":"matched","seconds":0.02}|LRCLIB / Line-synced / Matches the audio, not changed
{"source":"lrclib","name":"LRCLIB","timing":"line","match":"unsure","seconds":0}|LRCLIB / Line-synced / Not changed, no sure match
{"source":"lrclib","name":"LRCLIB","timing":"plain","match":"other-version"}|LRCLIB / Unsynced / Lyrics of another version
{"source":"lrclib","name":"LRCLIB","timing":"line","match":"not-measured"}|LRCLIB / Line-synced / Not changed, not measured
{"source":"sidecar","name":"Sidecar file","timing":"word","match":"file"}|Lyrics file / Word-synced / Not changed
P
reply '{"source":"lyricsplus","name":"LyricsPlus","timing":"word","match":"matched","seconds":0.4}'
fact "a screen reader gets it as the row's description" "$(auto_info description)" "LyricsPlus, Word-synced, Moved +0.4 s to match the audio"
fact "the menu keeps its width" "$(lyrics_menu 'd["width"]')" "$width"
info_hover ""
fact "the pointer shows what was done, once" "$(lyrics_menu 'len(d["tips"])')" 1
cap lyrics-info-automatic
wtype -k End
settle 0.8 150
cap lyrics-info-keys-end
wtype -k Up
settle 0.8 150
fact "the keyboard shows the info of the row it is on" "$(lyrics_menu 'd["tips"]')" "['Syllable-synced']"
info_hover
fact "the pointer on an info icon right after a key shows that one" "$(lyrics_menu 'd["tips"]')" "['Word-synced']"
cap lyrics-info
click $((x + ix)) $((y + iy))
settle 0.5 150
# a click that picked the row would close the menu
fact "a click on the info icon keeps the menu" "$(lyrics_menu 'd["open"]')" True
click $((x + 40)) $((y + h / 2))
settle 1
fact "menu closed by a click outside" "$(lyrics_menu 'd["open"]')" False
fact "cli later" "$(dp lyrics offset +0.5)" "Lyrics timing +0.5 s"
fact "cli earlier" "$(dp lyrics offset -1)" "Lyrics timing -0.5 s"
fact "cli sets" "$(dp lyrics offset 2)" "Lyrics timing +2.0 s"
fact "cli reset" "$(dp lyrics offset 0)" "Lyrics timing reset"
pointer m $((x + w - 20)) $((y + h / 2))

# a drag that leaves the menu open
menu_click button
read -r px py <<<"$(at_value 0)"
read -r qx _ <<<"$(at_value 5)"
pointer m $((px - 2)) "$py"
sleep 0.1
pointer m "$px" "$py"
sleep 0.3
pointer d
sleep 0.2
for i in 1 2 3 4; do
    pointer m $((px + (qx - px) * i / 4)) "$py"
    sleep 0.03
done
sleep 0.5
pointer u
settle 1
fact "offset after a second drag" "$(lyrics_menu 'd["offset"]')" 5
# a change from the command line shows in the menu left open after a drag
dp lyrics offset 0 >/dev/null
sleep 1
fact "slider follows the cli after a drag" "$(lyrics_menu 'd["slider"]["value"]')" 0
read -r x y w h <<<"$(geometry '%d %d %d %d')"
click $((x + 40)) $((y + h / 2))
settle 0.5 150
pointer m $((x + w - 20)) $((y + h / 2))

# playing: the line change and a far seek, a few frames apart
dp seek 28.2 >/dev/null
dp toggle >/dev/null
SETTLE=0 cap playing-a
sleep 0.5
SETTLE=0 cap playing-b
sleep 0.3
SETTLE=0 cap playing-c
dp seek 90 >/dev/null
sleep 0.15
SETTLE=0 cap far-seek-mid
cap far-seek-end

# a line change moves the list as one: at every instant the rows keep their spacing (the verse lines are all one height)
dp seek 91 >/dev/null
sleep 1
for _ in $(seq 1 80); do
    qs ipc -p "$W/tree" call headless lyricsRows
done >"$W/out/rows.txt"
dp pause >/dev/null
read -r _ area_top _ <<<"$(qs ipc -p "$W/tree" call headless rect fullLyrics)"
python3 -I - "$W/out/rows.txt" "${area_top:-0}" >>"$W/out/facts.txt" <<'P'
import sys
# above the area an instrumental gap spaces the rows differently, and pooled rows linger on top of live ones
top = float(sys.argv[2])
samples = [sorted({round(y, 1) for y in map(float, line.split()[1:]) if y > top}) for line in open(sys.argv[1])]
spread = lambda rows: max(b - a for a, b in zip(rows, rows[1:])) - min(b - a for a, b in zip(rows, rows[1:]))
rest = samples[0]
moving = [s for s in samples if s != rest and s != samples[-1]]
worst = max(map(spread, moving), default=0)
print(f"{'ok  ' if moving and worst <= 2 else 'FAIL'} line change: {len(moving)} of {len(samples)} samples moving, spacing varied by {worst:.1f} px")
P

ui reduceMotion true
at 8.1 reduced-word-fill
at 25 reduced-gap-ring
dp toggle >/dev/null
sleep 2
dp pause >/dev/null
cap reduced-after-playing
ui reduceMotion false

# the same menu by keys
dp seek 33.5 >/dev/null
sleep 1.5
menu_click button
# off the menu, so only the keyboard moves the highlight
read -r x y w h <<<"$(geometry '%d %d %d %d')"
pointer m $((x + 40)) $((y + h / 2))
sleep 0.3
wtype -k Home
wtype -k Right
settle 1
fact "keys: Right steps later" "$(lyrics_menu 'd["offset"]')" 0.5
cap lyrics-menu-keys
wtype -k Up
settle 0.4 150
fact "Up leaves the slider" "$(lyrics_menu 'd["highlight"] != "timing"')" True
wtype -k Right
settle 0.5 150
fact "Right off the slider keeps the timing" "$(lyrics_menu 'd["offset"]')" 0.5
wtype -k Down
wtype -k Left
settle 1
fact "Left steps earlier" "$(lyrics_menu 'd["offset"]')" 0
wtype -k Left
settle 1
fact "Left below zero" "$(lyrics_menu 'd["offset"]')" -0.5
cap lyrics-menu-keys-earlier
info_hover
cap lyrics-info-keys
wtype -k Escape
settle 0.5 150
fact "Escape closes the menu" "$(lyrics_menu 'd["open"]')" False
dp lyrics offset 0 >/dev/null
pointer m $((x + w - 20)) $((y + h / 2))

ui lyricsDisplay wordSync false
at 9 no-word-sync
ui lyricsDisplay wordSync true

expand false
element lyrics bar
at 9 side-panel
read -r x y w h <<<"$(geometry '%d %d %d %d')"
pointer m $((x + w - 150)) $((y + h / 2))
sleep 0.1
pointer m $((x + w - 148)) $((y + h / 2))
sleep 0.3
pointer w 2
cap side-panel-follow

dp next >/dev/null
sleep 2
dp pause >/dev/null
cap side-panel-unsynced

dp next >/dev/null
sleep 2
dp pause >/dev/null
expand true
at 3 duet

# stopped, a click on the centred line moves the position there and starts nothing
dp seek 10.5 >/dev/null
dp stop >/dev/null
settle
before=$(rpc player.status '{}' | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["position"])')
read -r x y w h <<<"$(geometry '%d %d %d %d')"
read -r lx _ <<<"$(qs ipc -p "$W/tree" call headless rect fullLyrics)"
click $((x + lx + 60)) $((y + 551))
settle
after=$(rpc player.status '{}' | python3 -I -c 'import json, sys; d = json.load(sys.stdin)["result"]; print(d["position"], d["state"])')
cap lyric-click-stopped
fact "stopped: a lyric line click keeps the player stopped" "${after#* }" stopped
fact "stopped: a lyric line click moves the position" "$([ "${after% *}" != "$before" ] && echo moved || echo "stayed at $before")" moved

dp play "$overlap" >/dev/null
sleep 2
dp pause >/dev/null
settle 2
sung() { # a python expression over the lyricsSung JSON as d
    python3 -I -c 'import json, sys; d = json.loads(sys.argv[2]); print(eval(sys.argv[1]))' "$1" "$(qs ipc -p "$W/tree" call headless lyricsSung)"
}
# time, lines lit together, then a line that is done by then
together() {
    at "$1" "$2"
    fact "lit together at $1" "$(sung '" + ".join(d["sung"])')" "$3"
    fact "full size at $1" "$(sung 'all(d["parts"][t][0] == 1 for t in d["sung"])')" True
    [ -z "${4:-}" ] || fact "done line shrunk at $1" "$(sung 'd["parts"]["'"$4"'"][0]')" 0.8
}
together 21.8 duet-overlap "Where do we go + Where now"
together 22.9 duet-one-ended "Where do we go" "Where now"
together 25.5 duet-second-overlap "Sweet child + Of mine" "Where to go"
together 36.5 long-over-short "Hold this one long note across the sea + Short three" "Short two"
together 37.8 long-after-short "Hold this one long note across the sea" "Short three"
together 51 no-end "After it" "No end given"

# the same in playback, where lines move in before they start
went_down() { # SAMPLES: "down" when the lyrics scrolled and never back up
    python3 -I -c 'import json, sys
y = json.load(open(sys.argv[1]))
back = min((b - a for a, b in zip(y, y[1:])), default=0)
print("down" if len(y) > 10 and y[-1] > y[0] + 20 and back > -0.5 else f"{len(y)} positions, {back:.1f} px back")' "$1"
}
dp seek 19.5 >/dev/null
sleep 1
ui trackScroll true
dp toggle >/dev/null
for _ in $(seq 1 90); do
    sung '" + ".join(d["sung"])'
    sleep 0.05
done | uniq >"$W/out/sung.txt"
dp pause >/dev/null
ui trackScroll false
ask lyricsScroll >"$W/out/overlap-scroll.json"
fact "two voices scroll the lyrics only down" "$(went_down "$W/out/overlap-scroll.json")" down
# a long line that is sung on alone under short ones: the view stays below them, also after the width wrapped it anew
dp seek 29 >/dev/null
sleep 1
ui trackScroll true
dp toggle >/dev/null
sleep 10
dp pause >/dev/null
ui trackScroll false
ask lyricsScroll >"$W/out/long-scroll.json"
fact "a long line under short ones too" "$(went_down "$W/out/long-scroll.json")" down
cap long-over-short-played
place=$(ask lyricsPlace)
hyprctl dispatch 'hl.dsp.window.resize({x=1100,y=1000})' >/dev/null
settle 2
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
settle 2
fact "a resize leaves the view on its lines" "$(ask lyricsPlace)" "$place"
fact "lit lines while playing" "$(sed -n '/^Where do we go$/,$p' "$W/out/sung.txt" | head -7 | paste -sd'|')" \
    "Where do we go|Where do we go + Where now|Where do we go|Where to go|Where to go + Sweet child|Sweet child + Of mine|Sweet child"

ui reduceMotion true
together 21.8 reduced-duet-overlap "Where do we go + Where now"
ui reduceMotion false

# opened late in the song or given other lyrics, the view is on the current line without help
dp play "$long" >/dev/null
sleep 2
dp pause >/dev/null
on_line() { ask lyricsOff | awk '{ exit !($1 == "true" && $3 != "none" && $3 >= -4 && $3 <= 4) }'; }
stays_on_line() { # NAME: gets to its line within 3 s and is still there a moment later
    for _ in $(seq 1 30); do
        on_line && break
        sleep 0.1
    done
    sleep 0.3
    fact "$1" "$(on_line && echo "on its line" || ask lyricsOff)" "on its line"
}
for t in 100 40 85 60 110 70; do
    expand false
    dp seek "$t" >/dev/null
    expand true
    stays_on_line "reopened at $t"
done
expand false
dp seek 100 >/dev/null
qs ipc -p "$W/tree" call headless trackLyrics true >/dev/null
expand true
sleep 1
qs ipc -p "$W/tree" call headless trackLyrics false >/dev/null
fact "reopened, no frame shows other lines first" "$(qs ipc -p "$W/tree" call headless lyricsTrack |
    python3 -I -c 'import json, sys; s = [x for x in json.load(sys.stdin) if x["drawn"] > 0]; print("none" if s and all(x["row"] == x["centre"] for x in s) else [(x["centre"], x["row"]) for x in s[:8]])')" none
dp seek 80 >/dev/null
for lyrics in long short long; do
    ui lyricsEvent "$(cat "$W/$lyrics.json")"
    stays_on_line "other lyrics: $lyrics"
done
cap other-lyrics
dp play "$overlap" >/dev/null
sleep 2
dp pause >/dev/null

# a short side panel: two wrapped lines don't both fit, the newer one stays whole
newer="A second long line that wraps over several rows as well, sung over it by the second singer at the same time"
older="A first long line that wraps over several rows of a narrow and short side panel, sung slowly by the first singer of the two"
expand false
# the panel is still open from before, and the element would close it
[ "$(sung '"sung" in d')" = True ] || element lyrics bar
ui lyricsDisplay textSize l
# as wide as before, so the panel stays beside the page
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=500})' >/dev/null
sleep 1
at 63 short-panel-overlap
fact "both lit in the short panel" "$(sung 'len(d["sung"])')" 2
fact "newest line whole in the short panel" "$(sung 'd["parts"]["'"$newer"'"][1]')" True
fact "the two don't fit" "$(sung 'd["parts"]["'"$older"'"][1]')" False
! grep -q FAIL "$W/out/facts.txt"
