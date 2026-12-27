# headless-timeout: 900
# The README's screenshots: YTM=1 make headless SCENARIO=scripts/headless/readme.sh
# The music in readme/music.json is well-known albums and songs, put together from YouTube Music's public pages
# without an account: its "library" becomes silent files with the real tags and covers, its "ytmusic" part is what the
# fake server's readme mode shows. Covers are downloaded on the first run into ~/.cache/dmusic-readme.
# The hero-dark and hero-light images are not made here.
docs=$HEADLESS_REPO/docs/screenshots
fixture=$(dirname "$LIB")/readme/music.json
final=$W/out/final
music=$W/music
[ -n "${YTM:-}" ] || { echo "FAIL needs YTM=1"; exit 1; }
real_home=$(eval echo "~$USER")

rm -rf "$music/Test Artist"
python3 -I "$(dirname "$LIB")/readme_music.py" build "$fixture" "$music" "$W/ytm" "$real_home/.cache/dmusic-readme" || exit 1
mkdir -p "$final" "$W/out/shots"

json() { python3 -I -c "import json, sys; d = json.load(sys.stdin); d = d.get('result', d) if isinstance(d, dict) else d; print(eval(sys.argv[1]))" "$1"; }
library=$(dp ipc libraries.list | json 'd[0]["id"]')
rpc libraries.update "{\"library\":\"$library\",\"name\":\"Local music\"}" >/dev/null
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
T="(d['tracks'] if isinstance(d, dict) else d)"
want=$(python3 -I -c 'import json, sys; print(sum(len(a["tracks"]) for a in json.load(open(sys.argv[1]))["library"]))' "$fixture")
scanned() { [ "$(dp ipc browse.tracks library="$library" | json "len($T)")" -ge "$want" ]; }
wait_until "the library scan" 90 scanned
sleep 4

