# Synced lyrics: word fill, the line at the playing position, the follow button after scrolling, the timing menu and
# the CLI offset, a duet's lines lit together, and late in long lyrics the current line after the view reopens.
source "$(dirname "$SCENARIO")/lyricsfixture.sh"
json() { python3 -I -c "import json, sys; d = json.load(sys.stdin); d = d.get('result', d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))" "$1"; }
library=$(dp ipc libraries.list | json 'd[0]["id"]')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
settle 2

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


dp seek 33.5 >/dev/null
settle 1.5
menu_click button
fact "menu opens with its sources" "$(lyrics_menu '"" in d["rows"] and "sidecar" in d["rows"]')" True
wtype -k Home
wtype -k Right
settle 1
fact "Right steps later" "$(lyrics_menu 'd["offset"]')" 0.5
shot lyrics-menu
wtype -k Escape
settle 0.5 150
fact "Escape closes the menu" "$(lyrics_menu 'd["open"]')" False
fact "cli reset" "$(dp lyrics offset 0)" "Lyrics timing reset"

# a duet, and long lyrics with one line every 1.5 s
overlap="$music/Lyric Test/Overlap"
long="$music/Lyric Test/Long"
mkdir -p "$overlap" "$long"
for d in "$overlap" "$long"; do
    ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -t 120 -metadata title="${d##*/} Track" \
        -metadata artist="Lyric Test" -metadata album="${d##*/}" "$d/1.flac"
done
cat >"$overlap/1.ttml" <<'T'
<tt xmlns="http://www.w3.org/ns/ttml" xmlns:ttm="http://www.w3.org/ns/ttml#metadata"><head><metadata>
<ttm:agent xml:id="a" type="person"><ttm:name type="full">First singer</ttm:name></ttm:agent>
<ttm:agent xml:id="b" type="person"><ttm:name type="full">Second singer</ttm:name></ttm:agent>
</metadata></head><body><div>
<p begin="20" end="23.2" ttm:agent="a"><span begin="20" end="23.2">Where do we go</span></p>
<p begin="21.4" end="22.8" ttm:agent="b"><span begin="21.4" end="22.8">Where now</span></p>
</div></body></tt>
T
for i in $(seq 0 76); do
    printf '[%02d:%02d.00]Line %d of the long song\n' $(((2 + i * 3 / 2) / 60)) $(((2 + i * 3 / 2) % 60)) "$i"
done >"$long/1.lrc"
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
scanned() { [ -n "$(ask albumId Long | tr -d '\n')" ] && [ -n "$(ask albumId Overlap | tr -d '\n')" ]; }
wait_until "the scan of the new tracks" 20 scanned
dp play "$overlap" >/dev/null
dp pause >/dev/null
at 21.8 duet
sung() { python3 -I -c 'import json, sys; d = json.loads(sys.argv[2]); print(eval(sys.argv[1]))' "$1" "$(qs ipc -p "$W/tree" call headless lyricsSung)"; }
fact "lit together" "$(sung '" + ".join(d["sung"])')" "Where do we go + Where now"

dp play "$long" >/dev/null
dp pause >/dev/null
on_line() { ask lyricsOff | awk '{ exit !($1 == "true" && $3 != "none" && $3 >= -4 && $3 <= 4) }'; }
for t in 100 40; do
    expand false
    dp seek "$t" >/dev/null
    expand true
    wait_until "reopened at $t on its line" 5 on_line
done
shot reopened
! grep -q FAIL "$W/out/facts.txt"
