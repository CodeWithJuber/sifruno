// The Activity page's words: who made a change, what it was, how it
// ended, and what it was about, in a person's words. The server records
// the principal's actor, the route's operation, the ids in the address (and
// any its handler added), a variant word its handler may add, and the
// status (internal/activitylog). It records no body: a change whose handler
// adds no variant is named by its route only ("Suspended or resumed a
// website"). Pure functions; no React, no imports.

export interface ActivityEntry {
  id: number;
  at: string;
  actor: string;
  token: boolean;
  // Which admin or API token "local-operator" is. Empty or absent for
  // entries made before the panel kept them.
  admin?: string;
  access_key?: boolean;
  token_id?: string;
  token_name?: string;
  operation: string;
  method: string;
  route: string;
  ids: Record<string, string>;
  // A word the change's handler added ("suspended"); "" when none.
  variant: string;
  status: number;
  // The same change made count times in a row: at is the latest, since
  // the first.
  count: number;
  since: string;
  // Changes by this customer login before this one that were not listed.
  skipped: number;
  // The internet address a sign-in came from. Only the record of sign-ins
  // has it.
  address?: string;
}

// Each change the panel serves, by the operation it is recorded under.
// TestActivityWordsCoverEveryChange (internal/api/activity_test.go) fails
// when a change has no sentence here or a sentence names no change. A key
// "operation:variant" is the sentence for that variant (activityVariants
// in internal/api/activity.go); it wins over "operation".
// words:start
export const sentences: Readonly<Record<string, string>> = {
  // Websites
  "create-wordpress-website": "Started creating a WordPress website",
  "copy-website": "Started making a test copy of a website",
  "create-php-website": "Started creating a PHP website",
  "create-app-website": "Started creating a Joomla or Nextcloud website",
  "set-website-state": "Suspended or resumed a website",
  "set-website-state:suspended": "Suspended a website",
  "set-website-state:active": "Resumed a website",
  "delete-website": "Deleted a website",
  "set-website-php": "Changed a website's PHP version",
  "set-website-disk": "Increased a website's disk quota",
  "set-website-plan": "Changed a website's plan",
  "set-website-note": "Changed the admin's note of a website",
  "create-plan": "Made a plan",
  "save-plan": "Changed a plan",
  "delete-plan": "Deleted a plan",
  "set-website-php-settings": "Changed the PHP settings of a website",
  "set-website-php-settings:raised": "Raised a website's PHP limit by itself",
  "save-php-limits": "Changed how far customers may change PHP settings",
  "use-website-folder": "Repaired a website's folder",
  "add-website-domain": "Added a domain to a website",
  "remove-website-domain": "Removed a domain from a website",
  "add-website-redirect": "Added a redirect to a website",
  "remove-website-redirect": "Removed a redirect from a website",
  "set-website-always-https": "Changed Always use HTTPS on a website",
  "install-website-own-certificate": "Installed a website's own certificate",
  "free-website-certificate": "Asked for a free certificate for a website",
  "change-website-protection": "Changed the protected folders or blocked addresses of a website",
  "set-website-firewall": "Changed the web application firewall of a website",
  "set-firewall": "Changed the web application firewall for the server",
  "change-website-protection:protect-folder": "Set a password on a folder of a website",
  "change-website-protection:add-user": "Added a user to a protected folder of a website",
  "change-website-protection:set-password": "Changed the password of a protected folder's user",
  "change-website-protection:remove-user": "Removed a user from a protected folder of a website",
  "change-website-protection:unprotect-folder": "Took the password off a folder of a website",
  "change-website-protection:block-address": "Blocked an address on a website",
  "change-website-protection:unblock-address": "Unblocked an address on a website",
  "install-php-version": "Installed a PHP version on the server",
  // Malware scanning
  "install-malware-scanner": "Installed the malware scanner on the server",
  "change-malware-weekly": "Changed the weekly malware scan",
  "change-malware-weekly:on": "Turned on the weekly malware scan of every website",
  "change-malware-weekly:off": "Turned off the weekly malware scan",
  "scan-website-malware": "Scanned a website for malware",
  "quarantine-website-file": "Moved a file of a website to quarantine",
  "keep-website-file": "Marked a file a malware scan found as checked",
  "put-back-website-file": "Put a quarantined file of a website back",
  // A website's files
  "save-website-file": "Saved a file in a website",
  "upload-website-file": "Uploaded a file to a website",
  "create-website-folder": "Created a folder in a website",
  "rename-website-file": "Renamed or moved a file in a website",
  "delete-website-file": "Deleted a file or folder in a website, or moved it to the trash",
  "put-back-website-trash": "Put a file back from a website's trash",
  "purge-website-trash": "Deleted a file in a website's trash for good",
  "empty-website-trash": "Emptied a website's trash",
  "set-website-file-mode": "Changed a file's permissions in a website",
  "extract-website-archive": "Extracted an archive in a website",
  "compress-website-files": "Compressed files in a website",
  "copy-website-files": "Copied files in a website",
  "set-website-sftp-keys": "Changed the SFTP keys of a website",
  "connect-website-git": "Set the Git repository of a website",
  "deploy-website-git": "Deployed a website from Git",
  "deploy-website-git:stopped": "Tried to deploy a website from Git; files were in the way, so nothing changed",
  "set-website-git-automatic": "Changed the automatic deploys of a website",
  "set-website-git-automatic:on": "Turned on automatic deploys from Git for a website",
  "set-website-git-automatic:off": "Turned off automatic deploys from Git for a website",
  "set-website-git-previews": "Changed the previews of pull requests of a website",
  "set-website-git-previews:on": "Turned on previews of pull requests for a website",
  "set-website-git-previews:off": "Turned off previews of pull requests for a website; the ones there were are removed",
  "disconnect-website-git": "Disconnected a website from Git",
  "set-website-container": "Set the app in a container of a website",
  "start-website-container": "Started the app of a website",
  "stop-website-container": "Stopped the app of a website",
  "newest-website-container": "Asked for the newest image of a website's app",
  "remove-website-container": "Removed the app of a website; it shows its own files again",
  "set-website-cron": "Changed the cron jobs of a website",
  "run-website-cron": "Started a cron job of a website by hand",
  "save-mcp": "Changed whether AI assistants may connect",
  "save-mcp:on": "Let AI assistants connect to the panel",
  "save-mcp:off": "Stopped AI assistants from connecting to the panel",
  // Terminals. What is typed is never in the record: that entry is only for
  // the check that every change has a sentence.
  "save-website-terminals": "Changed whether admins may open terminals",
  "save-website-terminals:on": "Turned on terminals for admins",
  "save-website-terminals:off": "Turned off terminals for admins",
  "open-website-terminal": "Opened a terminal on a website",
  "type-in-website-terminal": "Typed in a terminal on a website",
  "close-website-terminal": "A terminal on a website ended",
  "close-website-terminal:exited": "A terminal on a website ended: its shell was closed",
  "close-website-terminal:not-started": "A terminal on a website ended: its shell did not start",
  "close-website-terminal:suspended": "A terminal on a website ended: the website was suspended",
  "close-website-terminal:deleted": "A terminal on a website ended: the website was deleted",
  "close-website-terminal:time": "A terminal on a website ended: it had been open for 8 hours",
  "close-website-terminal:stopping": "A terminal on a website ended: Sifruno was stopped or restarted",
  "close-website-terminal:switched-off": "A terminal on a website ended: terminals were turned off",
  "close-website-terminal:signed-out": "A terminal on a website ended: the sign-in that opened it was over",
  "close-website-terminal:idle": "A terminal on a website ended: no key was pressed for 15 minutes",
  "close-website-terminal:closed": "Ended a terminal on a website",
  "close-website-terminal:left": "A terminal on a website ended: its page was closed or lost its connection",
  "close-website-terminal:lost": "A terminal on a website ended: the server lost its connection to it",
  // Databases
  "create-site-database": "Created a database",
  "delete-site-database": "Deleted a database",
  "create-site-database-user": "Created a database user",
  "delete-site-database-user": "Deleted a database user",
  "set-site-database-user-password": "Changed a database user's password",
  "open-site-phpmyadmin": "Opened phpMyAdmin",
  "start-site-database-download": "Started a download of a database",
  "open-website-wordpress": "Opened WordPress admin, signed in",
  "open-website-wordpress:choice": "Asked who can open WordPress admin",
  "create-website-sign-in-link": "Made a sign-in link for a website's customer",
  "ensure-website-customer-login": "Gave a website to its client's customer login",
  // DNS
  "enable-website-dns": "Turned on DNS hosting for a website",
  "set-website-dns-records": "Changed a website's DNS records",
  "preview-website-dns-import": "Previewed importing DNS records into a website's zone",
  "import-website-dns-records": "Imported DNS records into a website's zone",
  "set-website-dns-nameservers": "Set the name servers of a website's DNS zone",
  "sign-website-dns": "Signed a website's DNS zone (DNSSEC)",
  "unsign-website-dns": "Stopped signing a website's DNS zone (DNSSEC)",
  "disable-website-dns": "Turned off DNS hosting for a website",
  // Email
  "enable-website-email": "Turned on email for a website",
  "set-website-email-allowance": "Changed a website's email allowance",
  "disable-website-email": "Turned off email for a website, deleting its mail",
  "create-website-mailbox": "Made a mailbox for a website",
  "set-website-mailbox-password": "Changed a mailbox's password",
  "set-website-mailbox-quota": "Changed a mailbox's size",
  "delete-website-mailbox": "Deleted a mailbox",
  "set-website-mailbox-reply": "Turned a mailbox's automatic reply on or off",
  "set-website-mailbox-spam": "Changed a mailbox's spam settings",
  "create-website-forwarder": "Made an email forwarder for a website",
  "change-website-forwarder": "Changed where an email forwarder's mail goes",
  "delete-website-forwarder": "Deleted an email forwarder",
  "set-website-catch-all": "Changed which mailbox gets mail for addresses that do not exist",
  "write-website-email-dns": "Wrote a website's email records into its DNS zone",
  "upload-website-mail-file": "Uploaded a cPanel backup file to bring a website's mailboxes",
  "look-website-email-move": "Listed a website's mailboxes and forwarders on its old server",
  "bring-website-mailboxes": "Made mailboxes from a website's old server here",
  "copy-website-mail": "Started copying a website's old mail from its old server",
  "stop-website-mail-copy": "Stopped copying a website's old mail",
  "finish-website-mail-move": "Finished the move of a website's mailboxes from its old server",
  // Backups
  "back-up-website": "Started a backup of a website",
  "restore-website-backup": "Started restoring a website from a backup",
  "restore-website-backup-file": "Started restoring a file or folder from a website's backup",
  "update-website-wordpress": "Started a WordPress update of a website, with a backup first",
  "put-website-copy-live": "Started putting a test copy live",
  "put-website-copy-live:both": "Started putting a test copy live, with its database",
  "put-website-copy-live:files": "Started putting the files of a test copy live",
  "put-website-back": "Started putting a website back after a test copy",
  "put-website-back:keep": "Kept a website as it is after a test copy",
  "drill-website-backup": "Started a restore test of a website's backup",
  "export-website": "Started making a cPanel backup file of a website",
  "set-backup-storage": "Changed the backup storage",
  "check-backup-storage-lock": "Checked whether this server can delete the backups in the storage",
  "show-backup-password": "Showed the backup storage password",
  "confirm-backup-password-saved": "Confirmed the backup password is kept safe",
  "open-backup-storage": "Opened old backups with their saved password",
  "copy-server-settings": "Started copying the server's own settings to the backup storage",
  "restore-old-website": "Started restoring an old website's backup into a website",
  // Moving a website here
  "open-migration-source": "Connected to another server to move a website",
  "connect-migration-whm": "Connected to a cPanel server to move a website",
  "sign-in-migration-whm": "Signed in again to a cPanel server a move is connected to",
  "confirm-migration-host-key": "Confirmed another server's identity",
  "install-migration-key": "Installed a key on another server",
  "cancel-migration-source": "Cancelled a connection to another server",
  "clear-stale-migration-key": "Marked a key on another server as removed",
  "upload-migration-archive": "Uploaded a backup file to move a website",
  "start-migration": "Started moving a website here",
  "verify-migration": "Checked a moved website",
  "accept-migration": "Accepted a moved website",
  "ready-migration": "Marked a moved website ready",
  // Hosting accounts
  "create-account": "Created a hosting account",
  "set-account-state": "Suspended or resumed a hosting account",
  "set-account-state:suspended": "Suspended a hosting account",
  "set-account-state:active": "Resumed a hosting account",
  "set-account-plan": "Changed a hosting account's plan and limits",
  "delete-account": "Deleted a hosting account",
  "abandon-account-create": "Cleaned up a hosting account that was not finished",
  "finish-account-delete": "Finished deleting a hosting account",
  // Customers and sign-in
  "operator-create-customer": "Created a customer login",
  "operator-customer-websites": "Changed which websites a customer login manages",
  "operator-customer-profile": "Changed the name and email kept for a customer login",
  "operator-customer-state": "Turned a customer login on or off",
  "operator-customer-setup-link": "Made a new setup link for a customer login",
  "operator-delete-customer": "Deleted a customer login",
  "operator-customer-setup-begin": "Started setting up a customer login",
  "operator-customer-setup-finish": "Finished setting up a customer login",
  "operator-password-reset-request": "Asked for a link to choose a new password",
  "operator-password-reset-open": "Opened a link to choose a new password",
  "operator-password-reset-finish": "Chose a new password from an emailed link",
  "operator-sign-in-link-finish": "Signed a customer in from a sign-in link",
  "operator-view-as": "Started viewing the panel as a customer",
  "operator-view-as-end": "Stopped viewing the panel as a customer",
  "operator-login": "Signed in",
  "operator-logout": "Signed out",
  "operator-reset-admin-sign-in": "Reset an admin's sign-in",
  "operator-add-admin": "Added an admin",
  "operator-admin-setup-link": "Made a new setup link for an admin",
  "operator-reset-other-admin": "Reset another admin's sign-in",
  "operator-remove-admin": "Removed an admin",
  "operator-add-person": "Added a person who signs in for a customer",
  "operator-person-setup-link": "Made a new setup link for a customer's person",
  "operator-remove-person": "Removed a customer's person",
  "operator-customer-add-person": "Added a person to a customer",
  "operator-customer-reseller": "Changed whether a customer is a reseller, or its limit",
  "operator-my-customer-create": "Added a reseller's customer",
  "operator-my-customer-websites": "Changed the websites of a reseller's customer",
  "operator-my-customer-profile": "Changed the name and email kept for a reseller's customer",
  "operator-my-customer-state": "Turned a reseller's customer on or off",
  "operator-my-customer-setup-link": "Made a new setup link for a reseller's customer",
  "operator-my-customer-delete": "Removed a reseller's customer",
  "operator-passkey-login-begin": "Started signing in with a passkey",
  "operator-passkey-login-finish": "Signed in with a passkey",
  "operator-revoke-session": "Signed out another session",
  "operator-revoke-other-sessions": "Signed out every other session",
  "operator-setup-totp": "Started setting up the admin login",
  "operator-setup-admin": "Set up the admin login",
  "operator-change-password": "Changed a sign-in password",
  "operator-authenticator-begin": "Started changing an authenticator app",
  "operator-authenticator-finish": "Changed an authenticator app",
  "operator-passkey-begin": "Started adding a passkey",
  "operator-passkey-finish": "Added a passkey",
  "operator-passkey-remove": "Removed a passkey",
  "operator-create-api-token": "Created an API token",
  "operator-revoke-api-token": "Revoked an API token",
  // This panel
  "save-host-contact": "Changed your business name and contact",
  "save-server-brand": "Changed the brand customers see",
  "reset-server-brand": "Removed the brand customers see",
  "save-my-brand": "Changed their own brand, for their customers",
  "reset-my-brand": "Removed their own brand",
  "save-customer-notice": "Changed the notice to customers",
  // What a customer asks its host for
  "send-website-request": "Asked the host for something for a website",
  "withdraw-website-request": "Withdrew a request to the host",
  "answer-customer-request": "Answered a customer's request",
  "answer-customer-request:done": "Marked a customer's request as done",
  "answer-customer-request:declined": "Declined a customer's request",
  "answer-my-customer-request": "Answered its customer's request",
  "answer-my-customer-request:done": "Marked its customer's request as done",
  "answer-my-customer-request:declined": "Declined its customer's request",
  "save-status-page": "Turned the status page on or off",
  "save-status-page:on": "Turned the status page on",
  "save-status-page:off": "Turned the status page off",
  "write-status-message": "Wrote a message on the status page",
  "write-status-message:problem": "Wrote about a problem on the status page",
  "write-status-message:maintenance": "Announced maintenance on the status page",
  "update-status-message": "Added an update to a message on the status page",
  "close-status-message": "Closed a message on the status page",
  "remove-status-message": "Removed a message from the status page",
  "save-alerts": "Changed the alert settings",
  "save-alert-limits": "Changed the limits from which alerts start",
  "send-test-alert": "Sent a test alert",
  "send-test-alert:not-sent": "Tried to send a test alert, which was not delivered",
  "add-webhook": "Added a program that is told of events",
  "change-webhook": "Changed a program that is told of events",
  "remove-webhook": "Removed a program that was told of events",
  "replace-webhook-secret": "Replaced the secret a program checks the panel's messages with",
  "send-test-webhook": "Sent a test message to a program",
  "send-test-webhook:not-sent": "Tried to send a test message to a program, which was not delivered",
  "save-outgoing-email": "Changed the email account the panel sends through",
  "save-outgoing-email:removed": "Removed the email account the panel sends through",
  "send-test-email": "Sent a test email",
  "send-test-email:not-sent": "Tried to send a test email, which was not sent",
  "send-test-email:unknown": "Sent a test email, which may not have arrived",
  "email-setup-link": "Emailed a setup link",
  "email-setup-link:not-sent": "Tried to email a setup link, which was not sent",
  "email-setup-link:unknown": "Emailed a setup link, which may not have arrived",
  "save-alert-emails": "Changed who is emailed alerts",
  "save-customer-emails": "Changed the emails to customers about disk space",
  "save-customer-emails:on": "Turned on emails to customers about disk space",
  "save-customer-emails:off": "Turned off emails to customers about disk space",
  "save-cron-emails": "Changed the emails to customers about failed cron jobs",
  "save-cron-emails:on": "Turned on emails to customers about failed cron jobs",
  "save-cron-emails:off": "Turned off emails to customers about failed cron jobs",
  "save-password-links": "Changed the links for a forgotten password",
  "save-password-links:on": "Turned on links for a forgotten password",
  "save-password-links:off": "Turned off links for a forgotten password",
  // AI help
  "save-ai-help": "Changed the AI help settings",
  "save-ai-help:on": "Turned AI help on",
  "save-ai-help:off": "Turned AI help off",
  "load-ai-help-models": "Asked an AI help service for its list of models",
  "preview-ai-help": "Prepared log lines for AI help, sending nothing",
  "send-ai-help": "Asked AI help to explain an error log",
  "send-ai-help:not-answered": "Asked AI help to explain an error log, without an answer",
  "set-website-ai-help-automatic": "Changed whether AI help may raise a website's PHP limits by itself",
  "set-website-ai-help-automatic:on": "Let AI help raise a website's PHP limits by itself",
  "set-website-ai-help-automatic:off": "Stopped AI help from raising a website's PHP limits by itself",
  "set-website-ai-help-automatic:stopped": "Stopped raising a website's PHP limits by itself",
  // Other servers
  "add-server": "Added a server to the Servers page",
  "change-server": "Changed a server on the Servers page",
  "remove-server": "Removed a server from the Servers page",
  "set-server-manage": "Let this panel manage websites on another server",
  "remove-server-manage": "Stopped this panel from managing websites on another server",
  "set-server-website-state": "Suspended or resumed a website on another server",
  "set-server-website-state:suspended": "Suspended a website on another server",
  "set-server-website-state:active": "Resumed a website on another server",
  "set-server-website-state:suspended-unknown": "Asked another server to suspend a website, which may not have been done",
  "set-server-website-state:active-unknown": "Asked another server to resume a website, which may not have been done",
  "dismiss-server-change": "Dismissed a note about a change on another server",
  "create-server-website": "Asked another server to make a WordPress website",
  "create-server-website:unknown": "Asked another server to make a WordPress website, which may not have been done",
  "start-update": "Started updating Sifruno",
  "start-panel-helper": "Restarted the panel from the Updates page",
  "restart-hosting-service": "Restarted a service of the server",
  "retry-mail-queue": "Tried messages in the mail queue again",
  "remove-mail-queue": "Removed messages from the mail queue",
  "install-security": "Started installing fail2ban and firewalld",
  "set-signin-blocking": "Turned sign-in blocking on or off",
  "unblock-address": "Unblocked an address blocked from signing in",
  "set-never-block": "Changed the addresses never blocked from signing in",
  "start-firewall": "Turned the firewall on",
  "dismiss-security-check": "Set a security check aside",
  "bring-back-security-check": "Brought a security check back",
  // Static sites (old)
  "create-site": "Created a static site",
  "import-site-archive": "Imported a static site from a ZIP file",
  "remove-native-site": "Deleted a static site",
  "change-site-name": "Renamed a static site",
  "change-site-domain": "Changed a static site's domain",
  "set-site-state": "Suspended or resumed a static site",
  "write-site-file": "Saved a file in a static site",
  "delete-site-file": "Deleted a file in a static site",
  "rename-site-file": "Renamed a file in a static site",
  "upload-site-file": "Uploaded files to a static site",
  "replace-site-file": "Replaced a static site's files",
  "backup-site": "Backed up a static site",
  "remove-native-site-backup": "Deleted a static site's backup",
  "restore-site": "Restored a static site from a backup",
  "preview-native-site-restore": "Previewed restoring a static site",
  "restore-native-file": "Restored a file in a static site",
  "preview-native-file-restore": "Previewed restoring a file in a static site",
  "restore-uploaded-site-archive": "Restored a static site from an uploaded ZIP file",
  "restore-uploaded-site-archive-preview": "Previewed restoring a static site from a ZIP file",
  "set-native-backup-schedule": "Changed a static site's backup schedule",
};
// words:end

