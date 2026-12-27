# headless-timeout: 720
# The karaoke view: a duet's lanes and sides, the line sung together, voices whose lines overlap and the line each lane
# keeps until it has been sung, one voice whose lines overlap, no line shrinking while it is sung or going back down in
# any frame, the steady light, the current line and its fill against the position, word timings, lines
# without them, breaks and a right-to-left line; Escape, focus and Tab, Space, the button's reason on tracks without synced
# lyrics, a track change to one, the smallest and the largest window, right to left, light and dark contrast, reduced
# motion, lyrics off, and no frames while paused. Also: a seek forward keeps the line left behind filled, rows don't move
# into place when the view opens or lyrics arrive, the background fades with a new cover, closing the full view from
# karaoke shows no frame of the player, "Next" follows repeat, lyrics of only notes say so, and a line without word timing
# begins its color fade before it starts. When karaoke closes, the lyrics beside the player are on their line at once, near
# or far, or stay where they were scrolled to; a seek still scrolls them, and a sung line dims in a
# fade.
source "$(dirname "$SCENARIO")/lyricsfixture.sh"
failed=0
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
    else
        echo "FAIL $1: wanted '$3', got '$2'" | tee -a "$W/out/facts.txt"
        failed=1
    fi
}
overlap="$music/Lyric Test/Overlap"
mkdir -p "$overlap"
# one voice: lines that begin before the one before them ends, then lines back to back
ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 120 -metadata title="Overlap Track" -metadata artist="Lyric Test" \
    -metadata album="Overlap" "$overlap/1.flac"
cat >"$overlap/1.ttml" <<'T'
<tt xmlns="http://www.w3.org/ns/ttml"><body><div>
<p begin="1" end="5"><span begin="1" end="3">Hold the first line </span><span begin="3" end="5">to its last word</span></p>
<p begin="4" end="8"><span begin="4" end="6">The second comes in </span><span begin="6" end="8">while it still sounds</span></p>
<p begin="7" end="10"><span begin="7" end="8.5">And the third </span><span begin="8.5" end="10">over the second</span></p>
<p begin="10" end="12"><span begin="10" end="11">Now they go </span><span begin="11" end="12">back to back</span></p>
<p begin="12" end="14"><span begin="12" end="13">One line ends </span><span begin="13" end="14">as the next begins</span></p>
<p begin="14" end="16"><span begin="14" end="15">And one more </span><span begin="15" end="16">after that</span></p>
<p begin="16" end="19"><span begin="16" end="17">The last </span><span begin="17" end="19">of them</span></p>
</div></body></tt>
T
json() { python3 -I -c "import json, sys; d = json.load(sys.stdin); d = d.get('result', d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))" "$1"; }
# a python expression over the view's state as d; r(ROLE) is the line with that role, r(ROLE, SIDE) the one of the lane at
# SIDE (-1 start, 1 end, 0 sung together); a duet's two lanes have a line each at one role
kar() {
    python3 -I -c '
import json, sys
d = json.loads(sys.argv[2])
rows = {}
for row in d.get("rows", []):
    rows.setdefault(row["role"], row)
def r(role, lane=None):
    return next((row for row in d.get("rows", []) if row["role"] == role and (lane is None or row["side"] == lane)), None)
def side(role, lane=None):
    box = r(role, lane)["box"]
    a, b = box[0] - d["area"][0], d["area"][0] + d["area"][2] - box[0] - box[2]
    return "centre" if abs(a - b) <= 4 else "left" if a < b else "right"
def inside():
    placed = [row for row in d["rows"] if row["box"]]
    x, y, w, h = d["area"]
    fits = all(b[0] >= x - 1 and b[1] >= y - 1 and b[0] + b[2] <= x + w + 1 and b[1] + b[3] <= y + h + 1 for b in (row["box"] for row in placed))
    boxes = [row["box"] for row in placed]
    over = lambda a, b: a[0] < b[0] + b[2] - 1 and b[0] < a[0] + a[2] - 1 and a[1] < b[1] + b[3] - 1 and b[1] < a[1] + a[3] - 1
    return fits and not any(over(a, b) for i, a in enumerate(boxes) for b in boxes[i + 1:])
print(eval(sys.argv[1]))' "$1" "$(ask karaokeState)"
}
geometry() {
    hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music")
print("%d,%d %dx%d" % (*c["at"], *c["size"]))'
}
cap() { grim -g "$(geometry)" "$W/out/$1.png"; }
size() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle
}
at() {
    dp seek "$1" >/dev/null
    settle 1.5
}
state() { ask "$1" | tr -d '\n'; }
focus() { ask focusObject | tr -d '\n'; }
button_on() { [ "$(ask rect viewKaraoke | cut -d' ' -f5)" = "$1" ]; }
shown() { if [ -n "$(ask rect "$1")" ]; then echo yes; else echo no; fi; }
song() { # NUMBER: that fixture track, paused
    dp play "$dir/$1.flac" >/dev/null
    sleep 1.5
    dp pause >/dev/null
    settle
}
covering() { [ "$(kar 'd.get("covers")')" = True ]; }
karaoke_lines() { [ "$(kar 'd.get("ready")')" = True ]; }

