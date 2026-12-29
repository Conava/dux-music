# headless-timeout: 590
# The mini player: opened by its header button, Ctrl+M and `dmusic mini`; play and seek; lyrics and the queue over the
# cover with the window the same size; favorite; add to playlist, its new playlist and the question before a double;
# back to the main window on the same page and scroll position; `dmusic show`; closing it and starting with it.
# Screenshots: both themes over a white and a black cover, the smallest and a larger size, right-to-left.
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
win='window="title:^Mini player$"'
# click the middle of an item of the mini player
tap() {
    local x y w h
    wait_until "the mini player's $1" 10 has "$1"
    read -r x y w h < <(rect "$1")
    wclick "$((x + w / 2))" "$((y + h / 2))" "Mini player"
    settle 1 150
}
has() { [ -n "$(rect "$1")" ]; }
# floats the mini player at this size, as the window rule would ("set" toggles on a window that floats already)
size() {
    hyprctl clients -j | python3 -I -c 'import json, sys; sys.exit(not any(c["title"] == "Mini player" and c["floating"] for c in json.load(sys.stdin)))' ||
        hyprctl dispatch "hl.dsp.window.float({action=\"set\", $win})" >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$1, y=$2, $win})" >/dev/null
    hyprctl dispatch "hl.dsp.window.center({$win})" >/dev/null
    wait_until "the mini player at $1 wide" 10 mini_is width "$1"
    sleep 0.5
}
key() { wtype "$@"; settle 0.8 150; }
open_mini() {
    wait_until "the mini player to show" 10 mini_is shown True
    wait_until "the main window to hide" 10 mini_is mainShown False
    sleep 0.8
}

# two albums of long tracks with lyrics: a white and a black cover, and one title and artist too long for the window
for album in White:white Black:black; do
    dir="$W/covers/${album%:*}"
    mkdir -p "$dir"
    magick -size 600x600 "xc:${album#*:}" "$dir/cover.png"
    for i in 1 2 3; do
        title="${album%:*} song $i"
        artist="Velvet Harbour"
        if [ "$i" = 3 ]; then
            title="Weathering, Recorded in One Long Afternoon by the Open Window (${album%:*})"
            artist="The Extraordinarily Quiet Weather Society and the Harbour Street Chamber Ensemble"
        fi
        ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((200 + i * 40)):duration=120" -metadata title="$title" \
            -metadata artist="$artist" -metadata album="${album%:*}" -metadata track="$i" "$dir/$i.flac" </dev/null
        [ "$i" = 2 ] && continue
        n=0
        for line in "Salt on the window, morning slow" "We count the boats that never go" "Hold the line where the water bends" \
            "A little light before it ends" "Carry me over, tide by tide" "Leave the porch lamp on outside" \
            "Paper maps and a borrowed coat" "Every harbour has a boat"; do
            # the white album's first song is timed word by word
            if [ "${album%:*}$i" = White1 ]; then
                printf '[00:%02d.00]' "$((n * 7))"
                at=$((n * 7))
                for word in $line; do
                    printf '<00:%02d.00>%s ' "$at" "$word"
                    at=$((at + 1))
                done
                echo
            else
                printf '[00:%02d.00]%s\n' "$((n * 7))" "$line"
            fi
            n=$((n + 1))
        done >"$dir/$i.lrc"
    done
done
# enough tracks for the list to scroll in a tall window
mkdir -p "$W/covers/More"
ffmpeg -loglevel error -f lavfi -i "sine=duration=2" -metadata artist="Filler" -metadata album="More" "$W/covers/More/0.flac" </dev/null
for i in $(seq 1 50); do cp "$W/covers/More/0.flac" "$W/covers/More/$i.flac"; done
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Covers\",\"folders\":[\"$W/covers\"]}" >/dev/null
rpc localPlaylists.create '{"name":"Long run"}' >/dev/null
rpc localPlaylists.create '{"name":"Kitchen"}' >/dev/null

# ---- with nothing queued
rpc queue.clear '{}' >/dev/null
settle 1
dp mini >/dev/null
open_mini
size 340 536
fact "nothing queued: play is off" "$(mini playEnabled)" False
fact "nothing queued: the focus is on lyrics" "$(mini focus)" miniLyrics
shot idle
tap miniLyrics
sleep 1
shot idle-lyrics
tap miniQueue
sleep 1
shot idle-queue
dp show >/dev/null
wait_until "the main window back from the idle mini player" 10 mini_is mainShown True

