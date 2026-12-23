# The lyric tracks lyrics.sh and karaoke.sh play, in $dir: 1 synced with words, lines without words, a right-to-left line, a
# long intro and a break; 2 unsynced; 3 a duet with words, a line sung together at 13 s, an overlap at 20 s and, from 30 s,
# two voices whose lines run into each other the way a real duet's do; 4 without lyrics, with an album and a cover of its own; 5 synced
# with only blank and note lines. Not a scenario of its own.
music=$W/music
dir="$music/Lyric Test/Fixture"
mkdir -p "$dir"
magick -size 600x600 -seed 7 "plasma:#6366f1-#0f172a" -blur 0x24 "$dir/art.png"
magick -size 600x600 -seed 11 "plasma:#16a34a-#0f172a" -blur 0x24 "$dir/art4.png"
n=0
for title in "Synced Track" "Unsynced Track" "Duet Track" "Wordless Track" "Blank Track"; do
    n=$((n + 1))
    cover="$dir/art.png"
    album=Fixture
    if [ "$n" = 4 ]; then
        cover="$dir/art4.png"
        album="Fixture Green"
    fi
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$cover" -map 0 -map 1 -t 120 -c:v copy \
        -disposition:v attached_pic -metadata title="$title" -metadata artist="Lyric Test" -metadata album="$album" \
        -metadata track=$n "$dir/$n.flac"
done
stamp() { python3 -I -c 'import sys; t = float(sys.argv[1]); print(sys.argv[2] % (t // 60, t % 60), end="")' "$1" "$2"; }
words() { # start seconds, seconds per word, words...
    local at=$1 step=$2 line
    line=$(stamp "$1" '[%02d:%05.2f]')
    shift 2
    for word in "$@"; do
        line+="$(stamp "$at" '<%02d:%05.2f>')$word "
        at=$(python3 -I -c 'import sys; print(float(sys.argv[1]) + float(sys.argv[2]))' "$at" "$step")
    done
    echo "${line% }"
}
{
    words 7 0.6 Midnight drive, we never stop
    words 11 0.5 Counting stars between the lines
    echo '[00:15.00]Radio hums an old refrain'
    words 18 0.6 שלום עולם כאן שרים לילה
    echo '[00:21.00]'
    words 29 0.5 Headlights on the empty road
    for i in $(seq 33 4 110); do
        printf '[%02d:%02d.00]Verse line at second %d of the fixture\n' $((i / 60)) $((i % 60)) "$i"
    done
} >"$dir/1.lrc"
printf '[00:05.00]\n[00:10.00]♪\n[00:15.00] \n[00:20.00]♪ ♪\n' >"$dir/5.lrc"
printf 'Plain text without timestamps\nA second line that is long enough to wrap in a narrow pane\nA third line\n' >"$dir/2.lrc"
cat >"$dir/3.ttml" <<'T'
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata>
<ttm:agent xml:id="a" type="person"><ttm:name type="full">First singer</ttm:name></ttm:agent>
<ttm:agent xml:id="b" type="person"><ttm:name type="full">Second singer</ttm:name></ttm:agent>
<ttm:agent xml:id="g" type="group"/>
</metadata></head><body><div>
<p begin="1" end="5" ttm:agent="a"><span begin="1" end="2.5">First </span><span begin="2.5" end="4">singer </span><span begin="4" end="5">leads</span><span ttm:role="x-bg"><span begin="2" end="5">(echo in the back)</span></span></p>
<p begin="5" end="9" ttm:agent="b"><span begin="5" end="7">Second </span><span begin="7" end="9">answers</span></p>
<p begin="9" end="13" ttm:agent="a"><span begin="9" end="13">First again</span></p>
<p begin="13" end="17" ttm:agent="g"><span begin="13" end="15">Both of us </span><span begin="15" end="17">together</span></p>
<p begin="17" end="21" ttm:agent="b"><span begin="17" end="19">Second </span><span begin="19" end="21">closes the song with a line long enough to wrap</span></p>
<p begin="20" end="24" ttm:agent="a"><span begin="20" end="24">First overlaps</span></p>
<p begin="30" end="33.2" ttm:agent="a"><span begin="30" end="33.2">Where do we go now</span></p>
<p begin="31.4" end="32.8" ttm:agent="b"><span begin="31.4" end="32.8">Oh oh oh</span></p>
<p begin="33.2" end="35" ttm:agent="b"><span begin="33.2" end="35">Sweet child answers</span></p>
<p begin="34.3" end="37.1" ttm:agent="a"><span begin="34.3" end="37.1">Down to the river</span></p>
<p begin="35.1" end="36.7" ttm:agent="b"><span begin="35.1" end="36.7">Take me home</span></p>
<p begin="40" end="43" ttm:agent="g"><span begin="40" end="43">All sing along</span></p>
<p begin="43.5" end="46" ttm:agent="a"><span begin="43.5" end="46">One voice alone</span></p>
<p begin="46.5" end="49" ttm:agent="a"><span begin="46.5" end="49">Still alone</span></p>
<p begin="60" end="62" ttm:agent="b"><span begin="60" end="62">Where do we go</span></p>
<p begin="62.4" end="64.2" ttm:agent="b"><span begin="62.4" end="64.2">Where do we go now</span></p>
<p begin="63.5" end="66.5" ttm:agent="a"><span begin="63.5" end="66.5">Mmm oh where do we go</span></p>
</div></body></tt>
T