library=$(dp ipc libraries.list | json 'd[0]["id"]')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
sleep 5
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
look dark
size 1440 900
song 3
expand true
wait_until "the karaoke button" 15 button_on true

expect "the full view's seekbar keeps the user's wavy style" "$(ask objectProp mediaSeekbar wavy | tr -d '\n')" true
# 1. Opening by pointer and by key, focus in and back, Tab, Space, Escape in order
clickrect viewKaraoke
wait_until "the karaoke view" 10 covering
expect "the focus moves in" "$(focus)" karaokeClose
expect "opened by pointer: Space plays" "$(wtype -k space; sleep 0.8; dp ipc player.status | json 'd["state"]')" playing
wtype -k space
settle
expect "the player's title behind it is gone" "$(shown fullTitle)" no
wtype -k Escape
settle
expect "Escape closes karaoke only" "$(kar 'd') $(state nowPlaying)" "{} true"
expect "the focus returns" "$(focus)" viewKaraoke
wtype -k Tab
wtype -M shift -k Tab -m shift
wtype -k Return
wait_until "the karaoke view by key" 10 covering
settle
expect "opened by key: the play button has the focus" "$(focus)" playPause
wtype -k space
sleep 0.8
expect "and Space plays" "$(dp ipc player.status | json 'd["state"]')" playing
wtype -k space
settle
order=
for _ in $(seq 1 14); do
    wtype -k Tab
    f=$(focus)
    order="$order $f/$(ask focusName | tr -d '\n')"
    case $f in view* | full*) expect "Tab stays out of the player behind" "$f" "a control of the karaoke view" ;; esac
done
echo "Tab order:$order" >>"$W/out/facts.txt"
expect "Tab goes round karaoke's own controls" "$([[ $order == *playPause* && $order == *karaokeClose* && $order != *"Close now playing"* && $order != *viewMore* ]] && echo yes)" yes
# Tab went on into the window's search field, where Escape first leaves the field
ui karaoke false
settle
wait_until "the karaoke button" 15 button_on true
clickrect viewKaraoke
wait_until "the karaoke view again" 10 covering
wtype -k Escape
settle
wtype -k Escape
settle
expect "Escape again closes the full view" "$(state nowPlaying)" false
expand true
expect "it doesn't open by itself" "$(kar 'd')" "{}"
ui karaoke true
wait_until "the karaoke view" 10 covering
expand false
expand true
expect "closing the full view closed it" "$(kar 'd')" "{}"
expect "the open full view holds the lyrics once" "$(state lyricsWatchers)" 1
expand false
expect "closed, nothing holds the lyrics" "$(state lyricsWatchers)" 0
expand true
wait_until "the karaoke button" 15 button_on true
ui karaoke true
wait_until "the karaoke view" 10 covering

