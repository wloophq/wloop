wloop is a work loop for the reviews and pull requests that reach you, with agents doing the rounds. Its interface exists to answer one question at a glance, **what waits on me, and for how long**, and to let you act on it in one step. Everything below serves that question: color says *whom* something waits on, mono figures say *how long*, and the detail panel says *why* and *what to do*.

The interface runs on four surfaces that share one vocabulary: the web cockpit (`wloop open`), the terminal client (`wloop tui`), the macOS menu bar with its notifications, and the documentation site. The cockpit is the reference; the others borrow its words, its states and, where they have color, its hues.

## Principles

1. **Waits-on is the primary signal.** Every unit carries one waiter: `me`, `author`, `reviewer`, `loop` or `nobody`. Show it as a strip on the leading edge and as the `who` word. Never reuse those five hues for anything else.
2. **Time is the second signal.** Ages are mono (`age`), right where the eye lands after the strip. Past the stalled threshold an age turns `late` on `late-bg`; nothing else in a row uses that pair except medium risk.
3. **The daemon decides, the client renders.** Actions, their labels and their order come from the daemon. A surface never invents an action or reorders the recommended one away from first.
4. **Dense, calm, legible.** 13px body, hairline rules, no shadows, no gradients. Density comes from tight spacing on the 2/4/6/8 steps, never from smaller text than `flag`.
5. **Prose is sans, identifiers are mono.** Titles, agent questions and drafts read in `body`. Refs, ages, counts, timestamps, commands and event data are `code`.
6. **One channel per layer.** On a task row, shape is the category of the task's state (the state glyph), words are the ask, and a neutral label is the source (the source chip). Color stays with waits-on and time.
7. **Open by construction.** Plugins, intents and workflows come and go: the profile overrides and adds intents and workflows, and new plugins bring new kinds of units. The interface defines frames and slots and fills them from the catalog; it never names a provider or an intent, and a plugin gets a mark, never a color.

## Content fundamentals

- **Voice.** Plain, short, declarative English. Say what happened and what will happen: "Automatic rounds paused", "A new version is running.", "Round in 60 s".
- **Casing.** Sentence case everywhere: views ("Next actions", "My PRs", "In the loop"), buttons ("Run now", "Copy review request"), headings. Overlines are the only uppercase, set by the `overline` style, not typed.
- **Buttons are verbs**, one or two words: Review, Address, Nudge, Pause, Mute, Skip, Continue, Dismiss, Apply, Reload. A longer button names its object: "Copy list", "Send answer".
- **Tooltips explain consequences** in a full sentence: "The agent goes on with the turn without an answer", "Close the question; the pull request goes back to whoever it waits on".
- **Person.** "You" and "me" are the user ("Needs you", "waits for you", `author:@me`). The agent is "the agent"; the background service is "the loop" or "the daemon", never "we".
- **Numbers.** Ages as compact units, largest two: `10d 13h`, `2h 56m`, `3h 18m`. Counts bare and right-aligned in `muted` mono. "6 of 9" for a filtered total.
- **No emoji.** States use words and the waiter hues. The only glyphs are functional (see Iconography).
- **Empty states** say what would appear and why it is empty, in one `muted` line.

## Visual foundations

### Color

- **Neutral.** The grays are neutral, without a hue; the one accent is `me`, and the five waiter hues are the only other color.
- **Surfaces.** `bg` is the page; `panel` raises the rail, toolbar, detail panel, tiles and buttons; `raise` sets inset cards on `panel` (the open gate, option cards, drafts, runs, the composer); `code-bg` grounds code in agent prose. Hover with `hover`; select or press with `sel`. A row you own sits on `mine-bg`.
- **Text.** `ink` for primary, `muted` for secondary (reasons, labels), `faint` for tertiary (refs, counts, key hints, timestamps). All three hold 4.5:1 on every surface in both themes (a test in `internal/web/contrast_test.go` enforces it), so `faint` stays readable where it carries a date.
- **Borders.** `rule` for hairlines between things, `rule-strong` for the borders of controls (buttons, chips, inputs, option cards, key hints).
- **Waiters.** Strip and dot use the mark tokens (`me`, `author`, `reviewer`, `loop`, `none`); words use their `-text` twins. `none` is deliberately faint; the word carries it.
- **Accent.** `me` doubles as the app accent: primary button fill (text `on-me`), focus ring, current-view bar, selected row tint (`me` at 14% over `panel`). Because of that, keep at most one primary button per region: on a gate card, its first intent; in the composer, Send.
- **Signals.** `late` on `late-bg` for time and medium risk; `err` on `err-bg` for failures and high risk; `loop-text` for good. Never signal by hue alone: each carries a word (late age, "risk high", "blocked").
- **Highlight.** `mark` behind `ink` for search matches only.

