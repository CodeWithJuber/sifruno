# Sifruno module for WHMCS

A WHMCS server module (provisioning module) for Sifruno. Each WHMCS service is one WordPress website on a Sifruno panel:

| WHMCS action | What the module does on the panel |
| --- | --- |
| Test Connection | Reads the list of websites with the API token. |
| Create | Starts the New website wizard (`POST /api/v1/websites/wordpress`) for the service's domain, with the client's email, a new 32-character WordPress admin password and the product's PHP version and its plan or disk limit. A plan the panel does not have is refused and nothing is created. |
| Suspend | Reads the website for its revision, then sets it to `suspended` with `expected_revision`. Visitors get 403. |
| Unsuspend | The same with `active`. |
| Change Package | Sets the new product's PHP version, then its disk limit, each with `expected_revision`. The same package again sends nothing. A smaller disk limit is refused before anything is sent, and a blank one leaves the disk alone. A product with a plan puts the website on the plan first (`POST /api/v1/websites/sites/{account_id}/plan`), then sets PHP; a website already on that plan is sent again only when it still has the plan's old limits, so limits an admin changed by hand are kept. This also holds after the plan is renamed on the panel while the product still has the old name. A product without a plan does not take the website off the plan it is on: the panel still shows that plan, and its limits stay, except for a larger disk limit the new product has. To take it off, choose Custom (no plan) for the website in the panel, on its Settings tab under Plan. |
| Terminate | Deletes the website, its database and its hosting account, with the service's domain as `confirm_domain` and `expected_revision`. |
| Usage update (daily cron) | Reads the list of websites once per server and saves each service's disk use, disk limit and this month's traffic in WHMCS. |
| Login to Panel (client area) | Asks the panel for a one-time link that signs the website's customer in, and sends the client there (`POST /api/v1/websites/sites/{account_id}/sign-in-link`). The link works once and for 60 seconds; it is never saved or logged. The module asks for it only when the service is Active, its account ID is saved on no other active or suspended service, and the panel's website has the service's domain. First it gives the website to the client's own customer login (`POST /api/v1/websites/sites/{account_id}/customer-login`), named `whmcs-<client ID>` with the client's name and email: the panel makes it on the first click and changes nothing after, and a client's services share it. If you move a service to another client, its website moves to the new client's login when that client first clicks; until then the old client's login still has it, so take it off under Customers if the old client must lose it at once. Until the client has set it up, the link opens the panel's setup page instead, where the client chooses a password and connects an authenticator app. If the panel will not use that login (the username is an admin's or one made under Customers, another token made it, or another login has the website), the module log says why and the client is told to contact support. |
| Admin service page | Shows the website's state, address, PHP version and disk quota, or the wizard job's progress or failure. |

It does not change a password: the client sets the panel's on the panel's setup page and WordPress's in WordPress. The module has not run inside a real WHMCS yet: [Tests](#tests) says what stands in for it.

The module calls the panel's API over HTTPS with an API token. It uses PHP's own curl and json extensions; there is nothing to install with Composer.

## What you need

- WHMCS 8 (7.2 or later works: the module saves its IDs as Service Properties) on PHP 8.1 or later, with curl and json.
- A Sifruno panel that serves HTTPS to the network: install it with `--panel-host NAME`, where NAME is the name WHMCS will use. It listens on port 8443. Allow the WHMCS server's address to that port in the panel server's firewall.
- An API token from the panel.

## Install

1. Copy the `modules/servers/sifruno` folder into the `modules/servers` folder of your WHMCS installation, so that WHMCS has `modules/servers/sifruno/sifruno.php`.
2. In the panel, open Security › API tokens and create a token named, for example, "WHMCS", with the access **Websites only — for WHMCS** (the preselected choice). If clients should open the panel from the WHMCS client area ("Login to Panel"), choose **Websites and client sign-in (for WHMCS)** instead: that token can open any of these customers' websites with that customer's full access, files and databases included, so give it only to a WHMCS you trust. A plain Websites only token gets 403 on that call, and the module says which access to choose. Each link is recorded on the panel's Activity page with the token's ID. It is shown once; copy it. Tokens last 90 days unless you choose up to 365, so note the date and replace it before then.
3. If the panel uses its own self-signed certificate (the default), copy `/var/lib/sifpanel/state/tls/panel-cert.pem` from the panel server to the WHMCS server, for example to `/etc/whmcs/sifruno-panel.pem`, readable by the user PHP runs as. The panel makes a new certificate when its host names change or 30 days before this one expires; copy it again then. With a certificate from a public authority (`--tls-cert`), skip this step.
4. In WHMCS, open System Settings › Servers › Add New Server:
   - Module: Sifruno.
   - Hostname: the panel's name, exactly as given to `--panel-host`. The certificate is checked against it.
   - Password: the API token (`sfr_` and 43 more characters). WHMCS stores server passwords encrypted.
   - Access Hash: the full path from step 3, or empty for a public certificate.
   - Port: leave it, for 8443, unless the panel uses another HTTPS port. Username: leave empty.
   - Click Test Connection.