go tracks
dp play "$W/covers/White" >/dev/null
wait_until "playback" 10 playing_is playing
ui mainScrollTo 600
settle 1
before=$(main_at)
fact "setup: the list is scrolled" "${before#* }" 600
shot main-before

# ---- by the header button
clickrect headerMini
open_mini
fact "header button: focus" "$(mini focus)" miniPlay
size 340 536
fact "smallest: height" "$(mini height)" 536
fact "only the mini player follows the position" "$(mini holds)" 1
fact "no lyrics asked for without a lyrics view" "$(mini lyricsWatchers)" 0
# straight back, before anything changes what the page lists
tap miniMain
wait_until "the main window back" 10 mini_is mainShown True
fact "mini player hidden" "$(mini shown)" False
settle 2
fact "same page and scroll position" "$(main_at)" "$before"
shot main-after
clickrect headerMini
open_mini
size 340 536

# play and seek
key -k space
wait_until "space to pause" 5 playing_is paused
fact "space on play pauses" "$(status 'd["state"]')" paused
read -r x y w h < <(rect mediaSeekbar)
wclick "$((x + w / 2))" "$((y + h / 2))" "Mini player"
sleep 0.8
fact "a click in the middle of the seekbar" "$(status 'int(d["position"]) in range(52, 69)')" True
shot mini-dark-white

# ---- lyrics and queue over the cover, the window the same size
size_before="$(mini width)x$(mini height)"
tap miniLyrics
wait_until "the lyrics panel" 5 mini_is panel lyrics
sleep 1
fact "lyrics: window size" "$(mini width)x$(mini height)" "$size_before"
fact "lyrics: one view asks for them" "$(mini lyricsWatchers)" 1
shot lyrics-dark-white
# word timing: paused halfway through a line, the sung words stand apart from those to come
rpc player.seek '{"position":30.5}' >/dev/null
dp pause >/dev/null
sleep 1.5
fact "word timing: paused mid-line" "$(status 'd["state"], int(d["position"])')" "('paused', 30)"
shot lyrics-words-dark-white
look light
sleep 1
shot lyrics-words-light-white
look dark
dp play >/dev/null
tap miniQueue
wait_until "the queue panel" 5 mini_is panel queue
sleep 0.8
fact "queue: window size" "$(mini width)x$(mini height)" "$size_before"
fact "queue: lyrics given up" "$(mini lyricsWatchers)" 0
shot queue-dark-white
tap "White song 2, Velvet Harbour"
sleep 1.5
fact "a row click plays it" "$(status 'd["track"]["title"]')" "White song 2"
key -k Escape
wait_until "Escape to close the queue" 5 mini_is panel ""
fact "Escape again does nothing" "$(key -k Escape; mini shown)" True

# ---- favorite and shuffle
tap miniFavorite
sleep 0.5
fact "favorite set" "$(status 'd["track"].get("favorite")')" True
tap miniShuffle
sleep 0.5
fact "shuffle on" "$(status 'd["shuffle"]')" True
tap miniShuffle

# a message stands above the controls, so no button is under it
ui toast "Couldn't connect to server"
wait_until "the message in the mini player" 5 has snackbar
sleep 1
read -r _ toast_y _ toast_h < <(rect snackbar)
read -r _ names_y _ < <(rect miniTitle)
fact "the message is clear of the titles and buttons" "$([ "$((toast_y + toast_h))" -le "$names_y" ] && echo yes)" yes
shot toast
wait_until "the message to go" 10 eval '! has snackbar'

# ---- add to playlist
tap miniAdd
wait_until "the picker" 5 mini_is picker True
sleep 0.5
fact "the first row has the focus" "$(mini focusText)" "New playlist"
key -k Down
fact "down moves to the next row" "$(mini focusText)" Kitchen
shot picker-dark
in_list() { rpc localPlaylists.list '{}' | jsonq "[p for p in (d if isinstance(d, list) else d['playlists']) if p['name'] == '$1'][0].get('trackCount', 0)"; }
count_is() { [ "$(in_list "$1")" = "$2" ]; }
tap Kitchen
wait_until "the track in Kitchen" 5 count_is Kitchen 1
fact "added" "$(in_list Kitchen)" 1
fact "picker stays open" "$(mini picker)" True
sleep 0.5
tap Kitchen
wait_until "the track out of Kitchen" 5 count_is Kitchen 0
tap "New playlist"
shot picker-naming
wtype "Late shift"
key -k Return
wait_until "the new playlist with the track" 8 count_is "Late shift" 1
fact "new playlist holds the track" "$(in_list "Late shift")" 1
sleep 1
shot picker-new
key -k Escape
wait_until "Escape to close the picker" 5 mini_is picker False
fact "focus back on the add button" "$(mini focus)" miniAdd
tap miniAdd
wait_until "the picker again" 5 mini_is picker True
wclick 40 40 "Mini player"
wait_until "a click outside to close the picker" 5 mini_is picker False
sleep 0.5
fact "the click outside does nothing else" "$(mini shown)" True

