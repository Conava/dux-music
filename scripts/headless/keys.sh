# Player keys: Space, Left, Right, Ctrl+Left, Ctrl+Right and F, with focus on a clicked button, a Tab-focused button, a text field, a dialog, the full view, the volume panel, a menu and a search result while the window widens, then the arrows through search suggestions, search tiles, a group page and a long group. Also the keys of the separate Settings window, Remove on a selection whose row was moved, and changing, using, removing and resetting shortcuts.
# Real keys through wtype. Fails when a key goes to the wrong place.
failed=0
expect() {
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $3" >>"$W/out/facts.txt"
    else
        echo "FAIL $1: wanted '$3', got '$2'" | tee -a "$W/out/facts.txt"
        failed=1
    fi
}
status() { dp ipc player.status | python3 -I -c "import json, sys; d = json.load(sys.stdin); d = d.get('result', d); print(eval(sys.argv[1]))" "$1"; }
state() { status 'd["state"]'; }
# floor, not round: a position of x.5 would round the other way after a seek of 5 s
pos() { status 'int(d["position"])'; }
track() { status 'd["track"]["id"]'; }
view() { ask nowPlaying | tr -d '\n'; }
key() { wtype "$@"; settle 0.8 100; }

pointer m 1278 720
sleep 0.2
pointer m 1280 720
sleep 0.5
dp play "$W/music" >/dev/null
# the seekbar the keys reach is the Card bar's; the floating player has none
ui playerLook card
sleep 2
go tracks
shot keys-start

shuffleAll() {
    local wx wy x y w h
    read -r wx wy < <(winat)
    read -r x y w h _ < <(ask rect headerShuffle)
    click "$((wx + x + w / 2))" "$((wy + y + h / 2))"
    settle 1.5
}

# the click leaves Shuffle all focused
shuffleAll
expect "playing after the click" "$(state)" "playing"
key -k space
expect "space after a click pauses" "$(state)" "paused"

# Shift+Tab goes to the back button, so Space leaves the page and doesn't resume
route=$(ask route)
key -M shift -k Tab -m shift
key -k space
expect "space on a Tab-focused button is the button's" "$(state)" "paused"
[ "$(ask route)" != "$route" ] && n=left || n=stayed
expect "space presses the Tab-focused button" "$n" "left"
go tracks
# a click takes the focus back from the Tab-focused button
shuffleAll

dp pause >/dev/null
sleep 0.5
p=$(pos)
key -k Right
expect "right seeks forward" "$(pos)" "$((p + 5))"
key -k Left
expect "left seeks back" "$(pos)" "$p"

t=$(track)
key -M ctrl -k Right -m ctrl
settle 1
[ "$(track)" != "$t" ] && n=changed || n=same
expect "ctrl+right changes the track" "$n" "changed"

# held Right stops short of the end, so the track stays. A track is 20 s long
t=$(track)
for _ in 1 2 3 4 5; do key -k Right; done
expect "right stops short of the end" "$(track)" "$t"

# stopped, the player keeps its current track but refuses seeks, so the arrows send none
dp stop >/dev/null
sleep 1
L="$XDG_STATE_HOME/dmusic/ui.log"
from=$(logmark "$L")
key -k Right
key -k Left
expect "arrows send no seek when stopped" "$(logsince "$L" "$from" | grep -c 'player.seek')" "0"
dp resume >/dev/null
sleep 1.5
dp pause >/dev/null
sleep 0.5

key -k f
expect "f opens the view" "$(view)" "true"
key -k f
expect "f closes the view" "$(view)" "false"

go tracks
ui focusSearch
settle 1
t=$(track)
s=$(state)
p=$(pos)
key -k f -k space -k x
key -k Left
key -k y
expect "typing keys stay in the field" "$(ask searchText | tr -d '\n')" "f yx"
key -M ctrl -k Left -m ctrl
expect "ctrl+left in the field" "$(track)" "$t"
expect "state kept in the field" "$(state)" "$s"
expect "position kept in the field" "$(pos)" "$p"
expect "view kept in the field" "$(view)" "false"
key -k Escape
key -k Escape

