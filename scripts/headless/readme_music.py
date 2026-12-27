#!/usr/bin/env python3
"""The music of readme.sh, from the fixture readme/music.json: real tags and cover art, silent audio; and
the generated index of large.sh.

usage: readme_music.py build FIXTURE LIBRARY YTM CACHE
       readme_music.py curation FIXTURE > LIST.md
       readme_music.py prune FIXTURE LIST.md
       readme_music.py large DB LIBRARY_ID FOLDER COUNT

build writes one silent FLAC per track of the fixture's "library" into LIBRARY (ARTIST/ALBUM/, with cover.jpg), and the
fixture as YTM/readme.json with every YouTube Music picture as YTM/covers/c<sha1 of its URL>.jpg, which is what the fake
server's readme mode reads. Pictures are downloaded once into CACHE and reused from there; one that fails is left out.
curation prints every item of the fixture as a checklist line under its section. prune drops from the fixture every item
whose line is no longer in LIST.md (or is struck through with ~~), so deleting a line there removes the item.
"""
import concurrent.futures
import hashlib
import json
import os
import re
import shutil
import sqlite3
import subprocess
import sys
import urllib.parse
import urllib.request

HOSTS = {"yt3.googleusercontent.com", "yt3.ggpht.com", "lh3.googleusercontent.com", "i.ytimg.com", "music.youtube.com"}
MAX_PICTURE = 5 << 20


def cover_key(url):
    """Must match cover_key in fakeytmusic.py."""
    return "c" + hashlib.sha1(url.encode()).hexdigest()[:16]


def safe(s):
    return re.sub(r"[/\\:*?\"<>|\x00-\x1f]", "_", s)[:120]


def sized(url, size):
    """The URL of a picture at about size pixels: googleusercontent scales by its suffix, the others come as they are."""
    host = urllib.parse.urlsplit(url).hostname or ""
    if host.endswith("googleusercontent.com"):
        return re.sub(r"=[swh]\d+[^/]*$", "", url) + f"=w{size}-h{size}-l90-rj"
    return url


def picture(url, size, cache):
    """A square JPEG of the picture at url from the cache, downloaded on the first call; None when it can't be had."""
    parts = urllib.parse.urlsplit(url)
    if parts.scheme != "https" or parts.hostname not in HOSTS:
        print(f"skipped picture from {parts.hostname}", file=sys.stderr)
        return None
    out = os.path.join(cache, f"{hashlib.sha1(url.encode()).hexdigest()}-{size}.jpg")
    if os.path.exists(out):
        return out
    raw = out + ".download"
    # the headless session points the proxy variables at a dead port; pictures come straight from YouTube
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    try:
        with opener.open(urllib.request.Request(sized(url, size), headers={"User-Agent": "Mozilla/5.0"}), timeout=20) as r:
            data = r.read(MAX_PICTURE + 1)
        if len(data) > MAX_PICTURE:
            raise ValueError("picture too large")
        with open(raw, "wb") as f:
            f.write(data)
        # video thumbnails are 4:3 with the 16:9 picture letterboxed in it
        crop = "crop='ih*3/4':'ih*3/4'" if parts.hostname == "i.ytimg.com" else "crop='min(iw,ih)':'min(iw,ih)'"
        subprocess.run(["ffmpeg", "-loglevel", "error", "-y", "-i", raw, "-frames:v", "1", "-vf", f"{crop},scale={size}:{size}",
                        "-q:v", "3", out + ".tmp.jpg"], check=True, stdin=subprocess.DEVNULL, timeout=60)
        os.replace(out + ".tmp.jpg", out)
        return out
    except Exception as e:
        print(f"no picture for {url[:60]}: {e}", file=sys.stderr)
        return None
    finally:
        for leftover in (raw, out + ".tmp.jpg"):
            if os.path.exists(leftover):
                os.remove(leftover)


def silent(seconds, cover, tags, out):
    cmd = ["ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", "anullsrc=r=44100:cl=mono"]
    if cover:
        cmd += ["-i", cover, "-map", "0", "-map", "1", "-c:v", "copy", "-disposition:v", "attached_pic"]
    cmd += ["-t", str(int(min(seconds, 1200)))]
    for k, v in tags.items():
        cmd += ["-metadata", f"{k}={v}"]
    subprocess.run(cmd + [out], check=True, stdin=subprocess.DEVNULL, timeout=120)


def ytm_pictures(ytm):
    urls = [m["cover"] for key in ("mixes", "discover", "newFromArtists", "newReleases", "trending", "videos", "liked") for m in ytm[key]]
    urls += list(ytm["artists"].values())
    urls += [p["cover"] for p in ytm["playlists"]] + [t["cover"] for p in ytm["playlists"] for t in p["tracks"]]
    return sorted(set(urls))