### Type

Geist for interface and prose (`sans`), Geist Mono for figures and identifiers (`mono`), with tabular figures on code, key hints, counts and dates. Both are variable woff2 files under the SIL Open Font License 1.1, self-hosted in `internal/web/static/fonts/` with their licence; `design/assets/fonts/SOURCE` records the release and checksums. The CSP allows fonts from the cockpit only (`font-src 'self'`), and the system stacks stay as fallback. Use the scale as defined: `heading` 16, `list-heading` 15, `body` and `row-title` 13, `meta` and `code` and `age` 12, `overline` and `pill` 11, `flag` 10. `kpi` 20 and `age-lg` 18 are the only large figures.

### Spacing and layout

- Steps: `space-2`, `space-4`, `space-6`, `space-8`, `space-10`, `space-12`, `space-16`, `space-24`. The page gutter is `space-16`.
- Three columns: rail (`rail-width`), list, detail (`detail-width`, resizable). Below `breakpoint-narrow` the rail wraps into a tab row with a bottom marker, the detail covers the list, and a row's workspace and actions hide.
- Lists scroll; the top bar and a grouped list's group heads stick.

### Shape, borders, elevation

- Hairlines in `rule`, 1px; dashed for soft separators inside a list (timeline, activity) and for disabled or stale controls.
- Radii: `radius-md` for controls and cards, `radius-lg` for inset cards, tiles and panels, `radius-pill` for chips, `radius-sm` for flags, key hints, code spans and the late age.
- No shadows. Elevation is `panel` over `bg` plus a `rule` border. The one exception is the floating widget, which floats over other apps' windows rather than over `bg`: its tab and its peek's card cast `0 6px 24px #0000002e` over a `backdrop-filter: blur(18px) saturate(1.4)`, and its panel, `panel` at 94% with radius 14px, casts `0 18px 50px #00000040` over `blur(22px) saturate(1.4)`.
- The waits-on strip is the one colored edge: `strip-row` on rows and the situation block, `strip-card` on cards, tasks and the current rail view.

### States

- Hover: `hover` fill (buttons: border to `muted`).
- Pressed or on: `sel` fill and `me` border (`aria-pressed="true"`).
- Selected row or card: `me` 14% tint and an inset `me` bar.
- Focus: 2px solid `me` outline, 1px offset, on every interactive element.
- Disabled: 50% opacity with a progress cursor while busy; a dashed border and `muted` text when the action does not apply.
- Stale card: 75% opacity, dashed border.

### Motion

Only in answer to an action, short: the detail panel and the palette fade in as they open (`@starting-style`), a decision card dims while its gate is being resolved and comes back if that fails, and controls ease their hover and press. Every transition reads `motion-fast` (120ms) with `motion-ease`, and there are no keyframe animations. The one motion that answers no action is the float's peek, once per burst of arrivals: its card slides 12px in from the tab's side, whichever side of the tab the panel's window sits on, and fades in over `motion-peek-in` (180ms) with `motion-ease`, then fades out moving 6px back toward the tab over `motion-peek-out` (140ms) with `motion-exit-ease`, and its window hides only once it is gone. Under `prefers-reduced-motion: reduce` the generated tokens set every duration to 0ms, so nothing moves and the peek appears and leaves at once. Live updates never animate: they replace content in place, and the sync line reports freshness.

## Iconography

The cockpit has five icons, and only on window controls that have no room for a word: back, forward, copy a link, open in a window of its own (detach) and the omnibox (search). Each is an `icon-btn`, a 26px button that draws a 16px SVG line icon as a CSS mask in `currentColor`: `muted` at rest, `ink` on a `rule` background when hovered, faded when disabled, its shape named by `data-icon`. An icon button always carries an `aria-label` and a `title` with its served key; a new one adds its SVG to the `icon-btn[data-icon=…]` rules of `app.css`. Everywhere else, use text and a few Unicode glyphs:

