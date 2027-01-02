#!/usr/bin/env bash
# Builds what a proof needs, copies it into the running dev VM, runs the
# guest-side script there and saves its transcript. Exit status is the
# guest script's: zero only when every check passed.
set -euo pipefail

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO="$(cd "$HERE/../.." && pwd)"

# The proofs' panels are on this computer, under names that end in .test,
# which no DNS server knows. A browser that takes a proxy from the
# environment must not send those names to it.
export NO_PROXY="${NO_PROXY:+$NO_PROXY,}.test" no_proxy="${no_proxy:+$no_proxy,}.test"
OUT="${SIFRUNO_PROOF_OUT:-$REPO/artifacts/devvm}"

usage() {
  cat <<'USAGE'
usage: proof.sh broker-sftp [extra-accounts] | wordpress-ols | migrate-verify | migrate-cpanel [whm|cert|archive|php] | migrate-directadmin | migrate-cyberpanel | migrate-plesk | migrate-mail [whm|file] | broker-web | broker-wordpress | broker-site-actions | site-domains | domain-certificates [hour] | files | backups | locked-backups | lost-server | broker-isolation | account-limits | site-tools | wordpress-wizard | wordpress-updates | wordpress-login | staging | copy-live | phpmyadmin | whm-token | whmcs-module | fossbilling-module | panel-shell | panel-screens | plans | admins | customer-login | customer-people | servers | customer-resellers | reseller-websites | several-websites | website-use | services | try-again | git-deploy | git-previews [OLD-HOSTBROKER] | terminal | mcp | container | folder-guard | translations | white-label | status-page | panelctl-websites | apps | installer-sshd | create-recovery | device-change [OLD-HOSTBROKER] | htaccess-reload | dns | dns-import | customer-mail-dns | email-health | dnssec | email | outgoing-email | mail-auto | mail-queue | ai-help | aihelp-auto | webhooks | webmail | web-user | temporary-https | update-rollback | update-failed | uninstall | security-ban [panel-install] | update-release OLD.tar.gz vX.Y.Z | admin-reset | security-waf | own-certificate | security-malware | security-advice
  broker-sftp   Proof 2: the root broker creates a regular Linux user and the
                user signs in over SFTP with a broker-managed key. With
                extra-accounts (for example 105) it also creates that many
                more accounts to show the old 100-account bound is gone.
  wordpress-ols Proof 1: the broker creates an account, olsweb renders the
                OpenLiteSpeed config, WP-CLI installs WordPress as that user,
                and the site runs in a namespace container under a quota.
                Run broker-sftp first; this proof reuses its broker state.
  migrate-verify
                Proof 3 rehearsal: the .htaccess scan sends an Apache site
                with a password folder to the Compat tier, and migrate verify
                keeps the cutover gate closed against a copy on a website the
                broker makes on OpenLiteSpeed (where the folder opens) and
                opens it against an Apache copy.
  migrate-cpanel
                Migration v1 against a cPanel stand-in (a Podman container
                with sshd, MariaDB, Apache and stub whmapi1/uapi scripts; not
                cPanel): the panel connects with a new key, the host key is
                confirmed by fingerprint, discovery lists the accounts, a
                WordPress site moves with its files, database (same user and
                hash), PHP version and cron, previews on this server and
                passes verify; marking it ready names the DNS records; the
                key leaves both servers; a site with a password folder is
                refused before anything is made; a failed copy removes the
                account it made; a tenant's link to /root or hard link to a
                root-only file brings nothing of /root; no password is in
                process arguments. With whm, the WHM login path instead
                (D-0005): the stand-in's cPanel tools refuse over SSH, a
                WHM API stub on port 2087 lists the accounts and adds the
                key, one site moves, and the key goes; plus the classified
                errors of a cPanel tool over SSH and of a WHM that prints no
                JSON. With cert, the old sites serve https with certificates
                from a throwaway CA: two moves copy them (one over SSH, one
                with the WHM login) and answer https at once, and an expired
                one is not copied while its move finishes. With archive,
                the stand-in makes backup files of two accounts in the
                layout cPanel documents (a pkgacct stand-in, not cPanel),
                each is uploaded through the panel and moved, and a file
                that climbs out of its folder or is not a backup is refused.
                With php, four more old sites run PHP 7.4, 8.0, 8.1 and 8.2
                (Remi's PHP-FPM): the summary says none is installed here,
                7.4 and 8.1 move with their version installed through the
                broker first and phpinfo() saying the old site's version,
                8.0 moves onto the nearest installed version with a note
                that keeps cutover locked, an admin installs 8.4 on the
                Settings route, and a version off the list is refused.
                KEEP_STANDIN=1 keeps the stand-in for screenshots.
  migrate-directadmin
                A backup file in DirectAdmin's user backup layout, as public
                pages give it, made by a stand-in (not DirectAdmin) with a
                real MariaDB dump: uploaded through the panel, the site moves
                with files, database, hash and cron. It is a .tar.zst, as
                DirectAdmin writes by default; half of it, a climbing name
                and a file of neither kind are refused.
  migrate-cyberpanel
                A website backup in CyberPanel's layout, as its public source
                gives it, made by a stand-in (not CyberPanel): a WordPress
                site with a random database name and a second domain is
                moved and served; a protected website is refused.
  migrate-plesk
                A subscription backup in Plesk's layout, as its public pages
                and schemas give it, made by a stand-in (not Plesk): a
                WordPress site in httpdocs, whose database has a name of its
                own, is moved and served with a protected folder and a
                scheduled job; a protected website, an incremental backup and
                a part of a backup are refused.
  migrate-mail  Run email and dns first: they set the mail server and
                PowerDNS up. The mailboxes of a website moved here from a
                cPanel stand-in (not cPanel), with their old passwords: a
                browser on this host moves the website, turns email on, and
                on the card "Bring mailboxes from the old server" connects,
                sees three mailboxes, gives the suspended one a new password
                and makes them here. A mail program then signs in with the
                old passwords, a weak one too; wrong passwords and the text
                of each hash are refused; no password or hash is in the
                broker's or the panel's state, the journal, systemd-cgls, a
                process's arguments or the panel's answers. The card copies
                the old mail, which is compared with the old server's; Stop
                and a killed broker cut a copy off, and one more message
                comes along with the next. The domain's MX record goes from
                the old server to this one, and Finish removes the keys and
                leaves the mail. Another mailbox comes after that; Disconnect
                removes the key from the old server; and deleting the website
                removes what was kept. With whm, a shorter run with the WHM
                login instead: the stand-in's cPanel tools refuse over SSH, a
                WHM API stub answers on port 2087, the page asks about its
                certificate, and the mailboxes come and their mail is copied.
                The panel is started again meanwhile, so that it has no login
                any more: the copy goes on, and signing in to WHM again gives
                the login back to the same connection. After another start
                the page that moves a website asks for the login too, and
                after one more Copy new mail and Finish need no login.
                With file, a shorter run for when nobody can sign in to the
                old server: a backup file of the account, made by GNU tar in
                the layout cPanel documents, is uploaded on the page. Half a
                file and a stopped upload leave nothing; the mailboxes come
                with their old passwords and their mail; a second file with
                two more messages brings those two; and Finish deletes all
                that was unpacked.
                Needs Node and Playwright's Chromium (or
                SIFRUNO_PROOF_CHROME).
  broker-web    The broker's web operation: OpenLiteSpeed may read the home,
                a quota is set, the vhost is rendered, tested and reloaded,
                a rejected config changes nothing, a symlinked public_html is
                refused, and delete takes the site out first.
  broker-wordpress
                The WordPress install: dbhost creates the site's database,
                the broker runs WP-CLI as the site user with the passwords
                on stdin, and the site serves WordPress.
  broker-site-actions
                The site page's changes at the broker: PHP 8.3 to 8.4 (it
                installs LSPHP 8.4 if missing), suspend (403 from the broker's
                own empty folder, no /home path in the vhost), a second
                suspend, resume, and delete.
  site-domains  A site's other domains and redirects: an alias and another
                registered domain serve the site, a path redirect answers 301
                with its Location, www redirects to the bare domain with its
                path kept (ACME challenges excepted), another account cannot
                take a domain, config-injection attempts are refused, one
                certificate from Pebble names every domain that points here
                (a domain left out of /etc/hosts stays http), a suspended
                site answers 403 and redirects nothing, and a removed alias
                leaves the listener and the next certificate.
  domain-certificates
                The panel, the broker and Pebble with its waits on: a website
                gets a second domain, and a third while the certificate for
                the second is being made. The certificate goes on the website
                all the same, and the log names the time at which the third
                is asked for. With hour, the script waits for that time and
                sees the third domain answer over https by itself.
  files         The file manager at the broker: the helper runs as the site's
                user in its slice with no new privileges, an upload lands
                owned by that user and counts against its quota (an upload
                over it is refused, leaving nothing), a link to /etc/shadow
                is listed but never read, an edit of index.php changes what
                the site serves (a stale save is refused), and deleting a
                folder with links inside leaves their targets alone.
  panelctl-websites
                Websites from the command line: with a new panel and the real
                broker, panelctl makes a PHP website with a database from a
                password file and waits for it, the site answers, it is listed
                and backed up, restored, suspended and deleted, and what the
                panel refuses is refused. A customer gets a login for it the
                same way, sets it up and signs in, and loses it again. Run
                backups first where the VM has no restic.
  backups       Website backups with restic, off the server: an SFTP user
                on the VM stands in for the storage server (a wrong host
                key is refused), a WordPress site is backed up, its files
                deleted and a table dropped, both restored, the site serves
                its title again, a restore of the database alone leaves no
                later page in the page cache, the restore drill passes, and
                no password is in any process's arguments.
  locked-backups
                Backups this server cannot delete: a second account on the
                VM, reached over SSH, is the storage, with the panel's own
                lines. Keys that open SFTP, a shell or a deleting rclone are
                refused, and so is a folder that is a home or holds one; then a website is backed up, listed, restored and
                drilled; root with the server's key and password tries to
                delete the backups in every way it has, and none goes; the
                check says Not locked and Not known when that is so; a lock
                left by a killed restic stops no backup; the clean-up on the
                storage removes an old backup and no newer one.
  lost-server   Losing the server: an old server (a broker with its own
                state folder) backs up a WordPress site whose database has a
                view, trigger, function, procedure and event, and copies its
                own settings to the storage; it is removed, and a new empty
                one opens the storage with the saved password, restores the
                site into a new account and fetches the copy.
  panel-screens The panel's newer screens in a browser against the real
                broker, at desktop and phone width: disk and connection
                limits, a DNS zone answered by PowerDNS (run dns first) and
                the server's DNS page that lists it, its Certificates page,
                email on Stalwart (after email has set it up): turned on, a
                mailbox made and its records written into that zone, a
                message read with its password, a forwarder and a catch-all
                made and gone with their mailbox, turned off; customer logins, backup storage, a copy of the server's own
                settings, a website deleted and brought back from its old
                backup, Activity, and a new, empty panel that takes the
                records from that copy. Needs Node and Playwright's Chromium
                (or SIFRUNO_PROOF_CHROME).
  broker-isolation
                A tenant renames its own public_html: only its account is
                marked; another account still changes PHP (8.4, installed if
                missing), is suspended and resumed, also when its change
                rewrites the tenant's vhost; the operator suspends the tenant
                (403), uses its new public_html (a link is refused), resumes
                it, and deletes it after the tenant changed its home's mode.
  account-limits
                Per-account process, memory, CPU and disk limits: this release's
                installer steps (pam_limits nproc for the account UIDs,
                OpenLiteSpeed cgroups 1), the broker's slice drop-in at
                create and plan change (also of an active slice), a runuser
                session in the user slice with TasksMax set, a tenant's fork
                loop stopping at the limit, the site's lsphp in its slice
                with its rlimits read from /proc, the delete of an active
                site while a fork loop runs, and a tenant's dd held to the
                slice's io.max, also after the broker restarts.
  web-user      Websites follow the user OpenLiteSpeed's workers run as
                (workerUser, from 1.9.6): with a broker that gives access to
                `user` a website answers 403, a broker started with the
                user the installer finds makes every website answer 200, a
                second start touches no folder, and a config without the
                line works as before. Needs OpenLiteSpeed 1.9.6 or later,
                installed afresh.
  temporary-https
                https for a website without a certificate, as a move gives
                it before DNS changes: OpenLiteSpeed answers with its own
                self-signed certificate, http is not redirected, suspend and
                another domain follow, a real certificate takes over, and a
                deleted website leaves no vhost folder, logs or page cache.
  site-tools    A site's scheduled jobs, logs and usage at the broker: a job
                the broker writes runs as the site's user, in its user slice,
                under the limits.d nproc, within two minutes, and a job with
                % is refused; the job list says how the last run of a job
                that works, fails or is killed ended, also with the disk
                limit used up, and a crontab from the release before runs on;
                the access log tail shows a request just made;
                disk use grows after the user writes a file and traffic after
                requests; delete takes the crontab and the traffic counter.
  wordpress-wizard
                The New website wizard end to end: the panel runs as sifpanel
                with the broker and the MariaDB option file, a browser on this
                host signs in and creates a WordPress site, follows the job to
                the last screen, and the VM checks the site it made, over
                https with a certificate from the VM's Pebble test CA. Needs
                Node, Playwright's Chromium (or SIFRUNO_PROOF_CHROME) and the
                web packages.
  phpmyadmin    One-click phpMyAdmin: this release's installer step runs twice
                (the second changes nothing) and OpenLiteSpeed serves
                phpMyAdmin on 127.0.0.1:8090 only; the panel (a proof build
                whose temporary users last 2 minutes) runs as sifpanel with
                its HTTPS listener and phpMyAdmin's own HTTPS origin on
                another port; a browser on this host makes two PHP sites with
                a database each, clicks Open phpMyAdmin on the first one's
                Databases page and lands in phpMyAdmin on its own origin,
                signed in, listing that site's database and not the other's;
                the panel no longer serves phpMyAdmin and refuses its API to
                phpMyAdmin's origin; the used link is refused; the admission
                cookie alone works until the temporary user expires; the VM
                checks the user's grants, that its password is in no process
                argument or log, and that the sweeper drops it. Needs
                Node, Playwright's Chromium (or SIFRUNO_PROOF_CHROME) and the
                web packages, and files.phpmyadmin.net from the VM.
  wordpress-updates
                Check for updates and Update all on a website's page: the
                wizard makes a WordPress website, an old Classic Editor is put
                in it as its own user, and a browser updates it. The VM checks
                the version, the files' owner, that WP-CLI ran as that user
                and never as root, that the website still answers and nothing
                is left behind. Then an update whose download fails shows the
                page's words; one update brings an old WordPress, theme and
                plugin up to date on a website without an administrator; and
                a check of a suspended website says so. Stops itself after 35
                minutes and deletes its website. Needs Node, Playwright's
                Chromium (or SIFRUNO_PROOF_CHROME), the web packages and the
                internet from the VM.
  wordpress-login
                WordPress admin, signed in: the wizard makes a WordPress
                website and a PHP website, and one press on the website's
                page opens wp-admin in a new tab, in a real browser. From
                outside the VM the same link is tried again, changed, after
                its minute, on the other website and twice at once. Then a
                choice between two administrators, a WordPress that breaks,
                one that hangs, an address that is not the website's, a
                suspended website, a customer, and a plan without it. An
                unused link's page goes after the broker started again. At
                the end no such page is left, plugins, files and passwords
                are as before, and no link's secret is in the website's
                access log or any other. Stops itself after 60 minutes and
                deletes both websites. Needs Node, Playwright's Chromium (or
                SIFRUNO_PROOF_CHROME), the web packages and the internet
                from the VM.
  staging       A test copy of a WordPress website: the wizard makes one on a
                plan, it gets a post with a picture, a user, a plugin and a
                setting with its address, and the admin makes its copy in a
                browser while the website is asked for its page every second.
                Both answer with their own addresses, and the copy's database,
                files and pages hold none of the website's; they share no
                password or key; the copy asks search engines to stay away,
                runs no timed jobs and holds its mail; a post on one is not on
                the other. Refused are an address the website or another one
                has, more files than the plan gives, and a reseller at its
                number of websites. The Panel helper is restarted in the
                middle of another copy, of which nothing stays. Stops itself
                after 75 minutes and deletes its websites. Needs Node,
                Playwright's Chromium (or SIFRUNO_PROOF_CHROME), the web
                packages and the internet from the VM.
  copy-live     A test copy of a WordPress website is put live over it: without
                backup storage it does not start, and the page says how to set
                it up. With "Everything" the website shows what was changed on
                the copy, and with "Files only" it keeps its database and its
                uploads. It answers 503 only meanwhile, and keeps its address,
                wp-config.php, folder and search engine setting; nothing of the
                copy's address, folder or held mail is in it. The page leads to
                the backup made just before, and restoring it brings back what
                was there. Then the Panel helper is restarted in the middle,
                and the panel is killed in the middle: both times the website
                is put back by itself as it was, the first time with every
                order that visitors made until it was closed, while PHP is set
                to never look again at a file it has read. A website that
                cannot be put back, with 40 MB left in its disk limit, says so,
                is not backed up, and is whole again after "Put the website
                back". One that is opened by hand meanwhile, and whose
                wp-config.php is then deleted, is left alone until that button
                is pressed. A folder that only the copy closes is closed on the
                website too, and an uploads folder that is a link is refused
                with "Files only". On
                https with a certificate of its own, a copy whose pages fail
                there does not stay live. A customer without the copy is
                refused. Stops itself after 180 minutes and deletes its
                websites. Needs the same as staging, and openssl.
  whm-token     Root makes and revokes WHM API tokens with panelctl while the
                panel runs as its own user: each counts at the next request.
                While the panel cannot read the list, or it is damaged, no
                token is accepted, the panel works and its log says what to
                do. WHM_TOKEN_SIFRUNO and WHM_TOKEN_PANELCTL name programs of
                another build to run instead.
  whmcs-module  The WHMCS module (integrations/whmcs) with the VM's lsphp
                CLI against the real panel and broker: the panel also serves
                HTTPS with its self-signed certificate, API tokens are made
                through the session API, and the module tests the connection
                (a wrong token and no certificate file are refused), creates a
                WordPress site whose service login signs in, suspends it
                (403), unsuspends it, changes its package to a larger disk and
                a named plan (read back from XFS and the systemd slice; a
                smaller disk and an unknown plan change nothing), signs the
                client in with one-time links that show only its website (a
                token without the sign-in right gets none) and terminates it;
                no token, password or link is in a log.
  fossbilling-module
                The FOSSBilling server manager (integrations/fossbilling) with
                the VM's lsphp CLI against the real panel and broker: it makes
                a WordPress site for an order, refuses to delete it for any
                other order, suspends it (403), unsuspends, grows its disk,
                gives a client a sign-in setup link only with the sign-in
                token, accepts a delete made in the panel, makes the site
                again and cancels it; no token is in its log or records.
  panel-shell   Phase 1 panel shell and admin sign-in: the panel runs in the VM
                with throwaway state and a browser on this host drives it
                (first-run admin setup with 2FA, sign-in, code replay and rate
                limits, menu, page URLs, Ctrl+K, Websites to Files, phone
                width), and over the HTTPS listener as another machine
                would (admin-only, certificate fingerprint). Needs Node, the repo's npm packages and Playwright's
                Chromium, or a Chrome binary in SIFRUNO_PROOF_CHROME. The
                run's panel is stopped at the end, passed or failed, so
                ports 443 and 8082 are free for the next proof.
  customer-login
                Customer logins end to end: the panel runs as sifpanel with
                the broker and also serves HTTPS for panel.sifruno.test; a
                browser on this host signs in as the admin, has the wizard
                make two PHP sites, gives a customer a login for one, and the
                customer, over HTTPS, finishes setup from the link with an
                authenticator code, signs in, sees only its site, and is
                refused the other by address and by API; it is not offered
                New website, Static sites, PHP, suspend, delete or a backup
                now, which the admin is; it reads the admin's notice to every
                customer, which it cannot write, until the notice ends;
                it spoils a page of its website and
                restores it from a backup (a backup of the website as it is
                is made first, and restoring that one puts the page
                back), but not
                while the website is suspended; it changes its PHP
                settings as far as the admin allows on Settings, and no
                further; on Account a wrong current
                code is refused, the password change works and the old
                password stops working; the admin views the
                panel as the customer (banner, customer's menu) and goes
                back; turning the login off signs the customer out. Needs
                Node, Playwright's Chromium (or SIFRUNO_PROOF_CHROME) and the
                web packages.
  dns-second    A second name server: the installer's --dns-second steps, the
                broker, and nameserver.sh in an AlmaLinux 9 container with
                systemd in the VM; zones reach it by themselves, transfers
                need the key, Server health says in step, behind or not
                answering. Run dns first. About 45 minutes.
  customer-people
                Several logins for one customer, with the same panel and
                broker: a customer adds a person on its Account page, who sets
                up their own login, sees the customer's website and no other,
                makes a file there and may add nobody; a reset and a removal
                sign them out at once; an admin adds, turns off and turns on
                another from Customers; the customer's own login turned off or
                removed takes its people along. Screens in light and dark, left
                to right and right to left, at 1280 and 390 px.
  servers       Two panels in the VM: one shows the other on its Servers page with a
                Look only token, which is refused for everything else. With a
                second token it suspends and resumes a website there and makes a
                WordPress website; revoking that token there ends it.
  customer-resellers
                A customer with customers of its own, with the same panel and
                broker: an admin makes a customer with two websites a reseller;
                it adds a customer on its Customers page and gives it one; that
                customer sets up its login, works on that website and gets 404
                for the other; the reseller cannot change a login that is not
                its customer's, use the admin's routes or suspend a website;
                the admin cannot take away the website in use, or remove the
                reseller, and is told why; turning the reseller off leaves its
                customer signed in. Screens in light and dark, left to right
                and right to left, at 1440 and 390 px.
  several-websites
                Several websites at once, with the same panel and broker: the
                admin makes three, ticks two in the Websites list and suspends
                them with one reason, resumes them, puts all three on a plan,
                gives two another PHP version and downloads the list. What
                visitors get, what systemd enforces and which PHP answers is
                read from the server. It deletes the three.
  reseller-websites
                Websites a reseller makes, with the same panel and broker: an
                admin makes two plans and a reseller that may have two websites
                on one of them; the reseller makes a PHP website for its
                customer, which answers under the plan's limits and which that
                customer works on; the other plan, limits of its own, a third
                website, a name under another customer's domain and another's
                setup are refused; the panel is stopped and started while a
                website is being made, and it still ends on the reseller's
                list. Screens in light and dark, left to right and right to
                left, at 1440 and 390 px.
  website-use   CPU, memory, disk and traffic of a website, on customer-login's panel
                and broker with two PHP websites. Pages burn CPU and hold
                memory; the panel's numbers rise and fall, say the CPU limit
                was reached, and leave the other website near zero.
  services      Server health's "Restart…" and its Logs tab, on customer-login's
                panel and broker with a WordPress website. Each service runs
                as another process after it, and the website, mail and DNS
                answer; an error in the web server's settings, a name server
                that cannot start and a backup that runs are refused with the
                reason; the logs are the server's own. Run dns and email
                first: they install the name server and the mail server.
  try-again     "Try again" on every screen that has it, on customer-login's
                panel and broker with two PHP websites and a backup. The
                browser holds each screen's request back and answers it with
                an error: the button shows that it is trying, keeps the
                focus, starts nothing on a second press, and goes once the
                server's answer is there. Moves, old mail and AI help get
                made-up answers, as this VM has no old server.
  git-deploy    Deploy from Git, on customer-login's panel and broker with
                the file helper. A website takes its files from a private
                repository on the VM's own Git server with the website's
                key, asks before it replaces a file, goes into another folder
                and back without a question, takes new commits by itself once
                that is turned on, stops when the Git server shows another
                host key, and takes a public repository from GitHub over
                HTTPS, so the VM needs the internet.
  git-previews  Previews of pull requests, on customer-login's panel and
                broker with the file helper and git-deploy's Git server. An
                admin turns them on for a website: the pull request of a
                branch gets a website of its own behind a password, at an
                address that needs no DNS record, and a fork's gets none. It
                follows the branch, cannot read the website's files, is
                suspended and resumed with it, and goes with its branch, the
                switch and the Git settings. With OLD-HOSTBROKER, the
                hostbroker program of a release from before previews (0.9.7),
                sifruno-rollback's own check refuses to go back to it while
                there are previews, and no longer after they are off. About an
                hour: the panel looks every 5 minutes.
  terminal      A terminal on a website, on customer-login's panel and broker
                with two PHP websites. An admin turns terminals on and opens
                one: id, php, colours, resizing, top, less, Ctrl+C, 5 MB of
                output, and a paste that nothing reads. It runs as the website's user in its slice; another
                website's home, the panel's state and the broker's socket are
                closed to it, and a fork bomb stays inside the website's
                limits. A customer, a reseller, an API token, an admin viewing
                as a customer and every other sign-in are refused. A word typed
                in it is in no state, log, journal or home. It ends with a
                suspend, a delete, signing out, leaving or closing the page, 15
                minutes without a key, the switch, and a stop of the broker or
                the panel, and leaves nothing running. 40 minutes or more.
  mcp           AI assistants at /mcp, on customer-login's panel and broker
                with a WordPress website. Off, the address is one the panel
                does not know. An admin turns it on in Settings, and a script
                asks as an assistant does, in the current and the older form
                of the protocol, with a token of each scope: websites,
                versions, disk, the error log without its password and
                addresses, backups and the server's health. No token, a
                browser's session, another site's page, a revoked token and
                too large a request are refused.
  container     An app in a container, on customer-login's panel and a broker
                with --containers. An admin puts a Node app from Docker Hub on
                a PHP website; it answers over the website's certificate, with
                a WebSocket and a 100 MB upload, runs as the website's user
                without a capability, and its variables are found in one
                root-only file alone. Another website's PHP and .htaccess do
                not reach it. It comes back after kill -9 and a restart of the
                VM, which this proof does. A program of the website's own that
                holds the app with ptrace stops neither a suspend nor a
                delete, and nothing is left of it. The VM needs the internet.
  folder-guard  Protected folders and blocked addresses, on customer-login's
                panel and broker. In a browser an admin protects a folder of a
                PHP website, adds a user, changes a password, removes a user
                and blocks addresses, each way after refusals. Two visitors
                with addresses of their own ask with curl: 401 without the
                password and 200 with it for a text file, PHP pages and a page
                that was in the page cache before, in 33 spellings of the
                path, and 403 from a blocked address; the path for
                certificates stays open to both. It holds over a restart of
                the web server, without the panel and its helper, after their
                start and after a suspension. Passwords are looked for on the
                whole server. A plan without the tool takes it from the
                customer, not the protection from the website.
  security-waf  The web application firewall, on customer-login's panel and a
                broker started with --waf. The guest installs OLS's ModSecurity
                module and the pinned OWASP Core Rule Set with install.sh's own
                step_waf. An admin turns it on in Security: in Detect only SQL
                injection in the query, a form, a JSON body and a multipart
                body gets 200 and the audit log has it; in Block it gets 403 on
                a WordPress website and a PHP one, while a real WordPress
                sign-in and a post through its editor's REST API go through.
                A rule switched off for the PHP website stops firing there
                only. A customer sees only their own website's requests, and
                turns the firewall off and on for it. Screens at 1440 and 390
                px, light, dark and right to left. At the end the firewall is
                turned off and what the guest added is taken away. The VM
                needs the internet (dnf and github.com).
  security-malware
                Malware scanning, on customer-login's panel and broker. An
                admin installs ClamAV on the Security page (the VM needs the
                internet and EPEL) and waits for its signatures; a customer
                scans its WordPress website, which has the EICAR test file in
                a folder of its uploads, moves it to quarantine (its address
                answers 404), puts it back and moves it again. Another
                customer's website answers 404, and a scan asked for while a
                process holds the memory is refused in plain words. The
                Protection and Security pages at 1440 and 390 px, light and
                dark, both directions.
  security-advice
                "How safe is this server" on the Security page, on
                customer-login's panel and broker. The checks are held
                against what the panel's own pages say, each button opens its
                screen, and a check set aside with a reason holds over a
                reload, is in Activity and is brought back. While the Panel
                helper hangs the page still answers, and what comes from
                there is "Not known". A customer is refused. 1440 and 390 px,
                light and dark, in three languages.
  translations  The panel in Roman Urdu, Hindi and Arabic, on
                customer-login's panel and broker. In a browser an admin
                chooses Roman Urdu and then Arabic, and a customer Hindi and
                then Arabic, each on the account page; the choice holds
                over a reload, and the translated screens show no English at
                1440 and 390 px, light and dark. In Arabic the page runs from
                right to left, with the menu on the right and the arrow keys
                turned round, from the first drawing after a reload, and back
                to left to right in English. From outside, each catalog is
                its own file and a visitor is refused the website list.
  white-label   The brand customers see, on customer-login's panel and broker.
                An admin sets a name, logo, support link and accent colour on
                Settings; a customer and the sign-in page show them. A
                reseller sets its own, which only its customer sees. An SVG
                and a colour too light to see are refused, and so is every
                change by someone who may not make it. One press takes the
                server's brand away again.
  status-page   The status page, on customer-login's panel and broker with a
                PHP website. While off, its address answers as one that does
                not exist. Then a visitor without a sign-in reads it: MariaDB
                and the web server are stopped and started, and their group
                follows; the admin's messages show as text, updated and
                closed. The page is searched for host names, addresses,
                websites, customers, programs and versions. A customer, an API
                token and a visitor may change nothing, and a flood is cut off
                while the Panel helper hangs.
  own-certificate
                A website uses its own certificate, on customer-login's panel
                and broker with Pebble as the panel's certificate authority.
                This computer makes a throwaway authority and a certificate
                for the website with openssl. In a browser the website's
                customer is refused a key that is not the certificate's, in
                plain words, then installs the certificate; openssl and curl
                on the server, trusting only that authority, get it from the
                web server. The admin's Certificates page lists it as the
                website's own; a domain added to the website is said to be
                not in it, and the renewal check after a restart of the panel
                leaves it, though it ends within 30 days. The customer goes
                back to a free certificate and Pebble's comes for both names.
                No answer, file or log of the panel holds the key. Screens at
                1440 and 390 px, light, dark and right to left.
  installer-sshd
                The installer's sshd pre-checks: on copies of the VM's sshd
                configuration, someone must still be able to sign in with a
                key once passwords are off, and each way that would fail
                (PermitRootLogin no, a comment-only key file, loose modes, a
                Match rule on the admin's address) is refused. Live sshd is
                not changed.
  create-recovery
                A create whose groupadd waits on shadow-utils' lock is not
                killed and the broker logs why it stopped; the state a
                useradd stopped after making the home leaves (an empty
                root:root mode-0 home) is finished when the broker starts
                again; a create it cannot finish holds up every account until
                the operator abandons it, which is refused for an active
                account and for a home the create did not make. A delete
                whose userdel waits on the same lock is finished by the next
                start; one the broker cannot finish waits for the operator's
                finish-delete; a 200,000-file home is deleted at once while
                the trash drains and its UID is held back. Then the
                root-only Go tests of the same code run.
  device-change The server's disks get other device numbers, as the kernel may
                give them at a restart: /home and the broker's own folder are
                images that come back on other loop devices. The accounts stay
                managed, a website keeps answering, and a new account, a
                suspend and a delete work; another marker or home is still
                refused. With OLD-HOSTBROKER, the hostbroker program of an
                older release, that one runs first after the change and shows
                what it refused, and this one ends it at its start. The
                server's own broker is stopped meanwhile.
  htaccess-reload
                The broker's .htaccess watcher on a live site: a rewrite
                rule the site's user writes into public_html/.htaccess takes
                effect with no panel action; 1000 writes to other names
                restart nothing; a flood of 1000 .htaccess writes restarts
                OpenLiteSpeed at most once per 30 s window and its last rule
                is served; the broker's lines name counts only. Then the
                root-only Go test marks a filesystem the same way.
  dns-import    Run dns first: it installs PowerDNS. A zone file from cPanel
                and one from Cloudflare imported through the panel's API, the
                real broker and the real PowerDNS: the preview changes
                nothing, dig reads each record that was taken, the website's
                own addresses stay, the domain's mail still goes to the old
                server, and what is refused writes nothing.
  customer-mail-dns
                Run dns and email first: they install PowerDNS and Stalwart.
                A customer's own login adds, changes and deletes DNS records
                of its website, makes a mailbox, a forwarder and a catch-all,
                gives the mailbox another password and size, and writes the
                records the mail needs; dig and a mail program look whether
                it is so. The admin's own actions and another website's zone
                and email are refused, and no mailbox password is kept in the
                panel's state or in a log.
  email-health  Run dns and email first: they install PowerDNS and Stalwart.
                Mail health on a website's Email page: with the email records
                written, MX, SPF, DKIM and DMARC are OK and the reverse name
                of the VM's documentation address cannot be looked up; with
                the DMARC record deleted it needs fixing, and "Write the
                records" brings it back. Another website's customer is
                refused the check. The VM's resolver is its own PowerDNS
                while it runs. Screens in light and dark, left to right and
                right to left, at 1440 and 390 px.
  dnssec        Run dns first: it installs PowerDNS. A website's zone signed
                through the panel's API, the real broker and the real
                PowerDNS, and judged by a resolver that checks DNSSEC
                (unbound, installed from AlmaLinux when missing) and by delv.
                The registry, the domain's old DNS host and the resolver run
                in a network namespace that is removed at the end. An old DS
                record that does not fit, the DS record the panel shows,
                records added, changed, imported and removed, a DS record
                with a mistake, stopping with and without a DS record at the
                registrar, the DS record entered too early and by the
                two-day rule (a minute stands for the two days), several DS
                records at once, and the private key looked for where it
                must not be. Takes about four minutes, most of it waiting.
  dns           DNS hosting with the real PowerDNS: this release's installer
                steps for --dns run twice under enforcing SELinux (the second
                changes nothing), PowerDNS answers on port 53 and its API on
                loopback only, the broker makes a zone and changes its
                records, and dig reads each one back; what the broker refuses
                changes nothing; a website's user can read neither the API,
                its statistics pages nor a whole zone; a customer's change
                keeps off the records the host needs; the zone's name servers
                are put right without touching the rest; an account is not
                deleted while its zone is hosted or PowerDNS is stopped; and
                no SELinux denial is logged.
  email         Email with the real Stalwart: this release's installer steps
                for --email run twice under enforcing SELinux (the second
                changes nothing); the broker turns email on for a website and
                makes mailboxes; a mail program and an outside mail server
                deliver, send and read, with DKIM; relaying, a forged sender,
                a wrong password and a mailbox past its size are refused; a
                suspended website's mailboxes cannot sign in and keep taking
                mail; a forwarder passes mail on to two websites' mailboxes,
                a catch-all takes in mail for addresses that do not exist,
                and deleting a mailbox takes it out of both; a website's user
                reaches neither the keys, the mail
                store nor the management port; the mail host's certificate is
                replaced without a restart; and an account is not deleted
                while its email is hosted or Stalwart is stopped.
  outgoing-email
                Run email first: it installs Stalwart. The panel sends
                through a mailbox there: a browser on this host is refused
                with a wrong password, for the test message and for an alert
                (MariaDB is stopped for the run), then sends both with the
                right one; the VM checks that both arrived in the admin's
                mailbox and that the password is in no log, process argument
                or other file. Needs Node, Playwright's Chromium (or
                SIFRUNO_PROOF_CHROME) and the web packages.
  mail-auto     Run email first: it installs Stalwart. A mailbox's automatic
                reply and spam settings. The mail server starts without its
                second key, as an older release left it: the page says so,
                and the installer's email steps add the key. A browser on this
                host turns a reply with dates on and off and sets the spam
                folder and both lists. Real mail then shows who gets the reply
                (each sender once, and again after a change of the settings;
                no list, program, bounce or spam; not before the first day or
                after the last) and where the filter's test message, an
                always-spam and a never-spam sender go. Last, what the two
                keys do not open: mail, folders, sending, accounts, roles,
                domains, Exchange, IMAP and SMTP; and that the second is not
                used while Exchange is on in the mail server, until the
                installer has turned it off again. Stalwart asks a stand-in
                for DNS, so no mail leaves the VM. Needs Node,
                Playwright's Chromium (or SIFRUNO_PROOF_CHROME) and the web
                packages.
  mail-queue    Run email first: it installs Stalwart. The admin's Mail queue
                page: one mailbox writes 60 letters to a domain whose mail
                server cannot be reached, another one there and one to a
                server that says to come back later. The page names who sends
                most and says why each letter waits; Try now delivers the one
                that is taken by then; Remove asks first, and the mail server
                has none of them after it. A visitor and an API token are
                refused, and no subject is in a page, an answer or a log.
                Stalwart asks a stand-in for DNS, so no mail leaves the VM.
                Needs Node, Playwright's Chromium (or SIFRUNO_PROOF_CHROME)
                and the web packages.
  ai-help       AI help on a website's error log, against stand-in services in
                the VM: nothing connects while off, what is shown is what
                arrives, nothing planted arrives, a suggested change is made
                only by a press (PHP is asked), turning off removes the
                key. No real service is called. Needs Node, Playwright's
                Chromium (or SIFRUNO_PROOF_CHROME) and the web packages.
  aihelp-auto   AI help that raises a PHP limit by itself, against a stand-in
                service in the VM: off by default; turned on for one of two
                websites that both run out of memory, only that one gets the
                new limit (PHP is asked); hostile log lines and answers, a
                second hit on the same day, Put it back and turning it off
                change nothing more. The panel is restarted for each look, so
                it takes about a quarter of an hour. No real service is
                called. Needs Node, Playwright's Chromium (or
                SIFRUNO_PROOF_CHROME) and the web packages.
  webhooks      Settings, Tell other programs: a receiver in the VM checks the
                signature of every message by itself. A test, a website made,
                suspended, resumed and deleted, a customer added, turned off,
                on and removed; a message that is refused waits on the disk
                through a restart of the panel and arrives later under the
                same id; a replaced secret signs beside the old one; turned
                off, nothing comes. A customer and an API token are refused.
                Backups and plans are not part of it. Needs Node, Playwright's
                Chromium (or SIFRUNO_PROOF_CHROME) and the web packages.
  webmail       Run email first: it installs Stalwart. The installer's webmail
                step runs twice, the broker serves Roundcube at the mail
                server's name, and a browser on this host reads and writes
                mail between two websites' mailboxes, in English and Arabic,
                at 1440 and 390 px. Wrong passwords reach their limit, also 20
                at once; the certificate is replaced; a mailbox that is made
                again does not get the last owner's contacts; and what the web
                must not serve is refused. Needs Node and Playwright's
                Chromium (or SIFRUNO_PROOF_CHROME).
  update-rollback
                Going back after an update with the real units: install.sh of
                the release in artifacts/release (or SIFRUNO_RELEASE) updates
                the installed one and keeps it, sifruno-rollback puts it back
                byte for byte and undoes that, the records made since stay
                unless --restore-state asks for the old ones, and a kept
                release whose broker cannot start names the way out. It
                leaves the VM on the newer release with both units stopped.
  update-failed An update that does not start goes back by itself: the release
                in artifacts/release (or SIFRUNO_RELEASE) with a Panel helper,
                then with a panel that does not start, each put on by the real
                updater in its systemd unit. Programs, units, options and
                accounts must be what they were; then the release as it is
                must install. It leaves the VM on that release.
  uninstall     Taking the panel off with the real units: installs the release in
                artifacts/release (or SIFRUNO_RELEASE); sifruno-uninstall
                changes nothing without --yes and refuses while work runs,
                then removes the panel. The website answers without it, and
                the same installer takes the account up again. It leaves
                both units stopped.
  security-ban  On a new VM (vm.sh destroy, create, start), which it changes
                for good: installs the release in artifacts/release (or
                SIFRUNO_RELEASE) with --protect-signins, and test addresses in
                two network namespaces. Six failed SSH sign-ins and six
                failed panel sign-ins block an address, which fail2ban
                agrees with; the page lists it and Unblock lets it in again;
                the admin's own address is never blocked; turning the
                firewall on while it is off keeps SSH open; a customer and
                an API token get 403 on every route. Needs Node and
                Playwright's Chromium (or SIFRUNO_PROOF_CHROME). With
                panel-install, on a new VM without firewalld: installs
                without --protect-signins, runs Install on the page, and
                checks that firewalld is then neither enabled at boot nor
                running.
  update-release [--services] OLD.tar.gz vX.Y.Z|NEW.tar.gz
                On a new VM (vm.sh destroy, create, start), which it changes
                for good: installs an older published release, makes an admin,
                a customer, a WordPress website, a PHP website and an API
                token on it, and updates it with the panel's Update now (or
                with NEW.tar.gz's install.sh). The logins, the token and the
                websites must be as they were and still change, a visitor
                must get no server error meanwhile, and all of it again after
                sifruno-rollback to the old release and forward once more.
                With --services (OLD is 0.8.0 or later) the server also hosts
                DNS, one zone of it signed, and email, and runs a Node app in
                a container: they must answer all through the update, be as
                they were after each step, and still change.
  apps          Joomla and Nextcloud from the New website wizard, in a
                browser against the real broker. The VM downloads them from
                their own projects.
  admin-reset   An admin who lost the authenticator app, on the installed
                release: root runs panelctl admin reset, the old login and
                its sessions end, the one-time link sets it up again, and
                Activity names the access key, the admin and the API token.
                The panel's logins from before are put back.
  plans         Named plans in a browser against the real panel, broker and
                OpenLiteSpeed: a website made with one, moved and applied,
                its systemd slice read after each, and tools left out for its
                customer. Needs PowerDNS (run dns first).
  admins        Several admins, in two browsers at once: one adds another with
                a setup link, both remove each other at the same moment and
                exactly one stays, a sign-in is reset, a passkey confirms, an
                answer is lost, panelctl admin reset brings one back, and
                Activity names who did it to whom. The panel has state and a
                certificate of its own; the installed one is not touched.