const has = (key: string) => Object.prototype.hasOwnProperty.call(sentences, key);

// What was done, as a sentence: the variant's sentence when there is one,
// else the operation's. An operation the table does not know is shown by
// its method and path, so a new route is never invisible.
export function what(e: Pick<ActivityEntry, "operation" | "method" | "route"> & { variant?: string }): string {
  if (e.variant && has(`${e.operation}:${e.variant}`)) return sentences[`${e.operation}:${e.variant}`];
  return has(e.operation) ? sentences[e.operation] : `${e.method} ${e.route}`;
}

// Whether the sentence came from the table.
export function known(e: Pick<ActivityEntry, "operation">): boolean {
  return has(e.operation);
}

// An admin by username. The first one is often called just that: say it once.
const adminName = (username: string) => username === "admin" ? "Admin" : `Admin ${username}`;

// Who made the change, in a person's words.
export function who(e: Pick<ActivityEntry, "actor" | "token" | "admin" | "access_key" | "token_name">): string {
  // An API token and every admin act as "local-operator"; the fields beside
  // the actor say which. Entries from before them name neither. A token
  // entry with any other actor names that actor.
  if (e.actor === "local-operator") {
    if (e.token) return e.token_name ? `API token ${e.token_name}` : "An API token";
    if (e.admin) return adminName(e.admin);
    return e.access_key ? "Access key" : "Admin";
  }
  // The panel itself: a deploy from Git that nobody pressed a button for.
  if (e.actor === "automatic") return "Automatic deploy";
  // And AI help, on a website where an admin let it raise PHP limits by itself.
  if (e.actor === "ai-help") return "AI help";
  const viewing = /^admin:(\S+) as customer:(\S+)$/.exec(e.actor);
  if (viewing) {
    const admin = viewing[1] !== "local-operator" ? adminName(viewing[1]) : e.access_key ? "Access key" : "Admin";
    return `${admin}, viewing as ${viewing[2]}`;
  }
  if (e.actor.startsWith("customer:")) return `Customer ${e.actor.slice("customer:".length)}`;
  if (e.actor.startsWith("admin:")) return adminName(e.actor.slice("admin:".length));
  return e.actor;
}

