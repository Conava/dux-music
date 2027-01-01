#!/usr/bin/env python3
"""A fake YouTube Music (InnerTube) server for headless runs, on 127.0.0.1 and a free port, over TLS.

usage: fakeytmusic.py prepare DIR
       fakeytmusic.py serve DIR PORTFILE CERT KEY

prepare writes DIR/<video id>.webm (Opus) and DIR/<video id>.m4a (AAC, fragmented) for every song with ffmpeg.
serve answers the endpoints the daemon calls, in the renderer shapes of the recorded responses the Go parsers
are tested against, and writes its port to PORTFILE once it listens. The port is TLS because the client keeps
only https thumbnails: point DMUSIC_YTMUSIC_BASE at https://127.0.0.1:<port> and SSL_CERT_FILE at CERT.

A request counts as signed in when its Cookie header holds SAPISID=headless and its Authorization carries the
matching SAPISIDHASH. While PORTFILE's sibling file "refuse" exists, every call answers logged out (an expired
session). While its sibling file "anonymous" exists, the library is one without an account: a request that carries any
session (a SID or SAPISID cookie, or an Authorization header) is counted as "sessionInAnonymous" and answers 401. While
its sibling file "nofollow" exists, the account follows no artists (an empty New from followed artists). While its sibling file "hold" names part of a browse id or continuation token, those browses get no answer. A file "holdread" does the same, but answers with what was there when the browse came, in the order they came. While its sibling file "noedit" exists, playlist edits are refused. While its sibling file "ownpage" holds a number of rows (1 to 100), the own playlist (Road Mix) grows to eight songs and answers that many rows a page (its continuations carry "CONT:own_" tokens). While its sibling file "playlistpage" holds a number of rows (1 to 100), the Discover Mix answers that many rows a page, so a playlist takes several pages (its continuations carry "MIX-" tokens). The writes (likes, saved albums, subscriptions, playlist edits) change in-memory state, which
GET /state reports for scenarios (with a count per endpoint, per browse page that only a signed-in
request may read, and per first page of an artist's songs playlist as "songs:<artist id>", and as "misreads" every
browse that asked for a page with another kind's id). Filtered searches answer in pages of SEARCH_PAGE rows with continuation tokens. The player
endpoint offers Opus in WebM and AAC in fragmented MP4 whose URLs point back here and names the two play report addresses, which /api/stats answers (GET /state lists the signed reports as "reports"; the history lists what was reported): /videoplayback answers a
Range header with 403 and a "&range=a-b" query with that slice, as googlevideo does. While PORTFILE's sibling file
"block" exists, it refuses every video with the bot check instead; the sibling file "aged" lists video ids (one per
line) that answer with the age gate. The sibling files "slow" and "slowmedia" hold milliseconds (at most 10000) that
the player endpoint and every media response wait before they answer.
While the sibling file "readme.json" exists (only readme.sh writes it), the first browse replaces the catalog with the
one it holds, and /cover/KEY and /image/mixart?pic=KEY serve the picture DIR/covers/KEY.jpg.
While the sibling file "nolist" exists, account/accounts_list names no account.
While the sibling file "accounts" exists, a request is signed in only with a SID it lists, one "SID HANDLE NAME" per
line, and the account menu names that account. While the sibling file "switcher" exists, the session holds three
accounts in the account switcher: Headless (X-Goog-AuthUser 0), its brand account Headless Brand (AuthUser 0 with
X-Goog-PageId and onBehalfOfUser 104000000000000000001) and Second Account (AuthUser 1). account/accounts_list answers for the one Google account at AuthUser (its email in the
section list's header, an item for it and its brand accounts) and fails from AuthUser 2; with a requestType in its body it
lists nothing. The account menu names the one
a request acts as, and each account has its own likes, saved albums, followed artists, playlists, mixes and Home picks,
which its requests read and write (the brand account likes headless401, the second headless202). GET /state reports
each account's library as "accounts" by identity ("AUTHUSER" or "AUTHUSER:PAGEID"), the signed-in requests per identity
("identities") and the library song lists read per identity ("songReads"). While the sibling file "down" exists, every
connection is reset before its handshake, as a network that is down. While the sibling file "rotate" holds a value, the next signed-in request
is answered with Set-Cookie __Secure-3PSIDTS of that value, and from then on only that value is signed in. GET /state
also reports "session": the value handed out last ("psidts") and the signed-in requests per __Secure-3PSIDTS value
("seen") and per SID ("sids").
music/get_search_suggestions completes any text with " online" and " live" (GET /state counts it, and "suggestionsSigned" the calls that carried a session). While the sibling file "ai" exists, the catalog also holds the "Quartz" songs the AI filter is tested with, found by searching
"quartz": Quartz Bloom (AI_LABELLED) and Quartz Echo by Aurora Vale, and Glow Saved (AI_LABELLED, a saved song), Quartz Haze and the album Quartz
Skies by the artist Quartz Static, whose id the list holds (AI_LISTED). Searching "velvet" finds the artist Velvet Static (AI_LEARNED, on no
list), its album Velvet Skies and its three songs, all AI_LABELLED: the labels alone show the artist as AI. A POST to next with a "fields" query is the AI label
check: it answers the masked reply of the ANDROID_MUSIC client, with the badge on AI_LABELLED videos, after the milliseconds
of the sibling file "aidelay"; Marsh Drift and Reed Drift (AI_LABELLED) close the Discover Mix, after more than a dozen others, and Cobalt Rune (AI_LABELLED) by Cobalt Static (AI_UNASKED) is reached by no page, only by searching "cobalt"; GET /aislist/blocklist.txt is the blocklist (AI_LISTED and made-up ids). GET /state counts
"aiLabel" (checks, and "aiLabel:<video id>" per song), "aiLabelWithSession" (checks that carried a session) and "aiList" (list downloads).
"""
import base64
import hashlib
import json
import os
import re
import socket
import ssl
import struct
import subprocess
import sys
import threading
import time
import zlib
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlsplit

ORIGIN = "https://music.youtube.com"
ACCOUNT = "Headless"
SECRET = "headless"
PAGE = 2  # rows per library page, so continuations are exercised
SEARCH_PAGE = {"tracks": 5, "albums": 3, "artists": 3, "playlists": 3}  # rows per filtered search page
MIX_PAGE = 10  # rows per page of the Discover Mix, in the bigger account
ENDLESS_PAGE = 100  # rows per page of every other mix, which always names a next page
HOLD_MAX = 60  # seconds a held browse waits at most
SONGS_PAGE = 2  # rows per page of an artist's songs playlist, so the first artist's takes four continuations
YEAR = time.localtime().tm_year
# Compact counts as YouTube Music writes them: subscribers per artist, plays picked per song.
SUBSCRIBERS = ["17.4K", "2.1M", "865"]
PLAYS = ["1.2B", "865M", "42M", "7.3M", "512K", "98K", "12,345", "870"]

AI_LISTED = "UCheadlessQuartzStatic01"
AI_LEARNED = "UCheadlessVelvet0001"
# an artist on no list whose one song only a search for "cobalt" reaches
AI_UNASKED = "UCheadlessCobalt00001"
AI_LABELLED = {"headlessAI1", "headlessAI4", "headlessAI5", "headlessAI6", "headlessAI7", "headlessAI8", "headlessAI9",
               "headlessAIA", "headlessAIB"}
AI_LABEL_URL = "//support.google.com/youtube/answer/15447836?hl=en"
# (id, title, artist id, album, seconds)
AI_TRACKS = [("headlessAI1", "Quartz Bloom", "UCheadlessAurora0001", "MPREb_headlessQuartzGlass", 41),
             ("headlessAI2", "Quartz Echo", "UCheadlessAurora0001", "MPREb_headlessQuartzGlass", 43),
             ("headlessAI3", "Quartz Haze", AI_LISTED, "MPREb_headlessQuartzSkies", 45),
             ("headlessAI4", "Glow Saved", "UCheadlessAurora0001", "MPREb_headlessQuartzGlass", 47),
             ("headlessAI5", "Zephyr Bloom", "UCheadlessAurora0001", "MPREb_headlessNightGarden", 49),
             ("headlessAI6", "Marsh Drift", "UCheadlessAurora0001", "MPREb_headlessNightGarden", 51),
             ("headlessAI7", "Reed Drift", "UCheadlessAurora0001", "MPREb_headlessNightGarden", 53),
             ("headlessAI8", "Cobalt Rune", AI_UNASKED, "MPREb_headlessCobalt", 55),
             ("headlessAI9", "Velvet Hour", AI_LEARNED, "MPREb_headlessVelvet", 57),
             ("headlessAIA", "Velvet Tide", AI_LEARNED, "MPREb_headlessVelvet", 59),
             ("headlessAIB", "Velvet Veil", AI_LEARNED, "MPREb_headlessVelvet", 61)]

# (id, name)
ARTISTS = [
    ("UCheadlessAurora0001", "Aurora Vale"),
    ("UCheadlessCopper0002", "Copper Lane"),
    ("UCheadlessViolet0003", "Violet Ember"),
]
# (key, id, title, artist index, year, [(title, seconds)]); audio playlist ids are derived from the key
ALBUMS = [
    ("al1", "MPREb_headlessFirstLight", "First Light", 0, 2019,
     [("Dawn Chorus", 52), ("Open Window", 47), ("Slow Sunrise", 58)]),
    ("al2", "MPREb_headlessSecondWind", "Second Wind", 0, 2021,
     [("Tailwind", 49), ("Paper Kites", 55), ("Low Tide", 44)]),
    ("al3", "MPREb_headlessNightSignals", "Night Signals", 1, 2020,
     [("Neon Rain", 51), ("Late Train", 46), ("Blue Static", 57)]),
    ("al4", "MPREb_headlessNightGarden", "Night Garden", 2, 2023,
     [("Greenhouse", 53), ("Mirror Pond", 48), ("Soft Gravel", 50)]),
    ("al5", "MPREb_headlessFreshAir", "Fresh Air", 0, YEAR, [("Fresh Air", 6)]),
    ("al6", "MPREb_headlessMorningTide", "Morning Tide", 0, YEAR - 1, [("Morning Tide", 6), ("Low Sun", 6)]),
]
SINGLES = {"al5"}
# the discography grids of an artist page, by their params
ALBUMS_PARAMS = "ggMIegYIARoCAQI%3D"
SINGLES_PARAMS = "ggMIegYIAhoCAQI%3D"
# (id, title, mix kind in the cover URL, [video ids]): the Mixed for you page, after Liked Music
MIXES = [
    ("RDTMAK5uy_headlessReplay", "Replay Mix", 13, ["headless301", "headless302", "headless303"]),
    ("RDTMAK5uy_headlessDiscover", "Discover Mix", 6, ["headless401", "headless402", "headless403", "headless103", "headless203"]),
    ("RDTMAK5uy_headlessMyMix1", "My Mix 1", 8, ["headless101", "headless102"]),
    ("RDTMAK5uy_headlessNewRelease", "New Release Mix", 7, ["headless501", "headless601"]),
]
TRENDING = "PLheadlessTrending0001"
OWN_PLAYLIST = "PLheadlessRoadMix00001"
OTHER_PLAYLIST = "PLheadlessSunday000001"
MOODS = [("Chill", 0xFF4A90D9), ("Focus", 0xFF7B61C9)]
GENRES = [("Electronic", 0xFFD9774A), ("Ambient", 0xFF3FA37A)]

