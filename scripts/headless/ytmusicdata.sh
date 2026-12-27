# YouTube Music's account data through the daemon's IPC against the fake server (fakeytmusic.py): paged catalog search
# for songs, albums and artists, an artist's subscribers and plays, its songs playlist, all its songs by cursor (newest
# first and by plays, read once for both and for Popular), its releases newest first and Popular, the three Home shelves, Explore
# without artist shelves, Sync favorites off and on (the like reaches the service only when it is on), and a library
# Albums list that holds the saved albums only, the page shape diagnostic, and the import of a Metrolist backup and CSV file. Needs YTM=1; run it with both backends (DMUSIC_BACKEND=builtin).
# headless-timeout: 300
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
if [ -z "${YTM:-}" ]; then
    echo "FAIL needs YTM=1" | tee -a "$W/out/facts.txt"
    exit 1
fi
library() { rpc libraries.list '{}' | jsonq '([l["id"] for l in d if l["kind"] == "ytmusic"] or [""])[0]'; }
has_library() { [ -n "$(library)" ]; }
libfield() { rpc libraries.list '{}' | jsonq "[$1 for l in d if l['kind'] == 'ytmusic'][0]"; }
state_is() { [ "$(ytstate "$1")" = True ]; }
favorite_ids() { rpc marks.favorites '{}' | jsonq 'sorted(t["id"] for t in d["tracks"])'; }
favorites_are() { [ "$(favorite_ids)" = "$1" ]; }
# page KIND QUERY [CURSOR]: one catalog.searchPage reply
page() { rpc catalog.searchPage "{\"library\":\"$lib\",\"query\":\"$2\",\"type\":\"$1\",\"cursor\":\"${3:-}\"}"; }

# sign in with the session of a pasted-cookies import, the way the dialog adds the library
ticket=$(rpc libraries.importSession '{"kind":"ytmusic","cookies":"SAPISID=headless; SID=x"}' | jsonq 'd["ticket"]')
rpc libraries.add "{\"kind\":\"ytmusic\",\"name\":\"\",\"session\":\"$ticket\"}" >/dev/null
wait_until "the library to be added" 30 has_library
lib=$(library)
synced() { [ "$(libfield 'l.get("synced", False)')" = True ]; }
wait_until "the first sync" 120 synced

# 1. paged search: every page of songs is new, and the list ends
p1=$(page tracks a)
cursor=$(jsonq 'd["cursor"]' <<<"$p1")
ids1=$(jsonq '[t["id"] for t in d["items"]]' <<<"$p1")
p2=$(page tracks a "$cursor")
ids2=$(jsonq '[t["id"] for t in d["items"]]' <<<"$p2")
fact "songs page one holds a page" "$(jsonq 'len(d["items"])' <<<"$p1")" 5
fact "songs page one has a cursor" "$([ -n "$cursor" ] && echo yes || echo no)" yes
fact "songs page two adds new songs" "$(python3 -I -c 'import sys; a, b = eval(sys.argv[1]), eval(sys.argv[2]); print(len(b) > 0 and not set(a) & set(b))' "$ids1" "$ids2")" True
walked=$(
    cur=""
    n=0
    ids=""
    while :; do
        r=$(page tracks a "$cur")
        ids="$ids $(jsonq '" ".join(t["id"] for t in d["items"])' <<<"$r")"
        n=$((n + 1))
        cur=$(jsonq 'd["cursor"]' <<<"$r")
        { [ -z "$cur" ] || [ "$n" -ge 20 ]; } && break
    done
    echo "$n $(echo "$ids" | tr ' ' '\n' | grep -c .) $(echo "$ids" | tr ' ' '\n' | grep . | sort -u | wc -l)"
)
fact "the song pages end with every song once (pages, songs, distinct)" "$walked" "3 15 15"
fact "album pages continue" "$(jsonq '[len(d["items"]), d["cursor"] != ""]' <<<"$(page albums a)")" "[3, True]"
fact "the artists list ends without a cursor" "$(jsonq '[len(d["items"]), d["cursor"]]' <<<"$(page artists a)")" "[2, '']"
fact "a made-up cursor is refused" "$(page tracks a "bad cursor" | grep -c 'invalid cursor')" 1
fact "the searches were sent without the session" "$(ytstate 'd["calls"].get("searchSigned", 0)')" 0