// Which login signed in, when a customer's did.
export function signedIn(e: Pick<ActivityEntry, "actor">): string {
  return e.actor.startsWith("customer:") ? e.actor.slice("customer:".length) : "";
}

// How somebody signed in, for the record of sign-ins.
export function how(e: Pick<ActivityEntry, "operation" | "method" | "route" | "access_key">): string {
  switch (e.operation) {
    case "operator-login": return e.access_key ? "Signed in with the server's access key" : "Signed in with a password and a code";
    case "operator-passkey-login-finish": return "Signed in with a passkey";
    case "operator-customer-setup-finish": return "Signed in by setting up the login from its link";
    case "operator-password-reset-finish": return "Signed in by choosing a new password from an emailed link";
    case "operator-sign-in-link-finish": return "Signed in from a sign-in link";
    default: return what(e);
  }
}

// Where a sign-in came from. The server itself is what an SSH tunnel looks
// like too.
export function whereFrom(address: string | undefined): string {
  if (!address) return "from an unknown address";
  return address === "::1" || address.startsWith("127.") ? "from the server itself" : `from ${address}`;
}

// How it ended, only when it was not done: "Refused" when the panel would
// not let this person do it, "Failed" otherwise. undefined: done.
export function outcome(e: Pick<ActivityEntry, "status"> & { variant?: string }): "Refused" | "Failed" | "Not known" | undefined {
  if (e.status >= 200 && e.status < 400) return undefined;
  // Another server's answer was lost: it may have been done there.
  if (e.variant === "unknown" || e.variant?.endsWith("-unknown")) return "Not known";
  return e.status === 401 || e.status === 403 ? "Refused" : "Failed";
}

