# Sifruno server manager for FOSSBilling

A server manager for [FOSSBilling](https://fossbilling.org). Each hosting order is one WordPress website on a Sifruno panel:

| In FOSSBilling | What the manager does on the panel |
| --- | --- |
| Test connection | Checks its records folder and reads the list of websites with the API token. |
| Activate an order | Starts the New website wizard for the order's domain, with the client's email, the hosting plan's PHP version and its panel plan or disk limit. |
| Suspend, unsuspend | Sets the website to `suspended` (visitors get 403) or `active`. |
| Change hosting plan | Applies the new plan's panel plan or disk limit, and its PHP version. Only what differs is sent. |
| Cancel an order | Deletes the website, its database and its hosting account. |
| Uncancel | Makes a new, empty website. |
| Synchronize | Reads the website and reports what is wrong with it. Changes nothing. |
| Login to Control Panel (client area) | Sends the client to a one-time sign-in link for this website. |

## What you need

- FOSSBilling 0.8.9, the release the manager was written for, on PHP 8.3. It has not run inside a real FOSSBilling yet: [Tests](#tests) says what stands in for it. Nothing to install with Composer; the manager uses FOSSBilling's HTTP client.
- A Sifruno panel that serves HTTPS to the network: install it with `--panel-host NAME`, the name FOSSBilling will use. It listens on port 8443. Allow the FOSSBilling server's address to that port in the panel server's firewall.
- An API token from the panel.

## Install

1. Copy [`library/Server/Manager/Sifruno.php`](library/Server/Manager/Sifruno.php) to `library/Server/Manager/Sifruno.php` of your FOSSBilling installation.
2. In the panel, open Security › API tokens and create a token with the access **Websites only**. If clients should open the panel from FOSSBilling's client area, choose **Websites and client sign-in** instead: that token can open any of these websites with the customer's full access, files and databases included, so give it only to a FOSSBilling you trust. Tokens expire (90 days unless you choose up to 365), so note the date.
3. If the panel uses its own self-signed certificate (the default), copy `/var/lib/sifpanel/state/tls/panel-cert.pem` from the panel server to the FOSSBilling server, readable by the user PHP runs as. The panel makes a new one when its host names change or 30 days before it expires; copy it again then. With a certificate from a public authority, skip this step.
4. In FOSSBilling's admin area, open **Hosting Plans and Servers** and add a server:
   - Server Manager: **Sifruno**.
   - Hostname: the panel's name, exactly as given to `--panel-host`. The certificate is checked against it.
   - API token: the token from step 2.
   - Panel certificate file: the full path from step 3, or empty. FOSSBilling keeps the old value when a field is left blank, so enter `none` to clear it.
   - Connection Port: blank for 8443.
   - FOSSBilling also asks for an IP and name servers; the manager does not use the name servers, and uses the IP only when Hostname is empty.
   - Test the connection. "Use Secure Connection" and "Verify TLS Certificate" change nothing: the manager always uses HTTPS and always verifies the certificate.
5. Add a hosting plan, then a hosting product that uses the server and the plan.

FOSSBilling's web server and its cron job must run as the same user, because both read and write `data/sifruno` (see below).

### The hosting plan

| Field | What it does |
| --- | --- |
| Parameter `sifruno_plan` | The name of a plan as the panel shows it under Customers, Plans. The plan sets all the limits, and Disk Quota is not used. |
| Disk Quota | Without `sifruno_plan`: the website's disk limit, a whole number from 1024 to 1048576 MB (read as MiB). Blank or `unlimited` leaves the panel's default (1 GiB). FOSSBilling fills a new plan with 1048576, which is 1 TiB: change it. |
| Parameter `php_version` | `8.1`, `8.2`, `8.3` or `8.4`. Without it a new website gets 8.3, and a plan change leaves PHP alone. |

Bandwidth and the other limits of a FOSSBilling hosting plan are not sent to the panel.

## How the manager knows which website is whose

FOSSBilling stores only a user name and a domain for a server manager, and an admin can change both without the manager being asked: by editing the user name, or by changing either on an order that is suspended, cancelled or past its expiry date. So the manager never picks a website by its domain:

- It makes a random user name (`sfr` and 24 hex digits) for each order.
- It keeps one record per user name in `data/sifruno/`: the domain, the panel's job and the website's account ID.
- It changes or deletes a website only when the user name has a record, the order's domain is the record's, and the panel's website has that account ID and that domain.

When any of that does not hold, it changes nothing and says why.

**Back up `data/sifruno` with FOSSBilling's database, and move it with FOSSBilling.** It holds no secrets. Without a record, the manager will not touch that order's website.

The user name is not a login anywhere, and the password FOSSBilling shows for the order is unused.

## Creating a website

Creating a website is a panel job of several minutes. FOSSBilling activates orders inside payment callbacks and browser requests, so the manager starts the job, follows it for 15 seconds to catch an early failure, and returns. **The order shows Active while the website may still be building.** Synchronize shows the current step, or why the job failed; after a failure, cancel the order and uncancel it.

The panel builds one website at a time. An order that arrives while another website is being built fails with "Another website is being created right now"; activate it again a few minutes later.

FOSSBilling keeps no password for a hosting account, so nobody is told the WordPress admin password. The client opens `/wp-admin` on the domain and uses **Lost your password?** with their email address; that needs the server to send email. The admin user name is the first part of the domain, letters and digits only.

## Signing in to the panel

FOSSBilling gives a manager no client ID, so each order gets its own panel login, `fb-` and 24 hex digits, with access to that website alone. A login shared by email address could hand a website to whoever has that address next. On the first click the client chooses a password and connects an authenticator app; later clicks sign them in. A client with two websites has two logins, and each counts toward the panel's limit of 500 customer logins.

The client sees only "Contact support" when the link cannot be made; the reason is in FOSSBilling's log.

## What does not work

- Changing the password, user name, domain or IP from FOSSBilling: refused. Set a panel password through the sign-in link and the WordPress one through WordPress.
- Reseller accounts: refused. Turn "reseller" off on the product.
- Importing an existing website into an order: the manager has no record for it and refuses to act on it.
- FOSSBilling does not call the manager when the hosting plan of a suspended or expired order changes, so the website keeps its old limits. Change the plan back and forth once the order is active.
- No disk or traffic usage is reported to FOSSBilling.
- The welcome email has no WordPress password.

## When something fails

FOSSBilling shows the message to the admin and logs what the manager did.

| Message contains | What happened | What to do next |
| --- | --- | --- |
| "API token field does not hold" or "refused the API token" | The token is missing, wrong, expired or revoked. | Create a new token and put it in the server. |
| "may not sign clients in" (in the log) | The token is Websites only. | Use a token with "Websites and client sign-in". |
| "certificate could not be verified" | The certificate file is missing or old, or the Hostname is not a name the certificate is for. | Copy the current `panel-cert.pem`, and use the `--panel-host` name. |
| "does not answer for this host name" | The Hostname is not one of the panel's `--panel-host` names. | Use one of those names. |
| "Nothing answered at" or "HTTPS could not be set up" | Wrong port, panel not listening, or a firewall. | Check the port and the panel server's firewall. |
| "did not answer within" | The connection broke. The change may still finish. | Check the website in the panel before trying again. |
| "Another website is being created" | The panel builds one at a time. | Activate the order again later. |
| "already belongs to the hosting account" | The domain already has a website. | Use another domain, or delete that website in the panel first. |
| "still being created" | The job has not finished. | Wait, then try again. |
| "Creating the website failed on the panel" | The job failed; the message has the panel's reason. | Fix the cause, cancel the order, then uncancel it. |
| "was deleted in the panel" | Someone deleted the website there. | Cancel the order. |
| "has no record for the user name" | `data/sifruno` lost the record, or the order was not made by this manager. | Restore the record (below), or manage the website in the panel and delete the order with "force delete". |
| "was made for" or "now has the domain" | The order's domain and the website's differ. | Set the order's domain back, or manage the website in the panel. |
| "does not know the website" or "does not show the website" | The server points at another panel, or the website and its job are gone. | Check the Hostname and Websites in the panel. If it is gone, delete the order with "force delete". |
| "the answer never came" | A creation may or may not have happened. | Repair the record (below). |
| "cannot shrink it" | The new plan has a smaller disk. | Keep the disk at least as large. |
| "data/sifruno" | The folder cannot be read or written. | Give the user that runs FOSSBilling's PHP and cron access to it. |

"Force delete" removes the order in FOSSBilling even though the manager refused. It deletes nothing on the panel for certain, so check Websites there afterwards.

### Repair a record

A record is `data/sifruno/<user name of the order>.json`, owned by the user PHP runs as, mode 0640.

**"The answer never came".** Look for the domain under Websites in the panel. If the website that was just asked for is there, delete it there. Then set `"state": "cancelled"`, `"job_id": null` and `"account_id": null` in the record and activate the order again. A first activation that failed this way leaves the order without a user name: just delete the website if it was built, and activate again.

**A lost record.** First make sure the website is this order's: check its domain and owner in the panel. Under the website's **Overview › Details › Technical details**, choose **Copy account ID**. Then write:

```json
{
  "state": "made",
  "domain": "example.com",
  "job_id": "00000000000000000000000000000000",
  "account_id": "the account ID you copied"
}
```

The domain is the order's, in lower case. `job_id` is in FOSSBilling's log ("started website job ... for example.com"); if it is not, keep the zeros, and remove such an order with "force delete" should the website ever be deleted in the panel.

## Tests

`php integrations/fossbilling/tests/run.php` runs the manager against the WHMCS module's stand-in panel (`integrations/whmcs/tests/mock-panel.php` behind a TLS proxy), with `tests/stubs.php` in place of FOSSBilling's classes. With `FOSSBILLING_DIR` set to an unpacked FOSSBilling release, it uses that release's own `Server_Manager`, value classes and HTTP client instead. It needs the PHP CLI with curl, json and openssl, and the `openssl` command.

`scripts/devvm/proof.sh fossbilling-module` runs the manager with the dev VM's lsphp PHP CLI against the real panel and broker, with the stubs in place of FOSSBilling. It passed on 2026-12-26 ([transcript](../../docs/proofs/fossbilling-module-vm/transcript.txt)).
