# A customer's own Home (ux-flows-a, u01)

What was run: `npm run panel:build` on this branch, the build served with
`vite preview` on 127.0.0.1:4100, and `node home-proof.mjs
http://127.0.0.1:4100 after <out-dir> web/src/lib/customer-routes.json`
(Playwright, 390 and 1440 px, light and dark, `dir="rtl"`). Every `/api/`
request was answered in the browser with synthetic JSON; the panel server,
the root broker and the dev VM were not used.

Result: `integrated-after-transcript.txt`, 217 PASS, 0 FAIL, on the branch
with the customer Home (rerun with the admin lists and the website page in
place), the change in `web/src/shell/views.tsx` that lets
Home decide by role, and the top bar's light reading the customer Home's
own read. The admin's Home is compared word for word and pixel for pixel
with a run of the same script on 0f3935c (screenshots not kept here).

Screenshots: `after-customer-two-1440.png` (two websites, one suspended,
one at 88% of its disk), `after-customer-one-390.png` (one website, phone).

Not run: the dev VM and its `scripts/devvm/proofs/*.qa.mjs`, a real
customer login against the real API, a screen reader walk-through.
