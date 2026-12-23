# Add to cache and Download to folder on a server album, a local album and a server playlist: the icon button with its ring and tooltip, the Remove dialog, the page and track menus, the folder picker chosen and cancelled, a fixed folder, Stop downloading, Open folder (a stub opener) and the toasts.
# Needs SERVER=1.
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
# rules: the number of album rules
rules() { rpc cache.status '{}' | jsonq 'len([r for r in d["rules"] if r["kind"] == "album"])'; }
source "$(dirname "$SCENARIO")/transfer.sh"
both_states() { echo "$(track_state "$1") $(track_save_state "$1")"; }
item() { echo "{\"library\":\"$lib\",\"kind\":\"album\",\"id\":\"$1\"}"; }
lib=$(rpc libraries.list '{}' | jsonq '[l["id"] for l in d if l["kind"] == "subsonic"][0]' 2>/dev/null)
if [ -z "$lib" ]; then
    echo "FAIL no server library (run with SERVER=1)" | tee -a "$W/out/facts.txt"
    exit 1
fi
printf '#!/bin/sh\necho "$1" >>"%s"\n' "$W/out/opened.txt" >"$W/bin/xdg-open"
chmod +x "$W/bin/xdg-open"
mkdir -p "$W/picked" "$W/fixed" "$W/never"

# a kept track's menu from the queue, where nothing else watches it: the track rows lose their cloud slot, which is
# what watches a row's track, so only the menu itself can hold the state; the entry is Remove at once and still two
# seconds later
ui setTrailing track favorite,library,duration,more
ui setTrailing queue addedByYou,remove,more
settle 2
fact "no row watches any track" "$(ask watchCount | tr -d '\n')" 0
rpc cache.keep "{\"tracks\":[\"$lib:tr-1-1-2\"],\"keep\":true}" >/dev/null
wait_until "the kept copy" 30 eq done track_state tr-1-1-2
rpc player.play "{\"tracks\":[{\"library\":\"$lib\",\"id\":\"tr-1-1-2\"},{\"library\":\"$lib\",\"id\":\"tr-1-1-3\"}],\"index\":0}" >/dev/null
settle 2
expand true
ui act pane queue
settle 2
read -r rx ry < <(ask rowPoint "First Light 2" -1)
read -r wx wy < <(winat)
fact "the queue shows the kept track" "$([ -n "$rx" ] && echo yes)" yes
rclick $((wx + rx)) $((wy + ry))
settle 2
shot download-0-queue-menu
fact "the queue menu offers Remove from cache two seconds on" "$(entries | grep -c 'Remove from cache')" 1
fact "and no Add to cache" "$(entries | grep -c 'Add to cache')" 0
wtype -k Escape
settle 1
expand false
rpc player.stop '{}' >/dev/null 2>&1
ui setTrailing track favorite,library,cloud,duration,more

# Add to cache: an icon button, its name is the tooltip
ui open album "$lib:al-1-1"
settle 2
fact "the keep button names its action" "$(keep)" "Add to cache"
fact "there is no Download button in the header" "$(ask mainShown "Download to folder…")" 0
shot download-1-not-kept
echo 600 >"$W/server/delay"
click $(point "Add to cache")
wait_until "the rule" 10 eq 1 rules
fact "rule added" "$(rules)" 1
wait_until "the progress in the tooltip" 20 keeping
shot download-2-keeping
rm -f "$W/server/delay"
wait_until "the album to be kept" 60 eq "Cached" keep
fact "tooltip reads Cached" "$(keep)" "Cached"
shot download-3-kept
click $(point "Cached")
settle 1.5
shot download-4-dialog
fact "dialog keeps the rule" "$(rules)" 1
# Remove sits at the lower right of the dialog, which is centered on the window
click 1494 768
wait_until "the rule to go" 10 eq 0 rules
fact "rule removed" "$(rules)" 0
wait_until "the button to ask again" 10 eq "Add to cache" keep
fact "the button is back" "$(keep)" "Add to cache"