// What the change was about, from the entry's ids. A website is shown by
// its domain, as a link, when the websites list has it ("website"). When
// the list does not, the entry's own domain is shown as plain text
// ("domain": what the server called it when the change was made, which is
// how a website deleted since is still named); an entry without one reads
// "a deleted website" ("gone"), or "a website" when the list could not be
// read (domains undefined: "unlisted"). Other ids are named in words; the
// rest (a session's or a job's number) go under Technical details only.
export type Target =
  | { kind: "website"; accountId: string; domain: string }
  | { kind: "domain"; domain: string }
  | { kind: "gone"; accountId: string }
  | { kind: "unlisted"; accountId: string }
  | { kind: "named"; label: string; value: string };

const named: Readonly<Record<string, string>> = { username: "Customer login", name: "Database", user: "Database user", wordpress_user: "WordPress user", lines: "Log lines", service: "AI service", copy_domain: "Test copy", messages: "Messages", server_domain: "Website there", server: "Server" };

export function targets(e: Pick<ActivityEntry, "ids" | "route">, domains: ReadonlyMap<string, string> | undefined): Target[] {
  const out: Target[] = [];
  const account = e.ids.account_id ?? (e.route.startsWith("/api/v1/accounts/") ? e.ids.id : undefined);
  const recorded = e.ids.domain;
  if (account) {
    const domain = domains?.get(account);
    if (domain) out.push({ kind: "website", accountId: account, domain });
    else if (recorded) out.push({ kind: "domain", domain: recorded });
    else out.push(domains ? { kind: "gone", accountId: account } : { kind: "unlisted", accountId: account });
  } else if (recorded) {
    // A create names no account yet: link the website that has this domain
    // now, if there is one.
    let made: string | undefined;
    for (const [id, domain] of domains ?? []) if (domain === recorded) made = id;
    out.push(made ? { kind: "website", accountId: made, domain: recorded } : { kind: "domain", domain: recorded });
  }
  // A security check's id, such as signin_blocking, in words.
  if (e.ids.check) out.push({ kind: "named", label: "Check", value: e.ids.check.replaceAll("_", " ") });
  for (const key of ["username", "name", "user", "wordpress_user", "lines", "service", "copy_domain", "messages", "server_domain", "server"]) {
    const value = e.ids[key];
    if (!value) continue;
    const label = key === "service" && e.route.startsWith("/api/v1/hosting-services/") ? "Service" : key === "username" && (e.route.startsWith("/api/v1/session/admins/") ? "Admin" : e.route.startsWith("/api/v1/session/people/") ? "Person" : undefined);
    out.push({ kind: "named", label: label || named[key], value });
  }
  // The record keeps a name of plain letters and digits only. WordPress also
  // takes spaces and other alphabets: its number then says who.
  if (!e.ids.wordpress_user && e.ids.wordpress_user_id) out.push({ kind: "named", label: "WordPress user ID", value: e.ids.wordpress_user_id });
  // A limit AI help raised: which, and from what to what.
  if (e.ids.setting && e.ids.from && e.ids.to) out.push({ kind: "named", label: e.ids.setting, value: `from ${e.ids.from} to ${e.ids.to}` });
  // Saved with it: the memory_limit was above the website's memory.
  if (e.ids.setting && e.ids.memory) out.push({ kind: "named", label: "memory_limit", value: `from ${e.ids.memory} to the website's memory` });
  return out;
}