# Down or Enter in the search field moves the focus into the results, the arrows move between them, Up from the
# first one and Escape go back to the field, and Enter on a result opens it. The results: the top result, five
# track rows, the album tile.
focusName() { ask focusName | tr -d '\n'; }
inField() { case "$(ask focused)" in *TextField*) echo yes ;; *) echo "no: $(ask focused)" ;; esac; }
go search
ui focusSearch
settle 1
for c in T e s t " " A l b u m; do
    key "$c"
done
settle 1.5
shot keys-search
key -k Down
top=$(focusName)
expect "down from the search field focuses the first result" "${top%%,*}" "Test Album"
key -k Down
expect "down moves to the next line" "$(focusName)" "Track 1, Test Artist"
key -k Down
expect "down again" "$(focusName)" "Track 2, Test Artist"
key -k Up
expect "up moves to the line above" "$(focusName)" "Track 1, Test Artist"
key -k Right
expect "right on a line of one keeps the focus" "$(focusName)" "Track 1, Test Artist"
for _ in 1 2 3 4 5; do key -k Down; done
n=$(focusName)
[ "${n%%,*}" = "Test Album" ] && [ "$n" != "$top" ] && n=tile
expect "down from the last track row reaches the album tile" "$n" "tile"
key -k Escape
expect "escape on a result goes back to the field" "$(inField)" "yes"
key -k Down
key -k Up
expect "up from the first result goes back to the field" "$(inField)" "yes"
expect "the query stays" "$(ask searchText | tr -d '\n')" "Test Album"
key -k Return
settle 1
n=$(focusName)
expect "enter in the search field moves into the results" "${n%%,*}" "Test Album"
expect "enter in the search field keeps the route" "$(ask route | tr -d '\n')" "search/"
# Enter typed right behind the text, before its results came: the move waits for them
key -k Escape
key -k BackSpace
wtype m -k Return
settle 1.5
n=$(focusName)
expect "enter before the results moves into them once they came" "${n%%,*}" "Test Album"
key -k Return
settle 1
expect "Enter on the focused result opens it" "$(ask route | tr -d '\n')" "album/$(ask albumId "Test Album" | tr -d '\n')"
go tracks

# one key at a time, or a pair like Space and Ctrl+Space would cancel out
covered() {
    expand false
    s=$(state)
    key -k space
    expect "space under $1" "$(state)" "$s"
    key -k f
    expect "f under $1" "$(view)" "false"
    p=$(pos)
    key -k Right
    expect "right under $1" "$(pos)" "$p"
    p=$(pos)
    key -k Left
    expect "left under $1" "$(pos)" "$p"
    t=$(track)
    key -M ctrl -k Right -m ctrl
    expect "ctrl+right under $1" "$(track)" "$t"
    t=$(track)
    key -M ctrl -k Left -m ctrl
    expect "ctrl+left under $1" "$(track)" "$t"
    s=$(state)
    key -M ctrl -k space -m ctrl
    expect "ctrl+space under $1" "$(state)" "$s"
}

element sleep bar
settle 1
covered "a dialog"
key -k Escape
shot keys

# the seekbar reached by Tab: Space stays the player's, the arrows are the bar's
dp pause >/dev/null
sleep 0.5
for _ in $(seq 1 40); do
    [ "$(ask focusRole | tr -d '\n')" = 51 ] && break
    wtype -M shift -k Tab -m shift
    sleep 0.1
done
expect "Tab reaches the seekbar" "$(ask focusRole | tr -d '\n')" "51"
key -k Right
p=$(pos)
key -k Left
[ "$(pos)" -lt "$p" ] && n=back || n=same
expect "left on the seekbar" "$n" "back"
key -k space
expect "space on the seekbar" "$(state)" "playing"

for s in Ctrl+Left Ctrl+Right Ctrl+Space Alt+Left Alt+Right; do
    expect "$s can't be a search shortcut" "$(ask shortcutFree "$s" | tr -d '\n')" "false"
done

