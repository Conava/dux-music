# headless-timeout: 900
# The README's screenshots: YTM=1 make headless SCENARIO=scripts/headless/readme.sh
# The music is recorded once from a real YouTube Music account into readme/music.json: its "library" becomes silent
# files with the real tags and covers, its "ytmusic" part is what the fake server's readme mode shows. Covers are
# downloaded on the first run into ~/.cache/dmusic-readme. Only the lyrics shot uses an invented track, because real
# lyrics are not ours to show.
docs=$(dirname "$LIB")/../../docs/screenshots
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
pick() { echo "$tracks" | json "json.dumps([{'library': t['library'], 'id': t['id']} for t in $T][$1 % len($T)])"; }
rpc localPlaylists.create "{\"name\":\"Evening drive\",\"tracks\":$(sel "['Bob Seger & The Silver Bullet Band','Toto','Steve Miller Band','Lynyrd Skynyrd','Kansas','Def Leppard','AC/DC']")}" >/dev/null
rpc localPlaylists.create "{\"name\":\"Sunday morning\",\"tracks\":$(sel "['Billy Joel','Fleetwood Mac','Creedence Clearwater Revival','Huey Lewis & The News']")}" >/dev/null
# the highlighted playlist wears BRAT's green, which tints its page
pop=$(rpc localPlaylists.create "{\"name\":\"Pop rotation\",\"tracks\":$(sel "['Charli xcx','Taylor Swift','Ariana Grande','Lola Young','Michael Jackson','The B-52\\'s']")}" | json 'd["id"]')
brat=$(echo "$tracks" | json "[t['id'] for t in $T if t['album'] == 'BRAT'][0]")
rpc localPlaylists.setCover "{\"id\":\"$pop\",\"cover\":{\"type\":\"art\",\"library\":\"$library\",\"id\":\"$brat\"}}" >/dev/null

ui artColorMode off

# marks: kind, index into the track list, then the method and its value
mark() { rpc "$3" "{\"library\":\"$library\",\"kind\":\"$1\",\"id\":\"$(echo "$tracks" | json "[t['id'] for t in $T][$2 % len($T)]")\",\"$4\":$5}" >/dev/null; }
for i in 1 4 7 9 13 16 19 22 26 31 38 44 51; do mark track "$i" marks.setFavorite favorite true; done
for i in 0 2 5 8 10 12 15 18 21 25 28 33 40 47 52; do mark track "$i" marks.setRating rating $((3 + i % 3)); done

# play counts and the history: each track is played past the half
for i in 40 33 27 20 14 8 3 50 11; do
    rpc player.play "{\"tracks\":[$(pick "$i")]}" >/dev/null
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
ask press "Add entry" 0 >/dev/null
settle 1
ask pick "YouTube Music" >/dev/null
pinned() { ask navEntries | tr ' ' '\n' | grep -qx "library:$ytm"; }
wait_until "the library's navigation entry" 10 pinned
ui closeSettings
settle 1

# 1. Home, Bento, dark, the floating player, with YouTube Music's shelves
look dark bento
ui navStyle railLabels
ui playerLook floating
ui surface home '{"zones":{"shelves":[{"id":"continue","type":"continue","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"m"}},{"id":"service-new","type":"serviceShelf","hidden":false,"placement":"auto","options":{"source":"","shelf":"new-from-artists","layout":"carousel","size":"m"}},{"id":"service-mixes","type":"serviceShelf","hidden":false,"placement":"auto","options":{"source":"","shelf":"mixes","layout":"carousel","size":"m"}},{"id":"favorites","type":"favoriteTracks","hidden":false,"placement":"auto","options":{"layout":"list","size":"s"}}]}}'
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

# 3. A tracks page with custom columns
go tracks
ui pageOptions tracks '{"lines":["artist","album","rating","custom:c1"],"lineOptions":{"artist":{"size":1.5},"album":{"size":1.5},"custom:c1":{"size":2,"title":"Style","template":"%genre%"}}}'
sleep 1
cap tracks

# 4. The navigation settings
ui settings pages
settle 2
cap navigation-settings settings
ui closeSettings
go home

# Player look captures, left out of the run until the unified now playing look ships: call it after step 4 to bring back player-styles and home-light
player_shots() {
    tmp=$W/out/shots
    look dark bento
    cap bar-bento main "$tmp"
    ui playerLook card
    look dark m3e
    cap bar-material main "$tmp"
    sidebyside "$final/player-styles.png" 'Bento, floating player' "$tmp/bar-bento.png" 'Material, card player' "$tmp/bar-material.png"
    ui playerLook floating

    look light m3e
    ui pref navBarPosition '"bottom"'
    ui navStyle bar
    ui surface home '{"zones":{"shelves":[{"id":"added","type":"recentlyAdded","hidden":false,"placement":"auto","options":{"layout":"grid","size":"m"}},{"id":"mostplayed","type":"mostPlayed","hidden":false,"placement":"auto","options":{"layout":"list","size":"s"}}]}}'
    go home
    cap home-light
    ui navStyle railLabels
    ui pref navBarPosition '"top"'
    look dark bento
    ui surface home '{"zones":{"shelves":[{"id":"continue","type":"continue","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"m"}},{"id":"added","type":"recentlyAdded","hidden":false,"placement":"auto","options":{"layout":"carousel","size":"m"}},{"id":"favorites","type":"favoriteTracks","hidden":false,"placement":"auto","options":{"layout":"list","size":"s"}}]}}'

}

# The lyrics capture, left out the same way; call it last
lyrics_shot() {
    dir="$music/Sundial Club/Harbor Lights"
    mkdir -p "$dir"
    magick -size 800x800 -seed 11 "plasma:#f59e0b-#7c2d12" -blur 0x30 -swirl 140 -modulate 100,95 \
        -gravity south -font Adwaita-Sans -fill '#fff7ed' -pointsize 72 -annotate +0+90 'HARBOR LIGHTS' "$dir/cover.jpg"
    n=0
    for title in "Harbor Lights" "Salt on the Dial" "Long Way to Noon"; do
        n=$((n + 1))
        ffmpeg -loglevel error -f lavfi -i anullsrc=r=44100:cl=mono -i "$dir/cover.jpg" -map 0 -map 1 -t $((190 + n * 23)) \
            -c:v copy -disposition:v attached_pic -metadata title="$title" -metadata artist="Sundial Club" -metadata album="Harbor Lights" \
            -metadata track="$n" -metadata date=2024 -metadata genre=Indie "$dir/$n.flac"
    done
    printf '%s\n' \
        '[00:00.00]The tide keeps time along the pier' \
        '[00:08.00]A row of lamps comes on one by one' \
        '[00:16.00]Somebody hums a song I almost know' \
        '[00:24.00]And the harbor lights are leading me home' \
        '[00:32.00]Salt in the wind, a slow bell ringing' \
        '[00:40.00]Every boat a small and steady star' \
        '[00:48.00]I count them till the water turns to silver' \
        '[00:56.00]And the harbor lights are never far' \
        '[01:04.00]Hold the line and let the evening in' \
        '[01:12.00]There is room for one more on the shore' >"$dir/1.lrc"
    rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
    harbor() { dp ipc browse.tracks library="$library" | grep -q 'Harbor Lights'; }
    wait_until "the invented album" 60 harbor
    sleep 3
    dp play "$dir" >/dev/null
    sleep 2
    dp seek 30 >/dev/null
    look dark m3e
    go home
    expand true
    element lyrics view
    cap lyrics
    element lyrics view
    expand false

}

# the shots replace the old ones; the busy ones drop to 256 colors, which keeps each under 400 KB
for f in "$final"/*.png; do
    magick "$f" -strip -define png:compression-level=9 -define png:compression-filter=5 "$f"
    [ "$(stat -c %s "$f")" -gt 600000 ] && magick "$f" -dither None -colors 256 -define png:compression-level=9 "$f"
done
cp "$final"/*.png "$docs"/
ls -l "$docs"