// What goes under Technical details: the status, the route, the variant,
// the run's first and last time, and every id.
export function technical(e: ActivityEntry): string {
  const lines = [`HTTP ${e.status}`, `${e.method} ${e.route}`, `Operation ${e.operation}${e.variant ? ` (${e.variant})` : ""}`, `Entry ${e.id}`];
  if (e.count > 1) lines.push(`${e.count} times, ${e.since} to ${e.at}`);
  else lines.push(`At ${e.at}`);
  if (e.address) lines.push(`Address ${e.address}`);
  if (e.token_id) lines.push(`API token ID ${e.token_id}`);
  if (e.skipped > 0) lines.push(`Not listed before it: ${e.skipped}`);
  for (const [k, v] of Object.entries(e.ids)) lines.push(`${k} ${v}`);
  return lines.join("\n");
}

// The search field: every word typed must appear in who, what, the domain
// or a named id, ignoring case. Plain substring checks in one pass each:
// nothing typed is turned into a pattern.
export function targetText(t: Target): string {
  switch (t.kind) {
    case "website": return t.domain;
    case "domain": return t.domain;
    case "gone": return "a deleted website";
    case "unlisted": return "a website";
    case "named": return `${t.label} ${t.value}`;
  }
}

export function matches(e: ActivityEntry, typed: string, domains: ReadonlyMap<string, string> | undefined, record: RecordKind = "changes"): boolean {
  const words = typed.toLowerCase().split(/\s+/).filter(Boolean).slice(0, 20);
  if (words.length === 0) return true;
  const parts = record === "signIns" ? [who(e), how(e), whereFrom(e.address), e.address ?? ""] : [who(e), what(e), ...targets(e, domains).map(targetText)];
  const haystack = parts.join(" \n ").toLowerCase();
  return words.every((w) => haystack.includes(w));
}

