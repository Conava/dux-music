# Player keys: Space, the arrows, Ctrl+Right and F after a click, in a text field, under a dialog and in the full view,
# the arrows from the search field into its results, and changing and resetting a shortcut.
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

dp play "$W/music" >/dev/null
go tracks

# the click leaves Shuffle all focused
read -r wx wy < <(winat)
read -r x y w h _ < <(ask rect headerShuffle)
click "$((wx + x + w / 2))" "$((wy + y + h / 2))"
settle
expect "playing after the click" "$(state)" "playing"
key -k space
expect "space after a click pauses" "$(state)" "paused"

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
dp pause >/dev/null

key -k f
expect "f opens the view" "$(view)" "true"
key -k f
expect "f closes the view" "$(view)" "false"

ui focusSearch
settle 0.5
t=$(track)
s=$(state)
p=$(pos)
key -k f -k space -k x
key -k Left
key -k y
expect "typing keys stay in the field" "$(ask searchText | tr -d '\n')" "f yx"
expect "track, state, position and view kept" "$(track) $(state) $(pos) $(view)" "$t $s $p false"
key -k Escape
key -k Escape

# from the search field into the results and back
focusName() { ask focusName | tr -d '\n'; }
go search
ui focusSearch
settle 0.5
for c in T e s t " " A l b u m; do
    wtype "$c"
done
settle 1.5
key -k Down
top=$(focusName)
expect "down from the search field focuses the first result" "${top%%,*}" "Test Album"
key -k Down
expect "down moves to the next line" "$(focusName)" "Track 1, Test Artist"
key -k Escape
case "$(ask focused)" in *TextField*) n=yes ;; *) n=no ;; esac
expect "escape on a result goes back to the field" "$n" "yes"
key -k Return
settle 1
key -k Return
settle 1
expect "Enter on a result opens it" "$(ask route | tr -d '\n')" "album/$(ask albumId "Test Album" | tr -d '\n')"
go tracks

element sleep bar
settle 1
before="$(track) $(state) $(pos) $(view)"
for k in space f Right Left; do
    key -k "$k"
done
expect "keys under a dialog act nowhere" "$(track) $(state) $(pos) $(view)" "$before"
shot keys-dialog
key -k Escape

# the full view: the arrows seek, Escape closes it
expand true
dp seek 5 >/dev/null
settle 0.5
p=$(pos)
key -k Right
expect "right in the full view" "$(pos)" "$((p + 5))"
key -k Escape
expect "escape closes the full view" "$(view)" "false"

# change a shortcut, use it, reset it
S="Dux Music Settings"
stored() { ask prefValue shortcuts | tr -d '\n'; }
go tracks
ui settings general/shortcuts
settle
ask settingsReveal shortcut-playPause >/dev/null
settle 0.5
read -r x y w h _ < <(ask rect shortcut-playPause)
wclick "$((x + w / 2))" "$((y + h / 2))" "$S"
settle 0.5
key k
expect "a new key is stored" "$(stored)" '{"playPause":"K"}'
shot keys-shortcuts
ui closeSettings
settle
s=$(state)
key k
[ "$(state)" != "$s" ] && n=toggled || n=same
expect "the new key plays and pauses" "$n" toggled
ui settings general/shortcuts
settle
ask press "Reset all" 0 >/dev/null
settle 1
expect "reset all brings every default back" "$(stored)" '{}'
ui closeSettings

[ "$failed" = 0 ]