lock = threading.Lock()
BASE = ""
DIR = ""
REFUSE = ""
MORE = ""
README = ""
ANONYMOUS = ""
HOLD = ""
HOLDREAD = ""
NOEDIT = ""
OWN_PAGE = ""
PLAYLIST_PAGE = ""
NOFOLLOW = ""
WIDEPIC = ""
MANYPICKS = ""
ALLROWS = ""
BADPIC = ""
ROTATE = ""
ACCOUNTS = ""
AI = ""
AIDELAY = ""
SWITCHER = ""
DOWN = ""
more_added = [False]
own_extended = [False]
ai_added = [False]
readme_applied = [False]
tracks = {}  # video id -> dict
albums = {}  # album id -> dict
artists = {}  # artist id -> dict
# the play reports that arrived signed, as [playback|watchtime, video id]
reports = []
state = {}
# the library of each account of the "switcher" file, by identity ("AUTHUSER" or "AUTHUSER:PAGEID"); a request of one
# reads and writes its own, which answer() makes `state` for the request's time
ACCOUNT_STATES = {}
calls = {}
session = {"psidts": None, "seen": {}, "sids": {}, "identities": {}, "songReads": {}}
misreads = []  # "<kind read>:<browse id>" of every browse that read an id as a page of another kind
counter = [0]


def build_catalog():
    for i, (aid, name) in enumerate(ARTISTS):
        artists[aid] = {"id": aid, "name": name, "key": f"ar{i + 1}", "songs": f"OLAK5uy_songsar{i + 1}headless",
                        "subscribers": SUBSCRIBERS[i]}
    for n, (key, bid, title, ai, year, songs) in enumerate(ALBUMS, 1):
        al = {"key": key, "id": bid, "title": title, "artist": ARTISTS[ai][0], "year": year, "tracks": [],
              "audio": "OLAK5uy_" + key + "headless", "type": "Single" if key in SINGLES else "Album"}
        albums[bid] = al
        for k, (t, secs) in enumerate(songs, 1):
            vid = f"headless{n}{k:02d}"
            tracks[vid] = {"id": vid, "title": t, "album": bid, "artist": ARTISTS[ai][0], "seconds": secs,
                           "no": k, "freq": 200 + 37 * (n * 3 + k), "plays": PLAYS[(n * 3 + k) % len(PLAYS)]}
            al["tracks"].append(vid)
    state.update({
        "liked": ["headless201", "headless301"],
        "librarySongs": ["headless202", "headless201", "headless301"],
        "albums": [albums["MPREb_headlessFirstLight"]["id"], albums["MPREb_headlessNightSignals"]["id"]],
        "subscriptions": [ARTISTS[0][0]],
        "playlists": {
            OWN_PLAYLIST: {"name": "Road Mix", "own": True, "tracks": [["SET000001", "headless102"],
                                                                         ["SET000002", "headless203"],
                                                                         ["SET000003", "headless302"]]},
            OTHER_PLAYLIST: {"name": "Sunday Sessions", "own": False, "owner": "Radio Curator",
                             "tracks": [["SETo00001", "headless303"], ["SETo00002", "headless401"]]},
        },
    })
    counter[0] = 3
    ACCOUNT_STATES.update({
        "0": state,
        "0:" + BRAND_PAGE: {
            "liked": ["headless401"], "librarySongs": ["headless401"], "albums": [], "subscriptions": [ARTISTS[1][0]],
            "playlists": {"PLheadlessBrandList001": {"name": "Brand Picks", "own": True, "tracks": [["SETb00001", "headless402"]]}},
            "mixes": [("RDTMAK5uy_headlessBrandMix", "Brand Mix", 8, ["headless401", "headless402"])],
            "home": ("Brand picks", ["headless402", "headless403"])},
        "1": {
            "liked": ["headless202"], "librarySongs": ["headless202"], "albums": ["MPREb_headlessSecondWind"],
            "subscriptions": [ARTISTS[2][0]],
            "playlists": {"PLheadlessSecondList01": {"name": "Second Picks", "own": True, "tracks": [["SETs00001", "headless203"]]}},
            "mixes": [("RDTMAK5uy_headlessSecondMix", "Second Mix", 8, ["headless202", "headless203"])],
            "home": ("Picks for Second", ["headless203", "headless201"])},
    })


def add_ai():
    """The songs, album and artist of the "ai" file; the saved song joins the library's songs."""
    ai_added[0] = True
    artists[AI_LISTED] = {"id": AI_LISTED, "name": "Quartz Static", "key": "ai1", "songs": "OLAK5uy_songsai1headless",
                          "subscribers": "9.9K"}
    artists[AI_LEARNED] = {"id": AI_LEARNED, "name": "Velvet Static", "key": "ai2", "songs": "OLAK5uy_songsai2headless",
                           "subscribers": "1.2K"}
    artists[AI_UNASKED] = {"id": AI_UNASKED, "name": "Cobalt Static", "key": "ai3", "songs": "OLAK5uy_songsai3headless",
                           "subscribers": "310"}
    for bid, title, aid, key in (("MPREb_headlessQuartzGlass", "Quartz Glass", ARTISTS[0][0], "aq1"),
                                 ("MPREb_headlessQuartzSkies", "Quartz Skies", AI_LISTED, "aq2"),
                                 ("MPREb_headlessVelvet", "Velvet Skies", AI_LEARNED, "aq3"),
                                 ("MPREb_headlessCobalt", "Cobalt Skies", AI_UNASKED, "aq4")):
        albums[bid] = {"key": key, "id": bid, "title": title, "artist": aid, "year": 2025, "tracks": [],
                       "audio": "OLAK5uy_" + key + "headless", "type": "Album"}
    for n, (vid, title, aid, bid, secs) in enumerate(AI_TRACKS, 1):
        tracks[vid] = {"id": vid, "title": title, "album": bid, "artist": aid, "seconds": secs, "no": n,
                       "freq": 300 + 11 * n, "plays": PLAYS[n % len(PLAYS)]}
        albums[bid]["tracks"].append(vid)
    state["librarySongs"].append("headlessAI4")
    state["home"] = ("Quick picks", ["headlessAI5", "headless401", "headless302", "headless103"])
    # the Discover Mix: every other song, then two labelled ones past the first dozen a Home row checks
    rest = [v for v in tracks if not v.startswith("headlessAI")] + ["headlessAI6", "headlessAI7"]
    for i, (pid, title, kind, vids) in enumerate(MIXES):
        if kind == 6:
            MIXES[i] = (pid, title, kind, rest)


def label_page(vid):
    """The masked answer of the next endpoint for the AI label check."""
    overlay = {}
    if vid in AI_LABELLED:
        overlay["subtitleBadges"] = [{"musicInlineBadgeRenderer": {"onTap": {"elementsCommand": {"showActionSheetCommand": {
            "listOption": [{"type": {"componentType": {"model": {"musicInfoPanelDetailsModel": {"infoPanelDetailsViewModel": {
                "bodyText": {"commandRuns": [{"onTap": {"innertubeCommand": {"urlEndpoint": {"url": AI_LABEL_URL}}}}]}}}}}}}]}}}}}]
    return {"currentVideoEndpoint": {"watchEndpoint": {"videoId": vid}}, "playerOverlays": {"playerOverlayRenderer": overlay}}


def ai_list():
    ids = [f"UC{n:022d}" for n in range(1500)] + [AI_LISTED]
    return ("! made-up list for the headless runs\n" + "\n".join(ids) + "\n").encode()


def all_mixes():
    """The mixes of every account, which play whoever asks."""
    return MIXES + [m for s in ACCOUNT_STATES.values() for m in s.get("mixes", [])]


# names without the letters "le", which the scenarios search for
MORE_ARTISTS = ["Amber Quay", "Birch Row", "Cinder Park", "Dusk Harbor", "Ember Pier", "Fern Gate", "Gold Basin",
                "Harbor Moss", "Ivory Cove", "Jade Orchard", "Kiln Fern", "Lunar Moth", "Moss Garden"]


def add_more():
    """The bigger account of the "more" file: followed artists with a new release of two songs, more mixes, a long Discover Mix."""
    more_added[0] = True
    vids = list(tracks)
    for i, name in enumerate(MORE_ARTISTS, 1):
        aid = f"UCheadlessMore{i:02d}"
        artists[aid] = {"id": aid, "name": name, "key": f"mo{i}", "songs": f"OLAK5uy_songsmo{i}headless", "subscribers": "1.5K"}
        bid = f"MPREb_headlessNewLight{i:02d}"
        albums[bid] = {"key": f"nl{i}", "id": bid, "title": f"New Light {i}", "artist": aid, "year": YEAR,
                       "tracks": [vids[2 * i % len(vids)], vids[(2 * i + 1) % len(vids)]],
                       "audio": f"OLAK5uy_nl{i}headless", "type": "Album"}
        state["subscriptions"].append(aid)
    everything = list(tracks)
    for i, (pid, title, kind, vids) in enumerate(MIXES):
        if kind == 6:
            MIXES[i] = (pid, title, kind, everything)
    for n in range(2, 12):
        MIXES.append((f"RDTMAK5uy_headlessMyMix{n}", f"My Mix {n}", 8, everything[n % 5:n % 5 + 2]))


def cover_key(url):
    """The name readme_music.py saves a fixture picture under, in covers/."""
    return "c" + hashlib.sha1(url.encode()).hexdigest()[:16]


def apply_readme():
    """Replaces the catalog with the "ytmusic" part of readme.json, the fixture in scripts/headless/readme/:
    mixes, the Discover Mix, followed artists' releases, explore shelves, moods and genres, liked songs and playlists.
    Release years of new releases move with the calendar, so New from followed artists keeps them. Songs play the first
    song's audio."""
    global MIX_PAGE
    readme_applied[0] = True
    with open(README) as f:
        fixture = json.load(f)
    ytm, shift = fixture["ytmusic"], YEAR - fixture["recorded"]
    media = sorted(tracks)[0]
    for table in (artists, albums, tracks, MIXES, READ):
        table.clear()

    def artist(name):
        aid = next((a for a in artists if artists[a]["name"] == name), None)
        if aid is None:
            n = len(artists) + 1
            aid = f"UCreadme{n:016d}"
            pic = ytm["artists"].get(name)
            artists[aid] = {"id": aid, "name": name, "key": cover_key(pic) if pic else f"ra{n}", "songs": f"OLAK5uy_songsra{n}readme",
                            "subscribers": SUBSCRIBERS[n % len(SUBSCRIBERS)]}
        return aid

    def album(a, title, cover, year=None, kind="Album"):
        aid = artist(a)
        bid = next((b for b in albums if albums[b]["title"] == title and albums[b]["artist"] == aid), None)
        if bid is None:
            n = len(albums) + 1
            bid = f"MPREb_readme{n:05d}"
            albums[bid] = {"key": cover_key(cover), "id": bid, "title": title, "artist": aid, "year": year or YEAR,
                           "tracks": [], "audio": f"OLAK5uy_readme{n:05d}", "type": kind}
            artists[aid].setdefault("pic", cover)
        return bid

    def song(t):
        vid = f"readme{len(tracks) + 1:05d}"
        bid = album(t["artist"], t["album"], t["cover"], t.get("year"), "Single" if t["album"] == t["title"] else "Album") if t.get("album") else None
        tracks[vid] = {"id": vid, "title": t["title"], "album": bid, "artist": artist(t["artist"]), "seconds": t["seconds"],
                       "no": 1, "plays": PLAYS[len(tracks) % len(PLAYS)], "media": media}
        if bid:
            albums[bid]["tracks"].append(vid)
            tracks[vid]["no"] = len(albums[bid]["tracks"])
        else:
            tracks[vid]["key"] = cover_key(t["cover"])
        return vid

    def releases(entries):
        out = []
        for r in entries:
            bid = album(r["artist"], r["title"], r["cover"], r.get("year") and r["year"] + shift, r["type"])
            if not albums[bid]["tracks"]:
                song({"title": r["title"], "artist": r["artist"], "album": r["title"], "seconds": 180, "cover": r["cover"]})
            out.append(bid)
        return out

    READ["discover"] = [song(t) for t in ytm["discover"]]
    READ["trending"] = [song(t) for t in ytm["trending"]]
    READ["videos"] = [song(t) for t in ytm["videos"]]
    liked = [song(t) for t in ytm["liked"]]
    READ["followed"] = releases(ytm["newFromArtists"])
    READ["new"] = releases(ytm["newReleases"])
    READ["moods"] = [(m["name"], 0xFF000000 | int(m["color"][1:], 16)) for m in ytm["moods"]]
    READ["genres"] = [(m["name"], 0xFF000000 | int(m["color"][1:], 16)) for m in ytm["genres"]]
    for a in artists.values():
        if a["key"].startswith("ra") and "pic" in a:
            a["key"] = cover_key(a["pic"])
    playlists = {}
    for n, p in enumerate(ytm["playlists"], 1):
        pid = f"PLreadme{n:026d}"
        playlists[pid] = {"name": p["title"], "own": True, "key": cover_key(p["cover"]),
                          "tracks": [[f"SETr{n:02d}{k:04d}", song(t)] for k, t in enumerate(p["tracks"])]}
    everything = list(tracks)
    for n, m in enumerate(ytm["mixes"]):
        pid = f"RDTMAK5uy_readme{n:027d}"
        vids = READ["discover"] if m["kind"] == 6 else [everything[(n * 5 + k) % len(everything)] for k in range(5)]
        MIXES.append((pid, m["title"], m["kind"], vids))
        READ["mix:" + pid] = (m["subtitle"], cover_key(m["cover"]))
    followed = []
    for bid in READ["followed"]:
        if albums[bid]["artist"] not in followed:
            followed.append(albums[bid]["artist"])
    state.update({"liked": list(liked), "librarySongs": list(liked), "albums": [],
                  "subscriptions": followed + [artist(name) for name in ytm["artists"] if artist(name) not in followed], "playlists": playlists})
    MIX_PAGE = 100