# the full view: the arrows still seek, Escape closes it
go tracks
expand true
dp pause >/dev/null
# the tracks are short, and near the end there is nothing to skip
dp seek 5 >/dev/null
sleep 0.5
p=$(pos)
key -k Right
expect "right in the full view" "$(pos)" "$((p + 5))"
key -k Escape
expect "escape closes the full view" "$(view)" "false"
# beside the player an open panel is part of the view, so Escape closes the view and the panel is back with it
expand true
clickunder fullControls Lyrics
settle 1
expect "the lyrics button opens its panel" "$(ask viewPane | tr -d '\n')" "lyrics"
key -k Escape
expect "escape with the panel beside the player closes the full view" "$(view)" "false"
expand true
clickunder fullControls Lyrics
settle 1
key -k Escape

# the bar's volume button: the slider takes the focus and the page stays put
go albums
go tracks
clickrect volumeButton
settle 1
shot keys-volume
expect "the volume button opens the slider" "$(ask focusName | tr -d '\n')" "Volume"
wtype -M alt -k Left -m alt
settle 0.8 150
expect "alt+left under the volume panel" "$(ask route | tr -d '\n')" "tracks/"
key -k f
expect "f under the volume panel" "$(view)" "false"
key -k Escape

dp pause >/dev/null
go tracks

# the Settings entry at the foot of each rail, and the header's button beside a bar, is a Tab stop and Enter opens
# Settings, with title bars on and off. A bottom bar without title bars holds it as an entry: End, then Enter.
for bars in true false; do
    ui titleBars $bars
    for style in rail railLabels top bottom; do
        target=*headerSettings*
        case $style-$bars in
        # the top bar keeps the title bars on
        top-false) continue ;;
        bottom-false) target=*bottomNavigation* ;;
        rail*) target=*railSettings* ;;
        esac
        case $style in
        top | bottom)
            ui pref navBarPosition "\"$style\""
            ui navStyle bar
            ;;
        *) ui navStyle $style ;;
        esac
        settle 1
        go tracks
        reached=no
        for _ in $(seq 1 120); do
            wtype -k Tab
            sleep 0.05
            f=$(ask focused)
            case "$f" in $target) reached=yes && break ;; esac
        done
        fact_last=$f
        echo "last focus $style $bars: $fact_last" >>"$W/out/facts.txt"
        expect "$style, title bars $bars: Tab reaches the Settings entry" "$reached" "yes"
        [ "$style-$bars" = bottom-false ] && key -k End
        shot keys-$style-$bars-settings
        key -k Return
        settle 2
        expect "$style, title bars $bars: Enter on the Settings entry opens settings" "$(hyprctl clients -j | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)))')" "2"
        hyprctl dispatch 'hl.dsp.window.close()' >/dev/null
        settle 1
    done
done
ui navStyle auto
ui titleBars true
settle 1
go tracks

# a track row's menu: Escape closes it and f works again, Space picks the highlighted entry
queue_size() { rpc queue.list '{}' | python3 -I -c 'import json, sys; print(len(json.load(sys.stdin)["result"]["items"]))'; }
row_menu() {
    local x y wx wy last=
    # the rows move down once the column headers are in
    for _ in $(seq 20); do
        read -r x y < <(ask trackPoint)
        [ "$x $y" = "$last" ] && break
        last="$x $y"
        sleep 0.4
    done
    read -r wx wy < <(winat)
    rclick "$((wx + x))" "$((wy + y))"
}
row_menu
settle 1
shot keys-menu
covered "a menu"
key -k Escape
key -k f
expect "escape closes the menu and f works again" "$(view)" "true"
key -k f

before="$(track) $(state) $(queue_size)"
row_menu
settle 1
key -k Down
key -k space
settle 1
after="$(track) $(state) $(queue_size)"
expect "space picks the highlighted entry" "$([ "$after" != "$before" ] && echo changed)" "changed"