5. Create a product (System Settings › Products/Services):
   - Details: tick Require Domain. The domain becomes the website's domain.
   - Module Settings: Module Name Sifruno, the server group with the panel, and the PHP version. Choose when to set up; "as soon as the first payment is received" works.
   - Disk limit (MiB): leave blank for 1024 MiB (1 GiB), or enter a whole number from 1024 to 1048576. For larger limits, update the panel first: older panels refuse `quota_mib`. Changing this setting applies to new websites; one that exists changes when WHMCS runs Change Package for its service.
   - Plan: leave blank to use the disk limit above, or enter the name of a plan as the panel shows it under Customers, Plans. The plan sets the disk, process, memory, CPU and disk-speed limits, and the disk limit setting is then not used. A panel without plans refuses it and creates nothing.
6. Optional: on the product's Custom Fields tab, add two text fields, `Sifruno account ID` and `Sifruno job ID`, with Admin Only ticked. The module keeps the website's IDs in them. If they do not exist, WHMCS creates them the first time the module saves a value.

The client sees the WordPress login as the service's username and password. To send it, use `{$service_username}` and `{$service_password}` in the product's welcome email. WordPress's admin is at `/wp-admin/` on the domain.

## How Create works

Creating a website is a panel job that takes minutes: the hosting account, the web server, the certificate, the database and the WordPress install. The panel allows a job up to 15 minutes.

WHMCS runs Create inside a payment gateway's callback, an admin's browser request or the cron. The first two give up long before the job ends, and a gateway whose callback times out sends it again. So Create does not wait for the job:

1. It starts the job. A refusal, such as a domain that already has a website, is shown at once.
2. It saves the WordPress login on the service, then the job ID.
3. It follows the job for 15 seconds, so a job that fails early is shown as a failed Create.
4. It returns success while the job runs on.

After that, every action finds the website by the account ID or job ID this service saved. Suspend, Unsuspend and Terminate never act on a website matched by domain alone, because another service may own it; a repeated Create finds what this service already started and starts nothing. While the job still runs, or after it failed, the action and the admin service page say so. A job that fails after Create returned leaves the service Active in WHMCS with no website: the admin service page shows the panel's reason. Fix the cause, then run Create again.

The panel builds one website at a time. An order that arrives while another website is being built fails with "Another website is being created right now"; run Create on that service again a few minutes later.

## Changes and revisions

Suspend, Unsuspend, Change Package and Terminate send the revision the panel showed with each change. If someone changed the website in between, the panel answers 409 and changes nothing; the module reads the website again and retries, three tries in all. A change may take the panel up to 11 minutes; the module waits that long for its answer.

## Usage

WHMCS's daily cron runs the module's usage update once for each Sifruno server. The module reads the panel's list of websites once and writes, for each Active or Suspended service on that server:

- **Disk usage** and **Disk limit** in MB. A website without a quota shows 0, which WHMCS shows as unlimited.
- **Bandwidth usage**: what the website served this month, in MB, counted from its access log by the panel. Headers are not counted, and the month follows the panel server's clock. While the panel is still counting older log lines, the number is lower than the real total; it is saved anyway and grows on the next runs.

The bandwidth limit is not changed: the panel cuts nothing off. A plan there can name its traffic for a month, which only the panel's own alerts use. A service is matched to its website by its `Sifruno account ID` field only, never by domain, so a service without that field keeps its old numbers. When the panel's account service is too slow to report usage, the panel lists its websites without it: if no website has usage, the module changes nothing and reports an error; a service whose website alone has none keeps its old numbers. The next daily run tries again. The numbers show on the client's and admin's service pages and feed overage billing if the product uses it.

## Logs and secrets

Every call to the panel goes to WHMCS's module log (System Logs › Module Log, with module logging on): the method, the path, the JSON sent and the answer. The token is never in it, the WordPress password is replaced by `********`, and both are also on logModuleCall's list of values to mask. Error messages never contain them.