// ---- Repeats and what was not listed -----------------------------------------------

// "312 times, since 2:02 PM" (the date too when the run began on another
// day); undefined when the change was made once.
export function repeatText(e: Pick<ActivityEntry, "count" | "since" | "at">, locale?: string): string | undefined {
  if (e.count <= 1) return undefined;
  const sameDay = dayKey(e.since) === dayKey(e.at);
  return `${e.count.toLocaleString(locale ?? globalThis.panelLocale)} times, since ${sameDay ? timeOf(e.since, locale) : when(e.since, locale)}`;
}

export function skippedText(n: number, locale?: string, record: RecordKind = "changes"): string | undefined {
  if (n <= 0) return undefined;
  if (record === "signIns") return `${n.toLocaleString(locale ?? globalThis.panelLocale)} more ${n === 1 ? "sign-in" : "sign-ins"} by this login ${n === 1 ? "was" : "were"} not listed: too many in a short time.`;
  return n === 1
    ? "1 more change by this login was not listed: too many in a short time."
    : `${n.toLocaleString(locale ?? globalThis.panelLocale)} more changes by this login were not listed: too many in a short time.`;
}

// ---- Words for times -------------------------------------------------------------

// The panel's one style for a date with its time (as alerts-api.ts writes it).
export function when(iso: string, locale?: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "an unknown time";
  return (globalThis.panelDate ?? String)(d.toLocaleString(locale ?? globalThis.panelLocale, { dateStyle: "medium", timeStyle: "short" }));
}