# widened with a search result focused on a narrow window: the result keeps the focus and Space is its own
main='window="title:^(Dux Music)$"'
hyprctl dispatch "hl.dsp.window.float({action=\"set\", $main})" >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=700, y=900, $main})" >/dev/null
settle 2
headerField() { [ -n "$(ask rect headerSearchField)" ]; }
noHeaderField() { ! headerField; }
wait_until "the header field gives way when narrowed" 5 noHeaderField
go search
expect "narrow: the search page keeps the query" "$(ask searchText | tr -d '\n')" "Test Album"
ui focusSearch
settle 0.5
key -k Down
n=$(ask focusName | tr -d '\n')
expect "narrow: down focuses the first result" "${n%%,*}" "Test Album"
hyprctl dispatch "hl.dsp.window.resize({x=1600, y=1000, $main})" >/dev/null
wait_until "the header field shows when widened" 5 headerField
settle 1
n=$(ask focusName | tr -d '\n')
expect "widened: the result keeps the focus" "${n%%,*}" "Test Album"
key -k space
expect "widened: space stays out of the header field" "$(ask objectText headerSearchField | tr -d '\n')" "Test Album"
expect "widened: space opens the focused result" "$(ask route | tr -d '\n')" "album/$(ask albumId "Test Album" | tr -d '\n')"
shot keys-widened

# Two more albums of Test Artist: Left and Right between the tiles of a line, on the summary and on the albums
# group's page, and Down through a group's tracks keeps the focused row in view.
for name in "Test Two" "Test Three"; do
    mkdir -p "$W/music/Test Artist/$name"
    for i in 1 2 3 4 5 6; do
        ffmpeg -loglevel error -i "$W/music/Test Artist/Test Album/1.flac" -c copy -metadata title="$name $i" \
            -metadata album="$name" -metadata track="$i" "$W/music/Test Artist/$name/$i.flac" </dev/null
    done
done
library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)[0]["id"] if isinstance(d, dict) else d[0]["id"])')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
scanned() { [ -n "$(ask albumId "Test Three" | tr -d '\n')" ]; }
wait_until "the scan of the new albums" 30 scanned
albumName() { case "${1%%,*}" in "Test Album" | "Test Two" | "Test Three") echo "${1%%,*}" ;; esac; }
go search
ui focusSearch
settle 0.5
key -M ctrl -k a -m ctrl
key -k BackSpace
for c in T e s t; do
    key "$c"
done
settle 1.5
popup() { [ -n "$(ask rect searchPopup | tr -d '\n')" ] && echo shown || echo none; }
expect "the results take the suggestions' place" "$(popup)" none
key -k Down
expect "down opens the suggestions again" "$(popup)" shown
expect "and moves into them, the focus stays in the field" "$(inField)" yes
key -k Escape
expect "escape closes the suggestions" "$(popup)" none
expect "and keeps the text" "$(ask searchText | tr -d '\n')" Test
key -k Down
top=$(focusName)
first=""
for _ in $(seq 1 12); do
    key -k Down
    n=$(focusName)
    [ "$n" != "$top" ] && first=$(albumName "$n") && [ -n "$first" ] && break
done
shot keys-tiles
expect "down reaches the album tiles" "$([ -n "$first" ] && echo yes)" yes
# Down lands on the tile nearest the row it left, the last one here: the line's other tiles are to its left
key -k Left
second=$(albumName "$(focusName)")
expect "left moves to the tile beside it" "$([ -n "$second" ] && [ "$second" != "$first" ] && echo yes)" yes
key -k Right
expect "right moves back" "$(albumName "$(focusName)")" "$first"

ui open search albums
wait_until "the albums group page" 10 ask_is "search/albums" route
settle 1
ui focusSearch
key -k Down
first=$(albumName "$(focusName)")
expect "down on a group page focuses its first tile" "$([ -n "$first" ] && echo yes)" yes
key -k Right
second=$(albumName "$(focusName)")
expect "right on a group page moves to the next tile" "$([ -n "$second" ] && [ "$second" != "$first" ] && echo yes)" yes
shot keys-group

ui open search tracks
wait_until "the tracks group page" 10 ask_is "search/tracks" route
settle 1
ui focusSearch
for _ in $(seq 1 20); do key -k Down; done
expect "down far into a group scrolls the page" "$(awk -v o="$(ask offset | tr -d '\n')" 'BEGIN { print (o > 0) ? "yes" : "no" }')" yes
expect "the focused row is in view" "$(ask focusInView | tr -d '\n')" true
shot keys-scrolled

