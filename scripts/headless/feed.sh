# The YouTube Music page's own shelves: placeholders while the start page loads, then its shelves, YouTube's own rows
# for Mixed for you and New releases among them, and a click on a song that plays it and queues its radio. Then the
# page as one Home shelf: added under Continue listening, replacing the single shelves on Home and in Add shelf, a
# warning on pinning the page, and a title that opens the full list. Needs YTM=1.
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
rjq() { python3 -I -c 'import json,sys
d = json.load(sys.stdin).get("result")
print(eval(sys.argv[1]))' "$1"; }
library() { rpc libraries.list '{}' | rjq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
synced() { [ "$(rpc libraries.list '{}' | rjq '[l.get("synced", False) for l in d if l["kind"] == "ytmusic"][0]')" = True ]; }
titles() { ask props FeedShelves feeds | python3 -I -c 'import json, sys; print([f["id"] for feeds in json.load(sys.stdin) for f in feeds])'; }
titles_are() { [ "$(titles)" = "$1" ]; }
waiting() { [ "$(ask props FeedShelves waiting)" = "$1" ]; }
playing() { [ "$(rpc player.status '{}' | rjq 'd["state"] + " " + d["track"]["title"]')" = "playing $1" ]; }
listed() { ask props Shelf listCount | python3 -I -c 'import json, sys; print(max(n or 0 for n in json.load(sys.stdin)))'; }
queue_is() { [ "$(rpc queue.list '{}' | rjq 'len(d["items"])')" = "$1" ]; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1200,y=1000})" >/dev/null
settle 2
echo FEmusic_home >"$W/ytm/hold"
: >"$W/ytm/manypicks"
: >"$W/ytm/allrows"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | rjq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 test -n "$(library)"
wait_until "the first sync" 60 synced
lib=$(library)

ui open library "$lib"
wait_until "the library page" 10 ask_is "library/$lib" route
wait_until "the placeholders" 10 waiting "[true]"
settle 1
shot feed-waiting
rm -f "$W/ytm/hold"
# the rows with a section of their own and the videos are not among them
group="['quick-picks', 'albums-for-you', 'UCheadlessViolet0003', 'sunday-sessions']"
wait_until "the start page's shelves" 30 titles_are "$group"
settle 2
headers() { ask props ShelfHeader title | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(" ".join(str(d.count(t)) for t in sys.argv[1:]))' "$@"; }
fact "every song of the shelf is listed" "$(listed)" 15
fact "YouTube's rows stand for Mixes for you and New releases" "$(headers "Mixed for you" "Mixes for you" "New releases" "Music videos for you")" "1 0 1 0"
shot feed-shelves

clicknamed "Greenhouse, Violet Ember"
wait_until "the clicked song to play" 30 playing Greenhouse
wait_until "its radio behind it" 20 queue_is 15
fact "the queue is the song's radio, from this shelf" "$(rpc queue.list '{}' | rjq '(d["origin"]["kind"], d["origin"]["id"], d["origin"]["shelf"], d["items"][0]["track"]["title"])')" "('radio', 'headless401', 'feed-quick-picks', 'Greenhouse')"

go home
home_has() { ask homeShelves | tr ' ' '\n' | grep -c "^serviceShelf:$1\$"; }
fact "Home has no start page by default" "$(home_has feed)" 0
has() { [ "$(ask mainShown "$1")" -ge 1 ]; }
# a short Home, so the Add shelf tile is on screen
ui surface home '{"zones":{"shelves":[{"type":"continue","options":{}}]}}'
ui edit true
wait_until "the edit page" 10 has "Add shelf"
clicknamed "Add shelf"
wait_until "the sheet" 10 has "YouTube Music home"
settle 2
shot add-shelf
position() { ask sheetScroll "" | cut -d' ' -f1; }
scrolled() { [ "$(position)" -gt 0 ]; }
# the wheel over the sheet's rows moves it
read -r wx wy < <(winat)
pointer m "$((wx + 600))" "$((wy + 700))"
pointer w 3
settle 1
fact "the wheel scrolls the Add shelf sheet" "$(scrolled && echo yes || echo no)" yes
# sheet_shots NAME: the service's section, page by page to the end of the sheet
sheet_shots() {
    local n=1 at max
    read -r at max < <(ask sheetScroll "YouTube Music")
    while :; do
        settle 1
        shot "$1-$n"
        [ "$at" -ge "$max" ] && break
        read -r at max < <(ask sheetScroll +)
        n=$((n + 1))
    done
}
sheet_shots add-shelf-yt
ask sheetScroll "Suggested" >/dev/null
settle 1
clicknamed "YouTube Music home · YouTube Music"
added() { [ "$(home_has feed)" = 1 ]; }
wait_until "the shelf on Home" 10 added
settle 1
shot home-editing
# short again, so the Add shelf tile is on screen. The single shelves are stored beside the combined one
ui edit false
ui surface home '{"zones":{"shelves":[{"type":"continue","options":{}},{"type":"serviceShelf","options":{"shelf":"feed"}},{"type":"serviceShelf","options":{"shelf":"mixes"}},{"type":"recommendation","options":{"source":"'"$lib"'","feed":"quick-picks","layout":"list","size":"m"}}]}}'
wait_until "the combined shelf" 20 titles_are "$group"
settle 2
stored=$(ask homeLooks | tr -d '\n')
fact "Home shows the combined shelf only: no Mixes for you of its own, no buttons of the library" "$(headers "Mixed for you" "Mixes for you" "Quick picks") $(ask mainShown "Artists" | tr -d '\n')" "1 0 1 0"
shot feed-home
built=$(ask props FeedShelves self)
[ "$built" != "[]" ] || fact "the combined shelf is built" "$built" "one"
ui edit true
wait_until "the replaced shelves say why" 10 has "Included in YouTube Music home"
settle 2
fact "the combined shelf says what it does" "$(ask mainShown "Replaces all individual YouTube Music shelves.")" 1
fact "both single shelves stay listed, without content" "$(ask mainShown "Included in YouTube Music home")" 2
fact "the stored layout is untouched" "$(ask homeLooks | tr -d '\n')" "$stored"
shot edit-replaced
# with no layout to pick, the Style of the combined shelf, the first one with a button, offers only the entries
clicknamed "Style"
wait_until "the Style dialog" 10 has "Entries per shelf"
settle 1
fact "its Style has no layout or tile size" "$(ask mainShown "Layout") $(ask mainShown "Tile size")" "0 0"
shot style-dialog
wtype -k Escape
settle 1
clicknamed "Add shelf"
wait_until "the emptied section" 10 has "Unavailable while YouTube Music home is used."
ask sheetScroll "YouTube Music" >/dev/null
settle 2
fact "none of its shelves is offered" "$(ask mainShown "Recaps") $(ask mainShown "Artist spotlight")" "0 0"
shot add-shelf-note
fact "a shelf on Home says so under its name" "$([ "$(ask mainShown "Already on Home")" -ge 1 ] && echo yes)" yes
ask sheetScroll "Suggested" >/dev/null
settle 1
shot add-shelf-on-home
wtype -k Escape
ui edit false
settle 1.5
fact "edit mode kept the combined shelf built" "$(ask props FeedShelves self)" "$built"
ui surface home '{"zones":{"shelves":[{"type":"continue","options":{}},{"type":"serviceShelf","options":{"shelf":"mixes"}},{"type":"recommendation","options":{"source":"'"$lib"'","feed":"quick-picks","layout":"list","size":"m"}}]}}'
back() { [ "$(headers "Mixes for you" "Quick picks")" = "1 1" ]; }
wait_until "the single shelves without the combined one" 20 back
fact "without it the single shelves show again" "$(headers "Mixes for you" "Quick picks")" "1 1"
ui surface home '{"zones":{"shelves":[{"type":"continue","options":{}},{"type":"serviceShelf","options":{"shelf":"feed"}}]}}'
wait_until "the combined shelf again" 20 titles_are "$group"

ui unpin library "$lib"
ui pin library "$lib"
wait_until "the warning" 10 has "Home already includes all of YouTube Music"
shot pin-warning

clicknamed "Quick picks, see all"
wait_until "the full list" 10 ask_is "serviceShelf/$lib/feed:quick-picks" route
settle 2
shot feed-full
expand true
ui act pane queue
settle 1.5
shot feed-radio
expand false
go home
ui surface home '{"zones":{"shelves":[{"type":"recommendation","options":{"source":"'"$lib"'","feed":"recaps"}}]}}'
ui edit true
wait_until "why the shelf is missing" 10 has "Currently no data from YouTube Music, so not shown on Home."
fact "a single shelf is labelled with the service's name" "$(ask mainShown "YouTube Music · Carousel · Medium")" 1
fact "the missing shelf keeps its fixed name" "$([ "$(ask mainShown "Recaps")" -ge 1 ] && echo yes)" yes
shot feed-missing
[ "$failed" = 0 ]