READ = {}  # the readme mode's shelves, by name; empty otherwise


def readme_home(offset):
    if offset:
        return {"continuationContents": {"sectionListContinuation": {"contents": []}}}
    return single_column([carousel("Quick picks", [track_row(v, "search") for v in READ["discover"][:8]]),
                          carousel("New releases", [album_card(b) for b in READ["new"][:10]])])


def readme_explore():
    def button(name, browse_id):
        return {"musicNavigationButtonRenderer": {"buttonText": {"runs": [{"text": name}]},
                                                  "clickCommand": {"browseEndpoint": {"browseId": browse_id}}}}
    return single_column([
        {"gridRenderer": {"items": [button("New releases", "FEmusic_new_releases"), button("Charts", "FEmusic_charts"),
                                    button("Moods & genres", "FEmusic_moods_and_genres")]}},
        carousel("New albums & singles", [album_card(b) for b in READ["new"]], title_browse="FEmusic_new_releases_albums"),
        carousel("Trending", [track_row(v, "search") for v in READ["trending"]], title_browse="VL" + TRENDING),
        carousel("New music videos", [track_card(v) for v in READ["videos"]], title_browse="FEmusic_new_releases_videos"),
    ])


def readme_category(params):
    name = params.removeprefix("params_").replace("_", " ").capitalize()
    return single_column([carousel(f"{name} albums", [album_card(b) for b in READ["new"][:8]])])


# ---------------------------------------------------------------- shapes

def context(logged_in):
    return {"serviceTrackingParams": [{"service": "GFEEDBACK", "params": [{"key": "logged_in", "value": "1" if logged_in else "0"}]}]}


def thumbs(key):
    return {"thumbnails": [{"url": f"{BASE}/cover/{key}=w60-h60-l90-rj", "width": 60, "height": 60},
                           {"url": f"{BASE}/cover/{key}=w226-h226-l90-rj", "width": 226, "height": 226}]}


def thumb_renderer(key):
    return {"musicThumbnailRenderer": {"thumbnail": thumbs(key), "thumbnailCrop": "MUSIC_THUMBNAIL_CROP_UNSPECIFIED"}}


def endpoint(browse_id, page):
    return {"browseEndpoint": {"browseId": browse_id, "browseEndpointContextSupportedConfigs":
                               {"browseEndpointContextMusicConfig": {"pageType": page}}}}


def artist_run(aid):
    return {"text": artists[aid]["name"], "navigationEndpoint": endpoint(aid, "MUSIC_PAGE_TYPE_ARTIST")}


def album_run(bid):
    return {"text": albums[bid]["title"], "navigationEndpoint": endpoint(bid, "MUSIC_PAGE_TYPE_ALBUM")}


BULLET = {"text": " • "}


def clock(seconds):
    return f"{seconds // 60}:{seconds % 60:02d}"


def like_status(vid):
    return "LIKE" if vid in state["liked"] else "INDIFFERENT"


def menu(vid):
    return {"menuRenderer": {"items": [], "topLevelButtons": [{"likeButtonRenderer": {
        "target": {"videoId": vid}, "likeStatus": like_status(vid)}}]}}


def text_col(runs):
    return {"musicResponsiveListItemFlexColumnRenderer": {"text": {"runs": runs}}}


def track_key(t):
    """The cover key of a song: its own (a music video's) or its album's."""
    return t.get("key") or albums[t["album"]]["key"]


def album_title(t):
    return albums[t["album"]]["title"] if t["album"] else ""


def title_run(t):
    return {"text": t["title"], "navigationEndpoint": {"watchEndpoint": {"videoId": t["id"]}}}


def track_row(vid, layout="library", set_id=None):
    """A musicResponsiveListItemRenderer holding a song. layout: library (title, artist, album columns),
    artist (title, artist, plays, album, as an artist's songs), album (title only, with the track number),
    search (title and a type, artist, album, duration byline)."""
    t = tracks[vid]
    album = [album_run(t["album"])] if t["album"] else []
    cols = [text_col([title_run(t)])]
    if layout == "library":
        cols += [text_col([artist_run(t["artist"])]), text_col(album)]
    elif layout == "artist":
        cols += [text_col([artist_run(t["artist"])]), text_col([{"text": t["plays"] + " plays"}]), text_col(album)]
    elif layout == "search":
        cols.append(text_col([{"text": "Song"}, BULLET, artist_run(t["artist"]), BULLET, *album, *([BULLET] if album else []),
                              {"text": clock(t["seconds"])}]))
    row = {
        "thumbnail": thumb_renderer(track_key(t)),
        "flexColumns": cols,
        "menu": menu(vid),
        "playlistItemData": {"videoId": vid},
    }
    if layout != "search":
        row["fixedColumns"] = [{"musicResponsiveListItemFixedColumnRenderer": {"text": {"runs": [{"text": clock(t["seconds"])}]}}}]
    if set_id:
        row["playlistItemData"]["playlistSetVideoId"] = set_id
    if layout == "album":
        row["index"] = {"runs": [{"text": str(t["no"])}]}
    return {"musicResponsiveListItemRenderer": row}


def album_card(bid):
    al = albums[bid]
    return {"musicTwoRowItemRenderer": {
        "title": {"runs": [{"text": al["title"]}]},
        "subtitle": {"runs": [{"text": al["type"]}, BULLET, artist_run(al["artist"]), BULLET, {"text": str(al["year"])}]},
        "navigationEndpoint": endpoint(bid, "MUSIC_PAGE_TYPE_ALBUM"),
        "thumbnailRenderer": thumb_renderer(al["key"]),
    }}


def artist_card(aid):
    a = artists[aid]
    return {"musicTwoRowItemRenderer": {
        "title": {"runs": [{"text": a["name"]}]},
        "subtitle": {"runs": [{"text": "Artist"}]},
        "navigationEndpoint": endpoint(aid, "MUSIC_PAGE_TYPE_ARTIST"),
        "thumbnailRenderer": thumb_renderer(a["key"]),
    }}


def playlist_owner(pid):
    p = state["playlists"][pid]
    return ACCOUNT if p["own"] else p["owner"]


def playlist_card(pid):
    p = state["playlists"][pid]
    return {"musicTwoRowItemRenderer": {
        "title": {"runs": [{"text": p["name"]}]},
        "subtitle": {"runs": [{"text": "Playlist"}, BULLET, {"text": playlist_owner(pid)}, BULLET,
                              {"text": f"{len(p['tracks'])} songs"}]},
        "navigationEndpoint": endpoint("VL" + pid, "MUSIC_PAGE_TYPE_PLAYLIST"),
        "thumbnailRenderer": thumb_renderer(p.get("key", "pl-" + pid)),
    }}


def track_card(vid):
    t = tracks[vid]
    return {"musicTwoRowItemRenderer": {
        "title": {"runs": [{"text": t["title"]}]},
        "subtitle": {"runs": [artist_run(t["artist"]), *([BULLET, album_run(t["album"])] if t["album"] else [])]},
        "navigationEndpoint": {"watchEndpoint": {"videoId": vid}},
        "thumbnailRenderer": thumb_renderer(track_key(t)),
    }}


def list_row(browse_id, page, title, subtitle, key):
    return {"musicResponsiveListItemRenderer": {
        "thumbnail": thumb_renderer(key),
        "flexColumns": [text_col([{"text": title}]), text_col(subtitle)],
        "navigationEndpoint": endpoint(browse_id, page),
    }}


def carousel(title, items, more=None, title_browse=None):
    head = {"title": {"runs": [{"text": title}]}}
    if title_browse:
        head["title"]["runs"][0]["navigationEndpoint"] = {"browseEndpoint": {"browseId": title_browse}}
    if more:
        head["moreContentButton"] = {"buttonRenderer": {"navigationEndpoint": {"browseEndpoint": more}}}
    return {"musicCarouselShelfRenderer": {"header": {"musicCarouselShelfBasicHeaderRenderer": head}, "contents": items}}


def single_column(sections, extra=None):
    out = {"contents": {"singleColumnBrowseResultsRenderer": {"tabs": [{"tabRenderer": {"content": {
        "sectionListRenderer": {"contents": sections}}}}]}}}
    out.update(extra or {})
    return out


def page_continuation(kind, offset, total):
    return [{"nextContinuationData": {"continuation": f"CONT:{kind}:{offset}"}}] if offset < total else None


def shelf_page(shelf_key, items, kind, offset, size=PAGE):
    """The first page of a list as the shelf renderer holds it, or its continuation reply when kind says so."""
    part = items[offset:offset + size]
    cont = page_continuation(kind, offset + size, len(items))
    body = {("items" if shelf_key.startswith("grid") else "contents"): part}
    if cont:
        body["continuations"] = cont
    return body


# ---------------------------------------------------------------- pages

def library_list(kind, items, shelf, cont_key, offset, first_key):
    if offset:
        return {"continuationContents": {cont_key: shelf_page(shelf, items, kind, offset)}}
    return single_column([{first_key: shelf_page(shelf, items, kind, 0)}])


def songs_page(offset):
    rows = [track_row(v) for v in state["librarySongs"]]
    return library_list("songs", rows, "musicShelfRenderer", "musicShelfContinuation", offset, "musicShelfRenderer")


def albums_page(offset):
    cards = [album_card(b) for b in state["albums"]]
    if offset:
        return library_list("albums", cards, "gridRenderer", "gridContinuation", offset, "gridRenderer")
    # the real tab wraps its grid in an item section
    return single_column([{"itemSectionRenderer": {"contents": [{"gridRenderer": shelf_page("gridRenderer", cards, "albums", 0)}]}}])


def library_artist_ids():
    out = []
    for v in state["librarySongs"]:
        a = tracks[v]["artist"]
        if a not in out:
            out.append(a)
    return out


def artists_page(ids, page, prefix):
    rows = [list_row(prefix + a, page, artists[a]["name"], [{"text": "Artist"}], artists[a]["key"]) for a in ids]
    return single_column([{"musicShelfRenderer": {"contents": rows}}])


def playlists_page():
    cards = [{"musicTwoRowItemRenderer": {
        "title": {"runs": [{"text": "Liked Music"}]},
        "subtitle": {"runs": [{"text": "Auto playlist"}]},
        "navigationEndpoint": endpoint("VLLM", "MUSIC_PAGE_TYPE_PLAYLIST"),
        "thumbnailRenderer": thumb_renderer("pl-lm"),
    }}] + [playlist_card(p) for p in state["playlists"]]
    return single_column([{"gridRenderer": {"items": cards}}])


