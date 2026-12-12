# Home warns before something runs out (u01-home-attention)

An admin's Home now lists, under "Needs attention", what is about to run
out before it does:

- a website at or past 80% of its own disk limit (a problem once it is
  full); several such websites are one item, fullest first, linking to
  Websites;
- an API token that ends within 14 days or has ended, with its name and
  the day, linking to API tokens;
- a customer login whose setup link expired, saying to make a new one on
  Customers (a turned-off login is left out).

"Nothing needs attention" waits for the customer logins and, when the
admin may read them, the API tokens. A customer's Home, and an admin
viewing as a customer, are unchanged and send no request for the tokens
or the customer logins.

`home-runs-out-proof.mjs` drives the built panel in Chromium at 390 px
(a touch phone) and 1440 px and answers every `/api/` request in the
browser with JSON in the shapes the panel's parsers accept. Each warning's
link is clicked and must land on its screen. The tokens read is also
refused (403), failing (503) and cut off: the rest of Home must still be
drawn.

```console
NODE_PATH=/opt/node22/lib/node_modules node home-runs-out-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json
```

`integrated-transcript.txt` is its run on `claude/ux-attention`.

Screenshots:

- `home-each-390.png`: one website at 88%, a token ending in 7 days, an
  ended token and an expired setup link, each with its words and link;
- `home-grouped-1440.png`: several websites and several setup links,
  one item each;
- `home-tokens-refused-390.png`: the tokens read refused, with the rest
  of Home drawn;
- `home-customer-390.png`: a customer's Home, unchanged.