# 2. The duet: lanes, fill, the line sung together, two at once
expect "the voices" "$(kar 'd["voices"]')" "['First singer', 'Second singer']"
at 2
expect "voice 1 sings on the left, voice 2's first line is next on the right" "$(kar 'r(0)["t"], side(0), d["singing"], r(1, 1)["text"], side(1, 1)')" "(1, 'left', {'start': 0, 'end': -1}, 'Second answers', 'right')"
expect "the first line has none before it" "$(kar 'sorted(rows)')" "[0, 1, 2]"
expect "unsung words wait" "$(kar '0.05 < r(0)["fill"] < 0.6')" True
expect "a marker stands at the current position" "$(kar 'abs(r(0)["markers"][0] - r(0)["fill"]) < 0.02, r(1)["markers"]')" "(True, [])"
cap duet-start
at 7.5
expect "both lanes hold their line while the other voice sings" "$(kar 'r(0, -1)["t"], r(0, 1)["t"], d["singing"]')" "(1, 5, {'start': -1, 'end': 1})"
expect "each lane has its next line below" "$(kar 'r(1, -1)["t"], side(1, -1), r(2)["t"], side(2)')" "(9, 'left', 13, 'centre')"
cap duet-answer
first=$(kar 'r(0, 1)["fill"]')
at 8.4
expect "the fill follows the position" "$(kar "r(0, 1)['fill'] > $first")" True
at 15
expect "sung together" "$(kar 'side(0), d["singing"]') $(shown karaokeMark)" "('centre', {'start': 0, 'end': 1}) yes"
cap duet-together
at 20.5
expect "two voices at once, a line each" "$(kar 'd["singing"], r(0, -1)["t"], r(0, 1)["t"]')" "({'start': 0, 'end': 1}, 20, 17)"
cap duet-overlap
expect "nothing overlaps" "$(kar 'inside()')" True
at 90
expect "after the last line the light stays with the last voice" "$(kar 'd["singing"], len([x for x in d["rows"] if x["role"] == 0])')" "({'start': 0, 'end': -1}, 2)"

# A break after a line sung together, with one voice alone before it: the second voice's lane has no line of its own, and
# the rows hold still while the break plays
at 44
expect "the lines of a voice that sings again after a long break stay hidden until it" "$(kar 'any(row["side"] == 1 for row in d["rows"]), r(0, -1)["t"]')" "(False, 43.5)"
at 50
expect "the break shows both lanes' next lines on their own levels" "$(kar 'r(0)["kind"], r(1, 1)["t"], r(1, -1)["t"], r(2, 1)["t"]')" "('break', 60, 63.5, 62.4)"
cap duet-break
ui karaokeGlideReset
dp resume >/dev/null
sleep 3
dp pause >/dev/null
expect "the rows hold still through the break" "$(ask karaokePlaced | tr -d '\n') $(ask karaokeGlided | tr -d '\n')" "0 false"


# 2b. Voices whose lines run into each other, as in a real duet: a lane moves on only when its voice's line has been sung
# or the voice's next line starts
at 25
expect "a break holds both lanes, each shows its first line next" "$(kar 'r(0)["kind"], r(1, -1)["t"], r(1, 1)["t"]')" "('break', 30, 31.4)"
expect "the light stays through the break" "$(kar 'd["singing"]') $(ask objectProp karaokeStart opacity | tr -d '\n')" "{'start': 0, 'end': -1} 1"
at 30.2
expect "the lane of the voice that hasn't begun is empty" "$(kar 'r(0, -1)["t"], r(0, 1), r(1, 1)["t"]')" "(30, None, 31.4)"
at 32
expect "both lanes sing, side by side" "$(kar 'r(0, -1)["t"], side(0, -1), r(0, 1)["t"], side(0, 1), d["singing"], inside()')" "(30, 'left', 31.4, 'right', {'start': 0, 'end': 1}, True)"
cap lanes-both
at 33
expect "a line stays until it has been sung to the end" "$(kar 'r(0, -1)["t"], r(0, 1)["t"], r(0, -1)["fill"] > 0.85')" "(30, 33.2, True)"
at 34.5
expect "the other voice's next line starting doesn't move a lane on" "$(kar 'r(0, -1)["t"], r(0, 1)["t"], 0.5 < r(0, 1)["fill"] < 1')" "(34.3, 33.2, True)"
cap lanes-overlap
at 35.5
expect "a lane moves on when its voice's next line starts" "$(kar 'r(0, -1)["t"], r(0, 1)["t"], d["singing"], inside()')" "(34.3, 35.1, {'start': 0, 'end': 1}, True)"