def header(title, subtitle_runs, key, strapline=None, toggled=None, second=None):
    h = {"title": {"runs": [{"text": title}]}, "subtitle": {"runs": subtitle_runs}, "thumbnail": thumb_renderer(key)}
    if strapline:
        h["straplineTextOne"] = {"runs": strapline}
    if toggled is not None:
        h["buttons"] = [{"toggleButtonRenderer": {"isToggled": toggled}}]
    if second:
        h["secondSubtitle"] = {"runs": [{"text": second}]}
    return {"musicResponsiveHeaderRenderer": h}


def two_column(head, shelf_key, shelf, extra=None):
    out = {"contents": {"twoColumnBrowseResultsRenderer": {
        "tabs": [{"tabRenderer": {"content": {"sectionListRenderer": {"contents": [head]}}}}],
        "secondaryContents": {"sectionListRenderer": {"contents": [{shelf_key: shelf}]}}}}}
    out.update(extra or {})
    return out


def album_page(bid):
    al = albums[bid]
    sub = [{"text": al["type"]}, BULLET, {"text": str(al["year"])}]
    head = header(al["title"], sub, al["key"], strapline=[artist_run(al["artist"])],
                  toggled=bid in state["albums"], second=f"{len(al['tracks'])} songs")
    rows = [track_row(v, "album") for v in al["tracks"]]
    url = f"{ORIGIN}/playlist?list={al['audio']}"
    return two_column(head, "musicShelfRenderer", {"contents": rows},
                      {"microformat": {"microformatDataRenderer": {"urlCanonical": url}}})


def playlist_page(pid):
    p = state["playlists"].get(pid)
    if p is None and pid == "LM":
        rows = [track_row(v, "library") for v in state["liked"]]
        head = header("Liked Music", [{"text": "Auto playlist"}], "pl-lm", second=f"{len(rows)} songs")
        return two_column(head, "musicPlaylistShelfRenderer", {"contents": rows})
    album = next((a for a in albums.values() if a["audio"] == pid), None)
    if p is None and album:
        # an album's share link names its audio playlist
        rows = [track_row(v, "library") for v in album["tracks"]]
        head = header(album["title"], [{"text": "Album"}], album["key"], second=f"{len(rows)} songs")
        return two_column(head, "musicPlaylistShelfRenderer", {"contents": rows})
    if p is None:
        return playlist_of_others(pid)
    rows = [track_row(v, "library", set_id=s) for s, v in p["tracks"]]
    second = f"{len(rows)} songs"
    size = own_rows_per_page() if pid == OWN_PLAYLIST else None
    if p["own"]:
        inner = header(p["name"], [{"text": "Playlist"}, BULLET, {"text": ACCOUNT}], p.get("key", "pl-" + pid), second=second)
        head = {"musicEditablePlaylistDetailHeaderRenderer": {
            "header": inner, "editHeader": {"musicPlaylistEditHeaderRenderer": {"playlistId": pid, "privacy": p.get("privacy", "PRIVATE")}}}}
    else:
        head = header(p["name"], [{"text": "Playlist"}], "pl-" + pid, strapline=[{"text": p["owner"]}], second=second)
    if size:
        return two_column(head, "musicPlaylistShelfRenderer", dict(shelf_page("musicPlaylistShelfRenderer", rows, "own_" + pid, 0, size), playlistId=pid))
    return two_column(head, "musicPlaylistShelfRenderer", {"contents": rows, "playlistId": pid})


def own_playlist_page(pid, offset):
    """A later page of the paged own playlist."""
    p = state["playlists"].get(pid)
    if p is None:
        return None
    rows = [track_row(v, "library", set_id=s) for s, v in p["tracks"]]
    return {"continuationContents": {"musicPlaylistShelfContinuation": shelf_page("musicPlaylistShelfRenderer", rows, "own_" + pid, offset, own_rows_per_page() or len(rows))}}


def artist_songs(aid):
    songs = [v for al in albums.values() if al["artist"] == aid for v in al["tracks"]]
    return sorted(songs, key=lambda v: v not in AI_LABELLED) if ai_added[0] else songs


def songs_playlist_page(aid, offset):
    """The artist's playlist of all songs, SONGS_PAGE rows a page."""
    rows = [track_row(v, "artist") for v in artist_songs(aid)]
    kind = "as_" + aid
    if not offset:
        calls["songs:" + aid] = calls.get("songs:" + aid, 0) + 1
    if offset:
        return {"continuationContents": {"musicPlaylistShelfContinuation": shelf_page("musicPlaylistShelfRenderer", rows, kind, offset, SONGS_PAGE)}}
    head = header(artists[aid]["name"] + " songs", [{"text": "Playlist"}], artists[aid]["key"], second=f"{len(rows)} songs")
    return two_column(head, "musicPlaylistShelfRenderer", dict(shelf_page("musicPlaylistShelfRenderer", rows, kind, 0, SONGS_PAGE), playlistId=artists[aid]["songs"]))


def mix_cover(kind, pid=""):
    """The cover of a mix: YouTube encodes the mix kind as field 6, sub-field 1 of the r parameter. In the readme mode
    "pic" names the fixture's picture."""
    raw = b"\x10\xc8\x01\x18\xc8\x01\x32\x02\x08" + bytes([kind])
    r = base64.urlsafe_b64encode(raw).decode().rstrip("=")
    pic = f"&pic={READ['mix:' + pid][1]}" if "mix:" + pid in READ else ""
    return {"musicThumbnailRenderer": {"thumbnail": {"thumbnails": [
        {"url": f"{BASE}/image/mixart?r={r}{pic}", "width": 226, "height": 226}]}}}


def mixed_for_you_page():
    def card(pid, title, thumb):
        by = READ["mix:" + pid][0] if "mix:" + pid in READ else "YouTube Music"
        return {"musicTwoRowItemRenderer": {
            "title": {"runs": [{"text": title}]},
            "subtitle": {"runs": [{"text": "Playlist"}, BULLET, {"text": by}]},
            "navigationEndpoint": endpoint("VL" + pid, "MUSIC_PAGE_TYPE_PLAYLIST"),
            "thumbnailRenderer": thumb,
        }}
    cards = [card("LM", "Liked Music", thumb_renderer("pl-lm"))]
    cards += [card(pid, title, mix_cover(kind, pid)) for pid, title, kind, _ in state.get("mixes", MIXES)]
    return single_column([{"gridRenderer": {"items": cards}}],
                         {"header": {"musicHeaderRenderer": {"title": {"runs": [{"text": "Mixed for you"}]}}}})


def playlist_of_others(pid):
    """A playlist that isn't in the library: an artist's songs, or a mix."""
    aid = next((a for a in artists if artists[a]["songs"] == pid), None)
    if aid is not None:
        return songs_playlist_page(aid, 0)
    mix = next((m for m in all_mixes() if m[0] == pid), None)
    if mix is None:
        return None
    return mix_page(mix, 0)


def mix_page(mix, offset):
    """A mix in pages, shaped like the recorded Discover Mix: the next page's token in a trailing continuationItemRenderer.
    The Discover Mix ends after its songs. Every other mix repeats its songs without an end, so a client has to stop."""
    pid, title, kind, vids = mix
    if kind == 6:
        size = 30 if ai_added[0] else mix_rows_per_page()  # the "ai" file's mix fits one page, like a real first page of up to 100
        rows = [track_row(v) for v in vids[offset:offset + size]]
        after = offset + size if offset + size < len(vids) else 0
    else:
        rows = [track_row(vids[i % len(vids)]) for i in range(offset, offset + ENDLESS_PAGE)]
        after = offset + ENDLESS_PAGE
    if after:
        rows.append({"continuationItemRenderer": {"continuationEndpoint": {"continuationCommand": {"token": f"MIX-{pid}-{after}"}}}})
    if offset:
        return {"onResponseReceivedActions": [{"appendContinuationItemsAction": {"continuationItems": rows}}]}
    h = {"title": {"runs": [{"text": title}]}, "subtitle": {"runs": [{"text": "Mix"}, BULLET, {"text": str(YEAR)}]}, "secondSubtitle": {},
         "facepile": {"avatarStackViewModel": {"text": {"content": "YouTube Music"}}}, "thumbnail": mix_cover(kind, pid)}
    return two_column({"musicResponsiveHeaderRenderer": h}, "musicPlaylistShelfRenderer", {"contents": rows, "playlistId": pid})


def discography_section(aid, kind):
    """The artist page's carousel of albums or of singles, with More for the whole grid."""
    own = [al for al in albums.values() if al["artist"] == aid and (al["type"] == "Single") == (kind == "single")]
    if not own:
        return []
    more = {"browseId": "MPAD" + aid, "params": SINGLES_PARAMS if kind == "single" else ALBUMS_PARAMS}
    return [carousel("Singles & EPs" if kind == "single" else "Albums", [album_card(al["id"]) for al in own], more=more)]


def artist_page(aid):
    a = artists[aid]
    songs = artist_songs(aid)[:3]
    others = [artist_card(o) for o in artists if o != aid]
    songs_link = {"browseId": "VL" + a["songs"], "params": "ggMCCAI%3D"}
    secs = [
        *([{"musicShelfRenderer": {
            "title": {"runs": [{"text": "Songs", "navigationEndpoint": {"browseEndpoint": songs_link}}]},
            "bottomEndpoint": {"browseEndpoint": songs_link},
            "contents": [track_row(v, "artist") for v in songs]}}] if songs else []),
        *discography_section(aid, "album"),
        *discography_section(aid, "single"),
        *([carousel("Featured on", [shelf_playlist("Late Night Mix", "VLPLheadlessFeatured01", {"text": "YouTube Music"})]),
           carousel("Playlists by " + a["name"], [shelf_playlist(a["name"] + " Essentials", "VL" + a["songs"], artist_run(aid))])] if songs else []),
        carousel("Fans might also like", others),
    ]
    head = {"musicImmersiveHeaderRenderer": {
        "title": {"runs": [{"text": a["name"]}]}, "thumbnail": artist_picture(a),
        "subscriptionButton": {"subscribeButtonRenderer": {
            "subscribed": aid in state["subscriptions"], "channelId": aid,
            "shortSubscriberCountText": {"runs": [{"text": a["subscribers"]}]}}}}}
    out = single_column(secs)
    out["header"] = head
    return out


def shelf_playlist(title, browse_id, owner):
    """A playlist card of an artist page; the owner of the artist's own ones links the artist."""
    return {"musicTwoRowItemRenderer": {
        "title": {"runs": [{"text": title}]},
        "subtitle": {"runs": [{"text": "Playlist"}, BULLET, owner, BULLET, {"text": "1M views"}]},
        "navigationEndpoint": endpoint(browse_id, "MUSIC_PAGE_TYPE_PLAYLIST"),
        "thumbnailRenderer": thumb_renderer("pl-" + browse_id),
    }}


def artist_picture(a):
    """The header's picture; with the widepic file its address ends in the long options YouTube gives artists, with
    badpic it is one that answers 404."""
    for flag, key in ((WIDEPIC, a["key"]), (BADPIC, "missing-" + a["key"])):
        if os.path.exists(flag):
            url = f"{BASE}/cover/{key}=w1024-h426-l90-rj-dcIUWWraEI"
            return {"musicThumbnailRenderer": {"thumbnail": {"thumbnails": [{"url": url, "width": 1024, "height": 426}]}}}
    return thumb_renderer(a["key"])


def discography_page(aid, params):
    """The whole grid of albums or of singles, oldest first so a client has to sort."""
    single = params == SINGLES_PARAMS
    own = [album_card(al["id"]) for al in albums.values() if al["artist"] == aid and (al["type"] == "Single") == single]
    return single_column([{"gridRenderer": {"items": own}}])


