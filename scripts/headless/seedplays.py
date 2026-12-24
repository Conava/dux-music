"""Writes counted plays into a history database of the daemon.

Usage: seedplays.py HISTORY_DB < [[played at in unix seconds, track object], ...]
"""
import json
import sqlite3
import sys

db = sqlite3.connect(sys.argv[1], timeout=10)
for at, t in json.load(sys.stdin):
    db.execute(
        "INSERT INTO tracks (library, track_id, album_id, track) VALUES (?, ?, ?, ?) ON CONFLICT DO NOTHING",
        (t["library"], t["id"], t.get("albumId", ""), json.dumps(t)),
    )
    row = db.execute("SELECT id FROM tracks WHERE library = ? AND track_id = ?", (t["library"], t["id"])).fetchone()[0]
    # A listen's id is its start times 1000, plus its place within that second.
    first = at * 1000
    db.execute(
        "INSERT INTO listens (id, track, counted, flags) VALUES "
        "(COALESCE((SELECT MAX(id) + 1 FROM listens WHERE id >= ?1 AND id < ?1 + 1000), ?1), ?2, 1, 0)",
        (first, row),
    )
db.commit()
