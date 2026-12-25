# 015: Languages of the panel

**Decision.** English stays in the code. Nine translations are plain JSON files in `web/src/lib/i18n/locales/`, one for each language. The
browser loads only the chosen one (about 65 kB, once), English loads nothing. The person chooses in the top bar or before signing in; without
a choice the panel is English, whatever the browser prefers. The choice is kept in the browser (`bcp.language`), like the theme.

**Packs are optional.** A new server offers only English. An owner switches others on during the setup (`bulwarkcp setup`, `--languages=de,fr`) or
under Settings, Languages; a pack that is off doesn't exist for a browser. All nine stay in the program, but only as gzip: 0.8 MB instead of 4.3 MB.

**Sentences of the server.** The API speaks English, for the CLI, agents and logs as well. `tools/textgen` reads its sentences from the Go
code, with `{0}` for each value, and the browser looks them up (`sentences.ts`). So the server needs no memory for languages and no
setting per user. Only fields that hold sentences of the server are looked at, never names, files or other content.

**Not translated:** output of commands and logs, the setup in the terminal, and alerts by email or chat.

**Rejected:** a package for each language: it saves less than 100 kB each and makes the update of the panel and its way back depend on
more parts. Paraglide: `messages()` existed already, is typed, and needs no build step. Translating in Go: every
request, job and stored alert would need to know its reader.

**Checks.** A unit test fails when a language lacks a text, has other placeholders or a wrong number of plural forms. Browser tests open the
main pages of every language at 360 px. The translations were made by an AI model with a fixed glossary; native speakers should read them.
