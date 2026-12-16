# headless-timeout: 600
# The Statistics page against real and seeded plays: one real counted play, then copies of its row on earlier days.
# The page's totals match history.stats per range, the 30 days range takes in the older seeds and stops before the one
# 40 days back, the bars row holds a bar per day, the first top artist opens its page, and deleting the listening data from its button (with the confirmation) shows
# the empty state. Shots (dark, light, compact) go to out/.
failed=0
fact() { echo "$*" >>"$W/out/facts.txt"; }
fail() {
    echo "FAIL $*" | tee -a "$W/out/facts.txt"
    failed=1
}
expect() { # NAME ACTUAL WANTED
    if [ "$2" = "$3" ]; then fact "ok   $1: $2"; else fail "$1: wanted '$3', got '$2'"; fi
}
page_empty() { [ -z "$(ask rect statsPlays)" ]; }
zero_plays() { [ "$(plays 30)" = 0 ]; }
plays() { rpc history.stats "{\"days\":$1}" | python3 -I -c 'import json, sys; print(json.load(sys.stdin)["result"]["plays"])'; }
shown() { ask objectText statsPlays | tr -dc '0-9'; }
resize() {
    hyprctl dispatch "hl.dsp.window.resize({x=$1,y=$2})" >/dev/null
    settle 1.5
}

# a track longer than twice the 30 s a play needs to count, heard past half
dir="$W/music/Stats Artist/Stats Album"
mkdir -p "$dir"
ffmpeg -loglevel error -f lavfi -i "sine=frequency=330:duration=40" -metadata title="Stats Track" -metadata artist="Stats Artist" \
    -metadata album="Stats Album" -metadata genre="Rock" -metadata track=1 "$dir/1.flac" || exit 1
library=$(dp ipc libraries.list | python3 -I -c 'import json, sys; d = json.load(sys.stdin); print(d.get("result", d)[0]["id"] if isinstance(d, dict) else d[0]["id"])')
rpc libraries.scan "{\"library\":\"$library\"}" >/dev/null
for _ in $(seq 1 60); do
    [ -n "$(ask albumId "Stats Album" | tr -d '\n')" ] && break
    sleep 0.2
done
hyprctl dispatch 'hl.dsp.window.float({action="set"})' >/dev/null
resize 1600 1000
look dark m3e
dp play "$dir" >/dev/null
for _ in $(seq 1 40); do
    [ "$(plays 7)" -ge 1 ] && break
    sleep 1
done
dp pause >/dev/null
expect "one real play counted" "$(plays 7)" 1

# copies of that play 1, 3, 5, 10, 15 and 20 days back, and one 40 days back
python3 -I - "$XDG_DATA_HOME/dmusic/history.db" <<'P'
import sqlite3, sys, time
db = sqlite3.connect(sys.argv[1], timeout=10)
now = int(time.time())
for d in (1, 3, 5, 10, 15, 20, 40):
    db.execute("INSERT INTO plays SELECT library, track_id, album_id, ? , track FROM plays LIMIT 1", (now - d * 86400,))
db.commit()
P
expect "history.stats 7 days" "$(plays 7)" 4
expect "history.stats 30 days" "$(plays 30)" 7

go stats
settle 1.5
expect "route is the statistics page" "$(ask route)" "stats/"
expect "7 days: the page shows history.stats' plays" "$(shown)" "$(plays 7)"
read -r rx ry rw rh _ < <(ask rect statsRange)
[ -n "$rx" ] || fail "the range selector doesn't show"
shot stats-dark
# the right third of the range selector is its 30 days segment
wclick "$((rx + rw * 5 / 6))" "$((ry + rh / 2))"
settle 2
expect "30 days: the page shows history.stats' plays" "$(shown)" "$(plays 30)"
expect "30 days: the page stops before the play 40 days back" "$(shown)" 7
expect "30 days: a bar per day" "$(ask countObjects statsBar)" 30