# inline settings take the keys: Space types in their search field, Escape clears it, then closes them
dp play "$W/music" >/dev/null
settle 1
ui pref settingsWindow '"inline"'
ui settings general
settle 1.5
s=$(state)
key -k space
expect "space in inline settings stays in their search field" "$(state)" "$s"
key -k Escape
expect "the first Escape clears the field" "$(ask settingsPage | tr -d '\n')" general
key -k Escape
expect "the second Escape closes inline settings" "$(ask settingsPage | tr -d '\n')" ""
ui pref settingsWindow '"window"'

# the separate Settings window keeps its keys: the main window behind it doesn't seek, toggle, open the full view or go back
dp pause >/dev/null
dp seek 5 >/dev/null
sleep 0.5
go tracks
route=$(ask route | tr -d '\n')
s=$(state)
p=$(pos)
ui settings nowplaying/view
settle 2
expect "a sub-page of Settings is open" "$([ -n "$(ask settingsSub)" ] && echo yes)" yes
key -M alt -k Left -m alt
expect "alt+left in Settings leaves its sub-page" "$(ask settingsSub | tr -d '\n')" ""
expect "alt+left in Settings keeps the main window's page" "$(ask route | tr -d '\n')" "$route"
ui settingsFocusSearch
settle 0.5
field=$(ask settingsFocusName | tr -d '\n')
key -k Tab
expect "Tab leaves the settings search field" "$([ "$(ask settingsFocusName | tr -d '\n')" != "$field" ] && echo yes)" yes
key -k Right
expect "right in Settings doesn't seek" "$(pos)" "$p"
key -k Left
expect "left in Settings doesn't seek" "$(pos)" "$p"
key -k f
expect "f in Settings doesn't open the full view" "$(view)" "false"
key -k space
expect "space in Settings doesn't toggle playback" "$(state)" "$s"
key -M ctrl -k f -m ctrl
expect "ctrl+f in Settings reaches its search field" "$(ask settingsFocusName | tr -d '\n')" "$field"
ui closeSettings
settle 1

# a selection follows its tracks: move the selected row, then Remove takes that track and no other
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
refs=$(rpc browse.tracks "{\"library\":\"$library\"}" | jsonq 'json.dumps([{"library": x["library"], "id": x["id"]} for x in (d.get("tracks", d) if isinstance(d, dict) else d)[:6]])')
list=$(rpc localPlaylists.create "{\"name\":\"Keys\",\"tracks\":$refs}" | jsonq 'd["id"]')
stored() { rpc localPlaylists.get "{\"id\":\"$list\"}" | jsonq '" ".join(t["id"] for t in d.get("tracks", d.get("items", [])))'; }
ui open playlist ":$list"
settle 2
before=$(stored)
read -r x y w h <<<"$(ask trackRows | sed -n 3p | cut -d'|' -f2)"
read -r wx wy < <(winat)
click "$((wx + x + w / 2))" "$((wy + y + h / 2))"
settle 1
dp pause >/dev/null
key -k Menu
ask menuTrigger Select >/dev/null
settle 1
key -M ctrl -k Down -m ctrl
expect "ctrl+down moves the selected row" "$([ "$(stored)" != "$before" ] && echo yes)" yes
pointer m "$((wx + 2))" "$((wy + 2))"
settle 0.5
clicknamed "Remove from playlist"
settle 1.5
expect "Remove takes the selected track" "$(stored)" "$(python3 -I -c 'import sys; a = sys.argv[1].split(); del a[2]; print(" ".join(a))' "$before")"
shot keys-selection

