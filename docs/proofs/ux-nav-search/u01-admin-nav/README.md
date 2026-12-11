# The sidebar: headings, a search field and who is signed in (ux-nav-search, u01)

What was run: `npm run panel:build` on this branch (this unit, the
customer's Home tools and main's Updates page together), `vite preview` on
127.0.0.1:4110 from `web/`, then
`node admin-nav-proof.mjs http://127.0.0.1:4110 <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic JSON
in the shapes the panel's parsers accept. A restricted session is refused
every route that `customer-routes.json` does not open to customers, as the
server does.

The checks cover, at 1440 and 390 px, as the admin, as a customer and as
an admin viewing as a customer:

- the role chip ("Server admin" or "Customer") with one line that says
  what the login covers; on a phone the chip sits in the top bar;
- the admin's sidebar: Home, then "Websites and customers", "Server" and
  "This panel" (Security, Settings, Updates), with New website and Move a
  website here under Websites; a customer's sidebar is Home, Websites and
  Files with no headings;
- the search field in the sidebar: `/` goes to it, typing filters the menu
  and keeps the headings of what is left, Enter opens the full search with
  the words typed, Escape and the clear button empty it, and "cpanel"
  finds Move a website here;
- a customer's search lists its tools ("back" finds Backups, "ftp" finds
  File manager) and opens the website's tab;
- one search box on a wide screen: the top bar's Search button shows only
  where the sidebar is a drawer, and Ctrl+K still opens the full search;
- `/` typed inside Home's "Search your tools" stays in that field;
- nothing overflows the page, with the menu, the filter or the palette
  open.

Result: `integrated-transcript.txt`, 96 PASS, 0 FAIL, 0 page errors.

Changed with the next batch (ux-admin-jobs): on that build the script
reported a console error ("Failed to load resource") in 3 runs of 6, all
passing their checks. The failed requests were the website page's own code
files: the script ended its stand-in answers while the Files tab's code was
still loading, so the request went to the real network, where the stand-in
host name does not resolve. The script now waits for the Files tab first;
5 runs in a row then gave 96 PASS, 0 FAIL, 0 page errors.

Screenshots (deviceScaleFactor 2):

- `admin-sidebar-1440.png`: the admin's sidebar under its three headings.
- `admin-filter-back-390.png`: "back" typed in the phone's menu.
- `customer-sidebar-1440.png`: a customer's sidebar and role chip.
- `view-as-home-390.png`: an admin viewing as a customer on a phone.

Not run: the dev VM and its QA scripts
(`scripts/devvm/proofs/panel-shell.qa.mjs` was edited to count Updates as
the ninth job and was not run), a real panel server or broker.
Right-to-left layout was not checked by eye.