def home_page(offset):
    if offset:
        return {"continuationContents": {"sectionListContinuation": {"contents": [
            carousel("Sunday Sessions", [playlist_card(OTHER_PLAYLIST)])]}}}
    title, picks = state.get("home", ("Quick picks", ["headless401", "headless302", "headless103", "headless203"]))
    if os.path.exists(MANYPICKS):
        picks = picks + [v for v in tracks if v not in picks]
    quick = [track_row(v, "search") for v in picks]
    rows = [
        carousel(title, quick),
        carousel("Albums for you", [album_card(b) for b in ("MPREb_headlessNightGarden", "MPREb_headlessSecondWind")]),
    ]
    if os.path.exists(ALLROWS):
        aid = "UCheadlessViolet0003"
        videos = [track_card(v) for v in ("headless402", "headless601")]
        for card in videos:
            card["musicTwoRowItemRenderer"]["navigationEndpoint"]["watchEndpoint"]["watchEndpointMusicSupportedConfigs"] = {
                "watchEndpointMusicConfig": {"musicVideoType": "MUSIC_VIDEO_TYPE_OMV"}}
        rows += [
            carousel("Mixed for you", [playlist_card(OTHER_PLAYLIST)], title_browse="FEmusic_mixed_for_you"),
            carousel("New releases", [album_card("MPREb_headlessFreshAir")], title_browse="FEmusic_new_releases_albums"),
            carousel(artists[aid]["name"], [album_card("MPREb_headlessMorningTide")], title_browse=aid),
            carousel("Music videos for you", videos),
        ]
    out = single_column(rows)
    sections = out["contents"]["singleColumnBrowseResultsRenderer"]["tabs"][0]["tabRenderer"]["content"]["sectionListRenderer"]
    sections["continuations"] = [{"nextContinuationData": {"continuation": "CONT:home:1"}}]
    return out


def new_releases_page():
    """The new releases page, with no release by an artist the library holds, so New from followed artists stays as
    its own artists' releases make it, and the library page's New releases has a row."""
    return single_column([carousel("New albums & singles", [album_card("MPREb_headlessNightGarden")])])


def explore_page():
    """The signed-in explore page: nav buttons, new albums, the moods carousel, trending songs, new videos and an
    artist-only carousel that a client leaves out."""
    def button(name, browse_id):
        return {"musicNavigationButtonRenderer": {"buttonText": {"runs": [{"text": name}]},
                                                  "clickCommand": {"browseEndpoint": {"browseId": browse_id}}}}
    moods = [button(name, "FEmusic_moods_and_genres_category") for name, _ in MOODS + GENRES]
    trending = [track_row(v, "search") for v in ("headless401", "headless301", "headless102", "headless501")]
    videos = [track_card(v) for v in ("headless402", "headless601")]
    new = [album_card(b) for b in ("MPREb_headlessFreshAir", "MPREb_headlessMorningTide", "MPREb_headlessNightGarden")]
    return single_column([
        {"gridRenderer": {"items": [button("New releases", "FEmusic_new_releases"), button("Charts", "FEmusic_charts"),
                                    button("Moods & genres", "FEmusic_moods_and_genres")]}},
        carousel("New albums & singles", new, title_browse="FEmusic_new_releases_albums"),
        carousel("Moods & genres", moods),
        carousel("Trending", trending, title_browse="VL" + TRENDING),
        carousel("New music videos", videos, title_browse="FEmusic_new_releases_videos"),
        carousel("Artists to follow", [artist_card(a) for a in artists]),
    ])


def moods_page():
    def grid(title, entries):
        items = [{"musicNavigationButtonRenderer": {
            "buttonText": {"runs": [{"text": name}]}, "solid": {"leftStripeColor": color},
            "clickCommand": {"browseEndpoint": {"browseId": "FEmusic_moods_and_genres_category",
                                                "params": "params_" + re.sub("[^a-z0-9]+", "_", name.lower())}}}}
            for name, color in entries]
        return {"gridRenderer": {"items": items, "header": {"gridHeaderRenderer": {"title": {"runs": [{"text": title}]}}}}}
    moods, genres = READ.get("moods", MOODS), READ.get("genres", GENRES)
    # the account's page has a mixed grid in front and lists genres before moods
    return single_column([grid("Top picks", [moods[0], genres[0]]), grid("Genres", genres), grid("Moods & moments", moods)])


def category_page(params):
    name = params.removeprefix("params_").capitalize()
    return single_column([
        carousel(f"{name} albums", [album_card(b) for b in ("MPREb_headlessFirstLight", "MPREb_headlessNightSignals")]),
        carousel(f"{name} playlists", [playlist_card(OTHER_PLAYLIST)]),
    ])


def lyrics_page(vid):
    t = tracks[vid]
    text = "\r\n".join(f"{t['title']} lyric line {i}" for i in range(1, 5))
    return {"contents": {"sectionListRenderer": {"contents": [{"musicDescriptionShelfRenderer": {
        "description": {"runs": [{"text": text}]}, "footer": {"runs": [{"text": "Source: headless"}]}}}]}}}


def panel_item(vid):
    t = tracks[vid]
    return {"playlistPanelVideoRenderer": {
        "title": {"runs": [{"text": t["title"]}]},
        "longBylineText": {"runs": [artist_run(t["artist"]), *([BULLET, album_run(t["album"]), BULLET,
                                                                 {"text": str(albums[t["album"]]["year"])}] if t["album"] else [])]},
        "shortBylineText": {"runs": [{"text": artists[t["artist"]]["name"]}]},
        "thumbnail": thumbs(track_key(t)),
        "lengthText": {"runs": [{"text": clock(t["seconds"])}]},
        "videoId": vid,
        "menu": menu(vid),
    }}


def radio_order(seed):
    ids = sorted(tracks)
    i = ids.index(seed)
    return [seed] + ids[i + 1:] + ids[:i]


def next_page(body):
    tok = body.get("continuation")
    if tok:
        _, seed, off = tok.split(":")
        order = radio_order(seed)[int(off):]
        panel = {"contents": [panel_item(v) for v in order[:5]]}
        if len(order) > 5:
            panel["continuations"] = [{"nextRadioContinuationData": {"continuation": f"CONT:{seed}:{int(off) + 5}"}}]
        return {"continuationContents": {"playlistPanelContinuation": panel}}
    vid = body.get("videoId", "")
    if vid not in tracks:
        return None
    radio = str(body.get("playlistId", "")).startswith("RDAMVM")
    order = radio_order(vid) if radio else [vid]
    panel = {"contents": [panel_item(v) for v in order[:5]], "playlistId": body.get("playlistId", "")}
    if len(order) > 5:
        panel["continuations"] = [{"nextRadioContinuationData": {"continuation": f"CONT:{vid}:5"}}]
    lyrics = {"tabRenderer": {"title": "Lyrics", "endpoint": endpoint("MPLYt_" + vid, "MUSIC_PAGE_TYPE_TRACK_LYRICS")}}
    up = {"tabRenderer": {"title": "Up next", "content": {"musicQueueRenderer": {"content": {"playlistPanelRenderer": panel}}}}}
    return {"contents": {"singleColumnMusicWatchNextResultsRenderer": {"tabbedRenderer": {
        "watchNextTabbedResultsRenderer": {"tabs": [up, lyrics]}}}}}


SEARCH_FILTERS = {
    "EgWKAQIIAWoSEAUQCRADEAQQChAQEBUQDhAR": "tracks",
    "EgWKAQIYAWoSEAUQCRADEAQQChAQEBUQDhAR": "albums",
    "EgWKAQIgAWoSEAUQCRADEAQQChAQEBUQDhAR": "artists",
    "EgeKAQQoAEABahIQBRAJEAMQBBAKEBAQFRAOEBE%3D": "playlists",
}


def search_rows(query, kind):
    q = query.lower().strip()
    hit = lambda *parts: any(q in p.lower() for p in parts)
    if kind == "tracks":
        return [track_row(v, "search") for v, t in tracks.items()
                if hit(t["title"], artists[t["artist"]]["name"], album_title(t))]
    if kind == "albums":
        return [list_row(b, "MUSIC_PAGE_TYPE_ALBUM", al["title"],
                         [{"text": al["type"]}, BULLET, artist_run(al["artist"]), BULLET, {"text": str(al["year"])}], al["key"])
                for b, al in albums.items() if hit(al["title"], artists[al["artist"]]["name"])]
    if kind == "artists":
        return [list_row(a, "MUSIC_PAGE_TYPE_ARTIST", artists[a]["name"], [{"text": "Artist"}], artists[a]["key"])
                for a in artists if hit(artists[a]["name"])]
    return [list_row("VL" + p, "MUSIC_PAGE_TYPE_PLAYLIST", pl["name"],
                     [{"text": "Playlist"}, BULLET, {"text": playlist_owner(p)}, BULLET, {"text": f"{len(pl['tracks'])} songs"}],
                     "pl-" + p)
            for p, pl in state["playlists"].items() if hit(pl["name"])]


def search_token(kind, offset, query):
    """A continuation token of only the characters a client accepts in a cursor."""
    return f"SC-{kind}-{offset}-{query.encode().hex()}"


def filtered_search(kind, query, offset):
    """One page of a filtered search: the first as the shelf of a results page, the others as its continuation."""
    rows = search_rows(query, kind)
    size = SEARCH_PAGE[kind]
    shelf = {"contents": rows[offset:offset + size]}
    if offset + size < len(rows):
        shelf["continuations"] = [{"nextContinuationData": {"continuation": search_token(kind, offset + size, query)}}]
    if offset:
        return {"continuationContents": {"musicShelfContinuation": shelf}}
    return {"contents": {"tabbedSearchResultsRenderer": {"tabs": [{"tabRenderer": {"content": {
        "sectionListRenderer": {"contents": [{"musicShelfRenderer": shelf}]}}}}]}}}


def continued_search(token):
    parts = token.split("-")
    if len(parts) != 4 or parts[0] != "SC" or parts[1] not in SEARCH_PAGE or not parts[2].isdigit():
        return None
    try:
        query = bytes.fromhex(parts[3]).decode()
    except ValueError:
        return None
    return filtered_search(parts[1], query, int(parts[2]))


def search_page(query):
    q = query.lower().strip()
    hit = lambda *parts: any(q in p.lower() for p in parts)
    song_ids = [v for v, t in tracks.items() if hit(t["title"], artists[t["artist"]]["name"], album_title(t))]
    album_ids = [b for b, al in albums.items() if hit(al["title"], artists[al["artist"]]["name"])]
    artist_ids = [a for a in artists if hit(artists[a]["name"])]
    playlist_ids = [p for p, pl in state["playlists"].items() if hit(pl["name"])]
    sections = []
    if artist_ids:
        a = artists[artist_ids[0]]
        top = [v for v in tracks if tracks[v]["artist"] == artist_ids[0]][:3]
        sections.append({"musicCardShelfRenderer": {
            "thumbnail": thumb_renderer(a["key"]), "title": {"runs": [artist_run(artist_ids[0])]},
            "subtitle": {"runs": [{"text": "Artist"}]}, "onTap": endpoint(artist_ids[0], "MUSIC_PAGE_TYPE_ARTIST"),
            "contents": [track_row(v, "search") for v in top]}})
    rows = [track_row(v, "search") for v in song_ids]
    for b in album_ids:
        al = albums[b]
        rows.append(list_row(b, "MUSIC_PAGE_TYPE_ALBUM", al["title"],
                             [{"text": al["type"]}, BULLET, artist_run(al["artist"]), BULLET, {"text": str(al["year"])}], al["key"]))
    for a in artist_ids:
        rows.append(list_row(a, "MUSIC_PAGE_TYPE_ARTIST", artists[a]["name"], [{"text": "Artist"}], artists[a]["key"]))
    for p in playlist_ids:
        rows.append(list_row("VL" + p, "MUSIC_PAGE_TYPE_PLAYLIST", state["playlists"][p]["name"],
                             [{"text": "Playlist"}, BULLET, {"text": playlist_owner(p)}, BULLET,
                              {"text": f"{len(state['playlists'][p]['tracks'])} songs"}], "pl-" + p))
    sections += [{"itemSectionRenderer": {"contents": [r]}} for r in rows]
    return {"contents": {"tabbedSearchResultsRenderer": {"tabs": [{"tabRenderer": {"content": {
        "sectionListRenderer": {"contents": sections}}}}]}}}


