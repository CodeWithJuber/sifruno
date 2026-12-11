# u01: PHP settings in the account service and the panel API

## answers/

The panel handler's own answers, captured by `capture-answers_test.go.txt`
(a throwaway test in `internal/api`, run with `go test -overlay`, not
committed). It builds the real handler with `api.New` and the unit
tests' fake account service. Each JSON file holds the request, the
status, three headers (Content-Type, Cache-Control,
X-Content-Type-Options) and the body. No cookies or CSRF values were
saved. `capture-run.txt` is that test's output.

- `get-move-and-panel.json`: an admin reads a website whose move
  brought settings and whose page set others.
- `get-200-customer-own.json`: the website's customer reads the same.
- `post-200.json`: an admin saves a set.
- `post-422-two-bad-entries.json`: memory_limit 1G (above the website's
  512M) and max_execution_time 0120 (a leading zero), each at its own
  `body.settings[i].value`.
- `post-409-stale.json`, `post-403-customer.json`,
  `get-404-missing-website.json`,
  `get-404-other-customers-website.json` (the same body as a missing
  website's).

## live/

`run-ols.sh` starts OpenLiteSpeed 1.9.5 from a scratch server root (its
own copy of the binary, configuration, logs, pid file and sockets, on
127.0.0.1:18447, as `nobody`). The script then:

1. drives the real store through `live_test.go.txt` (a throwaway test in
   `internal/hostaccounts`): it sets the page's values over a moved
   website's and renders the vhost with `olsweb.Render`
   (`rendered-vhconf.conf`, `render-summary.json`);
2. runs `openlitespeed -t`;
3. asks LSPHP 8.3.37 for every value with `ini_get`, and checks that
   `ini_set` cannot change a locked one;
4. checks that a `.htaccess` and a `.user.ini` setting all six change
   nothing.

The transcript is `transcript-ols.txt`: 17 passed, 0 failed. Run it as
root with `EV` set to an evidence folder that `nobody` cannot reach,
and `WT` set to the worktree. The scratch root is in `/tmp`, because
`nobody` and lsphp could not enter the evidence folder. The script
stops only the scratch server's own PID. It compares the checksums of
`/usr/local/lsws/conf` before and after, without reading `cert/` or the
password files.