USAGE
}

build() { # build <output> <package>
  (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -o "$1" "$2")
}

case "${1:-}" in
  broker-sftp)
    extra="${2:-0}"
    case "$extra" in ''|*[!0-9]*) usage >&2; exit 2 ;; esac
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -trimpath -buildvcs=false -o "$stage/hostaccounts.test" ./internal/hostaccounts)
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive hostaccounts.test; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/broker-sftp.guest.sh" /opt/sifruno-proof/broker-sftp.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/hostaccounts.test /opt/sifruno-proof/broker-sftp.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/proof2-broker-sftp-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh "EXTRA_ACCOUNTS=$extra /opt/sifruno-proof/broker-sftp.guest.sh" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  wordpress-ols)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    build "$stage/olsrender" ./scripts/devvm/olsrender
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive olsrender; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/wordpress-ols.guest.sh" /opt/sifruno-proof/wordpress-ols.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/olsrender /opt/sifruno-proof/wordpress-ols.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/proof1-wordpress-ols-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/wordpress-ols.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  installer-sshd)
    "$HERE/vm.sh" ssh 'install -d -m 0755 /opt/sifruno-proof'
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$HERE/proofs/installer-sshd.guest.sh" /opt/sifruno-proof/installer-sshd.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/install.sh /opt/sifruno-proof/installer-sshd.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/installer-sshd-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/installer-sshd.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  migrate-cpanel|migrate-directadmin|migrate-cyberpanel|migrate-plesk)
    mode="${2:-}"
    if [ "$1" != migrate-cpanel ]; then
      test -z "$mode" || { usage >&2; exit 2; }
      mode="${1#migrate-}"
    else
      case "$mode" in ''|whm|cert|archive|php) ;; *) usage >&2; exit 2 ;; esac
    fi
    keep="${KEEP_STANDIN:-0}"
    case "$keep" in 0|1) ;; *) usage >&2; exit 2 ;; esac
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/migrate-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/panelctl" ./cmd/panelctl
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the panel's state here, as the wizard proof does: a few seconds
    # make it, with its access key, which the guest script signs in with.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    "$HERE/vm.sh" put "$stage/panelctl" /opt/sifruno-proof/panelctl
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/migrate-cpanel.guest.sh" /opt/sifruno-proof/migrate-cpanel.guest.sh
    "$HERE/vm.sh" put "$HERE/proofs/whm-standin.py" /opt/sifruno-proof/whm-standin.py
    # The shop site's .htaccess starts with the converter's test file of
    # WordPress plugin blocks.
    "$HERE/vm.sh" put "$REPO/internal/htaccess/testdata/wordpress-plugins.htaccess" /opt/sifruno-proof/wordpress-plugins.htaccess
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/panelctl /opt/sifruno-proof/migrate-cpanel.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/$1-$stamp.txt"
    status=0
    "$HERE/vm.sh" ssh "KEEP_STANDIN=$keep /opt/sifruno-proof/migrate-cpanel.guest.sh $guest $port $mode" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  migrate-verify)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/panelctl" ./cmd/panelctl
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in panelctl hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/migrate-verify.guest.sh" /opt/sifruno-proof/migrate-verify.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/panelctl /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/migrate-verify.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/proof3-migrate-verify-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/migrate-verify.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  broker-web)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -trimpath -buildvcs=false -o "$stage/hostaccounts.test" ./internal/hostaccounts)
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive hostaccounts.test; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/broker-web.guest.sh" /opt/sifruno-proof/broker-web.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/hostaccounts.test /opt/sifruno-proof/broker-web.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/broker-web-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/broker-web.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  broker-site-actions)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/broker-site-actions.guest.sh" /opt/sifruno-proof/broker-site-actions.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/broker-site-actions.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/broker-site-actions-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/broker-site-actions.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  site-domains)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/site-domains.guest.sh" /opt/sifruno-proof/site-domains.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/site-domains.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/site-domains-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/site-domains.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  domain-certificates)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/certificates-$stamp"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/panelctl" ./cmd/panelctl
    build "$stage/hostbroker" ./cmd/hostbroker
    install -d "$stage/dist" && printf '<!doctype html><title>Proof</title>' >"$stage/dist/index.html"
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest $guest/dist" || true
    for file in hostbroker panelctl; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist/index.html; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/domain-certificates.guest.sh" /opt/sifruno-proof/domain-certificates.guest.sh
    "$HERE/vm.sh" ssh 'cd /opt/sifruno-proof && chmod 0755 hostbroker panelctl domain-certificates.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/domain-certificates-$stamp.txt"
    status=0
    "$HERE/vm.sh" ssh "/opt/sifruno-proof/domain-certificates.guest.sh $guest ${2:-}" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  files)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    build "$stage/sifruno-files" ./cmd/sifruno-files
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive sifruno-files; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/files.guest.sh" /opt/sifruno-proof/files.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/sifruno-files /opt/sifruno-proof/files.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/files-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/files.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  broker-isolation)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/broker-isolation.guest.sh" /opt/sifruno-proof/broker-isolation.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/broker-isolation.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/broker-isolation-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/broker-isolation.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  create-recovery)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -trimpath -buildvcs=false -o "$stage/hostaccounts.test" ./internal/hostaccounts)
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive hostaccounts.test; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/create-recovery.guest.sh" /opt/sifruno-proof/create-recovery.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/hostaccounts.test /opt/sifruno-proof/create-recovery.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/create-recovery-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/create-recovery.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  device-change)
    old="${2:-}"
    if [ -n "$old" ] && [ ! -f "$old" ]; then echo "No such file: $old" >&2; exit 1; fi
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -trimpath -buildvcs=false -o "$stage/hostaccounts.test" ./internal/hostaccounts)
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive hostaccounts.test; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'rm -f /opt/sifruno-proof/hostbroker-old'
    if [ -n "$old" ]; then "$HERE/vm.sh" put "$old" /opt/sifruno-proof/hostbroker-old; fi
    "$HERE/vm.sh" put "$HERE/proofs/device-change.guest.sh" /opt/sifruno-proof/device-change.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker* /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/hostaccounts.test /opt/sifruno-proof/device-change.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/device-change-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/device-change.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  htaccess-reload)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go test -c -trimpath -buildvcs=false -o "$stage/hostaccounts.test" ./internal/hostaccounts)
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive hostaccounts.test; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/htaccess-reload.guest.sh" /opt/sifruno-proof/htaccess-reload.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/hostaccounts.test /opt/sifruno-proof/htaccess-reload.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/htaccess-reload-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/htaccess-reload.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  account-limits)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    # The guest runs this release's three installer steps from install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$HERE/proofs/account-limits.guest.sh" /opt/sifruno-proof/account-limits.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/account-limits.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/account-limits-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/account-limits.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  web-user)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    # The guest runs this release's own ols_worker from install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$HERE/proofs/web-user.guest.sh" /opt/sifruno-proof/web-user.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/web-user.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/web-user-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/web-user.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  temporary-https)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/temporary-https.guest.sh" /opt/sifruno-proof/temporary-https.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/temporary-https.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/temporary-https-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/temporary-https.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  dns-second)
    # The second name server is a container in the VM (proofs/dns-second.guest.sh).
    stage="$(mktemp -d)"
    tunnel=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/dns-second-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/dns-second.guest.sh cleanup" >/dev/null 2>&1 || true; rm -rf -- "$stage"' EXIT
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its access key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$REPO/scripts/install/nameserver.sh" /opt/sifruno-proof/nameserver.sh
    "$HERE/vm.sh" put "$HERE/proofs/dns-second.guest.sh" /opt/sifruno-proof/dns-second.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/dns-second.guest.sh; restorecon -R /opt/sifruno-proof'
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/dns-second.guest.sh\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/dns-second-$stamp"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$stage/guest" run || touch "$stage/failed"
      "$stage/guest" panel-start "$guest" "$port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/dns-second.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" \
        "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      "$stage/guest" panel-stop
      "$stage/guest" end || touch "$stage/failed"
    } 2>&1 | tee "$run.txt"
    echo "Transcript: $run.txt (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  email-health)
    # The guest script makes the websites and checks the API; the browser
    # then works the Email page (proofs/email-health.guest.sh, .qa.mjs).
    stage="$(mktemp -d)"
    tunnel=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/email-health-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/email-health.guest.sh finish $guest" >/dev/null 2>&1 || true; rm -rf -- "$stage"' EXIT
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its access key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/email-health.guest.sh" /opt/sifruno-proof/email-health.guest.sh
    "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/email-health.guest.sh; restorecon -R /opt/sifruno-proof"
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/email-health.guest.sh \$(printf '%q' "\$1") $guest"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/email-health-$stamp"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/email-health.guest.sh start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/email-health.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" \
        "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      # Here and not only in the trap, so that the transcript says what was
      # left behind and the proof fails for it.
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/email-health.guest.sh finish $guest" || touch "$stage/failed"
    } 2>&1 | tee "$run.txt"
    echo "Transcript: $run.txt (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  dns-import | dnssec | customer-mail-dns)
    proof="$1"
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/$proof-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the panel's state here, as for migrate-cpanel: its access key
    # signs the guest script in.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    for file in cpanel.db cloudflare.txt; do
      "$HERE/vm.sh" put "$REPO/internal/zonefile/testdata/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/email.client.py" /opt/sifruno-proof/email.client.py
    "$HERE/vm.sh" put "$HERE/proofs/$proof.guest.sh" "/opt/sifruno-proof/$proof.guest.sh"
    "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/$proof.guest.sh; restorecon -R /opt/sifruno-proof"
    mkdir -p "$OUT"
    transcript="$OUT/$proof-$stamp.txt"
    status=0
    "$HERE/vm.sh" ssh "/opt/sifruno-proof/$proof.guest.sh $guest $port" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  dns)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    # The guest runs this release's --dns steps from install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$HERE/proofs/dns.guest.sh" /opt/sifruno-proof/dns.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/dns.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/dns-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/dns.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  email)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # As for dns: a broker an earlier proof left running holds its binary.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    # The guest runs this release's --email steps from install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" ssh 'install -d -m 0755 /opt/sifruno-proof/email'
    for file in stalwart-setup.py stalwart-backups; do
      "$HERE/vm.sh" put "$REPO/scripts/install/email/$file" "/opt/sifruno-proof/email/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/email.guest.sh" /opt/sifruno-proof/email.guest.sh
    "$HERE/vm.sh" put "$HERE/proofs/email.client.py" /opt/sifruno-proof/email.client.py
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/email.guest.sh; chmod 0644 /opt/sifruno-proof/email.client.py; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/email-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/email.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  outgoing-email)
    stage="$(mktemp -d)"
    tunnel=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/outmail-$stamp"
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/outgoing-email.guest.sh finish $guest" || true; rm -rf -- "$stage"' EXIT
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    (umask 077 && printf 'Proof-%s\n' "$(python3 -c 'import secrets; print(secrets.token_hex(16))')" >"$stage/mail.password")
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    # An installed panel is left for the guest script, which notes that it ran.
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0755 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz mail.password; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/email.client.py" /opt/sifruno-proof/email.client.py
    "$HERE/vm.sh" put "$HERE/proofs/outgoing-email.guest.sh" /opt/sifruno-proof/outgoing-email.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/outgoing-email.guest.sh; chmod 0644 /opt/sifruno-proof/email.client.py; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    run="$OUT/outgoing-email-$stamp"
    transcript="$run.txt"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/outgoing-email.guest.sh start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      username="$("$HERE/vm.sh" ssh "cat $guest/username")"
      recipient="$("$HERE/vm.sh" ssh "cat $guest/recipient")"
      (cd "$REPO" && node scripts/devvm/proofs/outgoing-email.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" \
        mail.proof.test 587 starttls "$username" "$stage/mail.password" "$recipient" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "/opt/sifruno-proof/outgoing-email.guest.sh restart $guest $port")" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "/opt/sifruno-proof/outgoing-email.guest.sh link $guest")" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "/opt/sifruno-proof/outgoing-email.guest.sh fill $guest")" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/outgoing-email.guest.sh check $guest" || touch "$stage/failed"
      # Here and not only in the trap, so that the transcript says what was
      # left behind and the proof fails for it.
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/outgoing-email.guest.sh finish $guest" || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  mail-auto)
    stage="$(mktemp -d)"
    tunnel=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/mail-auto-$stamp"
    script=/opt/sifruno-proof/mail-auto.guest.sh
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "$script finish $guest" || true; rm -rf -- "$stage"' EXIT
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    # An installed panel is left for the guest script, which notes that it ran.
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/email; install -d -o sifpanel -g sifpanel -m 0755 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The guest runs this release's --email steps from install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    for file in stalwart-setup.py stalwart-backups; do
      "$HERE/vm.sh" put "$REPO/scripts/install/email/$file" "/opt/sifruno-proof/email/$file"
    done
    for file in email.client.py mail-auto.keys.py mail-auto.outside.py mail-auto.guest.sh; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'cd /opt/sifruno-proof && chmod 0755 hostbroker brokerdrive install.sh mail-auto.guest.sh && chmod 0644 email.client.py mail-auto.keys.py mail-auto.outside.py; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    run="$OUT/mail-auto-$stamp"
    transcript="$run.txt"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "$script start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      domain="$("$HERE/vm.sh" ssh "cat $guest/domain")"
      (cd "$REPO" && node scripts/devvm/proofs/mail-auto.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$domain" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "$script mailboxes $guest")" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "$script upgrade $guest")" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "$script shown $guest")" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      for part in reply spam keys finish; do
        "$HERE/vm.sh" ssh "$script $part $guest" || touch "$stage/failed"
      done
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  mail-queue)
    stage="$(mktemp -d)"
    tunnel=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/mail-queue-$stamp"
    script=/opt/sifruno-proof/mail-queue.guest.sh
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "$script finish $guest" || true; rm -rf -- "$stage"' EXIT
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    # An installed panel is left for the guest script, which notes that it ran.
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/email; install -d -o sifpanel -g sifpanel -m 0755 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The guest runs this release's --email steps from install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    for file in stalwart-setup.py stalwart-backups; do
      "$HERE/vm.sh" put "$REPO/scripts/install/email/$file" "/opt/sifruno-proof/email/$file"
    done
    for file in email.client.py mail-queue.outside.py mail-queue.guest.sh; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'cd /opt/sifruno-proof && chmod 0755 hostbroker brokerdrive install.sh mail-queue.guest.sh && chmod 0644 email.client.py mail-queue.outside.py; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    run="$OUT/mail-queue-$stamp"
    transcript="$run.txt"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "$script start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      domain="$("$HERE/vm.sh" ssh "cat $guest/domain")"
      subject="$("$HERE/vm.sh" ssh "cat $guest/subject")"
      (cd "$REPO" && node scripts/devvm/proofs/mail-queue.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$domain" "$subject" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "$script mailboxes $guest")" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "$script send $guest")" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "$script accept $guest")" \
        "$(printf '%q ' "$HERE/vm.sh" ssh "$script taken $guest")" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      for part in check finish; do
        "$HERE/vm.sh" ssh "$script $part $guest" || touch "$stage/failed"
      done
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  ai-help)
    stage="$(mktemp -d)"
    tunnel_web=""
    tunnel_tls=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/customers-$stamp"
    work="/opt/sifruno-proof/ai-help-$stamp"
    trap 'if [ -n "$tunnel_web" ]; then kill "$tunnel_web" 2>/dev/null; fi; if [ -n "$tunnel_tls" ]; then kill "$tunnel_tls" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/ai-help.guest.sh finish $work" || true; rm -rf -- "$stage"' EXIT
    free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
    port="$(free_port)"
    tls_port="$(free_port)"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    for file in customer-login.guest.sh ai-help.guest.sh; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/customer-login.guest.sh /opt/sifruno-proof/ai-help.guest.sh; restorecon -R /opt/sifruno-proof'
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
# COMMAND ARGS...: ai-help.guest.sh COMMAND in the VM, with this run's folder.
command="/opt/sifruno-proof/ai-help.guest.sh \$1 $work"
shift
[ \$# -eq 0 ] || command+="\$(printf ' %q' "\$@")"
exec "$HERE/vm.sh" ssh "\$command"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/ai-help-$stamp"
    transcript="$run.txt"
    domain="ai$(date +%s | tail -c 6).proof.test"
    "$HERE/vm.sh" forward "$port" &
    tunnel_web=$!
    "$HERE/vm.sh" forward "$tls_port" &
    tunnel_tls=$!
    {
      "$stage/guest" prepare "$guest" || touch "$stage/failed"
      # SSL_CERT_FILE: only this panel trusts the stand-in's certificate.
      "$HERE/vm.sh" ssh "SSL_CERT_FILE=$guest/ca.pem /opt/sifruno-proof/customer-login.guest.sh start $guest $port $tls_port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/ai-help.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$domain" \
        "${SIFRUNO_PROOF_CHROME:-}" "https://panel.sifruno.test:$tls_port" "$stage/guest") || touch "$stage/failed"
      "$stage/guest" check || touch "$stage/failed"
      # Here and not only in the trap, so that the transcript says what was
      # left behind and the proof fails for it.
      "$stage/guest" finish || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  aihelp-auto)
    stage="$(mktemp -d)"
    tunnel_web=""
    tunnel_tls=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/customers-$stamp"
    work="/opt/sifruno-proof/aihelp-auto-$stamp"
    trap 'if [ -n "$tunnel_web" ]; then kill "$tunnel_web" 2>/dev/null; fi; if [ -n "$tunnel_tls" ]; then kill "$tunnel_tls" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/aihelp-auto.guest.sh finish $work $guest" || true; rm -rf -- "$stage"' EXIT
    free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
    port="$(free_port)"
    tls_port="$(free_port)"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    for file in customer-login.guest.sh aihelp-auto.guest.sh; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/customer-login.guest.sh /opt/sifruno-proof/aihelp-auto.guest.sh; restorecon -R /opt/sifruno-proof'
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
# COMMAND ARGS...: aihelp-auto.guest.sh COMMAND in the VM, with this run's folder.
command="/opt/sifruno-proof/aihelp-auto.guest.sh \$1 $work"
shift
[ \$# -eq 0 ] || command+="\$(printf ' %q' "\$@")"
exec "$HERE/vm.sh" ssh "\$command"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/aihelp-auto-$stamp"
    transcript="$run.txt"
    # Of this run alone: finish deletes the websites with these names.
    domain="aa$(date +%s | tail -c 6).proof.test"
    second="ab$(date +%s | tail -c 6).proof.test"
    "$HERE/vm.sh" forward "$port" &
    tunnel_web=$!
    "$HERE/vm.sh" forward "$tls_port" &
    tunnel_tls=$!
    {
      "$stage/guest" prepare "$guest" "$port" "$tls_port" "$domain" "$second" || touch "$stage/failed"
      # SSL_CERT_FILE: only this panel trusts the stand-in's certificate.
      "$HERE/vm.sh" ssh "SSL_CERT_FILE=$guest/ca.pem /opt/sifruno-proof/customer-login.guest.sh start $guest $port $tls_port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/aihelp-auto.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$domain" "$second" \
        "${SIFRUNO_PROOF_CHROME:-}" "https://panel.sifruno.test:$tls_port" "$stage/guest") || touch "$stage/failed"
      "$stage/guest" check || touch "$stage/failed"
      # Here and not only in the trap, so that the transcript says what was
      # left behind and the proof fails for it.
      # The panel's folder goes with it, so a failed run shows its log first.
      [ ! -e "$stage/failed" ] || "$HERE/vm.sh" ssh "tail -n 40 $guest/panel.log" || true
      "$stage/guest" finish "$guest" || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  webhooks)
    stage="$(mktemp -d)"
    tunnel_web=""
    tunnel_tls=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/customers-$stamp"
    work="/opt/sifruno-proof/webhooks-$stamp"
    trap 'if [ -n "$tunnel_web" ]; then kill "$tunnel_web" 2>/dev/null; fi; if [ -n "$tunnel_tls" ]; then kill "$tunnel_tls" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/webhooks.guest.sh finish $work $guest" || true; rm -rf -- "$stage"' EXIT
    free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
    port="$(free_port)"
    tls_port="$(free_port)"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    for file in customer-login.guest.sh webhooks.guest.sh; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/customer-login.guest.sh /opt/sifruno-proof/webhooks.guest.sh; restorecon -R /opt/sifruno-proof'
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
# COMMAND ARGS...: webhooks.guest.sh COMMAND in the VM, with this run's folder.
command="/opt/sifruno-proof/webhooks.guest.sh \$1 $work"
shift
[ \$# -eq 0 ] || command+="\$(printf ' %q' "\$@")"
exec "$HERE/vm.sh" ssh "\$command"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/webhooks-$stamp"
    transcript="$run.txt"
    # Of this run alone: finish deletes the website with this name.
    domain="wh$(date +%s | tail -c 6).proof.test"
    "$HERE/vm.sh" forward "$port" &
    tunnel_web=$!
    "$HERE/vm.sh" forward "$tls_port" &
    tunnel_tls=$!
    {
      "$stage/guest" prepare "$guest" "$domain" || touch "$stage/failed"
      # SSL_CERT_FILE: only this panel trusts the receiver's certificate.
      "$HERE/vm.sh" ssh "SSL_CERT_FILE=$guest/ca.pem /opt/sifruno-proof/customer-login.guest.sh start $guest $port $tls_port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/webhooks.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$domain" \
        "${SIFRUNO_PROOF_CHROME:-}" "https://panel.sifruno.test:$tls_port" "$stage/guest") || touch "$stage/failed"
      # Here and not only in the trap, so that the transcript says what was
      # left behind and the proof fails for it.
      # The panel's folder goes with it, so a failed run shows its log first.
      [ ! -e "$stage/failed" ] || "$HERE/vm.sh" ssh "tail -n 40 $guest/panel.log" || true
      "$stage/guest" finish "$guest" || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  webmail)
    stage="$(mktemp -d)"
    tunnel=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/webmail-$stamp"
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/webmail.guest.sh finish $guest" || true; rm -rf -- "$stage"' EXIT
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # The four mailboxes', the one info gets when it is made again, and a
    # wrong one. The files have no newline: a form sends them as they are.
    (umask 077 && mkdir "$stage/pw" && for name in info-a sales-a info-b sales-b again wrong; do
      python3 -c 'import secrets, string; print("".join(secrets.choice(string.ascii_letters + string.digits) for _ in range(24)), end="")' >"$stage/pw/$name"
    done)
    tar -czf "$stage/pw.tgz" -C "$stage" pw
    # The installer's step reads its webmail/ files from beside install.sh.
    tar -czf "$stage/install.tgz" -C "$REPO/scripts/install" install.sh webmail
    # An installed panel is left for the guest script, which notes that it ran.
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; rm -rf /opt/sifruno-proof/install/webmail; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/install; install -d -o sifpanel -g sifpanel -m 0700 $guest"
    for file in hostbroker brokerdrive install.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$stage/pw.tgz" "$guest/pw.tgz"
    for file in email.client.py webmail.guest.sh; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh "tar -xzf /opt/sifruno-proof/install.tgz -C /opt/sifruno-proof/install --no-same-owner && rm /opt/sifruno-proof/install.tgz && tar -xzf $guest/pw.tgz -C $guest --no-same-owner && rm $guest/pw.tgz && chown -R sifpanel: $guest && chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install/install.sh /opt/sifruno-proof/webmail.guest.sh && chmod 0644 /opt/sifruno-proof/email.client.py && restorecon -R /opt/sifruno-proof"
    # The browser script asks for a step in the VM by its name.
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/webmail.guest.sh \$(printf '%q' "\$1") $guest"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/webmail-$stamp"
    transcript="$run.txt"
    "$HERE/vm.sh" forward "$port" 443 &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/webmail.guest.sh start $guest" || touch "$stage/failed"
      # The first part writes this file last, when the mailboxes are there.
      if read -r domain_a domain_b keys < <("$HERE/vm.sh" ssh "cat $guest/browser"); then
        (cd "$REPO" && node scripts/devvm/proofs/webmail.qa.mjs mail.proof.test "$port" "$keys" "$run" "$stage/pw" "$domain_a" "$domain_b" "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      else
        echo "FAIL  the browser part did not run: the first part did not get to its end"
        touch "$stage/failed"
      fi
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/webmail.guest.sh check $guest" || touch "$stage/failed"
      # Here and not only in the trap, so that the transcript says what was
      # left behind and the proof fails for it.
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/webmail.guest.sh finish $guest" || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  migrate-mail)
    mode="${2:-}"
    case "$mode" in ''|whm|file) ;; *) usage >&2; exit 2 ;; esac
    stage="$(mktemp -d)"
    tunnel=""
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/migrate-mail.guest.sh finish" >/dev/null 2>&1 || true; rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/mail-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/sifruno-mailcopy" ./cmd/sifruno-mailcopy
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its access key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker sifruno-mailcopy; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/migrate-mail.guest.sh" /opt/sifruno-proof/migrate-mail.guest.sh
    for file in email.client.py whm-standin.py; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/migrate-mail.guest.sh; restorecon -R /opt/sifruno-proof'
    # The words the browser script gives become one quoted command in the VM.
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/migrate-mail.guest.sh\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/migrate-mail-${mode:+$mode-}$stamp"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      if "$HERE/vm.sh" ssh "/opt/sifruno-proof/migrate-mail.guest.sh start $guest $port $mode"; then
        for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
        (cd "$REPO" && node scripts/devvm/proofs/migrate-mail.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}" "$mode") || touch "$stage/failed"
      else
        touch "$stage/failed"
      fi
    } 2>&1 | tee "$run.txt"
    echo "Transcript: $run.txt (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  panelctl-websites)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    guest="/var/lib/sifpanel/panelctl-$(date -u +%Y%m%dT%H%M%SZ)"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/panelctl" ./cmd/panelctl
    build "$stage/hostbroker" ./cmd/hostbroker
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    # An earlier proof's broker and panel may still hold the binaries.
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker panelctl; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/panelctl-websites.guest.sh" /opt/sifruno-proof/panelctl-websites.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/panelctl /opt/sifruno-proof/panelctl-websites.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/panelctl-websites-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh "/opt/sifruno-proof/panelctl-websites.guest.sh $guest" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  admin-reset)
    "$HERE/vm.sh" ssh 'install -d -m 0755 /opt/sifruno-proof'
    "$HERE/vm.sh" put "$HERE/proofs/admin-reset.guest.sh" /opt/sifruno-proof/admin-reset.guest.sh
    mkdir -p "$OUT"
    transcript="$OUT/admin-reset-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh 'bash /opt/sifruno-proof/admin-reset.guest.sh' | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  admins)
    stage="$(mktemp -d)"
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/admins-$stamp"
    guest_made=""
    tunnel_web=""
    tunnel_tls=""
    # shellcheck disable=SC2317 # called by the EXIT trap below
    stop_admins() {
      # The guest's folder holds this run's access key and logins.
      if [ -n "$guest_made" ]; then
        "$HERE/vm.sh" ssh "/opt/sifruno-proof/admins.guest.sh stop $guest" >/dev/null 2>&1 ||
          echo "proof.sh: this run's panel and its folder may still be in the guest. End them there: /opt/sifruno-proof/admins.guest.sh stop $guest" >&2
      fi
      if [ -n "$tunnel_web" ]; then kill "$tunnel_web" 2>/dev/null; fi
      if [ -n "$tunnel_tls" ]; then kill "$tunnel_tls" 2>/dev/null; fi
      rm -rf -- "$stage"
    }
    trap stop_admins EXIT
    free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
    port="$(free_port)"
    tls_port="$(free_port)"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/panelctl" ./cmd/panelctl
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser script can read its access key from
    # a file; a few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    # A certificate for the panel's name from an authority made for this run.
    # The panel's process trusts it (SSL_CERT_FILE) and Chromium accepts its
    # key, so passkeys work as with a public certificate.
    (cd "$stage" && umask 077
      openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout ca.key -out ca.crt -days 2 -subj "/CN=Proof throwaway authority" \
        -addext "basicConstraints=critical,CA:TRUE" -addext "keyUsage=critical,keyCertSign"
      openssl req -newkey ec -pkeyopt ec_paramgen_curve:P-256 -nodes -keyout panel.key -out panel.csr -subj "/CN=panel.sifruno.test"
      printf 'subjectAltName=DNS:panel.sifruno.test\nextendedKeyUsage=serverAuth\nbasicConstraints=CA:FALSE\n' > leaf.ext
      openssl x509 -req -in panel.csr -CA ca.crt -CAkey ca.key -CAcreateserial -days 2 -extfile leaf.ext -out leaf.crt
      cat leaf.crt ca.crt > panel.crt) 2>/dev/null
    spki="$(openssl x509 -in "$stage/leaf.crt" -pubkey -noout | openssl pkey -pubin -outform der | openssl dgst -sha256 -binary | base64)"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    # The script that cleans up is there before the folder is.
    "$HERE/vm.sh" ssh 'install -d -m 0755 /opt/sifruno-proof'
    "$HERE/vm.sh" put "$HERE/proofs/admins.guest.sh" /opt/sifruno-proof/admins.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/admins.guest.sh; restorecon -R /opt/sifruno-proof'
    guest_made=1
    "$HERE/vm.sh" ssh "install -d -o sifpanel -g sifpanel -m 0700 $guest"
    for file in sifruno panelctl dist.tgz state.tgz ca.crt panel.crt panel.key; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The browser script runs this for `panelctl admin reset` in the VM.
    cat > "$stage/reset" <<RESET
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/admins.guest.sh reset $guest $port \$1"
RESET
    chmod 0755 "$stage/reset"
    mkdir -p "$OUT"
    run="$OUT/admins-$stamp"
    # The panel listens on the guest's loopback; both listeners are reached
    # through SSH on the same port numbers, so Origins and links match.
    "$HERE/vm.sh" forward "$port" &
    tunnel_web=$!
    "$HERE/vm.sh" forward "$tls_port" &
    tunnel_tls=$!
    {
      if "$HERE/vm.sh" ssh "/opt/sifruno-proof/admins.guest.sh start $guest $port $tls_port"; then
        for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
        (cd "$REPO" && node scripts/devvm/proofs/admins.qa.mjs "http://127.0.0.1:$port" "https://panel.sifruno.test:$tls_port" "$spki" "$stage/state/operator/access.key" "$run" "$stage/reset" "$stage/never-stored" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
        "$HERE/vm.sh" put "$stage/never-stored" "$guest/never-stored" || touch "$stage/failed"
        "$HERE/vm.sh" ssh "/opt/sifruno-proof/admins.guest.sh check $guest $port $tls_port" || touch "$stage/failed"
      else
        touch "$stage/failed"
      fi
    } 2>&1 | tee "$run.txt"
    echo "Transcript: $run.txt (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  update-rollback)
    # The release to update to: this checkout's, or SIFRUNO_RELEASE. It must
    # be another version than the installed one.
    RELEASE="${SIFRUNO_RELEASE:-$REPO/artifacts/release/sifruno-linux-amd64.tar.gz}"
    if [ ! -f "$RELEASE" ]; then
      echo "proof.sh: no release at $RELEASE; build it with scripts/install/build-release.sh" >&2
      exit 1
    fi
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    "$HERE/vm.sh" ssh 'rm -rf /opt/sifruno-proof/release; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/release'
    "$HERE/vm.sh" put "$stage/brokerdrive" /opt/sifruno-proof/brokerdrive
    "$HERE/vm.sh" put "$RELEASE" /opt/sifruno-proof/release.tar.gz
    "$HERE/vm.sh" put "$HERE/proofs/update-rollback.guest.sh" /opt/sifruno-proof/update-rollback.guest.sh
    "$HERE/vm.sh" ssh 'tar -xzf /opt/sifruno-proof/release.tar.gz -C /opt/sifruno-proof/release --no-same-owner && chmod 0755 /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/update-rollback.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/update-rollback-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/update-rollback.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  update-failed)
    # The release to update to: this checkout's, or SIFRUNO_RELEASE. It must
    # be another version than the installed one.
    RELEASE="${SIFRUNO_RELEASE:-$REPO/artifacts/release/sifruno-linux-amd64.tar.gz}"
    if [ ! -f "$RELEASE" ]; then
      echo "proof.sh: no release at $RELEASE; build it with scripts/install/build-release.sh" >&2
      exit 1
    fi
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    "$HERE/vm.sh" ssh 'rm -rf /opt/sifruno-proof/release; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/release'
    "$HERE/vm.sh" put "$stage/brokerdrive" /opt/sifruno-proof/brokerdrive
    "$HERE/vm.sh" put "$RELEASE" /opt/sifruno-proof/release.tar.gz
    "$HERE/vm.sh" put "$HERE/proofs/update-failed.guest.sh" /opt/sifruno-proof/update-failed.guest.sh
    "$HERE/vm.sh" ssh 'tar -xzf /opt/sifruno-proof/release.tar.gz -C /opt/sifruno-proof/release --no-same-owner && chmod 0755 /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/update-failed.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/update-failed-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/update-failed.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  uninstall)
    # The release to install and take off: this checkout's, or SIFRUNO_RELEASE.
    RELEASE="${SIFRUNO_RELEASE:-$REPO/artifacts/release/sifruno-linux-amd64.tar.gz}"
    if [ ! -f "$RELEASE" ]; then
      echo "proof.sh: no release at $RELEASE; build it with scripts/install/build-release.sh" >&2
      exit 1
    fi
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    "$HERE/vm.sh" ssh 'rm -rf /opt/sifruno-proof/release; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/release'
    "$HERE/vm.sh" put "$stage/brokerdrive" /opt/sifruno-proof/brokerdrive
    "$HERE/vm.sh" put "$RELEASE" /opt/sifruno-proof/release.tar.gz
    "$HERE/vm.sh" put "$HERE/proofs/uninstall.guest.sh" /opt/sifruno-proof/uninstall.guest.sh
    "$HERE/vm.sh" ssh 'tar -xzf /opt/sifruno-proof/release.tar.gz -C /opt/sifruno-proof/release --no-same-owner && chmod 0755 /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/uninstall.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/uninstall-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/uninstall.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  security-ban)
    # The release to install: this checkout's, or SIFRUNO_RELEASE.
    RELEASE="${SIFRUNO_RELEASE:-$REPO/artifacts/release/sifruno-linux-amd64.tar.gz}"
    if [ ! -f "$RELEASE" ]; then
      echo "proof.sh: no release at $RELEASE; build it with scripts/install/build-release.sh" >&2
      exit 1
    fi
    stage="$(mktemp -d)"
    trap '"$HERE/vm.sh" ssh "/opt/sifruno-proof/security-ban.guest.sh finish" >/dev/null 2>&1 || true; rm -rf -- "$stage"' EXIT
    "$HERE/vm.sh" ssh 'test ! -e /usr/local/lib/sifruno || { echo "proof.sh: Sifruno is installed in this VM already. Make a new one: vm.sh destroy, create, start." >&2; exit 1; }; rm -rf /opt/sifruno-proof/release; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/release'
    "$HERE/vm.sh" put "$RELEASE" /opt/sifruno-proof/release.tar.gz
    "$HERE/vm.sh" put "$HERE/proofs/security-ban.guest.sh" /opt/sifruno-proof/security-ban.guest.sh
    "$HERE/vm.sh" ssh 'tar -xzf /opt/sifruno-proof/release.tar.gz -C /opt/sifruno-proof/release --no-same-owner && chmod 0755 /opt/sifruno-proof/security-ban.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    run="$OUT/security-ban-$stamp"
    transcript="$run.txt"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    {
      guest() { "$HERE/vm.sh" ssh "/opt/sifruno-proof/security-ban.guest.sh $1" || touch "$stage/failed"; }
      if [ "${2:-}" = panel-install ]; then
        echo "## Install fail2ban and firewalld from the page"
        guest panel-install
        guest finish
        exit 0
      fi
      echo "## 1. Install with --protect-signins"
      guest install
      # The browser reaches the panel's loopback listener through SSH.
      "$HERE/vm.sh" forward "$port" 8080 &
      tunnel_web=$!
      (umask 077; "$HERE/vm.sh" ssh "/opt/sifruno-proof/security-ban.guest.sh access-key" > "$stage/access.key")
      echo "## 2. Six failed SSH sign-ins from a test address"
      guest ssh-ban
      echo "## 3. The page lists it; Unblock"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/security-ban.qa.mjs "http://127.0.0.1:$port" "$stage/access.key" "$run" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      guest ssh-open
      echo "## 4. Six failed panel sign-ins from a test address"
      guest panel-ban
      echo "## 5. The admin's own address is never blocked"
      guest admin-safe
      echo "## 6. Turn the firewall on while it is off"
      guest firewall
      # This command's own SSH is the proof that the host still gets in.
      if "$HERE/vm.sh" ssh true; then echo "PASS  this computer still reaches the VM over SSH"; else echo "FAIL  this computer still reaches the VM over SSH"; touch "$stage/failed"; fi
      echo "## 7. A customer and an API token"
      guest customer
      guest finish
      # Started in this pipeline, so the trap does not know it, and tee waits
      # for it.
      kill "$tunnel_web" 2>/dev/null || true
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  update-release)
    # The older release's tarball, and what to update to: a published
    # release's tag, or a tarball to test before it is published.
    services=""
    if [ "${2:-}" = --services ]; then
      services=services
      set -- "$1" "${@:3}"
    fi
    if [ $# -ne 3 ] || [ ! -f "$2" ] || { [ ! -f "$3" ] && ! [[ "$3" =~ ^v[0-9]+[.][0-9]+[.][0-9]+$ ]]; }; then
      echo "usage: proof.sh update-release [--services] OLD.tar.gz vX.Y.Z|NEW.tar.gz (on a new VM: vm.sh destroy, create, start)" >&2
      exit 2
    fi
    guest=/root/update-release
    to="$3"
    "$HERE/vm.sh" ssh "test ! -e /usr/local/lib/sifruno || { echo 'proof.sh: Sifruno is installed in this VM already. Make a new one: vm.sh destroy, create, start.' >&2; exit 1; }; rm -rf $guest; install -d -m 0700 $guest $guest/old $guest/new"
    "$HERE/vm.sh" put "$2" "$guest/old.tar.gz"
    if [ -f "$3" ]; then
      "$HERE/vm.sh" put "$3" "$guest/new.tar.gz"
      to="$guest/new/sifruno-linux-amd64"
    fi
    "$HERE/vm.sh" put "$HERE/proofs/update-release.guest.sh" "$guest/run.sh"
    if [ -n "$services" ]; then
      "$HERE/vm.sh" put "$HERE/proofs/email.client.py" "$guest/email.client.py"
      "$HERE/vm.sh" put "$HERE/proofs/container.app.mjs" "$guest/container.app.mjs"
    fi
    "$HERE/vm.sh" ssh "for part in old new; do if [ -f $guest/\$part.tar.gz ]; then tar -xzf $guest/\$part.tar.gz -C $guest/\$part --no-same-owner || exit 1; fi; done"
    mkdir -p "$OUT"
    transcript="$OUT/update-release${services:+-services}-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh "bash $guest/run.sh $guest/old/sifruno-linux-amd64 $to $services" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  site-tools)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    # A broker left running by an earlier proof holds its binary open.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/site-tools.guest.sh" /opt/sifruno-proof/site-tools.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/site-tools.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/site-tools-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/site-tools.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  broker-wordpress)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    build "$stage/dbdrive" ./scripts/devvm/dbdrive
    # A broker left running by an earlier proof holds its binary open, so
    # stop it before the copy replaces the file. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive dbdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/broker-wordpress.guest.sh" /opt/sifruno-proof/broker-wordpress.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/dbdrive /opt/sifruno-proof/broker-wordpress.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/broker-wordpress-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/broker-wordpress.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  backups)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    build "$stage/dbdrive" ./scripts/devvm/dbdrive
    build "$stage/sifruno" ./cmd/sifruno
    # Stop a broker an earlier proof left running before its binary is
    # replaced. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-backups-panel sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive dbdrive sifruno; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/backups.guest.sh" /opt/sifruno-proof/backups.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/dbdrive /opt/sifruno-proof/sifruno /opt/sifruno-proof/backups.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/backups-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/backups.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  locked-backups)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    build "$stage/dbdrive" ./scripts/devvm/dbdrive
    # The lines the panel shows for the storage server, from the panel's own
    # code; the guest puts the server's key in place of PUBLICKEY.
    node --input-type=module -e '
      const [lib, out, user, folder] = process.argv.slice(1);
      const { writeFileSync } = await import("node:fs");
      const locked = await import(lib);
      const cleanup = locked.lockedCleanup(user, folder);
      const files = { "set-up-commands": locked.lockedSetUpCommands(user, folder), "key-line": locked.lockedKeyLine("PUBLICKEY", folder), "password-command": cleanup.passwordCommand, "password-file": cleanup.passwordFile, cron: cleanup.cron };
      for (const [name, text] of Object.entries(files)) writeFileSync(`${out}/locked-${name}`, text.endsWith("\n") ? text : `${text}\n`);
    ' "$REPO/web/src/lib/locked-storage.ts" "$stage" siflocked /srv/sifruno-locked-backups/proof
    # Stop a broker an earlier proof left running before its binary is
    # replaced. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive dbdrive locked-set-up-commands locked-key-line locked-password-command locked-password-file locked-cron; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/locked-backups.guest.sh" /opt/sifruno-proof/locked-backups.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/dbdrive /opt/sifruno-proof/locked-backups.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/locked-backups-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/locked-backups.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  lost-server)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    build "$stage/dbdrive" ./scripts/devvm/dbdrive
    # Stop a broker an earlier proof left running before its binary is
    # replaced. Its state stays on disk.
    "$HERE/vm.sh" ssh 'systemctl stop sifruno-broker-proof 2>/dev/null; install -d -m 0755 /opt/sifruno-proof'
    for file in hostbroker brokerdrive dbdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/lost-server.guest.sh" /opt/sifruno-proof/lost-server.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/dbdrive /opt/sifruno-proof/lost-server.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/lost-server-$(date -u +%Y%m%dT%H%M%SZ).txt"
    status=0
    "$HERE/vm.sh" ssh /opt/sifruno-proof/lost-server.guest.sh | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  wordpress-wizard)
    stage="$(mktemp -d)"
    tunnel=""
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/wizard-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a
    # file; a few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The guest runs this release's LSCache stores step from install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$HERE/proofs/wordpress-wizard.guest.sh" /opt/sifruno-proof/wordpress-wizard.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/install.sh /opt/sifruno-proof/wordpress-wizard.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    run="$OUT/wordpress-wizard-$stamp"
    transcript="$run.txt"
    domain="wiz$(date +%s | tail -c 6).proof.test"
    # The panel binds the guest's loopback only; reach it through SSH on the
    # same port number, so the browser's Origin matches the panel's address.
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    # Steps run inside the pipe to tee (a subshell), so a failure leaves a
    # marker file rather than a variable.
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/wordpress-wizard.guest.sh start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/wordpress-wizard.qa.mjs "http://127.0.0.1:$port" "$stage/state" "$run" "$domain" \
        "$HERE/vm.sh" "$guest/state/wizard/jobs.json" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/wordpress-wizard.guest.sh check $guest $domain" || touch "$stage/failed"
      # The browser run also made a PHP site with a database at php-<domain>.
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/wordpress-wizard.guest.sh check-php $guest php-$domain" || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  phpmyadmin)
    stage="$(mktemp -d)"
    tunnels=()
    trap 'kill "${tunnels[@]}" 2>/dev/null; rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/phpmyadmin-$stamp"
    # Three free ports: the panel's loopback address (first-run setup), its
    # HTTPS listener for panel.proof.test, and phpMyAdmin's own HTTPS origin.
    read -r port panel pma < <(python3 -c 'import socket
s = [socket.socket() for _ in range(3)]
for x in s: x.bind(("127.0.0.1", 0))
print(*[x.getsockname()[1] for x in s])')
    # The panel is a proof build: only the sifruno_proof tag gives it
    # --phpmyadmin-test-login-ttl, which a release binary does not have.
    (cd "$REPO" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -tags sifruno_proof -o "$stage/sifruno" ./cmd/sifruno)
    build "$stage/hostbroker" ./cmd/hostbroker
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a
    # file; a few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof /opt/sifruno-proof/install /opt/sifruno-proof/install/phpmyadmin; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The installer's step reads its phpmyadmin/ files from beside install.sh.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install/install.sh
    for file in config.inc.php sifruno-signon.php; do
      "$HERE/vm.sh" put "$REPO/scripts/install/phpmyadmin/$file" "/opt/sifruno-proof/install/phpmyadmin/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/phpmyadmin.guest.sh" /opt/sifruno-proof/phpmyadmin.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/install/install.sh /opt/sifruno-proof/phpmyadmin.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    run="$OUT/phpmyadmin-$stamp"
    transcript="$run.txt"
    domain="pma$(date +%s | tail -c 6).proof.test"
    # The guest listens on 127.0.0.1 only; each port is forwarded as itself,
    # so every Origin the browser sends matches the panel's own.
    for p in "$port" "$panel" "$pma"; do
      "$HERE/vm.sh" forward "$p" &
      tunnels+=("$!")
    done
    # Steps run inside the pipe to tee (a subshell), so a failure leaves a
    # marker file rather than a variable.
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/phpmyadmin.guest.sh install" || touch "$stage/failed"
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/phpmyadmin.guest.sh start $guest $port $panel $pma" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/phpmyadmin.qa.mjs "http://127.0.0.1:$port" "https://panel.proof.test:$panel" "https://panel.proof.test:$pma" "$stage/state" "$run" "$domain" \
        "$HERE/vm.sh" "$guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  wordpress-updates)
    stage="$(mktemp -d)"
    tunnel=""
    guest_run=/opt/sifruno-proof/wordpress-updates.guest.sh
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/wpupdates-$stamp"
    domain="wpup$$.proof.test"
    # A run that stops early still has its website, panel and broker taken
    # away, and the VM's hosts file and PHP settings put back.
    # shellcheck disable=SC2317 # called by the EXIT trap below
    finish_run() {
      [ -e "$stage/finished" ] || [ ! -e "$stage/started" ] || "$HERE/vm.sh" ssh "$guest_run finish $domain" || true
      if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null || true; fi
      rm -rf -- "$stage"
    }
    trap finish_run EXIT
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a
    # file; a few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The guest runs this release's LSCache stores step from install.sh, and
    # panel-screens.guest.sh lets the broker's key into the backup storage.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$HERE/proofs/panel-screens.guest.sh" /opt/sifruno-proof/panel-screens.guest.sh
    "$HERE/vm.sh" put "$HERE/proofs/wordpress-updates.guest.sh" "$guest_run"
    "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/panel-screens.guest.sh $guest_run; restorecon -R /opt/sifruno-proof"
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "$guest_run\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/wordpress-updates-$stamp"
    transcript="$run.txt"
    # The panel binds the guest's loopback only; reach it through SSH on the
    # same port number, so the browser's Origin matches the panel's address.
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    : > "$stage/started"
    {
      if "$HERE/vm.sh" ssh "$guest_run start $guest $port"; then
        for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
        (cd "$REPO" && node scripts/devvm/proofs/wordpress-updates.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$domain" \
          "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      else
        touch "$stage/failed"
      fi
      if "$HERE/vm.sh" ssh "$guest_run finish $domain"; then : > "$stage/finished"; else touch "$stage/failed"; fi
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  wordpress-login)
    stage="$(mktemp -d)"
    tunnels=()
    guest_run=/opt/sifruno-proof/wordpress-login.guest.sh
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/wplogin-$stamp"
    domain="wplogin$$.proof.test"
    other="wpother$$.proof.test"
    # A run that stops early still has its websites, panel and broker taken
    # away, and the VM's PHP settings put back.
    # shellcheck disable=SC2317 # called by the EXIT trap below
    finish_run() {
      [ -e "$stage/finished" ] || [ ! -e "$stage/started" ] || "$HERE/vm.sh" ssh "$guest_run finish $domain $other" || true
      for tunnel in "${tunnels[@]}"; do kill "$tunnel" 2>/dev/null || true; done
      rm -rf -- "$stage"
    }
    trap finish_run EXIT
    # One port for the panel, one for the web server's port 80.
    read -r port web_port < <(python3 -c 'import socket
s = [socket.socket() for _ in range(2)]
for x in s: x.bind(("127.0.0.1", 0))
print(*(x.getsockname()[1] for x in s))')
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a
    # file; a few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The guest runs this release's LSCache stores step from install.sh, and
    # wordpress-updates.guest.sh starts the broker and the panel.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    "$HERE/vm.sh" put "$HERE/proofs/wordpress-updates.guest.sh" /opt/sifruno-proof/wordpress-updates.guest.sh
    "$HERE/vm.sh" put "$HERE/proofs/wordpress-login.guest.sh" "$guest_run"
    "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/wordpress-updates.guest.sh $guest_run; restorecon -R /opt/sifruno-proof"
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
# logs ID SINCE: the guest also needs to know where the panel's own log is.
if [ "\$1" = logs ]; then set -- logs "\$2" "$guest" "\$3"; fi
exec "$HERE/vm.sh" ssh "$guest_run\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/wordpress-login-$stamp"
    transcript="$run.txt"
    # The panel binds the guest's loopback only; reach it through SSH on the
    # same port number, so the browser's Origin matches the panel's address.
    "$HERE/vm.sh" forward "$port" &
    tunnels+=($!)
    "$HERE/vm.sh" forward "$web_port" 80 &
    tunnels+=($!)
    : > "$stage/started"
    {
      if "$HERE/vm.sh" ssh "$guest_run start $guest $port"; then
        for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
        (cd "$REPO" && node scripts/devvm/proofs/wordpress-login.qa.mjs "http://127.0.0.1:$port" "$web_port" "$stage/state/operator/access.key" "$run" "$domain" "$other" \
          "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      else
        touch "$stage/failed"
      fi
      if "$HERE/vm.sh" ssh "$guest_run finish $domain $other"; then : > "$stage/finished"; else touch "$stage/failed"; fi
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  staging | copy-live)
    what="$1"
    stage="$(mktemp -d)"
    tunnel=""
    guest_run=/opt/sifruno-proof/staging.guest.sh
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/$what-$stamp"
    domain="stag$$.proof.test"
    # A run that stops early still has its websites, panel and broker taken
    # away, and the VM's PHP settings put back.
    # shellcheck disable=SC2317 # called by the EXIT trap below
    finish_run() {
      [ -e "$stage/finished" ] || [ ! -e "$stage/started" ] || "$HERE/vm.sh" ssh "$guest_run finish $domain test.$domain test2.$domain" || true
      if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null || true; fi
      rm -rf -- "$stage"
    }
    trap finish_run EXIT
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a
    # file; a few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The guest runs this release's LSCache stores step from install.sh;
    # wordpress-updates.guest.sh starts the broker and the panel,
    # wordpress-login.guest.sh takes the websites away, and
    # panel-screens.guest.sh lets the broker's key into the backup storage.
    "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
    for file in wordpress-updates wordpress-login panel-screens staging; do
      "$HERE/vm.sh" put "$HERE/proofs/$file.guest.sh" "/opt/sifruno-proof/$file.guest.sh"
    done
    "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/install.sh /opt/sifruno-proof/wordpress-updates.guest.sh /opt/sifruno-proof/wordpress-login.guest.sh /opt/sifruno-proof/panel-screens.guest.sh $guest_run; restorecon -R /opt/sifruno-proof"
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "$guest_run\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/$what-$stamp"
    transcript="$run.txt"
    # The panel binds the guest's loopback only; reach it through SSH on the
    # same port number, so the browser's Origin matches the panel's address.
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    : > "$stage/started"
    {
      if "$HERE/vm.sh" ssh "$guest_run start $guest $port"; then
        for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
        (cd "$REPO" && node "scripts/devvm/proofs/$what.qa.mjs" "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "$domain" \
          "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
      else
        touch "$stage/failed"
      fi
      if "$HERE/vm.sh" ssh "$guest_run finish $domain test.$domain test2.$domain"; then : > "$stage/finished"; else touch "$stage/failed"; fi
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  whm-token)
    # WHM_TOKEN_SIFRUNO and WHM_TOKEN_PANELCTL name programs of another build
    # to run instead of this source's.
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/whm-token-$stamp"
    if [ -n "${WHM_TOKEN_SIFRUNO:-}" ]; then cp "$WHM_TOKEN_SIFRUNO" "$stage/sifruno"; else build "$stage/sifruno" ./cmd/sifruno; fi
    if [ -n "${WHM_TOKEN_PANELCTL:-}" ]; then cp "$WHM_TOKEN_PANELCTL" "$stage/panelctl"; else build "$stage/panelctl" ./cmd/panelctl; fi
    install -d "$stage/dist" && printf '<!doctype html><title>Proof</title>' >"$stage/dist/index.html"
    "$HERE/vm.sh" ssh "install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest $guest/dist"
    for file in sifruno panelctl dist/index.html; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/whm-token.guest.sh" /opt/sifruno-proof/whm-token.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/whm-token.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/whm-token-$stamp.txt"
    status=0
    "$HERE/vm.sh" ssh "/opt/sifruno-proof/whm-token.guest.sh $guest; code=\$?; rm -rf -- $guest; exit \$code" 2>&1 | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  whmcs-module)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/whmcs-$stamp"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    tar -czf "$stage/whmcs.tgz" -C "$REPO/integrations/whmcs" modules tests/stubs.php tests/stubs-db.php -C "$HERE/proofs" whmcs-module.drive.php
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    for file in sifruno whmcs.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/whmcs-module.guest.sh" /opt/sifruno-proof/whmcs-module.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/whmcs-module.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/whmcs-module-$stamp.txt"
    domain="whmcs$$.proof.test"
    status=0
    "$HERE/vm.sh" ssh "/opt/sifruno-proof/whmcs-module.guest.sh $guest $domain" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  fossbilling-module)
    stage="$(mktemp -d)"
    trap 'rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/fossbilling-$stamp"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    tar -czf "$stage/fossbilling.tgz" -C "$REPO/integrations/fossbilling" library tests/stubs.php -C "$HERE/proofs" fossbilling-module.drive.php
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    for file in sifruno fossbilling.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/fossbilling-module.guest.sh" /opt/sifruno-proof/fossbilling-module.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/fossbilling-module.guest.sh; restorecon -R /opt/sifruno-proof'
    mkdir -p "$OUT"
    transcript="$OUT/fossbilling-module-$stamp.txt"
    domain="billing$(date +%s | tail -c 6).proof.test"
    status=0
    "$HERE/vm.sh" ssh "/opt/sifruno-proof/fossbilling-module.guest.sh $guest $domain" | tee "$transcript" || status=$?
    echo "Transcript: $transcript"
    exit "$status"
    ;;
  servers)
    stage="$(mktemp -d)"
    tunnels=()
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/customers-$stamp"
    other="/var/lib/sifpanel/servers-$stamp"
    work="/opt/sifruno-proof/servers-$stamp"
    finish="/opt/sifruno-proof/servers.guest.sh finish $work $guest $other"
    trap 'for t in "${tunnels[@]}"; do kill "$t" 2>/dev/null || true; done; "$HERE/vm.sh" ssh "$finish" || true; rm -rf -- "$stage"' EXIT
    free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
    port="$(free_port)"
    tls_port="$(free_port)"
    other_port="$(free_port)"
    other_tls="$(free_port)"
    off_port="$(free_port)"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    # Seed both states here so the browser can read each access key from a file.
    for name in here other; do
      timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/$name/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
      test -s "$stage/$name/state/operator/access.key"
      tar -czf "$stage/$name.tgz" -C "$stage/$name" state
    done
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest $other" || true
    for file in hostbroker brokerdrive; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for dir in "$guest" "$other"; do
      "$HERE/vm.sh" put "$stage/sifruno" "$dir/sifruno"
      "$HERE/vm.sh" put "$stage/dist.tgz" "$dir/dist.tgz"
    done
    "$HERE/vm.sh" put "$stage/here.tgz" "$guest/state.tgz"
    "$HERE/vm.sh" put "$stage/other.tgz" "$other/state.tgz"
    for file in customer-login.guest.sh servers.guest.sh; do
      "$HERE/vm.sh" put "$HERE/proofs/$file" "/opt/sifruno-proof/$file"
    done
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/brokerdrive /opt/sifruno-proof/customer-login.guest.sh /opt/sifruno-proof/servers.guest.sh; restorecon -R /opt/sifruno-proof'
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
# token TLSPORT OFFPORT | kept | kept-manage | gone: servers.guest.sh in the VM with this
# run's folders; the token comes on stdin.
command="/opt/sifruno-proof/servers.guest.sh \$1 $work"
case "\$1" in
  token) command+=" $guest \$2 \$3" ;;
  kept | kept-manage) command+=" $guest $other" ;;
  gone) command+=" $guest" ;;