# the accounts of the "switcher" file: (authuser, page id, name, handle, email)
BRAND_PAGE = "104000000000000000001"
SWITCH_ACCOUNTS = [
    ("0", "", "Headless", "@headless", "headless@example.com"),
    ("0", BRAND_PAGE, "Headless Brand", "@headlessbrand", ""),
    ("1", "", "Second Account", "@second", "second@example.com"),
]


def identity_of(headers):
    """(AuthUser, page id) a request acts as."""
    return headers.get("X-Goog-AuthUser", "0"), headers.get("X-Goog-PageId", "")


def switch_account(identity):
    return next((a for a in SWITCH_ACCOUNTS if (a[0], a[1]) == identity), None)


def accounts_list_page(identity, accounts=None):
    """The account list as the service answers it: for the one Google account at AuthUser, its email in the section
    list's header, and an item for it and for each brand account it manages."""
    mine = [a for a in accounts or SWITCH_ACCOUNTS if a[0] == identity[0]]
    items = []
    for user, page, name, handle, email in mine:
        tokens = [{"accountStateToken": {"hasChannel": bool(handle), "isMerged": True, "obfuscatedGaiaId": f"10000000000000000{user}"}},
                  {"accountSigninToken": {"signinUrl": f"/signin?action_handle_signin=true&authuser={user}&pageid={page or 'none'}"}}]
        if page:
            tokens.append({"pageIdToken": {"pageId": page}})
        item = {"accountName": {"simpleText": name}, "accountByline": {"simpleText": "12 subscribers" if handle else "No channel"},
                "isSelected": not page, "hasChannel": bool(handle),
                "accountPhoto": {"thumbnails": [{"url": f"{BASE}/cover/acct{user}{'b' if page else ''}=s48-c-k-c0x00ffffff-no-rj", "width": 48, "height": 48}]},
                "serviceEndpoint": {"selectActiveIdentityEndpoint": {"supportedTokens": tokens}}}
        if handle:
            item["channelHandle"] = {"simpleText": handle}
        items.append({"accountItem": item})
    owner = next(a for a in mine if not a[1])
    return {"actions": [{"getMultiPageMenuAction": {"menu": {"multiPageMenuRenderer": {"sections": [{"accountSectionListRenderer": {
        "header": {"googleAccountHeaderRenderer": {"name": {"runs": [{"text": owner[2]}]}, "email": {"runs": [{"text": owner[4]}]}}},
        "contents": [{"accountItemSectionRenderer": {"contents": items}}]}}]}}}}]}


def account_page(handle, name):
    return {"actions": [{"openPopupAction": {"popup": {"multiPageMenuRenderer": {"header": {"activeAccountHeaderRenderer": {
        "accountName": {"runs": [{"text": name}]}, "channelHandle": {"runs": [{"text": handle}]}}}}}}}]}


def aged(vid):
    try:
        with open(AGED) as f:
            return vid in f.read().split()
    except OSError:
        return False


def player_page(vid):
    try:
        with open(SLOW) as f:
            time.sleep(max(0, min(int(f.read().strip() or 0), 10000)) / 1000)
    except (OSError, ValueError):
        pass
    if aged(vid):
        return {"playabilityStatus": {"status": "LOGIN_REQUIRED", "reason": "Sign in to confirm your age", "desktopLegacyAgeGateReason": 1}}
    if os.path.exists(BLOCK):
        return {"playabilityStatus": {"status": "LOGIN_REQUIRED", "reason": "Sign in to confirm you\u2019re not a bot"}}
    t = tracks.get(vid)
    if t is None:
        return {"playabilityStatus": {"status": "ERROR", "reason": "This video is unavailable"}}
    formats, media = [], t.get("media", vid)
    for itag, mime, ext, rate in ((251, 'audio/webm; codecs="opus"', "webm", 70000), (140, 'audio/mp4; codecs="mp4a.40.2"', "m4a", 64000)):
        size = os.path.getsize(os.path.join(DIR, f"{media}.{ext}"))
        url = f"{BASE}/videoplayback?id={vid}&itag={itag}&expire={int(time.time()) + 6 * 3600}&clen={size}&dur={t['seconds']}"
        formats.append({"itag": itag, "url": url, "mimeType": mime, "bitrate": rate, "averageBitrate": rate,
                        "contentLength": str(size), "approxDurationMs": str(t["seconds"] * 1000), "audioSampleRate": "48000"})
    return {"playabilityStatus": {"status": "OK"},
            "videoDetails": {"videoId": vid, "lengthSeconds": str(t["seconds"])},
            "streamingData": {"expiresInSeconds": "21540", "adaptiveFormats": formats},
            "playerConfig": {"audioConfig": {"loudnessDb": 2.5, "perceptualLoudnessDb": -11.5}},
            "playbackTracking": {kind: {"baseUrl": f"https://s.youtube.com/api/stats/{path}?docid={vid}"}
                                 for kind, path in (("videostatsPlaybackUrl", "playback"), ("videostatsWatchtimeUrl", "watchtime"))}}


def suggestions_page(text):
    """music/get_search_suggestions: the typed text completed two ways."""
    def row(query):
        return {"searchSuggestionRenderer": {"navigationEndpoint": {"searchEndpoint": {"query": query}}}}
    return {"contents": [{"searchSuggestionsSectionRenderer": {"contents": [row(f"{text} online"), row(f"{text} live")]}}]}


def browse_page(body):
    tok = body.get("continuation")
    bid = body.get("browseId", "")
    if tok and tok.startswith("MIX-"):
        pid, _, off = tok[4:].rpartition("-")
        mix = next((m for m in all_mixes() if m[0] == pid), None)
        return mix_page(mix, int(off)) if mix and off.isdigit() else None
    if tok:
        _, kind, off = tok.split(":")
        off = int(off)
        if kind.startswith("as_"):
            return songs_playlist_page(kind[3:], off)
        if kind.startswith("own_"):
            return own_playlist_page(kind[4:], off)
        return {"songs": songs_page, "albums": albums_page, "home": readme_home if READ else home_page}[kind](off)
    params = body.get("params", "")
    if bid == "FEmusic_liked_videos":
        return songs_page(0)
    if bid == "FEmusic_liked_albums":
        return albums_page(0)
    if bid == "FEmusic_library_corpus_track_artists":
        return artists_page(library_artist_ids(), "MUSIC_PAGE_TYPE_ARTIST", "")
    if bid == "FEmusic_library_corpus_artists":
        return artists_page([] if os.path.exists(NOFOLLOW) else state["subscriptions"], "MUSIC_PAGE_TYPE_LIBRARY_ARTIST", "MPLA")
    if bid == "FEmusic_liked_playlists":
        return playlists_page()
    if bid == "FEmusic_home":
        return readme_home(0) if READ else home_page(0)
    if bid == "FEmusic_explore":
        return readme_explore() if READ else explore_page()
    if bid == "FEmusic_new_releases_albums":
        return single_column([carousel("New albums & singles", [album_card(b) for b in READ["new"]])]) if READ else new_releases_page()
    if bid == "FEmusic_mixed_for_you":
        return mixed_for_you_page()
    if bid == "FEmusic_moods_and_genres":
        return moods_page()
    if bid == "FEmusic_moods_and_genres_category":
        return readme_category(params) if READ else category_page(params)
    if bid in albums:
        return album_page(bid)
    if bid in artists:
        return artist_page(bid)
    if bid.startswith("MPAD") and bid[4:] in artists:
        return discography_page(bid[4:], params)
    if bid.startswith("MPLYt_") and bid[6:] in tracks:
        return lyrics_page(bid[6:])
    if bid.startswith("VL"):
        return playlist_page(bid[2:])
    return None


def misread(bid, session, anonymous=False):
    """The kind of page a browse of bid reads when bid isn't of that kind, else None. The daemon reads an artist's page
    without the session and an album's with it (when it has one, and as the same page without), and a playlist as VL<id>."""
    if bid.startswith("VL") and (bid[2:] in albums or bid[2:] in artists):
        return "playlist"
    if bid in artists and session:
        return "album"
    if bid in albums and not session and not anonymous:
        return "artist"
    return None


# ---------------------------------------------------------------- writes

def new_set_id():
    counter[0] += 1
    return f"SET{counter[0]:06d}"


def like(vid, on):
    if on:
        for key in ("liked", "librarySongs"):
            if vid not in state[key]:
                state[key].insert(0, vid)
    else:
        for key in ("liked", "librarySongs"):
            if vid in state[key]:
                state[key].remove(vid)


def like_album(audio, on):
    bid = next((b for b, al in albums.items() if al["audio"] == audio), None)
    if bid is None:
        return False
    if on and bid not in state["albums"]:
        state["albums"].append(bid)
    if not on and bid in state["albums"]:
        state["albums"].remove(bid)
    return True


def edit_playlist(body):
    p = state["playlists"].get(body.get("playlistId", ""))
    if p is None or not p["own"] or os.path.exists(NOEDIT):
        return None
    reply = {"status": "STATUS_SUCCEEDED"}
    for act in body.get("actions", []):
        kind = act.get("action")
        if kind == "ACTION_SET_PLAYLIST_NAME":
            p["name"] = act["playlistName"]
        elif kind == "ACTION_ADD_VIDEO":
            vid = act["addedVideoId"]
            # without dedupeOption the service refuses a track the playlist has
            if vid not in tracks or act.get("dedupeOption") != "DEDUPE_OPTION_SKIP" and any(v == vid for _, v in p["tracks"]):
                return None
            p["tracks"].append([new_set_id(), vid])
        elif kind == "ACTION_REMOVE_VIDEO":
            before = len(p["tracks"])
            p["tracks"] = [e for e in p["tracks"] if e[0] != act["setVideoId"]]
            if len(p["tracks"]) == before:
                return None
        elif kind == "ACTION_MOVE_VIDEO_BEFORE":
            moved = next((e for e in p["tracks"] if e[0] == act["setVideoId"]), None)
            if moved is None:
                return None
            p["tracks"].remove(moved)
            succ = act.get("movedSetVideoIdSuccessor")
            at = next((i for i, e in enumerate(p["tracks"]) if e[0] == succ), len(p["tracks"]))
            p["tracks"].insert(at, moved)
        elif kind == "ACTION_SET_PLAYLIST_PRIVACY":
            p["privacy"] = act["playlistPrivacy"]
        elif kind == "ACTION_CREATE_COLLABORATION_INVITE_LINK":
            if p.get("privacy", "PRIVATE") == "PRIVATE":
                return None
            p["invite"] = True
            reply["collaborationInviteLink"] = f"{ORIGIN}/playlist?list={body['playlistId']}&jct=headlessInviteToken"
        elif kind == "ACTION_SET_CLOSED_TO_CONTRIBUTIONS":
            # the service forbids it where nobody was ever invited
            if not p.get("invite"):
                return None
        else:
            return None
    return reply