# 2c. In playback a line being sung is at full size and in full view in every frame, and no line ever goes back down
sings() { # NAME FROM SECONDS START:END... of the lines
    local name=$1 start=$2 secs=$3 from
    shift 3
    at "$start"
    ui trackKaraoke true
    dp resume >/dev/null
    sleep "$secs"
    dp pause >/dev/null
    ui trackKaraoke false
    for from in $(seq 0 300 1500); do ask karaokeTrack "$from" 300; done >"$W/out/$name.json"
    expect "$name: lines hold while sung and only move up" "$(python3 -I - "$W/out/$name.json" "$start" "$@" <<'P'
import json, sys
samples = [json.loads(line) for line in open(sys.argv[1]) if line.strip()]
# playback resumes a little before the point asked for, while the lines still settle from the jump there
start = float(sys.argv[2])
while samples and samples[0]["at"] < start or len(samples) > 1 and samples[1]["at"] < start:
    samples.pop(0)
ends = dict(map(float, a.split(":")) for a in sys.argv[3:])
faults, was, changes = [], {}, set()
for s in samples:
    rows = {r[0]: r[1:] for r in s["rows"]}
    for t, end in ends.items():
        # a frame shows a moment of the clock a little before it is presented
        if t + 0.1 <= s["at"] < end - 0.05:
            # the light may come a few dropped frames late
            if t not in rows or rows[t][1] < 0.98 or rows[t][2] < 0.999 or not rows[t][3] and s["at"] > t + 0.25:
                faults.append((round(s["at"], 2), t, rows.get(t)))
    faults += [(round(s["at"], 2), t, "moved down") for t, r in rows.items() if t in was and r[0] > was[t][0] + 0.5]
    changes |= {t for t, r in rows.items() if t in was and r[0] < was[t][0] - 0.5}
    was = rows
print("ok" if len(samples) > 60 and changes and not faults else (len(samples), faults[:4]))
P
)" ok
}
sings duet-sings 29.8 8 30:33.2 31.4:32.8 33.2:35 34.3:37.1 35.1:36.7
song 1
dp play "$overlap/1.flac" >/dev/null
sleep 1.5
dp pause >/dev/null
wait_until "the overlapping lines" 15 karaoke_lines
at 4.5
expect "one voice: the line still sung goes on above the next, both lit at full size" "$(kar '[(r["t"], r["lit"], r["scale"]) for r in d["rows"] if r["role"] <= 0], r(1)["scale"], r(1)["lit"], r(2)["scale"]')" "([(1, True, 1), (4, True, 1)], 1, False, 0.6)"
cap overlap
at 11.9
expect "a line that ends where the next starts is current to its last word" "$(kar 'r(0)["t"], r(-1)["scale"], r(-1)["lit"]')" "(10, 1, False)"
sings overlap-sings 0.8 15.5 1:5 4:8 7:10 10:12 12:14 14:16
song 3
wait_until "the duet" 15 karaoke_lines

# 3. Contrast in both themes
contrast() { # NAME: sung words, words to be sung, lines to come and lines gone by
    kar '"%.2f %.2f %.2f %.2f" % tuple(d["contrast"].values())' | sed "s/^/$1 sung, ready, waiting, past: /" >>"$W/out/contrast.txt"
    expect "$1: each kind of text reaches its contrast" "$(kar "d['contrast']['sung'] >= 4.5 and d['contrast']['ready'] >= 10 and d['contrast']['waiting'] >= 7 and d['contrast']['past'] >= 3")" True
}
for mode in dark light; do
    look "$mode"
    at 8
    contrast "duet, $mode"
    cap "duet-$mode"