esac
exec "$HERE/vm.sh" ssh "\$command"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/servers-$stamp"
    transcript="$run.txt"
    for p in "$port" "$other_port" "$other_tls"; do
      "$HERE/vm.sh" forward "$p" &
      tunnels+=("$!")
    done
    {
      # The CA first: a panel reads the trust store when it first needs it.
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/servers.guest.sh prepare $work" || touch "$stage/failed"
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/customer-login.guest.sh start $guest $port $tls_port" || touch "$stage/failed"
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/servers.guest.sh start-other $work $other $other_port $other_tls" || touch "$stage/failed"
      for p in "$port" "$other_port"; do
        for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$p/" && break; sleep 1; done
      done
      (cd "$REPO" && node scripts/devvm/proofs/servers.qa.mjs "http://127.0.0.1:$port" "$stage/here/state/operator/access.key" \
        "http://127.0.0.1:$other_port" "$stage/other/state/operator/access.key" "$other_tls" "$off_port" "$run" "$(date +%s | tail -c 6)" \
        "${SIFRUNO_PROOF_CHROME:-}" "$stage/guest") || touch "$stage/failed"
      # Here and not only in the trap, so that the transcript says what was
      # left behind and the proof fails for it.
      "$HERE/vm.sh" ssh "$finish" || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  customer-login | customer-people | customer-resellers | reseller-websites | several-websites | website-use | services | try-again | git-deploy | git-previews | security-waf | translations | white-label | status-page | own-certificate | mcp | security-advice | terminal | container | folder-guard | security-malware)
    proof="$1"
    old=""
    if [ "$proof" = git-previews ]; then old="${2:-}"; fi
    if [ -n "$old" ] && [ ! -f "$old" ]; then echo "No such file: $old" >&2; exit 1; fi
    stage="$(mktemp -d)"
    tunnel_web=""
    tunnel_tls=""
    # What ends in the guest what this proof may leave there, on every way out.
    # The browser's part asks for it too, but may never start, or be killed.
    finish=""
    # "|| true": the restart in the container proof has ended a tunnel already,
    # and a kill that finds nothing must not end the clean-up, nor fail the run.
    trap 'if [ -n "$finish" ]; then "$HERE/vm.sh" ssh "$finish" >/dev/null 2>&1 || echo "proof.sh: the guest may still run what this proof started. End it there: $finish" >&2; fi; if [ -n "$tunnel_web" ]; then kill "$tunnel_web" 2>/dev/null || true; fi; if [ -n "$tunnel_tls" ]; then kill "$tunnel_tls" 2>/dev/null || true; fi; if [ -s "$stage/tunnels" ]; then xargs kill < "$stage/tunnels" 2>/dev/null || true; fi; rm -rf -- "$stage"' EXIT
    # The container proof restarts the VM. An installed Sifruno that starts with
    # it would render the websites again as its own version knows them.
    if [ "$proof" = container ] && "$HERE/vm.sh" ssh 'systemctl is-enabled --quiet sifruno-broker 2>/dev/null'; then
      echo "proof.sh: the Sifruno installed on the VM starts at boot, and this proof restarts the VM. First run: scripts/devvm/vm.sh ssh 'systemctl disable --now sifruno sifruno-broker'" >&2
      exit 1
    fi
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/customers-$stamp"
    free_port() { python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])'; }
    port="$(free_port)"
    tls_port="$(free_port)"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its operator key from a
    # file; a few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/customer-login.guest.sh" /opt/sifruno-proof/customer-login.guest.sh
    # Its "storage" lets the broker's key into the stand-in backup storage.
    "$HERE/vm.sh" put "$HERE/proofs/panel-screens.guest.sh" /opt/sifruno-proof/panel-screens.guest.sh
    script="panel-screens.guest.sh"
    # An option of the broker's own, for the proof that needs one.
    broker_option=""
    # Options of the panel's own, for the proof that needs some.
    panel_options=""
    if [ "$proof" = container ]; then
      script="container.guest.sh"
      broker_option="--containers"
      build "$stage/brokerdrive" ./scripts/devvm/brokerdrive
      "$HERE/vm.sh" put "$stage/brokerdrive" /opt/sifruno-proof/brokerdrive
      "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/brokerdrive"
      "$HERE/vm.sh" put "$HERE/proofs/$script" "/opt/sifruno-proof/$script"
    fi
    if [ "$proof" = git-deploy ]; then
      script="git-deploy.guest.sh"
      build "$stage/sifruno-files" ./cmd/sifruno-files
      "$HERE/vm.sh" put "$stage/sifruno-files" /opt/sifruno-proof/sifruno-files
      "$HERE/vm.sh" put "$HERE/proofs/$script" "/opt/sifruno-proof/$script"
    elif [ "$proof" = git-previews ]; then
      # The address previews are named after, one for documents: nothing asks
      # a name server, since the guest's part sends the Host itself.
      script="git-previews.guest.sh"
      panel_options="--dns-ip 203.0.113.10"
      build "$stage/sifruno-files" ./cmd/sifruno-files
      "$HERE/vm.sh" put "$stage/sifruno-files" /opt/sifruno-proof/sifruno-files
      "$HERE/vm.sh" put "$HERE/proofs/git-deploy.guest.sh" /opt/sifruno-proof/git-deploy.guest.sh
      "$HERE/vm.sh" put "$REPO/scripts/install/sifruno-rollback" /opt/sifruno-proof/sifruno-rollback
      "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/git-deploy.guest.sh; rm -f /opt/sifruno-proof/hostbroker-old"
      if [ -n "$old" ]; then
        "$HERE/vm.sh" put "$old" /opt/sifruno-proof/hostbroker-old
        "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/hostbroker-old"
      fi
      "$HERE/vm.sh" put "$HERE/proofs/$script" "/opt/sifruno-proof/$script"
    elif [ "$proof" = terminal ] || [ "$proof" = services ] || [ "$proof" = folder-guard ] || [ "$proof" = translations ] || [ "$proof" = mcp ] || [ "$proof" = white-label ] || [ "$proof" = status-page ] || [ "$proof" = security-waf ] || [ "$proof" = own-certificate ] || [ "$proof" = security-malware ] || [ "$proof" = security-advice ]; then
      script="$proof.guest.sh"
      # Website certificates from Pebble, which provision.sh installs, as in
      # domain-certificates: its DNS answers 127.0.0.1 for every name.
      if [ "$proof" = own-certificate ]; then panel_options="--acme-email admin@proof.test --acme-directory https://127.0.0.1:14000/dir --acme-ca-file /etc/pebble/api-ca.pem --acme-test-probe-loopback"; fi
      # Its website's DNS zone: the names of this server and an address for documents.
      if [ "$proof" = services ]; then panel_options="--dns-ns1 ns1.proof.test --dns-ns2 ns2.proof.test --dns-ip 203.0.113.10"; fi
      # The page lists Email and DNS when the panel is set up for them.
      if [ "$proof" = status-page ]; then panel_options="--mail-host mail.proof.test --dns-ns1 ns1.proof.test --dns-ns2 ns2.proof.test --dns-ip 203.0.113.10"; fi
      # The firewall: the broker offers it, and the guest's part installs it
      # with install.sh's own step_waf, its pins and its base file.
      if [ "$proof" = security-waf ]; then
        broker_option="--waf"
        "$HERE/vm.sh" ssh "install -d -m 0755 /opt/sifruno-proof/waf"
        "$HERE/vm.sh" put "$REPO/scripts/install/install.sh" /opt/sifruno-proof/install.sh
        "$HERE/vm.sh" put "$REPO/scripts/install/waf/sifruno-waf.conf" /opt/sifruno-proof/waf/sifruno-waf.conf
      fi
      "$HERE/vm.sh" put "$HERE/proofs/$script" "/opt/sifruno-proof/$script"
    fi
    "$HERE/vm.sh" ssh "chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/customer-login.guest.sh /opt/sifruno-proof/panel-screens.guest.sh /opt/sifruno-proof/$script; restorecon -R /opt/sifruno-proof"
    if [ "$proof" = terminal ] || [ "$proof" = services ] || [ "$proof" = folder-guard ] || [ "$proof" = security-waf ] || [ "$proof" = own-certificate ] || [ "$proof" = security-malware ] || [ "$proof" = security-advice ] || [ "$proof" = status-page ]; then finish="/opt/sifruno-proof/$script finish"; fi
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
# restart: the panel as customer-login.guest.sh started it.
if [ "\$1" = restart ]; then exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/customer-login.guest.sh restart $guest $port $tls_port"; fi
# For the container proof: from-outside asks from this computer; reboot
# restarts the VM and opens the ways to the panel again; panel starts the
# broker and the panel with the state they had.
case "\$1" in
  from-outside)
    . "${SIFRUNO_DEVVM_DIR:-$HOME/.cache/sifruno-devvm}/ports"
    exec curl -sk --noproxy '*' --max-time 60 --resolve "\$2:\$HTTPS_PORT:127.0.0.1" -H "Host: \$2" \${4:+-H "\$4"} "https://\$2:\$HTTPS_PORT\$3" ;;
  reboot)
    before="\$("$HERE/vm.sh" ssh cat /proc/sys/kernel/random/boot_id)"
    "$HERE/vm.sh" ssh systemctl reboot 2>/dev/null
    xargs kill < "$stage/tunnels" 2>/dev/null
    : > "$stage/tunnels"
    for _ in \$(seq 1 120); do
      after="\$(timeout 30 "$HERE/vm.sh" ssh cat /proc/sys/kernel/random/boot_id 2>/dev/null)"
      if [ -n "\$after" ] && [ "\$after" != "\$before" ]; then
        for p in $port $tls_port; do setsid nohup "$HERE/vm.sh" forward "\$p" >/dev/null 2>&1 < /dev/null & echo \$! >> "$stage/tunnels"; done
        echo "the VM is up again"; exit 0
      fi
      sleep 5
    done
    echo "the VM did not come back"; exit 1 ;;
  broker-runs) exec "$HERE/vm.sh" ssh 'if pgrep -x hostbroker >/dev/null || pgrep -x sifruno >/dev/null; then echo yes; else echo no; fi' ;;
  panel) exec "$HERE/vm.sh" ssh "PANEL_OPTIONS='$panel_options' /opt/sifruno-proof/customer-login.guest.sh again $guest $port $tls_port $broker_option" ;;
  secret) set -- secret "\$2" "$guest" ;;
  brand) set -- check "$guest" ;;
  passwords) set -- passwords "$guest" ;;
  setting) set -- setting "$guest" ;;
  traces) shift; set -- traces "$guest" "\$@" ;;
  rollback) set -- rollback "$guest" ;;