# a range not asked before whose request fails (the plays table is out of the way): the old numbers stay, the range
# button and the saved range go back to them and a notice says so. The next step picks the same range again with the table
# back: it is a change, so it asks again, and lands once the daemon answers
plays_table() { # NAME: renames the plays table in the daemon's history database
    python3 -I - "$XDG_DATA_HOME/dmusic/history.db" "$1" <<'P'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1], timeout=10)
want = sys.argv[2]
have = "plays_off" if want == "plays" else "plays"
db.execute(f"ALTER TABLE {have} RENAME TO {want}")
db.commit()
P
}
range_index() { ask props DButtonGroup currentIndex | python3 -I -c 'import json, sys; print(json.load(sys.stdin)[0])'; }
click_range() { # SIXTHS: the segment at that sixth of the range selector's width
    read -r rx ry rw rh _ < <(ask rect statsRange)
    wclick "$((rx + rw * $1 / 6))" "$((ry + rh / 2))"
}
expect "30 days: the saved range before the failure" "$(ask prefValue statsDays | tr -d '\n')" 30
plays_table plays_off
click_range 3
wait_until "the notice that the range didn't load" 15 ask_is 1 mainShown "Couldn't load the statistics"
settle 1
expect "14 days failed: the totals stay" "$(shown)" 7
expect "14 days failed: the saved range goes back" "$(ask prefValue statsDays | tr -d '\n')" 30
expect "14 days failed: the range button goes back" "$(range_index)" 2
plays_table plays

# a range not asked before, with the daemon held back: the old numbers stay on screen, the range buttons keep to what
# the numbers show, the scroll offset stays, and the new range lands once the daemon answers
resize 1000 600
settle 1
pointer m 1278 720
sleep 0.2
pointer m 1280 720
sleep 0.3
pointer w 5
settle 1 150
offset_now() { ask offset | tr -d '\n' | cut -d. -f1; }
check_offset=$(offset_now)
[ "$check_offset" -gt 50 ] || fail "the page did not scroll (offset $check_offset)"
daemon_pid=$(basename "$(ls "$XDG_RUNTIME_DIR"/dmusic*.sock | tail -1)" .sock | tr -dc '0-9')
kill -STOP "$daemon_pid"
read -r rx ry rw rh _ < <(ask rect statsRange)
wclick "$((rx + rw / 2))" "$((ry + rh / 2))"
sleep 1.5
expect "14 days asked, daemon held: the totals stay" "$(shown)" 7
expect "14 days asked, daemon held: the offset stays" "$(offset_now)" "$check_offset"
kill -CONT "$daemon_pid"
shown_14() { [ "$(shown)" = "$(plays 14)" ]; }
wait_until "the 14 days to show" 10 shown_14
expect "14 days: the page shows history.stats' plays" "$(shown)" "$(plays 14)"
expect "14 days: the offset stays" "$(offset_now)" "$check_offset"
resize 1600 1000
read -r rx ry rw rh _ < <(ask rect statsRange)
wclick "$((rx + rw * 5 / 6))" "$((ry + rh / 2))"
settle 2
shot stats-30
look light m3e
settle 1
shot stats-light
resize 700 900
shot stats-compact
resize 1600 1000
look dark m3e

