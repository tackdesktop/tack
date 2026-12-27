# Translating Tack

The interface speaks English and Brazilian Portuguese. Each other language is one file: `internal/i18n/locales/<language>.json`, from the English text to its translation.

## Add a language

1. Copy `internal/i18n/locales/pt-BR.json` to the new language's code (`es-LA.json`, `fr-FR.json`; the codes are in `internal/i18n/locales.go`) and translate the values. The keys stay in English, exactly as they are.
2. Run `go test ./internal/i18n`. It says what is missing and what doesn't have the same arguments.
3. Look at it: `TACK_SITE_SHOTS=/tmp/shots TACK_SITE_LANG=es-LA go test ./internal/ui -run TestTackSiteShots` takes pictures with made-up data, and lists in `missing.json` the texts it couldn't translate.

Write your own translation. Slack's belongs to Slack: please don't copy it.

## How to write

- `{name}` is replaced by the app: keep it, wherever the language wants it. Tags (`<b>`, `<link>`) stay too.
- `{count, plural, one {…} other {…}}`: translate what is inside the inner braces, and use the cases your language has.
- Keep the final punctuation, and spaces at the ends.
- "Slack" and "Clack" stay as they are: the app puts its own name there.
- A menu's row is short. A button is a verb.

## A new text in the code

Texts are written in English and pass through `i18n`: `i18n.NS("prefs").T("Hello, {name}", "name", n)`, or `i18n.L("Hello")` for one without arguments. The test fails until every language that comes with the app has it.

Texts of the Teams bridge (`internal/teams`) are written in Portuguese and translated in `internal/teams/english.go`.