done
look dark

# 4. The smallest and the largest window
for shape in "640 480" "760 600" "1920 1080" "2560 1400"; do
    read -r w h <<<"$shape"
    size "$w" "$h"
    for t in 8 15 18 32 34.5; do
        at "$t"
        expect "$w x $h at $t s: the lines fit over the controls" "$(kar 'inside() and 0 in rows and 1 in rows')" True
        ask karaokeState >"$W/out/state-$w-$t.json"
    done
    cap "size-$w"
    at 32
    cap "lanes-$w"
done
size 1440 900

# 5. Right to left: the sides change, the transport doesn't
ui pref language '"ar"'
settle 2
at 2
expect "rtl: voice 1 is on the right, voice 2 on the left" "$(kar 'side(0), side(1, 1)')" "('right', 'left')"
at 32
expect "rtl: the lanes change sides" "$(kar 'side(0, -1), side(0, 1), inside()')" "('right', 'left', True)"
cap rtl
ui pref language '"en"'
settle 2

# 6. One voice: words, a line without word timings, a right-to-left line, breaks
song 1
wait_until "the lyrics" 15 karaoke_lines
at 3
expect "the intro shows the break and what comes next" "$(kar 'r(0)["kind"], r(1)["t"]')" "('break', 7)"
cap intro
at 8.1
expect "one voice: centred, no legend" "$(kar 'side(0), side(1), d["voices"]') $(shown karaokeLegend)" "('centre', 'centre', []) no"
cap one-voice
contrast "one voice, dark"
look light
contrast "one voice, light"
cap one-voice-light
look dark
at 15.2
expect "a line without word timings is centred" "$(kar 'r(0)["t"], side(0)')" "(15, 'centre')"
expect "a line without word timing is sampled before its start, for the color fade" "$(kar 'any(14.8 < t < 15 for t in d["cues"]), r(0)["sungAmount"]')" "(True, 1)"
cap line-timed
at 13.5
ui karaokeWatchFade 15
dp resume >/dev/null
sleep 2.2
dp pause >/dev/null
settle
faded=$(ask karaokeFadedAt | tr -d '\n')
expect "its fade begins before it starts ($faded)" "$(python3 -I -c 'import sys; print(14.9 < float(sys.argv[1]) < 15)' "$faded")" True
at 19
expect "right to left, the marker runs from the right" "$(kar 'len(r(0)["markers"]) == 1 and abs(1 - r(0)["markers"][0] - r(0)["fill"]) < 0.02')" True
cap rtl-line
at 25
expect "a long break shows the next line" "$(kar 'r(0)["kind"], r(1)["t"]')" "('break', 29)"
expect "one voice: the light stays on through the break" "$(ask objectProp karaokeStart opacity | tr -d '\n') $(kar 'd["singing"]["start"]')" "1 0"
cap break

# 7. Playing: the line and the fill keep up, and a pause stops the frames
at 7.2
dp resume >/dev/null
sleep 2
dp pause >/dev/null
settle
expect "playback moved the fill" "$(kar 'r(0)["t"] == 7 and r(0)["fill"] > 0.2 or r(0)["t"] > 7')" True
expect "paused, nothing is drawn" "$(ask karaokeState >/dev/null; idleframes 1000)" 0

# inside a word of four seconds, where only the running clock moves the fill
song 3
wait_until "the duet" 15 karaoke_lines
at 9.5
dp resume >/dev/null
sleep 0.5
first=$(kar 'r(0, -1)["fill"]')
sleep 0.2
expect "the fill runs inside a word" "$(kar "r(0, -1)['t'] == 9 and $first < r(0, -1)['fill'] < 1")" True
expect "karaoke's seekbar is never wavy" "$(ask objectProp mediaSeekbar wavy | tr -d '\n')" false
cap karaoke-playing
dp pause >/dev/null
settle