# 2. an artist's songs and releases
aurora=UCheadlessAurora0001
artist=$(rpc catalog.artist "{\"library\":\"$lib\",\"id\":\"$aurora\"}")
songs_id=$(jsonq 'd["songsId"]' <<<"$artist")
fact "the artist names its songs playlist" "$songs_id" OLAK5uy_songsar1headless
fact "the top songs are a short list" "$(jsonq 'len(d["topTracks"])' <<<"$artist")" 3
fact "the artist carries its subscribers as a number" "$(jsonq 'd["artist"].get("subscribers")' <<<"$artist")" 17400
fact "the top songs carry their plays as numbers" "$(jsonq '[t.get("plays") for t in d["topTracks"]]' <<<"$artist")" "[512000, 98000, 12345]"
songs_reads=$(ytstate "d['calls'].get('songs:$aurora', 0)")
songs=$(rpc catalog.playlist "{\"library\":\"$lib\",\"id\":\"$songs_id\"}")
fact "the songs playlist lists every song across pages" "$(jsonq 'sorted(t["id"] for t in d["tracks"])' <<<"$songs")" \
    "['headless101', 'headless102', 'headless103', 'headless201', 'headless202', 'headless203', 'headless501', 'headless601', 'headless602']"
releases=$(rpc catalog.artistReleases "{\"library\":\"$lib\",\"id\":\"$aurora\"}")
fact "releases are newest first" "$(jsonq '[a["name"] for a in d]' <<<"$releases")" "['Fresh Air', 'Morning Tide', 'Second Wind', 'First Light']"
fact "releases have no repeat" "$(jsonq 'len({a["id"] for a in d}) == len(d)' <<<"$releases")" True
fact "releases carry their year" "$(jsonq '[a["year"] for a in d] == sorted((a["year"] for a in d), reverse=True) and all(a["year"] for a in d)' <<<"$releases")" True
fact "releases hold albums and singles" "$(jsonq 'sorted({a["releaseType"] for a in d})' <<<"$releases")" "['album', 'single']"
fact "the single is typed" "$(jsonq '[a["releaseType"] for a in d if a["name"] == "Fresh Air"]' <<<"$releases")" "['single']"
# all songs: Second Wind's and Fresh Air's 1.2B tie keeps the playlist's order
artist_songs() { rpc catalog.artistSongs "{\"library\":\"$lib\",\"id\":\"$aurora\",\"sort\":\"$1\",\"cursor\":\"${2:-}\"}"; }
by_plays=$(artist_songs plays)
fact "all songs by plays, most first" "$(jsonq '[[t["id"], t.get("plays")] for t in d["items"]]' <<<"$by_plays")" \
    "[['headless202', 1200000000], ['headless501', 1200000000], ['headless203', 865000000], ['headless601', 7300000], ['headless101', 512000], ['headless602', 512000], ['headless102', 98000], ['headless103', 12345], ['headless201', 870]]"
fact "all songs newest first, by the year of their release" "$(jsonq '[t["id"] for t in d["items"]]' <<<"$(artist_songs newest)")" \
    "['headless501', 'headless601', 'headless602', 'headless201', 'headless202', 'headless203', 'headless101', 'headless102', 'headless103']"
walked=$(
    cur=""
    n=0
    ids=""
    while :; do
        r=$(artist_songs newest "$cur")
        ids="$ids $(jsonq '" ".join(t["id"] for t in d["items"])' <<<"$r")"
        n=$((n + 1))
        cur=$(jsonq 'd["cursor"]' <<<"$r")
        { [ -z "$cur" ] || [ "$n" -ge 20 ]; } && break
    done
    echo "$n $(echo "$ids" | tr ' ' '\n' | grep -c .) $(echo "$ids" | tr ' ' '\n' | grep . | sort -u | wc -l)"
)
fact "the song cursor walk returns every song once (pages, songs, distinct)" "$walked" "1 9 9"
fact "a cursor at the end is an empty last page" "$(jsonq '[len(d["items"]), d["cursor"]]' <<<"$(artist_songs plays 9)")" "[0, '']"
fact "a cursor past the end is refused" "$(artist_songs plays 10 | grep -c 'invalid cursor')" 1
fact "an unknown song order is refused" "$(artist_songs popular | grep -c '"error"')" 1
popular=$(rpc catalog.artistReleases "{\"library\":\"$lib\",\"id\":\"$aurora\",\"sort\":\"popular\"}")
fact "popular releases by the summed plays of their songs" "$(jsonq '[a["name"] for a in d]' <<<"$popular")" \
    "['Second Wind', 'Fresh Air', 'Morning Tide', 'First Light']"
fact "all songs and Popular read the songs list once" "$(ytstate "d['calls'].get('songs:$aurora', 0)")" "$((songs_reads + 2))"