# one window's own pixels: the main one, or the Settings window with "settings"
window() {
    hyprctl -j clients | python3 -I -c '
import json, sys
main = sys.argv[1] != "settings"
c = next(c for c in json.load(sys.stdin) if (c["title"] == "Dux Music") == main)
print(sys.argv[2] % (*c["at"], *c["size"]))' "$1" "$2"
}
cap() { # NAME [main|settings] [DIR]
    sleep "${SETTLE:-1.5}"
    grim -g "$(window "${2:-main}" '%d,%d %dx%d')" "${3:-$final}/$1.png"
    round_corners "${3:-$final}/$1.png"
}
# The window's corners are rounded and the compositor draws a light outline along them, so the capture shows that
# outline and what is behind it. The radius comes from the top row, where the window's own colour starts, and
# everything outside the rounded rectangle becomes transparent.
round_corners() { # FILE
    local r
    r=$(magick "$1" -crop "$(magick identify -format %w "$1")x1+0+0" -depth 8 txt:- | python3 -I -c '
import math, re, sys
px = [tuple(map(int, m.groups())) for m in re.finditer(r"\((\d+),(\d+),(\d+)", sys.stdin.read())]
mid = px[len(px) // 2]
n = next((i for i, p in enumerate(px) if sum(abs(a - b) for a, b in zip(p, mid)) <= 6), 0)
print(round(n + math.sqrt(n)) if 0 < n < len(px) // 4 else 0)')
    [ "$r" -gt 0 ] || return 0
    magick "$1" \( +clone -alpha extract -fill black -colorize 100 -fill white \
        -draw "roundrectangle 0,0 %[fx:w-1],%[fx:h-1] $r,$r" \) -alpha off -compose CopyOpacity -composite "$1"
}
sidebyside() { # OUT LEFT-LABEL LEFT RIGHT-LABEL RIGHT
    montage -background '#1d1b24' -fill '#e6e1ec' -font Adwaita-Sans -pointsize 30 -tile 2x1 -geometry 1000x625+20+20 \
        -label "$2" "$3" -label "$4" "$5" "$1"
}

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null

tracks=$(dp ipc browse.tracks library="$library")
sel() { # JSON refs of the tracks by these artists
    echo "$tracks" | json "json.dumps([{'library': t['library'], 'id': t['id']} for t in sorted($T, key=lambda t: t['title']) if t['artist'] in $1])"
}
rpc localPlaylists.create "{\"name\":\"Evening drive\",\"tracks\":$(sel "['Dire Straits','Eagles','Toto','The Police','Supertramp']")}" >/dev/null
rpc localPlaylists.create "{\"name\":\"Sunday morning\",\"tracks\":$(sel "['Fleetwood Mac','Stevie Wonder','Olivia Dean','The Beatles']")}" >/dev/null
# the highlighted playlist wears one bright cover, which tints its page
pop=$(rpc localPlaylists.create "{\"name\":\"Pop rotation\",\"tracks\":$(sel "['Dua Lipa','Harry Styles','ABBA','Michael Jackson','Whitney Houston']")}" | json 'd["id"]')
tint=$(echo "$tracks" | json "[t['id'] for t in $T if t['album'] == 'Future Nostalgia'][0]")
rpc localPlaylists.setCover "{\"id\":\"$pop\",\"cover\":{\"type\":\"art\",\"library\":\"$library\",\"id\":\"$tint\"}}" >/dev/null

ui artColorMode off

# marks by title: favorites and ratings
id_of() { echo "$tracks" | json "[t['id'] for t in $T if t['title'] == \"$1\"][0]"; }
mark() { rpc "$2" "{\"library\":\"$library\",\"kind\":\"track\",\"id\":\"$(id_of "$1")\",\"$3\":$4}" >/dev/null; }
favorites=("Bohemian Rhapsody" "Dreams" "Time" "Billie Jean" "Stairway to Heaven" "Dancing Queen" "Higher Ground" "Africa"
    "So Far Away" "Back In Black" "Here Comes The Sun" "Hotel California" "Levitating")
for t in "${favorites[@]}"; do mark "$t" marks.setFavorite favorite true; done
n=0
for t in "${favorites[@]}" "Money" "The Chain" "Thriller" "Rosanna" "As It Was" "Message In A Bottle" "Money For Nothing"; do
    mark "$t" marks.setRating rating $((3 + n++ % 3))
done

# play counts and the history: each track is played past the half; the last one is the newest
for t in "Money" "Africa" "Dancing Queen" "Billie Jean" "Hotel California" "Levitating" "Black Dog" "As It Was" "Bohemian Rhapsody"; do
    rpc player.play "{\"tracks\":[{\"library\":\"$library\",\"id\":\"$(id_of "$t")\"}]}" >/dev/null
    sleep 1.5
    dp seek 150 >/dev/null
    sleep 1
    dp next >/dev/null
done

dp play "$music/Fleetwood Mac/Rumours" >/dev/null
sleep 2
dp seek 70 >/dev/null

# YouTube Music from the fake server's readme mode, pinned to the navigation before the first shot
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | json 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"YouTube Music\",\"session\":\"$ticket\"}" >/dev/null
ytm_library() { rpc libraries.list '{}' | json '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
ytm_synced() { [ "$(rpc libraries.list '{}' | json '[l.get("synced", False) for l in d if l["kind"] == "ytmusic"][0]')" = True ]; }
wait_until "the YouTube Music library" 30 test -n "$(ytm_library)"
wait_until "the first sync" 120 ytm_synced
ytm=$(ytm_library)
ui settings pages
settle 2
ask press "Add" 0 >/dev/null
settle 1
ask pick "YouTube Music" >/dev/null
pinned() { ask navEntries | tr ' ' '\n' | grep -qx "library:$ytm"; }
wait_until "the library's navigation entry" 10 pinned
ui closeSettings
settle 1

# 1. Home, dark, the floating player, with YouTube Music's shelves
look dark
ui navStyle railLabels
ui playerLook floating
ui surface home '{"zones":{"shelves":[{"id":"continue","type":"continue","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"m"}},{"id":"service-new","type":"suggested","hidden":false,"placement":"auto","options":{"shelf":"newReleases","layout":"carousel","size":"m"}},{"id":"service-mixes","type":"serviceShelf","hidden":false,"placement":"auto","options":{"source":"","shelf":"mixes","layout":"carousel","size":"m"}},{"id":"favorites","type":"favoriteTracks","hidden":false,"placement":"auto","options":{"layout":"list","size":"s"}}]}}'
go home
settle 4 1000
cap home

# 2. The pair shown side by side, both at one smaller size: the YouTube Music library page with its library row, new releases,
# trending and moods, and a playlist tinted by its cover above the docked player
hyprctl dispatch 'hl.dsp.window.resize({x=1280,y=900})' >/dev/null
ui open library "$ytm"
wait_until "the library page" 10 ask_is "library/$ytm" route
settle 4 1000
cap youtube-music
ui playerLook card
ui pref pageHeader '"tint"'
ui open playlist ":$pop"
wait_until "the playlist" 10 ask_is "playlist/:$pop" route
settle 2 400
cap playlist
ui playerLook floating
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=800})' >/dev/null
ui open serviceShelf "$ytm/new-from-artists"
wait_until "the New from followed artists page" 15 ask_is "serviceShelf/$ytm/new-from-artists" route
settle 4 1000
cap youtube-music-new-releases
hyprctl dispatch 'hl.dsp.window.resize({x=1600,y=1000})' >/dev/null

# 3. A tracks page with more columns
go tracks
ui pageOptions tracks '{"lines":["artist","album","genre","rating"],"lineOptions":{"artist":{"size":1.5},"album":{"size":1.5},"genre":{"size":1.5}}}'
sleep 1
cap tracks

# 4. The navigation settings
ui settings pages
settle 2
cap navigation-settings settings
ui closeSettings
go home

# 5. The two player looks side by side, then the full view with the queue and Ambient mode
player_shots() {
    local tmp=$W/out/shots
    look dark
    go home
    ui playerLook floating
    cap bar-floating main "$tmp"
    ui playerLook card
    cap bar-card main "$tmp"
    sidebyside "$final/bars.png" 'Floating player' "$tmp/bar-floating.png" 'Card player' "$tmp/bar-card.png"
    ui playerLook floating
    ui nowPlayingPatch '{"ambient":true}'
    expand true
    ui act pane queue
    cap now-playing
    ui act pane ""
    expand false
    ui nowPlayingPatch '{"ambient":false}'
}

player_shots

# the shots replace the old ones; the busy ones drop to 256 colors, which keeps each under 400 KB
for f in "$final"/*.png; do
    magick "$f" -strip -define png:compression-level=9 -define png:compression-filter=5 "$f"
    [ "$(stat -c %s "$f")" -gt 600000 ] && magick "$f" -dither None -colors 256 -define png:compression-level=9 "$f"
done
cp "$final"/*.png "$docs"/
ls -l "$docs"