# 8. Tracks without synced lyrics: the open view stays and says so, and recovers. The sandbox is offline, so a missing lookup reads as unavailable
dp play "$dir" >/dev/null
sleep 1
dp pause >/dev/null
settle
at 8
dp next >/dev/null
sleep 2
dp pause >/dev/null
settle
expect "unsynced: the view stays and says so" "$(kar 'd["covers"], d["ready"], d["message"]')" "(True, False, 'No synced lyrics')"
cap unsynced
dp next >/dev/null
sleep 2
dp pause >/dev/null
settle
expect "it recovers on the next track with lyrics" "$(kar 'd["ready"], len(d["voices"])')" "(True, 2)"
# the next track has a cover of its own: the background changes colour on the way, it doesn't snap
ui pref artColorMode '"nowPlaying"'
settle 2
before=$(kar 'd["background"][0]')
dp next >/dev/null
seen=
for _ in $(seq 1 12); do seen="$seen $(kar 'd["background"][0]')"; done
echo "background colours across the track change: $before |$seen" >>"$W/out/facts.txt"
expect "the background fades to the new cover's colours" "$([ "$(printf '%s\n' "$before" $seen | sort -u | wc -l)" -ge 3 ] && echo yes)" yes
dp pause >/dev/null
ui pref artColorMode '"off"'
settle
expect "without lyrics" "$(kar 'd["ready"], d["message"]')" "(False, 'Lyrics unavailable')"
wtype -k Escape
settle
expect "the button is off" "$(ask rect viewKaraoke | cut -d' ' -f5)" false
expect "its reason is in the header" "$(ask objectText karaokeNote | tr -d '\n')" "Lyrics unavailable"
cap reason
size 640 480
cap reason-narrow
size 1440 900

# 8b. A seek forward leaves the line it left behind full, rows don't move into place as the view opens or lyrics arrive,
# "Next" follows repeat at the queue's end, and lyrics of only notes are called by name
kar_is() { [ "$(kar "$1")" = True ]; }
song 3
wait_until "the karaoke button" 15 button_on true
ui karaoke true
wait_until "the karaoke view" 10 covering
at 8
dp seek 15.5 >/dev/null
wait_until "the seek" 10 kar_is 'r(0) is not None and r(0)["t"] == 13'
expect "after a seek forward the line left behind keeps its fill" "$(kar 'r(-1, 1)["t"], r(-1, 1)["fill"] >= 0.99')" "(5, True)"
ui karaoke false
settle
ui karaokeGlideReset
ui karaoke true
wait_until "the karaoke view" 10 covering
settle
expect "rows don't move into place as the view opens" "$(ask karaokeGlided | tr -d '\n')" false
ui karaokeGlideReset
dp play "$dir/1.flac" >/dev/null
sleep 2
expect "or as other lyrics arrive" "$(ask karaokeGlided | tr -d '\n')" false
dp pause >/dev/null
settle
dp play "$dir" >/dev/null
sleep 1
dp pause >/dev/null
for _ in 2 3 4 5; do
    dp next >/dev/null
    sleep 1.2
    dp pause >/dev/null
done
settle
expect "lyrics of only notes: the open view says so" "$(kar 'd["covers"], d["ready"], d["message"]')" "(True, False, 'No synced lyrics')"
cap notes-only
rpc player.repeat '{"mode":"one"}' >/dev/null
settle
expect "repeat one has no next track although more follow" "$(shown karaokeNextTrack)" no
rpc player.repeat '{"mode":"off"}' >/dev/null
dp play "$dir/5.flac" >/dev/null
rpc queue.clear '{"keepCurrent":true}' >/dev/null
sleep 1
dp pause >/dev/null
settle
expect "at the queue's end Next is hidden" "$(shown karaokeNextTrack)" no
rpc player.repeat '{"mode":"all"}' >/dev/null
settle
expect "repeat all wraps to the first track" "$(shown karaokeNextTrack)" yes
cap next-wraps
rpc player.repeat '{"mode":"off"}' >/dev/null
for keys in "F" "Alt+Left"; do
    song 3
    expand true
    ui karaoke true
    wait_until "the karaoke view" 10 covering
    if [ "$keys" = F ]; then wtype -k f; else wtype -M alt -k Left -m alt; fi
    flashes=0
    for _ in $(seq 1 10); do
        covered=$(kar 'd.get("covers") is True')
        [ "$covered" = False ] && [ "$(shown fullTitle)" = yes ] && flashes=$((flashes + 1))
    done
    expect "$keys closes the full view from karaoke without a frame of the player" "$flashes" 0
    wait_until "the full view to close" 10 ask_is false nowPlaying