# 3. the three Home shelves of the account
shelf() { rpc catalog.homeShelf "{\"library\":\"$lib\",\"id\":\"$1\"}"; }
mixes=$(shelf mixes)
fact "Mixes for you is the page without Liked Music" "$(jsonq '[i["playlist"]["name"] for i in d["items"]]' <<<"$mixes")" "['Replay Mix', 'Discover Mix', 'My Mix 1', 'New Release Mix']"
fact "the mixes shelf has the page's title" "$(jsonq 'd["title"]' <<<"$mixes")" "Mixed for you"
discover=$(shelf discover)
fact "Discover is the Discover Mix's songs" "$(jsonq '[i["track"]["id"] for i in d["items"]]' <<<"$discover")" "['headless401', 'headless402', 'headless403', 'headless103', 'headless203']"
fact "Discover has the mix's title" "$(jsonq 'd["title"]' <<<"$discover")" "Discover Mix"
fresh=$(shelf new-from-artists)
# Morning Tide is from last year, which counts only through April
if [ "$(date +%-m)" -le 4 ]; then recent="['Fresh Air', 'Morning Tide']"; else recent="['Fresh Air']"; fi
fact "New from followed artists lists their recent releases" "$(jsonq '[i["album"]["name"] for i in d["items"]]' <<<"$fresh")" "$recent"
trending=$(shelf trending)
fact "Trending is the explore page's chart of songs" "$(jsonq '[d["title"], [i["track"]["id"] for i in d["items"]]]' <<<"$trending")" "['Trending', ['headless401', 'headless301', 'headless102', 'headless501']]"
fact "a Home shelf that doesn't exist is refused" "$(rpc catalog.homeShelf "{\"library\":\"$lib\",\"id\":\"listen-again\"}" | grep -c '"error"')" 1
fact "the mixes were read with the session" "$(ytstate 'd["calls"].get("FEmusic_mixed_for_you:signed", 0) > 0 and d["calls"].get("FEmusic_mixed_for_you:anon", 0) == 0')" True

# 4. Explore follows the account and has no artist shelf
explore=$(rpc catalog.explore "{\"library\":\"$lib\"}")
fact "Explore's chart shelves" "$(jsonq '[s["title"] for s in d["charts"]]' <<<"$explore")" "['Trending', 'New music videos']"
fact "no Explore shelf holds only artists" "$(jsonq 'any(all(i["type"] == "artist" for i in s["items"]) for s in d["charts"])' <<<"$explore")" False
fact "Explore's new releases" "$(jsonq '[a["name"] for a in d["newReleases"]]' <<<"$explore")" "['Fresh Air', 'Morning Tide', 'Night Garden']"
fact "Explore tells moods from genres on a page with genres first and a mixed grid in front" "$(jsonq '[[c["name"] for c in d["moods"]], [c["name"] for c in d["genres"]]]' <<<"$explore")" "[['Chill', 'Focus'], ['Electronic', 'Ambient']]"
fact "Explore was read with the session" "$(ytstate 'd["calls"].get("FEmusic_explore:signed", 0) > 0 and d["calls"].get("FEmusic_explore:anon", 0) == 0 and d["calls"].get("FEmusic_moods_and_genres:signed", 0) > 0')" True
fact "only the English reference of the moods page is read anonymously, once" "$(ytstate 'd["calls"].get("FEmusic_moods_and_genres:anon", 0)')" 1

