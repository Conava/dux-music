# A library's page: its local and server rows, a rename through the Name dialog (also drawn on the window's first page), a scrobbling switch, the Include subfolders switch of a local library, the Server dialog, Downloads opened with that library's card open, and leaving the page by the header's Back, Alt+Left, Backspace and the mouse back button. The notices after a changed server address, unverified and another server.
# The folder step starts with the XDG music folder or ~/Music, never home or a folder of a library. Needs SERVER=1.
failed=0
fact() { # fact NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then
        echo "ok   $1: $2" >>"$W/out/facts.txt"
        return
    fi
    failed=1
    echo "FAIL $1: got '$2', wanted '$3'" | tee -a "$W/out/facts.txt"
}
# jsonq EXPR: evaluates a Python expression on the JSON reply `d` read from stdin
jsonq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
# until_one COMMAND...: the command's output is 1 within 30 s
until_one() {
    for _ in $(seq 1 60); do
        [ "$("$@")" = 1 ] && return 0
        sleep 0.5
    done
    return 1
}

lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]' 2>/dev/null)
if [ -z "$lib" ]; then
    echo "FAIL no server library (run with SERVER=1)" | tee -a "$W/out/facts.txt"
    exit 1
fi
local=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "local"][0]')

ui settings "libraries/$local"
settle 2
shot library-local
# shown and press count the settings search's unseen copy of the page too: only presence is checked
fact "local page shows its folders" "$(ask shown "Folders") $(ask shown "Add")" "1 1"
# a dialog of a sub-page on the settings window's first page
fact "Name row found on the first page" "$(ask press Name 0)" 1
settle 1
shot library-local-name-dialog
fact "Name dialog drawn" "$(dimmed library-local library-local-name-dialog)" 1
ask press Cancel 0 >/dev/null
settle 1

# a second server, so Downloads starts with every card closed
rpc libraries.add "{\"kind\":\"subsonic\",\"name\":\"Server Two\",\"url\":\"http://127.0.0.1:$(cat "$W/server/port")\",\"username\":\"second\",\"password\":\"headless\",\"auth\":\"token\"}" >/dev/null
sleep 2

ui settings libraries
settle 2
fact "list row opens the page" "$(ask press Server 0)" 1
settle 2
shot library-server

fact "Name row found" "$(ask press Name 0)" 1
settle 1
shot library-name-dialog
wtype Renamed
settle 0.5 150
wtype -k Return
named() { [ "$(rpc libraries.list '{}' | jsonq "[l['name'] for l in d if l['id'] == '$lib'][0]")" = Renamed ] && echo 1; }
until_one named
fact "renamed through the Name dialog" "$(rpc libraries.list '{}' | jsonq "[l['name'] for l in d if l['id'] == '$lib'][0]")" Renamed

off() { rpc scrobble.status '{}' | jsonq "int('$lib' in (d.get('noServerLibraries') or []))"; }
fact "plays reported to the server" "$(off)" 0
sleep 1
fact "scrobble switch found" "$([ "$(ask press "Report plays to Renamed" 0)" -ge 1 ] && echo 1)" 1
until_one off
fact "plays no longer reported to the server" "$(off)" 1
shot library-scrobble-off

fact "Server row found" "$(ask press Server 0)" 1
settle 1
shot library-server-dialog
fact "Server dialog has Test connection" "$(ask shown "Test connection")" 1
ask press Cancel 0 >/dev/null
settle 1

# its cached tracks lead to the Downloads page
fact "Cached tracks row found" "$(ask press "Cached tracks" 0)" 1
settle 3
shot downloads-from-library
fact "the Downloads page shows the renamed library's Cached tracks row" "$(ask shown "Cached tracks · Renamed")" 1