done
expand true

# 8c. Karaoke closes over the lyrics beside the player after the song moved on
track() { # NAME CMD...: records the lyrics' frames while CMD runs
    local name=$1
    shift
    ui trackLyrics true
    "$@"
    settle 2.5
    ui trackLyrics false
    ask lyricsTrack >"$W/out/$name.json"
}
frames_of() { python3 -I -c 'import json, sys; s = json.load(open(sys.argv[1])); print(eval(sys.argv[2]))' "$W/out/$1.json" "$2"; }
# the first frame may still be the one from before
steady='len(s) > 2 and all(f["row"] == f["centre"] == s[-1]["row"] and abs(f["offset"]) <= 4 and f["changing"] == 0 for f in s[1:])'
beside() { # open karaoke over the lyrics, let the song move on to $1
    ui karaoke true
    wait_until "the karaoke view" 10 covering
    dp seek "$1" >/dev/null
    settle
}
song 1
ui act pane lyrics
wait_until "the karaoke button" 15 button_on true
for to in 42 98; do
    at 38
    was=$(ask lyricsPlace | cut -d' ' -f1)
    beside "$to"
    track "beside-$to" ui karaoke false
    cap "beside-$to"
    expect "karaoke closed at $to s: the lyrics beside the player moved on" "$([ "$(ask lyricsPlace | cut -d' ' -f1)" -gt "$was" ] && echo yes)" yes
    expect "and are on their line at once, with no line fading" "$(frames_of "beside-$to" "$steady")" True
done
at 38
track beside-seek dp seek 98
expect "a seek with them in view still scrolls" "$(frames_of beside-seek 'len({round(f["offset"] or 0) for f in s}) > 5 and s[-1]["row"] == s[-1]["centre"]')" True
at 40.5
was=$(ask lyricsPlace | cut -d' ' -f1)
play_on() {
    dp resume >/dev/null
    sleep 3
    dp pause >/dev/null
}
track beside-dims play_on
expect "a line without word timing dims in a fade once the next one is sung" "$(frames_of beside-dims "len({f['colors'][$was] for f in s}) > 5 and s[-1]['centre'] == $was + 1")" True
at 38
read -r x y w h _ < <(ask rect fullLyrics)
read -r wx wy < <(winat)
pointer m "$((wx + x + w / 2))" "$((wy + y + h / 2))"
sleep 0.2
pointer w 6
settle
kept=$(ask lyricsPlace | cut -d' ' -f2-)
beside 98
ui karaoke false
settle 2
expect "lyrics scrolled away from their line stay there" "$(ask lyricsPlace | cut -d' ' -f2-)" "$kept"
ui act pane ""

# 9. Without animations: the focus still goes in and back
song 3
wait_until "the karaoke button" 15 button_on true
ui reduceMotion true
clickrect viewKaraoke
settle
expect "reduced motion: the focus moves in" "$(focus)" karaokeClose
at 2
cap reduced
wtype -k Escape
settle
expect "reduced motion: the focus returns" "$(focus)" viewKaraoke
ui reduceMotion false

# 10. Lyrics turned off: no button, and an open view closes
ui karaoke true
wait_until "the karaoke view" 10 covering
rpc settings.set '{"lyrics":false}' >/dev/null
settle 2
expect "lyrics off closes the view and drops the button" "$(kar 'd') $(shown viewKaraoke)" "{} no"
cap lyrics-off
[ "$failed" = 0 ]
