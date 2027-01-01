# Translating the panel

The panel is in English, Roman Urdu (`ur-Latn`) and Hindi (`hi`). It has its own
small translation layer and no library.

## How it works

- The English sentence is the key. Code writes `t("Make several")`, or
  `t("Made {n} mailboxes.", { n })`, or `tn(n, "1 mailbox", "{n} mailboxes")`
  (`web/src/lib/i18n.ts`). `tx` is for a sentence with an element inside it.
  A sentence kept as data is marked `msg("…")` and translated where it is drawn.
- Each language is one file, `web/src/locales/<code>.json`, of
  `"English": "translation"`. Only the chosen language's file is fetched.
  English has no file.
- A sentence with no translation is shown in English.
- Each person chooses the language on their account page. The choice is kept in
  the browser (local storage), because the server keeps no settings for a person
  yet. Another browser starts in English.
- Search takes an action's English name and the Roman Urdu and Hindi words in
  `web/src/shell/synonyms.ts`, whatever the language.

## Add or fix a line

1. Open `web/src/locales/ur-Latn.json` or `hi.json`.
2. Find the English sentence and change the text after it. To add one, add a line
   with the English exactly as the code writes it.
3. Keep every `{name}` placeholder, spelled the same.
4. Keep these words as they are, because people search for them: Domain, Email,
   Backup, SSL, DNS, PHP, WordPress, Sifruno.
5. Keep it short: labels must fit a screen 390 px wide.
6. Run `node scripts/i18n-check.mjs`. It fails for a lost placeholder or an empty
   line and warns about missing and unused ones. `--strict` fails for those too,
   and `--list` prints every sentence the panel has.

A new language also needs an entry in `web/src/lib/languages.ts`, with its
direction. A right-to-left one such as Urdu (`ur`) has not been tried.

Write Roman Urdu as people in Pakistan and India write in chat, and Hindi in
plain everyday words.

The check runs in CI. A missing translation only warns for now. Once the whole
panel is translated, `--strict` becomes the rule.

## What is translated

- The sign-in screen.
- The admin, reseller and customer menus and the account menu.
- The customer's Home.
- The Websites list: filters, sorting, columns, empty states and the row menu.
- The Language setting and the action names in search.
- "How safe is this server" on the Security page.
- The status page that visitors read at `/status`, by the browser's language or the
  one chosen there.

## What is still in English

- [ ] Error messages the server sends.
- [ ] First-run setup of the panel, and the setup and sign-in link pages.
- [ ] The admin's and reseller's Home.
- [ ] A website's own pages: Overview, Files, Databases, Domains and SSL, Email,
      Backups, Cron jobs, Logs, Settings.
- [ ] The rest of the account page, the rest of Security, Customers, Plans.
- [ ] The New website wizard and moving a website here.
- [ ] From the Websites list: the suspend and note dialogs, changes to several
      websites at once, and the downloaded file.
- [ ] On the customer's Home: the reason a backup failed and the notice that a
      website's folder changed.
- [ ] Settings, server pages, updates and activity.

## For a native speaker to check

These were written without a native reader's review:

- All of both files. Please read them in the panel, not only in the file.
- "Nazar se dekho" / "की तरह देखें" for "View as customer".
- "Miyaad khatam" / "मियाद ख़त्म" for a certificate that expired.
- "Takneeki tafseel" for "Technical details".
- "Band karo" and "Chalu karo" for "Suspend" and "Resume".
- "Alag rakho" / "अलग रखें" for "Set aside", and "mashkook files" / "संदिग्ध
  फ़ाइलें" for suspicious files.
- "Server ka haal" / "सर्वर की स्थिति" for "Server status", and "रखरखाव" for
  maintenance.
- The search words in `synonyms.ts`.
