# Admin lists: find a website or a customer, and what suspend and turn off do (ux-flows-a, u02)

What was run: `npm run panel:build` on this branch, then
`WORKTREE=<checkout> PORT=4101 node u02-proof.mjs`, which starts
`vite preview` on 127.0.0.1:4101, answers every `/api/` request in the
browser with synthetic JSON (12 websites, 4 customer logins, one website on
two logins, two on none, one suspended), and checks the Websites list,
Customers, the Hosting accounts and website suspend dialogs, a customer's
own list and view-as at 390, 1280, 1300, 1340 and 1440 px.

Result: `integrated-transcript.txt`, 232 PASS, 0 FAIL, on the branch with
the customer Home, these lists and the website page together. The unit's own script opened a
customer's list at "/"; with the customer Home in place it opens it at
`/websites` (one line, marked in the script).

Not run: the dev VM and its QA scripts, a real suspend, turn-off or remove
on a host. `go test -run 'TestSuspendStopsTheLiveSiteAndResumeServesIt|TestSuspendEndsTheAccountsProcesses' ./internal/hostaccounts/`
passed and backs the new suspend wording (the live site stops serving, the
account's processes end; files, databases and mail are not changed).
