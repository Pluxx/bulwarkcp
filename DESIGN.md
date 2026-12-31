# Design

A calm tool for people who look after a server: quiet surfaces, clear sizes, and colour only where something needs attention.
Tokens and component classes live in `web/src/app.css`, components in `web/src/lib/ui`. BulwarkCP started in the look of LDB; since
December 2026 it has its own.

## Rules

1. **One accent, and colour means something.** The dark red of the logo (`mark`) is for signs, bars, charts and what is chosen. Amber, green and the brighter `danger` red only show a state,
   always with a sign or word.
   Buttons and links are near-black (near-white in the dark theme); no button is filled with the accent.
2. **Three levels:** page (`bg`), sheet (`.card`: white, thin edge, radius 5, soft shadow), control (radius 4; bars 2). A sheet that is a link lifts under the pointer;
   what floats has a strong shadow.
3. **Size gives order:** page title 22, numbers 30 (24 in charts), section title 15, text 13 to 14, notes 12. No capitals, no extra label above headings.
4. **WCAG 2.2 AA in both themes.** Text at least 4.5:1 on every surface it can sit on, edges of fields and chart colours at least 3:1.
   Targets are at least 24px, with a finger (`pointer: coarse`) 40 to 44px. Usable at 360px and with the keyboard alone.
5. **Never colour alone.** States also have a word and a sign. Links in text are underlined.
6. **One focus ring:** 2px solid in the text colour (`--o-focus`), offset 2px, inside where the surroundings clip.
7. **Sizes:** 14px is the base, 13px dense lists and tables, `text-xs` (12.5px) the smallest text; only counters on icons are smaller.
   **Fonts:** Noto Sans for the interface, Noto Sans Mono for paths, identifiers, logs and code: variable fonts from the own server, cut down by
   `bin/fonts` (44 kB for English). Cyrillic, extended Latin and Arabic load only when a page shows them; Japanese, Korean and Chinese (69 to 216 kB)
   only in that language and only with the characters of the translation, so run `bin/fonts` after changing one (a test tells).
   The terminal of a site loads JetBrains Mono (41 kB) when it is opened, for the lines and blocks that programs draw with.
8. **Nothing the CSP blocks:** no inline style or script, no `data:` image, no request to another host.

## Colour

| Token | Light | Dark | Use |
|---|---|---|---|
| `bg` | `#eff1f4` | `#0e1013` | page behind the sheets; the sidebar is always dark |
| `surface` | `#ffffff` | `#181b20` | sheets, inputs, dialogs, top bar |
| `surface-2`, `surface-3` | `#f6f7f9`, `#eaecef` | `#1e2127`, `#292d35` | headers, hover, current item |
| `border` | `#e0e3e8` | `#2c3038` | edges of sheets, rules (decorative) |
| `border-strong` | `#7d8592` | `#7f8896` | edges of fields, 3:1 or more |
| `fg`, `muted`, `subtle` | `#14171c`, `#474e5a`, `#59616e` | `#eceef1`, `#b6bcc6`, `#9da5b1` | text, all readable |
| `accent-fill` | `#1b1f27` | `#eceef1` | filled: primary button, checked box |
| `mark`, `mark-light`, `mark-soft` | `#b3203a`, `#d4607a`, `#f8ebee` | `#f0627a`, `#f7b6c1`, `#3a1f27` | the accent, its lighter second tone and its ground (`.chip`) |
| `--o-bar`, `--o-bar-high` | `#b3203a`, `#8a4600` | `#c2334c`, `#9a5a10` | usage bars, with white text on them |
| `brand` | `#b3203a` | `#b3203a` | logo |
| `danger`, `warning`, `success`, `info` | `#c1121f`, `#8a4600`, `#17692f`, `#3f4856` | `#ff9a9a`, `#f2b65c`, `#86d98f`, `#b9c3d1` | states; each has a `-soft` tint as surface |
| `--mon-1` to `--mon-4` | `#b3203a`, `#d4607a`, `#12855a`, `#a86f00` | `#f0627a`, `#f7b6c1`, `#35b888`, `#dba22e` | chart lines, always in this order |

**Logo:** `ui/Logo.svelte` (and `web/static/favicon.svg`, the same drawing): a B with two blocks in its openings. LDB has the same square in dark blue.
Use it at 28 or 56 px, never mirrored.

**Icons:** outlines from Tabler, 16 px, line 1.75, listed in `web/scripts/icons.txt` (then `pnpm gen`). One sign per meaning: `restart` is not `refresh`, `updates` is not
`download`. Brand marks only for the product itself. What Tabler lacks (hard drive, memory) is drawn in `web/scripts/icons` on the same 24 px grid. Rows of ten or more tabs have none.

## Words

One word per thing, in every text of the interface:

| Word | Means | Not |
|---|---|---|
| Certificate | what makes HTTPS work: "No certificate", "Certificate: valid" | SSL, TLS |
| Site name | short name of a site, also its folder and user on the server | system name |
| Variables | of a site or stack | environment, env |
| Stack | one running Docker app with its containers | Docker stack, project |
| Task | what an agent should do: a card of the board, or a planned one | card, ticket |
| Module | a script that an owner adds and that gives stacks a page (the LLM Module is a package) | plugin, extension |
| App | what the catalogue offers, and a site that runs its own server | |
| Notification channel | where alerts are sent; "channel" once that is clear | notifications |
| Alert, job | what needs attention; work in the background | warning, task |
| Admin | the role | administrator |
| Access data | host, port, name, user and password of a database | sign-in |

## Languages

