# Translations

Same pipeline as Dux Shell and Dux Files: strings are wrapped in `I18n.tr(term, context)` in QML, extracted to a POEditor-compatible `en.json`, and translated exports go into `poexports/` as `<locale>.json` files. Only languages somebody has read are shipped.

## Adding strings

```qml
text: I18n.tr("New playlist", "action and dialog that create a playlist")
```

- The second argument tells translators where and how the term is used. A term is translated once, whatever its contexts, so reuse an existing term with the same context where it reads right (search `en.json`).
- Placeholders use `%1`/`%2` with `.arg()`; never build a sentence from pieces. Counts get a "1 …" term and a "%1 …" term (`Common/Phrases.qml` has the common ones).
- Strings under `DCommon/` belong to dux-qml-common.

## Extracting

```sh
make i18n-extract
```

Regenerates `en.json` (the POEditor source) and `template.json` (an empty template). Run it after adding or changing strings; never edit them by hand.

## Importing a translation

```sh
make i18n-import LANG=de FILE=export.json
make i18n-status
```

The import takes a POEditor key-value export (`{term: {term: text}}` or `{term: text}`; `FILE` may name several parts) and replaces `poexports/de.json` with it. Nobody edits that file by hand. To add to it, pass it along with the new part: `FILE="quickshell/translations/poexports/de.json new.json"`.

It refuses the whole file on a changed `%1` placeholder, control characters, markup, a text far longer than the English one, a lost leading or trailing space, or a term translated twice in two ways. Terms the app no longer has are dropped and listed. An empty text counts as missing and shows in English.

`make i18n-status` lists what is missing per language. `make lint` fails on a broken file, not on missing texts.

## German

Neutral address, as in English: neither "du" nor "Sie". Buttons are verbs in the infinitive, labels are nouns or short phrases, quotes are „…“. Where dux-qml-common has a term, it is used.

| English | German |
|---|---|
| queue | Warteschlange |
| playlist | Playlist |
| library (the page with all music) | Mediathek |
| source (folders, a server, YouTube Music) | Quelle |
| track, song | Titel |
| album, artist | Album, Künstler |
| favorite | Favorit |
| download | herunterladen, Download |
| to play | abspielen, Wiedergabe |
| shuffle, repeat | Zufallswiedergabe, Wiederholen |
| sign in, sign out | anmelden, abmelden |
| settings | Einstellungen |
| lyrics | Liedtext |
| now playing | Wiedergabeansicht |
| shelf (row on a page) | Reihe |
| scrobble | scrobbeln |
| default | Vorgabe |
| icon | Icon |
