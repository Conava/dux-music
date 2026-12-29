#!/usr/bin/env python3
import unittest

import qml_words


class ReservedWordTest(unittest.TestCase):
    def test_identifiers_are_found(self):
        for source, word in (
            ("const long = 1;", "long"),
            ("let a = 1, short = 2;", "short"),
            ("var int = 1;", "int"),
            ("function native() {}", "native"),
            ("final property string d", "final"),
            ("function f(a, byte) {}", "byte"),
            ("list.filter(final => final)", "final"),
            ("Shortcut {\n    id: native\n}", "native"),
            ("Item {\n    id: int\n}", "int"),
            ("text: native.nativeText", "native"),
            ("width: long ? 1 : 2", "long"),
            ("x: a ? long : b", "long"),
            ("f(...char)", "char"),
            ("property int package", "package"),
            ("function f(a: int, long: int) {}", "long"),
            ("signal moved(int from, native: string)", "native"),
            ("text: `${private}`", "private"),
            ('a: "x" // y\nb: /"/.test(s) ? goto : 1', "goto"),
        ):
            with self.subTest(source):
                self.assertIn(word, [found for _, found in qml_words.find(source)])

    def test_valid_qml_passes(self):
        for source in (
            "property int a: 1\nreadonly property double b\nproperty list<int> c",
            "function f(a: int, b: double): int {}",
            "signal moved(int from, double to)",
            "x: foo.long + bar?.short + Locale.ShortFormat",
            'y: ({ long: 1, "short": 2, native: 3 })',
            "f({a: 1, long: 2}, [{native: 3}])",
            "t: `${a}${({b: 1, long: 2}).b}`",
            "// const long = 1\n/* native */\nz: 'int native' + \"long\"",
            "w: `long ${a} short`",
            "v: s.replace(/long|[/]native/g, '')",
            "u: width / 2 // long\nt: (a) / b // native",
        ):
            with self.subTest(source):
                self.assertEqual(qml_words.find(source), [])

    def test_line_numbers(self):
        self.assertEqual(qml_words.find("/* a\nb */\ns: `\n`\nconst long = 1"), [(5, "long")])


if __name__ == "__main__":
    unittest.main()