# playlist import and folders: the two dialogs and the fields keep the keys, and the check page works by keyboard
named() { [ -n "$(ask namedAll "$1")" ]; }
gone() { [ -z "$(ask namedAll "$1")" ]; }
text() { [ -n "$(ask textPoint "$1")" ]; }
notext() { [ -z "$(ask textPoint "$1")" ]; }
clicktext() {
    local x y rest
    read -r x y rest <<<"$(ask textPoint "$1")"
    wclick "$x" "$y"
}
job() { rpc imports.status '{}' | jsonq 'd["state"]'; }
folders() { rpc playlistFolders.list '{}' | jsonq '",".join(f["name"] for f in d)'; }
playlists() { rpc localPlaylists.list '{}' | jsonq '",".join(sorted(p["name"] for p in d))'; }
mkdir -p "$W/imports"
python3 -I -c 'import json, sys
def song(t, a, b): return {"track": {"trackName": t, "artistName": a, "albumName": b}}
json.dump({"playlists": [{"name": "One", "items": [song("Track 1", "Test Artist", "Test Album"), song("Never Recorded", "Nobody", "Nothing")]},
    {"name": "Two", "items": [song("Track 2", "Test Artist", "Test Album")]}]}, open(sys.argv[1], "w"))' "$W/imports/Playlist1.json"
choose_file() {
    go playlists
    clicknamed Import
    wait_until "the path prompt" 10 named Cancel
    settle 1
    wtype -M ctrl -k a -m ctrl
    wtype "$W/imports/Playlist1.json"
    wtype -k Return
    wait_until "the choice of playlists" 30 named "Match songs"
    settle 1
}
# paused, or the position moves between two looks at it
dp play "$W/music" >/dev/null
dp pause >/dev/null
dp seek 5 >/dev/null
settle 1
choose_file
shot keys-import-choose
covered "the choice of playlists"
key -k Escape
wait_until "the choice to close" 10 gone "Match songs"
expect "Escape drops the import" "$(job)" ""
choose_file
key -k Return
wait_until "the check page" 60 named "Import 2 songs"
expect "Enter matches the songs" "$(ask route | tr -d '\n')" "import/"
settle 1
clicktext "Never Recorded"
wait_until "the choices" 10 text "Leave out"
settle 1
clicktext "Search by title or artist"
settle 1
field=$(ask focused)
s=$(state)
key -k f -k space -k x
expect "typing keys stay in the song's search" "$(state) $(view)" "$s false"
key -k Return
settle 1.5
expect "the song's search keeps the focus after Enter" "$(ask focused)" "$field"
shot keys-import-search
key -k Escape
wait_until "Escape to close the row" 10 notext "Leave out"
expect "Escape keeps the check page" "$(ask route | tr -d '\n')" "import/"
reached=no
for _ in $(seq 1 60); do
    key -k Tab
    [ "$(ask focusName | tr -d '\n')" = "Import 2 songs" ] && reached=yes && break
done
expect "Tab reaches the Import button" "$reached" yes
key -k Return
imported() { [ "$(playlists)" = "Keys,One,Two" ]; }
wait_until "the playlists" 30 imported
move_to_folder() {
    go playlists
    settle 1
    local x y rest wx wy
    read -r x y rest <<<"$(ask tilePoint playlist One)"
    read -r wx wy < <(winat)
    rclick "$((wx + x))" "$((wy + y))"
    settle 1
    ask menuTrigger "Move to folder…" >/dev/null
    wait_until "the folder dialog" 10 named "Create and move"
    settle 1
}
move_to_folder
shot keys-folder-dialog
covered "the folder dialog"
key -k Escape
wait_until "the folder dialog to close" 10 gone "Create and move"
expect "Escape makes no folder" "$(folders)" ""
move_to_folder
wtype "Trips"
key -k Return
made() { [ "$(folders)" = Trips ]; }
wait_until "the folder" 20 made
expect "Enter makes the folder" "$(folders)" Trips