# the question before a double shows in this window
kitchen=$(rpc localPlaylists.list '{}' | jsonq "[p for p in (d if isinstance(d, list) else d['playlists']) if p['name'] == 'Late shift'][0]['id']")
ui addCurrent ":$kitchen"
wait_until "the question about the double" 8 has "Skip it"
sleep 0.5
shot duplicate
key -k Return
sleep 0.8
fact "skipped" "$(in_list "Late shift")" 1
fact "question gone" "$(rect "Skip it")" ""

size 480 676
shot mini-large-dark
tap miniLyrics
sleep 1
look light
sleep 1
shot lyrics-large-light
tap miniLyrics
sleep 1
shot mini-large-light
dp play "$W/covers/Black" >/dev/null
sleep 1
shot mini-large-light-black
tap miniQueue
shot queue-large-light-black
tap miniQueue
size 340 536
tap miniLyrics
sleep 1
shot lyrics-light-black
tap miniQueue
shot queue-light-black
tap miniQueue
look dark
tap miniLyrics
sleep 1
shot lyrics-dark-black
tap miniLyrics
dp next >/dev/null
dp next >/dev/null
sleep 1.5
shot long-title
ui pref language '"ar"'
settle 2
tap miniAdd
wait_until "the picker, right-to-left" 5 mini_is picker True
shot picker-rtl
key -k Escape
shot mini-rtl
ui pref language '"en"'
settle 2

# ---- a long queue keeps its place
dp play "$W/covers/More" >/dev/null
wait_until "the long queue" 10 playing_is playing
dp pause >/dev/null
tap miniQueue
wait_until "the queue panel" 5 mini_is panel queue
rpc queue.jump '{"index":25}' >/dev/null
dp pause >/dev/null
sleep 1
at=$(mini queueY)
fact "long queue: the current track is scrolled to" "$([ "$at" -gt 500 ] && echo yes)" yes
rpc queue.add "{\"paths\":[\"$W/covers/More/1.flac\"]}" >/dev/null
sleep 1
fact "long queue: an added song moves nothing" "$(mini queueY)" "$at"
rpc queue.remove '{"index":51}' >/dev/null
sleep 1
fact "long queue: a removed song moves nothing" "$(mini queueY)" "$at"
rpc queue.jump '{"index":27}' >/dev/null
sleep 1
fact "long queue: the next track in view is centred" "$([ "$(mini queueY)" -gt "$at" ] && echo yes)" yes
ui miniQueueScroll 40
sleep 0.5
at=$(mini queueY)
rpc queue.jump '{"index":28}' >/dev/null
sleep 1
fact "long queue: browsing elsewhere, a new track moves nothing" "$(mini queueY)" "$at"
tap miniQueue

# ---- blocked songs in the queue
dp play "$W/covers/Black" >/dev/null
wait_until "the black queue" 10 playing_is playing
dp pause >/dev/null
second=$(rpc queue.list '{}' | jsonq 'json.dumps(d["items"][1]["track"])')
rpc blocked.addSong "$(printf '%s' "$second" | python3 -I -c 'import json, sys; t = json.load(sys.stdin); print(json.dumps({"library": t["library"], "id": t["id"], "title": t["title"], "artist": t.get("artist", "")}))')" >/dev/null
tap miniQueue
sleep 1
fact "blocked row is marked" "$(rect miniBlockMark | wc -w)" 4
shot queue-blocked
tap miniQueue

# ---- many playlists: the arrow keys and Tab stay with what shows
for i in $(seq -w 1 14); do rpc localPlaylists.create "{\"name\":\"Mix $i\"}" >/dev/null; done
sleep 1
tap miniAdd
wait_until "the long picker" 5 mini_is picker True
sleep 0.5
for i in $(seq 1 12); do wtype -k Down; sleep 0.1; done
sleep 1
fact "arrows: the focused row shows" "$(mini focusInPicker)" True
shot picker-scrolled
for i in $(seq 1 12); do wtype -k Tab; sleep 0.1; done
sleep 1
fact "tab: the focus stays in the picker" "$(mini focusInPicker) $(mini picker)" "True True"
for i in $(seq 1 30); do wtype -M shift -k Tab -m shift; sleep 0.1; done
sleep 1
fact "shift+tab: the focus stays in the picker" "$(mini focusInPicker) $(mini picker)" "True True"
key -k Escape