# the first top artist is a link
clickunder statsTopArtists "Stats Artist"
settle 1.5
case "$(ask route)" in artist/*) fact "ok   a top artist opens its page: $(ask route)" ;; *) fail "a top artist did not open its page: $(ask route)" ;; esac

# Home's Statistics shelf with the four plays of one artist, the page standing on 30 days: a bar per day of the week
# and the one artist
shelf_week() { [ "$(ask objectText statsShelfPlays)" = "$(plays 7)" ]; }
shelf_gone() { [ -z "$(ask rect statsShelfPlays)" ]; }
expect "the page stands on 30 days" "$(ask prefValue statsDays | tr -d '\n')" 30
ui surface home '{"zones":{"shelves":[{"id":"statistics","type":"statistics","hidden":false,"placement":"auto","options":{}}]}}'
go home
wait_until "the shelf to show the week" 20 shelf_week
settle 1
expect "the shelf shows the week's plays" "$(ask objectText statsShelfPlays)" "$(plays 7)"
expect "the shelf draws a bar per day of the week" "$(ask countObjects statsBar)" 7
expect "the shelf lists the one artist" "$(ask countObjects statsArtist)" 1
shot stats-shelf-few
look light m3e
settle 1
shot stats-shelf-few-light
look dark m3e

# a wide card with several genres: the percent stays by its name and the colours differ; then a large history
python3 -I - "$XDG_DATA_HOME/dmusic/history.db" <<'P'
import json, random, sqlite3, sys, time
db = sqlite3.connect(sys.argv[1], timeout=10)
lib, tid, aid, at, base = db.execute("SELECT * FROM plays LIMIT 1").fetchone()
base = json.loads(base)
now = int(time.time())
random.seed(7)
genres = ["Rock"] * 5 + ["Jazz"] * 4 + ["Electronic"] * 3 + ["Folk"] * 2 + ["Classical", "Metal", "Pop"]
rows = []
for i in range(150000):
    t = dict(base, id=f"seed{i % 3000}", title=f"Seed {i % 3000}", artist=f"Seed Artist {i % 120}", album=f"Seed Album {i % 300}",
             albumId=f"seed-album-{i % 300}", genre=random.choice(genres))
    t.pop("artistId", None)
    t.pop("artists", None)
    rows.append((lib, t["id"], t["albumId"], now - random.randint(0, 29 * 86400) - 3600, json.dumps(t)))
db.executemany("INSERT INTO plays VALUES (?,?,?,?,?)", rows)
db.commit()
P
go home
settle 1
start=$(date +%s.%N)
go stats
for _ in $(seq 1 60); do
    [ "$(shown)" -ge 150000 ] 2>/dev/null && break
    sleep 0.25
done
fact "large history: statistics page shows $(shown) plays after $(awk -v a="$start" -v b="$(date +%s.%N)" 'BEGIN { printf "%.1f", b - a }') s (go settles 1.5 s first)"
sleep 1.5
shot stats-big
ping=$(date +%s%N)
ask rect statsRange >/dev/null
fact "large history: the UI answers in $((($(date +%s%N) - ping) / 1000000)) ms"
resize 2200 1000
settle 1.5
shot stats-big-wide
look light m3e
settle 1
shot stats-big-wide-light
look dark m3e
resize 1600 1000

# Home's Statistics shelf with a large history: still the week and three artists, however many plays and artists there are
go home
wait_until "the shelf to show the week" 30 shelf_week
settle 1
expect "many plays: the shelf shows the week's plays" "$(ask objectText statsShelfPlays)" "$(plays 7)"
expect "many plays: a bar per day of the week" "$(ask countObjects statsBar)" 7
expect "many plays: three artists" "$(ask countObjects statsArtist)" 3
expect "many plays: the page still stands on 30 days" "$(ask prefValue statsDays | tr -d '\n')" 30
for w in 1180 860 640; do
    resize $w 900
    shot stats-shelf-$w
done
look light m3e
settle 1
shot stats-shelf-640-light
ui pref language '"ar"'
settle 2
shot stats-shelf-640-rtl
ui pref language '""'
settle 2
resize 1180 900
look dark m3e
clicknamed "Statistics, see all"
wait_until "the shelf's title to open the page" 10 ask_is "stats/" route
resize 1600 1000

# clearing the history empties the page
go stats
settle 1
expect "the delete button shows" "$([ -n "$(ask rect statsDelete)" ] && echo shown)" shown
clickrect statsDelete
settle 1
shot stats-delete-dialog
look light m3e
settle 1
shot stats-delete-dialog-light
look dark m3e
settle 1

clicknamed Delete
wait_until "the data to go" 10 zero_plays
wait_until "the page to empty" 10 page_empty
expect "after clearing: the totals are gone" "$(ask rect statsPlays)" ""
expect "after clearing: history.stats is empty" "$(plays 30)" 0
shot stats-empty
go home
settle 1
expect "after clearing: Home's shelf is gone" "$(shelf_gone && echo gone)" gone
shot stats-shelf-none

ui pref statsDays 7
exit $failed
