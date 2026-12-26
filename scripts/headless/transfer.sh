# Helpers for the scenarios that drive Add to cache and Download to folder through the window (download.sh,
# ytmusic.sh, ytmanon.sh); a scenario sources it and needs fact, jsonq, lib and the lib.sh helpers.
# point LABEL: the screen point of the item with that tooltip, "" when none
point() {
    read -r px py < <(ask pagePoint "$1")
    [ -n "$px" ] || return 0
    read -r wx wy < <(winat)
    echo "$((wx + px)) $((wy + py))"
}
# bpoint LABEL: like point, for a button with a text
bpoint() {
    read -r px py < <(ask buttonPoint "$1")
    [ -n "$px" ] || return 0
    read -r wx wy < <(winat)
    echo "$((wx + px)) $((wy + py))"
}
# keep: the keep button's tooltip, which names its state
keep() { ask objectProp keepButton tooltipText | tr -d '"\n'; }
# entries: the texts of the open menu, joined by |
entries() { ask menuEntries | python3 -I -c 'import json,sys
d = json.loads(sys.stdin.read().strip() or "[]")
print("|".join(e["text"] for e in d))'; }
click_menu() { ask menuTrigger "$1" | tr -d '\n'; }
# the page's menu: its button is the first More
page_menu() {
    for _ in 1 2 3; do
        click $(point More)
        settle 1
        [ -n "$(entries)" ] && return 0
    done
    echo "FAIL the page menu didn't open" | tee -a "$W/out/facts.txt"
    failed=1
}
# state ITEM-JSON: how the item stands after save.state
state() { rpc save.state "{\"items\":[$1]}" | jsonq '"%s %s of %s" % (d["items"][0]["state"], d["items"][0]["done"], d["items"][0]["total"])'; }
files() { find "$1" -type f 2>/dev/null | wc -l; }
# pick FOLDER: types the folder into the picker's path bar and takes it with Use this folder
pick() {
    settle 1.5
    click 1410 492
    wtype -M ctrl -k a -m ctrl
    wtype "$1"
    wtype -k Return
    settle 1.5
    click 1627 992
    settle 1.5
}
# pickers: how many folder pickers are mapped (their windows are titled Files - …)
pickers() { hyprctl -j clients | python3 -I -c 'import json,sys; print(len([c for c in json.load(sys.stdin) if c["title"].startswith("Files - ")]))'; }
# cancel_pick: Escape in the picker, which only gets it once a click inside has focused it
cancel_pick() {
    click 1400 730
    wtype -k Escape
    settle 1.5
}
# eq WANT CMD...: the command's output is WANT, for wait_until
eq() { [ "$("${@:2}")" = "$1" ]; }
keeping() { [[ "$(keep)" == Caching* ]]; }
phase() { state "$(item "$1")" | cut -d' ' -f1; }
has_files() { [ "$(files "$1")" -gt 0 ]; }
opens() { wc -l <"$W/out/opened.txt" 2>/dev/null || echo 0; }
track_state() { rpc cache.state "{\"tracks\":[\"$lib:$1\"]}" | jsonq 'd["tracks"][0]["state"]'; }


item() { echo "{\"library\":\"$lib\",\"kind\":\"album\",\"id\":\"$1\"}"; }
# transfer_journey KIND ID TRACKS [SKIPPED]: an item of the library $lib, through the window. The keep button counts and
# finishes, Remove asks, Download to folder… takes a picked folder (a cancelled pick changes nothing), a fixed folder saves
# at once, Stop downloading ends a save held up by the service, Open folder reaches the opener, and TRACKS files are written
# (SKIPPED more are left out and marked). The scenario defines slow_on and slow_off: the service answers slowly or
# not at all while on, for the keep; and stall_on and stall_off, which make the files take long to arrive. The save location is left asking.
# back_to_page: the journey's page, with the full view closed (a playing track may have opened it)
back_to_page() {
    expand false
    ui open "$TJ_KIND" "$lib:$TJ_ID"
    settle 1.5
}
transfer_journey() {
    local kind=$1 id=$2 want=$3 left=${4:-0} ref name
    ref="{\"library\":\"$lib\",\"kind\":\"$kind\",\"id\":\"$id\"}"
    name="$kind $id"
    local kept="Cached"
    [ "$left" -gt 0 ] && kept="Cached · $want of $((want + left)) tracks"
    local picked="$W/picked-$id" fixed="$W/fixed-$id" other="$W/other-$id"
    mkdir -p "$picked" "$fixed" "$other"
    printf '#!/bin/sh\necho "$1" >>"%s"\n' "$W/out/opened.txt" >"$W/bin/xdg-open"
    chmod +x "$W/bin/xdg-open"
    rpc save.setLocation '{"mode":"ask"}' >/dev/null
    TJ_KIND=$kind TJ_ID=$id
    ui open "$kind" "$lib:$id"
    settle 3
    fact "$name: the keep button names its action" "$(keep)" "Add to cache"
    fact "$name: no Download button in the header" "$(ask mainShown "Download to folder…")" 0
    slow_on
    click $(point "Add to cache")
    wait_until "$name: the keep rule" 10 eq 1 keep_rules "$kind" "$id"
    wait_until "$name: the keep progress or its wait" 30 keep_busy
    shot "transfer-$id-keeping"
    slow_off
    wait_until "$name: the copies" 90 eq "$kept" keep
    shot "transfer-$id-kept"
    if [ "$left" -gt 0 ]; then
        fact "$name: left-out tracks are marked" "$(ask props TransferMark text | grep -ci 'age-restricted')" "$left"
    fi
    click $(point "$kept")
    settle 1.5
    click 1494 768
    wait_until "$name: the rule to go" 10 eq 0 keep_rules "$kind" "$id"
    wait_until "$name: the button to ask again" 10 eq "Add to cache" keep
    page_menu
    fact "$name: the menu offers Cache and Download" "$(entries | grep -c 'Add to cache.*Download to folder…')" 1
    shot "transfer-$id-menu"
    fact "$name: Download to folder… found" "$(click_menu "Download to folder…")" true
    pick "$picked"
    wait_until "$name: the saved files" 120 eq "done $want of $((want + left))" state "$ref"
    fact "$name: files in the picked folder" "$(files "$picked")" "$want"
    shot "transfer-$id-saved"
    back_to_page
    page_menu
    fact "$name: a saved item offers another folder and its folder" "$(entries | grep -c 'Download to another folder….*Open folder')" 1
    rm -f "$W/out/opened.txt"
    fact "$name: Open folder found" "$(click_menu "Open folder")" true
    wait_until "$name: the opener" 10 eq 1 opens
    fact "$name: the opener got the saved folder" "$(grep -c "^$picked" "$W/out/opened.txt")" 1
    # a cancelled pick changes nothing, and closes the picker
    back_to_page
    page_menu
    click_menu "Download to another folder…" >/dev/null
    settle 1.5
    fact "$name: the picker opens" "$(pickers)" 1
    cancel_pick
    fact "$name: Escape closes the picker" "$(pickers)" 0
    fact "$name: a cancelled pick writes nothing" "$(files "$other")" 0
    # a fixed folder saves at once
    rpc save.setLocation "{\"mode\":\"folder\",\"folder\":\"$fixed\"}" >/dev/null
    back_to_page
    page_menu
    fact "$name: Download to the fixed folder found" "$(click_menu "Download to $(basename "$fixed")")" true
    wait_until "$name: the fixed folder" 120 eq "$want" files "$fixed"
    fact "$name: files in the fixed folder" "$(files "$fixed")" "$want"
    # a picker left open comes back on top when asked for again; slow files, so the menu shows the progress and Stop
    stall_on
    back_to_page
    page_menu
    click_menu "Download to another folder…" >/dev/null
    settle 1.5
    page_menu
    fact "$name: Download to another folder… found with a picker left open" "$(click_menu "Download to another folder…")" true
    settle 1.5
    fact "$name: one picker, on top" "$(pickers)" 1
    pick "$other"
    wait_until "$name: the save to be under way" 30 saving_item "$ref"
    back_to_page
    page_menu
    shot "transfer-$id-stop"
    fact "$name: the menu shows Stop downloading" "$(entries | grep -c 'Stop downloading')" 1
    fact "$name: Stop downloading found" "$(click_menu "Stop downloading")" true
    wait_until "$name: the stop" 30 eq 0 saving_item_count "$ref"
    stall_off
    rpc save.setLocation '{"mode":"ask"}' >/dev/null
    sleep 2
    fact "$name: the stopped save didn't write the item" "$([ "$(files "$other")" -lt "$want" ] && echo yes)" yes
}
track_save_state() { rpc save.state "{\"tracks\":[\"$lib:$1\"]}" | jsonq 'd["tracks"][0]["state"]'; }
keep_rules() { rpc cache.status '{}' | jsonq 'len([r for r in d["rules"] if r["kind"] == "'"$1"'" and r["id"] == "'"$2"'"])'; }
keep_busy() { [[ "$(keep)" == Caching* || "$(keep)" == Waiting* ]]; }
saving_item_count() { rpc save.state "{\"items\":[$1]}" | jsonq '1 if d["items"][0]["state"] in ("active", "waiting") else 0'; }
saving_item() { [ "$(saving_item_count "$1")" = 1 ]; }
