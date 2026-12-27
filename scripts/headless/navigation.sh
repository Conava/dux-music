# headless-timing: click timing, which a loaded machine fails; runs alone
# Back and forward from the keyboard and the mouse side buttons, with and without the full view open, the navigation
# entry a page without its own lights up.
# Real keys through wtype and a virtual pointer. Fails when a route or an entry is wrong.
failed=0
expect() {
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $3" >>"$W/out/facts.txt"
    else
        echo "FAIL $1: wanted '$3', got '$2'" | tee -a "$W/out/facts.txt"
        failed=1
    fi
}
route() { ask route | tr -d '\n'; }
view() { ask nowPlaying | tr -d '\n'; }
# A press can land late on a loaded machine: wait for the state, then settle and read it again, so one step too many
# still shows. A press that never lands fails the run after 5 s.
expect_route() {
    wait_until "$1: the route $2" 5 ask_is "$2" route
    settle 0.5 150
    expect "$1" "$(route)" "$2"
}
expect_view() {
    wait_until "$1: the full view $2" 5 ask_is "$2" nowPlaying
    settle 0.5 150
    expect "$1" "$(view)" "$2"
}
alt() { wtype -M alt -k "$1" -m alt; settle 0.8 150; }

# the pointer in the window gives it the keyboard focus
pointer m 1278 720
sleep 0.2
pointer m 1280 720
sleep 0.5
dp play "$W/music" >/dev/null
sleep 2
# a playing track redraws the window every frame, which settle can't tell from motion
dp pause >/dev/null

# the first entry deleted with no history to go back to, by Delete page in the options sheet and the dialog's Delete
ui editFirstView
settle 2
# the custom page rows end the sheet
pointer m 1280 1000
pointer w 40
sleep 0.5
clicknamed "Delete page"
settle 1.5
clicknamed "Delete"
settle 1.5
shot deleted-first
expect_route "deleting the first entry opens the next" "home/"
pointer m 1280 720
sleep 0.5

go tracks
go albums
alt Left
expect_route "alt+left" "tracks/"
alt Right
expect_route "alt+right" "albums/"

pointer b
settle 0.8 150
expect_route "side button back" "tracks/"
pointer f
settle 0.8 150
expect_route "extra button forward" "albums/"

# a real mouse holds the button for a while and moves a little: one action on release either way
held() {
    # the pointer helper returns at once, so wait out the hold too
    wait=$(awk "BEGIN { print $1 / 1000 }")
    go tracks
    go albums
    pointer b "$1" "$2"
    sleep "$wait"
    settle 0.8 150
    expect_route "side button back, $3" "tracks/"
    go tracks
    go albums
    alt Left
    pointer f "$1" "$2"
    sleep "$wait"
    settle 0.8 150
    expect_route "extra button forward, $3" "albums/"
}
held 1000 0 "held 1 s"
held 300 20 "moved 20 px"
pointer m 1280 720
sleep 0.3

alt Left
go history
alt Right
expect_route "forward after a new page" "history/"

go tracks
go albums
expand true
alt Left
expect_view "alt+left closes the view" "false"
expect_route "alt+left keeps the route" "albums/"
alt Right
expect_view "alt+right reopens the view" "true"
expect_route "alt+right reopens it on the page" "albums/"
pointer b
settle 0.8 150
expect_view "side button closes the view" "false"
expect_route "side button keeps the route" "albums/"
pointer b
settle 0.8 150
expect_route "side button then moves" "tracks/"
alt Right
expect_route "forward to the page the view closed on" "albums/"
expect_view "forward to the page leaves the view closed" "false"
pointer f
settle 0.8 150
expect_view "extra button then reopens the view" "true"
expect_route "extra button reopens it on the page" "albums/"
wtype -k Escape
settle 0.8 150
expect_view "escape closes the view" "false"
alt Right
expect_view "forward after escape leaves the view closed" "false"
expand true
alt Left
go history
alt Right
expect_view "forward after a new page leaves the view closed" "false"

ui entry 0
settle 1
expand true
alt Left
expect_view "view closed, no history" "false"

go tracks
alt Left
expand true
alt Right
expect_view "forward closes the view" "false"
expect_route "forward from the view moves" "tracks/"

# a playlist deleted from another page leaves both stacks
playlist() { rpc localPlaylists.create "{\"name\":\"$1\"}" | python3 -I -c 'import json, sys; print(":" + json.load(sys.stdin)["result"]["id"])'; }
behind=$(playlist Behind)
ahead=$(playlist Ahead)
sleep 1
go history
ui open playlist "$behind"
settle 1
go albums
ui deletePlaylist "$behind"
settle 1
alt Left
expect_route "back skips a deleted playlist" "history/"

ui open playlist "$ahead"
settle 1
go albums
alt Left
alt Left
ui deletePlaylist "$ahead"
settle 1
alt Right
expect_route "forward skips a deleted playlist" "albums/"

# what the deleted page separated is one step: equal neighbours and a top equal to the current route make no dead press
twice=$(playlist Twice)
sleep 1
go tracks
go history
ui open playlist "$twice"
settle 1
go history
go albums
ui deletePlaylist "$twice"
settle 1
alt Left
expect_route "back to the route around a deleted playlist" "history/"
alt Left
expect_route "back past the route around a deleted playlist" "tracks/"

top=$(playlist Top)
sleep 1
go history
go tracks
ui open playlist "$top"
settle 1
go tracks
ui deletePlaylist "$top"
settle 1
alt Left
expect_route "back from the route around a deleted playlist" "history/"

