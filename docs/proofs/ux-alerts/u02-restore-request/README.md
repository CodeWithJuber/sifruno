# Ask your host to restore a backup, and the host named in a customer's sentences (ux-alerts, u02)

Two kinds of proof.

**The wording, in node tests** (`web/src/lib/restore-request.test.mjs`,
`your-host.test.mjs`, `home-model.test.mjs`, `get-started.test.mjs`,
`site-domains-api.test.mjs`), run with `node --test web/src/lib/*.test.mjs`:
the request's text for every combination of what the host entered, the
`mailto:` link's subject and body, a backup time that cannot be read, a
long note, and each sentence with and without the host's name.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node restore-request-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON in the shapes the panel's parsers accept. No panel server, root
broker or dev VM is involved. No mail program was opened and no support
page was visited: the links' addresses are read from the page.

It ran twice:

- on the unit's own build: `unit-transcript.txt`, 242 PASS, 0 FAIL;
- on this branch, with the other two units and the root's changes, and
  with the checks added at integration (below):
  `integrated-transcript.txt`, 276 PASS, 0 FAIL.

The checks cover, at 390 and 1440 px:

- a customer's Backups tab has no Restore button; every backup has "Ask …
  to restore this", which names the host when a name is set;
- the dialog says that it restores nothing by itself, that a restore
  replaces the current files and databases, and shows the website and the
  backup's time as the list shows it, with the backup's id under
  Technical details;
- the ways to send it follow what the host entered under Your business:
  "Open in your email program" (a `mailto:` to the support address, the
  subject naming the website, the body the request), the support page (a
  new tab, `noopener noreferrer`), the phone number (a `tel:` link); each
  is absent when not set; "Copy the request" is always there;
- with nothing set, or when the host's details cannot be read, the dialog
  still gives the request to copy and says to send it to whoever gave the
  login;
- an optional note of what went wrong goes into the request, up to its
  limit, and a long one does not widen the dialog;
- opening the dialog and copying send nothing to the server but reads;
- an admin still has Restore and no ask; an admin viewing as a customer
  sees the customer's view;
- the host's name in the other sentences: a suspended website's Domains
  and SSL tab, the empty Websites list, Backups when backups are not set
  up;
- nothing overflows the page or the dialog.

Added at integration (section F of the script): a customer's Home with
no websites, the website's page (suspended, and "needs a check"), and
the phpMyAdmin security note on Databases each name the host; with no
name set they keep "your host".

Screenshots (deviceScaleFactor 2), from the run on this branch:

- `backups-list-all-390.png`: a customer's Backups tab.
- `ask-all-390.png`: the ask with every way to send it.
- `ask-nothing-390.png`: the ask when the host entered nothing.
- `ask-note-copied-1440.png`: a note added and the request copied.
- `named-domains-suspended-390.png`: the host named on a suspended website.
- `named-phpmyadmin-note-390.png`: the host named in the phpMyAdmin note.

Changed at integration:

- the dialog's Technical details write the backup's time with a helper
  that does not throw on a time that cannot be read;
- Home, the website's page and the phpMyAdmin note name the host too;
- the unit's check "Always use HTTPS says the same" passed when the
  section was missing; it now needs the section's text;
- the earlier proof of the host's contact details checked Home's help
  line for "Contact your host."; it now expects the host's name there
  (`../regressions/README.md`).

Not run: the dev VM and its QA scripts, a real mail program for the
`mailto:` link, the clipboard's failure path in a browser, dark theme,
right-to-left layout and a screen reader. The host's name is written into
plain sentences without bidirectional isolation, so a right-to-left name
inside a left-to-right sentence was not looked at.

For the maintainer:

- nothing here reaches the server: who may restore is unchanged, and the
  request travels by the customer's own email, phone or browser;
- on a 390 px screen the row's button "Ask HostLelo to restore this"
  wraps to three lines with a long host name;
- a website's status text on the Websites list still says "Suspended by
  your host" (`site-page.ts`), because that module is loaded alone by its
  test;
- a customer's Home has a "Need help?" line that could point to this ask
  when a restore is what the customer wants.
