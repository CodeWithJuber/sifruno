# When certificates are not set up, and a customer's changed folder (cert-off-followups)

Decision D-0019 in `.forge/decisions.md`. Two gaps that PR #107's
follow-ups named, and the findings of this batch's own review.

## What a person sees

**Certificates are not set up on this server** (it was installed
without `--acme-email`):

- **No promise.** Home's "has no certificate" item, the website's
  Overview, Domains and SSL, and Get started's Always use HTTPS step say
  that certificates are not set up, so the panel cannot get or renew
  one. They no longer say a certificate comes once the domain points
  here. The Websites list's Certificate column says "No certificate",
  not "No certificate yet".
- **For an admin, the command.** The step names the installer the server
  keeps and the options it was installed with:

  ```
  sudo bash /usr/local/lib/sifruno/bin/get.sh --version RELEASE -- OPTIONS --acme-email YOUR-ADDRESS
  ```

  - It shows in a block of its own, left to right in any page direction,
    breaking only between words, with a Copy command button.
  - Under it, a paragraph says what each capitalised word stands for:
    `sudo cat /etc/sifruno/install-options` shows the options, and each
    line maps to its option.
  - A run without those options turns them off, the panel's host name
    and port 8443 among them, so the step gives them back.
  - Commands of the same form give the panel this server's public IPv4
    address (the DNS help, also when the recorded address is IPv6) and
    the panel's own name (Get started).
  - Copied as shown, the command stops before it changes anything:
    get.sh finds no release named `RELEASE`, and `install.sh` refuses
    `YOUR-ADDRESS` and `PUBLIC-IP`.
- **For a customer.** Only their host can set certificates up "on your
  website's server". No server words, commands or installer.

**A customer's website folder changed** (`public_html` renamed, moved,
replaced, or its permissions changed): one step instead of a promise.
If it was only renamed or moved, move it back to the home folder and
rename it to `public_html` in Files (an Open Files button when the login
may open Files). Otherwise only the host can make the website use the
folder as it is now.

## How it works

- **The server says it.** The Websites list and a website's read carry
  `certificates_set_up`: true when the panel runs with a certificate
  manager. It is the server's value, the same for every website,
  including a partly deleted one, and a customer may know it, so no
  permission changes. Until now the panel could tell only from an alias
  marked https "off", so a website with no other domain could not tell.
- **One rule in the panel.** `certificatesOffFor` and
  `certificatesOffOn` in `web/src/lib/dns-help.ts`: the server's word,
  or for an older server an alias marked "off". Home, the Overview,
  Domains and SSL, Get started and the Websites list all use it.
- **The installer's step.** `certificatesSetUp`, `publicIpSetUp` and
  `panelNameSetUp` in `dns-help.ts` hold the words, the command and the
  fill-in text. `InstallerSteps` in `web/src/components/command-line.tsx`
  shows them.
- **What the step relies on, tested against the scripts.** `dns-help.test.mjs`
  reads `install.sh`, `sifruno-update` and `docs/installation.md` and
  checks:
  - where the server keeps get.sh;
  - how `install-options` is written and read back;
  - that `install.sh` refuses each placeholder;
  - that an IPv6 `--public-ip` an older installer recorded is replaced
    by the step's own, because `install.sh` keeps the last one and checks
    it after reading every option.

No root broker, sign-in, permission, credential or cutover code changed.

## Evidence

All of this ran in the cloud container, not on the AlmaLinux 9 dev VM
(`umask 022`, `GOTOOLCHAIN=go1.27.1`, Go tests with
`-skip 'TestRootOnly|TestNative'`).

### The server's answers

`capture_test.go.txt` is a Go test, run through `-overlay` and never
added to the tree. It starts the real API handlers with stand-in
accounts and records their answers in `answers.json`, for an admin and a
customer, with certificates set up and not. The websites are:

| Website | What it shows |
| --- | --- |
| `bare.example` | no certificate |
| `covered.example` | ends in 10 days; every alias covered |
| `ended.example` | expired |
| `folder.example` | its folder changed |
| `folderend.example` | folder changed, certificate ends in 10 days |

The run created no Linux user: 82 `sfend` users before and after.

### The page in a browser

`proof.mjs` drives the built panel in Chromium. It feeds the page the
Go handlers' own answers from `answers.json`, and the server's customer
route table as the tree has it, so a customer is refused what the
server refuses. Pages: Home, Get started, the Websites list, the
Overview and Domains and SSL. It runs for an admin and a customer, with
certificates set up and not, at 1440 and 390 px and right to left.

It checks:
- each item's words;
- that the command block reads left to right, keeps each word whole,
  stays in its block and copies the command;
- that no customer sees a command or the installer;
- links and their targets;
- no sideways scroll, no page error, and every request answered.

Result on the merged head: **776 PASS, 0 FAIL**, 105 screenshots, no
page errors. The answers were captured again on that head first; they
differ from the earlier capture only in the websites' creation time.

To run it again, from a checkout:

```bash
umask 022; export GOTOOLCHAIN=go1.27.1
P=docs/proofs/cert-off-followups
printf '{"Replace":{"%s":"%s"}}' "$PWD/internal/api/zz_capture_test.go" "$PWD/$P/capture_test.go.txt" > /tmp/overlay.json
AJ_CAPTURE_OUT=/tmp/answers.json go test ./internal/api -run '^TestAjFixCapture$' -skip 'TestRootOnly|TestNative' -overlay /tmp/overlay.json -count=1
npm run -s panel:build
(cd web && npx --no-install vite preview --host 127.0.0.1 --port 4544 --strictPort) &
NODE_PATH=/opt/node22/lib/node_modules node $P/proof.mjs http://127.0.0.1:4544 /tmp/aj-proof "$PWD" /tmp/answers.json
```

`transcript.txt` is the full log.

| Screenshot | What it shows |
| --- | --- |
| `shots/home-admin-1440-off.png` | Home for an admin, certificates not set up: no promise, the installer's command with Copy command |
| `shots/home-customer-390-off.png` | Home for a customer at 390 px: only the host can set certificates up; the changed folder's one step |
| `shots/get-started-name-1440.png` | Get started: Always use HTTPS to do, and the panel's own name with its command |
| `shots/websites-admin-1440-off.png` | The Websites list: "No certificate", not "yet" |
| `shots/overview-admin-1440-off-bare.png` | A website's Overview for an admin, no certificate |
| `shots/overview-customer-1440-off-folder.png` | A customer's Overview after the folder changed, with Open Files |
| `shots/domains-admin-1440-off-bare.png` | Domains and SSL: Always use HTTPS and the command |
| `shots/domains-admin-390-rtl-off-bare.png` | The same at 390 px, right to left: the command stays left to right |

### Root's checks

Run on `d9faa6c`: the merge of main (`0cfa003`) and the IPv6 note fix after it.

| Check | Result |
| --- | --- |
| `npm run panel:typecheck` | exit 0 |
| `node --test web/src/lib/*.test.mjs` | 950 passed, 0 failed |
| `node --test scripts/*.test.mjs` | 117 passed, 0 failed |
| `scripts/ci/public-repo-guard.sh` | exit 0 |
| `git diff --check` | exit 0 |
| `go vet ./...` | exit 0 |
| `go test ./... -skip 'TestRootOnly\|TestNative'` | 62 packages ok, 0 failed |
| `go build ./...` | exit 0 |
| Python checks | exit 0 |

## Not run

- The AlmaLinux 9 dev VM, so the slice is not done by the repository's
  standard.
- The installer's step on a real server: setting certificates up, the
  public address or the panel's name through it, and a real rename of a
  folder back through Files.
- The alerts' own certificate finding (`internal/alerts/checks.go`)
  still gives DNS advice when certificates are not set up. Another
  batch owns that file now, so it is a follow-up.