# 5. Sync favorites: off keeps hearts in the app, on sends them
wait_until "the service's likes in Favorites" 30 favorites_are "['headless201', 'headless301']"
fact "Sync favorites is on at first" "$(libfield 'l.get("syncFavorites")')" True
rpc libraries.setOptions "{\"library\":\"$lib\",\"syncFavorites\":false}" >/dev/null
fact "the option shows in the library's entry" "$(libfield 'l.get("syncFavorites")')" False
fact "Favorites lose the service's likes" "$(favorite_ids)" "[]"
followed_ids() { rpc marks.favorites '{}' | jsonq "sorted(a['id'] for a in d['artists'] if a['library'] == '$lib')"; }
fact "the followed artists stay" "$(followed_ids)" "$(ytstate 'sorted(d["subscriptions"])')"
likes_before=$(ytstate 'd["calls"].get("like/like", 0)')
subs_sent() { ytstate 'sum(n for k, n in d["calls"].items() if k.startswith("subscription/"))'; }
subs_before=$(subs_sent)
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless202\",\"favorite\":true}" >/dev/null
fact "the heart is in Favorites" "$(favorite_ids)" "['headless202']"
# headless401 is only in the catalog: the heart is the app's one record of it
rpc marks.setFavorite "{\"library\":\"$lib\",\"kind\":\"track\",\"id\":\"headless401\",\"favorite\":true}" >/dev/null
wait_until "the catalog-only heart in Favorites" 30 favorites_are "['headless202', 'headless401']"
rpc libraries.scan "{\"library\":\"$lib\"}" >/dev/null
last_scan=$(libfield 'l.get("lastScan", 0)')
scanned_after() { [ "$(libfield 'l.get("lastScan", 0)')" -gt "$1" ]; }
wait_until "a sync with Sync favorites off" 90 scanned_after "$last_scan"
fact "a sync leaves the app's hearts alone, a catalog-only one too" "$(favorite_ids)" "['headless202', 'headless401']"
fact "the hearts stayed off the service" "$(ytstate 'd["liked"]')" "['headless201', 'headless301']"
fact "no like was sent while Sync favorites was off" "$(ytstate 'd["calls"].get("like/like", 0)')" "$likes_before"
fact "no follow or unfollow was sent either" "$(subs_sent)" "$subs_before"
fact "the followed artists stay through a sync" "$(followed_ids)" "$(ytstate 'sorted(d["subscriptions"])')"
rpc libraries.setOptions "{\"library\":\"$lib\",\"syncFavorites\":true}" >/dev/null
wait_until "the likes at the service" 60 state_is '"headless202" in d["liked"] and "headless401" in d["liked"]'
wait_until "the service's likes back in Favorites" 60 favorites_are "['headless201', 'headless202', 'headless301', 'headless401']"
fact "the two hearts reached the service in all" "$(ytstate 'd["calls"].get("like/like", 0)')" "$((likes_before + 2))"
fact "the option shows on again" "$(libfield 'l.get("syncFavorites")')" True

# 6. the Albums list holds the saved albums, every liked, library and saved-album song is a track with its album
fact "Albums are the saved albums only" "$(rpc browse.albums "{\"library\":\"$lib\"}" | jsonq 'sorted(a["name"] for a in d)')" "['First Light', 'Night Signals']"
tracks=$(rpc browse.tracks "{\"library\":\"$lib\",\"limit\":500}")
fact "the library and liked songs and the saved albums' songs are tracks" "$(jsonq 'sorted(t["id"] for t in d["tracks"])' <<<"$tracks")" \
    "['headless101', 'headless102', 'headless103', 'headless201', 'headless202', 'headless301', 'headless302', 'headless303', 'headless401']"
album_id=$(jsonq '[t["albumId"] for t in d["tracks"] if t["id"] == "headless201"][0]' <<<"$tracks")
fact "a liked song of an unsaved album keeps its album link" "$album_id" MPREb_headlessSecondWind
fact "that album opens with the song" "$(rpc browse.album "{\"library\":\"$lib\",\"id\":\"$album_id\"}" | jsonq '[d["name"], "headless201" in [t["id"] for t in d["tracks"]]]')" "['Second Wind', True]"

# 7. the page shape diagnostic reads a page through the session and prints its structure without any text
shape=$(rpc dev.pageShape "{\"library\":\"$lib\",\"page\":\"mixes\"}" | jsonq 'd["report"]')
fact "the mixes shape names the grid and the parser's mixes" "$(grep -c -e 'gridRenderer header=' -e '^parser: [0-9]* mixes' <<<"$shape")" 2
fact "the mixes shape holds no title of the page" "$(grep -c -e 'My Mix' -e 'Discover' <<<"$shape")" 0
fact "a page it doesn't know is refused" "$(rpc dev.pageShape "{\"library\":\"$lib\",\"page\":\"nope\"}" | python3 -I -c 'import json,sys; print(json.load(sys.stdin).get("error", ""))' | grep -c 'unknown page')" 1

