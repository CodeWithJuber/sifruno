# Translating the panel

The panel is in English, Roman Urdu (`ur-Latn`), Hindi (`hi`) and Arabic (`ar`),
which is laid out from right to left. It has its own small translation layer and
no library.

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
- Search takes an action's English name and the Roman Urdu, Hindi and Arabic
  words in `web/src/shell/synonyms.ts`, whatever the language. Arabic is found
  with or without its hamza and vowel signs.

## Add or fix a line

1. Open `web/src/locales/ur-Latn.json`, `hi.json` or `ar.json`.
2. Find the English sentence and change the text after it. To add one, add a line
   with the English exactly as the code writes it.
3. Keep every `{name}` placeholder, spelled the same.
4. In Roman Urdu and Hindi, keep these words as they are, because people search
   for them: Domain, Email, Backup, SSL, DNS, PHP, WordPress, Sifruno. Arabic has
   its own words for the first three (see [the Arabic words](#the-arabic-words)).
5. Keep it short: labels must fit a screen 390 px wide.
6. Run `node scripts/i18n-check.mjs`. It fails for a lost placeholder or an empty
   line and warns about missing and unused ones. `--strict` fails for those too,
   and `--list` prints every sentence the panel has.

A new language also needs an entry in `web/src/lib/languages.ts`, with its
direction. Urdu (`ur`) would use what
[a right-to-left language](#a-right-to-left-language) describes.

Write Roman Urdu as people in Pakistan and India write in chat, Hindi in plain
everyday words, and Arabic in short Modern Standard Arabic.

## Counts

English has one sentence for 1 and one for the rest, and so do Roman Urdu and
Hindi here. Arabic has up to six forms. A sentence with `{n}` can therefore be a
list of forms instead of one text:

```json
"{n} websites": { "zero": "لا مواقع", "two": "موقعان", "few": "{n} مواقع", "many": "{n} موقعًا", "other": "{n} موقع" }
```

The names are those of the browser's own `Intl.PluralRules`, which picks one from
the number. `two`, `few`, `many` and `other` are required in Arabic; without
`zero` or `one`, `other` is used. The sentence for exactly 1 is its own key ("1 website"), as in English. Give forms
only where the word changes: one text is right for every number when the number
stands apart, as in "المواقع: {n}". The check refuses a form the language does not
have, a missing one, and a placeholder the English does not have. A form may
leave `{n}` out, because "موقعان" already says two.

## A right-to-left language

An entry with `dir: "rtl"` in `languages.ts` is enough for the layout: the choice
sets `<html lang dir>` before the page is drawn, and the components follow it.

- **Layout.** Use logical classes only (`ms-`, `pe-`, `start-`, `text-start`).
  `web/src/lib/direction.test.mjs` fails for a left or right one and holds the few
  exceptions with their reasons. Base UI gets the direction from
  `DirectionProvider` in `App.tsx`, for menus, tabs, sliders and arrow keys.
- **Icons.** One that points along the line is turned round: `rtl:rotate-180` or
  `rtl:-scale-x-100`. The logo, play, tick, clock and search icons are not.
- **English inside the page.** Much of the panel is not translated, and names,
  sizes and addresses never are. Each text takes its direction from its own first
  letter (`unicode-bidi: plaintext` for every element in `index.css`), so an
  English sentence keeps its full stop at its end, and still lines up on the right.
- **A name in a sentence.** In a right-to-left language `t` and `tx` put
  invisible marks (U+2068 and U+2069) round every text they fill in, so "example.com"
  does not pull the words beside it out of order. Numbers need none.
- **Code.** Code, log lines, commands and the fields for a domain, an email
  address, a path or a password are `dir="ltr"`. `Input` does that itself from its
  `type`, `inputMode` or `translate="no"`.
- **A line of parts.** A line put together from parts that are not one sentence,
  such as "name · time", takes the class `bidi-page`, and each part is a `<bdi>`.
- **Numbers and dates.** The locale is `ar-u-ca-gregory-hc-h23-nu-latn`: digits
  0 to 9 as in the addresses beside them, the Gregorian calendar and 24 hours.
  Formatters take `globalThis.panelLocale`; the test fails for one that does not.
  A written date also passes `globalThis.panelDate`, which keeps it in order
  inside an English sentence.
- **Letters.** Inter has no Arabic letters, so they come from the system's own
  Arabic font. Letter spacing is off, because it would break joined letters.
- **Charts.** The bars of Resource usage run from right to left. The line charts
  of Server health and Network keep time from left to right, like the scale below
  them.

## The Arabic words

One word for one thing, in every sentence:

| English | Arabic | English | Arabic |
|---|---|---|---|
| website | موقع | server | خادم |
| domain | نطاق | the panel | اللوحة |
| customer | عميل | admin | مدير |
| reseller | موزّع | your host | مزوّد استضافتك |
| plan | باقة | hosting account | حساب استضافة |
| backup | نسخة احتياطية (the act: نسخ احتياطي) | suspend, resume | إيقاف، استئناف |
| email | البريد الإلكتروني | mailbox | صندوق بريد |
| database | قاعدة بيانات | folder | مجلد |
| certificate | شهادة | passkey | مفتاح المرور |
| cron job | مهمة مجدولة | terminal | الطرفية |
| log | سجل | update | تحديث |
| firewall | جدار حماية | technical details | التفاصيل التقنية |
| check (of security) | فحص | malware | البرمجيات الخبيثة |
| brand | علامة تجارية | accent colour | اللون المميز |
| mail queue | رسائل تنتظر الإرسال | | |

These stay in Latin letters: SSL, HTTPS, DNS, PHP, API, WordPress, phpMyAdmin,
Let's Encrypt, Sifruno, and every file name and command. A button is a noun of
action ("تثبيت الشهادة"), an instruction to the reader is an imperative ("الصق
الشهادة").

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
- The brand customers see, on Settings and on a reseller's Account.
- Two parts of a website's pages: its own certificate, on Domains and SSL, and
  the previews of pull requests, on Files.

## What is still in English

- [ ] Error messages the server sends.
- [ ] First-run setup of the panel, and the setup and sign-in link pages.
- [ ] The admin's and reseller's Home.
- [ ] The rest of a website's own pages: Overview, Files, Databases, Domains and
      SSL, Protection, Email, Backups, Cron jobs, Logs, Terminal, Settings.
- [ ] The rest of the account page, the rest of Security, Customers, Plans.
- [ ] The New website wizard and moving a website here.
- [ ] From the Websites list: the suspend and note dialogs, changes to several
      websites at once, and the downloaded file.
- [ ] On the customer's Home: the reason a backup failed and the notice that a
      website's folder changed.
- [ ] Settings, server pages, updates and activity.

## For a native speaker to check

These were written without a native reader's review:

- All of the three files. Please read them in the panel, not only in the file.
- Arabic: no native speaker has reviewed it. Please look at the forms for counts,
  "إيقاف" for "Suspend", "موزّع" for "Reseller" and "العرض بصفة العميل" for "View as
  customer" first.
- "Nazar se dekho" / "की तरह देखें" for "View as customer".
- "Miyaad khatam" / "मियाद ख़त्म" for a certificate that expired.
- "Takneeki tafseel" for "Technical details".
- "Band karo" and "Chalu karo" for "Suspend" and "Resume".
- "Alag rakho" / "अलग रखें" for "Set aside", and "mashkook files" / "संदिग्ध
  फ़ाइलें" for suspicious files.
- "Server ka haal" / "सर्वर की स्थिति" for "Server status", and "रखरखाव" for
  maintenance.
- The search words in `synonyms.ts`.
