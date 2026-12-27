# Judges the JSON of the headless trackHeader function: one line of titles, each over its column and uncut.
# Prints what is wrong, nothing when the header is right.
import json
import re
import sys

d = json.loads(sys.stdin.read())
bad = []
if d["columns"]:
    cells = d["cells"]
    if d["height"] > 40:
        bad.append(f"header {d['height']} high")
    if len({c["y"] for c in cells}) > 1:
        bad.append("titles on two lines: " + ", ".join(f"{c['key']}@{c['y']}" for c in cells))
    if "duration" not in [c["key"] for c in cells]:
        bad.append("no Length title")
    for c in cells:
        if c["cut"] or c["textR"] <= c["textX"]:
            bad.append(f"title {c['label']!r} cut")
        if c["textX"] < d["x"] or c["textR"] > d["r"]:
            bad.append(f"title {c['label']!r} outside the list")
    drawn = sorted(cells, key=lambda c: c["textX"])
    for a, b in zip(drawn, drawn[1:]):
        if a["textR"] > b["textX"]:
            bad.append(f"{a['label']!r} runs into {b['label']!r}")
    # the columns whose value the row shows as it is in the track
    for c in cells:
        if c["key"] in ("title", "artist", "album"):
            want = d["track"][c["key"]]
            xs = [t["x"] for t in d["texts"] if t["text"] == want]
            if xs and min(abs(x - c["textX"]) for x in xs) > 2:
                bad.append(f"{c['label']!r} at {c['textX']}, its column at {xs}")
        if c["key"] == "duration":
            rs = [t["r"] for t in d["texts"] if re.fullmatch(r"\d+:\d\d", t["text"])]
            if not rs or abs(rs[-1] - c["textR"]) > 2:
                bad.append(f"Length ends at {c['textR']}, the lengths at {rs}")
print("; ".join(bad))
