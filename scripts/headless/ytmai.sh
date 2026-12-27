# headless-timeout: 420
# Hide known AI songs against the fake server (fakeytmusic.py with its "ai" file): its search for "quartz" finds a
# song YouTube Music labels as AI, a song by an artist on the blocklist (with that artist and its album) and a song
# that is neither. While the option is on (the default) the labelled song and the listed artist never appear in the
# search page, not even while the labels are being checked (sampled during the loading), and a row that is shown never
# leaves it again; a check that takes longer than the page's budget lets the song through; a saved labelled song stays
# in the library and in search results; off shows everything again, on hides it again, all without a restart; the checks carry no session. A
# CLI toggle reaches an open artist page and the Privacy page's switch, and a search left before its answer comes ends quietly.
# Needs YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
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
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
libfield() { rpc libraries.list '{}' | jsonq "[$1 for l in d if l['kind'] == 'ytmusic'][0]"; }
synced() { [ "$(libfield 'l.get("synced", False)')" = True ]; }
state_is() { [ "$(ytstate "$1")" = True ]; }
row_ids() { ask props TrackRow track | python3 -I -c 'import json, sys; print(sorted(t["id"] for t in json.load(sys.stdin)))'; }
search_tracks() { rpc catalog.search "{\"query\":\"$1\"}" | jsonq 'sorted(t["id"] for r in d for t in r.get("tracks", []))'; }
search_albums() { rpc catalog.search "{\"query\":\"$1\"}" | jsonq 'sorted(a["name"] for r in d for a in r.get("albums", []))'; }
search_artists() { rpc catalog.search "{\"query\":\"$1\"}" | jsonq 'sorted(a["name"] for r in d for a in r.get("artists", []))'; }
# how often each of the quartz songs was asked about; the app's own suggestions ask about other songs meanwhile
quartz_asks() { ytstate "' '.join(str(d['calls'].get('aiLabel:headlessAI%d' % n, 0)) for n in (1, 2, 3, 4))"; }
most_asks() { ytstate "max(v for k, v in d['calls'].items() if k.startswith('aiLabel:'))"; }
labelled_rows() { row_ids | grep -c "headlessAI1"; }
no_labelled_rows() { [ "$(labelled_rows)" -eq 0 ]; }
some_labelled_rows() { [ "$(labelled_rows)" -ge 1 ]; }
switch_is() { [ "$(ask props HideAIRow checked | tr -d '[:space:]')" = "[$1]" ]; }
# the row sits below the fold of the Privacy page
to_hide_row() {
    read -r x y w h _ <<<"$(ask rect allOnlineRow)"
    read -r wx wy <<<"$(winat)"
    pointer "$(printf 'm %s %s\nw 8' "$((wx + x + w / 2))" "$((wy + y + h / 2))")"
    settle 1.5
}
set_hide() { rpc libraries.setOptions "{\"library\":\"$lib\",\"hideAI\":$1}" >/dev/null; }

hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 2
touch "$W/ytm/ai"
echo 600 >"$W/ytm/aidelay"
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 has_library
lib=$(library)
# 0. a search while Home is still loading (its first picks are checked, slowly) shows no labelled song
clock_ms() { echo $(($(date +%s%N) / 1000000)); }
go home
start=$(clock_ms)
found=$(search_tracks zephyr)
took=$(($(clock_ms) - start))
fact "a search during Home's first load shows no labelled song" "$(echo "$found" | grep -c headlessAI5)" 0
echo "search during Home: ${took} ms" >>"$W/out/facts.txt"
wait_until "the first sync" 120 synced
fact "hiding is on by default" "$(libfield 'l.get("hideAI")')" True
wait_until "the blocklist download" 30 state_is 'd["calls"].get("aiList", 0) >= 1'
fact "the saved library holds the labelled song (it isn't in Quartz searches)" "$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":500}" | jsonq '"headlessAI4" in [t["id"] for t in d["tracks"]]')" True

# 1. the full search, cold: every sample of the rows, while the checks run and after, lacks the labelled song and the
# listed artist's, and no row that was shown leaves
ui go search
settle 1
ui focusSearch
wtype quartz
samples="$W/out/ai-samples.txt"
: >"$samples"
end=$((SECONDS + 6))
while [ "$SECONDS" -lt "$end" ]; do
    row_ids >>"$samples"
    sleep 0.05
