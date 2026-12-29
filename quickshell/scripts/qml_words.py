#!/usr/bin/env python3
"""Fails on a Java-style reserved word used as an identifier in a .qml file.

Qt 6.8 to 6.10 reject these, so the UI doesn't load there, while the qmllint of newer Qt accepts most of them.
.js files are parsed as JavaScript, where they are fine.
"""
import re
import sys
from pathlib import Path

WORDS = frozenset("abstract boolean byte char double final float goto int long native short synchronized throws "
                  "transient volatile implements interface package private protected public".split())
# the words that also name a QML type
TYPES = {"int", "double"}

TOKEN = re.compile(r"""
    (?P<skip> \s+ | //[^\n]* | /\*.*?\*/ )
  | (?P<string> "(?:\\.|[^"\\\n])*" | '(?:\\.|[^'\\\n])*' )
  | (?P<name> [A-Za-z_$][\w$]* )
  | (?P<number> \d[\w.]* )
  | (?P<punct> \.\.\. | \?\.(?!\d) | => | . )
""", re.S | re.X)
# only tried where a value can start, elsewhere a slash divides
REGEX = re.compile(r"/(?![/*])(?:\\.|\[(?:\\.|[^\]\\\n])*\]|[^/\\\[\n])+/\w*")
TEMPLATE = re.compile(r"(?:\\.|\$(?!\{)|[^`\\$])*(`|\$\{)?", re.S)


def tokens(source):
    """(line, kind, text) of the code, without comments and the text of strings."""
    out, braces, pos, line = [], [], 0, 1
    while pos < len(source):
        char = source[pos]
        previous = out[-1] if out else (0, "punct", "")
        value_next = previous[2] == "return" or (previous[1] == "punct" and previous[2] not in (")", "]", "}"))
        if char == "`" or (char == "}" and braces and braces[-1] == 0):
            if char == "}":
                braces.pop()
                out.append((line, "punct", ")"))
            match = TEMPLATE.match(source, pos + 1)
            if match[1] == "${":
                braces.append(0)
                out.append((line, "punct", "("))
            else:
                out.append((line, "string", "`"))
        elif char == "/" and value_next and (match := REGEX.match(source, pos)):
            out.append((line, "string", match[0]))
        else:
            match = TOKEN.match(source, pos)
            if braces:
                braces[-1] += {"{": 1, "}": -1}.get(char, 0)
            if match.lastgroup != "skip":
                out.append((line, match.lastgroup, match[0]))
        line += source.count("\n", pos, match.end())
        pos = match.end()
    return out


def find(source):
    """(line, word) of every reserved word used as an identifier."""
    code = [(0, "punct", "")] * 2 + tokens(source) + [(0, "punct", "")]
    found, opened = [], []
    for i in range(2, len(code) - 1):
        line, kind, word = code[i]
        if kind == "punct" and word in ("(", "[", "{"):
            opened.append(word)
        elif kind == "punct" and word in (")", "]", "}") and opened:
            opened.pop()
        if kind != "name" or word not in WORDS:
            continue
        before, previous, following = code[i - 2][2], code[i - 1][2], code[i + 1]
        member = previous in (".", "?.")
        # in parentheses a name before ':' is a typed parameter
        key = following[2] == ":" and previous in ("", "{", ",", ";") and opened[-1:] != ["("]
        typed = word in TYPES and previous not in ("const", "let", "var", "function") and (
            previous in ("property", "<") or (previous == ":" and before != "id") or following[1] == "name")
        if not (member or key or typed):
            found.append((line, word))
    return found


def main():
    root = Path(__file__).resolve().parent.parent
    # rglob doesn't follow the DCommon symlink, so the submodule is left out
    bad = [f"{path.relative_to(root.parent)}:{line}: '{word}' is a reserved word before Qt 6.12; rename it"
           for path in sorted(root.rglob("*.qml"))
           for line, word in find(path.read_text(encoding="utf-8"))]
    print("\n".join(bad), end="\n" if bad else "")
    return 1 if bad else 0


if __name__ == "__main__":
    sys.exit(main())