# ---- back to the main window
tap miniMain
wait_until "the main window back" 10 mini_is mainShown True
key -M ctrl -k m -m ctrl
open_mini
key -M ctrl -k m -m ctrl
wait_until "Ctrl+M back to the main window" 10 mini_is mainShown True
dp mini >/dev/null
open_mini
dp mini >/dev/null
sleep 0.5
fact "dmusic mini again keeps it" "$(mini shown)" True
dp show >/dev/null
wait_until "dmusic show to bring the main window" 10 mini_is mainShown True
fact "after dmusic show: mini player hidden" "$(mini shown)" False

# ---- the main window was maximized
hyprctl dispatch 'hl.dsp.window.fullscreen({mode="maximized", window="title:^(Dux Music)$"})' >/dev/null
sleep 1
maximized() { hyprctl clients -j | python3 -I -c 'import json, sys; print(*[c["size"] for c in json.load(sys.stdin) if c["title"] == "Dux Music"])'; }
big=$(maximized)
dp mini >/dev/null
open_mini
dp show >/dev/null
wait_until "the main window back from maximized" 10 mini_is mainShown True
sleep 1.5
fact "maximized again" "$(maximized)" "$big"

# ---- the separate settings window belongs to the main window: it hides and comes back with it
own_window() { hyprctl -j clients | grep -c '"title": "Dux Music Settings"'; }
ui pref settingsWindow '"window"'
ui settings general
wait_until "the settings window" 10 sh -c 'hyprctl -j clients | grep -q "\"title\": \"Dux Music Settings\""'
dp mini >/dev/null
open_mini
sleep 1
fact "settings window while the mini player shows" "$(own_window)" 0
shot settings-beside-mini
dp show >/dev/null
wait_until "the main window back beside settings" 10 mini_is mainShown True
sleep 1
fact "settings window back on the main window" "$(own_window)" 1
dp mini >/dev/null
open_mini
ui closeSettings
dp show >/dev/null
wait_until "the main window back" 10 mini_is mainShown True
ui pref settingsWindow '"inline"'

# ---- settings open the main window
dp mini >/dev/null
open_mini
key -M ctrl -k comma -m ctrl
wait_until "Ctrl+comma to bring the main window" 10 mini_is mainShown True

# ---- the player restarts under it
dp mini >/dev/null
open_mini
dp restart >/dev/null 2>&1
sleep 3
wait_until "a window to answer after the restart" 20 sh -c 'DMUSIC_LOG_LEVEL=warn dmusic-dev qs ipc -p "$0" call headless miniState' "$W/tree"
fact "after a restart: still the mini player" "$(mini shown) $(mini mainShown)" "True False"
size 340 536
shot after-restart
dp show >/dev/null
wait_until "the main window after the restart" 10 mini_is mainShown True

# ---- closing it closes the window, the music goes on; dmusic mini then starts with it
dp mini >/dev/null
open_mini
size 340 536
dp resume >/dev/null
wait_until "playback before closing" 10 playing_is playing
running() { rpc ui.status '{}' | jsonq 'd["running"]'; }
running_is() { [ "$(running)" = "$1" ]; }
save_ui_log
tap miniClose
wait_until "the window process to end" 10 running_is False
fact "still playing" "$(status 'd["state"]')" playing
dp mini >/dev/null
wait_until "a new window process" 10 running_is True
wait_until "the new one to answer" 20 sh -c 'DMUSIC_LOG_LEVEL=warn dmusic-dev qs ipc -p "$0" call headless miniState' "$W/tree"
wait_until "it to start with the mini player" 10 mini_is shown True
fact "started with the mini player: main hidden" "$(mini mainShown)" False
fact "started with the mini player: the focus is on play" "$(mini focus)" miniPlay
size 340 536
sleep 1
shot cold-start
dp show >/dev/null
wait_until "the main window from a cold mini start" 10 mini_is mainShown True
settle 2
shot cold-start-main
fact "main window page after a cold start" "$(ask route | tr -d '\n' | grep -c /)" 1

[ "$failed" = 0 ]
