# The app in German: the Language row switches it live. Screenshots of the main pages, the busiest settings pages, the
# full view, the track menu and the mini player at narrow widths: read them for cut off or wrapping texts. Needs SERVER=1.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
# client MATCH: "TITLE<tab>X,Y WxH" of the window whose title matches (main: neither settings nor mini player)
client() {
    hyprctl clients -j | python3 -I -c 'import json, re, sys
for c in json.load(sys.stdin):
    t = c["title"]
    kind = "settings" if "Einstellungen" in t or "Settings" in t else "mini" if "Mini" in t else "main"
    if kind == sys.argv[1] and c["mapped"]:
        print("%s\t%d,%d %dx%d" % (t, *c["at"], *c["size"]))
        break' "$1"
}
size() { # size KIND WIDTH HEIGHT
    local title win
    title=$(client "$1" | cut -f1)
    [ -n "$title" ] || return 0
    win="window=\"title:^$title\$\""
    [ "$(hyprctl clients -j | python3 -I -c 'import json, sys; print(any(c["title"] == sys.argv[1] and c["floating"] for c in json.load(sys.stdin)))' "$title")" = True ] ||
        hyprctl dispatch "hl.dsp.window.float({action=\"set\", $win})" >/dev/null
    hyprctl dispatch "hl.dsp.window.resize({x=$2, y=$3, $win})" >/dev/null
    hyprctl dispatch "hl.dsp.window.center({$win})" >/dev/null
    sleep 0.5
}
snap() { # snap KIND NAME
    local at
    settle 1.5 200
    at=$(client "$1" | cut -f2)
    if [ -z "$at" ]; then
        failed=1
        echo "FAIL $2: no $1 window" | tee -a "$W/out/facts.txt"
        return
    fi
    grim -g "$at" "$W/out/$2.png"
}

dp play "$W/music" >/dev/null 2>&1
sleep 2
dp pause >/dev/null 2>&1

# the row switches the language while the page stands
ui settings general
settle 2
fact "English first" "$(ask shown "Keep running in the background")" 1
ui pref language '"de"'
settle 1.5
fact "German right after picking it" "$(ask shown "Im Hintergrund weiterlaufen")" 1
fact "nothing English stays" "$(ask shown "Keep running in the background")" 0

for page in general appearance playback libraries; do
    ui settings "$page"
    sleep 0.3
    size settings 520 1400
    snap settings "settings-$page"
done
ui closeSettings
sleep 0.5
size main 640 900
for page in home albums tracks playlists search; do
    go "$page"
    snap main "page-$page"
done
go albums
expand true
snap main fullview
expand false
# under load a page can still be moving after the longest settle, and a click then misses its row
page_rests() { calm main 250 1 && [ -n "$(ask trackPoint)" ]; }
menu_up() { [ "$(ask menuEntries | tr -d '\n')" != "[]" ]; }
track_menu() {
    local x y wx wy
    wait_until "the page to rest with its tracks" 20 page_rests
    read -r x y < <(ask trackPoint)
    read -r wx wy < <(winat)
    rclick "$((wx + x))" "$((wy + y))"
    wait_until "the track menu" 10 menu_up
    settle 1
}
go tracks
settle 1.5
track_menu
snap main menu-track
fact "the menu offers adding to a playlist" "$(ask menuTrigger "Zu Playlist hinzufügen …")" true
snap main dialog-add-to-playlist
wtype -k Escape
settle 1

dp mini >/dev/null 2>&1
mini_up() { [ -n "$(client mini)" ]; }
wait_until "the mini player" 10 mini_up
sleep 1
size mini 340 536
snap mini narrow-mini
[ "$failed" = 0 ]