def build(fixture_path, library, ytm_dir, cache):
    with open(fixture_path) as f:
        fixture = json.load(f)
    os.makedirs(cache, exist_ok=True)
    covers = os.path.join(ytm_dir, "covers")
    os.makedirs(covers, exist_ok=True)
    with concurrent.futures.ThreadPoolExecutor(8) as pool:
        local = list(pool.map(lambda a: picture(a["cover"], 800, cache), fixture["library"]))
        remote = ytm_pictures(fixture["ytmusic"])
        for url, got in zip(remote, pool.map(lambda u: picture(u, 400, cache), remote)):
            if got:
                shutil.copyfile(got, os.path.join(covers, cover_key(url) + ".jpg"))
    jobs = []
    for album, cover in zip(fixture["library"], local):
        folder = os.path.join(library, safe(album["artist"]), safe(album["album"]))
        os.makedirs(folder, exist_ok=True)
        if cover:
            shutil.copyfile(cover, os.path.join(folder, "cover.jpg"))
        for t in album["tracks"]:
            tags = {"title": t["title"], "artist": album["artist"], "album": album["album"], "track": t["no"], "date": album["year"],
                    "genre": album["genre"]}
            jobs.append((t["seconds"], cover, tags, os.path.join(folder, f"{t['no']:02d} {safe(t['title'])}.flac")))
    with concurrent.futures.ThreadPoolExecutor(4) as pool:
        list(pool.map(lambda j: silent(*j), jobs))
    shutil.copyfile(fixture_path, os.path.join(ytm_dir, "readme.json"))
    print(f"{len(fixture['library'])} albums, {len(jobs)} tracks, {len(os.listdir(covers))} of {len(remote)} YouTube Music pictures")


def song_line(t, year=None):
    tail = ", ".join(str(x) for x in (t.get("album"), year) if x)
    return f"{t['artist']} - {t['title']}" + (f" ({tail})" if tail else "")


def release_line(a):
    return f"{a['artist']} - {a['title']} ({a['type']}" + (f", {a['year']})" if a.get("year") else ")")


# key, heading, the list in the fixture, its line; each line names one item
def sections(fixture):
    ytm = fixture["ytmusic"]
    out = [("library", "Local library (silent files)", None, None)]
    out += [
        ("mixes", "YouTube Music: Mixed for you", ytm["mixes"], lambda m: f"{m['subtitle']} - {m['title']} (Mix)"),
        ("discover", "YouTube Music: Discover Mix", ytm["discover"], song_line),
        ("newFromArtists", "YouTube Music: New from followed artists", ytm["newFromArtists"], release_line),
        ("newReleases", "YouTube Music: Explore, new releases", ytm["newReleases"], release_line),
        ("trending", "YouTube Music: Explore, trending", ytm["trending"], song_line),
        ("videos", "YouTube Music: Explore, new music videos", ytm["videos"], song_line),
        ("moods", "YouTube Music: Moods", ytm["moods"], lambda m: f"Mood - {m['name']}"),
        ("genres", "YouTube Music: Genres", ytm["genres"], lambda m: f"Genre - {m['name']}"),
        ("liked", "YouTube Music: saved songs", ytm["liked"], song_line),
        ("playlists", "YouTube Music: saved playlists", ytm["playlists"], lambda p: f"Playlist - {p['title']} ({len(p['tracks'])} songs)"),
    ]
    return out


def library_lines(fixture):
    return [(a, t, song_line(dict(t, artist=a["artist"], album=a["album"]), a["year"])) for a in fixture["library"] for t in a["tracks"]]


def curation(fixture_path):
    with open(fixture_path) as f:
        fixture = json.load(f)
    print("# README screenshot music\n")
    print("Delete the line of everything that shouldn't be shown (or strike it with ~~), then run "
          "`python3 -I scripts/headless/readme_music.py prune scripts/headless/readme/music.json THIS_FILE`. "
          "Lines left alone stay. Keep the `##` headings.\n")
    for key, heading, items, line in sections(fixture):
        print(f"## {key}: {heading}\n")
        lines = [l for _, _, l in library_lines(fixture)] if key == "library" else [line(i) for i in items]
        print("\n".join(f"- [ ] {l}" for l in lines) + "\n")
    print("## artists: YouTube Music: followed artists' pictures\n")
    print("\n".join(f"- [ ] Artist - {name}" for name in fixture["ytmusic"]["artists"]))


def kept_lines(list_path):
    """The lines left under each heading, as a multiset per section key."""
    kept, key = {}, None
    with open(list_path) as f:
        for raw in f:
            m = re.match(r"##\s+(\w+):", raw)
            if m:
                key = m.group(1)
                kept.setdefault(key, [])
                continue
            m = re.match(r"\s*- \[[ xX]\] (.*\S)\s*$", raw)
            if key and m and "~~" not in m.group(1):
                kept[key].append(m.group(1))
    return kept


def take(kept, key, line):
    left = kept.get(key, [])
    if line in left:
        left.remove(line)
        return True
    return False


