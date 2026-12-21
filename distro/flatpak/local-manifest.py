#!/usr/bin/env python3
"""Writes a copy of the Flatpak manifest that builds from a local source tarball.

Usage: local-manifest.py TARBALL OUT

The modules built from the release tarball get TARBALL as their only source,
and relative paths become absolute, since OUT lives elsewhere. The version and
commits come with the tarball (scripts/source-tarball.sh). The source carries
the tarball's sha256: flatpak-builder keys its module cache on that field, not
on the file, so without it every rebuild reinstalls the first build's modules.
"""

import hashlib
import json
import os
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
MANIFEST = os.path.join(HERE, "io.github.conava.DuxMusic.json")
LOCAL_MODULES = ("dux-qt-runtime", "dux-music")


def fail(msg):
    sys.exit(f"local-manifest.py: {msg}")


def walk(modules):
    for mod in modules:
        if isinstance(mod, dict):
            yield mod
            yield from walk(mod.get("modules", []))


def absolutize(modules):
    for i, mod in enumerate(modules):
        if isinstance(mod, str):
            modules[i] = os.path.join(HERE, mod)
            continue
        for src in mod.get("sources", []):
            if isinstance(src, str):
                continue
            if "path" in src and not os.path.isabs(src["path"]):
                src["path"] = os.path.join(HERE, src["path"])
        absolutize(mod.get("modules", []))


def main(argv):
    if len(argv) != 3:
        fail("usage: local-manifest.py TARBALL OUT")
    tarball, out = argv[1:]

    with open(MANIFEST, encoding="utf-8") as f:
        manifest = json.load(f)
    absolutize(manifest["modules"])

    found = {mod.get("name"): mod for mod in walk(manifest["modules"]) if mod.get("name") in LOCAL_MODULES}
    for name in LOCAL_MODULES:
        if name not in found:
            fail(f"module {name} not found in {MANIFEST}")
    with open(tarball, "rb") as f:
        sha256 = hashlib.file_digest(f, "sha256").hexdigest()
    for mod in found.values():
        mod["sources"] = [{"type": "archive", "path": os.path.abspath(tarball), "sha256": sha256}]

    tmp = out + ".tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(manifest, f, indent=2)
        f.write("\n")
    os.replace(tmp, out)


if __name__ == "__main__":
    main(sys.argv)