done
settle 1
shot ai-search-on
fact "no sample shows the labelled or the listed artist's song" "$(grep -c "headlessAI[13]" "$samples")" 0
fact "a shown row never leaves" "$(python3 -I - "$samples" <<'P'
import ast, sys
seen = set()
gone = 0
for line in open(sys.argv[1]):
    now = set(ast.literal_eval(line))
    if not seen <= now:
        gone += 1
    seen |= now
print(gone)
P
)" 0
fact "the other song is shown at the end" "$(tail -n 1 "$samples" | grep -c headlessAI2)" 1
fact "a check was asked per unlisted online track, once" "$(quartz_asks)" "1 1 0 1"
fact "no check carried a session" "$(ytstate "d['calls'].get('aiLabelWithSession', 0)")" 0

# 2. the daemon's answers: the labelled song, the listed artist, its song and album are left out
echo 0 >"$W/ytm/aidelay"
fact "search leaves out the labelled and the listed artist's song, not the saved labelled one" "$(search_tracks quartz)" "['headlessAI2', 'headlessAI4']"
fact "search leaves out the listed artist's album" "$(search_albums quartz)" "['Quartz Glass']"
fact "search leaves out the listed artist" "$(search_artists quartz)" "[]"
fact "a repeat asks no check again" "$(quartz_asks)" "1 1 0 1"
fact "no song was asked about twice" "$(most_asks)" 1
fact "the saved labelled song is in Favorites' library list still" "$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":500}" | jsonq '"headlessAI4" in [t["id"] for t in d["tracks"]]')" True

# 3. off shows everything again, on hides it again, without a restart
set_hide false
fact "the option shows off" "$(libfield 'l.get("hideAI")')" False
fact "off finds the labelled and the listed artist's songs" "$(search_tracks quartz)" "['headlessAI1', 'headlessAI2', 'headlessAI3', 'headlessAI4']"
fact "off finds the listed artist" "$(search_artists quartz)" "['Quartz Static']"
set_hide true
fact "on hides them again" "$(search_tracks quartz)" "['headlessAI2', 'headlessAI4']"

# 3b. a toggle from the CLI reaches the open pages: the Privacy page's switch and an open artist page
ui open artist "$lib:UCheadlessAurora0001"
wait_until "the artist page" 20 ask_is "artist/$lib:UCheadlessAurora0001" route
settle 2
fact "the open artist page leaves the labelled songs out" "$(labelled_rows)" 0
set_hide false
wait_until "the labelled songs on the open artist page" 20 some_labelled_rows
shot ai-artist-off
set_hide true
wait_until "the open artist page to hide them again" 20 no_labelled_rows
shot ai-artist-on
ui settings online
settle 2
wait_until "the switch to be on" 15 switch_is true
set_hide false
wait_until "the switch to turn off" 15 switch_is false
set_hide true
wait_until "the switch to turn on again" 15 switch_is true
ui closeSettings
settle 1

# 4. a check slower than the page's budget lets the track through, and the page doesn't wait for it: a search for songs
# nothing has asked about (and no sync is running any more), timed against the same search with the option off
echo 4000 >"$W/ytm/aidelay"
set_hide false
start=$(clock_ms)
search_tracks cobalt >/dev/null
plain=$(($(clock_ms) - start))
set_hide true
start=$(clock_ms)
slow=$(search_tracks cobalt)
took=$(($(clock_ms) - start))
fact "a slow check still shows the song" "$(grep -c headlessAI8 <<<"$slow")" 1
echo "label wait: ${took} ms with the option on, ${plain} ms off" >>"$W/out/facts.txt"

# 5. the setting is reachable from the CLI: the options method takes hideAI alone
fact "the options answer the library" "$(rpc libraries.setOptions "{\"library\":\"$lib\",\"hideAI\":true}" | jsonq 'd["hideAI"]')" True
fact "a bad value is refused" "$(rpc libraries.setOptions "{\"library\":\"$lib\",\"hideAI\":\"maybe\"}" | grep -c 'hideAI must be')" 1

# 6. the setting's row on the Privacy page, in both modes and in a narrow window; its text links the list
set_hide true
ui settings "libraries/$lib"
settle 2
fact "the library page has no row for it" "$(ask shown "Hide known AI songs" | tr -d '\n')" 0
fact "the row to prefer songs is on it, and on" "$(ask shown "Prefer songs over videos") $(libfield 'l.get("preferSongs")')" "1 True"
ui settings online
wait_until "the Privacy page" 10 ask_is "[true]" props HideAIRow visible
fact "the row is on the Privacy page" "$([ "$(ask shown "Hide known AI songs")" -ge 1 ] && echo yes || echo no)" yes
to_hide_row
shot ai-privacy-dark
ui pref themeMode '"light"'
settle 1
shot ai-privacy-light
hyprctl dispatch "hl.dsp.window.resize({x=700,y=1000})" >/dev/null
settle 1.5
shot ai-privacy-narrow-light
ui pref themeMode '"dark"'
settle 1
shot ai-privacy-narrow-dark
ui pref themeMode '"auto"'
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
ui closeSettings
settle 1