def prune(fixture_path, list_path):
    with open(fixture_path) as f:
        fixture = json.load(f)
    kept = kept_lines(list_path)
    missing = [key for key, *_ in sections(fixture) if key not in kept] + ([] if "artists" in kept else ["artists"])
    if missing:
        sys.exit(f"the list has no heading for {', '.join(missing)}; nothing changed")
    before = json.dumps(fixture)
    for a in fixture["library"]:
        a["tracks"] = [t for t in a["tracks"] if take(kept, "library", song_line(dict(t, artist=a["artist"], album=a["album"]), a["year"]))]
    fixture["library"] = [a for a in fixture["library"] if a["tracks"]]
    ytm = fixture["ytmusic"]
    for key, _, items, line in sections(fixture)[1:]:
        ytm[key] = [i for i in items if take(kept, key, line(i))]
    ytm["artists"] = {name: url for name, url in ytm["artists"].items() if take(kept, "artists", f"Artist - {name}")}
    if json.dumps(fixture) == before:
        print("nothing to prune")
        return
    with open(fixture_path + ".tmp", "w") as f:
        f.write(json.dumps(fixture, ensure_ascii=False, indent=1) + "\n")
    os.replace(fixture_path + ".tmp", fixture_path)
    counts = {k: len(v) for k, v in ytm.items()}
    print(f"library: {len(fixture['library'])} albums, {sum(len(a['tracks']) for a in fixture['library'])} tracks; youtube music: {counts}")


WORDS = ("amber river echo velvet northern paper signal glass harbor winter motion silver orbit quiet ember "
         "lantern meadow static coral neon thunder willow café über señor déjà étoile").split()
GENRES = ["Rock", "Pop", "Jazz", "Electronic", "Classical", "Hip-Hop", "Folk", "Metal", "Ambient", "Soul"]


def phrase(n, words):
    """words words picked by the number n: the same library on every run."""
    return " ".join(WORDS[(n * p + i * 7 + n // len(WORDS)) % len(WORDS)] for i, p in enumerate((1, 11, 17)[:words])).title()


def large(db_path, library, folder, count):
    """count tracks of an already added local library, straight into the daemon's index: each row has an empty file with
    the stamp the index holds, so a scan finds nothing to read."""
    mtime = 1_600_000_000
    db = sqlite3.connect(db_path, timeout=30)
    with db:
        artists, albums, tracks, items = [], [], [], []
        for i in range(count):
            album, number = divmod(i, 12)
            artist = album // 5
            artist_id, album_id = f"ar{artist}", f"al{album}"
            artist_name = f"{phrase(artist, 2)} {artist}"
            album_name, year, title = f"{phrase(album, 2)} {album}", 1960 + album % 65, f"{phrase(i, 3)} {i}"
            where = os.path.join(folder, f"{artist:04d}", f"{album:05d}")
            path = os.path.join(where, f"{number + 1:02d}.flac")
            if number == 0:
                os.makedirs(where, exist_ok=True)
                albums.append((library, album_id, album_name, artist_name, artist_id, year, mtime + album))
                items.append((library, "album", album_id, 0, artist_id))
                if album % 5 == 0:
                    artists.append((library, artist_id, artist_name))
            open(path, "w").close()
            os.utime(path, (mtime + album, mtime + album))
            tracks.append((library, f"t{i:06d}", path, title, artist_name, artist_id, album_name, album_id, artist_name,
                           number + 1, 1, year, GENRES[album % len(GENRES)], 120 + i % 240, 0, (mtime + album) * 10**9, 0,
                           "FLAC", 900))
            items.append((library, "track", f"t{i:06d}", 0, artist_id))
        db.executemany("INSERT INTO artists (library_id, id, name) VALUES (?, ?, ?)", artists)
        db.executemany("INSERT INTO albums (library_id, id, name, artist, artist_id, year, added) VALUES (?, ?, ?, ?, ?, ?, ?)", albums)
        db.executemany("INSERT INTO tracks (library_id, id, path, title, artist, artist_id, album, album_id, album_artist, "
                       "track_no, disc_no, year, genre, duration, size, mtime, scan_gen, format, bitrate) "
                       "VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)", tracks)
        db.executemany("INSERT INTO item_artists VALUES (?, ?, ?, ?, ?)", items)
        # measured already: measuring empty files would write all through the run
        db.execute("UPDATE tracks SET silence_start = 0, silence_end = 0, loudness_state = 'failed' WHERE library_id = ?", (library,))
        db.execute("UPDATE libraries SET last_scan = unixepoch() WHERE id = ?", (library,))
    db.close()


if __name__ == "__main__":
    args = sys.argv[1:]
    if args[:1] == ["build"] and len(args) == 5:
        build(*args[1:])
    elif args[:1] == ["curation"] and len(args) == 2:
        curation(args[1])
    elif args[:1] == ["prune"] and len(args) == 3:
        prune(*args[1:])
    elif args[:1] == ["large"] and len(args) == 5:
        large(args[1], args[2], args[3], int(args[4]))
    else:
        sys.exit(__doc__)
