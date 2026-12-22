"""Stands in for Firefox and Chromium in a sign-in window (run.sh puts it on PATH as both with YTM=1).

It locks its profile and writes cookies as the browser its arguments are for, and draws nothing. A scenario drives it through files in the profile: "do-signin"
holds a Cookie header to sign in with, "do-close" closes the window.
"""

import fcntl
import os
import socket
import sqlite3
import sys
import time


def write_cookies(profile, header):
    db = sqlite3.connect(os.path.join(profile, "cookies.sqlite"))
    db.execute('CREATE TABLE IF NOT EXISTS moz_cookies (id INTEGER PRIMARY KEY, originAttributes TEXT NOT NULL DEFAULT "",'
               " name TEXT, value TEXT, host TEXT, path TEXT, expiry INTEGER, lastAccessed INTEGER, creationTime INTEGER,"
               " isSecure INTEGER, isHttpOnly INTEGER)")
    db.execute("DELETE FROM moz_cookies")
    for part in header.strip().split("; "):
        name, _, value = part.partition("=")
        db.execute('INSERT INTO moz_cookies (name, value, host, path, expiry, isSecure, isHttpOnly)'
                   ' VALUES (?, ?, ".youtube.com", "/", ?, 1, 0)', (name, value, int(time.time()) + 86400))
    db.commit()
    db.close()


def write_chromium_cookies(profile, header):
    os.makedirs(os.path.join(profile, "Default"), exist_ok=True)
    db = sqlite3.connect(os.path.join(profile, "Default", "Cookies"))
    db.execute("CREATE TABLE IF NOT EXISTS cookies (host_key TEXT, name TEXT, value TEXT, encrypted_value BLOB, path TEXT,"
               " expires_utc INTEGER, is_secure INTEGER, is_httponly INTEGER)")
    db.execute("DELETE FROM cookies")
    for part in header.strip().split("; "):
        name, _, value = part.partition("=")
        db.execute("INSERT INTO cookies VALUES ('.youtube.com', ?, ?, x'', '/', 0, 1, 0)", (name, value))
    db.commit()
    db.close()


def main(args):
    data_dir = next((a.partition("=")[2] for a in args if a.startswith("--user-data-dir=")), "")
    if data_dir:
        profile, write = data_dir, write_chromium_cookies
        singleton = os.path.join(profile, "SingletonLock")
        os.symlink(f"{socket.gethostname()}-{os.getpid()}", singleton)
    else:
        profile, write, singleton = args[args.index("--profile") + 1], write_cookies, ""
        lock = open(os.path.join(profile, ".parentlock"), "w")
        fcntl.lockf(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
    running = os.path.join(profile, "running")
    open(running, "w").close()
    deadline = time.monotonic() + 600
    while time.monotonic() < deadline:
        # looked at first, so a sign-in asked for before the close is not lost
        closing = os.path.exists(os.path.join(profile, "do-close"))
        try:
            with open(os.path.join(profile, "do-signin")) as f:
                header = f.read()
            os.remove(os.path.join(profile, "do-signin"))
            write(profile, header)
        except FileNotFoundError:
            pass
        if closing:
            os.remove(os.path.join(profile, "do-close"))
            os.remove(running)
            if singleton:
                os.remove(singleton)
            return
        time.sleep(0.05)


if __name__ == "__main__":
    main(sys.argv[1:])
