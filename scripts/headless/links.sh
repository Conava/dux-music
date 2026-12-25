# headless-timeout: 420
# Web links against the fake YouTube Music: a pasted album link without a YouTube Music library says what is needed;
# with one it offers the album and Enter opens it; `dmusic open` shows an artist, plays a playlist and prints a link;
# the menus of a song and an album copy their link. Screenshots in dark and light.
# Needs YTM=1.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
album="https://music.youtube.com/browse/MPREb_headlessNightGarden"
popup() { [ -n "$(ask rect searchPopup)" ]; }
no_popup() { [ -z "$(ask rect searchPopup)" ]; }
named() { [ -n "$(ask namedAll "$1")" ]; }
route_is() { case "$(ask route | tr -d '\n')" in "$1"*) return 0 ;; *) return 1 ;; esac; }
key() { wtype "$@"; settle 0.8 100; }
paste() {
    wl-copy "$1"
    key -M ctrl -k a -m ctrl
    key -M ctrl -k v -m ctrl
}
focus_search() {
    go search
    ui focusSearch
    settle 1
}
dp play "$W/music" >/dev/null
dp pause >/dev/null
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1400,y=900})" >/dev/null
settle 2

# without a YouTube Music library
focus_search
paste "$album"
wait_until "the popup for a link" 10 named "Add a YouTube Music library to open this link."
shot links-nolibrary
key -k Escape
fact "escape closes the popup" "$(no_popup && echo yes || echo no)" yes
fact "and leaves the text" "$(ask searchText | tr -d '\n')" "$album"
key -k Escape

ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "ytmusic"][0]')
synced() { [ "$(rpc libraries.list '{}' | jsonq '[l.get("synced", False) for l in d if l["kind"] == "ytmusic"][0]')" = True ]; }
wait_until "the account's library" 60 synced

# a pasted link offers exactly that
focus_search
paste "$album"
wait_until "the album to be offered" 15 named "Night Garden, Open album, Violet Ember"
shot links-album-offer
searches=$(ytstate 'd["calls"].get("search", 0)')
settle 2
fact "a link is not searched for" "$(($(ytstate 'd["calls"].get("search", 0)') - searches))" 0
key -k Return
wait_until "the album's page" 10 route_is album/
settle 2
shot links-album

# the command line
dp open "https://music.youtube.com/channel/UCheadlessCopper0002" >/dev/null
wait_until "the artist's page" 10 route_is artist/
settle 2
shot links-artist
dp open --play "https://music.youtube.com/playlist?list=PLheadlessSunday000001" >/dev/null
playing() { [ "$(rpc player.status '{}' | jsonq 'd["state"]')" = playing ]; }
wait_until "the playlist to play" 20 playing
dp pause >/dev/null
fact "the CLI prints a link" "$(dp link album "$lib" MPREb_headlessNightGarden | tail -1)" "$album"

# Copy link in a song's menu
dp open "$album" >/dev/null
wait_until "the album's page again" 10 route_is album/
settle 2
ask namedAll "Greenhouse" >"$W/out/row.txt"
read -r x y w h _ < <(head -1 "$W/out/row.txt")
read -r ox oy < <(winat)
rclick "$((ox + ${x%.*} + 10))" "$((oy + ${y%.*} + 8))"
settle 1.5
shot links-menu
fact "the song menu has Copy link" "$(ask menuTrigger "Copy link")" true
settle 1
fact "the toast" "$(ask notices | grep -c 'Link copied')" 1
case "$(wl-paste 2>/dev/null)" in https://music.youtube.com/watch?v=*) copied=yes ;; *) copied="no: $(wl-paste)" ;; esac
fact "the clipboard holds the song's link" "$copied" yes

# the album's own menu has it too
click 1876 350
settle 1.5
shot links-album-menu
ask menuTrigger "Copy link" >/dev/null
settle 1
fact "the album's link" "$(wl-paste 2>/dev/null)" "$album"

# light, and a narrow window
look light
settle 2
focus_search
paste "$album"
wait_until "the album offered again" 15 named "Night Garden, Open album, Violet Ember"
shot links-light-offer
exit $failed