Certificates are always verified, and the module only speaks HTTPS. There is no setting to turn verification off.

Create a "Websites only" token for WHMCS (or "Websites and client sign-in" if clients sign in to the panel from the client area; it adds only the sign-in link call and the call that makes the client's customer login). It can make only the calls this module makes: list and read websites, read a creation job, create a WordPress website, and suspend, resume, change PHP, resize, put on a plan or delete a website. The panel refuses everything else with 403, so a token taken from WHMCS cannot reach backups, files, databases, customers or the rest of the panel. A "Full admin access" token also works, but can do everything an admin can do in the API except sign in and manage tokens. Keep the token only in the server's Password field. To stop WHMCS using it, revoke it in Security › API tokens.

## When something fails

| Error starts with or contains | What happened | What to do next |
| --- | --- | --- |
| "The server's Password field does not hold a Sifruno API token" | The Password field is empty or not a token. Nothing was sent. | Paste the token from Security › API tokens into the server's Password field. |
| "The panel refused the API token" | The panel answered 401: the token is wrong, expired or revoked. | Create a new token in the panel and replace it in WHMCS. |
| "The panel's HTTPS certificate could not be verified" | The certificate is self-signed and the Access Hash file is missing or old, or the Hostname is not a name the certificate is for. | Copy the current `panel-cert.pem` to WHMCS, put its path in Access Hash, and use the `--panel-host` name as Hostname. |
| "The panel does not answer for the host name" | The panel answered 421: the Hostname is not one of its `--panel-host` names. | Use one of those names, or run the installer again with this name added to `--panel-host`. |
| "Nothing answered at" or "HTTPS could not be set up" | The panel is not listening there, or a firewall blocks WHMCS. | Check the Port, that the panel runs with `--panel-host`, and the panel server's firewall. |
| "Another website is being created right now" | The panel builds one website at a time. | Run Create again when the other website is done. |
| "already belongs to the hosting account" | The domain already has a website on the panel. | Use another domain, or delete that website first. |
| "does not record which website on the panel is its own" | The service's `Sifruno account ID` field is empty or names no website, and the module does not guess by domain. Nothing changed. | As a panel admin, open **Websites** and select the service's website. Check the domain and hosting account. Under **Overview › Details › Technical details**, choose **Copy account ID**. Paste it into the service's `Sifruno account ID` field in WHMCS, save and retry the action. |
| "Creating the website failed on the panel" | The wizard job failed. The message has the panel's what, why and next step, and the job ID. | Follow the panel's next step, then run Create again. |
| "The website is still being created" | The job has not finished. | Wait, then try again. The admin service page shows the step it is on. |
| "The panel has no website for" (on the admin service page) | No website has this domain, and no job for it is kept. | Check Websites in the panel. If it was deleted there, set the service's status in WHMCS by hand. |
| "This website changed after the page loaded it" | Three tries in a row met a change from someone else. | Check the website in the panel, then try again. |
| "Could not import disk and traffic usage" | The daily usage update could not read the panel, the panel listed its websites without usage, or WHMCS could not save some services' numbers (the message names them). | For a panel error, follow the rows above. Otherwise check the panel's account service or the WHMCS database; the next daily run tries again. |
| "WHMCS did not save its WordPress login" | The website is being created, but WHMCS refused to store the login. | Do not run Create again. When the website is ready, set a new WordPress password in WordPress and put it in the service's Password field. |

## Tests

`php integrations/whmcs/tests/run.php` runs every module function against a stand-in panel (`tests/mock-panel.php`, served by `php -S` behind a small TLS proxy with a self-signed certificate). The stand-in checks the bearer token, the panel's strict JSON rules, `expected_revision` and the panel's two problem JSON shapes. `tests/stubs.php` stands in for WHMCS's own functions, and `tests/stubs-db.php` for the service query and `tblhosting` update the usage update makes; they record what the module logs and saves; the runner checks that no token or password is in any of it. It needs the PHP CLI with curl, json and openssl, and the `openssl` command.

`scripts/devvm/proof.sh whmcs-module` runs the module with the dev VM's lsphp PHP CLI against the real panel and broker, with the same stubs in place of WHMCS. It passed on 2026-12-26 with every action in the table above ([transcript](../../docs/proofs/whmcs-module-vm/transcript.txt)): 63 checks. It did not change the PHP version, and the traffic it read was 0, because nobody had visited the website.