# The shortcuts page: change a key, use it in both windows, a taken key is refused, Backspace removes, a plain letter
# stays in a text field, and reset brings the defaults back.
S="Dux Music Settings"
stored() { ask prefValue shortcuts | tr -d '\n'; }
field() { # OBJECTNAME: clicks it in the settings window
    local x y w h
    ask settingsReveal "$1" >/dev/null
    settle 0.5
    read -r x y w h _ < <(ask rect "$1")
    wclick "$((x + w / 2))" "$((y + h / 2))" "$S"
    settle 0.5
}
mini() { ask miniState | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[sys.argv[1]])' "$1"; }
dp play "$W/music" >/dev/null
settle 1
go tracks
ui settings general
settle 2
ask settingsReveal shortcutsLink >/dev/null
settle 0.5
shot keys-shortcuts-link
ask press "Keyboard shortcuts" 0 >/dev/null
settle 2
expect "the sub-page opens" "$(ask settingsSub | tr -d '\n')" "Keyboard shortcuts"
shot keys-shortcuts
field shortcut-playPause
shot keys-shortcuts-recording
key k
expect "a new key is stored" "$(stored)" '{"playPause":"K"}'
t=$(track)
field shortcut-next
key -M ctrl -k Left -m ctrl
expect "a taken combination is refused" "$(stored)" '{"playPause":"K"}'
expect "a key pressed for the field acts nowhere else" "$(track)" "$t"
shot keys-shortcuts-refused
field shortcut-miniPlayer
key m
field shortcut-fullView
key -k BackSpace
expect "Backspace removes a shortcut" "$(stored)" '{"playPause":"K","miniPlayer":"M","fullView":""}'
field shortcut-volumeUp
key -k Escape
expect "Escape leaves the field and the page" "$(ask settingsSub | tr -d '\n') $(stored)" 'Keyboard shortcuts {"playPause":"K","miniPlayer":"M","fullView":""}'
shot keys-shortcuts-changed
ui closeSettings
settle 1.5

s=$(state)
key k
[ "$(state)" != "$s" ] && n=toggled || n=same
expect "the new key plays and pauses" "$n" toggled
s=$(state)
key -k space
expect "the old key does nothing" "$(state)" "$s"
key f
expect "the removed key does nothing" "$(view)" "false"
go tracks
ui focusSearch
settle 0.5
s=$(state)
key k
key m
expect "letters with a shortcut are typed into a field" "$(ask searchText | tr -d '\n')" km
expect "and do nothing else" "$(state) $(mini shown)" "$s False"
key -k Escape
key -k Escape
go tracks
key m
settle 1.5
expect "the changed mini player key opens it" "$(mini shown)" True
s=$(state)
key k
[ "$(state)" != "$s" ] && n=toggled || n=same
expect "the new key works in the mini player" "$n" toggled
key m
settle 1.5
expect "and the mini player key leads back" "$(mini mainShown)" True

ui settings general/shortcuts
settle 2
field shortcutReset-playPause
expect "reset brings one default back" "$(stored)" '{"miniPlayer":"M","fullView":""}'
ask press "Reset all" 0 >/dev/null
settle 1
expect "reset all brings every default back" "$(stored)" '{}'
shot keys-shortcuts-reset
ui closeSettings
settle 1
s=$(state)
key -k space
[ "$(state)" != "$s" ] && n=toggled || n=same
expect "space plays and pauses again" "$n" toggled

# the actions that come without a key
ui pref shortcuts '{"volumeUp":"U","volumeDown":"J","shuffle":"H","repeat":"R","favorite":"L"}'
settle 0.5
go tracks
volume() { status 'd["volume"]'; }
v=$(volume)
key j
[ "$(volume)" -lt "$v" ] && n=lower || n=same
expect "volume down" "$n" lower
key u
expect "volume up" "$(volume)" "$v"
v=$(status 'd["shuffle"]')
key h
expect "shuffle" "$([ "$(status 'd["shuffle"]')" != "$v" ] && echo changed)" changed
v=$(status 'd["repeat"]')
key r
expect "repeat" "$([ "$(status 'd["repeat"]')" != "$v" ] && echo changed)" changed
liked() { status 'd["track"].get("favorite", False)'; }
v=$(liked)
key l
settle 1
expect "favorite" "$([ "$(liked)" != "$v" ] && echo changed)" changed
ui pref shortcuts '{}'

