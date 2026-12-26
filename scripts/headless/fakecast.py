"""A cast-helper for headless runs: `fakecast.py DIR attach` speaks its protocol 9 on stdin and stdout.

The events have the form of the real one's. No device answers a search while DIR/none exists, DIR/commands gets every
command.
"""

import json
import os
import sys
import threading
import time

folder = sys.argv[1]
FOUND = [
    ("chromecast:tv", "Living room TV", "Chromecast", "chromecast", 0),
    ("sonos:RINCON_1", "Living room + Hallway", "Sonos One", "sonos", 2),
    ("sonos:RINCON_2", "Kitchen", "Sonos Play:1", "sonos", 1),
    ("dlna:study", "Study receiver", "AVR-X1", "dlna", 0),
    ("dlna:attic", "Attic radio", "Radio", "dlna", 0),
]
lock = threading.RLock()
devices, session, casts, searches = [], None, 0, 0


def emit(event):
    with lock:
        print(json.dumps(event), flush=True)


def state():
    with lock:
        emit({"event": "state", "devices": devices, "noCast": [], "session": session})


def search(number):
    while os.path.exists(os.path.join(folder, "none")):
        time.sleep(0.1)
    with lock:
        if number != searches:
            return
        for id_, name, model, protocol, speakers in FOUND:
            device = {"id": id_, "name": name, "model": model, "protocol": protocol, "protocols": [protocol]}
            if speakers:
                device["speakers"] = speakers
            devices.append(device)
    state()


def play(command, cast):
    global session
    device = next(d for d in devices if d["id"] == command["device"])
    queue = [{"source": i.get("path") or i["url"], "title": i["title"], "artist": i["artist"], "album": i["album"], "kind": "audio",
              "status": "ready", "progress": 0} for i in command["items"]]
    with lock:
        session = {"kind": "media", "device": device["id"], "name": device["name"], "phase": "starting", "title": queue[0]["title"],
                   "progress": 0, "playerState": "", "position": 0, "positionAt": 0, "duration": 0, "rate": 1, "volume": 0.4,
                   "canVolume": True, "queue": queue, "index": command["index"], "interval": 0, "paused": False,
                   "owner": {"id": "dplayer", "name": "Dux Music"}}
    state()
    time.sleep(3)
    with lock:
        if cast != casts or not session:
            return
        if device["id"] == "dlna:attic":
            session = None
            emit({"event": "error", "code": "deviceLost", "detail": "no answer"})
        else:
            session.update(phase="casting", playerState="PLAYING", positionAt=int(time.time() * 1000), duration=60)
        state()


state()
for line in sys.stdin:
    with open(os.path.join(folder, "commands"), "a", encoding="utf-8") as log:
        log.write(line)
    command = json.loads(line)
    name = command["cmd"]
    if name == "check":
        emit({"event": "check", "protocol": 9, "version": "0.4.0", "distro": "arch", "missing": [], "deps": []})
    elif name == "discover":
        with lock:
            devices[:] = [d for d in devices if session and d["id"] == session["device"]]
            searches += 1
        if command["on"]:
            threading.Thread(target=search, args=(searches,), daemon=True).start()
        else:
            state()
    elif name == "queue":
        casts += 1
        threading.Thread(target=play, args=(command, casts), daemon=True).start()
    elif name == "stop":
        casts += 1
        session = None
        state()
    elif name in ("pause", "resume") and session:
        session.update(paused=name == "pause", playerState="PAUSED" if name == "pause" else "PLAYING", positionAt=int(time.time() * 1000))
        state()
    elif name == "volume" and session:
        session["volume"] = command["level"]
        state()
