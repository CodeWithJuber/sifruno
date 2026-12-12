# Review: claude/cert-off-followups (5ce2f66..6a9ac9b; 48c769a api, 2ecc8f6 panel)

Read-only review. Nothing written to the worktree (`git status` shows only the builder's
pre-existing `node_modules` symlink, made 06:07). Scratch files: this folder.

- `overlay/zz_review_renameback_test.go` + `overlay/hostaccounts.json`: native folder-identity check, laid over `internal/hostaccounts` with `go test -overlay`.
- `capture/zz_review_capture_test.go` + `capture/overlay.json` -> `capture/answers.json`: the real handlers' answers for cases the builder did not capture (an alias no certificate covers, a partly deleted website, public_html changed plus an expired certificate, the domain-add change's answer), with and without a certificate manager, for an admin and a customer.
- `feed.mjs` -> `feed-out.txt`: feeds both answer sets (the builder's `../capture/answers.json` and mine) to the panel's parsers and models.
- `repro-install.txt`: grep output for finding F1.

Environment: `umask 022; GOTOOLCHAIN=go1.27.1`. Every `go test` ran with `-skip 'TestRootOnly|TestNative'`. `forge verify` was not run. web/dist was not built.

## Checks run (evidence)

| Command | Result |
| --- | --- |
| `go vet ./internal/api/` | clean |
| `go test ./internal/api/ ./internal/hostaccounts/ ./internal/acme/ -count=1 -skip 'TestRootOnly\|TestNative'` | ok, ok, ok |
| `go test -overlay overlay/hostaccounts.json ./internal/hostaccounts -run TestReviewRenameBackClearsSiteFolder -v` | PASS (table below) |
| `REVIEW_CAPTURE_OUT=... go test -overlay capture/overlay.json ./internal/api -run TestReviewCapture` | PASS; 18 answers |
| `node feed.mjs /home/user/sifruno-aj ../capture/answers.json capture/answers.json` | 0 misreads (feed-out.txt) |
| `node --test web/src/lib/*.test.mjs` | 906 pass, 0 fail |
| `npm run -s panel:typecheck` | exit 0 |

What the native check (VerifySiteFiles, which decides site_folder_changed) said, one step at a time:

```
as created                                                  verified=true
renamed to old_html                                         verified=false
renamed back                                                verified=true
moved to keep/site                                          verified=false
moved back from keep/site                                   verified=true
replaced by a new folder                                    verified=false
old one back after the new one went                         verified=true
renamed, chmod 0755 under the other name, renamed back      verified=false
copied (new folder with the same name)                      verified=false
```

## Findings

### F1 Medium: the admin's command is `./install.sh`, which a server installed with the one-line installer does not have

- **Where:** `web/src/lib/dns-help.ts:272-275` (`certificatesSetUp`). The command is shown by the Domains tab's notice and Always use HTTPS (`site-domains-api.ts:224,238`) and by the admin's Home "has no certificate" item (`shell/home-model.ts:411`).
- **What:**
  - `docs/installation.md` calls the one-line installer "the main way to install". It extracts the release into a `mktemp` folder and removes that folder at exit (`scripts/install/get.sh:232,241-244`).
  - install.sh is not one of the programs it installs: `PROGRAMS=(sifruno hostbroker hostsetup panelctl sifruno-files sifruno-update get.sh)` (`install.sh:27`).
  - So on such a server, `./install.sh` fails with "No such file or directory".
  - The guide's own way to run the installer again is get.sh: `sudo bash get.sh --version <tag> -- <install.sh options>` (`docs/installation.md:215-226`, "Update Sifruno, From the command line"). `/usr/local/lib/sifruno/bin/get.sh` is installed too.
  - `./install.sh` is right only for someone who still has the release folder from a manual install.
  - The old text had the same command, but this change rewrote the sentence to make it correct and kept the wrong command.
- **Reproduce:** see `repro-install.txt`:
  - `grep -n "^readonly PROGRAMS" scripts/install/install.sh` gives line 27, without install.sh.
  - get.sh lines 232 and 243 show `mktemp -d` and `rm -rf -- "$WORK"`.
- **Test that passes for the wrong reason:** dns-help.test.mjs "setting up certificates…" reads install.sh and the guide. It pins `^\./install\.sh …$` but never checks that install.sh exists on an installed server.
- **Fix:** name get.sh, as the guide does. For example:
  - after: "On the server, as root, run the installer again for the release this server runs (`sifruno --version`), with the options in /etc/sifruno/install-options and --acme-email:"
  - command: `bash /usr/local/lib/sifruno/bin/get.sh --version vX.Y.Z -- --acme-email YOUR-ADDRESS`
  - Or link "Update Sifruno, From the command line".

### F2 Medium: the admin's Home contradicts itself: Get started still promises a certificate

- **Where:** `web/src/lib/get-started.ts:219` and `:225` (`alwaysHttpsStep`).
- **What:** while `certificates_set_up` is false, the same Home shows both:
  - the new item "bare.example has no certificate: Certificates are not set up on this server, so the panel cannot get one…";
  - Get started's "Always use HTTPS": "4 websites send visitors to https://. 1 website follows once its certificate comes." (marked done). With no certificate on any website it says "No website has a certificate yet. X gets one by itself once its domain points at this server." Neither comes.
- **Reproduce:**
  - `feed-out.txt`, `off_list_admin`: `Get started always-https: done: 4 websites send visitors to https://. 1 website follows once its certificate comes.`
  - The builder's own screenshot `../after/shots/home-admin-1440-rtl-off.png` shows both on one screen.
- **Fix:** give `alwaysHttpsStep` the server's word (`certificatesOffOn(sites)`).
  - When it is off and some website lacks a certificate: "Certificates are not set up on this server, so websites without one get none", state todo, linked to that website's Domains and SSL tab (which shows the command).
  - Never "follows once its certificate comes".
  - Add a get-started test with `certificates_set_up: false`.

### F3 Low: "No certificate yet" stays beside "the panel cannot get one"

- **Where:**
  - `website-view.ts:32` (`certificateFact`): the website header's Certificate light, the Websites list rows (`WebsitesPage.tsx:483`), and the Domains tab's "Certificate for X" (`SiteDomains.tsx:441`).
  - `SiteDomains.tsx:338`: the Main domain card.
- **What:** the Overview's line now says "No certificate: … cannot get one", with no "yet". The header right above it, and three places on Domains and SSL, still say "No certificate yet".
- **Reproduce:** `feed-out.txt`, `off_read_admin_bare.example`: `header="No certificate yet"` with `overview https: No certificate: … cannot get one`. Builder's shots: `overview-admin-1440-off-bare.png`, `domains-admin-1440-off-bare.png`.
- **Fix:** `certificateFact(https, now, certificatesOff)` says "No certificate" when certificates are off, and SiteDomains.tsx:338 uses it.

### F4 Low: the command template can change the server's exposure if copied as shown

- **Where:** `dns-help.ts:274`.
- **What:**
  - `--panel-host panel.example.com` is in the command although only `--acme-email` turns on website certificates (`panel_unit`, install.sh:1995-1997).
  - On a server installed without --panel-host (the panel on loopback only), an admin who fills in YOUR-ADDRESS but keeps the rest gets:
    - a panel HTTPS listener on 0.0.0.0:8443 and phpMyAdmin on :8444, with a self-signed certificate for a name that is not theirs;
    - 8443 opened in a running firewalld.
  - The installer refuses `@example.com` addresses but not `panel.example.com` as a host (`panel_cert_names` only leaves it out of Let's Encrypt).
  - The template also leaves out `--public-ip` and `--no-firewall`. The guide says a run without `--no-firewall` opens ports in a running firewalld.
  - The "after" sentence does say "with the options it was installed with", which mitigates this. The placeholder YOUR-ADDRESS on its own fails safely (no "@", so the installer dies before changing anything).
- **Fix:** show only what certificates need on top of the recorded options, for example `… -- <the options in /etc/sifruno/install-options> --acme-email YOUR-ADDRESS`. Or keep `--panel-host` out of the template.

### F5 Low: odd and incomplete wording: "and an email address you read:"

- **Where:** `dns-help.ts:273`.
- **What:**
  - The phrase is cut from the installer's and the guide's "an (email) address you read at a domain you own" (install.sh:238/250, installation.md:150). It drops the part that matters: Let's Encrypt refuses example.com, .test and similar.
  - "(/etc/sifruno/install-options lists them)": the file holds `panel_host=…`, `acme_email=…`, `public_ip=…` and `firewall=no` lines (install.sh:2066-2079), not the flags. The admin has to translate `firewall=no` into `--no-firewall`.
  - A server installed before that file existed has none (installation.md:209).
- **Fix:** "an email address you read, at a domain you own (Let's Encrypt refuses example.com addresses)", and "(`cat /etc/sifruno/install-options` shows them: panel_host is --panel-host, firewall=no is --no-firewall …)".

### F6 Low: a customer whose folder changed gets two different next steps for one cause

- **Where:**
  - The new folder item and the Overview's serving line (`site-page.ts:210-212`; `home-model.ts:699`) say: "If it was only renamed or moved, rename that folder back to public_html in Files."
  - For the same website, the "certificate not renewed" notice and Home item say: "Next step: contact your host before then, and tell them the website's folder, public_html, was changed." (`dns-help.ts:339`; `home-model.ts:429-432`). So does the Overview's HTTPS line, through its "Open Domains and SSL" link.
  - Renaming the folder back fixes both: `folderRetry`, "Then the panel tries again by itself, within a week."
  - The comment at `site-page.ts:296-299` still says "Files is no step there: it does not rename, delete or change the permissions of public_html".
  - `home-model.test.mjs` enshrines "no Files link" on that certificate item.
- **Fix:** in the customer's folder-changed renewal notice: "If public_html was only renamed or moved, rename it back in Files; otherwise contact your host before then and tell them…", with a Files link when the session can open Files. Update the comment.

### F7 Low: "rename that folder back" does not cover a folder that was moved into another folder

- **Where:** `site-page.ts:211`.
- **What:**
  - The server's rename takes a full path, and moving back works (scratch test: `moved to keep/site` then back, verified=true).
  - But the Files Rename dialog takes a name only: `checkName` refuses "/" (files-api.ts:74). A folder moved to `keep/site` therefore needs a Move to the home folder and a Rename.
  - The Move dialog then says "It goes into public_html, so anyone may be able to open it" (`moveEffects`), which is true but surprising here.
- **Fix:** "If it was only renamed or moved, put it back in Files: move it to the home folder and name it public_html."

### F8 Low (pre-existing, now inconsistent with the new text): other installer commands

- `get-started.ts:75` still says `./install.sh --panel-host panel.example.com --acme-email you@example.com`. The installer refuses you@example.com (`acme_email_refused`, install.sh:261-281), and the command has F1's `./install.sh` problem.
- `dns-help.ts:101` (--public-ip): "run install.sh again with --public-ip …". Same F1 problem, and it drops the other options.
- **Fix:** one shared "run the installer again" phrase and command (certificatesSetUp, generalised) used by all three.

### F9 Low (pre-existing): the server's certificate alert gives DNS advice when certificates are off

- **Where:** `internal/alerts/checks.go:176`.
- **What:**
  - Every certificate finding ends "Open the website's Domains and SSL tab and check that its domains still point at this server."
  - It shows on Settings and goes to the admin's webhook. On Home, Home's own item replaces it (`covers`, home-model.ts:437-448), so it is not seen there.
  - With certificates off, this is the advice the new wording replaced everywhere else.
- **Fix:** give CertificateCheck the certificate-manager flag. Out of this slice: propose it.

### F10 Low (pre-existing, adjacent): an expired certificate on a website whose folder changed

- **What:**
  - The "expired" wording on the Overview, Domains (`alwaysHttps` expired) and Home (`check`) promises "The panel asks for a new certificate every few hours".
  - The broker refuses any certificate install while VerifySiteFiles fails: `store_certificate.go:83`, `s.native.Verify`.
  - The "ending" path names the folder as the cause; the "expired" path does not. This change added only the certificates-off case.
- **Reproduce:** `feed-out.txt`, `on_read_admin_folderexp.example` and `on_list_customer` (folderexp.example).
- **Fix:** add the folder cause to the expired branches (renewal.folderCause / folderChanged words).

### F11 Info: "this server" in customer words

- The customer's Overview and Domains and SSL say "Certificates are not set up on this server" and "Only your host can set up certificates on this server". The customer's Home says "your website's server".
- This is the existing convention on those tabs (renewal lines, alwaysHttps), but the builder's proof treats "this server" as admin wording on Home.

### F12 Info: grammar and layout of the inline command

- "N websites have no certificate" is followed by "so the panel cannot get one" (singular).
- The command sits inline in plain text on Home and in alwaysHttps.next: no `<code dir="ltr" translate="no">`, unlike the notice.
- alwaysHttps.next appends "." right after `YOUR-ADDRESS`. It wraps mid-flag ("--" / "acme-email") in `domains-admin-1440-off-bare.png`.

### F13 Info: the field means "a certificate manager is configured"

- That is not quite "this server can get certificates".
- With `--acme-email` but a broker client lacking the certificate operation, main.go:334-335 leaves certificates nil and logs why. The field is then false, and the advice "run the installer with --acme-email" would not help.
- Theoretical with the shipped broker. The doc text says "(installed without --acme-email)".

### F14 Info (process): not run on the dev VM

- No dev VM run, which AGENTS.md makes the definition of done for a slice.
- The proof is a browser against stand-ins, with only the websites answers coming from the real handlers.
- Not exercised end to end:
  - rerunning the installer to turn certificates on;
  - a customer's Files rename-back clearing site_folder_changed through the real broker (covered by the existing native test `TestSiteFilesAreTheTenantsToChange`, "public_html moved" and undo, and by my scratch test, but not end to end).

## Tests that pass for the wrong reason, and missing cases

- **dns-help.test.mjs "setting up certificates":** see F1. It checks the guide's wording but not that the command exists where it is shown.
- **TestWebsiteFilesPutARenamedSiteFolderBack:** sound for what it proves. It runs the real file helper in-process (`sitefiles.Serve` in the fixture), proves the API admits a rename onto public_html and that the inode is kept, and checks the 409/422/403 refusals.
  - It does not set or check site_folder_changed. That claim rests on hostaccounts' `TestSiteFilesAreTheTenantsToChange`, which site-page.ts does not cite.
  - It covers only same-parent renames; cross-parent is covered by my scratch test.
- **home-model.test.mjs:** asserts the folder-changed certificate item has no Files link (F6).
- **Missing:**
  - get-started alwaysHttpsStep with `certificates_set_up: false` (F2);
  - certificateFact or headerFacts with certificates off (F3);
  - a customer folder moved into a subfolder (F7);
  - expired plus folder changed (F10).

## Verified correct

### Contract

- Every Website read sets the field from `o.Certificates`:
  - `website()` at websites.go:661, used by the list (:560) and findWebsite (:618);
  - `partlyDeletedWebsite()` at :643, used by the list (:562) and findWebsite (:629).
- Every other answer that carries a Website starts from findWebsite's `site`:
  - the change handlers (`detail(ctx, site)`);
  - applyDomains (websites_domains.go:443 `updated := t.site`).
- No other struct or path builds a Website: `grep 'Website{'` shows only error returns.
- `certs != nil` is the same test websiteAliases uses to mark aliases "off" (websites_domains.go:174).
- main.go passes a nil interface when certificates are off (:330-342, :491-494) and starts `certificates.Run` when it is not (:532-534). So the field is true exactly when a website certificate manager is configured and running.
- No `omitempty`: `false` is always sent. TS keeps missing apart from false, and rejects anything that is not a boolean.
- Old-server fallback (field missing): the alias "off" rule. This is right because before the field an alias said off only when certs == nil. With no alias, it cannot tell, and says nothing.
- The panel and the API ship in one binary, so this fallback matters only for a stale tab or a dev proxy.

### Real answers through the panel's code

- Inputs: the builder's 30 answers plus my 18 (alias off/pending, partly deleted, folder changed plus expired, the domain-add POST answer).
- Fed to parseWebsite, parseWebsiteDetail, parseSiteDomains, certificatesOffFor, certificatesNotSetUp, site-page `certificatesOff`, healthChecklist, alwaysHttps, homeModel and customerHome: 0 misreads.
- All three parsers keep the field. The three "off" rules agree on every read.

### Sentences checked against the code

- "Certificates are not set up on this server, so the panel cannot get one": true. With certs nil, nothing obtains a certificate: the wizard gets nil, and there is no Run loop.
- "Websites then get certificates by themselves" and "the panel then gets a new one by itself": true once the domain reaches the server. acme.go `check` orders a first certificate for live sites without one, and renews expired ones as due.
- install.sh takes `--panel-host` and `--acme-email` (parse_args) and must run as root.
- A rerun rewrites the units and install-options from the options it was given, so options left out are dropped, as the guide says.
- `--acme-email` alone turns on website certificates (panel_unit).
- A changed unit restarts the panel (RESTART_NEEDED).

### Files claims

- A customer can rename a folder to public_html: `lockedFile(to, false)` allows it, the helper uses RENAME_NOREPLACE, and the inode is kept.
- The broker's `fileReady` checks only VerifyAccountIdentity, so Files works while site_folder_changed is set.
- site_folder_changed is computed fresh on every account list (store.go:1389) from VerifySiteFiles: dev+inode, owner, mode 0750, not a link. So renaming back clears it on the next read.
- A replaced or re-permissioned public_html is not fixable in Files:
  - delete, rename or chmod of public_html: 409;
  - the home's mode: 422;
  - the folder action: adminOnly, 403 (customer-routes.json:151).
- So "Only your host can make the website use public_html as it is now" is true. AdoptPublicHTML resets the mode to 0750.

### Permissions and UI rules

- Permissions:
  - No route or permission change.
  - The field is one server-wide boolean a customer could already infer from an "off" alias. Nothing sensitive.
- Customer strings:
  - None has install.sh, Settings, journalctl or `--acme-email` in it (feed-out.txt).
  - The customer's certificate items have no link.
  - The folder item links Files only when the session can open it (`link(site, "files")`).
  - The admin's links go to Domains and SSL, where the command is.
- No CSS changed (the diff is .ts only), so the logical-properties rule is not affected.

## Not run

- Nothing ran on the dev VM, no browser proof was re-run, and web/dist was not built.
- No installer was run.
- The real broker's file helper did not run as a site user: the fixture runs sitefiles.Serve as root in-process.