esac
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/$script\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/$proof-$stamp"
    transcript="$run.txt"
    domain="cl$(date +%s | tail -c 6).proof.test"
    # The panel binds the guest's loopback only; reach both listeners through
    # SSH on the same port numbers, so Origins and the setup link match.
    "$HERE/vm.sh" forward "$port" &
    tunnel_web=$!
    "$HERE/vm.sh" forward "$tls_port" &
    tunnel_tls=$!
    printf '%s\n' "$tunnel_web" "$tunnel_tls" > "$stage/tunnels"
    {
      "$HERE/vm.sh" ssh "PANEL_OPTIONS='$panel_options' /opt/sifruno-proof/customer-login.guest.sh start $guest $port $tls_port $broker_option" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node "scripts/devvm/proofs/$proof.qa.mjs" "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" "make:$domain" \
        "${SIFRUNO_PROOF_CHROME:-}" "https://panel.sifruno.test:$tls_port" "$stage/guest") || touch "$stage/failed"
      # several-websites and mcp make no customer, so there is no customers.json to read.
      [ "$proof" = several-websites ] || [ "$proof" = mcp ] || "$HERE/vm.sh" ssh "/opt/sifruno-proof/customer-login.guest.sh check $guest" || touch "$stage/failed"
      [ "$proof" != translations ] || "$HERE/vm.sh" ssh "/opt/sifruno-proof/translations.guest.sh check $port" || touch "$stage/failed"
    } 2>&1 | tee "$transcript"
    echo "Transcript: $transcript (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  panel-shell)
    stage="$(mktemp -d)"
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/opt/sifruno-proof/panel-$stamp"
    # This run's panel holds the guest's ports 443 and 8082, and its relay
    # port 80, until stopped; a later proof on the same server needs them
    # (docs/proofs/real-server-2026-11-25/pr20-rerun.txt). Both are stopped
    # on every way out, passed or failed, by their PID files and names.
    # The web server that an earlier proof installed holds both ports too, so
    # it rests meanwhile.
    # shellcheck disable=SC2317 # called by the EXIT trap below
    stop_panel() {
      "$HERE/vm.sh" ssh "pkill -F $guest/panel.pid -x sifruno; pkill -F /opt/sifruno-proof/relay.pid -f panel-relay.py; rm -f /opt/sifruno-proof/relay.pid; if [ -e $guest/web-server-rests ]; then systemctl start lsws; fi; true" >/dev/null 2>&1 ||
        echo "proof.sh: this run's panel may still run in the guest, holding ports 443 and 8082. Stop it there: pkill -F $guest/panel.pid -x sifruno" >&2
      rm -rf -- "$stage"
    }
    trap stop_panel EXIT
    # shellcheck disable=SC1091
    . "${SIFRUNO_DEVVM_DIR:-$HOME/.cache/sifruno-devvm}/ports"
    build "$stage/sifruno" ./cmd/sifruno
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser checks can read its operator key
    # without the key ever leaving a file. A few seconds is enough to create it.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    # Each run gets its own directory in the disposable VM; stop the last one.
    "$HERE/vm.sh" ssh "pkill -x sifruno; if [ -f /opt/sifruno-proof/relay.pid ]; then kill \$(cat /opt/sifruno-proof/relay.pid) 2>/dev/null; fi; install -d -m 0700 $guest; if systemctl is-active -q lsws; then touch $guest/web-server-rests; systemctl stop lsws; fi" || true
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/panel-relay.py" /opt/sifruno-proof/panel-relay.py
    # The panel accepts browser writes only from its own origin, so it listens
    # on the same port number QEMU forwards from this host to guest port 80.
    "$HERE/vm.sh" ssh "set -e; cd $guest; tar -xzf dist.tgz; tar -xzf state.tgz; chmod 0755 sifruno; restorecon -R /opt/sifruno-proof; \
      (nohup ./sifruno --listen 127.0.0.1:$HTTP_PORT --sites-listen 127.0.0.1:8082 --state ./state --ui ./dist --https-listen 0.0.0.0:443 --panel-host panel.sifruno.test > panel.log 2>&1 & echo \$! > panel.pid); \
      nohup /usr/bin/python3 /opt/sifruno-proof/panel-relay.py $HTTP_PORT > relay.log 2>&1 & echo \$! > /opt/sifruno-proof/relay.pid"
    # Python starts slowly under software emulation; wait for the relay.
    for _ in $(seq 90); do curl -fs -o /dev/null "http://127.0.0.1:$HTTP_PORT/" && break; sleep 2; done
    # The guest also serves HTTPS on 443 (QEMU forwards HTTPS_PORT to it) for
    # panel.sifruno.test with a self-signed certificate; the browser checks
    # that it serves the fingerprint the panel printed at start.
    fingerprint="$("$HERE/vm.sh" ssh "grep -o 'SHA-256 [0-9A-F:]*' $guest/panel.log | head -1 | cut -d' ' -f2")"
    mkdir -p "$OUT"
    run="$OUT/panel-shell-$stamp"
    transcript="$run.txt"
    status=0
    {
      # shellcheck disable=SC2016 # expands in the guest
      "$HERE/vm.sh" ssh 'echo "guest: $(cat /etc/almalinux-release), kernel $(uname -r), SELinux $(getenforce)"'
      (cd "$REPO" && node scripts/devvm/proofs/panel-shell.qa.mjs "http://127.0.0.1:$HTTP_PORT" "$stage/state" "$run" "${SIFRUNO_PROOF_CHROME:-}" "https://panel.sifruno.test:$HTTPS_PORT" "$fingerprint")
    } | tee "$transcript" || status=$?
    echo "Transcript: $transcript (screenshots in $run/)"
    exit "$status"
    ;;
  panel-screens)
    stage="$(mktemp -d)"
    tunnel=""
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/panel-screens.guest.sh finish" >/dev/null 2>&1 || true; rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/screens-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/sifruno-files" ./cmd/sifruno-files
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its access key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    "$HERE/vm.sh" put "$stage/sifruno-files" /opt/sifruno-proof/sifruno-files
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/panel-screens.guest.sh" /opt/sifruno-proof/panel-screens.guest.sh
    "$HERE/vm.sh" put "$HERE/proofs/email.client.py" /opt/sifruno-proof/email.client.py
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/panel-screens.guest.sh; restorecon -R /opt/sifruno-proof'
    # The words the browser script gives become one quoted command in the VM.
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
[ "\$1" != rebuild ] || set -- rebuild "$guest" "$port"
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/panel-screens.guest.sh\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/panel-screens-$stamp"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/panel-screens.guest.sh start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/panel-screens.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" \
        "ps$(date +%s | tail -c 6).proof.test" "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
    } 2>&1 | tee "$run.txt"
    echo "Transcript: $run.txt (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  plans)
    stage="$(mktemp -d)"
    tunnel=""
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/panel-screens.guest.sh finish" >/dev/null 2>&1 || true; rm -rf -- "$stage"' EXIT
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/plans-$stamp"
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/sifruno-files" ./cmd/sifruno-files
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its access key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    "$HERE/vm.sh" put "$stage/hostbroker" /opt/sifruno-proof/hostbroker
    "$HERE/vm.sh" put "$stage/sifruno-files" /opt/sifruno-proof/sifruno-files
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    # The panel and the broker start and stop as for panel-screens.
    "$HERE/vm.sh" put "$HERE/proofs/panel-screens.guest.sh" /opt/sifruno-proof/panel-screens.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/panel-screens.guest.sh; restorecon -R /opt/sifruno-proof'
    # What the browser script asks of the VM about one hosting account.
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
[[ "\$2" =~ ^[a-z][a-z0-9_-]{0,31}\$ ]] || exit 2
case "\$1" in
  slice) command="systemctl show -p TasksMax -p MemoryMax -p CPUQuotaPerSecUSec -p IOReadBandwidthMax user-\\\$(id -u \$2).slice" ;;
  fill) command="runuser -u \$2 -- fallocate -l 2200M /home/\$2/public_html/proof-fill" ;;
  empty) command="rm -f -- /home/\$2/public_html/proof-fill" ;;
  *) exit 2 ;;