# 7. "See all" on a service shelf: the Discover Mix has labelled songs past the dozen the library page's row checks. Once their verdicts are
# known, the page opens without them, not with the answer the library page was given before; with the option off it lists all of them
echo 300 >"$W/ytm/aidelay"
ui open library "$lib"
discover_filled() { [ -n "$(ask namedAll "Discover mix, see all")" ]; }
wait_until "the Discover shelf on the library page" 60 discover_filled
sleep 3
ui open serviceShelf "$lib/discover"
wait_until "the Discover page" 15 ask_is "serviceShelf/$lib/discover" route
page_ids() { ask props ServiceShelfPage entries | python3 -I -c 'import json, sys; print(sorted(e["item"]["id"] for e in json.load(sys.stdin)[0]))'; }
page_loaded() { [ "$(ask props ServiceShelfPage loading)" = '[false]' ] && [ "$(page_ids)" != "[]" ]; }
wait_until "the Discover page's tracks" 30 page_loaded
settle 1
ids=$(page_ids)
fact "See all holds more than a Home row" "$(python3 -I -c 'import sys; print(len(eval(sys.argv[1])) > 12)' "$ids")" True
fact "See all lacks the labelled songs the row let through" "$(grep -c "headlessAI[67]" <<<"$ids")" 0
shot ai-seeall-on
ui back
set_hide false
ui open serviceShelf "$lib/discover"
wait_until "the Discover page with the option off" 15 ask_is "serviceShelf/$lib/discover" route
wait_until "its tracks" 30 page_loaded
settle 1
fact "with the option off See all lists them" "$(grep -c "headlessAI[67]" <<<"$(page_ids)")" 1
shot ai-seeall-off
set_hide true
ui back
ui resetSurface home
go home
settle 1

# 8. leaving the search while its online answer is on the way drops the answer quietly (the run fails on a QML error)
echo 900 >"$W/ytm/aidelay"
ui go search
settle 1
ui focusSearch
wtype zephyr
sleep 0.7
go home
settle 2

# 9. an artist on no list whose songs are all labelled: its card, album and songs go in the same answer; off shows them
echo 0 >"$W/ytm/aidelay"
set_hide true
fact "labels alone take out the artist, its album and its songs" "$(search_artists velvet)$(search_albums velvet)$(search_tracks velvet)" "[][][]"
fact "a human artist with some labelled songs stays" "$(search_artists aurora)" "['Aurora Vale']"
set_hide false
fact "off shows the artist the labels found" "$(search_artists velvet)" "['Velvet Static']"
fact "off shows its songs" "$(search_tracks velvet)" "['headlessAI9', 'headlessAIA', 'headlessAIB']"

# 10. with the option off the known AI songs and artists carry a badge, in rows, the top card and tiles
shown_badges() { ask props AIBadge shown | python3 -I -c 'import json, sys; print(sum(1 for v in json.load(sys.stdin) if v))'; }
badges_shown() { [ "$(shown_badges)" -ge 4 ]; }
ui go search
settle 1
ui focusSearch
wtype -M ctrl -k a -m ctrl
wtype velvet
for _ in $(seq 40); do badges_shown && break; sleep 1; done
settle 1
fact "the known AI songs and artist carry a badge (row, top card, tile)" "$([ "$(shown_badges)" -ge 4 ] && echo yes || echo no)" yes
shot ai-badge-search-dark
ui pref themeMode '"light"'
settle 1
shot ai-badge-search-light
hyprctl dispatch "hl.dsp.window.resize({x=700,y=1000})" >/dev/null
settle 1.5
shot ai-badge-search-narrow
ui pref themeMode '"auto"'
hyprctl dispatch "hl.dsp.window.resize({x=1600,y=1000})" >/dev/null
settle 1
set_hide true
no_badges() { [ "$(shown_badges)" -eq 0 ]; }
wait_until "the badges to go with the switch on" 20 no_badges
go home
settle 1
exit $failed
