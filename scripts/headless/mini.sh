# The mini player: opened by its header button, play and seek, the queue and a row click, add to playlist, back to the
# main window on the same page and scroll position, and closing it while the music goes on.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
mini() { ask miniState | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"; }
mini_is() { [ "$(mini "$1")" = "$2" ]; }
status() { rpc player.status '{}' | jsonq "$1"; }
playing_is() { [ "$(status 'd["state"]')" = "$1" ]; }
main_at() { echo "$(ask route | tr -d '\n') $(ask mainScroll | tr -d '\n')"; }
rect() { ask miniRect "$1" | tr -d '\n'; }
has() { [ -n "$(rect "$1")" ]; }
# click the middle of an item of the mini player
tap() {
    local x y w h
    wait_until "the mini player's $1" 10 has "$1"
    read -r x y w h < <(rect "$1")
    wclick "$((x + w / 2))" "$((y + h / 2))" "Mini player"
    settle 1 150
}
open_mini() {
    wait_until "the mini player to show" 10 mini_is shown True
    wait_until "the main window to hide" 10 mini_is mainShown False
    sleep 0.8 # the new window takes the keyboard a moment after it shows
}

# floats the mini player at its smallest size, as the window rule would, and centres it
small() {
    local win='window="title:^Mini player$"'
    hyprctl dispatch "hl.dsp.window.float({action=\"set\", $win})" >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=340, y=536, $win})" >/dev/null
    hyprctl dispatch "hl.dsp.window.center({$win})" >/dev/null
    wait_until "the mini player at its size" 10 mini_is width 340
    sleep 0.5
}

# long tracks with a cover, and enough others for the list to scroll
dir="$W/covers/White"
mkdir -p "$dir" "$W/covers/More"
magick -size 600x600 xc:white "$dir/cover.png"
for i in 1 2 3; do
    ffmpeg -loglevel error -f lavfi -i "sine=duration=120" -metadata title="White song $i" -metadata artist="Velvet Harbour" \
        -metadata album=White -metadata track="$i" "$dir/$i.flac" </dev/null
done
ffmpeg -loglevel error -f lavfi -i "sine=duration=2" -metadata artist="Filler" -metadata album="More" "$W/covers/More/0.flac" </dev/null
for i in $(seq 1 50); do cp "$W/covers/More/0.flac" "$W/covers/More/$i.flac"; done
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Covers\",\"folders\":[\"$W/covers\"]}" >/dev/null
rpc localPlaylists.create '{"name":"Kitchen"}' >/dev/null

go tracks
dp play "$dir" >/dev/null
wait_until "playback" 10 playing_is playing
ui mainScrollTo 600
settle 1
before=$(main_at)
fact "setup: the list is scrolled" "${before#* }" 600

clickrect headerMini
open_mini
fact "header button: focus" "$(mini focus)" miniPlay
small
shot mini

tap miniPlay
wait_until "the play button to pause" 5 playing_is paused
read -r x y w h < <(rect mediaSeekbar)
wclick "$((x + w / 2))" "$((y + h / 2))" "Mini player"
seeked() { [ "$(status 'int(d["position"]) in range(52, 69)')" = True ]; }
wait_until "a click in the middle of the seekbar to seek" 5 seeked

tap miniQueue
wait_until "the queue panel" 5 mini_is panel queue
shot queue
tap "White song 2, Velvet Harbour"
second_plays() { [ "$(status 'd["track"]["title"]')" = "White song 2" ]; }
wait_until "a row click to play it" 5 second_plays
wtype -k Escape
wait_until "Escape to close the queue" 5 mini_is panel ""

tap miniAdd
wait_until "the picker" 5 mini_is picker True
shot picker
in_kitchen() { [ "$(rpc localPlaylists.list '{}' | jsonq "[p for p in (d if isinstance(d, list) else d['playlists']) if p['name'] == 'Kitchen'][0].get('trackCount', 0)")" = 1 ]; }
tap Kitchen
wait_until "the track in Kitchen" 5 in_kitchen
wtype -k Escape
wait_until "Escape to close the picker" 5 mini_is picker False

tap miniMain
wait_until "the main window back" 10 mini_is mainShown True
fact "mini player hidden" "$(mini shown)" False
settle 2
fact "same page and scroll position" "$(main_at)" "$before"
shot main-after

# closing it closes the window, the music goes on
clickrect headerMini
open_mini
dp resume >/dev/null
wait_until "playback before closing" 10 playing_is playing
save_ui_log
tap miniClose
closed() { [ "$(rpc ui.status '{}' | jsonq 'd["running"]')" = False ]; }
wait_until "the window process to end" 10 closed
fact "still playing" "$(status 'd["state"]')" playing

[ "$failed" = 0 ]