# leaving a sub-page: real keys and pointer, so the settings window needs the pointer in it for the keyboard
sub() { ask settingsSub | tr -d '\n'; }
ui settings libraries
settle 2
at=$(hyprctl -j clients | python3 -I -c 'import json,sys
c = [c for c in json.load(sys.stdin) if c["title"] == "Dux Music Settings"][0]
print(c["at"][0], c["at"][1])')
# settingsclick LABEL N: clicks the nth item of the settings window labelled LABEL
settingsclick() {
    set -- $(ask settingsPoint "$1" "$2") $at
    click $(($1 + $3)) $(($2 + $4))
}
fact "no Back on a page's main view" "$(ask shown Back)" 0
settingsclick Renamed 0
settle 1.5
shot library-header-back
fact "a row opens its page" "$(sub)" Renamed
fact "header shows Back" "$(ask shown Back)" 1
wtype -k BackSpace
settle 1
fact "Backspace goes back" "$(sub)" ""
fact "the row gets the focus back" "$(ask settingsFocus | tr -d '\n')" Renamed
shot library-back-done
settingsclick Renamed 0
settle 1.5
wtype -M alt -k Left -m alt
settle 1
fact "Alt+Left goes back" "$(sub)" ""
settingsclick Renamed 0
settle 1.5
pointer b
sleep 1
fact "mouse back button goes back" "$(sub)" ""
ask press Renamed 0 >/dev/null
settle 1.5
fact "header Back found" "$(ask press Back 0)" 1
settle 1
fact "header Back goes back" "$(sub)" ""
# a text field keeps its Backspace; leaving the page from it gives the focus to the row that opened the page
settingsclick Test 0
settle 1.5
fact "Enter a path found" "$(ask press "Enter a path" 0)" 1
settle 0.5 150
wtype x
wtype -k BackSpace
wtype -k BackSpace
settle 1
fact "Backspace in a field stays" "$(sub)" Test
wtype -M alt -k Left -m alt
settle 1
fact "Alt+Left from a field goes back" "$(sub)" ""
fact "the opening row gets the focus back" "$(ask settingsFocus | tr -d '\n')" Test

# the Add source dialog keeps itself open on a refusal and names what it refused
ui settings libraries
settle 2
fact "Add source found" "$([ "$(ask press "Add source" 0)" -ge 1 ] && echo 1)" 1
settle 1
fact "Music folder card found" "$([ "$(ask press "Music folder" -1)" -ge 1 ] && echo 1)" 1
settle 0.5 150
fact "the folder step has a name" "$(ask shown "Name (optional)")" 1
fact "the folder step has Browse" "$(ask shown "Browse…")" 1
fact "Include subfolders is on by default" "$(ask toggleOn "Include subfolders")" 1
fact "no folder is listed before one is added" "$(ask shown "Folders in this source")" 0
shot library-add-empty
testfolder="$W/music"
wtype "$W/nope"
wtype -k Return
settle 0.7 150
fact "Enter in the path field keeps the dialog open" "$(ask shown "Add this folder")" 1
fact "the typed folder is listed" "$(ask shown "$W/nope")" 1
# the picker fills the field and adds nothing
ask press "Browse…" 0 >/dev/null
settle 1.5
shot library-add-picker
wtype -M ctrl -k l -m ctrl
wtype "$testfolder"
wtype -k Return
settle 1
wtype -k Return
settle 1.5
fact "Browse fills the field" "$(ask shown "$testfolder")" 1
fact "Browse adds no folder" "$(ask shown "Folders in this source")" 1
fact "the list still has one folder" "$(ask shown "$W/nope")" 1
fact "Add this folder found" "$(ask press "Add this folder" 0)" 1
settle 0.7 150
fact "Add this folder lists the field's folder" "$(ask shown "$testfolder")" 1
shot library-add-folders
refusal() { [ "$(ask shown "$1")" -ge 1 ] && echo 1; }
ask press Add -1 >/dev/null
until_one refusal "Folder not found: $W/nope"
fact "a missing folder is named" "$(refusal "Folder not found: $W/nope")" 1
fact "the dialog stays open after a refusal" "$(ask shown "Add this folder")" 1
shot library-add-refused
ask press "Remove folder" 0 >/dev/null
settle 0.7 150
fact "an edit clears the refusal" "$(ask shown "Folder not found: $W/nope")" 0
ask press Add -1 >/dev/null
until_one refusal "Already in Test"
fact "a folder of another library is named" "$(refusal "Already in Test")" 1
shot library-add-in-library
wtype -k Escape
settle 1
fact "Escape closes the dialog" "$(ask shown "Add this folder")" 0

# an empty name takes the folder's name
mkdir -p "$W/other/Fresh Folder"
ask press "Add source" 0 >/dev/null
settle 1
ask press "Music folder" -1 >/dev/null
settle 0.5 150
wtype "$W/other/Fresh Folder"
settle 0.5 150
settingsclick "Include subfolders" 0
settle 0.5 150
fact "the switch turns off" "$(ask toggleOn "Include subfolders")" 0
shot library-add-subfolders-off
ask press "Add this folder" 0 >/dev/null
settle 0.7 150
# with the folder field empty, Enter adds the library
wtype -k Return
named_after() { [ "$(rpc libraries.list '{}' | jsonq "int('Fresh Folder' in [l['name'] for l in d])")" = 1 ] && echo 1; }
until_one named_after
fact "an empty name uses the folder name" "$(named_after)" 1
settle 1
subfolders_of() { rpc libraries.list '{}' | jsonq "[l['config'].get('subfolders') for l in d if l['name'] == '$1'][0]"; }
fact "off reaches the daemon" "$(subfolders_of 'Fresh Folder')" False
fact "the dialog closes on success" "$(ask shown "Add this folder")" 0

# a typed path counts without Enter, and Back returns to the cards
mkdir -p "$W/other/Typed"
ask press "Add source" 0 >/dev/null
settle 1
ask press "Music folder" -1 >/dev/null
settle 0.5 150
wtype "$W/other/Typed"
settle 0.5 150
fact "dialog Back found" "$([ "$(ask press Back -1)" -ge 1 ] && echo 1)" 1
settle 1
fact "Back returns to the cards" "$(ask shown "Music folder")" 1
ask press "Music folder" -1 >/dev/null
settle 0.5 150
fact "the folder step starts empty" "$(ask shown "$W/other/Typed")" 0
wtype "$W/other/Typed"
settle 0.5 150
ask press Add -1 >/dev/null
typed_added() { [ "$(rpc libraries.list '{}' | jsonq "int('Typed' in [l['name'] for l in d])")" = 1 ] && echo 1; }
until_one typed_added
fact "Add takes the typed path" "$(typed_added)" 1
fact "the switch starts on again" "$(subfolders_of Typed)" True

# the folder step starts with the music folder: the XDG one (a localized name here), else ~/Music, only when it is a
# folder that isn't home or inside a library; one click on Add takes it; clearing the field keeps it empty
mkdir -p "$W/home/Musik" "$W/home/Music"
printf 'XDG_MUSIC_DIR="$HOME/Musik"\n' >"$XDG_CONFIG_HOME/user-dirs.dirs"
count_is() { [ "$(ask shown "$1")" = "$2" ] && echo 1; }
open_folder_step() {
    ui settings libraries
    settle 2
    ask press "Add source" 0 >/dev/null
    settle 1
    ask press "Music folder" -1 >/dev/null
    settle 0.7 150
}
# on_page PATH: how many items show PATH before a dialog opens, to tell the field's own copy
on_page() {
    ui settings libraries
    settle 2
    ask shown "$1"
}
musik="$W/home/Musik"
base=$(on_page "$musik")
open_folder_step
fact "the field starts with the XDG music folder" "$(until_one count_is "$musik" $((base + 1)) && echo 1)" 1
fact "nothing is listed or added by it" "$(ask shown "Folders in this source") $(rpc libraries.list '{}' | jsonq "int('Musik' in [l['name'] for l in d])")" "0 0"
shot library-add-music
ask press Add -1 >/dev/null
musik_added() { [ "$(rpc libraries.list '{}' | jsonq "[l['config']['folders'] for l in d if l['name'] == 'Musik'][0] == ['$musik']")" = True ] && echo 1; }
until_one musik_added
fact "one click on Add adds the music folder" "$(musik_added)" 1
dialog_closed() { [ "$(ask shown "Add this folder")" = 0 ] && echo 1; }
until_one dialog_closed
fact "the dialog closes" "$(dialog_closed)" 1
base=$(on_page "$musik")
open_folder_step
sleep 1
fact "a music folder that is in a library isn't offered again" "$(ask shown "$musik")" "$base"
wtype -k Escape
settle 1
# without the XDG folder, ~/Music; typing over it and clearing it are the user's
printf 'XDG_MUSIC_DIR="$HOME/Gone"\n' >"$XDG_CONFIG_HOME/user-dirs.dirs"
music="$W/home/Music"
base=$(on_page "$music")
open_folder_step
fact "a missing XDG folder falls back to ~/Music" "$(until_one count_is "$music" $((base + 1)) && echo 1)" 1
wtype -M ctrl -k a -m ctrl
wtype -k BackSpace
settle 0.7 150
fact "clearing the field keeps it empty" "$(ask shown "$music")" "$base"
sleep 1
fact "and it stays empty" "$(ask shown "$music")" "$base"
wtype -k Escape
settle 1
# home itself is no music folder: ~/Music exists, so the field gets it and not home
printf 'XDG_MUSIC_DIR="$HOME"\n' >"$XDG_CONFIG_HOME/user-dirs.dirs"
base_home=$(on_page "$W/home")
base=$(on_page "$music")
open_folder_step
fact "XDG_MUSIC_DIR=$HOME falls back to ~/Music" "$(until_one count_is "$music" $((base + 1)) && echo 1)" 1
fact "the home folder isn't offered" "$(ask shown "$W/home")" "$base_home"
wtype -k Escape
settle 1
# a library next to ~/Music (Music2) doesn't count as inside it; one inside it (Music/Rock) does
printf 'XDG_MUSIC_DIR="$HOME/Music"\n' >"$XDG_CONFIG_HOME/user-dirs.dirs"
mkdir -p "$W/home/Music2" "$music/Rock"
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Music2\",\"folders\":[\"$W/home/Music2\"]}" >/dev/null
sleep 2
base=$(on_page "$music")
open_folder_step
fact "a library in a folder that only shares the name's start doesn't block it" "$(until_one count_is "$music" $((base + 1)) && echo 1)" 1
wtype -k Escape
settle 1
rpc libraries.add "{\"kind\":\"local\",\"name\":\"Rock\",\"folders\":[\"$music/Rock\"]}" >/dev/null
sleep 2
base=$(on_page "$music")
open_folder_step
sleep 1.5
fact "a music folder holding a library's folder isn't offered" "$(ask shown "$music")" "$base"
wtype -k Escape
settle 1
rm -f "$XDG_CONFIG_HOME/user-dirs.dirs"

# the library page's Include subfolders switch: it shows a library added without subfolders, and toggling it
# reaches the daemon and takes the nested tracks out and back
nested="$W/nested"
mkdir -p "$nested/Deep"
for f in "$nested/Top.flac" "$nested/Deep/Low.flac"; do
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=330:duration=5" -metadata title="$(basename "$f" .flac)" -metadata artist="Nested" -metadata album="Nested" "$f" || exit 1
done
nid=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Nested\",\"folders\":[\"$nested\"],\"subfolders\":false}" | jsonq 'd["id"]')
tracks_of() { rpc browse.tracks "{\"library\":\"$nid\",\"limit\":1}" | jsonq 'd["total"]'; }
tracks_are() { [ "$(tracks_of)" = "$1" ] && echo 1; }
until_one tracks_are 1
fact "a library added without subfolders reads the top folder only" "$(tracks_of)" 1
ui settings "libraries/$nid"
settle 2
fact "the switch shows a library added without subfolders" "$(ask toggleOn "Include subfolders")" 0
shot library-subfolders-switch
fact "Include subfolders found" "$([ "$(ask press "Include subfolders" 0)" -ge 1 ] && echo 1)" 1
until_one tracks_are 2
fact "switching on reaches the daemon" "$(subfolders_of Nested)" True
fact "switching on brings the nested tracks in" "$(tracks_of)" 2
settle 1
fact "the switch stays on" "$(ask toggleOn "Include subfolders")" 1
ask press "Include subfolders" 0 >/dev/null
until_one tracks_are 1
fact "switching off reaches the daemon" "$(subfolders_of Nested)" False
fact "switching off takes the nested tracks out" "$(tracks_of)" 1
settle 1
fact "the switch stays off" "$(ask toggleOn "Include subfolders")" 0