# 8. a Metrolist backup imported from the Playlists tab, and a Metrolist CSV over IPC
python3 -I - "$HOME" <<'PY'
import sqlite3, sys, zipfile
home = sys.argv[1]
db = sqlite3.connect(home + "/song.db")
db.executescript("""
CREATE TABLE song (id TEXT, title TEXT, duration INTEGER, liked INTEGER, likedDate INTEGER);
CREATE TABLE artist (id TEXT, name TEXT, bookmarkedAt INTEGER);
CREATE TABLE song_artist_map (songId TEXT, artistId TEXT, position INTEGER);
CREATE TABLE playlist (id TEXT, name TEXT, browseId TEXT, bookmarkedAt INTEGER, isLocal INTEGER, remoteSongCount INTEGER);
CREATE TABLE playlist_song_map (playlistId TEXT, songId TEXT, position INTEGER);
CREATE TABLE event (songId TEXT, timestamp INTEGER, playTime INTEGER);
INSERT INTO song VALUES ('headless101', 'And this', 210, 0, NULL), ('headless102', 'From the backup', 200, 1, 1700000000000),
    ('headless302', 'Also from it', 180, 0, NULL);
INSERT INTO artist VALUES ('UCheadlessBackup00001', 'Backup artist', NULL);
INSERT INTO song_artist_map VALUES ('headless102', 'UCheadlessBackup00001', 0), ('headless302', 'UCheadlessBackup00001', 0);
INSERT INTO playlist VALUES ('LPrun', 'Morning run', NULL, NULL, 0, NULL), ('LPseen', 'Only looked at', 'PLheadlessSeen', NULL, 0, 1),
    ('LPkept', 'Saved on the phone', 'PLheadlessKept', 1700000000000, 0, 1);
INSERT INTO playlist_song_map VALUES ('LPrun', 'headless302', 0), ('LPrun', 'headless102', 1), ('LPseen', 'headless101', 0),
    ('LPkept', 'headless101', 0);
INSERT INTO event VALUES ('headless102', 1700000000000, 90000);
""")
db.commit()
db.close()
def pack(name):
    with zipfile.ZipFile(home + "/" + name, "w", zipfile.ZIP_DEFLATED) as z:
        z.write(home + "/song.db", "song.db")

pack("backup.zip")
# a later backup of the same phone, with one more play
db = sqlite3.connect(home + "/song.db")
db.executescript("""
INSERT INTO song VALUES ('headless603', 'Only in history', 200, 0, NULL);
INSERT INTO event VALUES ('headless603', 1700000500000, 150000);
""")
db.commit()
db.close()
pack("later.zip")
PY
named() { rpc localPlaylists.list '{}' | jsonq "[p['id'] for p in d if p['name'] == '$1']"; }
rows_of() { rpc localPlaylists.get "{\"id\":\"$1\"}" | jsonq '[[t["id"], t["title"], t["duration"] > 0, bool(t.get("artistId"))] for t in d["tracks"]]'; }
ui go playlists
settle 2
clicknamed Import
settle 1.5
shot ytmdata-import-prompt
wtype "~/backup.zip"
wtype -k Return
has_run() { [ "$(named 'Morning run')" != "[]" ]; }
wait_until "the backup's playlist" 30 has_run
settle 1.5
shot ytmdata-imported
run=$(rpc localPlaylists.list '{}' | jsonq "[p['id'] for p in d if p['name'] == 'Morning run'][0]")
kept() { [ "$(named 'Saved on the phone')" != "[]" ]; }
wait_until "the saved account playlist the account doesn't list" 30 kept
fact "a playlist only looked at is not imported" "$(named 'Only looked at')" "[]"
fact "the backup's playlist in its order" "$(rows_of "$run" | grep -o "headless[0-9]*" | tr '\n' ' ')" "headless302 headless102 "
wait_until "the like at the service" 30 state_is '"headless102" in d["liked"]'
go history
settle 2
fact "the later play isn't in the history yet" "$(ask mainShown 'Only in history')" 0
# refused while the first import still sends
again() { ! rpc localPlaylists.import "{\"path\":\"$HOME/later.zip\"}" | grep -q '"error"'; }
wait_until "the later backup's import" 30 again
listed() { [ "$(ask mainShown 'Only in history')" != 0 ]; }
wait_until "the open history to show the imported play" 30 listed
settle 1.5
shot ytmdata-history
fact "a second import adds no playlist" "$(named 'Morning run' | grep -o "'" | wc -l)" 2
printf 'Title,Artist,Album,URL\n"Guessed","Someone","","https://music.youtube.com/watch?v=headless602"\n' >"$HOME/Evening.csv"
rpc localPlaylists.import "{\"path\":\"$HOME/Evening.csv\"}" >/dev/null
evening=$(rpc localPlaylists.list '{}' | jsonq "[p['id'] for p in d if p['name'] == 'Evening'][0]")
completed() { rows_of "$evening" | grep -q "True, True"; }
wait_until "the CSV's track completed by the service" 30 completed
go playlists
settle 2
shot ytmdata-playlists

ui go home
settle 2
shot ytmdata-home
[ "$failed" = 0 ]
