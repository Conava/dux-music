"""Writes counted plays into a history database of the daemon.

Usage: seedplays.py HISTORY_DB < [[played at in unix seconds, track object], ...]
A third entry "album" makes it a play of the track's album, heard to the end.
"""
import json
import sqlite3
import sys

db = sqlite3.connect(sys.argv[1], timeout=10)
for at, t, *origin in json.load(sys.stdin):
    db.execute(
        "INSERT INTO tracks (library, track_id, album_id, track) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
        (t["library"], t["id"], t.get("albumId", ""), json.dumps(t)),
    )
    row = db.execute("SELECT id FROM tracks WHERE library = ? AND track_id = ?", (t["library"], t["id"])).fetchone()[0]
    source = heard = None
    if origin == ["album"]:
        key = ("album", t["library"], t["albumId"])
        heard = round(t["duration"])
        db.execute("INSERT INTO sources (kind, library, ref, name) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING", (*key, t["album"]))
        source = db.execute("SELECT id FROM sources WHERE kind = ? AND library = ? AND ref = ?", key).fetchone()[0]
    # A listen's id is its start times 1000, plus its place within that second.
    first = at * 1000
    db.execute(
        "INSERT INTO listens (id, track, counted, flags, source, heard, duration) VALUES "
        "(COALESCE((SELECT MAX(id) + 1 FROM listens WHERE id >= ?1 AND id < ?1 + 1000), ?1), ?2, 1, 0, ?3, ?4, ?4)",
        (first, row, source, heard),
    )
db.commit()
