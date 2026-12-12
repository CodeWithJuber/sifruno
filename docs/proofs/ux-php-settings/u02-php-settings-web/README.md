# u02: the PHP settings section on a website's Settings tab

`php-settings-proof.mjs` drives the built panel in Chromium as an admin,
the website's customer and an admin viewing as that customer, at 1440 px
and 390 px (touch). It answers each `/api/` request in the page, in the
shape of the batch contract; `../integrated/` repeats the main cases
with the real handler's answers. `integrated-transcript.txt` is its run
on the merged branch: 300 passed, 0 failed.

    NODE_PATH=/opt/node22/lib/node_modules node php-settings-proof.mjs <origin> <out-dir> <worktree>

Screenshots kept here:

- `V-admin-1440-refused-both.png`: the server refused two values; each
  message is under its own row, and focus is on the first.
- `S-admin-390-stale.png`: someone else saved first (409); the page
  read the website again and says so.
- `L-customer-390-list.png`: the customer's read-only list.
- `R-admin-390-rtl-form.png`: the form, right to left.
- `N-customer-390-not-found.png`: another customer's website.
