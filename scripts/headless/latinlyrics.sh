# headless-timeout: 600
# Lyrics stored inside music files and their reading in Latin letters: timed and plain tags, long Russian, Korean,
# Chinese and Greek lines with the reading below them, a right-to-left line without one, the switch in Settings and in the
# lyrics menu, the current line staying where it is as the reading comes and goes, in the full view, the side panel and
# karaoke, a narrow window and a right-to-left layout. A word-timed lyrics file keeps its word fill above the reading.
music=$W/music
dir="$music/Lyric Test/Scripts"
mkdir -p "$dir"
track() { # NUMBER TITLE [ffmpeg metadata options]
    local n=$1 title=$2
    shift 2
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 120 -metadata title="$title" -metadata artist="Lyric Test" \
        -metadata album="Scripts" -metadata track="$n" "$@" "$dir/$n.flac"
}
timed='[00:01.00]Я тебя люблю, и эта строка такая длинная, что ей приходится переноситься на вторую строку экрана
[00:05.00]안녕하세요 사랑해 같이 먹어요, 우리는 오늘 밤 아주 오랫동안 함께 노래를 부를 거예요
[00:09.00]我爱你中国，长长的音乐在银行门口重新响起，我们一直唱到天亮
[00:13.00]Καλημέρα ουρανέ, ευχαριστώ για το τραγούδι που μου έμαθες αύριο το πρωί
[00:17.00]שלום עולם כאן שרים לילה ארוך מאוד עד הבוקר הבא
[00:21.00]A plain English line after all of them
[00:25.00]Привет
[00:40.00]Пока'
track 1 "Embedded Timed" -metadata LYRICS="$timed"
track 2 "Embedded Plain" -metadata UNSYNCEDLYRICS=$'Я тебя люблю\nשלום עולם\n안녕하세요\nJust English'
track 3 "Word Timed"
cat >"$dir/3.ttml" <<'T'
<tt xmlns="http://www.w3.org/ns/ttml"><body><div>
<p begin="1" end="9"><span begin="1" end="3">Я тебя </span><span begin="3" end="5">люблю </span><span begin="5" end="9">очень сильно</span></p>
<p begin="9" end="14"><span begin="9" end="11">Привет </span><span begin="11" end="14">мир</span></p>
</div></body></tt>
T

failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else
        fact "FAIL $1: wanted '$3', got '$2'"
        failed=1
    fi
}
json() { python3 -I -c "import json, sys; d = json.load(sys.stdin); d = d.get('result', d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))" "$1"; }
geometry() {
    hyprctl -j clients | python3 -I -c '
import json, sys
c = next(c for c in json.load(sys.stdin) if c["title"] == "Dux Music")
print("%d,%d %dx%d" % (*c["at"], *c["size"]))'
}
cap() {
    settle
    grim -g "$(geometry)" "$W/out/$1.png"
}
size() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle
}
menu() { # a python expression over the lyricsMenu JSON as d
    python3 -I -c 'import json, sys; d = json.loads(sys.argv[2]); print(eval(sys.argv[1]))' "$1" "$(ask lyricsMenu)"
}
menu_click() { # a menu row by id, or the menu button
    local x y at
    IFS=', ' read -r x y _ <<<"$(geometry)"
    if [ "$1" = button ]; then at=$(menu '"%d %d" % tuple(d["button"])'); else at=$(menu '"%d %d" % tuple(d["rows"]["'"$1"'"])'); fi
    read -r mx my <<<"$at"
    click $((x + mx)) $((y + my))
    settle 1
}
song() { # NUMBER SECONDS: that track, paused there
    dp play "$dir/$1.flac" >/dev/null
    sleep 1.5
    dp pause >/dev/null
    dp seek "$2" >/dev/null
    settle 1.5
}
# the current line's row and the row in the middle of the list, and how far that is off it
place() { ask lyricsPlace | awk '{ print $1, $2, ($3 < 0 ? -$3 : $3) <= 2 ? "centred" : $3 }'; }

library=$(dp ipc libraries.list | json 'd[0]["id"]')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
sleep 5
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null
look dark
song 1 6
expand true
element lyrics view
settle 2

lyrics() { rpc lyrics.get "{\"library\":\"$library\",\"id\":\"$(dp ipc player.status | json 'd["track"]["id"]')\"}" | json "$1"; }
expect "the file's own lyrics show" "$(lyrics 'd["source"]') $(lyrics 'len(d["synced"])')" "embedded 8"
expect "off by default" "$(place)" "1 1 centred"
cap latin-off

ui lyricsDisplay latin true
settle 2
expect "the current line stays in the middle with the readings" "$(place)" "1 1 centred"
cap latin-on
dp seek 10 >/dev/null
settle 1.5
expect "and the next lines follow" "$(place)" "2 2 centred"
cap latin-chinese
dp seek 18 >/dev/null
cap latin-rtl

menu_click button
expect "the menu offers the switch, on" "$(menu '"latin" in d["rows"] and "embedded" in d["rows"]')" True
cap latin-menu
menu_click latin
settle 2
expect "the menu's switch turns it off" "$(place)" "4 4 centred"
cap latin-menu-off
menu_click button
menu_click latin
settle 2

size 1000 700
cap latin-narrow
size 1600 1000

ui karaoke true
settle 2
cap latin-karaoke-rtl
dp seek 6 >/dev/null
cap latin-karaoke
size 1000 700
cap latin-karaoke-narrow
size 1600 1000
ui karaoke false
settle 1

song 3 4
cap latin-words
ui karaoke true
settle 2
cap latin-words-karaoke
ui karaoke false
settle 1

song 2 0
cap latin-plain

song 1 6
expand false
element lyrics bar
settle 2
cap latin-side-panel
# scrolled away from the current line, the switch leaves the view there
IFS=', x' read -r x y w h <<<"$(geometry)"
pointer m $((x + w - 150)) $((y + h / 2))
pointer w 3
settle 1
middle() { ask lyricsPlace | awk '{ print $2 }'; }
away=$(middle)
ui lyricsDisplay latin false
settle 2
expect "the switch keeps a scrolled view in place" "$(middle)" "$away"
cap latin-scrolled
ui lyricsDisplay latin true
settle 2
expect "and back" "$(middle)" "$away"
ui pref language '"ar"'
settle 2
cap latin-mirrored
ui pref language '""'
settle 2
ui settings lyrics
settle 2
cap latin-settings
[ "$failed" = 0 ] || echo "FAIL latinlyrics, see facts.txt"
[ "$failed" = 0 ]