English is in the code: `messages('namespace', { key: 'Text' })`, "one|{count} others" where something is counted. The other languages are in
`web/src/lib/i18n/locales/<language>.json` and only the chosen one is loaded. The API speaks English; `task gen` collects its sentences from
the Go code into `sentences.json`, and `sentences.ts` translates them in the browser.

- Tone: professional, clean, short, informative. Formal address, but neutral wording first. One word per thing, also in a translation.
- After changing a text run `node scripts/texts.mjs` in `web/`: it lists what each language lacks. A unit test fails until all are complete.
  When the meaning of a text changes, give it a new key, so that the old translation can't stay.
- Leave room: German and Russian are up to 40 % longer. Never put sentences together from pieces.
- Log output, commands and names stay as they are. Alerts by email and chat are in English.

## Components

- **Buttons:** white with a thin edge; one filled `btn-primary` per area; `btn-danger` is outlined; `btn-ghost` for toolbars.
- **Alerts** (`AlertItem.svelte`): a row with its sign on a tinted ground (`.chip`) and a word for screen readers. In the menu at the top, a tinted box with only title and time.
- **States** (`State.svelte`): sign and word; tinted only when it needs attention. An unknown state shows as neutral text, never as success.
- **Subtabs:** a page with several parts of its own (`SubTabs`) shows one at a time and keeps the open one in the address (`?tab=`). A field with an
  error opens its part. Not for parts that people compare.
- **Tables:** thin rules, quiet header, room between the rows. Less important columns leave first on narrow screens (`from`).
- **Usage** (`UsageBar.svelte`): how much of a limit is in use, with the percentage in the bar; from 90 % in the warning colour. As an estimate (`tone`, memory of Docker apps) it is green, yellow from 60 % and orange from 90 %, always with the word next to it. The thin `.meter` is for progress.
- **Charts:** one unit per chart, at most 4 lines, more become highest, average and lowest. Labels sit at the line ends, there
  is no legend. The dashed amber line is the warning level. Every chart can be shown as a table.
- **Slow work** is a job; the page stays usable. A toast says that it runs and how it ended, and links to the log. The jobs panel
  opens by itself only for long work whose log matters (`startJob(…, { log: true })`). A failure stays until closed and marks the
  Jobs button. **Destructive work** opens a dialog that names the
  object and the effect; what cannot be undone asks to type the name.
- **Changes that can lock people out** (firewall, SSH) run on trial (`lib/trial.svelte.ts`, `Countdown.svelte`): the dialog says what happens and for whom, then a
  countdown runs with one button to keep the change. Nothing done means the old settings return. A reload doesn't end the trial.
- **Features that are off** are not shown at all: no greyed-out navigation, no advertising. Only their switch explains them. The two exceptions are Terminal and the attack map, which people who can switch them on always see.
- **Board** (`features/coding/board`): columns are sections with a count and a sentence when they are empty, below each other on a phone with a link to what waits. A card opens a dialog
  and moves only by its buttons. Text of somebody else stands in full, as plain text, below a warning that says so, before anything can start with it.
- **Sidebar:** its switch sits at the top left and stays there; below the name is the version. Narrow shows only icons, at the same height as before.
- **Tooltips:** never the `title` of HTML, which comes late and not for the keyboard. Icon buttons with an `aria-label` have one by themselves; elsewhere spread `tip(text)`
  from `ui/tip.ts`, or set `data-tip` when it only repeats a text that may be cut off. Nothing important may be found in a tooltip alone: touch has none.
- **Motion:** soft and slow enough to be seen, only for a change of state, and off with "reduce motion" of the system (only the theme still fades) or
  "Animations" in the account menu, which wins. Curves are in `app.css` (`--o-ease`, `--o-spring`, `--o-fade`): colours fade in 350 ms, moves take 600 ms
  and may overshoot a little, closing takes 280 ms. They start gently: a curve that is half over in the first frames looks like none.
  - Parts of a page rise one after the other (`.view`, `.stagger`). What comes or goes in a list makes and closes its room (`fold`).
  - Numbers change at once. Charts glide on to new values, and a ring at the end of the line marks the arrival (`uplot.ts`).
  - What is chosen is marked by one marker that glides (`.segmented`, `.tabs`, `.nav-list`). A new theme spreads as a circle from its button.
  - Nothing waits for motion: focus and clicks work at once. Animate `translate`, `scale`, `opacity` and `clip-path`; nothing runs while nothing changes.
  - No blur or glow, and a gradient only under the first line of a chart.

`web/tests/e2e` checks contrast, names, targets and reflow on every finished screen.

- **Pages of modules** (`features/modules`) are drawn from blocks of text by somebody else: plain text, https links that say they leave the panel, no filled buttons in
  rows, and a line that says where the page comes from. On a phone the other columns of a row stand below its name.
  A list of more than ten can be searched and shows 50 rows at a time (`step` of `Table`, for rows of different heights).
- **Before and after** (`history/Values.svelte`): old value quiet, new one strong, in the words of the form; long texts and lists as the lines that differ.
- **Times that a person picks** are in the time zone of the browser, and the server's is shown beside it when it differs. `ZoneField` picks a time zone, `AmountField` a number with its unit.

## Phones and tablets
- Touch sizes and the 16px text of fields (iOS zooms into smaller ones) come from `app.css`; don't set heights that undo them.
- A table column with `from` moves into the details of its row, which the arrow at the end opens. Name and state always stay columns.
  `folds={false}` where a row already opens all its data.
- Tabs that don't fit are also in a menu at their end. Dialogs are sheets at the bottom, side panels take the full width.
- Nothing depends on hovering or on a key that a phone lacks: the terminal has its own row of keys.

## Scrolling
The bar of the page is always visible, also on short pages, so that nothing jumps sideways. Lists inside a page show theirs only when they need it.
