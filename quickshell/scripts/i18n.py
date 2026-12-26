#!/usr/bin/env python3
"""Checks translation files and writes quickshell/translations/poexports/<locale>.json.

A file to import is a POEditor key-value export, {context: {term: text}} or {term: text}.
"""
import argparse
import json
import re
import sys
import unicodedata
from collections import Counter
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent / "translations"
MAX_BYTES = 5 * 1024 * 1024
LANGUAGE = re.compile(r"[a-z]{2,3}(_[A-Z]{2})?")
PLACEHOLDER = re.compile(r"%(?:\d+|n)")
MARKUP = re.compile(r"<\s*[/!]?\s*[A-Za-z][^<>]*>|&(?:#\d+|#x[0-9a-fA-F]+|[A-Za-z]+);")
# other format characters (joiners, direction marks) belong to some scripts
BIDI_CONTROLS = set("\u202a\u202b\u202c\u202d\u202e\u2066\u2067\u2068\u2069")


class Invalid(Exception):
    pass


def source_terms(root):
    return {entry["term"] for entry in json.loads((root / "en.json").read_text(encoding="utf-8"))}


def languages(root):
    return sorted(path.stem for path in (root / "poexports").glob("*.json"))


def read_json(path):
    def no_repeats(pairs):
        repeated = [key for key, count in Counter(key for key, _ in pairs).items() if count > 1]
        if repeated:
            raise Invalid(f"{path.name}: {repeated[0]!r} is in the file twice")
        return dict(pairs)

    try:
        if path.stat().st_size > MAX_BYTES:
            raise Invalid(f"{path.name}: larger than {MAX_BYTES} bytes")
        data = json.loads(path.read_text(encoding="utf-8-sig"), object_pairs_hook=no_repeats)
    except OSError as error:
        raise Invalid(f"{path.name}: {error.strerror}") from error
    except (UnicodeDecodeError, json.JSONDecodeError) as error:
        raise Invalid(f"{path.name}: not UTF-8 JSON ({error})") from error
    if not isinstance(data, dict):
        raise Invalid(f"{path.name}: the file must hold an object")
    return data


def read_texts(paths):
    """Joins the files into {term: text}."""
    texts = {}
    for path in paths:
        for key, value in read_json(path).items():
            entries = value.items() if isinstance(value, dict) else [(key, value)]
            for term, text in entries:
                if term in texts and texts[term] != text:
                    raise Invalid(f"{term!r} is translated twice, differently")
                texts[term] = text
    return texts


def problem(term, text):
    if not isinstance(text, str):
        return "not a text"
    if Counter(PLACEHOLDER.findall(text)) != Counter(PLACEHOLDER.findall(term)):
        return "placeholder differs"
    for char in text:
        if char not in term and (unicodedata.category(char) == "Cc" or char in BIDI_CONTROLS):
            return "control character"
    if MARKUP.search(text) and not MARKUP.search(term):
        return "markup"
    if len(text) > 3 * len(term) + 20:
        return "too long"
    if (term[:1].isspace(), term[-1:].isspace()) != (text[:1].isspace(), text[-1:].isspace()):
        return "space at the start or end differs"
    return ""


def checked(texts, terms):
    """Returns the texts to keep and the terms the app no longer has. Empty texts are missing ones."""
    kept, stale, bad = {}, [], []
    for term, text in texts.items():
        if term not in terms:
            stale.append(term)
            continue
        if text == "":
            continue
        found = problem(term, text)
        if found:
            bad.append(f"{term!r}: {found}")
            continue
        kept[term] = text
    if bad:
        raise Invalid("\n".join(bad))
    return kept, sorted(stale)


def dump(texts):
    nested = {term: value if isinstance(value, dict) else {term: value} for term, value in sorted(texts.items())}
    return json.dumps(nested, indent=2, ensure_ascii=False) + "\n"


def target(root, language):
    if language == "en" or not LANGUAGE.fullmatch(language):
        raise Invalid(f"{language!r} is not a language to translate into (de, pt_BR)")
    return root / "poexports" / f"{language}.json"


def import_export(root, language, paths):
    path = target(root, language)
    kept, stale = checked(read_texts(paths), source_terms(root))
    path.parent.mkdir(exist_ok=True)
    path.write_text(dump(kept), encoding="utf-8")
    return stale


def problems(root, language):
    """What is broken in a written catalog. Missing and stale texts are not broken: English shows."""
    try:
        path = target(root, language)
        texts = read_texts([path])
        terms = source_terms(root)
        checked(texts, terms)
        if path.read_text(encoding="utf-8") != dump(texts):
            return [f"{path.name}: not as written by make i18n-import"]
    except Invalid as error:
        return [f"{language}: {line}" for line in str(error).splitlines()]
    return []


def missing(root, language):
    texts = read_texts([target(root, language)])
    return sorted(term for term in source_terms(root) if not texts.get(term))


def main():
    parser = argparse.ArgumentParser(description="Import and check translations.")
    commands = parser.add_subparsers(dest="command", required=True)
    add = commands.add_parser("import", help="write poexports/<language>.json from export files")
    add.add_argument("language")
    add.add_argument("files", nargs="+", type=Path)
    commands.add_parser("status", help="list the missing texts per language")
    commands.add_parser("check", help="fail on a broken catalog")
    args = parser.parse_args()

    if args.command == "import":
        try:
            stale = import_export(ROOT, args.language, args.files)
            count = len(missing(ROOT, args.language))
        except Invalid as error:
            sys.exit(f"Nothing imported:\n{error}")
        for term in stale:
            print(f"Dropped, not a text of the app: {term!r}")
        print(f"Imported {args.language}: {len(source_terms(ROOT)) - count} texts, {count} missing")
        return

    failed = False
    for language in languages(ROOT):
        found = problems(ROOT, language)
        failed = failed or bool(found)
        for line in found:
            print(line)
        if args.command == "status" and not found:
            absent = missing(ROOT, language)
            stale = sorted(set(read_texts([target(ROOT, language)])) - source_terms(ROOT))
            print(f"{language}: {len(absent)} missing, {len(stale)} stale")
            for term in absent:
                print(f"  missing {term!r}")
            for term in stale:
                print(f"  stale   {term!r}")
    if failed:
        sys.exit(1)


if __name__ == "__main__":
    main()