# Download to folder lives in the menus: asking for a folder, a pick saves there
page_menu
shot download-5-menu
fact "the page menu offers Cache and Download" "$(entries | grep -c 'Add to cache.*Download to folder…')" 1
fact "Download to folder… found" "$(click_menu "Download to folder…")" true
pick "$W/picked"
shot download-6-picked
wait_until "the saved files" 60 eq "done 7 of 7" state "$(item al-1-1)"
fact "files in the picked folder" "$(files "$W/picked")" 7
fact "the finish toast" "$(ask mainShown "Downloaded 7 tracks")" 1
fact "its button opens the folder" "$(ask mainShown "Open folder")" 1
click $(bpoint "Open folder")
wait_until "the opener" 10 eq 1 opens
fact "Open folder in the toast opens the saved folder" "$(tail -1 "$W/out/opened.txt" | grep -c "^$W/picked/")" 1
page_menu
fact "a saved item offers another folder and its folder" "$(entries | grep -c 'Download to another folder….*Open folder')" 1
fact "Open folder in the menu" "$(click_menu "Open folder")" true
wait_until "the second open" 10 eq 2 opens
fact "the menu opens the same folder" "$(sort -u "$W/out/opened.txt" | wc -l)" 1

# a cancelled picker changes nothing and closes
before=$(files "$W/never")
page_menu
fact "Download to another folder… found" "$(click_menu "Download to another folder…")" true
settle 1.5
fact "the picker opens" "$(pickers)" 1
cancel_pick
fact "Escape closes the picker" "$(pickers)" 0
fact "a cancelled pick saves nothing" "$(files "$W/never")" "$before"
fact "and the state stays" "$(state "$(item al-1-1)")" "done 7 of 7"

# a picker left open goes behind the window; asking again brings it back, and it works
mkdir -p "$W/third"
page_menu
click_menu "Download to another folder…" >/dev/null
settle 1.5
page_menu
fact "Download to another folder… found again" "$(click_menu "Download to another folder…")" true
settle 1.5
fact "still one picker" "$(pickers)" 1
pick "$W/third"
wait_until "the third folder" 60 eq 7 files "$W/third"
fact "a pick after a cancelled one saves" "$(files "$W/third")" 7

# a fixed folder saves with one click
rpc save.setLocation "{\"mode\":\"folder\",\"folder\":\"$W/fixed\"}" >/dev/null
ui open album "$lib:al-1-2"
settle 2
page_menu
fact "Download to fixed found" "$(click_menu "Download to fixed")" true
wait_until "the fixed folder" 60 has_files "$W/fixed"
fact "files in the fixed folder" "$([ "$(files "$W/fixed")" -gt 0 ] && echo yes)" yes
shot download-7-fixed

# Stop downloading: the menu shows the progress and Stop while it runs
ui open album "$lib:al-2-1"
settle 2
echo 1500 >"$W/server/delay"
page_menu
fact "Download to fixed found for the second album" "$(click_menu "Download to fixed")" true
wait_until "saving to begin" 20 eq active phase al-2-1
page_menu
shot download-8-saving
fact "the menu shows Stop downloading" "$(entries | grep -c 'Stop downloading')" 1
fact "Stop downloading found" "$(click_menu "Stop downloading")" true
wait_until "the stop" 20 eq idle phase al-2-1
fact "stopped" "$(state "$(item al-2-1)" | cut -d' ' -f1)" idle
rm -f "$W/server/delay"
rpc save.setLocation '{"mode":"ask"}' >/dev/null

# a track's menu has both, and keeping one track shows it in the row
ui open album "$lib:al-1-1"
settle 2
rclick 1200 445
settle 1
shot download-9-track-menu
fact "the track menu offers Cache and Download" "$(entries | grep -c 'Add to cache.*Download to')" 1
fact "Add to cache in the track menu" "$(click_menu "Add to cache")" true
wait_until "the copy" 30 eq done track_state tr-1-1-1
settle 2
shot download-10-track-kept
rclick 1200 445
settle 1
fact "a kept track can be removed" "$(entries | grep -c 'Remove from cache')" 1
wtype -k Escape
settle 1