esac
exec "$HERE/vm.sh" ssh "\$command"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/plans-$stamp"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/panel-screens.guest.sh start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/plans.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" \
        "pl$(date +%s | tail -c 6).proof.test" "$stage/guest" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
    } 2>&1 | tee "$run.txt"
    echo "Transcript: $run.txt (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  apps)
    stage="$(mktemp -d)"
    tunnel=""
    stamp="$(date -u +%Y%m%dT%H%M%SZ)"
    guest="/var/lib/sifpanel/apps-$stamp"
    trap 'if [ -n "$tunnel" ]; then kill "$tunnel" 2>/dev/null; fi; "$HERE/vm.sh" ssh "/opt/sifruno-proof/apps.guest.sh finish $guest" >/dev/null 2>&1 || true; rm -rf -- "$stage"' EXIT
    port="$(python3 -c 'import socket; s=socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')"
    build "$stage/sifruno" ./cmd/sifruno
    build "$stage/hostbroker" ./cmd/hostbroker
    build "$stage/panelctl" ./cmd/panelctl
    build "$stage/sifruno-files" ./cmd/sifruno-files
    (cd "$REPO" && npm run --silent panel:build >/dev/null)
    # Seed the state here so the browser can read its access key from a file.
    timeout 5 "$stage/sifruno" --listen 127.0.0.1:0 --sites-listen "" --state "$stage/state" --ui "$REPO/web/dist" >/dev/null 2>&1 || true
    test -s "$stage/state/operator/access.key"
    tar -czf "$stage/dist.tgz" -C "$REPO/web" dist
    tar -czf "$stage/state.tgz" -C "$stage" state
    "$HERE/vm.sh" ssh "systemctl stop sifruno sifruno-broker sifruno-broker-proof 2>/dev/null; pkill -x sifruno; install -d -m 0755 /opt/sifruno-proof; install -d -o sifpanel -g sifpanel -m 0700 $guest" || true
    for file in hostbroker panelctl sifruno-files; do
      "$HERE/vm.sh" put "$stage/$file" "/opt/sifruno-proof/$file"
    done
    for file in sifruno dist.tgz state.tgz; do
      "$HERE/vm.sh" put "$stage/$file" "$guest/$file"
    done
    "$HERE/vm.sh" put "$HERE/proofs/apps.guest.sh" /opt/sifruno-proof/apps.guest.sh
    "$HERE/vm.sh" ssh 'chmod 0755 /opt/sifruno-proof/hostbroker /opt/sifruno-proof/panelctl /opt/sifruno-proof/apps.guest.sh; restorecon -R /opt/sifruno-proof'
    cat > "$stage/guest" <<GUEST
#!/usr/bin/env bash
exec "$HERE/vm.sh" ssh "/opt/sifruno-proof/apps.guest.sh\$(printf ' %q' "\$@")"
GUEST
    chmod 0755 "$stage/guest"
    mkdir -p "$OUT"
    run="$OUT/apps-$stamp"
    "$HERE/vm.sh" forward "$port" &
    tunnel=$!
    {
      "$HERE/vm.sh" ssh "/opt/sifruno-proof/apps.guest.sh start $guest $port" || touch "$stage/failed"
      for _ in $(seq 30); do curl -fs -o /dev/null "http://127.0.0.1:$port/" && break; sleep 1; done
      (cd "$REPO" && node scripts/devvm/proofs/apps.qa.mjs "http://127.0.0.1:$port" "$stage/state/operator/access.key" "$run" \
        "a$(date +%s | tail -c 6).proof.test" "$stage/guest" "$guest" "$port" "${SIFRUNO_PROOF_CHROME:-}") || touch "$stage/failed"
    } 2>&1 | tee "$run.txt"
    echo "Transcript: $run.txt (screenshots in $run/)"
    [ ! -e "$stage/failed" ]
    ;;
  *)
    usage
    exit 2
    ;;
esac