# ---- the Library's Sources tab and a source's folders, on a drive of its own
road() { # road DIR/FILE TITLE TRACK
    mkdir -p "$W/drive/${1%/*}"
    ffmpeg -loglevel error -f lavfi -i "sine=frequency=$((300 + $3 * 40)):duration=30" -metadata title="$2" \
        -metadata artist=Driver -metadata album="${1%/*}" -metadata track="$3" "$W/drive/$1" </dev/null || exit 1
}
road Trip/1.flac "Trip One" 1
road Trip/2.flac "Trip Two" 2
road Walk/1.flac "Walk One" 1
ui closeSettings
drive=$(rpc libraries.add "{\"kind\":\"local\",\"name\":\"Drive\",\"folders\":[\"$W/drive\"]}" | jsonq 'd["id"]')
drive_in() { [ "$(rpc browse.tracks "{\"library\":\"$drive\",\"limit\":1}" | jsonq 'd["total"]')" = 3 ] && echo 1; }
until_one drive_in
folder_at() { ask props SourcesPage path | jsonlist 'd[0]'; }
jsonlist() { python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(eval(sys.argv[1]))' "$1"; }
queue() { rpc queue.list '{}' | jsonq "$1"; }
row() { # row NAME: a click on the folder row of that accessible name
    clicknamed "$1"
    settle 1.5
}
# listed TEXT: 1 when it shows on the page
listed() { [ "$(ask mainShown "$1")" -ge 1 ] && echo 1; }
ui go collection
settle 1.5
clickunder pageTabs Sources
settle 2
shot sources

# one card a source, all one size, in the order of the sources; Tab and the arrows reach them and Enter opens one
cards() { ask rects sourceCard; }
columns() { cards | awk 'NR == 1 { y = $2 } $2 == y { n++ } END { print n + 0 }'; }
sizes() { cards | awk '{ print $3 "x" $4 }' | sort -u | wc -l; }
card() { rpc libraries.list '{}' | jsonq "[l['name'] for l in d if l['enabled']][$1]"; }
focused() { ask focusName | tr -d '\n' | cut -d, -f1; }
key() {
    wtype -k "$1"
    settle 0.5 150
}
n=$(rpc libraries.list '{}' | jsonq 'sum(l["enabled"] for l in d)')
cols=$(columns)
fact "a card per source" "$(cards | wc -l)" "$n"
fact "cards are one size" "$(sizes)" 1
fact "several columns in a wide window" "$([ "$cols" -ge 3 ] && echo 1)" 1
ui focusItem sourceCard
settle 0.5 150
fact "the first card takes the focus" "$(focused)" "$(card 0)"
key Tab
fact "Tab goes to the next card" "$(focused)" "$(card 1)"
key Right
fact "Right goes to the next card" "$(focused)" "$(card 2)"
key Left
fact "Left goes back" "$(focused)" "$(card 1)"
key Down
fact "Down goes to the card below" "$(focused)" "$(card $((cols + 1)))"
shot sources-focus
key Up
fact "Up goes to the card above" "$(focused)" "$(card 1)"
key Left
first=$(rpc libraries.list '{}' | jsonq "[l['id'] for l in d if l['enabled']][0]")
wtype -k Return
settle 2
fact "Enter opens the source" "$(ask props SourcesPage library | jsonlist 'd[0]')" "$first"
wtype -k BackSpace
settle 1.5

clickunder sourcesPage Drive
settle 2
fact "a local source with one folder opens in it" "$(folder_at)" drive
wtype -k BackSpace
settle 1.5
fact "Backspace goes up to the sources" "$(folder_at) $(listed Drive)" " 1"
clickunder sourcesPage Drive
settle 2

clickrect scopedSearch
settle 0.5
wtype "Trip Tw"
settle 2
fact "search in the source finds a track" "$(listed "Trip Two")" 1
shot folders-search-top
wtype -M ctrl -k a -m ctrl
wtype "Walk"
settle 2
row "Walk, 1 track"
fact "a folder found by search opens" "$(folder_at)" drive/Walk
fact "with everything in it" "$(listed "Walk One") $(ask props SourcesPage filterText | jsonlist 'd[0]')" "1 "
shot folders-found
wtype -k BackSpace
settle 1.5
fact "Backspace from there goes up" "$(folder_at)" drive

clickunder sourcesPage Play
settle 2
fact "Play takes everything below" "$(queue '"%d %s %s" % (len(d["items"]), d["origin"]["kind"], d["shuffle"])')" "3 folder False"
clickunder sourcesPage Shuffle
settle 2
fact "Shuffle plays it mixed" "$(queue '"%d %s" % (len(d["items"]), d["shuffle"])')" "3 True"
clicknamed "More, Trip"
settle 1
shot folders-menu
wtype -k Down -k Down -k Down -k Return
settle 2
fact "the row menu adds the folder to the queue" "$(queue 'len(d["items"])')" 5

wtype -k BackSpace
settle 1.5
mv "$W/drive" "$W/drive.away"
rpc libraries.scan "{\"library\":\"$drive\"}" >/dev/null
away() { listed "Folders · Folder not found: $W/drive. It was removed or its drive isn't mounted."; }
until_one away
fact "a drive that is away is marked on its row" "$(away)" 1
shot sources-away
clickunder sourcesPage Drive
settle 2
fact "and can still be opened" "$(listed Trip)" 1
shot folders-away-inside

# the narrowest window has one column, and the arrows scroll the focused card into the page
wtype -k BackSpace
settle 1.5
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch 'hl.dsp.window.resize({x=640,y=600})' >/dev/null
settle 2
fact "one column in a narrow window" "$(columns) $(sizes)" "1 1"
ui focusItem sourceCard
settle 0.5 150
for _ in $(seq 2 "$n"); do key Down; done
settle 1
fact "Down reaches the last card" "$(focused)" "$(card -1)"
fact "and it is in view" "$(ask focusInView)" true
shot sources-narrow

# a changed server address: one nothing answers at waits to be compared, and another server there is named
hyprctl dispatch 'hl.dsp.window.resize({x=1100,y=800})' >/dev/null
moveto() { rpc libraries.update "{\"library\":\"$lib\",\"url\":\"http://127.0.0.1:$1\",\"password\":\"headless\"}" >/dev/null; }
noticed() { [ "$(rpc libraries.list '{}' | jsonq "[n['code'] for l in d if l['id'] == '$lib' for n in l.get('noticeCodes') or []].count('$1')")" = 1 ]; }
moveto 1
wait_until "the unverified address is noted" 20 noticed addressUnchecked
ui settings "libraries/$lib"
settle 2
shot library-address-unchecked
fact "the unverified address is explained" "$([ "$(ask shown "Checking the new address. Favorites and ratings are sent afterward.")" -ge 1 ] && echo 1)" 1

# the same ids, other songs
python3 -I -c 'import json, sys
m = json.load(open(sys.argv[1]))
for a in m["artists"]:
    a["name"] = "Other " + a["name"]
    for al in a["albums"]:
        for t in al["tracks"]:
            t["title"] = "Other " + t["title"]
json.dump(m, open(sys.argv[2], "w"))' "$W/server/manifest.json" "$W/server/other.json"
python3 -I "$(dirname "$LIB")/fakesubsonic.py" "$W/server/other.json" "$W/server/port-other" 2>"$W/out/fakesubsonic-other.log" &
SERVER_PIDS="$SERVER_PIDS $!"
wait_for "the other server's port" 30 test -s "$W/server/port-other"
moveto "$(cat "$W/server/port-other")"
wait_until "the replaced server is noted" 40 noticed serverReplaced
settle 2
shot library-server-replaced
fact "the replaced server is explained" "$([ "$(ask shown "Another server answers at this address. Its cached tracks were removed.")" -ge 1 ] && echo 1)" 1

[ "$failed" = 0 ]