// The time of day only, for a row under its day's heading.
export function timeOf(iso: string, locale?: string): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "an unknown time";
  return d.toLocaleTimeString(locale ?? globalThis.panelLocale, { timeStyle: "short" });
}

// The local day an instant falls on, as YYYY-MM-DD; "" when unreadable.
export function dayKey(iso: string | Date): string {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return "";
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
}

// A day's heading: "Today", "Yesterday", or the date.
export function dayHeading(iso: string, now: Date, locale?: string): string {
  const key = dayKey(iso);
  if (!key) return "An unknown day";
  if (key === dayKey(now)) return "Today";
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (key === dayKey(yesterday)) return "Yesterday";
  return (globalThis.panelDate ?? String)(new Date(iso).toLocaleDateString(locale ?? globalThis.panelLocale, { dateStyle: "full" }));
}

// Entries under their day, in the order given (newest first).
export function byDay<T extends { at: string }>(entries: readonly T[], now: Date, locale?: string): { key: string; heading: string; items: T[] }[] {
  const days: { key: string; heading: string; items: T[] }[] = [];
  for (const e of entries) {
    const key = dayKey(e.at);
    const last = days[days.length - 1];
    if (last && last.key === key) last.items.push(e);
    else days.push({ key, heading: dayHeading(e.at, now, locale), items: [e] });
  }
  return days;
}