def write(endpoint_name, body):
    """Applies a write; returns the reply body, or None when the request is refused."""
    if endpoint_name in ("like/like", "like/dislike", "like/removelike"):
        on = endpoint_name == "like/like"
        target = body.get("target", {})
        if "videoId" in target and target["videoId"] in tracks:
            disliked = state.setdefault("disliked", [])
            if endpoint_name == "like/dislike" and target["videoId"] not in disliked:
                disliked.append(target["videoId"])
            if endpoint_name != "like/dislike" and target["videoId"] in disliked:
                disliked.remove(target["videoId"])
            like(target["videoId"], on)
            return {}
        if "playlistId" in target and like_album(target["playlistId"], on):
            return {}
        return None
    if endpoint_name in ("subscription/subscribe", "subscription/unsubscribe"):
        for cid in body.get("channelIds", []):
            if cid not in artists:
                return None
            subs = state["subscriptions"]
            if endpoint_name.endswith("/subscribe") and cid not in subs:
                subs.append(cid)
            if endpoint_name.endswith("/unsubscribe") and cid in subs:
                subs.remove(cid)
        return {}
    if endpoint_name == "browse/edit_playlist":
        return edit_playlist(body)
    if endpoint_name == "playlist/create":
        name = str(body.get("title", "")).strip()
        if not name:
            return None
        pid = f"PLheadlessNew{counter[0] + 1:08d}"
        state["playlists"][pid] = {"name": name, "own": True,
                                   "tracks": [[new_set_id(), v] for v in body.get("videoIds", []) if v in tracks]}
        return {"playlistId": pid}
    if endpoint_name == "playlist/delete":
        p = state["playlists"].get(body.get("playlistId", ""))
        if p is None or not p["own"]:
            return None
        del state["playlists"][body["playlistId"]]
        return {"status": "STATUS_SUCCEEDED"}
    return None


# ---------------------------------------------------------------- images

def cover_png(key, size=226):
    digest = hashlib.sha256(key.encode()).digest()
    base = [60 + digest[i] % 150 for i in range(3)]
    band = [255 - c for c in base]
    rows = []
    for y in range(size):
        row = bytearray([0])
        for x in range(size):
            inside = abs((x - y) - (digest[3] - 128)) < size // 8 or ((x - size // 2) ** 2 + (y - size // 2) ** 2) < (size // 5) ** 2
            shade = (x + y) * 40 // (2 * size)
            c = band if inside else base
            row += bytes(min(255, v + shade) for v in c)
        rows.append(bytes(row))
    raw = b"".join(rows)

    def chunk(tag, data):
        body = tag + data
        return struct.pack(">I", len(data)) + body + struct.pack(">I", zlib.crc32(body))

    return (b"\x89PNG\r\n\x1a\n" + chunk(b"IHDR", struct.pack(">IIBBBBB", size, size, 8, 2, 0, 0, 0))
            + chunk(b"IDAT", zlib.compress(raw, 6)) + chunk(b"IEND", b""))


covers = {}


# ---------------------------------------------------------------- server

held_reads = []


def hold(wanted, path, queue=None):
    """Keeps a browse waiting while the file at path names a part of its browse id or token, as a service that stalls.
    With a queue, released browses answer in the order they came."""
    until = time.monotonic() + HOLD_MAX
    waiter = object()
    try:
        while time.monotonic() < until:
            try:
                with open(path) as f:
                    part = f.read().strip()
            except OSError:
                part = ""
            if not part or part not in wanted:
                break
            if queue is not None and waiter not in queue:
                queue.append(waiter)
            time.sleep(0.1)
        if queue is not None and waiter in queue:
            time.sleep(queue.index(waiter) * 0.5)
    finally:
        # late enough that those behind have counted it
        if queue is not None and waiter in queue:
            threading.Timer(2, queue.remove, [waiter]).start()


def own_rows_per_page():
    """Rows a page of the own playlist answers while the "ownpage" file holds a number (1 to 100), else None."""
    try:
        with open(OWN_PAGE) as f:
            n = f.read().strip()
    except OSError:
        return None
    return min(max(int(n), 1), 100) if n.isdigit() else None


def extend_own():
    """The own playlist grows to eight songs the first time the "ownpage" file exists, so it takes several pages."""
    own_extended[0] = True
    p = state["playlists"].get(OWN_PLAYLIST)
    if p is not None:
        for vid in ("headless401", "headless402", "headless403", "headless101", "headless103"):
            p["tracks"].append([new_set_id(), vid])


def mix_rows_per_page():
    """MIX_PAGE, or what the "playlistpage" file holds."""
    try:
        with open(PLAYLIST_PAGE) as f:
            n = f.read().strip()
    except OSError:
        return MIX_PAGE
    return min(max(int(n), 1), 100) if n.isdigit() else MIX_PAGE


def carries_session(headers):
    """The request holds a session of any kind, valid or not; the consent cookie alone is none."""
    if headers.get("Authorization"):
        return True
    for part in headers.get("Cookie", "").split(";"):
        if part.strip().partition("=")[0] in ("SID", "SAPISID", "__Secure-3PAPISID", "__Secure-1PAPISID", "HSID", "SSID", "APISID"):
            return True
    return False


def cookie_pairs(headers):
    cookies = {}
    for part in headers.get("Cookie", "").split(";"):
        k, _, v = part.strip().partition("=")
        cookies[k] = v
    return cookies


def read_sibling(path):
    try:
        with open(path) as f:
            return f.read()
    except OSError:
        return None


def account_of(sid):
    """(handle, name) of the account the "accounts" file gives a SID, None for one it doesn't list."""
    listed = read_sibling(ACCOUNTS)
    if listed is None:
        return "@headless", ACCOUNT
    for line in listed.splitlines():
        parts = line.split(" ", 2)
        if len(parts) == 3 and parts[0] == sid:
            return parts[1], parts[2]
    return None


def signed_in(headers):
    """The cookie header holds the headless session and the Authorization hash matches it, as the web app signs."""
    if os.path.exists(REFUSE):
        return False
    cookies = cookie_pairs(headers)
    if cookies.get("SAPISID") != SECRET or account_of(cookies.get("SID", "")) is None:
        return False
    if session["psidts"] is not None and cookies.get("__Secure-3PSIDTS") != session["psidts"]:
        return False
    auth = headers.get("Authorization", "")
    scheme, _, rest = auth.partition(" ")
    stamp, _, digest = rest.split(" ")[0].partition("_")
    if scheme != "SAPISIDHASH" or not stamp.isdigit() or abs(time.time() - int(stamp)) > 600:
        return False
    want = hashlib.sha1(f"{stamp} {SECRET} {ORIGIN}".encode()).hexdigest()
    return digest == want


# pages that only an account's own request may read; /state counts them per page and sign-in
SIGNED_PAGES = {"FEmusic_explore", "FEmusic_moods_and_genres", "FEmusic_mixed_for_you"}
WRITES = {"like/like", "like/dislike", "like/removelike", "subscription/subscribe", "subscription/unsubscribe", "browse/edit_playlist",
          "playlist/create", "playlist/delete"}


