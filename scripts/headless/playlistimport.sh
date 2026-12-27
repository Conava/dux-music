# headless-timeout: 500
# Imports a Spotify account export through the window: the choice of playlists, the check page (a match to confirm, a
# song that isn't found, the matched ones folded) and the import; a CSV list through the CLI. Then playlist folders:
# nothing of them shows before the first one; Move to folder makes one, a playlist drags onto it, its page lists
# them, and deleting it keeps the playlists. Last, the check page with the matched library turned off, and after an
# online search that failed. Needs SERVER=1 and YTM=1.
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
if [ -z "${SERVER:-}" ] || [ -z "${YTM:-}" ]; then
    echo "FAIL needs SERVER=1 and YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
named() { [ -n "$(ask namedAll "$1")" ]; }
gone() { [ -z "$(ask namedAll "$1")" ]; }
text() { [ -n "$(ask textPoint "$1")" ]; }
yes() { "$@" && echo yes || echo no; }
# at WINDOWPOINT [BUTTON]: clicks a point relative to the window
at() {
    local wx wy px py rest
    [ -n "$1" ] || { fact "a point to click" none some; return 1; }
    read -r wx wy < <(winat)
    read -r px py rest <<<"$1"
    click "$((wx + px))" "$((wy + py))" "${2:-c}"
}
clicktext() { at "$(ask textPoint "$1")"; }
menu_items() { ask menuEntries | python3 -I -c 'import json,sys
print("|".join(e["text"] for e in json.loads(sys.stdin.read().strip() or "[]")))'; }
click_menu() { ask menuTrigger "$1" | tr -d '\n'; }
tile_menu() {
    at "$(ask tilePoint playlist "$1")" r
    settle 1
}
playlists() { rpc localPlaylists.list '{}' | jsonq '",".join(sorted(p["name"] for p in d))'; }
tracks() { rpc localPlaylists.list '{}' | jsonq '[p["trackCount"] for p in d if p["name"] == "'"$1"'"][0]'; }
folders() { rpc playlistFolders.list '{}' | jsonq '";".join("%s:%d" % (f["name"], len(f["items"])) for f in d)'; }
has_folders() { [ "$(folders)" = "$1" ]; }

mkdir -p "$W/imports"
python3 -I - "$W/imports" <<'PY'
import json, sys
def song(title, artist, album):
    return {"track": {"trackName": title, "artistName": artist, "albumName": album, "trackUri": "spotify:track:x"}, "episode": None, "localTrack": None}
one = "Server Artist One"
lists = [
    {"name": "Late drive", "items": [song("First Light 1", one, "First Light"), song("First Light 2", one, "First Light"), song("Track 1", "Test Artist", "Test Album"), song("First Light 3", one, "Somewhere Else"), song("Never Recorded", "Nobody", "Nothing")]},
    {"name": "Morning", "items": [song("Night Drive 1", "Server Artist Two", "Night Drive"), song("Night Drive 2", "Server Artist Two", "Night Drive")]},
    {"name": "Skipped", "items": [song("Track 2", "Test Artist", "Test Album")]},
]
json.dump({"playlists": lists}, open(sys.argv[1] + "/Playlist1.json", "w"))
open(sys.argv[1] + "/from-csv.csv", "w").write("Track name,Artist name,Album\nTrack 3,Test Artist,Test Album\nTrack 4,Test Artist,Test Album\nNever Recorded,Nobody,Nothing\n")
PY

# 1. the import through the window
look dark
go playlists
fact "no folders at first" "$(folders)" ""
clicknamed Import
wait_until "the path prompt" 10 named Cancel
settle 1
wtype -M ctrl -k a -m ctrl
wtype "$W/imports/Playlist1.json"
wtype -k Return
wait_until "the choice of playlists" 30 named "Match songs"
settle 1
shot import-choose
clicknamed Skipped
settle 1
clicknamed "Match songs"
wait_until "the check page" 90 named "Import 6 songs"
settle 2
shot import-check
fact "a song to check" "$(yes text "1 to check")" yes
fact "a song not found" "$(yes text "1 not found")" yes
fact "nothing is made before confirming" "$(playlists)" ""
clicktext "First Light 3"
wait_until "the choices" 10 text "Leave out"
settle 1
shot import-choices
wtype -k Escape
wait_until "Escape to close the row" 10 gone "Leave out"
fact "Escape keeps the page" "$(ask route | tr -d '\n')" "import/"
clicktext "First Light 3"
wait_until "the choices again" 10 text "Leave out"
settle 1
clicktext "Leave out"
wait_until "the song to be left out" 20 named "Import 5 songs"
fact "it reads as left out" "$(yes text "Left out")" yes
clicktext "5 matched"
settle 1
shot import-matched
look light
shot import-check-light
look dark
clicknamed "Import 5 songs"
imported() { [ "$(playlists)" = "Late drive,Morning" ]; }
wait_until "the playlists" 30 imported
fact "the certain songs went in" "$(tracks "Late drive")" 3
fact "the second list" "$(tracks Morning)" 2
settle 1
fact "the toast" "$(ask notices | grep -c "Imported 2 playlists")" 1

# 2. a CSV list through the CLI
fact "the CLI imports what is certain" "$(dp import "$W/imports/from-csv.csv" --yes | tail -1)" 'Imported "from-csv". Songs: 2.'
fact "the CSV list's playlist" "$(tracks from-csv)" 2

# 3. folders
go playlists
settle 2
fact "no folder tile before the first folder" "$(yes named "Folder Road trips, 1 playlist")" no
tile_menu "Late drive"
fact "the menu offers a folder" "$(menu_items | grep -c "Move to folder…")" 1
click_menu "Move to folder…" >/dev/null
wait_until "the folder dialog" 10 named "Create and move"
settle 1
shot folder-dialog-first
wtype "Road trips"
wtype -k Return
wait_until "the folder" 20 has_folders "Road trips:1"
wait_until "the folder's tile" 20 named "Folder Road trips, 1 playlist"
settle 2
fact "its playlist left the list" "$(ask tilePoint playlist "Late drive")" ""
shot folder-tile

# a drag onto the folder
read -r wx wy < <(winat)
read -r fx fy _ < <(ask tilePoint playlist Morning)
read -r x y w h < <(ask namedAll "Folder Road trips, 1 playlist" | sed -n 1p)
pointer m "$((wx + fx - 2))" "$((wy + fy))"
sleep 0.2
pointer m "$((wx + fx))" "$((wy + fy))"
sleep 0.2
pointer d
sleep 0.2
for step in 1 2 3 4 5 6; do
    pointer m "$((wx + fx + (x + w / 2 - fx) * step / 6))" "$((wy + fy + (y + h / 2 - fy) * step / 6))"
    sleep 0.08
done
sleep 0.5
shot folder-drag
pointer u
wait_until "the dragged playlist in the folder" 20 has_folders "Road trips:2"

wait_until "the count" 20 named "Folder Road trips, 2 playlists"
clicknamed "Folder Road trips, 2 playlists"
wait_until "the folder's page" 10 eval 'ask route | grep -q "^playlistFolder/"'
settle 2
shot folder-page
fact "the folder lists its playlists" "$(yes text "Late drive")$(yes text Morning)$(yes text from-csv)" yesyesno
tile_menu Morning
fact "the menu offers leaving" "$(menu_items | grep -c "Remove from folder")" 1
click_menu "Remove from folder" >/dev/null
wait_until "the playlist out of the folder" 20 has_folders "Road trips:1"
settle 1
ui back
wait_until "the Playlists page" 10 ask_is "playlists/" route
settle 2

# without its own entry Playlists is a tab of Library
ui navPages "home favorites collection"
go collection
settle 2
clickunder pageTabs Playlists
settle 2
fact "the Library tab leads with folders" "$(yes named "Folder Road trips, 1 playlist")" yes
shot folder-library-tab
ui navPages "home favorites playlists collection"

go playlists
ui pageOptions playlists '{"layout":"grid"}'
settle 2
fact "the folder is a tile in the grid" "$(yes named "Folder Road trips, 1 playlist")" yes
shot folder-grid
read -r x y w h < <(ask namedAll "Folder Road trips, 1 playlist" | sed -n 1p)
at "$((x + w / 2)) $((y + h / 2))" r
settle 1
fact "the folder's menu" "$(menu_items)" "Rename…|Delete folder"
click_menu "Delete folder" >/dev/null
wait_until "the question" 10 named Cancel
settle 1
shot folder-delete
clicknamed "Delete folder"
wait_until "the folder to go" 20 has_folders ""
settle 2
fact "the playlists stay" "$(playlists)" "Late drive,Morning,from-csv"
shot folder-deleted

# 4. the library of every match is turned off on the check page
importfile() { # FILE: from the Playlists page to the check page; one list leaves nothing to choose
    go playlists
    settle 2
    clicknamed Import
    wait_until "the path prompt" 10 named Cancel
    settle 1
    wtype -M ctrl -k a -m ctrl
    wtype "$1"
    wtype -k Return
}
printf 'Track name,Artist name,Album\nNight Drive 1,Server Artist Two,Night Drive\nNight Drive 2,Server Artist Two,Night Drive\n' >"$W/imports/from-server.csv"
server=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]')
importfile "$W/imports/from-server.csv"
wait_until "the check page" 90 named "Import 2 songs"
rpc libraries.setEnabled "{\"library\":\"$server\",\"enabled\":false}" >/dev/null
wait_until "the reason" 20 text "The matched source is turned off"
settle 2
shot import-library-off
rpc libraries.setEnabled "{\"library\":\"$server\",\"enabled\":true}" >/dev/null
wait_until "the import to be possible again" 20 named "Import 2 songs"
fact "the reason goes with the library back on" "$(yes text "The matched source is turned off")" no
clicknamed "Cancel import"

# 5. the online search fails, and is tried again
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
ui pref onlineSearch true
settle 3
{
    echo 'Track name,Artist name,Album'
    for i in 1 2 3 4; do echo "Unheard Song $i,Nobody $i,Nothing"; done
} >"$W/imports/unheard.csv"
touch "$W/ytm/nosearch"
importfile "$W/imports/unheard.csv"
wait_until "the failed online search" 90 named "Try online search again"
settle 2
shot import-online-failed
rm "$W/ytm/nosearch"
clicknamed "Try online search again"
wait_until "the search to run again" 20 gone "Try online search again"
wait_until "the check page after the retry" 90 named "Import 0 songs"
settle 2
fact "the retry ends without a failure" "$(yes named "Try online search again")" no
shot import-online-retried
exit $failed
