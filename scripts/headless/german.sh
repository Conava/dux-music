# The app in German: the Language row switches it live; every main page, every settings page, the full view, the mini
# player, the album, artist and playlist pages, the track menu and the common dialogs, and the first-run setup, each at the smallest window width and at a wide one. The
# screenshots are cut to the window, tall so a page shows whole: read them for cut off or wrapping texts.
# Run with SERVER=1.
# headless-timeout: 590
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

pages="general general/shortcuts appearance pages nowplaying nowplaying/bar nowplaying/view playback lyrics scrobble devices integrations online libraries downloads about"
for width in narrow wide; do
    if [ "$width" = narrow ]; then sw=520 mw=640; else sw=1100 mw=1400; fi
    for page in $pages; do
        ui settings "$page"
        sleep 0.3
        size settings "$sw" 1400
        snap settings "$width-settings-$(echo "$page" | tr '/' '-')"
    done
    ui closeSettings
    sleep 0.5
    size main "$mw" 1400
    for page in home albums artists tracks playlists favorites history stats genres search; do
        go "$page"
        snap main "$width-page-$page"
    done
    size main "$mw" 900
    go albums
    expand true
    snap main "$width-fullview"
    ui act pane lyrics
    snap main "$width-fullview-lyrics"
    ui act pane queue
    snap main "$width-fullview-queue"
    expand false
done

size main 640 900
go albums
ui customize bar
snap main narrow-dialog-customize
wtype -k Escape
settle 1
for kind in local subsonic; do
    ui addLibrary "$kind"
    snap main "narrow-dialog-add-$kind"
    wtype -k Escape
    settle 1
done

# the server's own pages, with a rule in each place
server=$(rpc libraries.list '{}' | python3 -I -c 'import json,sys
d = json.load(sys.stdin)
for l in (d.get("result", d) if isinstance(d, dict) else d):
    if l.get("kind") == "subsonic":
        print(l["id"]); break')
if [ -n "$server" ]; then
    rpc cache.addRule '{"kind":"favorites"}' >/dev/null
    rpc cache.addRule "{\"library\":\"$server\",\"kind\":\"album\",\"id\":\"al-1-2\"}" >/dev/null
    for page in downloads "libraries/$server" "downloads/$server"; do
        ui settings "$page"
        sleep 0.3
        size settings 520 1400
        snap settings "narrow-server-$(echo "${page%%/*}-${page#*/}" | tr -c 'a-z\n' '-' | cut -c1-20)"
    done
    ui closeSettings
    sleep 0.5
fi

# album, artist and playlist pages of the server library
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
detail() { # detail SUFFIX
    ui open album "$(ask albumId "First Light")"
    snap main "$1-detail-album"
    go tracks
    settle 1.5
    track_menu
    ask menuTrigger "Zum Künstler" >/dev/null
    snap main "$1-detail-artist"
    ui open playlist "$server:pl-1"
    snap main "$1-detail-playlist"
}
size main 1400 900
detail wide
size main 640 900
detail narrow

# the track menu and the dialogs used most
escape() {
    wtype -k Escape
    settle 1
}
go tracks
settle 1.5
track_menu
snap main narrow-menu-track
fact "the menu offers adding to a playlist" "$(ask menuTrigger "Zu Playlist hinzufügen …")" true
snap main narrow-dialog-add-to-playlist
escape
ask showDetails "First Light 1" >/dev/null
snap main narrow-dialog-details
escape
go playlists
settle 1.5
clicknamed "Neue Playlist"
snap main narrow-dialog-new-playlist
escape
clicknamed "Importieren"
snap main narrow-dialog-import
escape
ui open album "$(ask albumId "First Light")"
settle 1.5
clicknamed "Seitenoptionen"
snap main narrow-dialog-page-options
escape
go tracks
expand true
settle 1.5
clicknamed "Sleeptimer"
snap main narrow-dialog-sleep
escape
expand false

dp mini >/dev/null 2>&1
mini_up() { [ -n "$(client mini)" ]; }
wait_until "the mini player" 10 mini_up
sleep 1
size mini 340 536
snap mini narrow-mini
size mini 480 760
snap mini wide-mini
dp show -c "$W/tree" >/dev/null 2>&1
sleep 1

# without a library the setup opens again
libs=$(rpc libraries.list '{}' | python3 -I -c 'import json,sys
d = json.load(sys.stdin)
for l in (d.get("result", d) if isinstance(d, dict) else d):
    print(l["id"])')
for id in $libs; do rpc libraries.remove "{\"library\":\"$id\"}" >/dev/null; done
qs kill -p "$W/tree" >/dev/null
sleep 2
dp show -c "$W/tree" >/dev/null
wait_until "the window to answer" 30 ask route
size main 640 820
setup_shown() { [ -n "$(ask rect setupView)" ]; }
wait_until "the setup" 30 setup_shown
snap main narrow-setup-0
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Musik\",\"folders\":[\"$W/music\"]}" >/dev/null
next_enabled() { [ "$(ask rect setupNext | awk '{print $5}')" = true ]; }
for step in 1 2 3 4 5 6; do
    wait_until "Next to be usable" 20 next_enabled
    clickrect setupNext
    settle 2
    size main 640 820
    snap main "narrow-setup-$step"
    size main 1400 900
    snap main "wide-setup-$step"
    size main 640 820
done

[ "$failed" = 0 ]