# an album saved into a folder that is gone now: saved, with Open folder off and the reason
rm -rf "$W/fixed"
ui open album "$lib:al-1-2"
settle 3
page_menu
shot download-13-folder-gone
fact "the menu still lists Open folder" "$(entries | grep -c 'Open folder')" 1
fact "Open folder is off, with the reason" "$(ask menuEntries | python3 -I -c 'import json,sys; print([e["description"] for e in json.load(sys.stdin) if e["text"] == "Open folder" and not e["enabled"]][0])')" "The folder isn't available"
wtype -k Escape
settle 1

# a local album has neither action, a server playlist both
ui open album "$(ask albumId "Test Album" | tr -d '\n')"
settle 2
fact "no keep button on a local album" "$(keep)" ""
page_menu
fact "no Download entries on a local album" "$(entries | grep -c 'Download to')" 0
wtype -k Escape
settle 1
shot download-11-local

ui open playlist "$lib:pl-1"
settle 2
fact "keep button on a server playlist" "$(keep)" "Add to cache"
page_menu
fact "Download entries on a server playlist" "$(entries | grep -c 'Download to')" 1
wtype -k Escape
shot download-12-playlist

# only a track kept on this device has a mark, a saved one has none. The mark takes its own width beside the library badge,
# and the badge, the time and the columns stay in line with or without it
rpc cache.keep "{\"tracks\":[\"$lib:tr-1-1-1\",\"$lib:tr-1-1-2\"],\"keep\":true}" >/dev/null
rpc save.tracks "{\"tracks\":[\"$lib:tr-1-1-1\",\"$lib:tr-1-1-3\"],\"folder\":\"$W/picked\"}" >/dev/null
wait_until "a kept and saved track" 30 eq "done done" both_states tr-1-1-1
wait_until "a kept track" 30 eq done track_state tr-1-1-2
wait_until "a saved track" 30 eq done track_save_state tr-1-1-3
ends() { # ltr or rtl: the marked tracks, how many places the badges, the times and the columns stand at, the gap to the mark
    ask rowEnds | python3 -I -c '
import json, sys
rows = [r for r in json.load(sys.stdin) if r["badge"] and r["time"] and r["title"].startswith("First Light")]
rtl = sys.argv[1] == "rtl"
gaps = {(r["mark"][0] - r["badge"][1]) if rtl else (r["badge"][0] - r["mark"][1]) for r in rows if r["mark"]}
print([r["title"][-1] for r in rows if r["mark"]], "of", len(rows) > 2, "badge", len({r["badge"][1 if rtl else 0] for r in rows}), "time", len({r["time"][0 if rtl else 1] for r in rows}), "columns", len({tuple(r["columns"]) for r in rows}), "gap", "ok" if len(gaps) == 1 and 0 < max(gaps) <= 8 else gaps)' "$1"
}
aligned="['1', '2'] of True badge 1 time 1 columns 1 gap ok"
ui open album "$lib:al-1-1"
settle 2
fact "an album's rows" "$(ends ltr)" "$aligned"
shot download-14-marks
go tracks
settle 2
fact "rows in columns" "$(ends ltr)" "$aligned"
shot download-15-marks-columns
ui setTrailing track library,duration,cloud,favorite,more
settle 1
fact "a mark set after the time stays there" "$(ask rowEnds | python3 -I -c 'import json, sys; rows = [r for r in json.load(sys.stdin) if r["mark"] and r["time"]]; print(len(rows) > 0 and all(r["mark"][0] > r["time"][1] for r in rows))')" True
ui setTrailing track favorite,library,cloud,duration,more
ui pref language '"ar"'
settle 2
fact "rows right to left" "$(ends rtl)" "$aligned"
shot download-16-marks-rtl
ui pref language '"en"'
exit $failed
