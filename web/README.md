# The panel's pages

The web interface of Sifruno: React 19, TypeScript and Vite, with shadcn/ui on Base UI, Tailwind 4 and TanStack Router. The Go panel serves the built files and the API at the same address. [docs/design-system.md](../docs/design-system.md) has the rules for a screen, [GLOSSARY.md](../GLOSSARY.md) the words, and [NOTICE.md](NOTICE.md) where reused source came from.

## Run it

The Node version is pinned in [source-checks.yml](../.github/workflows/source-checks.yml). From the repository's root:

```bash
npm --prefix web ci --ignore-scripts --no-audit --no-fund
npm run panel:dev         # http://127.0.0.1:5173, /api goes to a panel on 127.0.0.1:8080
npm run panel:typecheck
npm run panel:build       # web/dist, which the panel serves with --ui
node --test web/src/lib/*.test.mjs
```

[Run from source on your own machine](../docs/installation.md#run-from-source-on-your-own-machine) starts a panel to go with it. Sign in through the panel's own address, `http://127.0.0.1:8080`: it accepts a change only from its own pages, so signing in and saving do not work from the dev server's address.

`npm run dev` and `npm run build` first copy the approved logos, icons and fonts from `assets/brand` into `web/public`, which Git ignores.

## Where things are

| Path | What it holds |
| --- | --- |
| `src/router.tsx` | Every page's address |
| `src/shell/pages.ts` | Every page's name, menu place, search words and who gets it |
| `src/shell/tools.ts` | Every tool of a website's panel: its name, heading, search words, and the part of a page it opens |
| `src/shell/` | The menu, top bar, search, sign-in gate, Home, Activity and Settings |
| `src/*.tsx`, `src/websites/`, `src/customers/`, `src/email/`, `src/move/`, `src/account/`, `src/firewall/` | The screens |
| `src/locales/` | The panel's words in the other languages ([translations](../docs/translations.md)) |
| `src/components/ui/` | The design system's components |
| `src/components/` | Pieces several screens share |
| `src/lib/` | What a screen sends, checks and says, without layout, each with a `.test.mjs` beside it |
| `src/lib/customer-routes.json` | The API's table of what a customer's login may call. A Go test keeps it the same as the server's |
| `src/index.css` | The design tokens |

## Pages

| Address | Page |
| --- | --- |
| `/` | Home: an admin's or a customer's. A customer with one website goes on to its panel |
| `/websites`, `/websites/new`, `/websites/jobs/ID` | Websites, New website and its progress |
| `/websites/move`, `/websites/move/ID` | Move a website here, and one move |
| `/websites/sites/ID` | One website's panel: Overview, and the pages `files`, `databases`, `domains`, `protection`, `email`, `backups`, `cron`, `logs`, `terminal` and `settings`, with a menu of their own |
| `/websites/files` | Files without a website named: asks which one |
| `/customers`, `/customers/plans` | Customers, a reseller's own customers, and plans |
| `/email` | Email without a website named: asks which one. `?site=ID` opens that website's |
| `/server`, `/server/storage`, `/server/network`, `/server/logs` | Health and its tabs |
| `/server/backups`, `/server/dns`, `/server/certificates`, `/server/mail-queue` | The server's Backups, DNS, Certificates and Mail queue |
| `/servers` | Your other Sifruno servers |
| `/security`, `/security/admins`, `/security/api-tokens`, `/security/firewall` | How safe the server is, sessions, the web application firewall and malware scanning; admins; API tokens; the firewall and sign-in blocking |
| `/settings`, `/updates`, `/activity`, `/account` | Settings, Updates, Activity and your own account |
| `/status` | The status page, for anyone, without the panel around it |
| `/setup`, `/sign-in` | Where a setup link and a billing system's sign-in link open |
| `/customers/accounts`, `/websites/static`, `/websites/static/files`, `/websites/backups` | Older screens, under More |

## Rules a change keeps

- **The server decides.** A page hides what a login may not do, and the API refuses it anyway.
- **Nothing secret stays in the browser.** Passwords, codes, setup links, cookies and CSRF tokens never go into `localStorage`; the theme, the open menu and the last website do.
- **Answers are checked.** A screen reads a response through a typed check in `src/lib/`, and an answer it does not know is an error, not a blank page.
- **An error says what happened, why, and what to do next**, through `ProblemAlert`.
- **No invented figures.** A reading that is missing says so.

A build that passes is not a page that works. Look at it at 390 and 1440 px, in light and dark, with the keyboard, and with an error from the server.