class Handler(BaseHTTPRequestHandler):
    server_version = "fakeytmusic"

    def setup(self):
        if os.path.exists(DOWN):
            # a reset before the handshake reads to the client as a network that is down
            self.request.setsockopt(socket.SOL_SOCKET, socket.SO_LINGER, struct.pack("ii", 1, 0))
            self.request.close()
            raise ConnectionResetError("down")
        # The handshake runs here, on the request's own thread, so a stalled client can't block accepting.
        self.request.settimeout(30)
        self.request.do_handshake()
        super().setup()

    def log_message(self, fmt, *args):
        sys.stderr.write("%s %s\n" % (self.command, urlsplit(self.path).path))

    def send(self, status, body, ctype="application/json", extra=None):
        data = body if isinstance(body, bytes) else json.dumps(body).encode()
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(data)))
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        url = urlsplit(self.path)
        if url.path == "/sw.js_data":
            visitor = "CgtuTERhbWhxeElkWSizjPHYBjIKCgJVUxIEGgAgbEgB%3D%3D"
            text = ")]}'\n" + json.dumps([["yt.sw.adr", None, [[["en", "US", None, "1.2.3.4"] + [None] * 9 + [visitor, None]]]]])
            return self.send(200, text.encode(), "text/plain")
        if url.path == "/aislist/blocklist.txt":
            with lock:
                calls["aiList"] = calls.get("aiList", 0) + 1
            return self.send(200, ai_list(), "text/plain")
        if url.path in ("/api/stats/playback", "/api/stats/watchtime"):
            with lock:
                if signed_in(self.headers):
                    reports.append([url.path.rsplit("/", 1)[1], parse_qs(url.query).get("docid", [""])[0]])
            return self.send(204, b"")
        if url.path == "/state":
            with lock:
                snap = json.dumps(dict(state, calls=dict(calls), misreads=list(misreads), reports=list(reports), session=session, accounts=ACCOUNT_STATES)).encode()
            return self.send(200, snap)
        if url.path.startswith("/cover/"):
            key = url.path[len("/cover/"):].rsplit("=", 1)[0]
            # like the real hosts: options on top of options are refused, and some pictures are gone
            if "=" in key or key.startswith("missing-"):
                return self.send(400 if "=" in key else 404, b"")
            picture = os.path.join(DIR, "covers", os.path.basename(key) + ".jpg")
            if READ and os.path.exists(picture):
                with open(picture, "rb") as f:
                    return self.send(200, f.read(), "image/jpeg")
            with lock:
                png = covers.setdefault(key, cover_png(key))
            return self.send(200, png, "image/png")
        if url.path == "/image/mixart":
            picture = os.path.join(DIR, "covers", os.path.basename(parse_qs(url.query).get("pic", ["mixart"])[0]) + ".jpg")
            if READ and os.path.exists(picture):
                with open(picture, "rb") as f:
                    return self.send(200, f.read(), "image/jpeg")
            with lock:
                png = covers.setdefault("mixart", cover_png("mixart"))
            return self.send(200, png, "image/png")
        if url.path == "/videoplayback":
            if os.path.exists(ANONYMOUS) and carries_session(self.headers):
                with lock:
                    calls["sessionInAnonymous"] = calls.get("sessionInAnonymous", 0) + 1
                return self.send(401, b"session", "text/plain")
            slow = os.path.join(os.path.dirname(HOLD), "slowmedia")
            try:
                with open(slow) as f:
                    time.sleep(min(10.0, int(f.read().strip() or "0") / 1000))
            except (OSError, ValueError):
                pass
            return self.media(url)
        self.send(404, b"not found", "text/plain")

    def media(self, url):
        q = parse_qs(url.query)
        with lock:
            calls["media"] = calls.get("media", 0) + 1
            song = "media:" + q.get("id", [""])[0]
            calls[song] = calls.get(song, 0) + 1
        if self.headers.get("Range"):
            with lock:
                calls["mediaRangeHeader"] = calls.get("mediaRangeHeader", 0) + 1
            return self.send(403, b"range header", "text/plain")
        vid, itag = q.get("id", [""])[0], q.get("itag", [""])[0]
        ext, ctype = ("webm", "audio/webm") if itag == "251" else ("m4a", "audio/mp4")
        path = os.path.join(DIR, f"{tracks[vid].get('media', vid) if vid in tracks else vid}.{ext}")
        if vid not in tracks or itag not in ("251", "140") or not os.path.exists(path):
            return self.send(404, b"no such media", "text/plain")
        with open(path, "rb") as f:
            data = f.read()
        spec = q.get("range", [""])[0]
        if spec:
            a, _, b = spec.partition("-")
            if not a.isdigit() or not b.isdigit() or int(a) > int(b) or int(a) >= len(data):
                return self.send(400, b"bad range", "text/plain")
            data = data[int(a):int(b) + 1]
        self.send(200, data, ctype)

    def do_POST(self):
        url = urlsplit(self.path)
        prefix = "/youtubei/v1/"
        if not url.path.startswith(prefix):
            return self.send(404, b"not found", "text/plain")
        name = url.path[len(prefix):]
        try:
            size = int(self.headers.get("Content-Length", "0"))
            body = json.loads(self.rfile.read(min(size, 1 << 20)) or b"{}")
        except ValueError:
            return self.send(400, {"error": "bad request"})
        if not isinstance(body, dict):
            return self.send(400, {"error": "bad request"})
        if name == "search" and os.path.exists(NOSEARCH):
            return self.send(400, {"error": "search is off"})
        wanted = str(body.get("continuation") or body.get("browseId", ""))
        if name == "browse":
            hold(wanted, HOLD)
        if name == "next" and "fields" in parse_qs(url.query):
            return self.label(body)
        with lock:
            calls[name] = calls.get(name, 0) + 1
            if name == "player":
                song = "player:" + str(body.get("videoId", ""))
                calls[song] = calls.get(song, 0) + 1
            reply, status = self.answer(name, body)
        if name == "browse":
            hold(wanted, HOLDREAD, held_reads)
        rotated = {"Set-Cookie": f"__Secure-3PSIDTS={self.rotated}; Domain=.youtube.com; Path=/; Secure; HttpOnly"} if self.rotated else None
        self.send(status, reply, extra=rotated)

    def label(self, body):
        client = (body.get("context") or {}).get("client") or {}
        vid = str(body.get("videoId", ""))
        with lock:
            calls["aiLabel"] = calls.get("aiLabel", 0) + 1
            calls["aiLabel:" + vid] = calls.get("aiLabel:" + vid, 0) + 1
            if carries_session(self.headers):
                calls["aiLabelWithSession"] = calls.get("aiLabelWithSession", 0) + 1
        if client.get("clientName") != "ANDROID_MUSIC" or not re.fullmatch(r"[A-Za-z0-9_-]{11}", vid):
            return self.send(400, {"error": "bad request"})
        delay = (read_sibling(AIDELAY) or "").strip()
        if delay.isdigit():
            time.sleep(min(int(delay), 10000) / 1000)
        self.send(200, label_page(vid))

    def answer(self, name, body):
        global state
        default = state
        try:
            return self.answer_as(name, body)
        finally:
            state = default

    def answer_as(self, name, body):
        global state
        self.rotated = None
        if os.path.exists(AI) and not ai_added[0]:
            add_ai()
        if os.path.exists(ANONYMOUS) and carries_session(self.headers):
            calls["sessionInAnonymous"] = calls.get("sessionInAnonymous", 0) + 1
            return {"error": {"code": 401}}, 401
        if name == "player":
            out = player_page(str(body.get("videoId", "")))
            if signed_in(self.headers):
                out["responseContext"] = context(True)
            return out, 200
        rotate = (read_sibling(ROTATE) or "").strip()
        if not rotate:
            session["psidts"] = None
        signed = signed_in(self.headers)
        if signed:
            cookies = cookie_pairs(self.headers)
            for key, value in (("seen", cookies.get("__Secure-3PSIDTS", "")), ("sids", cookies.get("SID", ""))):
                session[key][value] = session[key].get(value, 0) + 1
            who = ":".join(p for p in identity_of(self.headers) if p)
            session["identities"][who] = session["identities"].get(who, 0) + 1
            if os.path.exists(SWITCHER) and who in ACCOUNT_STATES:
                state = ACCOUNT_STATES[who]
            if rotate and rotate != session["psidts"]:
                session["psidts"] = self.rotated = rotate
        out = None
        if name in WRITES:
            if not signed:
                return {"error": {"code": 401}}, 401
            out = write(name, body)
            if out is None:
                return {"error": {"code": 400, "message": "refused"}}, 400
        elif name == "account/accounts_list" and signed and (body.get("requestType") or os.path.exists(os.path.join(os.path.dirname(ACCOUNTS), "nolist"))):
            # the account switcher dialog's own request lists nothing, nor does any while "nolist" exists
            out = {"actions": [{"getMultiPageMenuAction": {"menu": {"multiPageMenuRenderer": {"sections": []}}}}]}
        elif name == "account/accounts_list" and signed and identity_of(self.headers)[0] not in (("0", "1") if os.path.exists(SWITCHER) else ("0",)):
            return {"error": {"code": 401}}, 401
        elif name == "account/accounts_list" and signed and os.path.exists(SWITCHER):
            out = accounts_list_page(identity_of(self.headers))
        elif name == "account/accounts_list" and signed:
            handle, account = account_of(cookie_pairs(self.headers).get("SID", ""))
            out = accounts_list_page(("0", ""), [("0", "", account, handle, "headless@example.com")])
        elif name == "account/account_menu" and os.path.exists(SWITCHER):
            who = switch_account(identity_of(self.headers))
            out = account_page(who[3], who[2]) if who else None
        elif name == "account/account_menu":
            out = account_page(*(account_of(cookie_pairs(self.headers).get("SID", "")) or ("@headless", ACCOUNT)))
        elif name == "browse" and body.get("browseId") == "FEmusic_history":
            calls["historyReads"] = calls.get("historyReads", 0) + 1
            rows = [{"musicResponsiveListItemRenderer": {"playlistItemData": {"videoId": vid}}} for kind, vid in reversed(reports) if kind == "playback"]
            out = {"contents": rows}
        elif name == "browse":
            if os.path.exists(MORE) and not more_added[0]:
                add_more()
            if os.path.exists(OWN_PAGE) and not own_extended[0]:
                extend_own()
            if os.path.exists(README) and not readme_applied[0]:
                apply_readme()
            if os.path.exists(SWITCHER) and signed and body.get("browseId") == "FEmusic_liked_videos":
                key = ":".join(p for p in identity_of(self.headers) if p)
                session["songReads"][key] = session["songReads"].get(key, 0) + 1
            out = browse_page(body)
        elif name == "music/get_search_suggestions":
            out = suggestions_page(str(body.get("input", "")))
            if signed:
                calls["suggestionsSigned"] = calls.get("suggestionsSigned", 0) + 1
        elif name == "search" and "continuation" in body:
            out = continued_search(str(body["continuation"]))
        elif name == "search" and body.get("params") in SEARCH_FILTERS:
            out = filtered_search(SEARCH_FILTERS[body["params"]], str(body.get("query", "")), 0)
        elif name == "search":
            out = search_page(str(body.get("query", "")))
        elif name == "next":
            out = next_page(body)
        elif name == "music/get_queue":
            out = {"queueDatas": [{"content": panel_item(v)} for v in body.get("videoIds", []) if v in tracks]}
        if out is None:
            return {"error": {"code": 404, "message": "not found"}}, 404
        # a search with a session would land in the account's history
        if name == "search" and signed:
            calls["searchSigned"] = calls.get("searchSigned", 0) + 1
        if name == "browse" and "continuation" not in body:
            kind = misread(str(body.get("browseId", "")), "SAPISID=" in self.headers.get("Cookie", ""), os.path.exists(ANONYMOUS))
            if kind:
                misreads.append(f"{kind}:{body['browseId']}")
        if name == "browse" and body.get("browseId") in SIGNED_PAGES:
            key = f"{body['browseId']}:{'signed' if signed else 'anon'}"
            calls[key] = calls.get(key, 0) + 1
        out["responseContext"] = context(signed)
        return out, 200


class Server(ThreadingHTTPServer):
    daemon_threads = True
    request_queue_size = 32

    def get_request(self):
        conn, addr = self.socket.accept()
        return self.tls.wrap_socket(conn, server_side=True, do_handshake_on_connect=False), addr

    def handle_error(self, request, client_address):
        # A client that drops mid-handshake or mid-reply isn't news.
        sys.stderr.write("connection error: %s\n" % sys.exc_info()[1])


def serve(directory, portfile, cert, key):
    global AI, AIDELAY, DIR, BASE, REFUSE, MORE, README, ANONYMOUS, HOLD, HOLDREAD, NOEDIT, OWN_PAGE, PLAYLIST_PAGE, BLOCK, NOFOLLOW, SLOW, AGED, ROTATE, ACCOUNTS, SWITCHER, DOWN, NOSEARCH, WIDEPIC, BADPIC, MANYPICKS, ALLROWS
    DIR = directory
    REFUSE = os.path.join(os.path.dirname(os.path.abspath(portfile)), "refuse")
    BLOCK = os.path.join(os.path.dirname(os.path.abspath(portfile)), "block")
    SLOW = os.path.join(os.path.dirname(os.path.abspath(portfile)), "slow")
    AGED = os.path.join(os.path.dirname(os.path.abspath(portfile)), "aged")
    ANONYMOUS = os.path.join(os.path.dirname(os.path.abspath(portfile)), "anonymous")
    NOFOLLOW = os.path.join(os.path.dirname(os.path.abspath(portfile)), "nofollow")
    WIDEPIC = os.path.join(os.path.dirname(os.path.abspath(portfile)), "widepic")
    BADPIC = os.path.join(os.path.dirname(os.path.abspath(portfile)), "badpic")
    MANYPICKS = os.path.join(os.path.dirname(os.path.abspath(portfile)), "manypicks")
    ALLROWS = os.path.join(os.path.dirname(os.path.abspath(portfile)), "allrows")
    HOLD = os.path.join(os.path.dirname(os.path.abspath(portfile)), "hold")
    HOLDREAD = os.path.join(os.path.dirname(os.path.abspath(portfile)), "holdread")
    NOEDIT = os.path.join(os.path.dirname(os.path.abspath(portfile)), "noedit")
    OWN_PAGE = os.path.join(os.path.dirname(os.path.abspath(portfile)), "ownpage")
    PLAYLIST_PAGE = os.path.join(os.path.dirname(os.path.abspath(portfile)), "playlistpage")
    MORE = os.path.join(os.path.dirname(os.path.abspath(portfile)), "more")
    README = os.path.join(os.path.dirname(os.path.abspath(portfile)), "readme.json")
    ROTATE = os.path.join(os.path.dirname(os.path.abspath(portfile)), "rotate")
    ACCOUNTS = os.path.join(os.path.dirname(os.path.abspath(portfile)), "accounts")
    SWITCHER = os.path.join(os.path.dirname(os.path.abspath(portfile)), "switcher")
    DOWN = os.path.join(os.path.dirname(os.path.abspath(portfile)), "down")
    NOSEARCH = os.path.join(os.path.dirname(os.path.abspath(portfile)), "nosearch")
    AI = os.path.join(os.path.dirname(os.path.abspath(portfile)), "ai")
    AIDELAY = os.path.join(os.path.dirname(os.path.abspath(portfile)), "aidelay")
    build_catalog()
    for vid in tracks:
        for ext in ("webm", "m4a"):
            if not os.path.exists(os.path.join(DIR, f"{vid}.{ext}")):
                sys.exit(f"missing {vid}.{ext}: run `fakeytmusic.py prepare {DIR}` first")
    srv = Server(("127.0.0.1", 0), Handler)
    srv.tls = ssl.SSLContext(ssl.PROTOCOL_TLS_SERVER)
    srv.tls.load_cert_chain(cert, key)
    BASE = f"https://127.0.0.1:{srv.server_address[1]}"
    tmp = portfile + ".tmp"
    with open(tmp, "w") as f:
        f.write(str(srv.server_address[1]))
    os.replace(tmp, portfile)
    srv.serve_forever()


def prepare(directory):
    build_catalog()
    os.makedirs(directory, exist_ok=True)
    for vid, t in tracks.items():
        src = f"sine=frequency={t['freq']}:duration={t['seconds']}"
        base = ["ffmpeg", "-loglevel", "error", "-y", "-f", "lavfi", "-i", src]
        subprocess.run(base + ["-c:a", "libopus", "-b:a", "64k", "-ar", "48000", "-f", "webm", os.path.join(directory, f"{vid}.webm")],
                       check=True, stdin=subprocess.DEVNULL, timeout=60)
        subprocess.run(base + ["-c:a", "aac", "-b:a", "64k", "-ar", "48000", "-movflags", "+frag_keyframe+empty_moov+default_base_moof",
                               "-f", "mp4", os.path.join(directory, f"{vid}.m4a")],
                       check=True, stdin=subprocess.DEVNULL, timeout=60)


if __name__ == "__main__":
    if len(sys.argv) == 3 and sys.argv[1] == "prepare":
        prepare(sys.argv[2])
    elif len(sys.argv) == 6 and sys.argv[1] == "serve":
        serve(*sys.argv[2:])
    else:
        sys.exit(__doc__)