# keys that need care. An umlaut records and fires, a key without a name says so
ui settings general/shortcuts
settle 2
field shortcut-volumeDown
key -k adiaeresis
field shortcut-volumeUp
key -k ssharp
expect "umlaut and eszett are recorded" "$(stored)" '{"volumeDown":"Ä","volumeUp":"ß"}'
field shortcut-shuffle
key -k dead_acute
expect "a dead key is not stored" "$(stored)" '{"volumeDown":"Ä","volumeUp":"ß"}'
# AltGr+M and y with dots record as characters no shortcut ever fires on
for k in mu ydiaeresis; do
    field shortcut-shuffle
    key -k "$k"
    expect "$k is not stored" "$(stored)" '{"volumeDown":"Ä","volumeUp":"ß"}'
done
shot keys-shortcuts-unusable
ui closeSettings
settle 1
go tracks
v=$(volume)
key -k adiaeresis
[ "$(volume)" -lt "$v" ] && n=lower || n=same
expect "the umlaut fires" "$n" lower
key -k ssharp
expect "the eszett fires" "$(volume)" "$v"

# the keypad's Enter is Return
ui pref shortcuts '{"volumeDown":"Return"}'
settle 0.5
go tracks
v=$(volume)
key -k KP_Enter
[ "$(volume)" -lt "$v" ] && n=lower || n=same
expect "keypad Enter fires a Return shortcut" "$n" lower

# a function key works from the settings window
ui pref shortcuts '{"playPause":"F5"}'
ui settings general
settle 2
s=$(state)
key -k F5
[ "$(state)" != "$s" ] && n=toggled || n=same
expect "F5 from the settings window" "$n" toggled
ui closeSettings
settle 1

# the keyboard's Back key, with Back on a letter and the focus in a field
ui pref shortcuts '{"back":"B","miniPlayer":"Ctrl+Del"}'
go albums
go tracks
ui focusSearch
settle 0.5
key -k XF86Back
expect "the Back key from a field" "$(ask route | tr -d '\n')" "albums/"

# a key that edits a field's text fires nothing there
go tracks
ui focusSearch
settle 0.5
key -M ctrl -k Delete -m ctrl
settle 1
expect "Ctrl+Del in a field" "$(mini shown)" False
key -k Escape

# a search moved to a key that edits text still works from the page's search field
for k in k u; do
    ui pref shortcuts "{\"searchAll\":\"Ctrl+${k^^}\"}"
    go tracks
    ui focusSearch
    settle 0.5
    key -M ctrl -k "$k" -m ctrl
    settle 1
    expect "Ctrl+${k^^} from the page's search field" "$(ask route | tr -d '\n')" "search/"
    key -k Escape
done
ui pref shortcuts '{}'

# Ctrl+Down keeps moving a playlist row when a shortcut has it
ui pref shortcuts '{"volumeDown":"Ctrl+Down"}'
ids() { rpc localPlaylists.get "{\"id\":\"$list\"}" | jsonq '" ".join(t["id"] for t in d.get("tracks", d.get("items", [])))'; }
ui open playlist ":$list"
settle 2
read -r x y w h <<<"$(ask trackRows | sed -n 2p | cut -d'|' -f2)"
read -r wx wy < <(winat)
click "$((wx + x + w / 2))" "$((wy + y + h / 2))"
settle 1
dp pause >/dev/null
before=$(ids)
v=$(volume)
key -M ctrl -k Down -m ctrl
expect "ctrl+down still moves the row" "$([ "$(ids)" != "$before" ] && echo yes)" yes
expect "and leaves the volume" "$(volume)" "$v"
ui pref shortcuts '{}'

# a shortcut on an eszett is read back after the app restarts
ui pref shortcuts '{"volumeDown":"ß"}'
settle 1
dp restart >/dev/null 2>&1
sleep 3
wait_until "a window to answer after the restart" 20 sh -c 'DMUSIC_LOG_LEVEL=warn dmusic-dev qs ipc -p "$0" call headless route' "$W/tree"
settle 3
expect "the shortcut is still set" "$(stored)" '{"volumeDown":"ß"}'
go tracks
v=$(volume)
key -k ssharp
[ "$(volume)" -lt "$v" ] && n=lower || n=same
expect "the eszett fires after a restart" "$n" lower
ui pref shortcuts '{}'

[ "$failed" = 0 ]