- `▍` in `me` before the product name.
- `★` in `late` for a starred task.
- `×` for close and for removing a filter chip.
- `●` (the `dot` class) in the waiter hue beside a `who` word.
- State glyphs for tasks, one per category of state, shapes drawn in CSS at `state-glyph` size in the waiter's hue: dashed circle (inbox), circle (ready), circle with a dot (active), half-filled circle (waiting), dotted circle (deferred), filled disc with a check (done), slashed circle (dropped). A profile's states take the glyph of their category ([StateGlyph](components/StateGlyph/README.md)).
- Source marks: two uppercase letters of the provider in a `hover` tile, never a logo.

The menu bar notifications use four 128px PNG badges (assets group **Notifications**), each in the hue of what it means: `round` in `loop` (clock), `ask` in `me` (question), `held` in `late` (pause), `blocked` in `err` (stop). The docs site and the cockpit's favicon use the loop mark in `me` (**Logos**).

## Surfaces

| Surface | Uses |
|---|---|
| Cockpit | all tokens, both themes from `prefers-color-scheme` |
| Terminal client | the same views, keys and words; bold for the current view, dim for disabled actions; no hues of its own |
| Menu bar | `wloop <n>` title, menu sections in cockpit order, the four notification badges |
| Floating widget | the cockpit's tokens on two transparent pages (`#/float/tab`, `#/float/panel`), each fitted by a native panel window of its own; the elevation exception above |
| Docs | Starlight with `me` as its accent and the loop mark |

## Floating widget

Two cockpit pages, each hosted in a borderless panel window above other windows: `#/float/tab` draws the tab, and `#/float/panel` the panel or a peek's card, in a window the app places beside the tab. Each page is transparent and draws only:

- **The tab**, a 36px circle, `mono` at `meta`, a flat `panel` fill with no outline, shadow or blur: how many decisions wait on the user in `me`. While turns run it becomes a capsule of two such circles, the second a static `loop` ring around the count of running turns; side by side when free, stacked when docked on a side edge. Its size depends only on where it sits and on its counts. Nothing waiting and nothing running shrinks it to an 8px `muted` dot; offline its circle holds a `muted` dot, and an unreadable queue an `err` dot, with no count.
- **The peek**, a card beside the tab, at most `min(340px, room - 16px)` wide: the arrival's kind word in its tone, its unit and its text, two lines at most.
- **The panel**, 460px wide and as tall as its content until the person sizes it, never over `room - 16px` either way, where room is the part of the tab's screen's visible frame beside the tab that the host gives the panel's window (`window.screen`'s available size until it names one); the panel's window is sized to what the page draws, so no float style reads the viewport (`vw`, `vh`), and the body scrolls past that height. The two edges that move as its size changes carry 8px resize handles, and the corner between them one for both: a 2px `me` line at half strength under the pointer, while held and on keyboard focus. A chosen width is at least 360px; a chosen height, at least 240px, only caps the panel, which still shrinks to its content; a room narrower or shorter than that wins. The panel draws a header with the count (or that the queue is loading, unreadable or offline, which the body says in one `muted` line), the position in the queue and Pin; the agents (each running turn's static arc and a 3px `loop` bar of elapsed over its intent's usual duration, the turns done today); the queue in the daemon's order. The current item is drawn whole in place as a `raise` card with the `me` card strip; every other item is one line of dot, kind word, unit and title, and age. The dot, the kind word and the card strip take the item's `tone`, a token the profile names (`me`, `loop`, `late`, `err`, `muted`), through a `tone-<token>` class; the review verdict chip takes its value's tone the same way. A question whose options pin drafts is one card with a tab per option, the recommended one selected, its draft's verdict chip and its comments tallied by Conventional Comments label, blocking in `err` first.
- **Motion**: none of its own. The running ring is a static arc that grows with the turn; it never spins.

## Further sections

- **Information architecture**: the object model, the rail, the row grammar and the inspector across surfaces.
- **Tasks and sources**: the task layer after OmniFocus and Nirvana: state glyphs, the task row, items, source chips, lists, perspectives and the inspector.
- **Plugins and profiles**: the seam between a plugin's own model and the task layer, and the slots that place any intent's actions and any workflow's plan items.

The task page is built from the Inspector's sections and its cards: AskList, GateCard, RunCard and TimelineRow.

Components marked *Proposed* in their guidelines describe the target design; the rest document the cockpit as it is.
