# Panel design system

The panel has one design system: shadcn/ui on Base UI with Tailwind 4, themed from the brand tokens. Every screen uses it. This page is the scale, each component's variants and when to use them, and the checklist a new or changed screen goes through. [DESIGN.md](../DESIGN.md) holds the visual direction and the approved identity; [brand-guidelines.md](brand-guidelines.md) the brand colours and voice.

Where things live:

- `assets/design-tokens.json` (and the generated `assets/design-tokens.css`): the brand colours, Inter and the 4px spacing steps.
- `web/src/index.css`: every panel token, as Tailwind 4 `@theme` keys and light and dark colour values.
- `web/src/components/ui/`: the primitives. A screen styles itself with these and with the tokens below, nothing else.
- `web/src/components/`: the pieces several screens share, listed under [Shared components](#shared-components-websrccomponents).

## The scale

### Colour

Use the role, never a hex value. Each role has a light and a dark value; `.dark` on `<html>` switches them.

| Role (utility) | Light | Dark | Use |
| --- | --- | --- | --- |
| `bg-background` | #F4F8F7 paper | #142F35 ink | The page |
| `bg-card` | #FFFFFF | #1D3B41 | Cards, inputs, dialogs, tables |
| `text-foreground` | #142F35 ink | #F4F8F7 paper | Text |
| `bg-muted` | #EBF0EF | #19363C | Quiet areas: info alerts, dialog footers, table footers, hovered rows |
| `text-muted-foreground` | #52666B | #BDD0CD | Secondary text, descriptions, table headers |
| `bg-primary` / `text-primary` | #087F6F teal | #B9E5D5 mint | The main action, links, selected state, focus |
| `text-primary-foreground` | #FFFFFF | #142F35 | Text on `bg-primary` |
| `bg-primary-hover` | #0A7366 | #C2E8DA | Hover on a primary fill |
| `bg-secondary` | #EAF7F2 | #365659 | Secondary buttons, tags, the selected row |
| `bg-secondary-hover` | #D9E7E3 | #456366 | Hover on a secondary fill |
| `border-border` | #D5DEDB | #496168 | Card and row borders (decorative) |
| `border-input` | #738487 | #899EA0 | Borders that mark a control: inputs, selects, switches off. 3:1 or more |
| `ring` (outline) | teal | mint | The focus outline |

Status tones. Each is a text and icon colour plus a tinted surface; the pair passes AA in both themes. A tone always comes with a word (and, in alerts, an icon): colour is never the only signal.

| Tone | Text and icon | Surface | Use |
| --- | --- | --- | --- |
| success | `text-success` #0A7366 / #B9E5D5 | `bg-success-surface` #EAF7F2 / #365659 | Done, active, healthy |
| warning | `text-warning` #8A5A00 / #F2C46D | `bg-warning-surface` #FCF2DF / #374B46 | Needs care soon; nothing has failed |
| destructive (danger) | `text-destructive` #B33838 / #FFACA9 | `bg-destructive-surface` #F9EFEF / #38494D | Failed, or an action that removes something |
| info | `text-foreground` | `bg-muted` | Guidance and context; neutral on purpose |

Charts use `--chart-primary` (teal lifted with mint) and `--chart-memory` (ink or paper); see the comment in `index.css`. A chart is drawn at the width it has (`hooks/use-chart-width.ts`), so its lines and text keep their size on a phone.

### Radius: three levels

| Level | Utility | Use |
| --- | --- | --- |
| none | `rounded-none` | Table rows, sheets against a screen edge, anything flush with its container |
| 8px | `rounded-lg` | Every control and surface: buttons, inputs, selects, cards, alerts, dialogs, tooltips, menus, skeletons |
| full | `rounded-full` | Pills and circles: badges, switches, radio buttons, progress bars, avatars, status dots |

`rounded-sm` (4px), `rounded-md` (6px), `rounded-xl` (10px), bare `rounded` and `rounded-[…]` are off the scale. They still render, so nothing breaks, and the design gate counts them as extra levels. Replace each with `rounded-lg` or `rounded-none`.

### Elevation: none, raised, overlay

| Level | Utility | Use |
| --- | --- | --- |
| none | (no class) | The default. Surfaces are flat with a 1px border |
| raised | `shadow-sm` | Something lifted inside a surface: the selected tab of a segmented control |
| overlay | `shadow-lg` | Things above the page: dialog, sheet, tooltip, menu, command palette. Give it a border too, so it keeps its edge in Windows high contrast |

`shadow-xs`, `shadow-md`, `shadow-xl`, `shadow-2xl` and `shadow-[…]` are off the scale. A selection marker is a border (`border-s-2 border-primary`), not an inset shadow.

### Type

Inter, from the local WOFF2 files. Only 400, 500 and 600 are loaded: use `font-normal`, `font-medium` and `font-semibold`, never `font-bold`. The system monospace stack (`font-mono`) is for code, paths, hashes, keys (`Kbd`), Technical details and a website's terminal, nothing else. Numbers, dates and times are Inter with `tabular-nums`.

| Size | Utility | Line height | Use |
| --- | --- | --- | --- |
| 24px | `text-2xl` | 32px | Page title; `<h1>` gets it by default (semibold, -0.02em) |
| 18px | `text-lg` | 28px | Section heading; `<h2>` gets it by default (semibold); dialog and sheet titles |
| 16px | `text-base` | 24px | Reading text, long explanations; inputs on phones (avoids zoom) |
| 14px | `text-sm` | 20px | Body text, controls, table cells; `<h3>` (semibold) and `<body>` default |
| 12px | `text-xs` | 16px | Captions, badges, table headers, meta |

Element defaults sit in `@layer base`, so a class on an element wins: write `<h2 className="text-sm">`, not `text-sm!`. `<p>` is muted by default; give it `text-foreground` when it is the main text.

### Spacing

Tailwind's 4px step, limited to the steps in `design-tokens.json`: 4, 8, 12, 16, 24, 32, 48, 64 and 96px (`1 2 3 4 6 8 12 16 24`). No half steps (`p-2.5`, `gap-1.5`, `py-0.5`). For an optical nudge under 4px use `translate-y-0.5`, which is not layout spacing.

Common rhythm: 8px between a label and its control, 24px between fields, 16px inside a card or alert, 24px inside a dialog and between page sections.

### States

- **Focus**: one 2px solid outline in the ring colour, 2px from the element, on `:focus-visible`, set once in `index.css` for every element. Components never hide it. Programmatic focus targets (headings with `tabIndex={-1}`, `<main>`) may use `outline-none`, because the ring is for controls a person operates; nothing a person operates ever gets `outline-none`. Inside the sidebar the ring is mint (`--ring` is scoped there).
- **Disabled**: 50% opacity and no pointer events (`disabled:` or `aria-disabled:`). Say why a control is disabled in text next to it.
- **Invalid**: `aria-invalid="true"` turns a control's border red and 2px wide, and a `FieldError` (icon and text) sits below it, linked with `aria-describedby`.
- **Hover**: a fill moves a step towards the text colour (`bg-primary-hover`, `bg-secondary-hover`) or to `bg-muted`.
- **Danger**: tinted red until pointed at, then solid red. Never the page's main action.
- **Touch**: on a coarse pointer, buttons (except `xs`), inputs and selects grow to a 44px target on their own.
- **Motion**: functional only (fades, a pressed button moving 1px). Animate `transform` and `opacity` only, and name them (`transition-transform`, `transition-opacity`, `transition-colors`), never `transition-all` or a layout property such as width, height, margin or left: the progress bar fills with `scaleX`, the sidebar slides with a translate. Under `prefers-reduced-motion` each motion is handled where it is: skeletons pulse only with `motion-safe`, transitions that move or slide use `motion-safe:` or `motion-reduce:transition-none`, and an essential spinner keeps a slow turn. There is no blanket rule that shortens every animation.
- **Touch**: every control has `touch-action: manipulation` (set once in `index.css`), so a tap acts at once.

## Components

### Button (`ui/button.tsx`)

| Variant | Use |
| --- | --- |
| `default` (primary) | The one main action of a screen, a step or a dialog |
| `secondary` | A second positive action beside the primary one |
| `outline` | Most actions: "Manage", "Open site", "Cancel", toolbar buttons |
| `ghost` | Low-weight actions in dense places: icon buttons in rows, menu items |
| `destructive` (danger) | Actions that remove or stop something; in a confirmation dialog, next to an outline "Keep it" that has focus |
| `link` | An action that stands alone as a link, beside a value or in a list |

Sizes: `xs` 24px, `sm` 32px (rows, toolbars, cards), `default` 36px (forms; matches inputs), `lg` 40px (a page's call to action), and `icon-xs` `icon-sm` `icon` `icon-lg` for square icon buttons. An icon-only button needs `aria-label`; as `outline` it takes the input border tone, since no label marks it as a control. Mark a leading or trailing icon with `data-icon="inline-start"` or `"inline-end"` to tighten the padding on that side. For a link styled as a button use `buttonVariants({ variant, size })` on the `<a>` or `<Link>`.

### Badge (`ui/badge.tsx`)

Always a pill, so it never looks like a button. `success`, `warning` and `destructive` are status tones; `outline` is a neutral state ("Suspended", "Not set"); `secondary` is a tag ("PHP 8.3"); `default` (solid teal) is for a count or the one thing to notice. The word inside carries the meaning; add a 12px icon with `data-icon="inline-start"` when the state matters.

### Alert (`ui/alert.tsx`)

| Variant | Use |
| --- | --- |
| `default` | A plain note on a card |
| `info` | Guidance: what happens next, a tip |
| `success` | Something finished |
| `warning` | Something needs care, nothing failed (the trust note) |
| `destructive` | Something failed; use `ProblemAlert` for errors from the API |

Put a Lucide icon first (`CircleCheck`, `TriangleAlert`, `CircleAlert`, `Info`), then `AlertTitle` and `AlertDescription`. The default, info, success and warning variants have no live role, so a note that is on the page from the start is not announced; give one `role="status"` when it appears after something the person did. The destructive variant is a failure that needs them now, so it is `role="alert"` unless you pass another role. Links inside are not underlined for you: give an inline link `text-primary underline underline-offset-4`, or use `buttonVariants` for a button-link.

### Forms (`ui/field.tsx`, `input`, `textarea`, `native-select`, `switch`, `checkbox`, `radio-group`, `label`)

- Every control has a visible `FieldLabel htmlFor` (placeholders are not labels).
- Hints go in `FieldDescription` with an `id`, errors in `FieldError` with an `id`; point the control's `aria-describedby` at whichever is shown, and set `aria-invalid` only while the error shows.
- Show an error after the person has left the field or pressed submit, not while they type.
- `FieldGroup` spaces fields 24px apart; `FieldSet` with `FieldLegend` groups radios or switches.
- A `Switch` sits before its label in a horizontal `Field`; the label says what turns on.
- A `Checkbox` is for a yes or no that is sent with a form or confirms something ("I saved the password somewhere safe"), and for picking several items from a list. It is a square (`rounded-none`), so it never reads as a radio button: unticked it has the input border on the card, ticked it fills with the primary colour and shows a tick; `indeterminate` (some of a group ticked) shows a dash on the same fill. Wrap it in its `<label>` with the text after it (`flex items-start gap-3`, and `translate-y-0.5` on the box to line it up with the first line of text), so the whole line toggles it. Space toggles it from the keyboard; `aria-invalid` turns its border red and 2px wide. Never the browser's own checkbox with `accent-primary`.
- `RadioGroup` is a column of round radio buttons, each with a `Label` beside it. `variant="segmented"` draws one of two to five short choices as joined segments, the look of the Tabs segmented control (a muted track, the chosen segment a raised card with a border): a chart's time range, a list filter, a page's Simple or Advanced view. The segment's text goes inside `RadioGroupItem`; name the group with `aria-label` or `aria-labelledby`. It stays a radio group: one tab stop, the arrow keys move the choice and pick it at once, so use it only where a choice applies straight away. Tabs switch panels of content; a segmented radio group sets a value.
- `NativeSelect` (the browser's own select) is the select; size `sm` for toolbars.
- `Input type="file"` draws the file variant: no field box, the browser's "Choose file" button in the outline Button's look at size `sm` (44px on touch), and the chosen file's name, or "No file chosen", beside it in muted text. Give it a `FieldLabel` like any field and say the allowed types and size in a `FieldDescription`. A screen never styles the file button itself; a hidden file input opened by a Button ("Upload files") is fine where the upload starts at once.

### Table (`ui/table.tsx`)

Flat rows with a bottom border, 12px cell padding, 12px muted headers. Give column headers `scope="col"`. The container scrolls sideways on a phone instead of the page. Put row actions in the last cell, `text-end`, as `sm` outline or ghost buttons. A selected row uses `data-state="selected"`. Where several rows can be changed at once, each has a `Checkbox` in its first cell, the head has one over them all, and what can be done with them is a bar that sticks to the foot of the screen under the list (`websites/SeveralWebsites.tsx`): it says how many are ticked and how many of those the list does not show, offers only what changes one of them, and goes with the last tick. Cells wrap by default, so a long domain does not widen the table; add `whitespace-nowrap` to a cell that must stay on one line (a date, a size, a row of buttons).

### Tabs (`ui/tabs.tsx`)

`default` is a segmented control on a muted track; the selected tab is a raised card with a border. `line` underlines the selected tab in teal or mint; use it for page-level sections. A website's pages are not tabs: they are the menu of its panel.

### Dialog and Sheet (`ui/dialog.tsx`, `ui/sheet.tsx`)

Base UI's modal: it names itself from `DialogTitle` and `DialogDescription`, keeps focus inside, closes on Escape and returns focus to the opener. It is a `shadow-lg` overlay with a border and scrolls inside itself on a short screen. Put the safe action in `DialogFooter` with `autoFocus` when the other action is destructive.

`DialogFooter` order: write the actions in reading order, the safe one ("Cancel", "Keep it") first and the main or danger action last. On a wide screen they sit in a row at the end, the main action at the far end; on a phone they stack in the same order, so a danger action is never on top, where the eye lands first.

A sheet is for a side panel (the phone menu); it is square to its edge and has a visible close button at its top end. The phone menu's sheet is named "Menu", for its job, and opens with focus on its close button ("Close menu"); Escape and a tap outside close it too. `overscroll-contain` goes on the part that scrolls (`SidebarContent`), not on the sheet.

### Empty, Skeleton, Progress, and the rest

- `Empty`: one line that says what is missing and the one way to fill it, as a button in `EmptyContent`, at the start edge where the first row would be. No picture, no icon tile, no dashed box, not centred; a reason only when it is not plain. `EmptyTitle` is a heading, an `h3` inside a section; pass `level={2}` when the empty state sits straight under the page's `h1`.
- `Skeleton`: a placeholder in the shape of what is loading; mark the region `aria-busy="true"`.
- `Meter`: how much of a limit is used, beside the same words ("6.1 GB of 20 GB"). In the warning colour from 80% and the danger one from 90%; the screen says in words what that means.
- `Progress`: with a `ProgressLabel` that says what is happening and a `ProgressValue`. The bar fills with a transform from the inline start, so it mirrors in right-to-left.
- `Tooltip`: supplementary only; never the only place a control's name or a state is written.
- `Kbd` (monospace, grouped left to right in `KbdGroup`), `Breadcrumb`, `Separator`, `Sidebar`: shell pieces; the sidebar already uses the scale.
- `BreadcrumbPage` (the current page, last in the trail) is text marked `aria-current="page"`, not a link: a disabled link would repeat a real link's name in a screen reader's list of links.

### Shared components (`web/src/components/`)

- `ProblemAlert`: every API error. Title = what happened, then why, then "Next step:", then "Technical details" closed, and "Try again" when it can help. `onRetry` adds it as a `RetryButton`; `retryLabel` names it when it says something else ("Check again"). `onReload` is for a button after which the alert goes at once and the page reads itself again ("Reload this website"): there is nothing to wait for. Further actions go in as children ("Go to the home folder", "Dismiss"), as `sm` outline buttons in the same row after it. Technical details carry `translate="no"`. It sets `role="alert"`. A screen never keeps its own copy of the alert.
- `RetryButton`: "Try again" outside an alert, the same button. From the press until there is an answer or an error it shows a spinner, keeps the focus, and starts nothing on a second press. Its type asks how long that is: `onRetry` returns a promise that ends then, or `retrying` is true meanwhile. For a read in an effect, `useRetry` (`hooks/use-retry.ts`) gives the three parts: `attempt` for the effect to depend on, `retry` for `onRetry`, and `settle`, which the effect calls at the answer and at the error. Leave the old problem on the page until the answer is in: clearing it at the start of the read takes the pressed button away, and the focus with it. `retry.test.mjs` fails on a screen that makes a "Try again" button of its own.
- `PanelTrustNote`: a `warning` alert beside a link that opens at the panel's name while browsers do not trust its certificate yet.
- `AuthenticatorQr`: black on white with a quiet zone in both themes, in an 8px bordered frame; the key stays beside it as text.
- `DnsHelp`: how to point a domain at this server: the records to add with this server's address and a Copy button on each value, and "Check now" where the panel can look the domain up.
- `CommandLine`: a command to run on the server, in a block of its own with a Copy button. It reads left to right in any page direction and never breaks inside an option.
- `confirm-identity`: the form that asks for the signed-in person's own password and code, or a passkey, before a change to who can sign in, and the one-time setup link such a change makes.
- `ShowSecret`: the Show and Hide button beside a password field, the same in every form.
- `EmailSetupLink` and `EmailOutcome`: sending a new setup link by email, and what came of a message the panel sent.

### Status light (`ui/status-light.tsx`)

`StatusLight({ tone, label, at? })` is the panel's signature for a live state (a service, a Website, a certificate): a small dot in the tone (`success`, `warning`, `danger`, `info`; `neutral`, for off or unknown, is a ring instead of a filled dot so it never looks like success in dark), the state in words, and " · checked 16:26" when `at` is given. The words carry the state; the dot repeats it and is hidden from assistive technology. Use it only for states that change on their own; a fixed property is a `Badge`.

## Shared modules (`web/src/lib/`)

- **Figures: `lib/format.ts`.** Every figure goes through it, never a local formatter: `formatBytes` (1024 bytes to a KB and the names people know, "1.5 KB", "64 MB"; never "MiB" on a screen), `formatNumber`, `formatPercent(fraction, digits?)`, `formatDateTime(value, style?)` ("date", "time", "datetime", or "auto", which drops the date for today; on the reader's clock: the browser's zone and locale, its own 12- or 24-hour clock), `formatRelative` ("5 minutes ago") and `formatDuration` ("1 h 5 min"). A non-breaking space joins a number and its unit. A value that is not a number or a date reads "Unknown…" rather than NaN. `formatDateTime`'s optional third argument is the server's zone, for the backup schedule: the time stays on the reader's clock, and the reader's zone is named after it ("22:31 UTC") only when the server's clock shows another time. The old names (`formatBytes` and `formatWhen` in `site-backups-api`, `sizeLabel`, `bytesLabel`, `sizeText`) are the same functions under their old names.
- **Leaving with unsaved work: `lib/leave-guard.ts`.** `useLeaveGuard(when, message)`: while `when` is true, a panel link, Back or Forward asks with `message` and stays on Cancel, and closing or reloading the tab shows the browser's own question. Use it for an unsaved draft, an upload in progress and a one-time token on screen, never a local `beforeunload`.

## How a screen is laid out

The person came to do one job. The screen shows its state and the way to do it, and leaves the rest one click away.

- **The heading row is the shell's.** The page's name, "Updated 10:00", Refresh, and at the end the page's own buttons through `PageActions` (`components/page-actions.tsx`). Beside the sidebar there is no top bar; only a phone has one. The line under the name (`subtitle` in `shell/pages.ts`) says something the name does not, or is left out.
- **Two menus tell where the person is.** The server panel's menu is dark (`--sidebar` is ink); a website panel's, and every menu a customer has, is light (`.website-panel` in `index.css` gives the same sidebar tokens the card's colours). The shell sets the class from the address, so a screen never does.
- **A website's tools are a grid of names with one icon each**, under headings, on its Overview (`websites/WebsiteTools.tsx`, listed in `shell/tools.ts`). A tool opens the part of the page it names. It carries no status and no badge: what is wrong stands above the grid.
- **One page width.** The shell sets it (1152px at most), and a list or a table fills it, so its end lines up with the buttons in the heading row. A form, or a page that is read, keeps to `max-w-3xl` from the start edge.
- **A link inside a sentence is underlined**, so colour is not all that marks it. A link that stands alone (a name in a list, "Change limits") is teal and underlined under the pointer.
- **One primary button on a screen**, for what most people came to do. The rest are `outline`; the way out of a row in a list is a text link with a chevron; rare actions go into the row's menu. A dialog has its own one primary button.
- **A section starts with `SectionHeader`** (`components/section-header.tsx`): its name, at most one short sentence, its buttons at the end. A sentence that says the heading again is left out.
- **What a person may want to know goes in a `Disclosure`** (`components/disclosure.tsx`, "How this works", "Technical details"), or in the docs. What they must know to do the job stays on the page, next to the control it is about. There is one fold-out look; no bare `<details>` in a screen.
- **One level of boxes.** A section may be a card; inside it rows are parted by a line or by space, never by another box. A notice inside a card is a plain line with an icon, unless it is a problem or a warning.
- **A constant fact is not a notice.** A tinted box is for something that is wrong or about to be.
- **Say a thing once.** No count beside a heading when the list is right there and short, no status in a row that repeats its neighbour, no badge for the usual case ("Set here", "On"), only for the unusual one.
- **A long settings page is a list of short rows** (`SettingRows` and `SettingRow`, `components/setting-row.tsx`): the name, the value now, and "Change", which opens the form. The form is not on the page until it is asked for.
- **A row's rarer actions are behind one "…" button** (`RowMenu`, `components/row-menu.tsx`): when a row has more than two actions, or one that deletes. The button's name says whose actions they are, and the action that deletes comes last, in red.
- **Units people know:** GB and MB. A field that takes a size takes it in GB or with a unit to choose, never "1048576 MiB".

## Writing and behaviour rules

- **Sentence case** for titles, menus, buttons and headings ("New website", "Backup storage"). It is a project decision, so a Title Case rule does not apply.
- **Submit buttons stay enabled.** Validate on submit and when a field is left, show the error at the field (`aria-invalid` and `aria-describedby` to its `FieldError`), move focus to the first error, and disable the button only while it is busy, with a spinner.
- **Loading text and placeholders end with "…"**, one character, not three dots ("Loading the folder…", "Search…").
- **`translate="no"`** on domains, usernames, keys, codes, commands and file paths, so a browser's page translation leaves them alone.
- **No first person in buttons**: say what happens ("Continue", "Done"), not "I saved it". A checkbox label may say "I saved the password somewhere safe": it is the person's statement, not an action.

## Accessibility rules every screen keeps

- Text 4.5:1, control borders and focus 3:1, in both themes (the table below).
- Visible focus on everything a keyboard reaches; never `outline-none` on a control.
- Colour plus a word, an icon or a shape for every state.
- Logical properties for anything that should mirror in right-to-left languages: `ms-`/`me-`, `ps-`/`pe-`, `start-`/`end-`, `text-start`/`text-end`, `border-s`/`border-e`, `rounded-s-`/`rounded-e-`. Flip direction icons with `rtl:rotate-180` or `rtl:-scale-x-100`. Wrap domains, addresses and paths in `<bdi>` so their punctuation stays in place in a right-to-left sentence; keyboard shortcuts in `KbdGroup` stay left to right. `web/src/lib/direction.test.mjs` fails for a left or right class. The rest of what a right-to-left page needs is in [translations](translations.md#a-right-to-left-language).
- No sideways page scroll at 390px.
- Headings `h1` to `h3` balance their lines (`text-wrap: balance`), and `html` has `scroll-padding-top` so a control reached with Tab never hides under a phone's sticky top bar. The skip link sits above that bar.

## Contrast, checked with `forge uicheck contrast`

Normal text is graded at AA 4.5:1; focus rings, control borders and other UI parts at 3:1 (`--large`). Colour mixes are resolved in sRGB as the browser does; the rendered page was sampled to confirm (warning surface #FCF2DF, success #EAF7F2, danger #F9EFEF, muted #EBF0EF).

| Theme | Pair | Tokens | Colours | Ratio | Needs | Result |
| --- | --- | --- | --- | --- | --- | --- |
| light | Body text on the page | `foreground` on `background` | #142F35 on #F4F8F7 | 13.19 | 4.5:1 | pass |
| light | Body text on a card | `foreground` on `card` | #142F35 on #FFFFFF | 14.12 | 4.5:1 | pass |
| light | Muted text on the page | `muted-foreground` on `background` | #52666B on #F4F8F7 | 5.65 | 4.5:1 | pass |
| light | Muted text on a card | `muted-foreground` on `card` | #52666B on #FFFFFF | 6.05 | 4.5:1 | pass |
| light | Muted text on muted (info alert, dialog footer) | `muted-foreground` on `muted` | #52666B on #EBF0EF | 5.25 | 4.5:1 | pass |
| light | Text on muted | `foreground` on `muted` | #142F35 on #EBF0EF | 12.26 | 4.5:1 | pass |
| light | Secondary button and badge | `foreground` on `secondary` | #142F35 on #EAF7F2 | 12.83 | 4.5:1 | pass |
| light | Secondary button, hover | `foreground` on `secondary-hover` | #142F35 on #D9E7E3 | 11.08 | 4.5:1 | pass |
| light | Primary button and badge | `primary-foreground` on `primary` | #FFFFFF on #087F6F | 4.91 | 4.5:1 | pass |
| light | Primary button, hover | `primary-foreground` on `primary-hover` | #FFFFFF on #0A7366 | 5.74 | 4.5:1 | pass |
| light | Link text on a card | `primary` on `card` | #087F6F on #FFFFFF | 4.91 | 4.5:1 | pass |
| light | Link text on the page | `primary` on `background` | #087F6F on #F4F8F7 | 4.59 | 4.5:1 | pass |
| light | Danger button, badge, alert title | `destructive` on `destructive-surface` | #B33838 on #F9EFEF | 5.26 | 4.5:1 | pass |
| light | Danger alert description | `foreground` on `destructive-surface` | #142F35 on #F9EFEF | 12.52 | 4.5:1 | pass |
| light | Technical details summary in a danger alert | `muted-foreground` on `destructive-surface` | #52666B on #F9EFEF | 5.36 | 4.5:1 | pass |
| light | Danger button, hover | `destructive-foreground` on `destructive` | #FFFFFF on #B33838 | 5.93 | 4.5:1 | pass |
| light | Field error text on a card | `destructive` on `card` | #B33838 on #FFFFFF | 5.93 | 4.5:1 | pass |
| light | Field error text on the page | `destructive` on `background` | #B33838 on #F4F8F7 | 5.54 | 4.5:1 | pass |
| light | Success badge and alert title | `success` on `success-surface` | #0A7366 on #EAF7F2 | 5.22 | 4.5:1 | pass |
| light | Success alert description | `foreground` on `success-surface` | #142F35 on #EAF7F2 | 12.83 | 4.5:1 | pass |
| light | Warning badge and alert title | `warning` on `warning-surface` | #8A5A00 on #FCF2DF | 5.34 | 4.5:1 | pass |
| light | Warning alert description | `foreground` on `warning-surface` | #142F35 on #FCF2DF | 12.71 | 4.5:1 | pass |
| light | Tooltip | `background` on `foreground` | #F4F8F7 on #142F35 | 13.19 | 4.5:1 | pass |
| light | Sidebar text | `sidebar-foreground` on `sidebar` | #F4F8F7 on #142F35 | 13.19 | 4.5:1 | pass |
| light | Sidebar muted text (group labels) | `sidebar-muted-foreground` on `sidebar` | #BDD0CD on #142F35 | 8.78 | 4.5:1 | pass |
| light | Sidebar active item | `sidebar-accent-foreground` on `sidebar-accent` | #FFFFFF on #2B484B | 9.85 | 4.5:1 | pass |
| light | Website panel's menu, text | `foreground` on `card` | #142F35 on #FFFFFF | 14.12 | 4.5:1 | pass |
| light | Website panel's menu, muted text | `muted-foreground` on `card` | #52666B on #FFFFFF | 6.05 | 4.5:1 | pass |
| light | Website panel's menu, active item | `foreground` on `secondary` | #142F35 on #EAF7F2 | 12.85 | 4.5:1 | pass |
| light | Website panel's menu, focus ring on the active item | `ring` on `secondary` | #087F6F on #EAF7F2 | 4.47 | 3:1 | pass |
| light | Focus ring on the page | `ring` on `background` | #087F6F on #F4F8F7 | 4.59 | 3:1 | pass |
| light | Focus ring on a card | `ring` on `card` | #087F6F on #FFFFFF | 4.91 | 3:1 | pass |
| light | Focus ring on muted | `ring` on `muted` | #087F6F on #EBF0EF | 4.27 | 3:1 | pass |
| light | Focus ring in the sidebar | `sidebar-ring` on `sidebar` | #B9E5D5 on #142F35 | 10.24 | 3:1 | pass |
| light | Input border on a card | `input` on `card` | #738487 on #FFFFFF | 3.9 | 3:1 | pass |
| light | Input border on the page | `input` on `background` | #738487 on #F4F8F7 | 3.65 | 3:1 | pass |
| light | Invalid input border on a card | `destructive` on `card` | #B33838 on #FFFFFF | 5.93 | 3:1 | pass |
| light | Switch on, radio dot, checked border | `primary` on `card` | #087F6F on #FFFFFF | 4.91 | 3:1 | pass |
| light | Switch off track | `input` on `card` | #738487 on #FFFFFF | 3.9 | 3:1 | pass |
| light | Progress bar on its track | `primary` on `track` | #087F6F on #EAEFED | 4.23 | 3:1 | pass |
| light | Switch thumb, on | `background` on `primary` | #F4F8F7 on #087F6F | 4.59 | 3:1 | pass |
| light | Switch thumb, off | `background` on `input` | #F4F8F7 on #738487 | 3.65 | 3:1 | pass |
| light | Checkbox, unticked border on a hovered row | `input` on `muted` | #738487 on #EBF0EF | 3.39 | 3:1 | pass |
| light | Checkbox, ticked fill on a hovered row | `primary` on `muted` | #087F6F on #EBF0EF | 4.27 | 3:1 | pass |
| light | Checkbox tick on its fill | `primary-foreground` on `primary` | #FFFFFF on #087F6F | 4.91 | 3:1 | pass |
| light | Segmented radio, a choice not picked | `muted-foreground` on `muted` | #52666B on #EBF0EF | 5.25 | 4.5:1 | pass |
| light | Segmented radio, the picked choice | `foreground` on `card` | #142F35 on #FFFFFF | 14.12 | 4.5:1 | pass |
| light | Phone menu close button | `sidebar-foreground` on `sidebar` | #F4F8F7 on #142F35 | 13.19 | 3:1 | pass |
| dark | Body text on the page | `foreground` on `background` | #F4F8F7 on #142F35 | 13.19 | 4.5:1 | pass |
| dark | Body text on a card | `foreground` on `card` | #F4F8F7 on #1D3B41 | 11.18 | 4.5:1 | pass |
| dark | Muted text on the page | `muted-foreground` on `background` | #BDD0CD on #142F35 | 8.78 | 4.5:1 | pass |
| dark | Muted text on a card | `muted-foreground` on `card` | #BDD0CD on #1D3B41 | 7.45 | 4.5:1 | pass |
| dark | Muted text on muted (info alert, dialog footer) | `muted-foreground` on `muted` | #BDD0CD on #19363C | 8 | 4.5:1 | pass |
| dark | Text on muted | `foreground` on `muted` | #F4F8F7 on #19363C | 12 | 4.5:1 | pass |
| dark | Secondary button and badge | `foreground` on `secondary` | #F4F8F7 on #365659 | 7.45 | 4.5:1 | pass |
| dark | Secondary button, hover | `foreground` on `secondary-hover` | #F4F8F7 on #456366 | 6.07 | 4.5:1 | pass |
| dark | Primary button and badge | `primary-foreground` on `primary` | #142F35 on #B9E5D5 | 10.24 | 4.5:1 | pass |
| dark | Primary button, hover | `primary-foreground` on `primary-hover` | #142F35 on #C2E8DA | 10.65 | 4.5:1 | pass |
| dark | Link text on a card | `primary` on `card` | #B9E5D5 on #1D3B41 | 8.68 | 4.5:1 | pass |
| dark | Link text on the page | `primary` on `background` | #B9E5D5 on #142F35 | 10.24 | 4.5:1 | pass |
| dark | Danger button, badge, alert title | `destructive` on `destructive-surface` | #FFACA9 on #38494D | 5.26 | 4.5:1 | pass |
| dark | Danger alert description | `foreground` on `destructive-surface` | #F4F8F7 on #38494D | 8.8 | 4.5:1 | pass |
| dark | Technical details summary in a danger alert | `muted-foreground` on `destructive-surface` | #BDD0CD on #38494D | 5.86 | 4.5:1 | pass |
| dark | Danger button, hover | `destructive-foreground` on `destructive` | #142F35 on #FFACA9 | 7.88 | 4.5:1 | pass |
| dark | Field error text on a card | `destructive` on `card` | #FFACA9 on #1D3B41 | 6.68 | 4.5:1 | pass |
| dark | Field error text on the page | `destructive` on `background` | #FFACA9 on #142F35 | 7.88 | 4.5:1 | pass |
| dark | Success badge and alert title | `success` on `success-surface` | #B9E5D5 on #365659 | 5.79 | 4.5:1 | pass |
| dark | Success alert description | `foreground` on `success-surface` | #F4F8F7 on #365659 | 7.45 | 4.5:1 | pass |
| dark | Warning badge and alert title | `warning` on `warning-surface` | #F2C46D on #374B46 | 5.71 | 4.5:1 | pass |
| dark | Warning alert description | `foreground` on `warning-surface` | #F4F8F7 on #374B46 | 8.69 | 4.5:1 | pass |
| dark | Tooltip | `background` on `foreground` | #142F35 on #F4F8F7 | 13.19 | 4.5:1 | pass |
| dark | Sidebar text | `sidebar-foreground` on `sidebar` | #F4F8F7 on #0E2125 | 15.53 | 4.5:1 | pass |
| dark | Sidebar muted text (group labels) | `sidebar-muted-foreground` on `sidebar` | #BDD0CD on #0E2125 | 10.35 | 4.5:1 | pass |
| dark | Sidebar active item | `sidebar-accent-foreground` on `sidebar-accent` | #FFFFFF on #2B484B | 9.85 | 4.5:1 | pass |
| dark | Website panel's menu, text | `foreground` on `card` | #F4F8F7 on #1D3B41 | 11.18 | 4.5:1 | pass |
| dark | Website panel's menu, muted text | `muted-foreground` on `card` | #BDD0CD on #1D3B41 | 7.45 | 4.5:1 | pass |
| dark | Website panel's menu, active item | `foreground` on `secondary` | #F4F8F7 on #365659 | 7.44 | 4.5:1 | pass |
| dark | Website panel's menu, focus ring on the active item | `ring` on `secondary` | #B9E5D5 on #365659 | 5.78 | 3:1 | pass |
| dark | Focus ring on the page | `ring` on `background` | #B9E5D5 on #142F35 | 10.24 | 3:1 | pass |
| dark | Focus ring on a card | `ring` on `card` | #B9E5D5 on #1D3B41 | 8.68 | 3:1 | pass |
| dark | Focus ring on muted | `ring` on `muted` | #B9E5D5 on #19363C | 9.32 | 3:1 | pass |
| dark | Focus ring in the sidebar | `sidebar-ring` on `sidebar` | #B9E5D5 on #0E2125 | 12.06 | 3:1 | pass |
| dark | Input border on a card | `input` on `card` | #899EA0 on #1D3B41 | 4.25 | 3:1 | pass |
| dark | Input border on the page | `input` on `background` | #899EA0 on #142F35 | 5.02 | 3:1 | pass |
| dark | Invalid input border on a card | `destructive` on `card` | #FFACA9 on #1D3B41 | 6.68 | 3:1 | pass |
| dark | Switch on, radio dot, checked border | `primary` on `card` | #B9E5D5 on #1D3B41 | 8.68 | 3:1 | pass |
| dark | Switch off track | `input` on `card` | #899EA0 on #1D3B41 | 4.25 | 3:1 | pass |
| dark | Progress bar on its track | `primary` on `track` | #B9E5D5 on #334E55 | 6.45 | 3:1 | pass |
| dark | Switch thumb, on | `background` on `primary` | #142F35 on #B9E5D5 | 10.24 | 3:1 | pass |
| dark | Switch thumb, off | `background` on `input` | #142F35 on #899EA0 | 5.02 | 3:1 | pass |
| dark | Checkbox, unticked border on a hovered row | `input` on `muted` | #899EA0 on #19363C | 4.57 | 3:1 | pass |
| dark | Checkbox, ticked fill on a hovered row | `primary` on `muted` | #B9E5D5 on #19363C | 9.32 | 3:1 | pass |
| dark | Checkbox tick on its fill | `primary-foreground` on `primary` | #142F35 on #B9E5D5 | 10.24 | 3:1 | pass |
| dark | Segmented radio, a choice not picked | `muted-foreground` on `muted` | #BDD0CD on #19363C | 8 | 4.5:1 | pass |
| dark | Segmented radio, the picked choice | `foreground` on `card` | #F4F8F7 on #1D3B41 | 11.18 | 4.5:1 | pass |
| dark | Phone menu close button | `sidebar-foreground` on `sidebar` | #F4F8F7 on #0E2125 | 15.53 | 3:1 | pass |
| light | Status light dots on a card: success, warning, danger, info, neutral | `success`, `warning`, `destructive`, `foreground`, `muted-foreground` on `card` | #0A7366, #8A5A00, #B33838, #142F35, #52666B on #FFFFFF | 5.74, 5.93, 5.93, 14.12, 6.05 | 3:1 | pass |
| dark | Status light dots on a card: success, warning, danger, info, neutral | `success`, `warning`, `destructive`, `foreground`, `muted-foreground` on `card` | #B9E5D5, #F2C46D, #FFACA9, #F4F8F7, #BDD0CD on #1D3B41 | 8.68, 7.35, 6.68, 11.18, 7.45 | 3:1 | pass |

`track` is the progress track, `border` at 50% over a card. Card borders (`border`, 1.37:1 light, 1.82:1 dark) are decorative: a card is not a control, and its content identifies it.

## The design gate

```sh
forge uicheck design web/src/components/ui/*.tsx web/src/components/*.tsx --theme web/src/index.css
forge uicheck design web/src/<Screen>.tsx --theme web/src/index.css
```

The components pass: radius 2 levels (8px and full), shadow 2 levels, spacing 100% on the 4px base, conformance 0.117 to the minted look (Inter and the mono stack, corners 8px and full, two shadow levels, the 4px steps).

The components and the theme are the project's reference look. Mint it once in your checkout before gating a screen, so the gate also measures how far the screen drifts from it:

```sh
forge uicheck fingerprint web/src/components/ui/*.tsx web/src/index.css --mint
```

Forge keeps the fingerprint in `.forge/ledger`, which Git ignores, so each checkout mints its own from these committed files and gets the same vector. Re-mint after a change to the components only when the owner has approved the new look, and record it in DESIGN.md.

## Checking a screen

Work through this list for each screen file, then run the gate on it and look at it at 390px and 1440px, light and dark.

1. Radius: `rounded-sm`, `rounded-md`, `rounded-xl`, bare `rounded`, `rounded-[…]` become `rounded-lg`; rows and flush edges become `rounded-none`; dots and pills stay `rounded-full`.
2. Shadows: `shadow-xl` (popovers, menus) becomes `shadow-lg` with a `border`; an inset shadow used as a marker becomes `border-s-2 border-primary`.
3. Remove `!` from sizes on headings and paragraphs (`text-sm!`, `text-base!`): element defaults no longer fight utilities.
4. Remove `pointer-coarse:h-11` and similar from `Button`, `Input` and `NativeSelect`: they size themselves on touch. Keep it only on hand-built controls.
5. Spacing: half steps go to the nearest step (`px-2.5` to `px-3`, `gap-1.5` to `gap-2`, `py-0.5` to `py-1`), 20px gaps to 16 or 24.
6. Hand-built controls (raw `<button>`, `<input>`, `<textarea>`, segmented radios) become the primitive with the right variant. If no variant fits, ask for one to be added to the component; do not restyle the primitive in the screen.
7. States: errors through `ProblemAlert` or `FieldError`; warnings through `Alert variant="warning"`; statuses through `Badge` tones, each with its word.
8. Fixed sizes in pixels (`text-[11px]`, `min-h-7.5`) go to the scale (`text-xs`, the button sizes).
9. Check right-to-left: physical `left`/`right`/`ml`/`pr` become logical, and arrows flip.
10. No new colours: use the roles above. A colour the screen cannot express is a token to add here first.
