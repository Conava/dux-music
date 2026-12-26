#!/usr/bin/env python3
import json
import tempfile
import unittest
from pathlib import Path

import i18n

TERMS = ["Back", "%1 of %2", " GB", "Save"]
GOOD = {"Back": "Zurück", "%1 of %2": "%1 von %2", " GB": " GB", "Save": "Speichern"}


class ImportTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.dir = Path(temp.name)
        (self.dir / "poexports").mkdir()
        source = [{"term": term, "context": term} for term in TERMS]
        (self.dir / "en.json").write_text(json.dumps(source), encoding="utf-8")
        self.target = self.dir / "poexports" / "de.json"

    def export(self, *texts):
        paths = []
        for index, text in enumerate(texts):
            path = self.dir / f"export{index}.json"
            path.write_text(text if isinstance(text, str) else json.dumps(text), encoding="utf-8")
            paths.append(path)
        return paths

    def written(self):
        return json.loads(self.target.read_text(encoding="utf-8"))

    def test_good_files_are_written_in_term_order(self):
        shapes = {
            "flat": [GOOD],
            "context and term": [{term: {term: text} for term, text in GOOD.items()}],
            "in parts": [{"Back": "Zurück", " GB": " GB"}, {"Save": "Speichern", "%1 of %2": "%1 von %2"}],
        }
        for name, parts in shapes.items():
            with self.subTest(name):
                stale = i18n.import_export(self.dir, "de", self.export(*parts))
                self.assertEqual(stale, [])
                self.assertEqual(list(self.written()), sorted(TERMS))
                self.assertEqual(self.written()["Back"], {"Back": "Zurück"})

    def test_bad_texts_are_refused_and_nothing_is_written(self):
        cases = {
            "missing placeholder": ({"%1 of %2": "%1 von"}, "placeholder"),
            "extra placeholder": ({"Back": "Zurück %1"}, "placeholder"),
            "markup": ({"Back": "<b>Zurück</b>"}, "markup"),
            "entity": ({"Back": "Zur&uuml;ck"}, "markup"),
            "control character": ({"Back": "Zur\u0007ück"}, "control character"),
            "bidi override": ({"Back": "\u202eZurück"}, "control character"),
            "too long": ({"Back": "Zurück " * 20}, "too long"),
            "lost leading space": ({" GB": "GB"}, "space"),
            "not a text": ({"Back": 7}, "not a text"),
            "doubled term": ('{"Back": "Zurück", "Back": "Retour"}', "twice"),
            "doubled across contexts": ({"a": {"Back": "Zurück"}, "b": {"Back": "Retour"}}, "twice"),
            "not JSON": ("{", "JSON"),
            "a list": ("[]", "object"),
        }
        for name, (export, problem) in cases.items():
            with self.subTest(name):
                with self.assertRaisesRegex(i18n.Invalid, problem):
                    i18n.import_export(self.dir, "de", self.export(export))
                self.assertFalse(self.target.exists())

    def test_unknown_and_stale_terms_are_dropped_and_listed(self):
        stale = i18n.import_export(self.dir, "de", self.export({**GOOD, "Removed last week": "Alt", "Never was": "Nie"}))
        self.assertEqual(stale, ["Never was", "Removed last week"])
        self.assertEqual(set(self.written()), set(TERMS))

    def test_an_empty_text_counts_as_missing(self):
        i18n.import_export(self.dir, "de", self.export({**GOOD, "Save": ""}))
        self.assertNotIn("Save", self.written())
        self.assertEqual(i18n.missing(self.dir, "de"), ["Save"])

    def test_language_must_be_a_locale_code(self):
        for language in ["", "en", "../de", "de_DE.UTF-8", "German"]:
            with self.subTest(language), self.assertRaises(i18n.Invalid):
                i18n.import_export(self.dir, language, self.export(GOOD))

    def test_lint_fails_on_a_broken_file_and_not_on_missing_or_stale_texts(self):
        def put(data, text=None):
            self.target.write_text(text if text is not None else i18n.dump(data), encoding="utf-8")
            return i18n.problems(self.dir, "de")

        self.assertEqual(put({"Back": "Zurück", "Gone": "Weg"}), [])
        self.assertTrue(put({"%1 of %2": "von"}))
        self.assertTrue(put({}, "{"))
        self.assertTrue(put({}, '{"Save": {"Save": "Speichern"}, "Back": {"Back": "Zurück"}}'), "unsorted")


class ShippedTest(unittest.TestCase):
    """The catalogs of this checkout."""

    root = Path(__file__).resolve().parent.parent / "translations"

    def test_every_catalog_passes_its_own_checks(self):
        for language in i18n.languages(self.root):
            with self.subTest(language):
                self.assertEqual(i18n.problems(self.root, language), [])


if __name__ == "__main__":
    unittest.main()