// How long ago, in minutes, hours or days; "just now" under a minute.
export function ago(iso: string, now: Date): string {
  const minutes = Math.floor((now.getTime() - new Date(iso).getTime()) / 60000);
  if (!Number.isFinite(minutes)) return "at an unknown time";
  if (minutes < 1) return "just now";
  if (minutes < 60) return `${minutes} ${minutes === 1 ? "minute" : "minutes"} ago`;
  const hours = Math.floor(minutes / 60);
  if (hours < 48) return `${hours} ${hours === 1 ? "hour" : "hours"} ago`;
  return `${Math.floor(hours / 24)} days ago`;
}

// The two records of the page: the changes, and who signed in.
export type RecordKind = "changes" | "signIns";

export const emptyText = "No changes recorded yet. Changes made from now on appear here.";
export const noSignInsText = "No sign-ins recorded yet. Sign-ins from now on appear here.";

export const signInsKeptText = [
  "Kept here: each time somebody signed in to this panel, how, and from which internet address. A sign-in that was refused is not listed. One through an SSH tunnel comes from the server itself.",
  "If you do not know one of yours, change your password under Account, which signs you out everywhere else, and look at the passkeys there. For a customer's login, make a new setup link under Customers: the old password stops working.",
  "The newest 5,000 to 10,000 sign-ins are kept; older ones are deleted as new ones come in. The same person signing in the same way from the same address, within an hour, is listed once, with how many times.",
] as const;

// What the record keeps, and for how long, in plain words.
export const keptText = [
  "Kept here: each change made through this panel, by a signed-in admin or customer or an API token, and whether it worked. Not kept: what was only looked at, and what a change contained (no passwords, file contents or settings).",
  "The newest 5,000 to 10,000 changes are kept; older ones are deleted as new ones come in, so how far back this goes depends on how busy the server is. The same change made several times in a row, within an hour, is listed once, with how many times. A customer's login has up to 300 changes listed at once, then one more every minute; the rest are counted, not listed.",
] as const;

// What of the record is about one customer, as the server picks it
// (activityAbout in internal/api/activity.go).
export const aboutCustomerText = "Shown here: what this customer's login and the people who sign in for it changed, what others changed on them or on the websites it has now, and the making of the login and, with New website, of those websites. Not shown: websites it no longer has, and the start of a move. Before version 0.9.10 the record did not name the customer when its login was made or an admin started to view the panel as it, so those are missing.";
export const signInsOfCustomerText = "Shown here: this customer's own login and the people who sign in for it.";

// When the record has nothing to show: a title and a sentence.
export function emptyWords(record: RecordKind, failedOnly: boolean, ofCustomer: boolean): [string, string] {
  if (failedOnly) return ["Nothing failed", ofCustomer ? "Nothing recorded for this customer failed or was refused." : noFailuresText];
  if (!ofCustomer) return record === "signIns" ? ["No sign-ins yet", noSignInsText] : ["No changes yet", emptyText];
  return record === "signIns"
    ? ["No sign-ins in the record", "The record has no sign-in by this customer or its people. Older sign-ins are not kept."]
    : ["No changes in the record", "The record has no change by this customer or its people, or on its login and websites. Older changes are not kept."];
}

// The line under the last entry when nothing older is kept.
export const endText = "The record starts here. Older changes are not kept.";
export const signInsEndText = "The record starts here. Older sign-ins are not kept.";
export const endOfCustomerText = "The record has nothing older about this customer.";
export const noFailuresText = "Nothing recorded failed or was refused.";
export const noMatchText = "No change loaded matches the search.";
export const noSignInMatchText = "No sign-in loaded matches the search.";

// The count line above the list ("60 changes loaded", "3 of 60 match").
export function countLine(shown: number, loaded: number, filtered: boolean, record: RecordKind = "changes"): string {
  const [one, many] = record === "signIns" ? ["sign-in", "sign-ins"] : ["change", "changes"];
  if (!filtered) return `${loaded} ${loaded === 1 ? one : many} loaded`;
  return `${shown} of ${loaded} ${shown === 1 ? "matches" : "match"}`;
}