ahead2=$(playlist Ahead2)
sleep 1
go history
go tracks
ui open playlist "$ahead2"
settle 1
go tracks
go albums
alt Left
alt Left
alt Left
alt Left
expect_route "four steps back" "history/"
ui deletePlaylist "$ahead2"
settle 1
alt Right
expect_route "forward to the route around a deleted playlist" "tracks/"
alt Right
expect_route "forward past the route around a deleted playlist" "albums/"

# Alt+Left a few ms after a layout write, while the playlist page still rebuilds for it
pinned=$(playlist Pinned)
shown=$(playlist Shown)
sleep 1
for d in 22 24 26 28 30 32 34 36; do
    go albums
    ui open playlist "$shown"
    settle 0.6 120
    ui togglePin "$pinned" &
    writer=$!
    wtype -s "$d" -M alt -k Left -m alt
    wait "$writer"
    expect_route "alt+left $d ms after a layout write" "albums/"
done
ui deletePlaylist "$pinned"
ui deletePlaylist "$shown"

go albums
element sleep bar
settle 1
before=$(route)
pointer b
settle 0.8 150
expect "side button under a dialog" "$(route)" "$before"
alt Left
expect "alt+left under a dialog" "$(route)" "$before"
wtype -k Escape
settle 1
shot navigation

# A dialog gives the focus back to what opened it, also through a dialog it opened: Add to playlist at 684,365 on the
# album page, New playlist by Tab and Space, which closes Add to playlist
focus() { ask focusName | tr -d '\n'; }
ui open album "$(ask albumId "Test Album" | tr -d '\n')"
settle 2
click 684 365
settle 1.5
wtype -k Tab
settle 0.5 150
wtype -k space
settle 1.5
wtype -k Escape
settle 1.2
expect "a closed dialog returns the focus to its opener" "$(focus)" "Add to playlist"

# Rename from a row's menu: the More button of the only playlist's row, then Rename
rpc localPlaylists.create '{"name":"Renamed"}' >/dev/null
go playlists
settle 1.5
read -r mx my mw mh < <(ask namedAll More | awk '$2 < 1000 { print; exit }')
# the playlist arrives after the page's empty state, whose taller header must leave no gap behind
read -r _ ey _ eh _ < <(ask namedAll "Page options" | head -1)
gap=$((my - ey - eh))
expect "a list that fills late starts under the page's header" "$([ "$gap" -lt 130 ] && echo yes || echo "no, $gap px below")" yes
wclick "$((mx + mw / 2))" "$((my + mh / 2))"
settle 1
clicknamed Rename
settle 1.2
wtype -k Escape
settle 1
expect "a prompt from a row menu returns the focus to the row" "$(focus)" "More"

# an emptied queue closes the full view and leaves forward nothing to open
go albums
expand true
alt Left
rpc queue.clear '{}' >/dev/null
sleep 1.5
alt Right
expect_view "forward with an empty queue opens no view" "false"
expect_route "forward with an empty queue stays on the page" "albums/"
dp play "$W/music" >/dev/null
sleep 2
expand true
rpc queue.clear '{}' >/dev/null
sleep 1.5
shot cleared
expect_view "clearing the queue closes the view" "false"

# A page without its own entry lights up the entry it was opened from, also after Back and Forward
lit() { ask navLit | tr -d '\n'; }
ui pinPage albums
album=$(ask albumId "Test Album" | tr -d '\n')
index() { ask navEntries | tr " " "\n" | grep -n "^page:$1\$" | cut -d: -f1; }
ui entry $(($(index home) - 1))
settle 1
go stats
expect "Statistics opened from Home lights Home" "$(lit)" "page:home"
ui open album "$album"
settle 1
expect "an album opened from there still lights Home" "$(lit)" "page:home"
go albums
expect "Albums lights itself" "$(lit)" "page:albums"
ui open album "$album"
settle 1
expect "an album opened from Albums lights Albums" "$(lit)" "page:albums"
go favorites
ui open album "$album"
settle 1
expect "the same album opened from Favorites lights Favorites" "$(lit)" "page:favorites"
alt Left
alt Left
expect_route "back to the album opened from Albums" "album/$album"
expect "back lights Albums for it again" "$(lit)" "page:albums"
alt Left
alt Left
alt Left
expect_route "back to Statistics" "stats/"
expect "back lights Home for Statistics again" "$(lit)" "page:home"
alt Right
expect "forward lights Home for the album opened from Statistics" "$(lit)" "page:home"
alt Right
alt Right
expect "forward lights Albums for the album opened from Albums" "$(lit)" "page:albums"

# a message of its own waits while an Undo is offered: it neither takes the button nor deletes what the Undo holds back
kept() { rpc localPlaylists.list '{}' | python3 -I -c 'import json, sys; print(sum(p["name"] == sys.argv[1] for p in json.load(sys.stdin)["result"]))' "$1"; }
toasted() { [ "$(ask mainShown "Downloaded 3 tracks" | tr -d '\n')" -gt 0 ]; }
undone=$(playlist "Keep me")
sleep 1
ui deletePlaylist "$undone"
ui toast "Downloaded 3 tracks"
settle 0.5 150
expect "an unrelated message leaves the Undo" "$([ -n "$(ask namedAll Undo)" ] && echo offered || echo gone)" offered
expect "and the deletion stays held" "$(kept "Keep me")" 1
clicknamed Undo
wait_until "the waiting message after Undo" 3 toasted
expect "Undo keeps the playlist" "$(kept "Keep me")" 1
sleep 5
late=$(playlist "Delete me")
sleep 1
ui deletePlaylist "$late"
ui toast "Downloaded 3 tracks"
wait_until "the waiting message once the Undo toast ends" 9 toasted
sleep 0.5
expect "the deletion is committed when its toast ends" "$(kept "Delete me")" 0

[ "$failed" = 0 ]
