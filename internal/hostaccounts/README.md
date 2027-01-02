# Native Linux account foundation

This package separates an unprivileged controller, the panel, from a root-only
broker on a local Unix socket. It began with managed regular Linux identities:
subordinate ID ranges, private primary groups, homes, public_html directories
and SFTP keys, which the first part below describes. Every other root step of
the panel came to the same broker since, each as a fixed, typed operation with
a section of its own: the web server and PHP, certificates, WordPress, files,
Git, backups, scheduled jobs, DNS zones, email, and moves in and out. A
website's databases and their users are `internal/dbhost`'s. In the panel and
in the guides the broker is called the Panel helper.

The broker requires an explicitly declared dedicated root-owned state directory
(0700), managed homes parent (0755), and root-owned nonwritable socket parent
(0755). It never silently changes unrelated /home or host policy. The socket is
exclusive0600 and controller-owned inside that root-owned parent. An existing
socket is refused; only the broker's original socket inode is removed on normal
shutdown. Broker SO_PEERCRED admission allows exactly one existing non-root
controller UID, rejecting root and other identities. The controller UID must
lie outside the account range, 20000 to 60000; the broker and hostsetup
refuse one inside it. Clients validate socket
ownership/mode, root parent authority and root server peer credentials. The
broker has no network listener, and no operation takes a command to run as root.

Native execution requires preinstalled regular root-owned binaries at fixed
paths: /usr/sbin/groupadd, useradd, usermod, userdel, groupdel (abandoning a
create, below), nologin; /usr/bin/passwd,
chage, kill (which runs only as an account's own user, see Processes),
systemctl (`daemon-reload` and `list-units` of one slice, see Resource
limits, `kill` of a site run's own scope, `show` of the updater's unit, see
Updates, `show`, `reset-failed` and `restart` of a service of the fixed
list, see Services, `enable`, `disable`, `stop` and `show` of an app's own
units, see An app in a container, and `show`, `enable` and `disable` of
firewalld and fail2ban, see Firewall and sign-in blocking), journalctl (the last lines of such a service, see
Services), systemd-run, setpriv and env (a site run's transient scope,
its drop to the account's user and its environment, see WordPress; and the
updater's unit, see Updates). Some sections below need more of them, each
named there: dnf-3 (PHP versions, ClamAV and fail2ban), firewall-cmd,
firewall-offline-cmd and fail2ban-client, clamscan, podman, ssh, ssh-keyscan
and rsync (moves and storage), and mariadb and mariadb-dump (backups and
copies).
Arguments are fixed typed options and validated account identity. Subprocesses
have fixed credential-free locale/PATH, no shell and bounded output. A command
that changes no account file (passwd, chage, a systemctl listing, xfs_quota)
has a 15-second deadline. groupadd, useradd, usermod, userdel and groupdel write
/etc/passwd, group, shadow and gshadow; killed mid-way they leave half an
account (on a loaded host useradd was killed after it had written passwd and
group and made the home, which shadow-utils makes root's with mode 0 before it
chowns it), so they are never cut short at 15 seconds. Each runs until its
operation's own limit ends: a create, a delete and a suspend or resume run
their root steps on a four-minute limit of their own, not on the request's 45
seconds, and the controller client waits for them longer than that. No /etc/shadow hashes are read or logged;
locked-password and account-expiry observations use passwd status and chage list.
Only exact locked status tokens L and LK are supported. The root-owned regular
nonwritable /etc/default/useradd must contain exactly one literal
CREATE_MAIL_SPOOL=yes or CREATE_MAIL_SPOOL=no line. This bounded policy is rechecked
before utilities; the broker never rewrites it. New identities are regular
(non-system) users created by fixed useradd arguments with explicit UID/GID and
home creation, retaining locked passwords and nologin. Regular mode lets shadow
allocate the subordinate UID and GID ranges from login.defs, which rootless
containers need; the earlier system-account mode with a zero subordinate count
ruled them out. Mail policy is a useradd default, not a login.defs -K key: with
CREATE_MAIL_SPOOL=yes a regular user gets a spool file, and Delete removes that
one file when it is a regular file owned by the account. It replaced an
earlier system-account mode. Explicit --groups '' excludes
supplementary defaults; native verification requires the private primary group
only and no member additions. The broker does not check the subordinate ranges
itself; the dev VM proof does.

This implementation explicitly requires files-only passwd/group/shadow policy in
the existing nsswitch.conf. LDAP, SSSD, systemd dynamic identities and other NSS
providers are unsupported. It never rewrites this policy. A disposable guest may
declare the files-only qualification fixture; that is an explicit precondition,
not zero-configuration AlmaLinux, production installer or vendor compatibility.
The policy is rechecked before operations. The dedicated homes parent starts
empty and subsequently contains only journal-reserved account directories
and the broker's trash of deleted homes (`.sifruno-trash`, Deleted homes).

Usernames are3–32ASCIIbytes, `[a-z][a-z0-9_]*`, with reserved service names refused;
these are native foundation limits, not cPanel username rules. Domain must be a
lowercase ASCII multi-label DNS name and remains metadata. Actor is1–120bytes;
reason is1–500UTF8bytes, with controls and outer whitespace refused. Requests are
strict JSON≤16KiB (a certificate request up to 160 KiB, a domains request up to 96 KiB), including duplicate/unknown/case-alias/null/invalidUTF8 guards.
There are at most 2000 managed accounts (`MaxAccounts`) and 256 audit event rows
per account at a time (`MaxHistoryRows`); compaction (below) keeps an account in
use far below that. One account's stored record is at most 160 KiB: the largest
the inputs can make (two domain sets at their bound, ten SFTP keys, a
certificate for 16 names) takes about 153 KiB, and a record past the bound is
refused before it is written, since the account list refuses to read one.

UID/GID pairs in20000–60000 are reserved in durable private bbolt metadata before
OS changes. Controller UID, existing local users/groups/homes and metadata
username/domain reservations are never adopted. groupadd/useradd create a fresh
private group, explicit UID/GID, regular-user mode, nologin shell, locked password and an empty home
from a private empty skeleton. A root-only ownership marker stays in broker state,
outside tenant-owned directories. Home/public_html mutation uses nofollow opened
directory handles. Captured dev/inode identities are durably recorded before
ownership changes. Subsequent observation requires the recorded inode, on the
filesystem its parent folder is on now: the homes folder's for a home and its
public_html, the markers folder's for a marker. The recorded device number is
not compared, because the kernel may give the same disk another one at the next
start of the server (`fileIdentity.sameObject`).

Each mutation appends immutable linked intent/result audit rows with operationID,
sequence, before/after account metadata, actor/reason, status and timestamps.
Replay validates identity, revision and terminal-state consistency. These are OS
operation records, not file checkpoints that can undo native accounts. No private
password, key, shell output or credential content enters the journal or errors.

Every journaled change takes two rows (three when it needs recovery), so the
history is compacted. At the start of an operation, when no account has an
unfinished operation (an adopt may find a conflict on its own account, which
is left as it is), the history of each account that holds 192 rows or more is
compacted in one bbolt transaction:

- The last 32 rows are kept, from the first intent among them, for audit.
- Every row before them is removed, and one checkpoint row takes the sequence
  just before the kept rows. It records the account exactly as the last
  removed row left it (status and action `checkpoint`, actor
  `broker-compaction`, no before, the account as its after), so it stands for
  every row up to its own sequence.
- The record names the checkpoint's sequence (`history_start`). Sequences only
  grow: the next row follows the last kept one.
- The new history is checked as replay checks it before the transaction
  commits. A crash leaves the old history or the new one, never a mix, and a
  compaction that fails leaves the old one; the next operation tries again.

Replay accepts a checkpoint only as the first row, at the sequence the record
names, for a settled account (active or suspended) with the identity of the
record; the next intent's before must equal its after, as it must equal the
after of the operation before it in a history never compacted. A history whose
record names no start must still begin with the create at sequence 1, as
every history written before compaction does. Like the rest of the journal
this is a consistency check, not a signature: whoever can write the broker's
database can rewrite both consistently.

Compaction runs at the start of an operation, not only when the broker starts:
a broker may run for years between restarts, and every journaled operation of
the panel starts there, under the broker lock, with every account settled. It
does not run while the account list or a snapshot is read, so a snapshot
lease never sees a record change under it.

The operations a tenant can reach (web, domains, Always use HTTPS, PHP
settings, cron, certificate, adopt, SFTP keys, plan) are refused (409)
before anything is journaled once fewer than 19
rows are free: their two rows and a spare, plus 16 that stay for the
operator's suspend, resume and delete and the broker's own conflict record,
which are refused only when fewer than 3 rows are free (an adopt that ends a
conflict, which holds up every account, counts as the operator's). With compaction these
limits are a backstop for an account whose history could not be compacted.

Interrupted operations retain their ID, UID/GID, username/domain and pending
journal. List exposes recovery_required and all further mutations stop. Restart
can complete only an exact journal-owned identity and captured filesystem object,
or confirm a completed expiry transition. One partial home is completed too:
the one useradd leaves when it is stopped between its mkdir and its chown. A
directory directly in the homes directory, named as the journaled user, owned
by root:root, mode 0, empty and on the homes filesystem, while passwd and group
show the journaled user and its private group with the journaled IDs, can only
be useradd's: the homes directory and those above it are root's and writable
by no one else, and the create's user cannot sign in before it finishes. The
broker records its identity, then gives it to the account through the open
handle and finishes the create as usual. Group-only/no-user outcomes, uncaptured
preexisting public_html, a home that differs from that state in any way,
changed OS identity/ownership/inodes and other ambiguous results remain blocked.
No automatic useradd retry, deletion or cleanup of OS accounts is attempted.

A delete removes the ownership marker last, so a delete that finds it gone
and no user of the account left had finished everything before it, and
running it again finishes the rest. A marker counts as gone only when its
own name is missing from the real markers folder (`<state>/owners`, root's,
mode 0700, under parents only root can write, read through a handle that is
still that folder); a missing or odd folder, a link or another file there
is a recovery answer, never a missing marker.

Once its site has left the config, and before its native removal begins,
a delete saves `user_removal` on its pending record. A start that finds a
delete unfinished without it checks the account first, as before; with it
the user may already be gone, so the start finishes the delete from the
journal alone, without that check: it removes a user only when it is the
only one with the account's name and UID and has the journaled UID, GID,
tag, home and nologin shell; a group only when it is the account's private
group alone, also one userdel left; the home only when it is the recorded
directory; then the account's files, the marker last, and the slice
drop-in. What is already gone counts as removed; anything else stays
pending, its reason logged. A delete that stopped before it saved
`user_removal` still ends rejected; one that saved it is finished at the
start even if userdel had not run yet. The delete's last row (`succeeded`, or
`reconciled` at a start) and the removal of the record are one bbolt
transaction that reads the stored record again: a crash leaves the delete
unfinished or ended, never one without the other. The account list refuses
a record that carries `user_removal` without a pending delete.

A delete that cannot be finished automatically is the operator's to finish
(`POST /v1/accounts/{id}/finish-delete`, reason only; the panel serves it
to signed-in admins, never to an API token), once what stopped it is
fixed. Only an account whose pending operation is a delete can be
finished. If the delete had not yet taken the site out of the config,
that comes first. Then the native delete runs as at a start, without
checking the account first, and checks everything before it removes
anything: a refusal answers 409 `delete_refused` with its reason
(`no_unfinished_delete`, `marker`, `user`, `group`, `home`, `trash`,
`processes`), removes no user, group or file and journals nothing, and the
recovery log names it; a site this run took out of the config stays out,
since the delete is still the account's pending operation. Otherwise it removes as a delete does, the slice drop-in goes,
and one bbolt transaction journals the delete's last row (status
`finished`, with the operator's actor and reason) and removes the record,
so every other account can change again. A run stopped half way leaves
the delete unfinished, and running it again treats what is already gone
as removed. The same refusals hold a delete pending when it runs as
usual or at a start.

A create that cannot be finished is the operator's to abandon
(`POST /v1/accounts/{id}/abandon-create`, reason only; the panel serves it to
signed-in admins, never to an API token). Only an account whose pending
operation is a create can be abandoned. The broker checks everything first
and removes nothing when anything is not provably the create's own: the
ownership marker must be the recorded one whenever a user, group, home or
mail spool is there; a user with the account's name or UID must be the only
one, with the journaled UID, GID, tag, home and nologin shell; a group with
its name or GID must be its private group alone; the home, directly in the
homes directory and not a link, must be the recorded one or one useradd made
for the journaled user (as above), and hold nothing but the empty public_html
the broker made; the mail spool must be a regular file of the account's or
root's. A refusal answers 409 `abandon_refused` with its reason
(`no_unfinished_create`, `marker`, `user`, `group`, `home`, `home_not_empty`,
`mail_spool`, `processes`), and the recovery log names it. Otherwise the
broker records the home's identity, then removes as a delete does: the user
(its processes ended first), the group if userdel left it (groupdel, also
for a group whose useradd never ran), the home, the spool, the slice
drop-in, and the marker last. In one bbolt transaction it then journals the
create's last row (status `abandoned`, with the operator's actor and reason)
and removes the record, so every other account can change again. Replay reads
only the histories of records that exist, so it never reads that row; the
rows stay for audit. A run stopped half way leaves the create unfinished, and
running it again treats what is already gone as removed.

The broker says why, in one line on its standard error (journald keeps it for
the broker's unit), whenever an operation journals recovery_required, a start
cannot finish an interrupted operation, a check finds what only root changes
changed, or a request is answered 503 recovery, including a change refused
because another account's operation is unfinished:

    sifruno broker: recovery: operation=create account=<id> user=<name> step="useradd" error="useradd was stopped at its time limit"

The step and the error class are fixed words, a fixed program's exit status or
an errno's name; a line never carries an error's own text, a path in a
tenant's home, file content, a key or a password.

A request that found nothing wrong but ran out of time is not one of these. It
waited for the accounts behind a longer operation, or a check's program was
stopped at its time limit. It is answered 503 `busy` (the client's `ErrBusy`,
which is also an unavailable answer) before it changed anything, so the same
request can be made again:

    sifruno broker: busy: a request's time ran out before every account was checked; nothing was changed: error="unavailable"

Active means no account-expiry restriction, while passwords stay locked and shell
stays nologin. Suspended sets account expiry to 1970-01-02. It restricts PAM-aware
account admission, a live site stops serving (see Websites), and the account's
running processes end (see Processes); databases and mail remain unaffected. It
does not establish full SSH or hosting suspension. External changes
to UID/GID, tag, shell, the home directory object or its owner, lock/expiry or
the ownership marker require recovery: only root can make them. Existing file
content inside public_html is not inventoried or restored.

### A tenant's own folders

The account's user owns its home and can change what the broker recorded
there: rename, replace or remove public_html, or change the mode of the home
or public_html. That concerns its own account only:

- It is not a conflict. Refresh checks only what root controls; the account
  list shows `site_folder_changed` for the account and its state stays
  active or suspended. Capability stays available.
- Operations that write into those folders verify them first and answer 409
  before anything is journaled: web, certificate and WordPress install.
  A resume of a live site whose public_html is gone ends rejected (see
  Websites).
- Everything else verifies only what root controls, before and after the
  intent: state changes (so the operator can suspend, suspend again and
  resume), SFTP keys, plan and delete. Delete checks the home's object and
  owner, not its mode, and moves it into the trash (Deleted homes). Restart
  finishes their interrupted operations the same way, so a tenant cannot
  keep one pending.
- Other accounts' web changes do not judge the changed account's vhost
  (see the config test under Websites).

The folder is fixed by the tenant putting it back, or by an operator
adopting the current one: `AdoptPublicHTML`
(`POST /v1/accounts/{id}/public-html`, input `expected_revision` and
`reason`).

- Checked before anything is journaled: the revision, no WordPress install
  running, and what only root controls (`VerifyAccount`; if that fails the
  answer is 503 `recovery`, because a new folder would not fix it). With
  the recorded folder in place there is nothing to adopt and nothing is
  journaled.
- The native step opens the homes directory, the home and public_html one
  component at a time with `O_NOFOLLOW|O_DIRECTORY` and requires the
  recorded home, owned by the account, and a public_html that is a
  directory owned by the account and its group on the home's filesystem.
  A missing folder, a link, a file or someone else's directory is refused
  (409) with nothing changed. Then it sets both to 0750 with `fchmod` on
  those handles. For a live site the web server's access is granted on the
  new folder the same way as for a web change: a folder that changed again
  meanwhile is 409, an ACL the host could not write is 503 `unavailable`.
  Both steps touch only the tenant's own directories and are safe to repeat.
- The intent (action `adopt`, the target naming the directory as
  `<device>:<inode>`) and the result are journaled and the revision goes
  up by one. A restart between the two records the named directory.
- An earlier broker journaled a conflict for these folder changes too. Such
  a conflict still stops every mutation, as the journal says; adopting the
  account's folder ends it `reconciled`, unchanged, before the adopt, once
  what only root controls verifies again.
- The broker checks every other conflict again when it starts. One whose
  account verifies in full (user and group, home, marker, password lock and
  expiry as journaled) ends `reconciled`: nothing about the account is changed,
  and its state and revision stay. So does the one an earlier broker recorded
  after a restart that numbered the disks otherwise. One that still differs
  stays, stops every mutation, and is logged with its reason
  (`step="check again at start"`). Nothing accepts a different home or marker
  as the account's.

Portable tests use a typed fake solely for validation, serial reservation, durable
audit and recovery logic; they cannot certify provisioning. Real shadow-utils,
Unix peer credentials and ownership require root-owned disposable guest execution.
Non-Linux or unconfigured clients expose unavailable capability. No production
account actions are authorized by compiling or testing this package.

## SFTP keys

`SetSSHKeys` replaces an account's whole key set. A key is admitted only as
`type base64 [comment]` of an allowed type (ed25519, ECDSA P-256/384/521, RSA
2048 to 4096 bits) whose blob is exactly one well-formed key of that type; an
options prefix is refused. The broker writes the set to the fixed root-owned
file `/etc/sifruno/ssh/authorized_keys/<username>` (root, the account's private
group, 0640), each key behind `restrict,command="internal-sftp"`. The file lives
outside the home so an account cannot add keys or plant a link, and it is
replaced by rename so sshd never reads a partial file. The directory must
already exist as root-owned 0711; the broker does not create host policy, and
without it the operation reports unavailable. The intent and the target set are
journaled before the file changes, and an interrupted write is finished on
restart. The journal names a set by digest and never copies key text.

The shell stays nologin and the password stays locked. Whether a key gives SFTP
depends on the host's sshd policy, which the installer owns: `AuthorizedKeysFile`
must point at the directory above, and accounts must be held to
`ForceCommand internal-sftp` with forwarding off. `scripts/devvm/provision.sh`
shows that policy. SFTP is not chrooted; accounts are kept apart by home
ownership and mode.

## Processes

Delete and suspend end every process that runs as the account: an open SFTP
session, a PHP worker, a cron job, anything the tenant started. Both were
seen on a server, with another account's processes left alone
(`docs/proofs/real-server-2026-11-25/broker-isolation.txt`, sections 5 and 7).

- The broker runs `/usr/bin/kill -s KILL -- -1` as the account's own user:
  its UID and GID, no supplementary groups, in `/`, with a clean environment
  and no input, by a direct exec. Go's exec sets the groups, GID and UID in
  the child before it runs kill, and runs nothing when that fails. kill(2)
  with PID -1 from a process that is not root signals every process that
  user may signal, other than itself: those whose real or saved user ID is
  the account's, and those in user namespaces the account made (rootless
  containers). No other user's process can be hit, and the broker never
  sends a signal to -1 itself.
- Before every run the credential is checked again: the UID must be in the
  range the broker allocates (20000 to 60000, so never 0 or a system user),
  equal the GID, not be the controller's, and passwd and group must show
  exactly this account on it now (one user with its name and none other on
  its UID, the recorded home, tag and nologin shell, and its private group).
  Otherwise nothing runs. kill is one of the fixed binaries checked at start.
- A pass signals, then reads `/proc` until no process has the account's UID
  as its real, effective or saved user ID (a zombie not yet reaped counts),
  for up to 250 ms. Up to four passes catch what started meanwhile: a fork
  that raced the signal, or a process root started for the account. A scan
  stops between entries once its time is up.

Delete: after the intent is journaled and the site is out of the config, an
active account is expired and locked as a suspend does, so no new login or
cron job starts for it; then its processes end and `userdel` runs. userdel
refuses a user it finds busy (exit 8) before it changes anything
(shadow-utils 4.9 `userdel.c`); it checks threads and the account's
subordinate IDs too, so it is tried up to three times, each after the
processes were ended again. Ending processes has 20 seconds in all, every
pass of every try, apart from the delete's own limit: a tenant with very
many processes makes each `/proc` scan slow, and when the 20 seconds are
spent the user counts as busy.

Whatever stops the delete before userdel changed anything takes one path:
the user still busy, the 20 seconds spent, kill or a `/proc` read failing,
the lock failing, or the delete's time running out. The account gets back
the expiry it had, on a fresh limit of its own, and is checked; the site
goes back into the config; and the delete ends `rejected` with the account
unchanged, so every other account can still change. A busy user answers 409
`delete_busy` (the client's `ErrDeleteBusy`, which is also a conflict); the
other causes answer 503 `unavailable`. The next start does
the same for an interrupted delete. A delete stays pending, and stops every
mutation, only when a root step fails or its effect is unknown: the expiry
cannot be put back or the account does not check out afterwards, the site
cannot go back into the config (its test now fails, or the reload does), or
userdel exits other than 0 or 8, or does not finish, since nobody knows what
it changed.

On a server that hosts DNS, a delete first asks PowerDNS for the account's
zone, before anything is journaled. While PowerDNS has the zone the delete
answers 409 `dns_zone_hosted` (`ErrDNSZoneHosted`, a conflict); when
PowerDNS does not answer, 503 `dns_unchecked` (`ErrDNSUnchecked`), unless
the account has no DNS journal rows: a zone is only made after its row is
journaled, so such an account has none, and a create's rollback still goes
while PowerDNS is down. Either way nothing changed: the zone would outlive the account and keep answering
for its domain. Removing the zone first lets the delete go ahead. The delete
holds the zone lock from that question to its end, and every zone change
takes that lock before it reads the account, so no zone is made for an
account while it goes.

The panel shows a busy refusal in plain words: "The account still had
running processes after 3 attempts, so nothing was removed. Suspend the site
first (that stops its processes and keeps the site off), then delete it
again." A delete from the site's page does that itself for an active site:
it suspends the site and asks for the delete once more, and says it did. If
that is refused too, the site stays suspended and the message says so. When
the 20 seconds run out first, fewer than three attempts were made; the
message still says three.

A tenant whose processes fork faster than the kill passes end them could
keep refusing the delete of an active site. The account's process limit
(Resource limits) bounds how many it can have: 100 tasks by default, in its
user slice and, for PAM sessions, as RLIMIT_NPROC, so the passes catch up.
`docs/proofs/real-server-2026-11-25/account-limits.txt`, section 7, shows a
delete that wins against a fork loop. Suspending first still makes the operator's
intent win: a suspension stands even when processes survive it, so the site
is off and no login, cron job or PHP request starts for the account while
the delete is asked again.

Suspend: after the suspension is journaled (and a live site's list
installed), the account's processes end. This runs with the tenant's own
rights and changes no record, so it is not journaled. The suspension stands
either way; if a process outlived the last pass the answer is 503
`unavailable`, and a suspend of the suspended account, with or without a
site, ends its processes again. A suspend the next start finishes does not
end them: suspend again.

## Deleting a site's files

Once a deleted site has left OpenLiteSpeed's config and its user is gone,
the broker removes `conf/vhosts/sifruno-u<id>` and `logs/sifruno/u<id>`
under `/usr/local/lsws`, also for a delete it finishes at start
(`sitefiles_linux.go`). It removes only the names it knows: `vhconf.conf`,
its temporary name and the copies OpenLiteSpeed makes beside a config it
read (`vhconf.conf.txt`, and with WebAdmin on `vhconf.conf0` and
`vhconf.conf0,v`), and `access.log` and `error.log` with their rotated
copies (`.YYYY_MM_DD`, `.NN`, `.gz`). It works by directory handle and
follows no link; anything else stays, keeps the directory, and is logged in
a `sifruno broker: cleanup:` line with the path. That never changes the
delete's answer. The logs are not kept: they hold visitors' addresses, and
OpenLiteSpeed prunes only the logs of a vhost it still runs, so they would
stay for good. An old OpenLiteSpeed worker that is still finishing requests
could write a log again before the directory goes; it is then logged.
`scripts/devvm/proof.sh temporary-https` shows both on a server.

## Deleted homes

A delete detaches the home instead of removing its files under the store
lock, so it answers at once however many files the home holds, and no
other account waits for it (Jev, `detach_then_delete` 0.99; forge D-0001).

- Under the lock, after userdel, the broker renames the home by handle:
  `renameat2` with `RENAME_NOREPLACE` from the held homes directory into
  the held trash, `<homes>/.sifruno-trash/<account ID>`. Before and after
  the move it checks the entry's identity (device, inode, the account's
  UID and GID, a directory, read with `fstatat` and `AT_SYMLINK_NOFOLLOW`).
  It journals `home_in_trash` on the pending record and ends the delete as
  before. A home already gone from the homes directory, moved or removed
  whole, counts as done.
- The trash is root's own: the broker makes it through the homes handle,
  root:root mode 0700, and refuses a link, another owner, another mode or
  a folder on another filesystem, before it removes anything.
- A remover empties the trash outside the store lock: when the broker
  starts, after each delete, and every 10 minutes while entries remain. It
  starts only from entries named as account IDs. It walks by directory
  handles (`openat` with `O_NOFOLLOW|O_DIRECTORY`, `unlinkat`), holding a
  few descriptors at any depth; each step up through `..` is checked
  against the folder it came from, and a folder that moved stops it. It
  never follows a link, checks its context before every entry, never
  enters a folder on another device or mount (that folder and those above
  it stay, the rest of the entry goes, and the entry is left and logged),
  and logs by account ID only. A bind mount of the same device shows only
  in the statx mount ID, so a kernel that does not report it (before Linux
  5.8) makes the remover refuse to run rather than guess. A removal stopped half way is resumed by
  the next run.
- Plan, the only allocator of UIDs and GIDs, skips every UID and GID that
  owns a trash entry, so a deleted account's files never count against a
  new account's XFS quota. A create checks its planned IDs are still free
  rather than still the lowest, since the remover may free a lower one
  meanwhile.

## Resource limits

Every account has limits on all of its processes together (`limits` on the
account: `processes`, `memory_mib`, `cpu_percent`, `io_mib_per_second`,
`iops`). A new account gets `DefaultLimits`: 100 tasks, 1024 MiB, 100% (one
CPU), and on each disk 50 MiB a second and 2000 operations a second for
reads and as much again for writes. They are caps, not reservations.
`SetPlan` changes them (`POST /v1/accounts/{id}/plan`, input `plan`,
optional `limits`, `expected_revision`, `reason`); left out, they stay.
`limits` needs its first three keys; the two disk limits may be left out,
one or both, and then stay as they are. Bounds: 32 to 4096 tasks, 256 to
65536 MiB, 10 to 6400%, 1 to 10240 MiB a second, 100 to 1000000 operations
a second. The disk limits came later: an account recorded without them has
the default ones, and because they may be left out, a panel that does not
know them yet still changes the other three.

What a website uses is shown beside these limits (`internal/siteuse`): the
panel, as `sifpanel`, reads the slice's cgroup v2 files itself, once a
minute. What runs in the slice is counted: PHP (OpenLiteSpeed starts it
there), cron jobs, SFTP and WP-CLI. What does not run there is not:
OpenLiteSpeed serving pages and files, MariaDB, email, backups and
phpMyAdmin. Work that starts and ends between two readings in a slice
systemd had unloaded is missed.

Where they apply:

- User slice. The broker writes
  `/etc/systemd/system/user-<uid>.slice.d/50-sifruno-limits.conf`
  (`[Slice]` `TasksMax=`, `MemoryMax=<n>M`, `CPUQuota=<n>%` and the disk
  limits below; root, 0644)
  and, when the slice is loaded, runs `/usr/bin/systemctl daemon-reload`
  (below). pam_systemd puts every PAM
  session of the user (SFTP, cron, `runuser`) in a scope under
  `user-<uid>.slice`, with `user@<uid>.service`; a slice's limits bound
  everything below it. The path is built only from a UID in the account
  range (never 0, a system user or the controller), reached through
  directory handles opened without following links from the root-owned
  unit directory, and the file is written beside its target and renamed.
  systemd reads a unit's configuration, drop-ins included, when the unit
  is first referenced, and a reload is needed only for a unit already in
  memory (systemd.unit(5), "Unit Garbage Collection", v252). So after a
  write the broker asks `systemctl list-units --all --plain --no-legend
  --full -- user-<uid>.slice`, which lists the units systemd has in memory
  and loads none (systemctl(1), list-units), and runs `daemon-reload` only
  when the slice is listed or the question fails: for a plan change of an
  active slice, and for a reused UID whose slice is still loaded, but not
  for a brand-new account. A reload rereads every unit file and reruns the
  generators, which on a busy host can take longer than a request, so the
  create's root steps (the drop-in, the reload, useradd and the home) run
  on the web operation's own four-minute limit, not the request's 45
  seconds, as a plan change does.
- Disks. The same file holds `IOReadBandwidthMax=`, `IOWriteBandwidthMax=`,
  `IOReadIOPSMax=` and `IOWriteIOPSMax=`, once for `/` (where `/tmp` and
  `/var/tmp` usually are) and once for the homes directory. They are the
  kernel's `io.max`, which works on any disk; `IOWeight=` needs the bfq
  scheduler or a tuned io.cost, which many servers do not have, so it stays
  at its default. Each takes a path and systemd finds the disk under its
  filesystem itself, each time it applies the slice
  (systemd.resource-control(5) and `cgroup.c`, `blockdev.c`, v252): the
  whole disk under a partition or under an LVM or LUKS volume on one disk,
  the volume itself when it spans several, so NVMe and virtio names need no
  handling here. When `/` and the homes are on one disk it gets the same
  numbers twice, which is once. Where systemd finds no disk (homes on NFS or
  tmpfs) it logs a warning and skips those lines; the account is made and
  every other limit holds. A homes path with a character systemd reads as
  syntax (a space, a quote, `%`) is left out of the lines for the same
  reason. The numbers are written in bytes, because systemd's `M` is 1000
  x 1000 here.
- PHP. Read from the OpenLiteSpeed 1.9.4 source, and seen running
  (`docs/proofs/real-server-2026-11-25/account-limits.txt`, section 6):
  OpenLiteSpeed can put lsphp in the user's slice. The server's `cgroups` in `CGIRLimit` is 0
  disallowed (its default), 1 allowed and off unless a vhost turns it on, 2
  allowed and on (`src/http/serverprocessconfig.h:48-50`,
  `src/extensions/cgi/cgidworker.cpp:409-416`); a vhost's `cgroups` is 1
  off or 2 on, and counts only when the server's is not 0
  (`src/http/httpvhost.cpp:3401-3405`). The installer sets the server's to
  1 and the broker renders 2 in each live vhost. lscgid then writes the new
  process into
  `/sys/fs/cgroup/user.slice/user-<uid>.slice/litespeed-exec.scope` and
  runs `/bin/systemctl start user-<uid>.slice` (`cgroup_v2`,
  `src/extensions/cgi/lscgid.cpp:471-529`, called at 620-622), so the
  slice's limits cover the site's PHP too. The lsphp app also gets `memSoftLimit`/`memHardLimit` (the plan's
  memory, as each process's RLIMIT_AS) and `procSoftLimit`/`procHardLimit`
  (the plan's processes as RLIMIT_NPROC, raised to the floor OpenLiteSpeed
  keeps, 496 for 4 children and 8 workers, `olsweb.ProcessFloor`). Read
  from the 1.9.4 source: OpenLiteSpeed sets those rlimits on the path
  without its namespace container, and none in the container's path
  (`ns.c`), which broker sites use (the same proof shows lsphp without
  them); there the slice is the bound.
- Every PAM session, as a backstop. The installer's
  `/etc/security/limits.d/90-sifruno-accounts.conf` sets nproc 4096 (soft
  and hard), the largest plan, for UIDs 20000 to 60000. The per-plan bound
  is the slice's TasksMax, which covers PAM sessions too (pam_systemd puts
  them in the slice). pam_limits applies the file in the session phase;
  RLIMIT_NPROC counts all tasks of the real UID on the host, so a fork loop
  in a session that somehow runs outside the slice still stops at fork().
  One number for every account never cuts below a plan; a per-account file
  would count the same tasks under a second limit that had to follow every
  plan change. It does not reach processes started without PAM: lsphp from
  lscgid and the broker's WP-CLI and placeholder runs, which run in the
  slice, or the broker's own fixed kill and cp as the account.

Create writes the drop-in before anything is journaled; if it cannot, the
create is refused (503) and nothing changes. A plan change journals its
intent with the new limits (`limits_next` in the record) and then applies
them: the drop-in, and for a live site whose limits changed the site list
(which needs the web operation; without it, or while WordPress installs,
it is refused before the intent). If the drop-in cannot be written or
loaded, or the site list fails its test, the old drop-in goes back and the
change ends `rejected` with the account unchanged (503 `unavailable` or 422
`web_rejected`); no other account is held up. A site list that fails after
its test stays pending like any web change; the next start finishes it.
Delete removes the drop-in once the user is gone; if that fails the delete
still succeeds. At every start, before the socket accepts requests, the
broker writes every account's recorded limits (the defaults for an account
made before limits were, and for the disk limits of one made before those)
and removes drop-ins of account-range UIDs no
account holds, then reloads once. A failure there is reported on stderr and
the broker starts anyway. The account list and the journal's rows show the
limits; an unchanged plan is a no-op only while the drop-in still holds
them.

Limits for now:

- That `daemon-reload` applies a changed drop-in to an active slice at once
  is not documented: `systemctl set-property` is the documented runtime
  path. The account-limits proof (section 4) saw `pids.max` and `memory.max`
  change with it on systemd 252.
- Read from the OpenLiteSpeed 1.9.4 source: OpenLiteSpeed writes into the
  slice's cgroup directory itself, outside systemd's knowledge
  (`lscgid.cpp:479-509`); how systemd treats that scope when the slice stops
  is not checked.
- The disk limits held on the dev VM, set lower than their defaults because
  its disk is emulated (`docs/proofs/account-limits-vm/transcript.txt`); a
  disk systemd cannot find, such as NFS, was not tried. They hold what the
  account's own processes read
  and write, cached writes included when the kernel flushes them (cgroup v2
  writeback, which XFS and ext4 support). They do not hold work done for
  the account elsewhere: MariaDB's, a backup's, or the filesystem's own
  journal. `/var/tmp` on a disk of its own, apart from `/` and the homes,
  has no limit.
- The slice does not bound what MariaDB does for a website. Its database
  users are bounded there: each may hold 25 connections at once, or the
  number an admin chose (`internal/dbhost/limits.go`). When MariaDB's own
  `max_user_connections` is set, a user nobody chose a number for follows
  that instead. MariaDB counts them per database user, not per account, so a
  website with several users has that many each.
- systemctl is pinned at start like the other fixed utilities, so after a
  systemd package update creates and plan changes answer 503 until the
  broker restarts.

## Websites

`SetWeb` puts an account's site live on OpenLiteSpeed with a PHP version
(7.4, 8.0, 8.1, 8.2, 8.3 or 8.4, installed on this server: PHP versions,
below) and a disk quota (64 MiB to 1 TiB). It is off unless hostbroker
runs with `--web-user`, the user OpenLiteSpeed's workers run as (`workerUser`
in `httpd_config.conf`, or `user` where there is none); only then does the
broker admit its tools (`xfs_quota`, `openlitespeed` and `systemctl`). The web settings are not part of
the pinned broker options, so the operation can be turned on for an existing
broker.

- Web server access: the broker writes a POSIX ACL (`u:<web uid>:--x` on the
  home, `r-x` on public_html) with `fsetxattr` on directory handles opened
  without following links and matched to the identities recorded at create.
  A tenant who swaps public_html for a symlink gets a refusal, not a grant on
  the target; `setfacl` is not used because it follows a symlink argument.
  The mode stays 0750.
- The web server's user can change. OpenLiteSpeed 1.9.6 (2026-12-11) runs its
  workers as `lswrkr` in the config a new install gets, while `user` stays
  `nobody`; an updated server keeps its config without the line. A broker
  that granted `nobody` there left every website at 403. So each start gives
  the user of now every live or suspended website, before the socket accepts
  requests (`web_access.go`): the home, public_html and the realm files of
  protected folders. An ACL that is right already is not written again, and a
  website whose folders its tenant changed is left out. Two things stay with
  the earlier user when it changes on a server that already has websites: the
  single files a move made readable for it ("Group read" below), and old
  rotated logs, which the Logs page then refuses. Neither concerns a server
  whose OpenLiteSpeed config was never edited by hand.
- Quota: `xfs_quota` sets a hard limit by numeric UID on the homes filesystem,
  which must have user quota enforced. It sets no soft limit: XFS refuses every
  write of a user who has been above one for seven days. Releases up to 0.9.5
  set one a tenth lower; the broker takes it off at its start (`soft_quota.go`).
- Config: olsweb renders every live site from the broker's own records (no
  config text comes from the caller) into `conf/sifruno.conf` and
  `conf/vhosts/sifruno-u<id>/vhconf.conf`, written atomically, owned like the
  OpenLiteSpeed config directory and 0600, through directory handles. The
  broker refuses a config directory that the web user owns or that others
  may write, and sets the owner and mode only of directories it creates.
  `openlitespeed -t` is judged per vhost: a vhost whose config this change
  rewrote fails on an error or a warning, anything outside broker vhosts on
  an error, and a broker vhost the change did not touch is skipped, because
  what it reports comes from its own tenant's files. A served vhost of
  another account whose tenant changed its folder (`site_folder_changed`)
  that this change rewrote is excused one thing only: OpenLiteSpeed's
  missing-document-root pair, `configuration failed!` in that vhost's
  context together with `Path for document root is not accessible: <its
  public_html>/` (the broker-web proof, section 6). Its errors and every
  other warning still fail the change. A render rewrites every vhost once
  after an upgrade changes the rendered form, and that tenant's warning
  would otherwise reject every change of every account until the folder was
  back. The site the change is about, and a suspended site, are judged in
  full. If the test fails, the
  old files go back with their owner and mode. Then `systemctl reload
  lsws` restarts OpenLiteSpeed gracefully (its unit reloads with
  `lswsctrl restart`). The broker never edits `httpd_config.conf`: the
  installer adds `include /usr/local/lsws/conf/sifruno.conf` and
  server-level `namespace 1` once, the package's stock `module cache`
  block if the file has none, and removes the package's sample site
  (`virtualHost Example` and its `listener Default` on 8088), so
  `openlitespeed -t` no longer prints that vhost's two ownership warnings.
  New files take their SELinux label from
  the directory they are written in.
- Page cache (LSCache): each live site's `vhconf.conf` has its own
  `module cache` block with `ls_enabled 1` and its own store,
  `/var/lib/sifruno-lscache/sifruno-u<id>`, outside every home, so the
  purge headers a site's PHP sends reach its own pages only. OpenLiteSpeed
  makes that directory as root when it loads the config and gives it alone
  to the web user (mode 2770). The installer makes
  `/var/lib/sifruno-lscache` root's 0711, which OpenLiteSpeed never changes,
  so neither a tenant nor the web user can put a link there. (The package's
  own `cachedata` is not used for this: OpenLiteSpeed gives it to the web
  user at every start; `internal/olsweb/doc.go` has the source lines.)
  `enableCache 0`: nothing is cached unless the
  site's response asks (the LiteSpeed Cache WordPress plugin does), and the
  module never caches a POST. A suspended site has `ls_enabled 0` and no
  store, because the module answers from its store when the request headers
  arrive, before the 403 rule. Delete removes the site's store once the
  site has left the config and its user is gone: the broker opens
  `/var/lib/sifruno-lscache` (root's and writable by no one else along its
  whole path) and removes each entry by name in its own directory handle,
  opened with O_NOFOLLOW, so a link in the store is removed itself, never
  followed. If that fails the delete still succeeds; what is left is cached
  pages under a name no new account gets, and the broker logs a
  `sifruno broker: cleanup:` line with the store's path and the error's
  class. The site's vhost and log directories go too (Deleting a site's
  files, above).
- One invalid vhost at a restart: OpenLiteSpeed 1.9.4 configures each vhost
  on its own, at start and at a graceful restart, which starts a new
  instance (`configVHosts` in `src/main/httpserver.cpp`). A vhost whose
  config fails is left out with the warning `configuration failed!` and the
  server starts with the others; the listener maps no domain to it, because
  `addVirtualHostMapping` finds no vhost by that name. It stops reading a
  vhost at the first failure, and the document root comes first
  (`HttpVHost::config` in `src/http/httpvhost.cpp`), so while a tenant's
  public_html is missing the rest of that vhost's config is not checked.
  This is read from the 1.9.4 source, not run: what a request for the
  left-out vhost's domain then gets was not checked.

The step that depends on the tenant's own files, the access grant, runs
first and is idempotent: if the tenant swapped or changed those directories
the request is refused (409) before anything is journaled, so a tenant cannot
leave an unfinished operation that blocks every account. Then the intent is
journaled and the apply runs under its own four-minute limit, not the
caller's; within it the config test gets 60 seconds and the graceful restart
120, because on a busy host a restart has taken longer than the 15 seconds
every other command gets. If quota is not enforced or the new config fails its test, the
old files and the recorded quota go back (none for a first enable: the
broker owns its accounts' quotas, so one set by hand is removed), the
operation is journaled as `rejected` with the account unchanged, and the
request answers 422 `web_rejected`. Any other failure leaves the operation
pending; it is finished, or ends rejected, on the next start. That includes
a reload that fails after the test passed: the new files stay in place, the
operation is journaled `recovery_required`, and every mutation of every
account is refused (503 `recovery`) until the broker restarts and its
reconcile installs the config again. This holds for every operation that
installs the config: web, certificate, state and delete. A web
operation needs two history rows and is refused (409) when they are not
free. Delete takes the site out of the config before the user and home go;
if that config fails its test, the delete ends `rejected` with the account
unchanged (422), and after any other failure the user is kept. If userdel
still finds the account busy after its processes were ended, the site goes
back and the delete ends `rejected` (409; see Processes).

A state change of an account with a live site rewrites the site list too: a
suspended account's site stays in the config marked suspended, so
OpenLiteSpeed answers 403 for every request (ACME challenges included), and
an active one serves again. A suspended site's vhRoot and docRoot are
`/var/lib/sifruno-suspended`, not the tenant's home: an empty directory,
root-owned 0755, that the broker makes with `mkdirat` when the web operation
starts, so it keeps `/var/lib`'s SELinux label like the challenge directory.
If it holds anything or others can write it, the web operation does not
start. Every path a suspended vhost names (that directory, its logs, its
certificate, the challenge directory) is outside every home, so its config
test depends on nothing the tenant controls: a tenant who moves
`public_html` away cannot make their own suspend end rejected. Resumed, the
site gets its own home and `public_html` back.

In a state change the account changes first, as it does without a
site; then the list is installed under the web operation's four-minute
limit. If that config fails its test, the old files go back, the account is
put back into the state it had, and the change is journaled as `rejected`
with the account unchanged (422 `web_rejected`). Any other failure leaves
the change pending: on the next start the broker installs the list again
once the account is in its new state, or ends the change `rejected` the same
way. A pending state change whose account the next start finds in its old
state changed nothing (the broker stopped before the account changed, or
after a rejected list put it back) and ends `rejected`, unchanged, so it
does not block every account. Every later install of the site list, for
any account, also marks the sites of accounts that were suspended before
this rule. To enforce one at once, suspend it again: a suspend of a suspended account with a live site
installs the site list again, journaled like any state change (the
revision goes up by one). Without a live site, or for a resume of an active
account, the same state changes nothing.

The account list shows `web` (`php_version`, `quota_mib`) for each account
with a live site, so the panel can change one setting and keep the other;
a state change's answer shows it the same way. Both read it from the record: the stored account and the journal's rows
do not carry it, and a stored account that does is refused as damaged.

Limits for now:

- Delete of an account with a live site needs the web operation on: a broker
  started without `--web-user` cannot rewrite the config, so it refuses.
- Delete of an account with a live site is rejected while OpenLiteSpeed's
  config is broken outside the tenants' sites, or the `include` line is
  missing: the site cannot be taken out, so the user stays.
- Deleting a website removes its logs with it, and no copy is kept: copy
  `/usr/local/lsws/logs/sifruno/u<id>` first if you need them. Directories
  left by sites deleted with an earlier release stay.
- A state change of an account with a live site needs the web operation on,
  as its delete does, and is refused (503) before anything is journaled
  without it.
- A resume counts the site's own vhost as changed, and OpenLiteSpeed 1.9.4
  warns for a vhost whose tenant moved `public_html` away, so a resume of
  such an account ends `rejected` and the site stays suspended until the
  directory is back. A suspend does not depend on it
  (`docs/proofs/real-server-2026-11-25/broker-isolation.txt`, section 5).
- A tenant can make OpenLiteSpeed report an error, not the missing-folder
  warning, for its own vhost: for example a public_html that links into a
  directory OpenLiteSpeed denies. Errors stay fatal, so a change that
  rewrites that vhost (once after an upgrade changes the rendered form) is
  rejected until the link is gone, and a delete of that account that userdel
  refused cannot put its site back and stays pending.
- The process check reads each process's own user IDs. userdel also counts
  a thread with the account's UID inside another user's process, and a
  process under the account's subordinate IDs in a namespace someone else
  made; kill as the account cannot end those, so such a delete ends
  rejected.

### .htaccess changes

OpenLiteSpeed reads a site's `.htaccess` only when it starts or restarts
gracefully (`internal/htaccess` doc.go has the sources). A `.htaccess` that
WordPress, WP-CLI, the file manager, a restore or the tenant over SFTP
writes later is not used until the next restart, and one that was missing at
the last restart stays unread. With the web operation on, the broker
restarts OpenLiteSpeed itself when that happens (`htaccess_watch.go`,
`htaccess_watch_linux.go`; seen on AlmaLinux 9 in
`docs/proofs/real-server-2026-11-25/htaccess-reload.txt`):

- One fanotify group marks the homes filesystem (`FAN_MARK_FILESYSTEM`,
  notification class, `FAN_REPORT_DFID_NAME`) for names created, closed
  after writing, moved or deleted. Only a name that is exactly `.htaccess`
  counts. The broker opens, reads and follows nothing a tenant names: it
  skips the directory handle in each event, so it does not know which site
  changed, and restarts for all of them, as any graceful restart does.
- Changes are coalesced. A restart starts 5 seconds after the last change,
  or 30 seconds after the first when changes keep coming, and at least 30
  seconds after the previous restart ended. A tenant who writes `.htaccess`
  in a loop, or floods the filesystem with other events until the kernel's
  event queue overflows, costs every account one restart per window and no
  memory: the kernel's queue is limited, and the broker reads into one
  buffer and adds to two counters.
- A restart first checks every live website's `.htaccess` files for the
  access rules it applies (next section), outside the store lock. Then it
  is a web change that changes no account: under the store lock, so
  it never runs inside a web operation; refused while any operation is
  unfinished (logged as `an unfinished operation holds up every change`,
  naming no account), before any check; the site list installed again from
  the records and the checks (normally the
  same bytes, so nothing is written), the config test, then `systemctl
  reload lsws`, under the web operation's four-minute limit. It changes no
  account and is not journaled. Each restart logs `sifruno broker:
  htaccess: OpenLiteSpeed restarted gracefully for N .htaccess changes`,
  with counts only, never a name or a path. A failed one logs a
  `sifruno broker: recovery: operation=htaccess` line with the error's class
  and is tried again 30 seconds after it ended; it holds up another account
  only while it holds the lock.
- The broker also restarts once, 5 seconds after it starts, for changes
  made while no watcher ran.
- If fanotify cannot be set up (no `CAP_SYS_ADMIN`, a kernel without
  fanotify, a homes filesystem that refuses the mark, a group or mark
  limit), the broker logs `the .htaccess watcher could not start` once and
  runs without it: a `.htaccess` change then takes effect at the next web
  change or OpenLiteSpeed restart. The restart 5 seconds after the start
  still runs, as it checks every website's access rules (next section), and
  so does one a site's new `public_html` asks for. It does not poll instead,
  because it cannot tell whether a `.htaccess` changed without reading
  tenants' folders.

Limits for now:

- The mark covers the whole filesystem the homes folder is on, so a
  `.htaccess` change elsewhere on it (the trash remover emptying a deleted
  home, for example) restarts OpenLiteSpeed too.
- A folder moved into place with a `.htaccess` already inside it, and
  `truncate(2)` on a path, are not seen; the next change, web change or
  restart picks them up.
- While a tenant changes `.htaccess` without pause, other accounts' panel
  operations wait for the lock during one restart per window (a restart
  took about 20 seconds on a busy dev VM).

### Access rules from .htaccess

Every website applies the access rules its plugins ship in `.htaccess`, as
moved websites already did (Migration, protected folders). OpenLiteSpeed
takes only rewrite rules from `.htaccess`, so without this only a moved
website applies the access rules a plugin's `.htaccess` ships (Akismet's,
for one). `access.go` (needs human review):

- Root reads none of the tenant's files for it. The file helper
  (`internal/sitefiles`, the `access` request) runs as the website's user in
  the account's slice, opens `public_html` without following a link, scans
  it with `htaccess.Scan` (no link followed; at most 200 `.htaccess` files
  of at most 1 MiB, 500,000 names, 40 folders deep) and answers
  `htaccess.LiveRules`: the move's converter, `ConvertSite`, run once, and
  again without the files it refused. Each file whose rules convert gives
  its rule; a file whose rules do not keeps today's behaviour (OpenLiteSpeed
  ignores its access rules) and is reported. A live site leaves out password
  folders (their user file changes without any `.htaccess` changing), a
  folder above another `.htaccess` (its context would stop that file's
  rewriting) and rules past 32.
- The answer is the tenant's data. The broker bounds it, maps each rule to
  the folder `olsweb` renders and keeps it only while `olsweb.CheckFolders`
  accepts it beside the ones before; anything else becomes a note. A check
  that fails or takes over 30 seconds keeps the rules the site had.
- The rules go into the site's vhost after a moved site's own folders,
  which stay exactly as the move made them: a rule at the path of a moved
  folder is left out, and one that would change a moved folder (nest with
  it, or move a password folder's place, which names its user file) is
  reported instead. A rule applies only while the site uses the
  `public_html` it was read from, and only in that site's vhost.
- When: every `.htaccess` watcher restart checks every live, active website
  one at a time, then installs the list once; the first restart, 5 seconds
  after the broker starts, checks the websites made before this release.
  A WordPress install checks its website again when it ends, and its
  answer waits for that at most 45 seconds, so a website New website makes
  has its plugins' rules before the wizard reports it done. A site that
  starts using another `public_html` (the folder action) asks the watcher
  for a restart, which checks the new folder.
- What each check found is kept in the `hostbroker-access-v1` bucket, so
  the config rendered at a start keeps the rules in force before it. A kept
  entry is used only if its rules pass the same checks again. Nothing is
  journaled and no revision changes: it is the state of the tenant's files.
- If the config test refuses the list with new rules, the broker logs
  `the web server's config test refused the site list with the .htaccess
  access rules`, naming no site, and tries each changed website's new rules
  alone on top of the rules in force, so one website's refused rules hold
  up no other's; a website whose rules stay refused keeps the rules it had.
  A check that started before the one in force never replaces it (a
  restart's and an install's can run at once).
- `GET /v1/accounts/{id}/access-rules` answers the rules a website applies
  (file, folder and rule in words, as a move reports them), the files whose
  access rules it does not apply with the line and reason, and when that
  last changed. The panel shows the latter in the website's Recent
  activity.

Limits for now:

- Every restart checks every live website, one helper run each, whatever
  changed: the watcher does not know which site a change was in. Each
  check's time is its own account's; the restart waits for all of them.
- Password folders from `.htaccess` are applied only when a website moves
  here.

## PHP versions

The installer ships LSPHP 8.3 only. A site moved here may need another
version, so the broker lists and installs PHP versions, one at a time,
from a fixed list (`olsweb.PHPVersions`: 7.4, 8.0, 8.1, 8.2, 8.3 and 8.4).
Why these, and what the LiteSpeed repository offers, is in
docs/migration-design.md, PHP versions.

- `GET /v1/php` answers the versions on the list whose
  `/usr/local/lsws/lsphpXY/bin/lsphp` is a regular, executable, root-owned
  file in root-owned folders that only root can change (a link never
  counts), the list itself, the version an install is running for, and the
  newest 16 journal rows.
- `POST /v1/php/install` (`version`, `reason`, actor) installs one version
  of the list and refuses any other before anything is journaled or run.
  It runs `/usr/bin/dnf-3 --assumeyes --quiet install` with that version's
  fixed packages and nothing else: `lsphpXY` and its `-common`, `-mysqlnd`,
  `-gd`, `-mbstring`, `-xml`, `-opcache`, `-intl`, `-zip`, `-process`,
  `-bcmath` and `-pdo` packages (the installer's set for 8.3), and
  `lsphp74-json` for 7.4 (from 8.0 JSON is part of PHP). `/usr/bin/dnf` is
  a link to `dnf-3`, and the broker runs no program through a link; dnf-3
  is checked (root's, only root may change it and its folders) each time
  it runs, not pinned at start, because a system update replaces it. dnf
  runs with no shell, a fixed environment (`PATH`, `LANG=C`, `HOME` the
  state folder), its own process group, and the end of its output kept
  (64 KiB) for a failure's detail. The repositories and their signing keys
  are the installer's (LiteSpeed's, EPEL, CRB and Remi), with dnf's own
  signature checks.
- One install runs at a time (a second answers 409 conflict), outside the
  accounts' lock, for at most 10 minutes; it does not follow the caller's
  context, so a panel that gives up does not stop dnf half way.
- The journal is its own bucket (`hostbroker-php-v1`), not an account's
  history, since an install changes no account: an `intended` row before
  dnf runs, then `succeeded` or `failed` with the end of dnf's output
  (printable ASCII, 512 bytes), each with the operation ID, the version,
  the actor and the reason. dnf succeeding without the version's lsphp in
  place is a failure. A start that finds an intent without its result adds
  an `interrupted` row; dnf's own transaction decides what was installed,
  and installing the version again finishes it. The newest 64 rows are
  kept.
- A failed install answers 422 `php_install_failed` with the detail.
- `SetWeb` refuses a version whose lsphp is not installed (409
  `php_missing`) before anything is journaled. Without that check, on a
  server the nightly script made (AlmaLinux 9.8, LSPHP 8.3 only), a PHP
  8.2 site's web change stopped at its apply (`step="apply" error="differs
  from what the broker recorded"`) and held up every account until LSPHP
  8.2 was installed by hand and the broker restarted, which finished it.

## Malware scanning

ClamAV scans one website's home on demand (malware.go, malware_linux.go,
http_malware.go). The admin installs it once; freshclam's daily timer keeps
its signatures new. There is no on-access scanning and no clamd: each scan
starts clamscan, which loads the signatures itself.

A scan runs with the website's own rights, so a program that controls the
website's account can see the scan and interfere with it: hide from it,
slow it down or end it. A scan shows what a website's own user can see. An
admin who suspects the account is controlled by such a program scans a
copy of the files from a backup instead.

- `GET /v1/malware` answers whether `/usr/bin/clamscan` and
  `/usr/bin/choom` are root-owned programs only root can change that every
  user may run, whether `/var/lib/clamav` has the main and daily databases
  (`.cvd` or `.cld`) and when the daily one last changed, the last install,
  the scan running now, how many wait, and the server's free memory
  (`MemAvailable`) against what a scan needs (1.25 GiB).
- `POST /v1/malware/install` (actor) starts the install and answers at
  once. It runs `/usr/bin/dnf-3 --assumeyes --quiet install clamav
  clamav-freshclam util-linux` (EPEL 9's ClamAV 1.4, the long-term line;
  EPEL names the freshclam package `clamav-freshclam`; util-linux has
  choom and is on most servers already), then `systemctl enable --now
  clamav-freshclam-once.timer` and `systemctl start --no-block
  clamav-freshclam-once.service`, the package's own units: an update now
  and once a day after. dnf-3 and systemctl are checked each time, as for
  PHP versions. One install at a time, for at most 10 minutes. Its record
  (`running`, then `succeeded` or `failed` with the end of dnf's output in
  printable ASCII) is written before dnf runs; a start that finds it
  `running` marks it `interrupted`.
- `POST /v1/malware/{id}/scan` (actor, `customer`, `limited`) puts the
  website's scan in a queue and answers at once. One scan runs at a time
  on the whole server; up to 5,000 wait. The queue serves customers in
  turn: the next scan is the first waiting of the customer whose scan
  started longest ago, so one customer with many websites never holds back
  another. `customer` is the panel's customer whose websites share a turn,
  empty for an admin's and the weekly scan's, which share one. With
  `limited` (a customer asks), a website whose last scan started less than
  30 minutes ago is refused (409 `malware_refused`, reason `too_soon`,
  detail the minutes left); an admin and the weekly scan are not limited.
  A scan is refused before anything is kept without ClamAV, without its
  signatures, or, when it would start now, with less free memory than it
  needs (reason `memory`, detail the free MiB); a waiting one is checked
  again when its turn comes and fails with `memory` then.
- A scan runs clamscan as the account's user, through the pinned
  systemd-run, setpriv and env, as a site step does (no groups,
  no_new_privs, no capabilities, a clean environment), in the account's
  own slice `user-<uid>.slice`, so its memory, tasks and CPU count toward
  the website's plan. Its scope has `MemoryMax=1280M` (what the memory
  check guarantees; less when the plan gives less), 16 tasks and a low CPU
  and disk weight, for at most 20 minutes. clamscan runs through
  `/usr/bin/choom -n 1000`, after setpriv, so the kernel ends it first
  when memory runs out, before the website's own processes: a scope has
  no `OOMScoreAdjust=`, and raising one's own score needs no privilege.
  Its arguments are fixed: `--infected --no-summary --recursive
  --cross-fs=no --follow-dir-symlinks=0 --follow-file-symlinks=0
  --max-filesize=64M --max-scansize=256M --database=/var/lib/clamav
  --exclude-dir=^<home>/\.sifruno-scan-<scan ID>$ -- <home>`. Its
  `TMPDIR` is that folder, `<home>/.sifruno-scan-<scan ID>`, which the
  file helper makes as the account's user before the scan and deletes
  after it, so what clamscan unpacks counts toward the account's disk
  quota. The folder is noted before it is made; the keeper deletes one a
  stop left. clamscan and choom are checked before every run.
- clamscan's standard output and error are each kept up to 1 MiB and read
  line by line. Output: `<path>: <signature> FOUND`, where the path must be
  in the home and pass the file manager's path rules and the signature is
  a ClamAV name (letters, digits, `.`, `_`, `+`, `-`). Anything else is
  counted as skipped and never shown. Only a path that is the broker's own
  (the hidden name of one of the account's items on its way, or the scan's
  folder) is left out, so a file cannot hide behind a name like those.
  Error: a line that a file or folder could not be opened or read
  (`Permission denied`, `Access denied`) names it, checked as a finding;
  the library's warnings are ignored; anything else is an error. Exit
  status 0 or 1 is a finished scan; 2 is a finished scan only when every
  error was a file it could not read (`incomplete`, with how many and the
  first 100 paths), and otherwise a failure: `database` when the
  signatures did not load, `failed` for the rest. A scan a signal ended
  fails with `killed` (most likely the website's memory limit); one out of
  time with `time`. At most 500 findings are kept.
- Until a new scan is `done`, its record has the findings of the last one
  that was, with what became of each file since: a scan that waits, runs,
  failed or was interrupted says nothing about them, and the panel's
  security score counts those still `found`. Keep and quarantine take them
  after a failed or interrupted scan, and not while one waits or runs. A
  file that is gone when it is to be moved or kept leaves the list. 0.9.7
  reads such a record, and shows the findings of a `done` scan only.
- `POST /v1/malware/{id}/quarantine` (`path`, actor) takes only a path of
  the findings on record, of an active account. The item is
  journaled as `moving` first. The file helper, as the account's user,
  renames the file to a hidden name in its own folder (never over a name
  that is there), so the website stops serving it at once; reads it (a
  regular file, never through a link, at most 64 MiB), and its mode is
  noted without setuid, setgid and sticky. root is not held to a disk
  quota, so the account's quota is read (xfs_quota, as for the website's
  use) and a copy that would take it over the hard limit is refused
  (reason `quota`, detail the MiB free, or none when the use could not be
  read). root writes the bytes into
  `<homes>/.sifruno-quarantine/<account ID>/<item>`, root's folders with
  mode 0700 on the homes filesystem, as a file owned by the account's user
  with mode 000, so it counts toward the account's disk quota and no
  tenant can reach it; the item becomes `held`; the helper deletes the
  hidden name. A failure before `held` renames the file back. At most 200
  items per account.
- `POST /v1/malware/{id}/restore` (`item`, actor) has the file helper, as
  the account's user, upload the bytes to a hidden name beside the file,
  give it the noted mode (never setuid, setgid or sticky, never more than
  it had), and rename it to the original path, never over a file that took
  the name meanwhile (409 `malware_refused`, reason `file`, detail
  `exists`). The item is `restoring`, with that hidden name, while that
  runs; then the item and its file go. A failure deletes the hidden name
  and the item is `held` again.
- `POST /v1/malware/{id}/keep` (`path`, actor) reads the file as the
  account's user and marks the finding as checked with its SHA-256: the
  same path and signature found again, with the same content, show as
  kept; a kept file that changed is found again. Up to 500 per account.
- One quarantine, keep or restore runs at a time per account, each within
  10 minutes, the wait for its turn included: every file helper call it
  makes ends by then, whether or not the panel still waits (the last
  minute is kept for putting back what a failed step changed). A change of
  a finding re-reads the scan's record under the queue's lock and changes
  only that finding, so a scan asked for meanwhile keeps its record; one
  that is `done` by then read the files itself and is left as it is.
- The keeper runs at start and every hour: it deletes what has been in
  quarantine for 30 days, finishes a move whose copy is whole and undoes
  one whose copy is not, makes a restore in the middle `held` again,
  deletes a hidden name a move or a restore left and a scan's folder a stop
  left, and removes the items and folder of an account that is gone. It
  passes over an account busy with a quarantine, a keep or a restore, and
  each account's file helper calls end within 2 minutes, so no account
  holds up the others. An account deleted and a new one given the same ID
  is not possible (IDs are random); a new account given the same UID
  within the hour before the keeper runs would have the old items counted
  toward its quota until then.
- `GuardHomes` and the restored-state check accept `.sifruno-quarantine`
  beside the homes, as they accept the trash; its name cannot be a
  username.
- The records are their own bucket (`hostbroker-malware-v1`): the install,
  each account's last scan, its kept files, its items, and the note of a
  scan's folder still to delete.

## Services

The panel's admin sees the services the websites run on, starts one again,
and reads the end of its log (services.go, services_linux.go). Which
services there are is a fixed list in the code; a request names one by its
word, never a unit, a path or a program:

| Word | Unit | Started again | Its log |
| --- | --- | --- | --- |
| `web` | lsws.service | yes | /usr/local/lsws/logs/error.log |
| `database` | mariadb.service | yes | /var/log/mariadb/mariadb.log |
| `email` | stalwart.service | yes | the journal, with what each row is about |
| `dns` | pdns.service | yes | the journal |
| `cron` | crond.service | yes | the journal |
| `ssh` | sshd.service | no: one that does not start locks the admin out | the journal |
| `panel` | sifruno.service | no: it answers the request | the journal |
| `helper` | sifruno-broker.service | no: it is this broker | the journal |

There is no operation that stops a service, turns one on or off, or changes
its settings.

- `GET /v1/services` answers each service this server has (installed, and
  either on at the start of the server or not simply off): `running`,
  `starting`, `stopping`, `stopped` or `failed`, since when it runs, and the
  newest 16 journal rows. It runs `systemctl show --timestamp=unix
  --property=Id,LoadState,ActiveState,UnitFileState,ActiveEnterTimestamp --`
  and the eight units.
- `POST /v1/services/restart` (`service`, `even_if_busy`, `reason`, actor)
  runs `systemctl reset-failed -- UNIT`, which clears systemd's count of
  failed starts, then `systemctl restart -- UNIT`, and looks two seconds
  later whether it still runs. It has three minutes, on its own limit, and
  one restart runs at a time. Before that:
  - An update of Sifruno that runs, or another restart, answers 409
    `service_busy` (`update`, `restart`), which nothing overrides.
  - Work of this broker that needs the service answers 409 `service_busy`
    with what it is: a backup or a website being made (`backup`, `website`)
    for the databases, a change or a copy of old mail (`email`,
    `mail_copy`) for email, a zone change (`dns`) for DNS. `even_if_busy`
    restarts all the same, and that work then fails as it does when the
    service goes away by itself. While the restart runs, its lock keeps new
    work of that kind waiting; for the web server that is the lock every
    change of a website's settings is made under.
  - A web server that runs is tested first (`openlitespeed -t`, judged as
    for every website's change): with an error in its settings it would stop
    and not start, so it is left running and the answer is 422
    `service_failed` with the step `config`.

  A failed restart answers 422 `service_failed` with the step (`restart`:
  systemd could not start it; `after`: it ended within two seconds) and the
  end of what systemctl said.
- `GET /v1/services/WORD/log` answers the last 300 lines, oldest first, each
  with its time, its level (`error`, `warning` or none) and its text, at
  most 2000 bytes with no control character; `more` says that there are
  older ones. `GET /v1/services/WORD/problems` answers the last 300 that are
  a warning or worse, and with the word `server` those of every program on
  the server. The journal is read with `journalctl --no-pager --quiet
  --output=json --lines=301`, `--unit=UNIT`, and for problems
  `--priority=warning`. A log file is opened without following a link, and
  only as a plain file with one name in a folder that is root's or the
  file's owner's: MariaDB's folder belongs to its own user. Its last 512 KiB
  are read, 4 MiB for problems.
- The journal of restarts is its own bucket (`hostbroker-services-v1`, the
  newest 64 rows): `requested` before systemctl runs, then `restarted`, or
  `failed` with what it said, each with the operation ID, the service, the
  actor and the reason. Reading a log is not journaled.

A log can name mail addresses, visitors' addresses and websites' errors, so
the panel gives it to an admin's own session only.

## Firewall and sign-in blocking

How this fits with the web application firewall and the malware scan, in a
picture: [What guards a website](../../docs/architecture.md#what-guards-a-website).

The panel's admin sees whether firewalld runs and what its default zone lets
in, turns on sign-in blocking (fail2ban with its firewalld action), lists and
unblocks the addresses it blocked, keeps a list of addresses it never blocks,
and turns firewalld on (security.go, security_linux.go). A request names a
service of a fixed list (`ssh`, `panel`), never a jail, a path or a program;
an address is IPv4 or an IPv4 network of /8 or narrower, read with netip and
written back in its canonical form. IPv6 is refused.

| Service | Jail | Filter | Port |
| --- | --- | --- | --- |
| `ssh` | sifruno-sshd | sshd (the distribution's), with its own journalmatch | the SSH ports (below) |
| `panel` | sifruno-panel | sifruno-panel (Sifruno's) | 8443, only with `--panel-host` |

Email (Stalwart) is not covered: its journal rows keep the remote address in
a field of its own, and fail2ban's journal backend reads only the message.
Without `--panel-host` the panel listens on loopback only, where every
sign-in comes from 127.0.0.1, which is never blocked, so there is no panel
jail.

Both jails: 5 failures within 10 minutes block an address for an hour, longer
each time it comes back (`bantime.increment`), at most a week; `backend =
systemd`; `banaction = firewallcmd-rich-rules`, one rich rule per port in the
default zone. `ignoreip` is 127.0.0.1/8, `::/0`, this server's own IPv4
addresses and the never-block list, and `ignoreself` stays on: `::/0` lets
every IPv6 address through (fail2ban compares an address only with networks
of its own family), so the jails block IPv4 only, the addresses the page can
list and unblock. The panel's filter matches only its own line, `Sign-in
failed at TIME from ADDRESS`, and only in rows journald marks as the panel
unit's (`_SYSTEMD_UNIT=sifruno.service`), so another program cannot write a
row that counts. The SSH jail's journalmatch is `_SYSTEMD_UNIT=sshd.service
_COMM=sshd + _SYSTEMD_UNIT=sshd.service _COMM=sshd-session` (a space is
and, `+` is or): the distribution's filter matches the unit or the command
name, so any local program named sshd could have an address blocked.

A `firewall-cmd --reload` drops the rich rules, and fail2ban goes on
believing its addresses are blocked. The installer, when it reloads
firewalld, restarts a running fail2ban after it (`systemctl try-restart
fail2ban.service`), which blocks again every address its database holds;
an admin who reloads firewalld by hand does the same.

The broker writes two files and no other, each only when what it holds
differs, through a temporary file in the same folder renamed over it:
`/etc/fail2ban/jail.d/sifruno-signins.local` and
`/etc/fail2ban/filter.d/sifruno-panel.conf`. The distribution's files are
never changed. Whether blocking is on and the never-block list are kept in
the store (`hostbroker-security-v1`); at each start, in the background, the
files are made to match it again.

- `GET /v1/security` answers firewalld (installed, running, the default
  zone's services and ports while it runs), fail2ban (installed, running,
  on, Sifruno's jails it runs now, the services they cover and the
  defaults), the blocked addresses with their service, jail and when each
  block began and ends (at most 500 of each jail, and the page the 500 that
  end soonest) and how many there are in all (`blocked_total`), the
  never-block list, the server's own addresses, the SSH ports, what turning
  the firewall on would open, every zone in use with its services and
  ports, and the last install. It runs `systemctl show` of firewalld,
  fail2ban, pdns and stalwart, `firewall-cmd --get-default-zone` and
  `--list-all-zones`,
  `fail2ban-client status` and `fail2ban-client get JAIL banip --with-time`
  for each of Sifruno's jails, read line by line, so any number of blocked
  addresses reads.
- `POST /v1/security/install` (actor) runs `dnf-3 --assumeyes --quiet
  install fail2ban-server fail2ban-firewalld` in the background and answers
  at once; the page reads the state until the install ends. The `fail2ban`
  package is not asked for: it brings fail2ban-sendmail and with it a second
  mail server beside Stalwart. The install is recorded as `running` before
  dnf starts and `installed` or `failed` (with the end of dnf's output)
  after; one the broker stopped in the middle of reads `interrupted` at the
  next start. A second install while one runs answers 409
  `security_refused` `busy`. Before dnf it reads firewalld.service's
  LoadState; when firewalld was not installed, it runs `systemctl disable
  firewalld.service` right after dnf (even after a failed one), which
  neither starts nor stops it, so installing never leaves firewalld to start
  at the next boot. A failure there marks the install `failed` with what to
  run; the next start does it for an install the broker stopped in the
  middle of.
- `POST /v1/security/signin-blocking` (`on`, `admin_address`, actor). On
  needs fail2ban and firewalld installed (else `not_installed`) and firewalld
  running (else `firewall_off`), and the SSH ports readable (else
  `ssh_port_unknown`). The admin's address, when it is IPv4 and not
  loopback, joins the never-block list. It writes the files, runs
  `systemctl enable --now fail2ban.service`, and `fail2ban-client reload` if
  fail2ban already ran. systemd calls fail2ban active from the moment it is
  started, seconds before it takes a command, so the broker asks
  `fail2ban-client status` until it answers and has Sifruno's jails (at most
  45 seconds to the first answer, then 5 for the jails).
  Off removes the files and reloads; fail2ban and its other jails go on.
  The files are written before the choice is stored; if writing or loading
  them fails, the files of the choice before are written again and the
  answer is 422 `security_failed` with the step.
- `POST /v1/security/unblock` (`address`, `service`, actor) runs
  `fail2ban-client set JAIL unbanip ADDRESS`; an address the jail does not
  block answers 404.
- `POST /v1/security/never-block` (`addresses`: the whole list, at most 64)
  stores it; with blocking on the jails read it at once and every blocked
  address it covers is unblocked, shown on the page or not, with up to 100
  addresses in each `fail2ban-client set JAIL unbanip ADDRESS...`.
- `POST /v1/security/firewall/start` (actor) is refused while firewalld runs
  (`firewall_on`), when it is not installed, and when the SSH ports cannot
  be read (`ssh_port_unknown`). It reads `firewall-offline-cmd
  --list-all-zones` and adds to the saved settings of every zone in use
  (the default, and each one an interface or a source is bound to), with
  `firewall-offline-cmd --zone=ZONE --add-service=` and `--add-port=`: http
  and https, dns when PowerDNS is installed, 8443/tcp with `--panel-host`,
  25, 465, 587 and 993/tcp when Stalwart is installed, and every SSH port.
  Only then does it run `systemctl enable --now firewalld.service`, and it
  reads `firewall-cmd --get-default-zone` and `--list-all-zones` after: if a zone in use then (the
  default, each active one, each one an interface or a source is bound to)
  does not let every SSH port in, it stops firewalld again. Stopping again
  runs `systemctl disable --now firewalld.service` on a fresh 30-second
  context and checks that firewalld.service reads inactive or failed: then
  the server is as it was and the answer is 422 `security_failed` `verify`
  (or `firewall` when systemctl could not start it). When it will not stop,
  the step is `rollback` and the panel says the firewall may still run and
  what to do.

The SSH ports are every `Port` line of /etc/ssh/sshd_config and the files
its `Include` lines name (relative to /etc/ssh, globs allowed), and the port
of a `ListenAddress` that names one; 22 when there is no `Port` line. Lines
in a `Match` block are skipped. Each file must be a plain file only root can
change, in folders only root can change; a symlink is followed, at most 8 in
a row, when the link is root's in such a folder, as EL9's
`/etc/crypto-policies/back-ends/opensshserver.config` is. To these are added
the TCP ports root's running `/usr/sbin/sshd` listens on, from
/proc/net/tcp and tcp6 matched to its open sockets (a `-p` in
/etc/sysconfig/sshd, say); a process named sshd that runs another program or
is not root's is not asked. A file, a socket table or a running sshd's open
files that cannot be read refuses the whole read.

The installer passes the broker `--panel-public` with every `--panel-host`, an
IP address or a name without a certificate too: blocking then covers the
panel's port 8443 (`sifruno-panel`), and turning the firewall on opens it.
`--panel-host` on the broker cannot say this, since it holds only the names
that get a certificate, the mail server's among them.

With the broker's `--protect-signins` (the installer's), blocking is turned
on at a start where nobody has chosen yet, if fail2ban is installed and
firewalld runs. Once an admin has turned it on or off, the flag does nothing,
so an update never turns it on by itself.

`sifruno-uninstall` removes the two files and reloads fail2ban; fail2ban and
firewalld stay installed, with firewalld's openings as they are.

## Updates

The panel's admin updates the server to one Sifruno release. The release's
install.sh restarts the broker and the panel, so the broker does not run
the update itself: it starts the updater the installer put in place in a
transient systemd unit of its own, answers, and reads the updater's state
afterwards (update.go, update_linux.go).

- `POST /v1/update` (`tag`, `reason`, actor) takes a release tag of the
  form `vMAJOR.MINOR.PATCH` and nothing else: not "latest", so the release
  that starts is exactly the one the admin confirmed. When the broker is
  itself a release (internal/version), a tag that is not newer than its own
  answers 409 `update_not_newer`; a development build takes any release.
  The unit already running answers 409 `conflict`, and one start runs at a
  time; both are checked before anything is journaled or run. Then the
  broker checks `/usr/bin/systemd-run`, the updater
  `/usr/local/lib/sifruno/bin/sifruno-update` and the `get.sh` next to it
  (root's, executable, one link, only root may change them or their
  folders; each start, not pinned, since an update replaces them), journals
  the request and runs, with no shell, a fixed environment and its own
  process group:

  `/usr/bin/systemd-run --quiet --no-ask-password --collect
  --unit=sifruno-update.service --description=Sifruno update
  --property=Type=exec --property=RuntimeMaxSec=1h --
  /usr/local/lib/sifruno/bin/sifruno-update vX.Y.Z`

  systemd-run returns once the updater runs (at most 30 seconds); the
  answer is the status below. A failed start answers 422
  `update_not_started` with the end of systemd-run's output.
- The updater (scripts/install/sifruno-update) runs the `get.sh` of the
  installed release with `--version vX.Y.Z` and the options in
  `/etc/sifruno/install-options`, which install.sh writes (the panel's host
  names, the Let's Encrypt address, a given public address, `--no-firewall`,
  `--dns` with its name servers, `--email` with the mail server's name).
  get.sh downloads that release from GitHub over HTTPS, checks the
  tarball's SHA-256 and every file against its SHA256SUMS, and runs its
  install.sh. The updater writes `/var/lib/sifruno-update/status` (state,
  tag, start, end, exit status; root's, 0600, replaced in one rename) and
  `update.log` (what get.sh and install.sh printed).
- `GET /v1/update` answers the state: `running` while systemd says the unit
  is active (`systemctl show --property=ActiveState --value --
  sifruno-update.service`), then the status file's `succeeded` or `failed`
  with the exit status, `interrupted` when the file still says running but
  the unit is not (a restart or SIGKILL ended it before it wrote its
  result; `--collect` leaves no failed unit behind), or `none`. It carries
  the log's last 40 lines (printable ASCII, 8 KiB) and the newest 8 journal
  rows. The files are read only as root's 0600 files with one link in
  root's folders; a status file that does not read back as the updater
  writes it answers unavailable.
- The journal is its own bucket (`hostbroker-update-v1`): a `requested` row
  before systemd-run runs, and `not_started` with its output's end when it
  fails, each with the operation ID, the tag, the actor and the reason.
  The newest 32 rows are kept. The update's own result is the updater's
  status file, since the broker that started it is restarted by it.
- There is no operation for going back. install.sh keeps the release it
  replaces, with the broker's and the panel's state, and root puts it back on
  the server with `sifruno-rollback` (docs/installation.md, "Go back to the
  previous release").

## Domains and redirects

`SetSiteDomains` (`POST /v1/accounts/{id}/domains`) replaces a live site's
other domains (aliases) and its redirects; `GET` on the same path reads
them. The input is exactly `aliases` (a list of domains), `redirects` (a
list of objects with `domain` or `path`, `target` and `status`, each key
once and in this case), `expected_revision` and `reason`; both lists are
required, each possibly empty, and the request may be up to 96 KiB. It
needs the web operation on. The broker sorts both lists; the answer and the
record hold them in that order.

Checked before anything is journaled:

- Form (400 `invalid`): at most 15 aliases (with the account's own domain,
  olsweb's 16 per site), each a lowercase DNS name with at least two labels
  that OpenLiteSpeed can map (not `www.www.*` or `www.<one label>`), not the
  account's own domain, listed once. At most 100 redirects, checked with
  olsweb's own rules (`CheckRedirects`): a status of 301 or 302; a domain
  redirect names one of the site's domains, once, and a target of
  `http://` or `https://`, a host and an optional port, with no path, that
  is not the domain itself or another redirected domain; a path redirect
  names `/` and then up to 128 bytes of letters, digits and `- . _ ~ /`,
  with no empty part or part starting with a dot (so neither the ACME
  challenge path nor a hidden file), once, and a target of up to 256 bytes
  of `http://` or `https://`, a host that is a DNS name (no IP address or
  user name), an optional port, and a path and query of letters, digits and
  `- . _ ~ / ? & = + , : ; @`, that is not the same path on one of the
  site's domains. None of these alphabets holds a rewrite metacharacter
  (`$`, `%`, `\`) or one of the config file's (whitespace, `#`, braces,
  `<`), so no value can end a rule, add a flag or rule, read a variable or
  leave the rules block. The set as the record holds it is at most 60 KiB.
- Another account (409 `domain_taken`): no alias is another account's
  domain or alias, recorded or being installed, compared as OpenLiteSpeed
  maps names, with one leading `www.` removed. A create is refused (409
  `conflict`) for such a domain too.
- Account (409 `conflict`): the revision matches, the account is active,
  its site is live, no WordPress install is running, and its identity and
  folders verify.

The intent is journaled (action `domains`, target the SHA-256 of the new
set, the record's `domains_next` holding it), then the site list is
rendered, tested and reloaded as for a web change, under the same rules for
other tenants' vhosts. olsweb puts the aliases after the account's domain
in the plain listener's `map` line, and in the HTTPS listener's only those
the certificate covers (see Certificates). A domain redirect is two
`RewriteCond` lines (the Host header, with or without a port, and not the
ACME challenge path, so a redirected domain still renews) and a
`RewriteRule` that keeps the path and query; a path redirect is one
`RewriteRule`; each ends `[R=301,L]` or `[R=302,L]`. They come after the
deny rules in the vhost's own rewrite block, which the broker writes,
never in the tenant's `.htaccess`. A suspended site keeps its suspended
rendering: its aliases stay mapped to it and answer 403, and it redirects
nothing. A failed test restores the old files and ends the change
`rejected` with the account unchanged (422 `web_rejected`); any other
failure leaves it pending, and the next start finishes it or ends it
rejected, as for a web change. An unchanged set changes nothing. The
account list shows `site_domains` (`aliases` and the number of
`redirects`) for a site that has any; the stored account and the journal's
rows never carry it.

Limits for now:

- The panel's own `--panel-host` names are refused by the panel, not the
  broker, which does not know them.
- A suspended site's domains and redirects do not change; resume it first.
- That OpenLiteSpeed 1.9.4 applies the `RewriteCond` lines as Apache does
  is read from its documentation; the site-domains dev VM proof runs it.

## Always use HTTPS

A live site whose certificate is in force sends plain http to https: for
each domain the certificate covers, olsweb renders a rule after the site's
own redirects that answers 301 to the same address on https, path and
query kept (`RewriteCond %{HTTPS} !on`, the Host header with or without a
port, and not the ACME challenge path, so HTTP-01 renewal still works over
http). It is on by default: the account's `plain_http` is false unless the
site's owner turned the switch off, and an account stored before the field
existed reads false. No rule is rendered while the site has no certificate
or its certificate's NotAfter has passed, for a domain the certificate does
not cover, or for a suspended site.

`SetAlwaysHTTPS` (`POST /v1/accounts/{id}/always-https`) turns it on or
off. The input is exactly `always_https` (`true` or `false`, required),
`expected_revision` and `reason`; it needs the web operation on. The setting
is kept with or without a certificate and takes effect once one is in force.

The rule is rendered when the site list is installed: at every web change,
about five seconds after the broker starts (the .htaccess watcher's first
restart, which also brings an upgraded broker's rules into force), and
after a tenant's .htaccess changes. A certificate whose renewal keeps
failing would leave http redirected to an expired https after its NotAfter
until the next of those, so the broker also renders the site list at that
second (`https_expiry.go`): one timer, for the earliest NotAfter of a
redirect the last render put in force, set again after every journaled
change. The render is the .htaccess watcher's (`reloadWebServer`): under
the store lock, never while an operation is unfinished, tested before it
is loaded; it changes no account and journals nothing. A render that fails
is logged by its class, naming no account, and tried again a minute later.
A broker that did not render the config at start (no panel host) renders
at once if a redirect's certificate expired while it was stopped.

Checked before anything is journaled: the form (400 `invalid`), and the
account (409 `conflict`) as for a domains change: the revision matches, the
account is active, its site is live, no WordPress install is running, and
its identity and folders verify. An unchanged setting changes nothing.

The intent is journaled (action `https`, target `on` or `off`); its after
is the account with the next revision and `plain_http` turned over, and
replay refuses an https intent that changes anything else. Then the site
list is rendered, tested and reloaded as for a domains change: a failed
test restores the old files and ends it `rejected` with the account
unchanged (422 `web_rejected`); any other failure leaves it pending, and
the next start finishes it or ends it rejected. The answer is the account,
and the account list shows `plain_http` when it is true.

Limits for now:

- The timer counts on the machine's clock: a clock stepped forward, or a
  machine paused, leaves the render late by that much.
- OpenLiteSpeed reads `%{HTTPS}` as `on` when the request carries
  `X-Forwarded-Proto: https` (olsweb doc.go), so a client that sends it on
  plain http is not redirected. That only keeps the client itself on http.

## PHP settings

A live site's page sets six PHP limits, each from a fixed range:

| name | kind | allowed |
|---|---|---|
| `memory_limit` | size | 32M up to the account's memory |
| `upload_max_filesize` | size | 1M to 2G |
| `post_max_size` | size | 1M to 2G, and at least `upload_max_filesize` when both are set |
| `max_execution_time` | seconds | 1 to 3600 |
| `max_input_time` | seconds | 1 to 3600 |
| `max_input_vars` | count | 100 to 100000 |

A size is 1 to 5 digits, the first not 0, then `K`, `M` or `G` in either
case, stored upper case; seconds and counts are plain digits, the first not
0. PHP reads a number that starts with 0 as octal (LSPHP 8.3.37 reads
`memory_limit=064M` as 52M), so a leading zero is refused rather than
guessed. Nothing else is taken: no `-1`, no units on times, no other name.
`CheckPHPSettingsInput` is the one check, the panel's and the broker's; it
answers one problem for each wrong entry, with what it must be.

The record keeps the set (`php_settings`, canonical JSON sorted by name,
empty for none) apart from the PHP settings a move carried (in `folders`,
see Migration), and the set being installed beside it
(`php_settings_next`, durable before the config changes; empty also when
the change clears them). `records()` refuses a stored set that is not in
that form, not one the check takes for an account with the largest memory a
plan may give, or a next set without its pending operation.

olsweb writes the site's `phpIniOverride` from both (`mergePHPSettings`):
the move's settings, each one the page set replacing the move's of the same
name. A setting the old server locked (`php_admin_value`) stays locked with
the page's value, since that server's administrator locked the name; one
only the page set is written as `php_value`, which the site's own code may
still change with `ini_set`, as on Apache. Then `memory_limit` is capped at
the account's memory, as for a moved one, so a plan that lowers the memory
lowers it too; the recorded value is kept. The settings OpenLiteSpeed and
LSPHP read are only these: a `php_value` line in an `.htaccess` file and a
`.user.ini` file change nothing (olsweb phpini.go).

`PHPSettings` (`GET /v1/accounts/{id}/php-settings`) answers the account's
revision, its memory in MiB, the move's settings (`moved`, `admin` for a
locked one) and the page's (`panel`); a change in flight counts as done.
`SetPHPSettings` (`POST /v1/accounts/{id}/php-settings`) replaces the whole
set: the input is exactly `settings` (required, possibly empty; each entry
exactly `name` and `value`, both text), `expected_revision` and `reason`;
it needs the web operation on. An empty list clears the set.

Checked before anything is journaled: the form and each value, against the
account's memory (400 `invalid`), and that the settings the vhost would get
pass olsweb's own check; then the account (409 `conflict`) as for an "Always
use HTTPS" change: the revision matches, the account is active, its site is
live, no WordPress install or move holds it, and its identity and folders
verify. An unchanged set changes nothing.

The intent is journaled (action `php_settings`, target
`php_settings=<sha256 of the set>`); its after is the account with the next
revision and nothing else, and replay refuses one that changes anything
else. Then the site list is rendered, tested and reloaded as for a domains
change: a failed test restores the old files and ends it `rejected` with
the account unchanged (422 `web_rejected`); any other failure leaves it
pending, and the next start finishes it from the recorded next set or ends
it rejected. The answer is the account at its new revision.

Limits for now:

- The page sets the site's settings only. PHP settings a move carried for a
  folder (`.htaccess` or `.user.ini` below the site's root) still apply in
  that folder.
- The panel lets an admin change them, and a customer as far as an admin
  allows (`internal/phplimits`): the panel holds a customer's change to
  that before it calls this operation, which checks only the ranges above.

## Protected folders and blocked addresses

A live site's page sets two kinds of rules, apart from the ones in the
website's own files (see "Access rules from .htaccess" and Migration):

- a folder that asks for a user name and a password, with everything below
  it, PHP included;
- an IPv4 address or network (at least a /8) that gets 403 on the whole
  website, with an optional note.

`ChangeProtection` (`POST /v1/accounts/{id}/protection`) makes one change:
`protect_folder`, `add_user`, `set_password`, `remove_user`,
`unprotect_folder`, `block_address` or `unblock_address`, each with exactly
its own fields. `CheckProtectionInput` is the one check, the panel's and the
broker's. What a person types becomes a path or a network in
`ProtectedFolderPath` and `BlockedNetworkOf` and nowhere else; the broker
takes only what they return. The path is refused, not repaired, when it
holds `..`, `.`, `//`, `%`, `\`, a space or a name that starts with a dot.
How OpenLiteSpeed matches a request against it is in `olsweb/protect.go`.

`WholeWebsite` (`/`) is the one folder nobody can type: the panel asks for it
when it makes a preview of a pull request (`internal/gitpreviews`), and its
own Protection route refuses it. The whole website then asks for the
password, PHP and the folders with rules of their own included, and no other
folder can be protected beside it. Only `/.well-known/acme-challenge/` stays
open, which OpenLiteSpeed never asks a password for, so the certificate can
be made and renewed.

The folder must be there: the site helper looks as the website's own user
and goes through no link. An address that a program only makes up, such as
WordPress's `/shop/`, is refused, since the same page has other addresses.
Capitals count, as on the disk.

The record keeps the set (`protection`, canonical JSON, empty for none) and
the one being installed (`protection_next`), as the PHP settings do. A
password is hashed here with bcrypt and kept as the hash alone, in the record
and in a user file in `olsweb.RealmRoot`, root's, which the web server user
may read. It is in no log, error, journal row or answer. A user file is named
after its content, so a change writes a new one beside the one in use; the
old one goes when the config names the new one. Each start makes the files
again from the record and removes the ones no set names.

`Protection` (`GET /v1/accounts/{id}/protection`) answers the revision, the
folders with their users' names, the blocked networks, the rules of the
website's own files to read (`file_rules`), whether an app in a container
answers (`container`) and how many more of each fit.

A change that is well formed but cannot be made here answers 409
`protection_refused` with a `reason` (the `Refused...` constants in
`protection.go`) and the folder, user or address it is about in `detail`.
Two are worth knowing: a network that holds one of this server's own
addresses, or 127.0.0.0/8, is refused, because the jobs and programs here
open their own website; and a folder inside one that the website's files
close to everyone stays closed. Otherwise the checks, the journal (action
`protection`, target `protection=<sha256 of the set>`), the config test, the
rollback and the finish at the next start are those of a PHP settings change.

Bounds: 32 folders with the converted ones (`olsweb.MaxFoldersPerSite`), 64
users of all folders together, 64 blocked networks. A rule of an `.htaccess`
file that comes later takes the room that is left, and is listed under "not
applied" when there is none.

A suspended website keeps its set and gets it back. A website's backup does
not hold it, and a restore leaves the one in force. `accounts.json` of a
server copy lists the folders, the users' names and the addresses, without
the hashes. In a website whose app runs in a container the app answers every
path: a folder cannot be protected there, blocked addresses hold.

## Web application firewall

With `--waf` (and `--web-user`), an admin may turn on OpenLiteSpeed's
ModSecurity module with the OWASP Core Rule Set, which the installer's
`--waf` put on the server (`scripts/install/waf`; lab record in
`docs/proofs/security-waf-lab`). It is off until an admin turns it on. The
broker keeps its settings in its own bucket and renders them through
`olsweb` (`waf.go`); it never writes the rule set or its config.

- `GET /v1/firewall` answers the server's setting: offered (`--waf`), ready
  (the module, `/etc/sifruno/waf/sifruno-waf.conf`, the rule set's
  `crs-setup.conf`, the WordPress plugin's two files and the rules folder
  are root's and changed by root alone, with at least 20 rule files and
  both score rules), on or off, `detect` or `block`,
  `customers_may_change`, the rule set and the revision. While it is on
  but not ready the server's module block is not rendered, so a missing
  file does not fail every website's change; the Security page says so.
- `POST /v1/firewall` (`enabled`, `mode`, optional
  `customers_may_change`, `wordpress_sites`, `expected_revision`, `reason`,
  actor) turns it on or off or changes the mode or the customers' setting.
  `wordpress_sites` names websites that run WordPress: the rule set's
  WordPress exclusion plugin is on for them. Turning it on, or changing
  its mode, without its files answers 409 `firewall_missing` (turning it
  off and the customers' setting still change); without `--waf`, every
  change 409 `firewall_off`. The customers' setting alone renders nothing.
  The broker keeps it (`customers_locked`, false by default); the panel's
  API refuses a customer's or reseller's website change while it is off.
- `GET|POST /v1/accounts/ID/firewall` (`off`, `rules_off`, `wordpress`,
  `expected_revision`, `reason`, actor): one website's own setting. Rule IDs
  are numbers of the rule set's attack and response ranges (911000-944999,
  950000-956999), each once, at most 50; never text. A WordPress install the
  broker runs marks its website.
- `GET /v1/firewall/events` and `GET /v1/accounts/ID/firewall/events`
  answer the recent matched requests the broker keeps, newest first: at
  most 100 for the server, 50 for each website, inside a 16 MiB budget
  that trims the longest list (`firewall_log.go`). Each is time, host,
  address, method, path, status, whether it was only detected, and at most
  12 rules, each with its ID, message and matched text, cut short; a
  `summary` event (a request over score 100, whose messages the log
  dropped) has no rules. A website's are those whose host name was one of
  its domains, with or without `www.`, when they were read.
- The broker reads what `/var/log/sifruno-waf/audit.log` gained since its
  last read (libmodsecurity's native format, parts A and H; its folder and
  every one above it root's and changed by root alone, the file root's own
  and written by root alone, opened without following a link), every 10
  seconds and before an answer unless a read was within 3 seconds; one read
  runs at a time. It follows a rotation through `audit.log.1` by device,
  inode, offset and the last 64 bytes read, and reads at most 8 MiB at a
  time (more is skipped, and the answer says `more`). Once the log is 16
  MiB it copies it to `audit.log.1` and empties it.
- The log keeps up to about 300 characters of a value a rule matched (a
  password in a form, a cookie). The broker replaces it with `[hidden]` for
  every cookie, the Authorization, Cookie and Proxy-Authorization headers,
  and arguments and headers whose name has pass, pwd, secret, token, key,
  auth, sess, cookie, csrf, xsrf, nonce, otp, credential, signature, jwt,
  bearer, private, card, cvv, cvc or iban in it, in the path's query too;
  the variable's name and the rule's ID and message stay. Control and
  format characters are taken out. A record starts at its A line; a message
  line counts only with exactly one field run and the record's host name,
  so a path that copies fields is not read as a rule.

A change writes the new settings and what they replace in one transaction,
renders and loads the web config, then drops the note. A config the web
server's test refuses puts the old settings back (422 `web_rejected` at the
API); a broker stopped in between renders the kept settings at its next
start, or puts back the old ones if the test refuses them.

## Certificates

`SetCertificate` (`POST /v1/accounts/{id}/certificate`) installs a finished
certificate and key for an account's live site. The broker never runs ACME:
the panel obtains the certificate (HTTP-01 through the shared challenge
directory `/var/lib/sifruno-acme`, which every vhost maps at
`/.well-known/acme-challenge/`) and sends it here. The input is exactly
`expected_revision`, `cert_pem`, `key_pem` and `reason`; it needs the web
operation on (`--web-user`), and the request may be up to 160 KiB.

Checked before anything is journaled:

- Form (400 `invalid`): each PEM at most 64 KiB, with nothing but
  whitespace around its blocks and no PEM headers. The chain is 1 to 4
  `CERTIFICATE` blocks, each signed by the next, so the leaf comes first.
  If the leaf lists extended key usages, `serverAuth` is one of them. The
  key is one EC key on P-256 or P-384 (SEC 1 or PKCS #8) or one RSA key of
  2048 to 4096 bits (PKCS #1 or PKCS #8), and it matches the leaf.
- Fit (422 `certificate_rejected`): the leaf names DNS names only (no IP
  address, email or URI), each once and each one of the site's domains (the
  account's own and its aliases, see Domains and redirects), the account's
  own domain among them (the common name is ignored, and a wildcard is no
  site's domain), and NotBefore <= now < NotAfter. A domain of the site the
  leaf leaves out, because its DNS does not point here yet, is served over
  http only.
- Account (409 `conflict`): the revision matches, the account is active, its
  site is live, no WordPress install is running, and its identity verifies.

The broker writes only what it parsed: each certificate re-encoded from its
DER, leaf first, and the key as PKCS #8, never the caller's text. Files live
in `/etc/sifruno/tls`, which the broker makes root-owned 0700 with `mkdirat`
under a root-owned `/etc/sifruno` (the installer's), and opens with
`O_NOFOLLOW` from a handle on its parent; each site has its own 0700
directory there, `/etc/sifruno/tls/u<id>/`. Every file is root-owned 0600,
written beside its target with `O_EXCL|O_NOFOLLOW`, synced and renamed.

1. The parsed pair is staged as `cert.pem.next` and `key.pem.next` in the
   site's directory. OpenLiteSpeed never reads these.
2. The intent is journaled: action `certificate`, the target names the
   leaf's SHA-256 and NotAfter, the record's `tls_next` holds them, and the
   intent's `after` row has the revision plus one and the new certificate.
3. Under the web operation's own four-minute limit, the staged pair is read
   back, checked again and compared with the journaled leaf, then written as
   `cert.pem` (full chain) and `key.pem`. Every site with a certificate is
   rendered with a `vhssl` block, and the HTTPS listener (`*:443`,
   `sifruno-https`) is rendered, mapping those sites, each with only the
   domains its certificate names that the site still has, and the sites on
   temporary https (below), which have no `vhssl` block. The listener's
   own certificate, `/etc/sifruno/tls/listener.crt` and `listener.key`, is
   made in Go when the first site gets a certificate or temporary https
   (self-signed, CN `sifruno`, ECDSA P-256, ten years) and made again only
   if it is missing, broken or expired. No `openssl` runs.
4. `openlitespeed -t` is judged with the web operation's per-vhost rule;
   the site counts as changed when its certificate files changed, even if
   its vhconf.conf did not. Then `systemctl reload lsws`.
5. The result is journaled: `succeeded` with the record's `tls` and the
   account's `certificate` set, or `rejected` when the test failed. A
   rejected install puts back the old certificate files and config and
   leaves the account unchanged (422 `web_rejected`). Then the staged pair
   is removed.

Any other failure leaves the operation pending. On the next start the
broker finishes it from the staged pair, or ends it `rejected` if the config
now fails its test. If the staged pair is missing or names another
certificate, the operation stays pending for a person: the broker does not
guess what to install. The account list shows `certificate` (`not_after` in
Unix seconds, `fingerprint` as lowercase hex SHA-256 of the leaf, `names`
as the leaf's DNS names sorted and joined with commas) for each account
that has one, so the panel can renew in time and see which domains are
covered; the journal's before and after rows record it too. A certificate
installed before the broker kept its names has none listed and covers the
account's own domain only; so does one copied from an old server whose
names are not all plain domains (see Migration). Delete takes the site out of the config first,
then removes the site's TLS directory with the user: only the live and
staged pairs and `writeAt`'s temporary names, and an unexpected file keeps
the delete pending rather than being removed.

Limits for now:

- One certificate per site, for the account's own domain and those of its
  aliases it names. An alias added later, or one whose DNS pointed
  elsewhere, is served over http until the panel installs a certificate
  that names it; one removed stays named by the installed certificate until
  the next, but is no longer mapped.
- A suspended site answers 403 to challenges as to everything else, so it
  cannot renew while suspended.
- OpenLiteSpeed refuses a challenge context whose directory is missing, so
  `/var/lib/sifruno-acme` must exist before any site's config is tested; the
  installer makes it, owned by the panel user, 0755.

### Temporary https

A moved site with no certificate answers only on http until its domain
points here, so at the moment of the switch visitors who use https, and a
proxy that connects to this server over https (Cloudflare in "Full" mode),
reach nothing. `SetTemporaryHTTPS` maps such a site on the HTTPS listener
without a certificate of its own, so OpenLiteSpeed answers it with the
listener's self-signed certificate (above). Browsers warn about it, and one
that was told to use HSTS for the domain still refuses until the real
certificate is installed; Cloudflare's "Full (strict)" refuses it too.

The input is exactly `expected_revision` and `reason`: the names mapped
are the site's domain and aliases from the broker's own record at each
render. It is refused (409) unless the site is active and live with no
certificate. No certificate or key is made for the site. The one thing
it may write is the listener's own self-signed pair, when that is
missing (above). `certificate` stays empty, so the panel, alerts and
renewals treat the site as having none, and no http request is
redirected. The record's `temporary_https` is set only after the config
passed its test; the account and its revision do not change, so the
journal has no row. The account list shows `temporary_https` while there
is no certificate. The first certificate installed takes over in the
same render; suspend, resume, alias changes, delete and the start render
the site from the record like any other. A broker from before it ignores
the field and serves the site on http.

The comparison after a move does not trust the temporary certificate. When
the old home page redirects http to https, it follows that to the copy,
whose https pages then all fail; the result says why, and the pages have
to be checked by hand and the red lines accepted.

`scripts/devvm/proof.sh temporary-https` shows this on a server, and
`proof.sh migrate-cpanel cert` a move from the cPanel stand-in that ends on
temporary https because the old certificate expired. A move from a real
cPanel server has not ended that way yet.

## WordPress

`InstallWordPress` (`POST /v1/accounts/{id}/wordpress`) installs WordPress
into an account whose site is live (`SetWeb` first; it needs `--web-user`).
The caller sends the title, the admin user and email, and the database name
and user, both with the account's `<username>_` prefix. The site address is
the account's own domain, http or https. Both passwords travel in the request
body and reach WP-CLI on stdin (`--prompt=dbpass`, `--prompt=admin_password`),
never in a process argument. They are 12 to 128 printable characters with no
leading or trailing space, because WP-CLI trims what its prompt reads and the
database would not.

- WP-CLI 3.0.1 runs from `/usr/local/lib/sifruno/wp-cli-3.0.1.phar`, a
  root-owned 0644 file that the installer downloads; the broker checks its
  bytes against the release's sha512, pinned in code, before every install.
  The version is in the file's name because a broker runs only the WP-CLI it
  was built for: the one before stays beside it (`wp-cli.phar`, 2.12.0, up
  to release 0.9.2), for the time an update takes and for a
  `sifruno-rollback`.
- Every step has `--context=cli`: WordPress loads as it did under 2.12.0.
  Without it WP-CLI 3 loads it for `plugin` and `theme` commands as an
  administrator's dashboard request, which fails on a website without an
  administrator ("No administrator user found") and runs more of the
  tenant's code. PHP's `memory_limit` is 256M, what WordPress gives its own
  dashboard; WP-CLI 2.12.0 lifted it once WordPress was loaded, 3.0.1 does
  not. In a test outside the VM, with 3.0.1, the download of WordPress 7.2
  and a `core update` to 7.1 each worked with 64M, and that update failed
  with 48M.
- WP-CLI 3 unpacks WordPress with PHP's zip extension, where 2.12.0 did
  without it. Every PHP version that the installer or the broker puts on the
  server has it (`lsphpXY-zip`).
- It runs with the site's own LSPHP CLI, as the account's user: its UID and
  GID, no group but its own (the broker admits only an account that is in
  no group), a clean environment, in public_html. So the install can write
  only what the tenant can already write; a tenant's own files can change
  what it does, not what it may touch.
- The tenant controls code that WP-CLI loads (`wp-cli.yml` in public_html,
  `wp-config.php`, mu-plugins), so each step runs bounded, inside the
  account's own slice. The broker runs `/usr/bin/systemd-run --quiet --scope
  --collect --unit=sifruno-site-<uid>-<16 random hex>.scope
  --description='sifruno site step' --slice=user-<uid>.slice
  --property=TasksMax=<plan's processes> --property=RuntimeMaxSec=<seconds
  left> --property=KillMode=control-group --property=KillSignal=SIGKILL --
  /usr/bin/setpriv --reuid=<uid> --regid=<uid> --clear-groups
  --no-new-privs --inh-caps=-all --bounding-set=-all --pdeathsig=keep --
  /usr/bin/env -i --chdir=<public_html> -- PATH=... HOME=... <program>
  <arguments>`. systemd-run puts itself in a transient scope under the
  account's user slice, so the plan's task, memory, CPU and disk limits cover the
  step and every process it starts, and then executes setpriv itself: the
  program's input and output are the broker's own pipes, and its exit
  status comes back directly (`start_transient_scope` in `src/run/run.c` at
  systemd v252). An earlier `--wait --pipe` transient service failed from
  the broker's service with "Connection reset by peer": SELinux lets
  systemd take no pipe of a service (`mailCopyWire`).
  systemd-run's own `--uid`, which would skip `setgroups`, is not used.
  setpriv (util-linux 2.37) drops to the account's UID and GID with no
  supplementary group, sets no_new_privs, empties the inheritable and
  bounding capability sets, so the program holds no capability, and sets
  the parent-death signal again after the drop cleared it. env (coreutils
  8.32) clears the environment, sets the fixed one below and enters
  public_html as the user, so root never follows a path in the home.
  Nothing on the way expands `$` or `%`: an argument reaches the program as
  the broker sent it. A program's path never holds `=`, which env would take
  for a variable. env exits 125 when it cannot enter the folder, setpriv or
  env 126 or 127 when they cannot run what follows; the broker reports
  those as its own failure, not the program's. A scope does not end when
  its first process does, so after every step (success, failure, time out
  or cancel) the broker runs `systemctl kill --signal=SIGKILL` on the scope
  name, which must match `sifruno-site-<5 digits>-<16 hex>.scope`, with its
  own 15 second limit; that kills a process that called setsid too. When
  nothing was left, systemd has usually unloaded the scope already and
  answers "Unit <name> not loaded.", which counts as done, because systemd
  never unloads a unit whose cgroup still holds a process; any other
  failure fails the step. RuntimeMaxSec stops the scope even if the broker
  is gone. The account-limits proof (section 8,
  `docs/proofs/real-server-2026-11-25/account-limits.txt`) saw a loop that
  called setsid held in the scope and gone after the step; RuntimeMaxSec
  with the broker gone is not proven.
- Its environment is `PATH=/usr/bin:/bin`, `LANG=C.UTF-8`, `USER` and
  `LOGNAME` (the account), `HOME=/var/lib/sifruno-site-home`,
  `WP_CLI_CACHE_DIR=/dev/null` and `WP_CLI_DISABLE_AUTO_CHECK_UPDATE=1`.
  WP-CLI 3.0.1 uses HOME only for its global config
  (`~/.wp-cli/config.yml`), its packages (`~/.wp-cli/packages`, whose
  autoloader it loads) and its cache; the install needs none of them, so
  HOME is an empty root-owned 0755 directory that the broker makes with the
  web operation (and refuses to start that operation if it is not root's
  and empty), and the cache is off (`/dev/null` turns it off without a
  warning in WP-CLI's FileCache).
- Steps: `core download` (en_US), `config create` with database host
  127.0.0.1 (sites run in a namespace container that does not see the
  MariaDB socket), `wp-config.php` set to 0600, `core install` with
  `--skip-email`, then the LiteSpeed Cache plugin (steps `cache plugin` and
  `cache setting`), then `core version` for the result.
- LiteSpeed Cache is how WordPress asks OpenLiteSpeed's cache module to keep
  a page (see Websites). WP-CLI installs version 7.9.6, pinned in code, from
  wordpress.org as the site's user (`plugin install litespeed-cache
  --version=7.9.6`), checks every file against wordpress.org's published
  checksums for that version (`plugin verify-checksums`, which must print
  `Verified 1 of 1 plugins.`, because WP-CLI also answers success when it
  could not fetch the checksums), activates it, and turns its "Cache
  Logged-in Users" off (`litespeed-option set cache-priv false`, the form
  of the plugin's own example in `cli/option.cls.php`), so a signed-in
  visitor's pages are never cached. That command prints the key and the
  value it stored; the step must print `cache-priv:` and `0`. The broker
  itself fetches nothing.
- The checks run under the broker lock; the install does not, so a slow
  download holds no other account. The account is marked busy meanwhile:
  a second install, a suspend, a web change and a delete get 409, because
  the install runs as that user with the site's current PHP, and a user
  with running processes cannot be removed. The install has its own ten-minute limit,
  not the caller's.
- Nothing is journaled: the install changes only the tenant's files, with
  the tenant's rights, and the panel's job log records who asked. A failed
  step answers 422 `install_failed` with the step and the end of its output
  (printable ASCII, the passwords removed, at most 512 bytes). Whatever the
  step left in public_html stays there; installing again over an existing
  WordPress fails at the download step. So the answer also has
  `wordpress_installed`: true when a step after `core install` failed
  (`cache plugin`, `cache setting` or `version`). WordPress then works and
  only the cache plugin is not set up; do not install again, but set up
  LiteSpeed Cache in WordPress (Plugins), or remove the site's files and
  install again.

## WordPress update check

`WordPressUpdates` (`POST /v1/accounts/{id}/wordpress-updates`, input
`expected_revision` only) says which parts of a live site's WordPress have a
newer version on wordpress.org. It changes no file: the commands are fixed in
code and the caller cannot send one.

- The same checks as the install, under the broker lock: the revision, an
  active live site, its folders verified, no install or check running. The
  account is busy meanwhile, and the check has its own three-minute limit.
- Each step runs WP-CLI exactly as the install does (the site's LSPHP CLI,
  the account's user, its slice), with `--skip-plugins --skip-themes`, so
  the tenant's plugin and theme code does not load, and with
  `-d display_errors=stderr`, so a PHP notice cannot land in the output the
  check reads. Stdout and stderr are read apart; stdout is capped at 256 KiB.
- Steps: `core is-installed` (a non-zero status answers 409
  `not_wordpress`), `core version`, then `core check-update
  --fields=version`, `plugin list --update=available
  --fields=name,version,update_version` and the same for themes, each with
  `--format=json`. WP-CLI (2.12.0 and 3.0.1) prints `[]` for an
  empty JSON list, not its "latest version" line.
- WP-CLI loads the tenant's `wp-config.php`, so its output is the tenant's
  to change. Each list must be one JSON array of at most 500 entries with
  nothing around it; an entry whose name is not a wordpress.org folder name
  (`^[a-z0-9][a-z0-9._-]{0,99}$`) or whose versions are not version
  numbers, or with no newer version, is dropped. The panel's client checks
  the answer again.
- A failed step answers 422 `wordpress_check_failed` with the end of its
  error output (as `install_failed`). The answer is `version` and the lists
  `core`, `plugins` and `themes` of `name`, `version` and `update_version`.

## WordPress update

`UpdateWordPress` (`POST /v1/accounts/{id}/wordpress-update`, input
`expected_revision`, `core`, `plugins`, `themes`) updates the parts named in a
live site's WordPress. The panel takes a backup of the website before it asks;
the broker does not.

- The same checks as the install and the check, under the broker lock, and
  the account is busy meanwhile, so an update never runs beside an install, a
  check or another update. Its limit is the install's ten minutes.
- `plugins` and `themes` are lists of wordpress.org folder names
  (`^[a-z0-9][a-z0-9._-]{0,99}$`), at most 100 names together (so the largest
  request fits in the 16 KiB request limit), each name once. A
  name cannot start with a dash, so WP-CLI never reads one as an option, and
  `--all` cannot be sent. An update that names nothing is refused.
- Steps, each run exactly as the check runs WP-CLI (the site's LSPHP CLI, the
  account's user, its slice, `--skip-plugins --skip-themes`): `core
  is-installed` (a non-zero status answers 409 `not_wordpress`), then with
  `core` `core update` and `core update-db`, then `plugin update <names>`,
  `theme update <names>`, and `core version`, whose answer is the result.
  `--include-vcs` lets the two in the middle update a plugin or theme that is
  a Git checkout, as WordPress's own Updates screen does: WP-CLI 3 skips one
  otherwise, and fails when nothing else was named.
- The first step that fails stops the update and answers 422
  `wordpress_update_failed` with the step's name and the end of WP-CLI's error
  stream. The steps before it are done. A step that WP-CLI could not finish
  (stopped at the limit) is reported the same way, by name, because it may be
  half done. Once every part is updated, a version that cannot be read gives
  an empty `version`, not a failure. The client accepts only a known step
  name.
- Nothing is journaled: WP-CLI changes only the tenant's files, with the
  tenant's rights. The `.htaccess` rules are read again afterwards, as after
  the install, because plugins ship their own.

## WordPress copy

Two operations make a website's test copy. The panel makes the copy's account,
website, database and database user first, exactly as for a new website; the
broker then fills them. Neither operation makes an account.

`CheckWordPressCopy` (`POST /v1/accounts/{id}/wordpress-copy/check`, input
`expected_revision`) says whether a live site's WordPress can be copied: its
version, what its files and database take, and the free space a copy needs. It
changes nothing, and has eight minutes.

`CopyWordPress` (`POST /v1/accounts/{id}/wordpress-copy`, input
`expected_revision`, `source`, `source_revision`, `https`, `db_name`,
`db_user`, `db_password`, `reason`) fills the account `{id}` from the account
`source`. It runs the same check again, and has three hours. It runs on the
request and ends when the caller goes away; the panel then removes the account.

- The source is an account ID, never a path. The database is the one its
  `wp-config.php` and its running WordPress both name, and only when it is one
  of that account's own on this server. The target's database and user must
  carry the target's username by the same rule (`accountDatabases`): a name
  that also carries another account's username and `_`, such as `bob_x_data`
  for `bob` while `bob_x` is there, is refused. Its public_html and database
  must be empty, so a copy never writes over anything.
- Both accounts are busy (as for an install); the source only until it has been
  read. Its record, files and database do not change.
- Every step runs as one of the two users. WP-CLI, which loads the website's
  PHP, runs in that website's slice as for the update check. `tar`, `du`, `ls`,
  `mariadb-dump` and `mariadb` are fixed programs that run as the user through
  the backup engine, with 1 GiB of address space at most. Files go through a
  pipe from a `tar` that reads as the source's user to one that writes as the
  copy's: a link stays a link, and a name in the stream is worth no more than
  the copy's own rights.
- The dump uses an export's two temporary MariaDB users, one that may only read
  the source's database and one that may write only the copy's. They and the
  dump's folder are on the backup leftover list before they are made, and the
  backup lock is held until they are gone.
- Left out (`wordPressCopyLeft`): every `wp-config*` at the top, the page and
  object caches with their drop-ins, `wp-content/debug.log`. In every folder
  below (`wordPressCopyLeftBelow`): `wp-config.php` and the old ones an editor
  or a plugin keeps (`wp-config.php*`, `.wp-config.php*`, `wp-config*.bak`,
  `.old`, `.orig`, `.save`), which hold the source's database password; only
  the top one is written for the copy, so a WordPress in a folder below comes
  without its settings. `wp-config-sample.php` stays.
- In this order: the source's closed folders, protected folders and blocked
  addresses are set on the copy, a `wp-config.php` that answers 503 is written,
  then the database, the files, the copy's own `wp-config.php` (still 503, mode
  0600), the addresses, and only when WordPress says that it is the copy the
  503 goes.
- `wp-config.php` (`sitesource.CopyWPConfig`) gets the copy's database, new keys
  and salts, `DISABLE_WP_CRON`, a stop for visits to `wp-cron.php`, and the
  copy's address and home where it names the source's. A value that is computed
  cannot be replaced: refused as `config` before anything is made.
- `search-replace --precise --all-tables-with-prefix` changes each address of
  the source, with and without `www.`, as text, in JSON and inside another
  address, then the home's path. The answer counts them for each name.
- Time: the whole copy has three hours (`WordPressCopyTimeout`), for the files
  of a large website; past it the answer is `too_long`. WP-CLI loads the
  website's must-use plugins and `wp-config.php` even with `--skip-plugins`, so
  each WP-CLI run in the copy, every pass and the last one, has 15 minutes of
  its own (`WordPressCopyRunTimeout`); past it the answer is `slow_run` with
  `addresses` or `finish` as its detail. Each statement of the dump has 10
  minutes (`WordPressCopyDumpStatement`, MariaDB's `max_statement_time`, as
  `--max-statement-time`: mariadb-dump 10.11 has no option for the lock wait
  alone), so a table that the website's code keeps locked ends the dump there,
  as `slow_dump`. An export's dump has no such limit.
- `blog_public` is 0. `mu-plugins/sifruno-test-copy.php` holds what WordPress
  would mail (`pre_wp_mail`) and stops Action Scheduler's own requests. A plugin
  that sends through a service of its own is not held.
- Refused before anything is made (422 `wordpress_copy_failed` with a `reason`
  of `wordPressCopyReasons`, a `detail`, and `need` and `free` for space): no
  WordPress, a network of websites, one that does not start, folders outside
  public_html, a database elsewhere or with views, triggers, routines or events,
  an app in a container, a folder whose password is the old server's, too little
  space on the disk or in the copy's disk limit.

## Putting a test copy live

`PutWordPressLive` (`POST /v1/accounts/{id}/wordpress-live`, input
`expected_revision`, `source`, `source_revision`, `files_only`, `backup`,
`reason`) fills the live website `{id}` from its test copy `source`. It is the
copy above the other way round: the same steps, run by the same two users, over
a website that has content. `CheckWordPressLive` (`.../wordpress-live/check`, the
same input without `backup` and `reason`) looks whether it can and changes
nothing. `UndoWordPressLive` (`.../wordpress-live/undo`, `expected_revision`,
`backup`, `reason`, `seen`) puts the website back. `WordPressLiveState`
(`.../wordpress-live/progress`, `backup`, `keep`) says how far it came with that
backup: nothing changed, `filling`, `live`, `kept` or `undone`; whether visitors
get 503, which it reads from the website's `wp-config.php`; whether its files and
its database are the copy's, or partly (`files`, `database`, and `replaced` for
either); whether a step runs at this moment (`busy`); and when it was first seen
open since it was closed (`seen_open`). A website that is open with a
`wp-config.php` and of which nothing is the copy's is `undone` from that question
on. With `keep` the website stays as it is, a copy that is live or an open one that
stopped halfway: what would put it back is deleted, and nothing undoes it from then
on. One that stopped halfway and is closed at that moment is not kept, also not by
the 30 days below: it would stay closed.

Two rules hold for all of this:

- Nothing that no person asked for touches a website that has been open since it
  was closed. Whoever sees it open first, this question, an undo, an ordinary
  restore or the `.htaccess` watcher, writes `SeenOpen` in the record, and only an
  undo that a person asked for takes it away. An undo says in `seen` how the
  website was when it was decided on, and the broker holds that against the website
  as it is when it acts, and again just before it replaces something
  (`mayUndo`). Without `seen`, the panel's later tries and those after a restart,
  only a closed website goes back that was not open since. With `closed` a person
  saw it closed, and it goes back if it still is. With `open` a person saw it open.
  With `fail` the copy has just gone live and its home page does not answer: that
  is for the first undo of it, and only if the website is closed for that within ten
  minutes of its going live, the unpacking of its backup included. Anything else
  is refused (step `open`).
- The first undo of a live copy, done or refused, makes its record that of an open
  website that stopped halfway, before anything else. So one that fails is not
  tried again without a person, whatever the panel asks and also after a restart of
  the broker, and what puts it back stays for 30 days. `result` stays in the answer
  while the website has the whole copy.
- Nothing closes an open website, and nothing of it is deleted, before what brings
  it back is there: its kept `wp-config.php`, the dump, and its files, unpacked
  from the backup.

Closed is a website whose `wp-config.php` is there and is the one that answers 503
(`websiteDoor`). One without the file counts as open: its owner may have deleted it
to install something else. So when that file goes while it is closed, the panel
leaves the website alone too, says so, and a person puts it back. One that is no
plain text, or a link, is not ours either, so backups and restores take the website
as open; an undo that would have to close it is refused and names the file (step
`config`).

- The broker does not know which website is the copy of which; the panel does,
  and asks only for a pair it made itself and a login that has both. What the
  broker holds itself: two accounts, both active and live, both at the revision
  the caller saw, neither busy, each with a WordPress in its own public_html and
  on its own database.
- `backup` is a snapshot ID. Nothing is changed unless it is one of the live
  account's own, less than 24 hours old (`wordPressLiveBackupAge`), and holds
  the database its WordPress uses.
- A record (`live:` and the account's ID in the backup bucket) with the backup
  is written before the website is closed, and again before the first table and
  before the first file is replaced. Undo works from that record alone: another
  `backup` than the one in it changes nothing and answers `restored: false`.
- The backup lock is taken before the website is closed ("The backup lock"
  below), so a closed website waits for nobody's backup. Waiting for it has an
  hour (`wordPressLiveWait`, then `wait`), with the website open and neither
  account busy. A run of the file manager in either has five seconds to end;
  then the answer is a conflict.
- The way back (`backup/live/<id>/` in the broker's state, root's, 0600) is the
  website's own `wp-config.php`, its `.htaccess`, `.user.ini` and
  `wordfence-waf.php` (`wordPressLiveOwn`) as they are once it is closed, and a
  dump of its database that is made after that. So what changed in them since the
  backup is not lost.
- Between the closing and the dump the last pages have five seconds to end
  (`wordPressLiveSettle`), and then the PHP of the website's user is ended
  (`RestartPHP`), which the web server starts again with the next visitor. How
  long PHP goes on with a `wp-config.php` it has read is a server-wide setting
  (`opcache.revalidate_freq`, two seconds unless an admin changed it, and
  `opcache.validate_timestamps`); a website's `.user.ini` cannot change it, because
  LSPHP does not read that file here. So every order taken before the closing is in
  the dump, and none can come after. PHP is ended again whenever the website
  opens. The same pass ends the user's open terminals, SFTP sessions and cron jobs.
- The way back goes when the copy is kept, when the website is back, and when an
  ordinary restore puts back the website or a part of a copy that is live. A prune
  leaves the backup that a website still goes back to. Every
  backup operation also sweeps (`sweepWordPressLive`): for a deleted account; for
  a live copy that nobody kept in eight hours, which is kept then; and for a
  website that stopped halfway and was first seen open 30 days ago
  (`wordPressLiveOld`). One that is closed keeps its way back.
- In this order: the folders the copy closes with `.htaccess` are closed beside
  the website's own; its own `wp-config.php` gets a few lines that answer 503
  (`sitesource.CloseWPConfig`) and the page cache is emptied; the dump for the way
  back; the database; old files go; the copy's files come; the files that name the website's place
  (`wordPressLiveOwn`) are written with its address and home; the addresses in
  the database; and only when WordPress answers as the live one again its own
  `wp-config.php` comes back, byte for byte.
- So the live website keeps its database's name, user and password, its keys and
  salts, and whether its timed jobs run. Its domain, aliases, certificates,
  protected folders, blocked addresses, PHP version, mail and DNS are in its
  record, which does not change. `home`, `siteurl` and `blog_public` get the
  values they had (`wordPressLiveStateArgs`).
- Database: the same two temporary MariaDB users as for a copy. The one that may
  write only the live database first drops the tables and views it has
  (`dropContentsSQL`), then loads the dump, both in one client that runs as the
  website's user.
- Files: two runs of `find` as the website's user delete what public_html holds.
  They never touch public_html itself, whose inode is recorded, and they stay on
  its filesystem. These stay (`wordPressLiveStay`): every `wp-config*`, the files
  every request goes through to `wp-config.php` until the copy's replace them
  (`wordPressLiveDoor`), `.well-known`, the Wordfence firewall's own data, and
  the cache drop-ins. The copy's mail plugin, its caches and its settings stay
  behind in the tar.
- The merged folder rules count as checked at that moment, so an earlier check of
  the website does not win over them. The `.htaccess` watcher leaves the website
  alone until it is whole again (`liveFilling`), also after a restart. Before each
  look it gives back those that answer visitors by now, whoever opened them
  (`followLiveFilling`).
- `files_only` leaves the database and the uploads folder alone. WordPress itself,
  plugins, themes and every other file of public_html are replaced. Refused when
  the copy's WordPress is older than the live database (`older`), and when the
  uploads folder of either, a folder on the way to it or something in it is a link
  that leads out of it (`place`, with the link as `detail`): what is behind it
  would be deleted or replaced with the rest.
- It ends when the caller goes away. What ends it before the first table or file
  is replaced opens the website again at once. After that it answers 503, never
  half of each.
- Undo puts back only what was replaced, and the website's own `wp-config.php`
  last. Nothing replaced: it only opens the website, without the lock and without
  the backup storage. Else it looks for the kept `wp-config.php` and the dump,
  unpacks the files from `backup` (`websiteBack`: restic unpacks public_html alone),
  closes the website if it is open, puts the files back, then the database, and
  empties the object cache through WP-CLI as well as the page cache. Just before it
  deletes or replaces something, files and database each, it reads
  `wp-config.php` again, because the wait and the unpacking can take hours: a
  website that somebody opened meanwhile is left as it is (step `open`), whoever
  asked. What is not there any more is told, with nothing changed: the backup (step
  `gone`), or what was kept on the server (step `kept`). It goes on when the caller
  goes away, and after a failure it can be asked for again and goes on where it
  stopped.
- Undo on a full disk limit: what the copy brought is deleted before the first file
  comes back, and after all of them are unpacked in the staging folder. A website that is open with the copy's content has to be closed first;
  when the limit refuses even that small file, the copy's files go before it
  (`closeCopied`), and for that moment visitors get an error of the web server. One
  that cannot be closed stays open, and its record says so.
- An ordinary restore (`RestoreAccount`) of a website that answers 503 also deletes
  what the copy brought first, when it restores the files (`clearClosed`). After it
  the broker reads `wp-config.php`: a website that is open again and has its files
  and its database back is `undone`, with `by_restore` `both`; one with only its files
  back, also because its database failed, is open, its database counts as the copy's
  still, and undo can put that back; the undo then answers `by_restore` `files`, or
  `database` for the other way round, because that part is as old as the backup; one
  that is closed still, because that backup was made of it while it was closed, keeps
  its record and its way back.
- No backup is made of a website that answers 503 after this (step `closed`): put
  back, it would close the website again.
- Undo answers from when on something is lost. `files_from` is when the backup was
  begun, when a file was added or changed between it and the closing, or when the
  copy went live. `database_from` is when the copy went live. Neither is there
  when nothing of it is lost.
- Refused before anything changes (422 `wordpress_live_failed`, the reasons of a
  copy and those of `wordPressLiveReasons`; `live` says that the reason is about
  the live website): also a live address that is not one of its website's names,
  another table prefix, a folder its own user may not write in, and too little
  room. Room is looked for on each disk: the copy's files in the homes, its
  database in MariaDB's folder beside the live one's, the live dump in the
  broker's state, and the whole live public_html in the staging folder, where
  going back unpacks it. The live website's disk limit has to hold the copy's files
  beside all that its user has in the home and that stays, such as mail, other
  folders and the uploads of `files_only` (`wordPressLiveFitsPlan`); `need` and
  `free` are the copy's files and the room left for them. A limit that cannot be
  read refuses as well.
- Not held by any of this: a terminal or SFTP session that is opened after the
  closing, a cron job that starts after it, and a second WordPress in the same
  database. What they write while the website is filled can be lost or end in the
  copy's tables. A page that runs longer than those five seconds is cut off.

### The backup lock

`backupMu` lets one backup operation run at a time, and some take hours. Whoever
takes it with another lock does so in one of these orders:

| Who | Before it | While it is held |
| --- | --- | --- |
| Storage set up and opened (`setBackupTarget`, `openBackupTarget`) | nothing; they do not wait and answer a conflict | `backupKeyMu` |
| Backup, drill, prune, server backup, export, the start's clean-up | nothing | `mu`, shortly |
| Restore, one file back, a copy's database, a migration's steps | the account's busy flag (`installing`) | `mu`, shortly |
| Restart of the database | nothing; it does not wait | `mu`, shortly |
| `PutWordPressLive` | nothing | the busy flags of both, `mu`, shortly |
| `UndoWordPressLive` | the account's busy flag | `mu`, shortly |

Nothing waits for `backupMu` while it holds `mu`. A busy flag is never waited
for: whoever finds it taken answers a conflict and gives the lock back, so the
two orders of flag and lock cannot hold each other up.

Backups, drills, prunes, server backups and restores wait a minute for it
(`backupLockWait`) and then answer `backup_failed` with the step `wait`: nothing was
begun, and the caller asks again. `PutWordPressLive` waits an hour, `UndoWordPressLive`
as long as the work it does may take.

After `PutWordPressLive` has changed something the lock stays taken for that
website (`store_backup_lock.go`) until the panel keeps the copy, or the website is
back; an undo that had nothing to put back gives it back at once. So undo, or a
restore of that website, begins at once. It waits ten minutes for the next step (`liveLockKept`); then a copy that is live is kept, and a website
that is closed has to wait in turn like any other. A broker that restarts takes
it again for a website that was being filled. It is given back at once when that
website is deleted, and a start takes it for no website that is gone. Until then every other backup and
restore on the server waits, and a restart of the database is refused: up to three
hours for the filling, and the time going back takes.

## WordPress sign-in

`WordPressLogin` (`POST /v1/accounts/{id}/wordpress-login`, input
`expected_revision`, `secret_sha256` and `user_id`, which may be left out)
makes one sign-in to a live site's wp-admin. The panel makes a random secret
and gives it to the browser; the broker only ever gets its SHA-256. No
WordPress password is read, made or changed, and no plugin is installed.

- It counts as a file operation of the account, so it is refused (409) for a
  suspended website and while an install, an update or a restore runs. The
  account's record does not change. A website whose domain an app in a
  container answers is refused before any of its code runs.
- One WP-CLI run, a script fixed in code (`wordPressLoginScript`), asks
  WordPress for its own address and its administrators, as the account's user,
  with `--skip-plugins --skip-themes`, 45 seconds and 64 KiB of output. It runs
  with the account's own domain as the request's host name (`--exec`), for a
  wp-config.php that builds the address from that; `--url` would also pick the
  site of a multisite, and the main one is meant. What it prints is the site's
  claim: the address must be http or https on the site's own domain or an
  alias, each with or without `www.` (one name to OpenLiteSpeed and to
  `domainTaken`), with no port, path or user, or nothing is made; a name that
  cannot be shown is left out.
- With several administrators and no `user_id` the answer is the list (at most
  100, `more` when there are others) and nothing is made.
- Else the file helper writes `public_html/sifruno-login-<32 hex>.php` as a new
  file: never through a link, never over something that is there. It is
  `wordpress_login.php` with one line of JSON after `__halt_compiler()`: the
  hash, the end (one minute) and the user's ID. The answer is its address.
- The page takes the secret from the part of the link after `#`, which a
  browser sends to no server, and posts it to itself. The first POST, right or
  wrong, empties the file under a lock before anything is checked, so a link
  works once. It then loads WordPress without plugins and theme
  (`WP_INSTALLING`), checks that the user is an administrator, and lets
  WordPress set its own cookies: the secure one when the request is https or
  WordPress wants https for wp-admin, as wp-admin itself decides, so that a
  website with https at a proxy works. What the site's code prints is never sent. A
  used, ended or wrong link gets a plain page that says to press the button
  again.
- `hostbroker-wordpress-login-v1` in the state file holds a record of each file
  before it is written. A sweep at the broker's start and every minute removes
  the file three minutes after it was made, used or not, also from a suspended
  website; until then it is what answers a second use. A link that the site's
  user put at its name is not followed. At most 20 are kept for a website.
- A failure answers 422 `wordpress_login_failed` with a `reason`
  (`wordPressLoginReasons`) and a `detail`; no WordPress answers 409
  `not_wordpress`.

## Apps

`InstallApp` (`POST /v1/accounts/{id}/app`) installs Joomla or Nextcloud into
an account whose site is live and whose public_html is empty. The list is Go
code (`apps.go`): each entry has its version, its address on the project's own
host, its SHA-512 and the limits an archive must keep to. A request names an
entry; no address, path or command comes from it.

Every step runs as the account's user inside its slice, as the WordPress
steps do, and the whole install has 30 minutes. In a work folder in the home:
download with curl (HTTPS only, no redirect), check the SHA-512, unpack into
public_html and refuse anything but files, folders and neighbour links under
the archive's own root, run the app's own command-line installer, remove the
work folder. The admin and database passwords reach the installer
on stdin only.

The file that would let a visitor run the app's setup in a browser
(`installation/index.php`, or Nextcloud's `index.php`) is not in its place until
the installer has finished: Joomla's is never unpacked, and Nextcloud's is
unpacked as `.sifruno-app-entry`, which the web server neither opens nor runs,
and renamed afterwards. Nextcloud's data is in `nextcloud-data` in the
home, outside public_html; `trusted_domains`, `overwrite.cli.url` and cron
background jobs are set with `occ`.

A failure names the step. What it left is in an account made for this job,
which the panel removes.

## An app in a container

`GET` and `POST /v1/accounts/{id}/container`, `POST .../container/change`
(`start`, `stop`, `newest`, `remove`) and `GET .../container/log`. Only with
`hostbroker --containers` is a new app or image taken; an app that is there
runs on without it and can be stopped, started and removed.

**What runs.** Podman, rootless, from three units the broker writes in
`/etc/systemd/system` for the account's number: `sifruno-app-N.service` (the
app), `sifruno-app-N.socket` (the web server's way in) and
`sifruno-app-web-N.service` (carries a request to the app). All processes are
the account's user's, in its slice. There is no user manager and no lingering,
and nothing in the home says what root starts.

- One user number. `/etc/subuid` is hidden from podman, and
  `ignore_chown_errors` lets an image with many owners be unpacked as one, so
  every file counts on the website's quota. An image that needs a second user
  fails to start, and the error says so.
- `--cap-drop=all`, `no-new-privileges`, a read-only image, 64 MiB of `/tmp`,
  and SELinux on with categories no other account has. `/data` is `app-data`
  in the home, the one folder that lasts.
- A network of its own (pasta). `127.0.0.1` in it is the app's, not the
  server's, and no port of the server leads in.

**The web server's way in** is `/run/sifruno-apps/N.sock`, mode 0600, owned by
the user OpenLiteSpeed's workers run as. OpenLiteSpeed looks up the target of
an `.htaccess` `[P]` rule in one list for the whole server, so a website that
knows an app's name there could reach it. The name is therefore 128 random
bits, new with each setup, in the root-only record and web server config.
Treat it as a secret: no answer, log line, error or unit file holds it.

**The image** is a reference to `docker.io`, `ghcr.io` or `quay.io` with a tag
or digest, checked and passed as one argument. The website's user downloads
it, for up to 10 minutes, into `.sifruno-container` in the home, which backups
and exports leave out. The unit names the image's ID, so a restart runs the
same one until **newest**, which leaves a stopped app stopped.

**When the app is up** is told by conmon's PID file, not by `sd_notify`: a
busy systemd loses podman's message and ends an app that runs. The file is in
a folder the website's user can write. systemd takes a number from it only for
a process of the same unit, follows no link to another user's file and does
not wait on a FIFO, so that user can only keep its own app from starting.

**An app that ends** is started again after 5 seconds, 300 times in an hour at
most (about half an hour of ending at once). Then its state is `given_up`
until **start**.

**A change is all or nothing.** The new app gets the domain once something
listens on its port, within 90 seconds. When a step fails, the units, the
record and the web server's config of before come back and the old app runs
again; that has 4 minutes of its own. If it fails too, the answer is
`unfinished`: the next change, or the broker's next start, ends it first.

**A suspend or a delete does not wait for the app's agreement.** It ends a
change that runs, for up to 2 minutes. The app has 10 seconds to end. Another
program of the website can hold it with ptrace: SIGTERM does nothing then, and
after SIGKILL a zombie stays until that program ends. So a stop that takes
over 20 seconds, by whoever, ends everything the website's user runs. If the
units still do not stop, the suspend stands and answers `unavailable`; the
same one again tries again. A delete goes on. A resume starts the app unless a
person had stopped it, and a restore of files stops it while they are copied.

**The record** is `apps/ACCOUNT.json` in the broker's state, with a revision
of its own; an older release does not read it. The variables are in
`apps/ACCOUNT.env-N`, 0600, and reach the app as a systemd credential and
podman's `--env-file`. No answer returns a value.

`scripts/devvm/proof.sh container` runs all this on the dev VM.

## Placeholder page

`InstallPlaceholder` (`POST /v1/accounts/{id}/placeholder`, input
`expected_revision` only) puts a small `index.php` into a live site's
public_html when the folder is empty, so a new PHP site shows that it is
ready and that its PHP runs. The page is fixed in code; the caller cannot
send text or a path.

- It runs the site's own LSPHP CLI as the account's user, exactly as the
  WordPress install runs WP-CLI: `php -n -r <fixed script>` in public_html,
  the page on stdin. Root writes nothing into the home.
- The script writes only into an empty folder (one hidden file is enough
  to leave it alone) and only as a new file (`fopen` mode `x`, which is
  `O_CREAT|O_EXCL` and never follows a link), then sets it to 0644. It
  answers `{"written": true}`, or `false` when the folder held something.
- The same checks as the WordPress install, under the broker lock: the
  revision, an active live site, its folders verified, no install running.
  The account is busy meanwhile, the run has its own one-minute limit, and
  nothing is journaled. A failed run answers 422 `install_failed` with step
  `placeholder` and the end of what PHP printed.

## File manager

`POST /v1/accounts/{id}/files/{op}` works on files in an account's home:
`list`, `read`, `write`, `upload`, `download`, `mkdir`, `rename`, `delete`,
`mode`, `extract`, `compress` and `copy`, `trash`, `trash_list`,
`trash_restore`, `trash_purge` and `trash_empty` (the trash, below), and the
six of Deploy from Git (below). Root never opens a path inside the home for
it.

- Every operation runs `/usr/local/lib/sifruno/bin/sifruno-files`
  (`cmd/sifruno-files`, `internal/sitefiles`), which ships in the release
  beside the broker, as the account's user: the WordPress install's site
  step (`systemd-run` transient scope in `user-<uid>.slice`, the plan's
  task limit, the time left as `RuntimeMaxSec`; setpriv's drop with
  no_new_privs and no capability; killed by name after the run), started in
  the home instead of public_html, with no argument. Before each
  run the broker checks the helper as it checks its other fixed tools: a
  regular root-owned file with one link in root-owned folders no one else
  may write, executable by the site user. It needs the web operation
  (`--web-user`), which makes the empty HOME every site step gets.
- The request is one JSON line on stdin (`op`, `path`, and the operation's
  own fields), followed for a write or upload by exactly its `size` in
  bytes. The answer is one JSON line on stdout, followed for a read or
  download by exactly the file's size in bytes. The helper refuses to run
  as root.
- Paths are relative to the home: at most 1024 bytes and 64 names, each 1
  to 255 bytes of UTF-8; an absolute path, `.`, `..`, an empty name, NUL or
  any other control character is refused. The helper opens each name from
  the home with `O_NOFOLLOW`, so a link is listed as a link (never
  followed), a path through a link is refused (`is_link`), and a delete or
  rename acts on the link itself. A folder delete opens each folder from its
  parent's handle with `O_NOFOLLOW` and removes every name relative to it.
- Bounds: the editor reads and writes UTF-8 text with no NUL byte, at most
  1 MiB; an upload is at most 64 MiB, a download at most 1 GiB, a list at
  most 5000 names. A write or upload goes to a new `O_EXCL` temporary file
  beside the target, is synced and given its mode (a replaced file keeps
  its own; a new one gets 0644), then renamed over the target, or linked to
  a name that must be free for an upload that may not overwrite. A failed
  one leaves the file as it was. A mode change sets the permission bits
  only; setuid, setgid and sticky are refused.
- `extract` unpacks a `.zip`, `.tar`, `.tar.gz` or `.tgz` into a folder of
  the home, `compress` packs a folder or names ticked in one into a new
  `.zip`, and `copy` copies names ticked in one folder into another that is
  there, never over a name in it. Each takes at most 100,000 files and
  folders and 4 GiB. An extract also refuses a file over 1 GiB, an archive
  over 16 MiB unpacked that holds more than 200 times its own size, and a
  name that leaves the folder, before it writes anything. Links and devices
  are left out and counted, never made. Go's standard library reads and
  writes the archives; no other program runs.
- `.lsns` in the home is OpenLiteSpeed's working folder. It can be read, and
  every change in it is refused (`locked`).
- The helper's answer comes from a process with the tenant's rights, which
  the tenant's own processes may trace, so the broker bounds and checks it
  (`sitefiles.ParseAnswer`) before using any of it, and fails a helper that
  sends more or fewer bytes than it promised. The client checks the broker's
  answer again.
- A write's `expected_version` is the file's `version` from the read: 16 hex
  digits from its device, inode, size and modified and change times. A file
  changed since answers `changed`. An empty one makes a new file only, so a
  write never replaces a file it did not read (`exists`).

Checked under the broker lock, then run outside it on the operation's own
limit (two minutes; fifteen for an upload, download, extract, compress, copy
or Git deploy), which does not follow the caller:

- Only this account must have no unfinished operation (503 `recovery`);
  another account's does not stop a file operation, as for backups, because
  the operation touches only this tenant's home with its rights.
- A suspended account's files can be listed, read and downloaded, so an
  operator can look at a suspended site and take its files; changes answer
  409 until it is resumed, so a suspension stays a freeze. Changes also
  answer 409 while a WordPress install or a restore writes into the home.
- Up to four file operations run at once per account (409 beyond); other
  accounts are not counted against it.
- Nothing is journaled, and the account is never marked busy: a suspend or
  delete goes ahead and ends a running helper with the account's other
  processes. What only root controls (user, group, home object, marker) is
  checked again just before the run, so the helper starts only with the UID
  that belongs to this account now; a delete that lands between that check
  and systemd's start is the remaining window.

A refusal of the helper's answers 422 `{"error": "file_failed", "reason":
"<code>"}`, with a code of `internal/sitefiles/protocol.go`, such as
`not_found`, `exists`, `is_link`, `changed`, `too_large`, `permission` or
`quota`; the quota applies because the helper writes as the tenant. An upload
refused before its end is answered at once, and what is still on its way is
read and dropped, so the caller gets the reason and not a closed connection.
Proof on the dev VM: `proof.sh files`
([run](../../docs/proofs/files-vm/transcript.txt)); the reads, writes, uploads
and folders also ran on a rented server
(`docs/proofs/real-server-2026-11-25/files.txt`).

### The trash

`trash` moves one file or folder into `.sifruno-trash/<time>-<random>/data`
in the home (0700, the account's user), after writing where it was to
`info.json` beside it. It is one rename that never replaces a name, so a
move that fails (`quota`, `no_space`, `unsupported`, `permission`,
`trash_full`, `trash_blocked`) leaves the file where it was. `trash_restore`
renames it back, making missing parent folders, and never over a name.
`trash_purge` and `trash_empty` delete for good. `delete` is unchanged.

The folder is the tenant's to write, so all of it is untrusted: the record is
read with a size bound, as a regular file, and its path checked like any
other; whatever is not an item is counted and left for `trash_empty`. At most
1,000 items go in, a list reads at most 20,000 names, and each removal has a
bound on entries and time (what is left is reported, or finished by a later
run). Items older than 30 days, by the time in their name, are removed by
`list`, `delete`, `trash` and `trash_list` when the broker sets `sweep`,
which it does only for an active account with nothing being installed or
restored. There is no timer. Backups hold the trash; the cPanel-format export
leaves it out.

### Deploy from Git

`git_status`, `git_connect`, `git_deploy` and `git_disconnect` are file
operations too (`POST /v1/accounts/{id}/files/{op}`), with the same helper,
user, slice, checks and limits as the others. Root runs no git and no ssh,
and reads nothing that a repository holds. Proof on the dev VM:
`proof.sh git-deploy` ([run](../../docs/proofs/git-deploy-vm/transcript.txt)).

![A person's Deploy now, or the panel every five minutes, has the file helper ask the Git server for the branch's newest commit, as the website's own user. The same commit again changes nothing. A new one goes into the website's folder, unless a file there did not come from Git or was edited since: then nothing is changed until a person keeps those files or replaces them.](../../docs/diagrams/git-deploy.svg)

- `git_connect` takes the repository's address, the branch, the folder of the
  repository to deploy and the folder it goes into. An address is
  `https://host/path`, `ssh://user@host/path` or `user@host:path`, of plain
  characters, and never holds a password or a token. The first connect makes
  an Ed25519 key pair for the website; the private key stays in the home.
- Everything it keeps is in `.sifruno-git` in the home (0700, the site
  user's): the settings, the key, the Git server's host key and a bare
  repository. It is never in the folder the website serves, and it is in the
  website's backups and moves like its other files, the private key included.
- `git_deploy` runs `/usr/bin/git` and `/usr/bin/ssh` with a fixed
  environment, `https` and `ssh` as the only protocols, no hooks, no
  credential helper and no prompt. It fetches the branch's newest commit
  alone, then compares the folder with it. A file that is there and did not
  come from Git (`taken`), or that came from Git and was changed since
  (`edited`), stops it with nothing changed, `placed` false and a `question`:
  the sha256 of the commit, the folder and the names of all those files.
  Sending it back as `replace` replaces exactly those. With another commit, or
  other files in the way by then, the deploy stops again with a new question.
  The counts are in the answer either way.
- With `unless` set to a commit, `git_deploy` does nothing while that is the
  branch's newest one, and answers `same`. The panel's automatic deploys
  (`internal/gitauto`) send it every five minutes. `unless` and `replace` do
  not go together: a deploy that no person asked for replaces nothing.
- GitHub, GitLab and Bitbucket must show the host key written in the helper;
  another one stops the deploy (`git_pinned_key`), and only a newer version
  of the helper can change that. Any other server's key is kept at the first
  deploy, and a server that shows another one later stops the deploy
  (`git_host_key`) until Git is disconnected and connected again, which also
  makes a new key for the website.
- A path that Git would write into its own folder with, or outside the
  folder (`.git`, `..`, `git~1`), is refused by name before anything changes
  (`git_bad_name`).
- The fetch is watched: it ends when it would leave the disk less room than
  other file operations leave, or brings more than an archive may hold.
  What it wrote is removed.
- Submodules and Git LFS files are not fetched; the answer counts the one and
  marks the other. Nothing is built: no hook, Composer or npm runs.
- Only one Git operation runs at a time in a home (`git_busy`). A deploy
  has ten minutes to fetch and compare, then three to put files in place, so
  it ends within the fifteen of a transfer. One that is ended while it puts
  files in place leaves a mix of both versions (`git_half`). It noted which
  commit it was placing, so the next one knows those files as Git's and
  finishes the work, also when the branch went on or back meanwhile, and
  removes those that its own commit does not have. The file that was being
  written is only the beginning of what the commit has, as one is that the
  owner cut short: an automatic deploy asks about it, and one by hand does
  when there are several.
- `git_pulls` and `git_pack` are for previews of pull requests
  (`internal/gitpreviews`), and change nothing of the website's. `git_pulls`
  asks the Git server for its branches and its pull requests
  (`git ls-remote`: `refs/heads/*`, `refs/pull/N/head` and
  `refs/merge-requests/N/head`) and answers with the pull requests whose commit
  is the newest of a branch there, at most 200, each with up to 16 branches at
  that commit. A fork's commit is on no such branch. The website's own branch,
  and one at the same commit, are left out. A list without the website's own
  branch is refused (`git_own_branch`), and so is one over 40 MiB
  (`git_too_many_refs`).
- `git_pack` fetches one branch by its name, `refs/heads/NAME` and nothing else,
  and leaves its files as `.sifruno-git/preview.zip`, at most 512 MiB of files
  and 64 MiB packed. It fetches into a repository of its own that borrows the
  website's (`.sifruno-git/preview.git`), so only the difference to the last
  deploy arrives, at most 512 MiB, and deletes that repository when the archive
  is made. The panel downloads it, puts it into the preview's account
  with the operations for files above, and deletes it. So the key that opens the
  repository never leaves the website, and there is no operation that puts one
  account's files into another's. Needs a helper of the same release.

![The website's own user reads the pull requests of its repository. For a new one the panel has a hosting account made, sets a password, then adds the files, and asks for a certificate. New commits update the files. When the pull request is closed, the account and its files are taken away.](../../docs/diagrams/git-previews.svg)

A preview's account is made with the operations any website's is made with:
create, plan, web, a password for the whole website (`/`, under Protected
folders), files, and delete. The password is there before the first file. A
preview has the website's PHP version and limits, 1 GiB of disk and no
database; there are at most 3 for a website and 10 on a server. It is taken
away when its pull request or branch is gone in two looks in a row, after 14
days without a commit, and with the website.

## Terminal

`OpenTerminal` (`POST /v1/accounts/{id}/terminal`, input `columns` and
`rows`, `Upgrade: sifruno-terminal`) opens a shell as a live website's own
user, in its `public_html`. The caller chooses the account and the size,
nothing else: there is no way to ask for another program, user or folder.
Once the shell has started the broker answers 101 and the connection carries
frames (`internal/termwire`: a kind, a length, at most 32 KiB): what is typed,
a new size and "resume" from the panel; what is shown, "dropped" and one
reason for the end from the broker. A refusal comes before that, as on every
other route.

- It is started as a site step is (`terminalRunArgs`): `systemd-run`, a
  transient scope in `user-<uid>.slice` with the plan's task limit, setpriv's
  drop with no_new_privs and no capability, then `env -i` and
  `/usr/bin/bash`. The website's limits count for all that runs in it. It has
  less than a cron job of the website has: with no_new_privs a setuid program
  gives it nothing, so `sudo` and also `crontab` do not work.
- The scope is `sifruno-terminal-<uid>-<random>.scope`, and
  `RuntimeMaxSec` ends it a minute after the eight hours the broker gives it.
- bash gets a pseudo-terminal from `/dev/ptmx` as its controlling terminal in
  a session of its own. The terminal belongs to the website's user, mode
  0600, as sshd leaves it. bash has it as its three standard files and no
  other file of the broker's.
- The whole environment is fixed: `HOME` is the website's, as in a cron job;
  `PATH` is the website's PHP, then `/usr/local/bin:/usr/bin:/bin`; `wp` is a
  bash function that runs the server's WP-CLI, with no `memory_limit` of
  PHP's own: the website's slice bounds it. A cron job has only
  `/usr/bin:/bin`, where a server with OpenLiteSpeed has no `php` at all. The
  umask is the broker's, 022, as a cron job has.
- Nothing typed is kept. `HISTFILE` is empty and the MariaDB client and `less`
  keep no history either: those files would be in the website's backups and
  exports. The limit for a memory image (`RLIMIT_CORE`) is 0. Nothing typed or
  shown reaches a log, an error or the journal. A person who sets `HISTFILE`
  in `~/.bashrc` gets a history again.
- **The website's own programs can read a terminal of the same website.**
  They run as the same user: they can open its `/dev/pts` file, trace bash
  with ptrace where `kernel.yama.ptrace_scope` is 0, and write the
  `~/.bashrc` it starts with. A terminal that belonged to root would close the
  first of these and not the others, and would break programs that open it by
  name. So the page says that no server password belongs in it.

Checked under the broker lock, which is then given back for as long as the
terminal is open:

- The account is active, has a live website and no unfinished operation, and
  no WordPress install or restore writes into its home; user, group, home and
  marker are checked as for a file operation. At most two terminals are open
  for one website and six on the server (409 `terminal_limit`).
- The terminal's place is taken before the lock is given back. A suspend or
  delete that comes while the shell is still starting finds it and ends it.

It ends when the shell ends, when the connection to the panel does, after
eight hours, with a suspend or delete of the website, and when the broker
stops. The broker hangs up, waits half a second, kills the shell and then
everything left in the scope, a `nohup` job too. A suspend and a delete wait
at most ten seconds for that and then go on: they end the user's processes
themselves. A broker that was killed ends what its terminals left when it
starts again.

Once the shell has ended, nothing more is typed into the terminal, and the
last of what was printed has three seconds in all to go out. Another program
of the website, in no scope of the terminal, may still have its `/dev/pts`
file open: it would read what is typed after `exit`, and could keep the
terminal open for ever.

One frame each way is all the broker holds. While the panel takes nothing,
the shell waits to print more. When a program takes nothing of what is typed
for five seconds, the broker throws away the rest and what the program had
not read, and sends "dropped". From then on it throws away what is typed
until "resume" comes: until then it is the rest of the same paste, which would
go on in the middle of a line and run. The program itself goes on, and since
the terminal is empty again, Ctrl+C reaches it. One case nobody is told of:
while a command runs, Linux keeps 4,095 bytes of a line and cuts the rest of
it, in every terminal.

## Backups

Website backups go to a storage server over SSH with restic 0.20.0: over SFTP,
or to rclone on storage that this server can only add to (`append_only`, below).
The installer puts restic at `/usr/local/lib/sifruno/restic` (root, 0755). The broker
checks the binary's sha256 against the pin in `backup.go` before every run.
Each operation is fixed and typed; nothing goes through a shell.

| Route | Operation |
| --- | --- |
| `GET /v1/backup` | The broker's public key, whether restic is ready, the target, whether the admin confirmed saving the password (`password_saved`). The first call makes the key pair and the repository password. |
| `POST /v1/backup/target` | `host`, `port`, `user`, `path`, `known_hosts`, `append_only`, `reason`. Opens the repository there with the broker's password, or makes one. |
| `POST /v1/backup/lock-check` | `reason`. Asks an append-only target again for what it must refuse, and answers the status with the `lock` it found. |
| `POST /v1/backup/open` | The target's fields, `password`, `replace`, `reason`. Opens a repository made with another password: this server's before it was rebuilt. |
| `POST /v1/backup/password` | `reason`. The repository password, only while a target is set and the password is not confirmed saved (409 after). |
| `POST /v1/backup/password-saved` | `reason`. Records that the admin saved the password. |
| `POST /v1/accounts/{id}/backup` | `databases`, `reason`. The account's home and the named databases, as one snapshot. |
| `GET /v1/accounts/{id}/backups` | The account's snapshots, newest first. |
| `POST /v1/accounts/{id}/restore` | `expected_revision`, `snapshot`, `files`, `databases`, `reason`. |
| `POST /v1/accounts/{id}/drill` | `reason`. A restore drill of the latest snapshot. |
| `GET /v1/backup/old-websites` | The backups in the storage of websites whose account is not on this server. |
| `POST /v1/accounts/{id}/restore-old` | `expected_revision`, `account_id`, `snapshot`, `databases` (`from`, `to`), `reason`. One of those, into this account. |
| `POST /v1/backup/prune` | `reason`. Keeps every snapshot of the last 7 days, 7 daily and 4 weekly, per site and of each server's own copies, and the one that a website still goes back to after a test copy. Refused (`locked`) on an append-only target. |
| `POST /v1/backup/server` | `reason`. A copy of the panel's and the broker's own state. |

One backup operation runs at a time, outside the broker lock, so a long
backup holds no other account; another account's unfinished operation does
not stop a backup, list or drill, only the account's own does. The status
never waits for a running operation, and a target change during one is
refused (409) rather than queued.

A failed step answers 422 `backup_failed` with the step (`target`,
`in_use`, `connect`, `password`, `repository`, `database`, `space`, `dump`,
`state`, `backup`, `snapshot`, `restore`, `copy`, `import`, `objects`, `config`, `compare`,
`check`, `prune`, and for an append-only target `locked`, `not_locked`, `plain`) and the end of its output (printable ASCII, secrets removed, at most 512 bytes).

Secrets stay with the broker, in `<state>/backup/` (root, 0700):

- `ssh_key`: an ed25519 key made in Go (0600). The panel shows its public
  half for the admin to install on the storage server.
- `password`: the repository password, 32 random bytes (0600). restic reads
  it through `RESTIC_PASSWORD_FILE`; it is never an argument. It is shown
  in two steps, so a lost answer does not lose it: every target change
  answers it, and `POST /v1/backup/password` reads it again, until the admin
  confirms with `POST /v1/backup/password-saved`. From then on no answer
  carries it. The file stays root 0600 throughout; the confirmation is the
  stored target's `password_shown` flag, which a broker before this step
  set when it showed the password once.
- `known_hosts`: the storage server's keys, from the admin (ssh-keyscan
  output), under the fixed alias `sifruno-backup-target`. There is no trust
  on first use. A new target is tried with `known_hosts.next` and replaces
  the old file only when its repository opens; a refused target changes
  nothing. A path holding a repository this password does not open is
  refused (`password`).

`POST /v1/backup/open` takes a saved password back. It has the form the
broker makes (43 characters of base64url), waits as `password.next` (0600)
and is tried with one read-only run, `restic cat config --no-lock`: it never
makes a repository. Only when it opens do it and the host keys take the
place of the broker's, and it counts as saved; no answer, error or argument
carries it. When backup storage is already set up with another password, it
is refused (`in_use`) unless `replace` is set, and always while nobody has
confirmed saving the password in use, since the broker keeps no copy of it.
A broker stopped while it tried one removes it at its next start.

restic reaches the server with `-o sftp.command=`: restic splits that string
and starts `/usr/bin/ssh` directly with `-F /dev/null`, `BatchMode`,
`StrictHostKeyChecking=yes`, only the broker's key and known_hosts, no agent,
no password prompt and no forwarding. Every word is checked to hold no space,
quote or backslash, so the split gives back exactly that argument list.

![The Panel helper sends encrypted backups with an SSH key that starts only rclone on the storage server. rclone adds new files and refuses to delete or change one. A nightly check tries that and says Locked, or Not locked when it was not refused. Old backups are removed on the storage server itself.](../../docs/diagrams/add-only-backups.svg)

An append-only target (`append_only`, `backup_lock.go`) is one where this
server can add backups and not delete them. The same ssh command goes to
restic as `-o rclone.program=`, without the SFTP service; the key's own line
on the storage server (`restrict,command="/usr/bin/rclone serve restic
--stdio --append-only <path>"`) starts rclone, which answers restic's REST
protocol over the ssh connection. The broker never asks rclone for
`--append-only` itself: the limit must come from the other side, and the
check must be able to see that it is missing.

rclone lets the key add a file under any name in the folder, so the folder
may be no home, hold none, and be none that the system or a web server reads.
`addOnlyFolder` refuses such a folder by its name, and root as its user, before
anything is asked (`not_locked`, with `folder:` or `root:`); a stored target
that has one is `not_locked` whatever the last check said. The panel's form
decides the same (`checkAddOnlyFolder`), from one table of names,
`testdata/add-only-folders.json`.

The check, at set-up and on `POST /v1/backup/lock-check`, asks with the same
key for SFTP and for a command of its own, and both must be answered by
rclone. Then, over the same protocol restic speaks, it looks with `HEAD` for the
user's sign-in files at the top of the folder and where a parent of homes has
them (`home`; nothing was written by then), writes a file of its
own (`sifruno-lock-check/file`), and tries to delete it, to write over it,
and to delete made-up names under `snapshots`, `data`, `index` and `keys`.
It never names a real file of the repository. All refused is `locked`; one
that was not is `not_locked`; a failure, a timeout or any other answer is
`unknown`, and so is an answer older than 72 hours. A target that is
`not_locked` is refused at set-up; one that is `unknown` after its
repository opened is saved. `not_locked_at` is the last time it was
`not_locked`, kept until a check finds it `locked`. A new target is saved as
soon as it has opened, since its host keys are in place then; how much it
holds is read after. The check does not wait for a running backup.
It also runs `restic unlock` (append-only storage lets locks go) and reads
the number, age and size of the backups, which nothing on this server makes
smaller. A backup that meets a dead lock (restic's exit status 11) unlocks
and tries once more, on such a target only.

Backup: the databases must carry the account's `<username>_` prefix, pass
dbhost's identifier rule and not fall inside another account's prefix. Each
is checked as root first: a database that does not exist is refused
(`database`). `mariadb-dump --no-defaults --single-transaction
--skip-triggers --hex-blob` dumps each one's tables and rows as root over
the socket into `<state>/backup/dump/<id>/<database>.sql` (folder 0700);
its views, triggers, stored routines and events go into
`<database>.objects.sql` beside it (see below). restic backs up the home
(`--one-file-system`) and that folder as one snapshot tagged with the
account, the website's address and its databases, and the dumps are
removed. A backup changes no account and holds no lock on it.

Views, triggers, stored routines and events (`backup_objects.go`) run with
the rights of the MariaDB user their `DEFINER` names, so a dump that named
another user would give a tenant's code that user's rights. The backup
therefore takes the `DEFINER` out, and a restore makes each object signed in
as the account's own database user, so MariaDB records that user:

- The broker reads each definition with `SHOW CREATE` and writes the file
  itself. `mariadb-dump` 10.11 never returns from a trigger or event whose
  text holds `;;` (MDEV-27571), and writes ones it cannot load again when
  they hold a comment (MDEV-30295) or when a routine ends in one
  (MDEV-36183), and a tenant writes that text. Every name and definition is
  a hexadecimal literal in `EXECUTE IMMEDIATE`, so MariaDB reads it as
  exactly one statement and no client reads the text. Each keeps its SQL
  mode, character set, collation and, for an event, time zone; views come
  after the functions and views they read.
- Refused (`database`), with the object's name: an Oracle-mode package; a
  view that no longer works, because what it reads is gone (it could not be
  made again); a form MariaDB is not known to print; more than 1000 objects
  or 16 MiB of definitions in one database.
- The restore picks the database user before it changes anything: one of
  the account's own at localhost, with the privileges the kinds in the file
  need on that database, that signs in with a `mysql_native_password`
  password only, is not locked and has no right on the whole server. With no
  such user it is refused (`objects`). An object whose old `DEFINER` was
  another user runs as this one afterwards, with the website's rights.
- After every database's tables are in, `ALTER USER` gives that user a
  second, random password beside its own, whose hash is listed with the
  restore's leftovers first. The client runs as the site user with it, the
  same way as step 5 below, and the password is taken away as soon as the
  client ends. The user's own password works throughout; if the panel
  changes it in that moment, the new one stays. The broker's root sign-in
  makes none of these objects and gives nobody `SET USER` or `SUPER`:
  MariaDB answers 1227 to a statement that still names another `DEFINER`.
- The file refuses an administrator (`SIGNAL`): loaded by hand as root,
  every object in it would run as root. Load it as the website's database
  user, after the `.sql` file.
- `event_scheduler` is off by default. Events come back as they were,
  enabled or not, and run once an administrator turns the scheduler on. The
  broker never does.
- While MariaDB writes a binary log and `log_bin_trust_function_creators`
  is off, only an administrator may make triggers and functions. A restore
  that needs them is then refused (`objects`) before it changes anything;
  the setting is the administrator's to change, because it is about what
  replicas may rely on.
- An event keeps the time zone it was made in. MariaDB knows a zone by name
  only once its time zone tables are filled (`mariadb-tzinfo-to-sql`), which
  a new server's are not, so a restore asks MariaDB first and is refused
  (`objects`) with the event, the zone and the command to run.

`SIFRUNO_TEST_MARIADB_SOCKET=<socket> go test ./internal/hostaccounts -run
Object` runs the round trip against a throwaway MariaDB that lets root in
without a password.

Restore (the account must be active or suspended, at its revision, and is
busy meanwhile, so a delete, suspend, web change or install gets 409):

1. The snapshot must be the account's own (host, tag and paths), holding
   each database asked for, and each database must still exist. The broker
   checks names only by prefix and cannot see dbhost's registry, so it
   never makes a database: one that is gone is refused (`database`). The
   panel sends only databases its registry records for the site.
2. The snapshot must fit on the staging disk (see Disk space). restic
   restores, as root, into a fresh staging folder
   `/var/lib/sifruno-restore/<op>` (0700), with `--sparse`, so a tenant's
   sparse file stays sparse, and without the files' SELinux
   labels (`--exclude-xattr security.selinux`): the copy gives the home's
   files the home's. The folder is outside every home and
   outside the 0700 state, so the site user can be let in: the broker makes
   `/var/lib/sifruno-restore` root 0711 with `mkdirat`.
3. restic gives the staged files the owner they had, the site's user.
   While the staging folder is still root-only, every entry of the staged
   home goes to root and the site's private group, readable by that group
   (folders g+rx, files g+r, no setuid or setgid bit; links are changed
   with lchown only and followed nowhere). Staged files owned by the site's
   user would count against its XFS quota wherever the staging folder
   shares the homes filesystem, and the user's own copy would then need
   twice the site's size (Jev 2026-11-24: root and the private group, 0.98,
   over an ACL on each entry or a raised quota). For the length of restic's
   run the staged files still count against the user, so a site close to
   its quota can briefly hit it. The staged home gets mode 0750 and the
   staging folder becomes root:<site group> 0750: only the site user may
   enter it. Each entry that lacked a bit added here is listed, by its path
   relative to the staged home, in a root 0600 manifest per change
   (`modes-g-r`, `modes-g-rx`, `modes-g-x`, NUL-separated) in the staging
   folder; the staged home and public_html are not listed, the broker sets
   their mode.
4. `cp -R -P --preserve=mode,timestamps,links --remove-destination -T` runs
   as the site user (its UID and GID, no supplementary groups, a clean
   environment) and copies the staged home over the home. Files added since
   the backup stay. Then `xargs -0 -r -- chmod <change> --` runs as the site
   user in its home with each manifest on stdin and takes back exactly the
   bits step 3 added, so a 0600 wp-config.php comes back 0600 and a 0700
   folder 0700. chmod follows a link it is given, but as the site user it
   reaches only what that user may change anyway. Root writes nothing into
   a path the tenant controls; a tenant's own files can harm only that
   tenant.
5. For each database: root makes a temporary user
   `sifruno_rst_<16 hex>` granted only `SELECT, INSERT, UPDATE, DELETE,
   CREATE, DROP, ALTER, INDEX, LOCK TABLES, REFERENCES` on exactly that
   database (escaped as dbhost escapes grants), with at most 5 connections
   at once. The statements reach MariaDB on stdin. Its option file is root:<site group> 0440 in the staging
   folder. `mariadb --defaults-file=... --binary-mode --one-database` runs
   as the site user with the dump on stdin; `--binary-mode` turns off the
   client's own commands, such as `\!`. Without SUPER, SET USER, TRIGGER or
   routine privileges, nothing in a dump can name another `DEFINER`. The
   user is dropped afterwards, also when the load fails.
6. For each database whose backup has an objects file, its views, triggers,
   stored routines and events are made as the account's own database user,
   as described above. Each replaces the one of the same name; one added
   since the backup stays.

One file or folder (`backup_files.go`, `store_backup_files.go`):
`POST /v1/accounts/{id}/backup-files` lists a folder of the account's own
snapshot, and `POST /v1/accounts/{id}/restore-file` restores one name of it
through steps 1 to 4 for that name alone. public_html and the home come back
with a whole restore only.

- A listing runs restic twice as root. Three run at once on the server, one
  for each account; the next waits up to 10 seconds for its turn and is then
  refused (429 `backup_list_busy`). It ends with the request: when the reader
  leaves, restic is killed. It takes no lock in the storage, as the list of
  backups does not, so a killed one leaves none there.
- The site's own file helper, as the site user, first looks at the folder it
  goes into. A name in the way is refused before the website changes.
- Where it was, it is copied over what is there, file by file. A copy that
  stops part way, when the disk is full, leaves the file it was at
  incomplete. The panel made a backup of the website just before.
- As a copy, it goes in under `.sifruno-<the restore's ID>.tmp`, which the
  helper makes first, and gets its name when it is whole, by a rename that
  never replaces a name (`RENAME_NOREPLACE`). When it stops part way or the
  name was taken meanwhile, that hidden name alone is removed. If it cannot
  be removed, the answer names it. A broker stopped in the middle leaves it too; the file
  manager lists it, and delete removes it.

Backups of websites that are not here (`backup_old.go`): a rebuilt server
opens its old storage with the saved password, and the websites get new
accounts, so the account's own list stays empty for them.
`GET /v1/backup/old-websites` lists every snapshot in the storage in the
form a backup has, by the account it was made of, with the user name and
the address on the newest one that has it (`site-<domain>`; backups made
before that tag have the user name only). A website deleted here is listed
too, one whose account is on this server never. The list names other
people's websites, so the panel shows it to an admin only.

`POST /v1/accounts/{id}/restore-old` restores one of them into the account,
in the steps above, with these differences:

- The snapshot must be of the account the request names, and that account
  must not be on this server (409): one website's backup cannot be put into
  another while both are here. Its paths in the snapshot are the ones to
  restore from. The files always come back, with the databases named, each
  into the one here it is given (`from`, `to`), which must exist and be this
  account's.
- MariaDB keeps a trigger, routine or event as it was typed, and prints the
  database before a function a view calls when it was typed there. Where the
  database here has another name, its old name is changed to the new one in
  those definitions (`renameDatabases`), before anything of the website
  changes. Only the old name with a dot after it, outside strings and
  comments, is changed. If it stands anywhere else, as a table, a column or
  an alias, or the text is in a character set whose letters can hold a
  backquote, that object is left out and the rest is made; the restore then
  ends as failed (`objects`) with its name, for a person to make it by hand.
  A name inside a string, such as a statement a procedure prepares, stays.
- While the staging folder is still root's alone, the broker reads
  `wp-config.php` in public_html, or else the one above it, as a move from
  another server does, without running it. When it names one of the restored
  databases, its `DB_NAME` and `DB_USER` are changed to the ones here. The
  user is the account's own with every privilege on that database, the one
  of the same name first; without one the restore is refused (`database`)
  before the website changes.
- Once the files are copied and the databases' restore has ended, whether it
  worked or not, that user gets the password the file holds: a website
  without its triggers works, one that cannot sign in does not. It is set by
  its `mysql_native_password` hash and only while its present one is
  unchanged (else `config`). The password is in no argument, answer or
  statement. The answer's `config` says what was found: `wordpress`, `none`,
  or `unread` for a file that builds its settings from code or names a
  database that was not restored. In that case the website's own
  configuration must be edited by hand.

`SIFRUNO_TEST_RESTIC=<restic> SIFRUNO_TEST_MARIADB_SOCKET=<socket> go test
./internal/hostaccounts -run TestAnotherServer` runs this from one server's
backup to another's restore, with both programs.

Server copies (`backup_server.go`): `POST /v1/backup/server` puts the
panel's and the broker's own state into the same repository, for the day the
server is lost. One snapshot, tagged `server-state`, of one folder:

- `panel-state.tar`: the panel packs its own state into
  `/var/lib/sifpanel/state/server-copy.tar` first (internal/panelstate) and
  removes it afterwards. The broker reads that one file and no other of the
  panel's: a regular file of the panel user's, with one name, through no
  link, 1 GiB at most, or it is refused (`state`). Root never walks or
  unpacks anything the panel's user can change.
- `broker/`: `hostaccounts.db` as one read transaction writes it while the
  broker runs (`Tx.WriteTo`, under the broker lock, to local disk), and the
  marker files.
- `accounts.json`: each website's user name, address, plan, limits, PHP
  version, other addresses, redirects, protected folders with their users'
  names, blocked addresses, SFTP keys and scheduled jobs, for a person to
  read.
- `install-options`: the installer's, when it saved any.

The folder, `<state>/backup/server/<id>` (root, 0700), is made for the copy,
needs its size free beyond the margin, and is removed afterwards or at the
next start. `<id>` is the start of the SHA-256 of the server's own SSH key,
so the retention rule counts each server's copies by themselves, and a
rebuilt server never pushes the lost one's out. The repository password and
the SSH key are not in it: the password is what opens the copy, so the admin
keeps it somewhere else.

The folder holds only what the broker put there, so restic's own count of the
files and bytes it stored must equal it: a copy that lacks a file has failed,
because nobody looks into one before the day it is needed.

A copy comes back by hand, with both services stopped (docs/installation.md,
"Rebuild on a new server"). `hostbroker --list-server-copies --state DIR`
lists the copies in the storage that state folder is set up with and which
server made each; `hostbroker --fetch-server-copy ID --to DIR --state DIR`
restores one, with `--verify`, into a folder it makes itself below folders
only root can change, and puts nothing into place. It refuses while a broker
runs. The broker's own state in a copy does not fit a new server: each
account records the device and inode of its home, its public_html and its
marker file (`--check-state` names them).

`SIFRUNO_TEST_RESTIC=<restic> go test ./internal/hostaccounts -run
TestAnotherServersCopy` runs this from one server to another with restic.

Nothing is written to the accounts' journal: a nightly backup would take two
rows a night, and soon the last rows compaction keeps would hold nothing but
backups. A backup and a drill
change no account; a restore changes only the tenant's own files and
databases with the tenant's rights, as a WordPress install does, and the
panel's job log records who asked. What a restore or drill leaves as root,
its staging folder, its temporary users and the hash of the temporary
password on the account's own, is listed in the broker's database before it
is made and removed afterwards. What an interrupted one
left, such as a staging folder whose option file holds the temporary
user's password, is removed when the broker starts, before its socket
accepts requests (at most 30 seconds). If that fails, for instance because
MariaDB is not running yet, the broker says so on stderr and starts
anyway, and the next backup operation tries again before it runs.

Disk space. The dumps, the staging folders and restic's cache sit on the
server's own disk, usually the filesystem that also holds the broker's
state and MariaDB. Every write leaves a margin free: 5% of the filesystem
(XFS reserves nothing for root) and never less than 2 GiB. Free space is
statfs's `f_bavail`, so ext4's root reserve is not counted.

- Before a restore or drill stages anything, `restic stats --mode
  restore-size` gives the whole snapshot's size; with one block more per
  entry it must fit in the staging filesystem's free space less the margin,
  or the operation is refused (`space`). restic counts a sparse file at its
  full length, so a site holding a huge sparse file may be refused a
  restore that `--sparse` would have fitted; the disk never fills.
- Each database dump may use the free space beyond the margin, measured
  before it starts, and at most 32 GiB. The dump goes through a counting
  writer that fails past that, so `mariadb-dump` gets a broken pipe and
  stops; the dumps are removed and nothing is backed up (`space`, or `dump`
  at 32 GiB). restic backup starts only with room beyond the margin.
- restic's cache is `<state>/backup/cache` and its temporary folder
  `<state>/backup/tmp`. The cache holds the repository's index and folder
  data for every site, so it grows with the repository and restic does not
  bound it; the drill's `restic check` makes a second, temporary cache
  inside it and removes it afterwards. A backup or prune keeps a few packs
  (restic's default pack size is 16 MiB) in the temporary folder while
  they upload. Both are covered by the margin, and a backup does not start
  without it.

Drill: the latest snapshot is restored with `--verify` into a root-only
staging folder (never opened to the site user), every file, folder and link
`restic ls` lists is compared by kind, size and link target, and
`restic check --read-data-subset=n/8` reads the week's eighth of the
repository's data, so all of it is read every eight weeks. A drill that
cannot run, or finds a difference, answers `passed: false` with the step.

Limits for now:

- Storage over SSH only, SFTP or append-only with rclone; S3 later.
- A database with an Oracle-mode package, or with a view that no longer
  works, is not backed up.
- A trigger, view, routine or event is made in the database's own default
  character set and collation; one made before that default was changed may
  read its undeclared local variables differently.
- A cPanel export and a move from another server still refuse a database
  with views, triggers, routines or events.
- A restore does not remove files, tables, views, routines or events added
  since the backup.
- `restic forget` counts from a site's newest snapshot, so it keeps the
  last 7 days, 7 daily and 4 weekly of a deleted site, or of one from
  another server, until they are removed by hand.
- The server copy goes to the same storage as the websites' backups, so
  whoever can delete there deletes both, and one password opens both. On an
  append-only target that is the storage server's own administrator, not
  root here.
- A server copy comes back by hand and brings back the panel's state only.
  The broker's is there to look something up: websites are made again and
  restored from their own backups. PowerDNS's zones and its key, mail and
  the rest of `/etc` are in no copy.
- A website restored into another account keeps what its files and database
  say about the old one: a web address or a home path that has changed is
  not rewritten, and other database users of the old account are not made.

## Scheduled jobs

`SetCron` (`POST /v1/accounts/{id}/cron`, input `jobs`, `expected_revision`,
`reason`) replaces an account's whole job set; `GET /v1/accounts/{id}/cron`
lists it with each job's next run and the broker's clock (`server_time`).
Root never runs a job's command: it writes the crontab, and cronie's crond
runs the jobs as the account's user.

- A job is a schedule and a command. The schedule is five fields one space
  apart, each a comma list of `*`, `*/step`, `n`, `n-m` or `n-m/step` with
  numbers of one or two digits in the field's bounds (minute 0-59, hour
  0-23, day 1-31, month 1-12, weekday 0-7): a strict subset of what cronie
  1.5.7 parses (`entry.c`), without names, `@` shortcuts or `~`. The command
  is 1 to 1024 bytes of UTF-8 on one line: no control character, no
  `U+2028`/`U+2029`, no outer space and no `%`, which cron turns into a new
  line and standard input; nor does it start with `-`, which AlmaLinux 9's
  cronie reads as an entry option (its `n_option` patch), or `*`, which
  cronie refuses as a typo. No format character (Unicode category Cf: bidi
  overrides and isolates, zero-width characters, the byte order mark), so
  the command reads as it runs; a set stored before this rule still reads
  and runs. At most 50 jobs and 16 KiB of job lines. The
  request is read as strictly as the others (each job exactly `schedule`
  and `command`, once each), up to 128 KiB.
- The file is `/var/spool/cron/<username>`: a fixed header, `MAILTO=""` (no
  mail: the account has no mailbox; cronie `do_command.c`), and one line per
  job, which also keeps how the job's runs end (see "How a job's last run
  ended" below). Nothing else is written, so a job runs with cronie's defaults,
  `/bin/sh`, HOME the home and PATH `/usr/bin:/bin`; no tenant can set a
  variable such as `XDG_SESSION_CLASS`, which AlmaLinux 9's cronie passes to
  PAM. No jobs: no file.
- Written directly, not with `crontab -u`: root 0600, beside its target
  under a name crond skips (`.sifruno-new-<id>`; `not_a_crontab` skips dot
  names) with `O_EXCL|O_NOFOLLOW`, synced and renamed. That is
  what cronie's `crontab` leaves when root runs it (`crontab.c`: the owner is
  root when the real and effective IDs are root's; `mkstemp` makes it 0600),
  and what crond's `check_open` accepts (regular, one link, `mode & 07533 ==
  0400`, owner root or the user). The write either happens whole or not at
  all, the broker can compare what is installed with its record, and delete
  removes the same file by name after the user is gone, which `crontab -r
  -u` cannot.
  crond sees the rename through inotify (`IN_MOVED_TO`) or the directory's
  modification time. `/var/spool/cron` must be root's along its path and
  0700, as the cronie package makes it; otherwise the change is refused
  (503) before anything is journaled, as it is (409) when something other
  than a regular single-link file of root or the user is at the name.
- The account's own user can rewrite its crontab with cronie's setuid
  `crontab` (from PHP or a job; the shell is nologin). The jobs still run as
  that user, so this gives nothing beyond what its PHP can do, but the panel
  then lists the broker's record, not the file; the next save writes the
  record's list again. The broker therefore never reads the file back after
  its rename: a tenant's rewrite at that moment must not leave a change
  pending. Denying tenants the `crontab` program (`/etc/cron.allow`; crond
  itself does not read it) is the host's choice and is not made here.
- Journal: the checks come first (input, every account settled, revision,
  history room, what only root controls, a usable directory). The new set
  is stored in the `hostaccounts-cron-v1` bucket under its SHA-256, the
  intent journaled (action `cron`, target the digest, revision plus one;
  no command enters the journal), the crontab written, and the result
  journaled. A write that failed changed nothing (the rename or unlink is
  its last step), so it ends `rejected`, unchanged (503 `unavailable`). Only
  a crash or a failed journal write leaves the change pending; the next
  start writes the stored set. An unchanged set is a
  no-op only while the installed file still holds it; a file edited outside
  the broker is rewritten through the journaled path. Each change takes two
  of the account's history rows.
- How crond runs them, read from source; a job was then seen running as the
  site's user, in its slice and under the nproc limit
  (`docs/proofs/real-server-2026-11-25/site-tools.txt`, section 3). For each
  job crond calls PAM service `crond`
  (`security.c`: `pam_acct_mgmt`, `pam_setcred`, `pam_open_session`), then
  `setgid`, `initgroups` and `setreuid` to the user, and runs `/bin/sh -c`.
  cronie's `pam/crond` includes `system-auth`; authselect 1.2.6's `sssd` and
  `minimal` profiles put `pam_unix` in its account stack (so a suspended,
  expired account runs no job), and `pam_limits` and `-pam_systemd` in its
  session stack. pam_systemd puts the session's scope in `user-<uid>.slice`
  (pam_systemd(8), systemd v252), under the plan's TasksMax, MemoryMax and
  CPUQuota, and pam_limits applies `limits.d/90-sifruno-accounts.conf`
  (nproc 4096). That AlmaLinux 9's installed `/etc/pam.d/crond` is cronie's
  file unchanged, and that the host's authselect profile is one of those
  two, is inferred.
- Times are the server's: the broker and crond both read `/etc/localtime`.
  The next run follows cronie's day rule (both day fields must match when
  either starts with `*`, otherwise either); around a daylight saving change
  crond's own rule differs, so the time is a guide there.
- Delete removes the crontab and the temporary name with the account's
  other files (`removeAccountFiles`), root's or the user's, after userdel. It
  must: crond keeps a crontab whose user is gone and loads it again when a
  user of that name appears (`database.c`, `check_orphans`). An unexpected
  object there keeps the delete pending.

### How a job's last run ended

The job list says for each job when it last ran and whether it worked,
failed (with the exit code and the end of what it printed), was stopped, or
still runs. Nothing on the server knew that: crond 1.5.7 logs a line when a
job starts and one when it ends, and only debug-prints the exit status
(`do_command.c`), so the journal has no answer either. The run has to say so
itself.

- **The line.** `<schedule> c='<command>';[ -r F ]&&c="$c" exec /bin/sh F
  <name>;exec /bin/sh -c "$c"`, where F is
  `/usr/local/lib/sifruno/bin/cron-run.sh`. The command's quotes are the only
  thing written differently (`'` as `'\''`); the line holds no `%`. The shell
  crond starts, already the account's user, becomes F, which takes the
  command out of its environment, runs `/bin/sh -c` with it in a session of
  its own, as crond does, and exits with the command's code. Where F is
  missing the line's shell becomes the command, as before this existed. The
  command sees the same user, folder, variables, input at its end and open
  files; `TestCronLineRunsTheCommandAsBefore` runs some thirty commands both
  ways, under bash and dash, and compares.
- **One process has the command in its arguments** while the job runs, the
  command's own shell, as under crond: a job that counts itself with `pgrep
  -f`, so as not to run twice, counts the same
  (`TestCronLineCountsOnceInTheProcessList`). That is why the command goes to
  F in a variable and not as an argument.
- **What differs.** crond is told 128 and the signal's number for a job a
  signal ended, as a shell says it, where it was told the signal (it uses
  neither). A job's output no longer reaches crond, which threw it away
  (`MAILTO=""`) unless an admin runs it with `-s`.
- **Why a file, and root's.** The line could carry all of it, but crond logs
  the whole line twice for each run, and a fix would have to rewrite every
  crontab. F is public, root 0644 in a folder that is root's along its path,
  and written whole (`InstallCronRun`) at start and before a job list is
  saved. Root writes it and never runs it. It holds nothing of any account,
  so writing it is no change of an account and not journaled. A failed write
  stops neither the start nor a save: the jobs run, and the list answers
  `recorded: false` with `record_fault: true`. Saving the same list again
  then tries the file once more and is otherwise a no-op.
- **The record.** `~/.sifruno-cron/<name>.run` names the process and start of
  a run that goes on; `<name>.end` has the start, end and exit code of the
  last one, and for a failed one the last 2000 bytes it printed (standard
  output and error). `<name>` is the start of the SHA-256 of the job's plain
  line, so it stays the job's when others come and go; two equal jobs share
  one. Each file is written over in place: a job that runs every minute
  leaves two small files, and a record that exists can be renewed when the
  disk limit is used up (the blocks are there; inferred for XFS, not run).
  Overlapping runs: the newest start holds the mark, the last end the result.
- **How much there is.** A job that is changed is another job with a record
  of its own, and the old one stays. So a job's first run, as the account's
  user, keeps the 200 files renewed last (two for each of at most 50 jobs,
  and as many again) and removes the others that have a record's name: under
  1 MiB in all. Root deletes nothing there. A job that runs once a year can
  lose its record when more than 50 other jobs were new since; it is then
  "not known yet".
- **Only what may be the last run is listed.** While `recorded` is false no
  job has a run in the answer, and neither has one whose record ended before
  F came to its place (its inode's change time): later runs may have gone by
  unrecorded. One case is left: an account that replaces its own crontab and
  has it saved again shows the record of before until the job runs next.
- **What an account can forge.** All of it: the files are in its home, as its
  commands are. It can only change what its own job list says. The broker
  acts on none of it, and reads it as hostile (`readCronRecords`): each step
  opened with `openat2` beneath the homes folder, no link, no other
  filesystem, never waiting; only a regular file of one link that the account
  owns; at most 4096 bytes; numbers by a fixed pattern, no time to come; the
  output as UTF-8 without control characters or direction marks, at most 20
  lines. Anything else is "not known yet". Whether a marked run goes on is
  asked of `/proc/<pid>/status` and `stat` (the account's process, started
  when the mark says), never of its command line, which is in the process's
  own memory. The read takes no store lock, so a slow home holds up no other
  account.
- **Secrets.** What a failed job printed can hold one. It is in a 0700 folder
  of the home, and goes only to who can already read and change this
  account's jobs, and so can read every file of the website. It is in no log,
  journal or activity entry.
- **Everything that compares jobs is unchanged**: the digest, the stored sets
  and the history are of the plain lines. A backup, an export and a move
  between servers carry the jobs and not the records (`.sifruno-cron` is left
  out beside the container's folder). A move from another Linux server that
  runs Sifruno reads that server's crontab, so `plainCrontab` takes the lines
  apart again, and only those this rendering gives back byte for byte.
- **Update and rollback.** An update rewrites no crontab: the old lines run
  on and the list answers `recorded: false` until the jobs are next saved.
  `sifruno-rollback` puts the whole programs folder of the release it goes
  back to in place, so F is gone with a release that has none, as it is after
  an uninstall: the jobs run through the line's last part and nothing is
  recorded, until a broker that knows F starts again. The earlier broker
  finds a crontab that is not its own rendering, which it treats as one
  edited outside: its list shows the same jobs, and its next save writes
  plain lines.
- **An earlier Sifruno that moves a website from this server** does not know
  these lines and copies each as the job's command. It runs there, through
  the line's last part, but the job list shows the whole line, and the
  `c='...'` has to be taken out by hand. Update the other server first.
- **Costs.** Each run has a few more processes: two shells and `tail` while
  the job runs, `date` twice, and at a job's first run `mkdir`, `ls` and `rm`,
  counted in the account's own limits. A
  job that leaves a process behind with its output open counts as running
  until that one ends, as crond also waits for it.

### Run now

`RunCronNow` (`POST /v1/accounts/{id}/cron/run`, input `job`,
`expected_revision`, `request`) starts one saved job once. The caller sends no
command: `job` is the name of the job's record (`CronJobID`), and the broker
takes the command from its own stored set, at the revision the caller read it.

- **When.** Only for an active account with no unfinished operation, install or
  restore, and only while the installed crontab is the stored set
  (`VerifyCron`) and `cron_run.sh` is in place, so that the result can be
  shown. Otherwise `conflict` or `unavailable`, and nothing starts. It is not
  journaled and does not raise the revision; the panel's activity log has it.
- **What root starts.** `systemd-run --scope` with the unit
  `sifruno-cronrun-<uid>-<job>.scope` in `user-<uid>.slice`, then `setpriv`
  (the account's UID and GID, no supplementary group, no_new_privs, no
  capability), `env --chdir=<home>` and `/bin/sh cron_run.sh <job>`, with the
  command in `c` as the crontab's line has it. The environment is
  `SHELL`, `HOME`, `LOGNAME`, `USER`, `PATH=/usr/bin:/bin` and `MAILTO=`; the
  standard files are `/dev/null`; nproc 4096 and no core file are set on the
  process. That crond's jobs get no other variable through PAM on AlmaLinux 9
  is believed, not checked on a server. Unlike a job of crond, a run cannot
  use a setuid program.
- **One at a time.** Refused with `cron_running` while the record shows a run
  that goes on (the schedule's or this) or the unit is there; systemd itself
  holds at most one unit of a name. A request with the same `request` is
  answered again for an hour and starts nothing (a restarted broker has
  forgotten it). The schedule is not held back: crond starts the job at its
  time also while a run of Run now goes on, as it does over its own.
- **The end.** The broker answers once the run's shell is the account's and
  does not wait. The scope is not in the broker's service, so a restart of the
  broker leaves the run alone. After 15 minutes (`CronNowLimit`,
  `RuntimeMaxSec`) systemd kills every process in the scope, also one that
  the command left behind; the record then reads as stopped. A suspend or a
  delete ends the run with the account's other processes.
- **By hand.** When each run was started is kept in the
  `hostaccounts-cron-now-v1` bucket, so the list marks its result `by_hand`
  and no email about failed jobs follows it. A run of the schedule that
  starts within 30 seconds of a press is marked too.

## Logs and usage

`GET /v1/accounts/{id}/logs/access` and `/logs/error` return the end of the
site's OpenLiteSpeed logs; `GET /v1/accounts/{id}/usage` and `GET /v1/usage`
(every account) its disk use and this month's traffic. They need the web
operation, which admits `xfs_quota` and knows the web server's user.

- These only read, outside every home. They depend on nothing an unfinished
  operation half-changes, so no pending record, the account's own included,
  stops them, and they hold the broker lock only to read the records. The
  cron list reads only the broker's records and is not stopped either.
- Logs are read from `olsweb.LogRoot/<site name>/`, which must be root's
  and writable by no one else along its path, through handles opened with
  `O_NOFOLLOW`; the file must be regular, single-link, and root's or the web
  server's user's (OpenLiteSpeed hands its logs to its user,
  `logrotate.cpp`). At most the last 256 KiB are read and the last 200 whole
  lines returned, made valid UTF-8 and otherwise as written: they hold what
  visitors sent, so the panel shows them as text only.
- Disk is `xfs_quota -x -c "report -u -b -n -N -L <uid> -U <uid>" <homes>`,
  read-only, in KiB (xfsprogs 6.3 `report.c`); the list reads the accounts' UIDs
  in reports of at most 500 accounts, each within a command's 64 KiB of output.
- Traffic is the response body bytes OpenLiteSpeed's access log records
  (`accesslog.cpp`: the field after the status is `getBodySent()`, headers
  not counted) for the server's current month. Each site has a counter in
  `<state>/usage/<id>.json` (root 0600, directory 0700): the month, its
  total, and where reading stopped (device, inode, modification time,
  offset after the last whole line). A read goes on from there, through the
  copies OpenLiteSpeed rotated the log into (`access.log.YYYY_MM_DD[.NN]`,
  `archiveFile` renames the file, so it is found by its inode), oldest
  first, then the live log, at most 64 MiB per read (shared by all sites,
  at least 4 MiB each), counting whole lines of the current month only. A
  line over 64 KiB is skipped. When what is left of the budget ends inside
  a line, the read stops before that line and the next read counts it. `traffic_complete` is false while earlier
  lines remain. If the file read last is gone (`keepDays` removed it), the
  files written after it are read. Usage reads run one at a time; a counter
  is saved only while its account exists, and delete removes it.

## DNS zones

With `--dns` the installer runs PowerDNS Authoritative on this server
(docs/installation.md, "DNS hosting"), and the broker is the only caller of its
HTTP API, on 127.0.0.1:18053 (`dns.go`, `dns_linux.go`, `dnssec.go`): the API's
key, `/etc/sifruno/pdns-api.key`, is root's and 0600. Each operation works on
the zone of the account's own domain, which no request names, and answers the
zone as it is afterwards. `GET /v1/accounts/{id}/dns` reads it.

| `POST /v1/accounts/{id}/dns/` | Input besides `expected_revision` | On a suspended account |
| --- | --- | --- |
| `enable` | `nameservers` (two), `address`, `panel_hosts` | refused |
| `records` | `expected_serial`, `name`, `type`, `ttl`, `values`; for a customer's change also `customer`, `panel_hosts`, `nameservers`, `address` | refused |
| `nameservers` | `expected_serial`, `nameservers`, `address` | allowed |
| `sign` | `expected_serial` | refused |
| `unsign`, `disable` | `expected_serial` | allowed |

- `records` replaces the values of one name and type, A, AAAA, CNAME, MX or
  TXT; no values removes them. The broker writes PowerDNS's form of a value
  itself. A time to live is 60 to 86400 seconds. One set has at most 100
  values and 16 KiB, a zone at most 500 sets. SOA and NS are shown and not
  changed here.
- `expected_serial` is the zone's serial that the caller saw. A zone changed
  since then is a conflict (409), so two people never overwrite each other
  unseen.
- A new zone points every name at `address` that already works on this server:
  the domain, its `www.`, its aliases, and the panel's and the name servers'
  names inside it. It is refused when PowerDNS has a zone of that name, or one
  around or inside it, or when another account's domain lies in it.
- With `customer` the names that the server needs are the host's
  (`dns_kept.go`): no address record at the domain, its `www.` or an alias, no
  record at all at a name server's or the panel's name, and none elsewhere
  that changes what these answer. Mail and text records at the website's names
  stay the customer's.
- An import from a zone file is the panel's: it reads the file, asks the rules
  above what would be refused (`dns_import.go`), and sends each set the person
  ticked to `records`.
- `sign` has PowerDNS make a key and sign the zone; `unsign` deletes the key.
  A read lists the public keys and their DS digests. The private key never
  passes here. Whether the registrar has a DS record is the panel's to ask
  before it stops signing.
- A change is journaled before PowerDNS is asked, in a bucket of its own
  (`hostbroker-dns-v1`, the newest 50 rows of each account), and a `failed` row
  follows one that PowerDNS did not confirm. The account's revision and
  history do not move.
- A zone is in no backup, and an account is not deleted while its zone is
  hosted (see Processes).

Run on the dev VM: `docs/proofs/dns-vm`, `dns-import-vm` and `dnssec-vm`.

## Email

With `--email` the broker is the only caller of Stalwart's management API
(`email.go`, `email_store.go`, `email_linux.go`). Each operation works on the
account's own domain, is journaled before it is made, and answers the
account's email as it is afterwards. `GET /v1/accounts/{id}/email` reads it.

| `POST /v1/accounts/{id}/email/` | Input besides `expected_revision` | On a suspended account |
| --- | --- | --- |
| `enable`, `allowance` | `allowance_mb` | refused |
| `disable` | `domain`, the account's | allowed |
| `mailbox-create` | `name`, `password`, `quota_mb` | refused |
| `mailbox-password`, `mailbox-quota` | `name` and `password` or `quota_mb` | refused |
| `mailbox-delete` | `expected_version`, `name` | allowed |
| `forwarder-set` | `name`, `new`, `to`: 1 to 10 whole addresses; `expected_version` unless `new` | refused |
| `forwarder-delete` | `expected_version`, `name` | allowed |
| `catch-all` | `expected_version`, `name`: a mailbox, or empty for off | off is allowed |
| `reply-set` | `expected_version`, `name`, `on`; and with `on`, `subject`, `text`, `first_day`, `last_day` | refused |
| `spam-set` | `expected_version`, `name`, `folder`, `never`, `always` | refused |

The account's revision does not move with its email, so a read answers a
`version`: a digest of the mailboxes' names, the forwarders with their
addresses, and the catch-all. A change made for what a page showed names it,
and is refused (409 `email_stale`), with nothing changed, when another person
was faster. Turning email off asks for the domain instead.

A forwarder is a Stalwart `MailingList`; an account has at most 50. With
`new` true a name that is taken is refused, `mailbox_taken` or
`forwarder_taken` by what stands there; without it the forwarder must exist
(`forwarder_not_found`). Lists Stalwart holds that this broker would not make
are left alone and not shown, and go when email is turned off.

What Stalwart 1.3.2 and 1.4.0 do with a forwarder, seen on a real server of
each, and what the broker does about it:

- It takes mail for a forwarder whose address leads to a mailbox that does not
  exist, and drops it: the sender gets no error and no bounce, and the
  catch-all does not get it either. So `forwarder-set` refuses an address of
  any domain hosted here that does not exist (422 `forward_to`), and
  `mailbox-delete` first takes the address out of the account's forwarders,
  deletes one left with no address (its senders then get 550) and turns off a
  catch-all that leads there. Each is a journal row of its own.
- Another account's change can still leave a forwarder dead: its mailbox is
  deleted, or email is turned on for a domain that a forwarder already names.
  Every read says so. A forwarder's `lost` are its addresses on a domain hosted
  here that do not exist there. `missing` are the account's own addresses that
  some forwarder on this server names and that do not exist, also while its
  email is off. Anyone with a website here can name some, so names no mailbox
  can have are left out, one website's forwarders add at most 20 and all
  together 100, the account's own first; `missing_more` counts the rest.
- So a read also says which websites' forwarders lead to an address, before the
  address goes: `named_by` of a mailbox (the other websites') and of a missing
  address, and of the 409 `forwarder_named` below. It has their `domains`, at
  most ten, and `more`. It is for the administrator; the panel tells a customer
  only that there is a forwarder to the mailbox, not whose.
- It follows a forwarder to a forwarder, sends one copy for each way through
  them (50 of them turned one message into 451 copies), and refuses all mail
  for a circle. So a forwarder never leads to one: `forwarder-set` refuses an
  address that is a forwarder, one of the account's own as
  `forward_to_forwarder` and another account's as `forward_to`, as if it did
  not exist; and it refuses a new forwarder whose address any forwarder on this
  server names (409 `forwarder_named`). A mailbox may have that name. One
  message that names all 50 forwarders of an account still makes 500 copies;
  a signed-in customer may send 300 messages an hour to many recipients each
  anyway, so nothing bounds that further.
- It knows which endings of domains exist, and refuses a list with an address
  under another, such as `.con`, without saying which address. The broker then
  asks about each one alone, for a list in a domain that does not exist, so
  that none is made, and names it (422 `forward_refused`). These three 422
  answers have the `address`.
- It keeps the outside sender as the envelope sender, does not sign the copy
  and asks the next server for no notice: when that server refuses the copy,
  nobody is told.
- It cannot be asked for the lists of one domain or those that name an address,
  so a read goes over all lists on the server: 0.3 s for 6,000 of them, and
  0.4 s for an account whose forwarders name 500 different domains.

A loop through an outside address that sends the mail back is not seen here;
the mail server's limits bound it. Lists made by hand in Stalwart count as
forwarders above, but an alias made by hand does not count as an address.

A server set up by a release without forwarders gives the broker's key no
right to them. The read then has `forwarders_off`, `forwarder-set` and
`forwarder-delete` answer 409 `forwarders_off`, and everything else works. The
next run of `install.sh` adds the right and keeps the key.

### Automatic replies and spam

What one mailbox does by itself (`mailsettings.go`, `store_mailsettings.go`,
`mailsettings_linux.go`): an automatic reply, and where mail that looks like
spam goes. `GET /v1/accounts/{id}/email/mailbox-settings/{name}` reads both;
`reply-set` and `spam-set`, above, change one of them and answer with a new
read. Their `expected_version` is that read's, not the email's. The mailbox is
always looked up in the account's own domain first.

Stalwart keeps them in the mailbox's own account and does the work, and the
broker keeps no copy. What was read in Stalwart 1.4.0's source, with the file
that says so:

- The reply is its `VacationResponse` (RFC 8621, section 8). A sender gets it
  once in 30 days (`default_expiry_vacation`,
  `crates/registry/src/schema/structs_impl.rs`), and again sooner once the
  reply or the spam settings were changed: Stalwart remembers him under a hash
  of the whole script (`SeenIdHash`, `crates/email/src/sieve/ingest.rs`), which
  holds both, and it has no setting that keeps the memory.
- None goes to a list, a bounce, another automatic reply, bulk mail, mail with a
  spam score of 50 percent or more (`crates/email/src/sieve/rules/emit.rs`), or
  mail whose To and Cc name neither the mailbox nor the address it was sent to
  here (`crates/sieve/src/runtime/actions/action_vacation.rs`). So mail that
  another server passed on gets none, and mail that a forwarder on this server
  passed on gets one: To names the forwarder, and that is where it was sent.
  That reply comes from the mailbox's own address, which the writer then knows.
  One to mail that the catch-all took comes from the address he wrote to.
- Days are whole days in the server's time zone, which the read names
  (`timezone`, `today`). The broker sends their first and last second.
- Text is JSON on the way in. Stalwart writes the text as base64 and escapes
  the subject (`emit.rs`); nothing here writes Sieve. It puts the subject into
  the message's head as it got it, so the broker gives one that is not plain
  ASCII as encoded words (RFC 2047, `headSubject`) and reads it back as it was
  typed. A subject is one line of at most 120 characters and 294 bytes, which
  are the 511 that Stalwart takes once encoded; a text is at most 2,047 bytes
  with two for each line's end.
- `never` and `always` are its `SafeSender` and `BlockedSender` lists: whole
  addresses, and `@domain` for everyone there and at its subdomains, at most
  100 each. A `*` is refused: Stalwart compares an address whole, so one would
  match nobody. Mail from an `always` sender goes to Junk, and gets no reply. A
  `never` sender counts only when the message is proven to be from that domain
  (DMARC), so a forged one is no way around the filter. The first that fits
  counts, in this order: a `never` address, an `always` address, a `never`
  domain, an `always` domain (`emit_sender_lists`, `emit.rs`).
- `folder` is `junk`, as without any setting, or `inbox`: one mail rule,
  "Sifruno: spam goes to the inbox", marks mail with a spam score of 50 percent
  or more as no junk. There is no "refuse": Stalwart runs a mailbox's rules
  once it has taken the message in (`crates/email/src/sieve/ingest.rs`), so a
  refusal is a bounce, sent only when the sender's address is proven; any
  other message would be gone without a word to anybody.
- All four are parts of one Sieve script that Stalwart writes. A mailbox has
  one active script. This one becomes the active one when there is something in
  it, and a script of the mailbox's own stops then; it is not deleted. While
  such a script is the active one the reply reads as off. Nobody can make one
  on this installation: no ManageSieve port is open and webmail has no filters.
  The broker's keys cannot read scripts, so it cannot tell beforehand.
- Rules and senders made elsewhere stay, and the read counts them (`others`).
- When another change came between, Stalwart refuses and nothing was changed
  (409 `email_stale`). `spam-set` is up to three changes; after a failure
  between two of them the answer is 503 and the next read shows what was made.

These calls use a key of their own, `/etc/sifruno/mail/settings.key`, and no
other call does (`settingsCredentials`). A refusal of one key is never tried
again with the other. Without that key, or when Stalwart does not take it, the
account's email has `settings_off`, the three operations answer 409
`mail_settings_off`, and everything else works. When only the replies could not
be read just now, it has `replies_unread`.

With Exchange on in Stalwart this key could do everything in every mailbox
([the two keys](../../docs/architecture.md#the-two-keys-for-the-mail-server)).
So before each request with it the broker asks Stalwart for
`/EWS/Exchange.asmx`, without the key, and uses the key only when the answer is
404 (`exchangeOff`). When Exchange is on the three operations answer 409
`mail_exchange_on` and change nothing, and the account's email has
`replies_unread`; the next run of `install.sh` turns Exchange off. When Stalwart
does not say either, they answer 503.

Suspending an account stops its mailboxes' sending, and so the replies; mail
still arrives and goes where the setting says, and both are as before when the
account is resumed. Deleting a mailbox or turning email off deletes them. They
are in the mail server's own nightly copy, and in no backup of a website.

### Mail queue

![A message from a mail app, webmail or a website goes to the mail server with a mailbox's password, waits in the mail queue and leaves for the other server. A message from outside passes the spam filter to a mailbox, or through a forwarder into the same queue. An admin lists the queue, tries again or removes, and sees the envelope only.](../../docs/diagrams/email-path.svg)

The messages that wait to leave the server, for the panel's admin
(`mailqueue.go`, `store_mailqueue.go`, `mailqueue_linux.go`). They are the
whole server's, not an account's, so the three operations have no account.
Each is a POST, the list too, because no route here has a query.

| `POST /v1/mail-queue/` | Input | What it does |
| --- | --- | --- |
| `list` | `sender` or empty, `offset`, `limit` 1 to 100 | One page, the longest waiting first, and the ten senders with the most messages |
| `retry` | `ids`, 1 to 500 | Stalwart tries each now, for the recipients it has not given up on |
| `remove` | `ids`, 1 to 500 | Takes each out of the queue for all its recipients. Stalwart sends nobody a notice |

- An id is Stalwart's own, 1 to 13 of `a-z0-9`, each once. Nothing else of a
  request reaches Stalwart but `sender`, as the text of one filter. `retry`
  and `remove` answer how many were changed (`done`), were not in the queue
  any more (`gone`), or were left as they are (`failed`).
- The list is made of the envelope: sender, recipients, size, times, attempts
  and what the other server answered. The broker never asks Stalwart for a
  message's subject or text, nor for the id its text is stored under.
- Stalwart's `x:QueuedMessage` has no sum by sender, so the broker reads up to
  2,000 messages, those due first, 50 to a request, and counts those. `total`
  is how many wait and `read` how many it looked at. With more than that, a
  list for one sender asks Stalwart for that sender's own. It holds one of the
  two slots for reads of email, one list at a time, so the other slot is
  left for the websites' Email pages.
- Whose a message is: a mailbox is named only when a mailbox signed in and
  sent it, since Stalwart then lets it write as itself alone. For mail from
  outside that a forwarder passed on, Stalwart notes the forwarder's address
  as it does so, and that names the website. Everything else is `notice` (the
  mail server's own) or `other`.
- `why` is one of a few words: `dns`, `connection`, `encryption`, `answer`
  (the other server refused it for now), `limit` (this server's own limit on
  messages an hour), `busy`, `other`. What came back is beside it as `code`,
  `enhanced` and `answer`, on one line of at most 500 bytes with no control
  character: someone outside wrote it.
- `retry` and `remove` have two rows each in a bucket of their own
  (`hostbroker-mail-queue-v1`, the newest 200): `requested`, then `done` or
  `failed`, with the actor and the counts, and no address.
- A server without email answers `available` false. One whose mail server was
  set up by an older release answers 409 `mail_queue_old` until the next run
  of `install.sh`, which adds the four rights and keeps the key.

### Webmail

Webmail is Roundcube at the mail server's own name, `https://MAIL_HOST/`. The
installer puts it there, with its own PHP, system user (`sifwebmail`) and
vhost (`sifruno_webmail`); `--webmail-host NAME`, which needs `--web-user`,
tells the broker, which does three things for it (`webmail.go`,
`webmail_linux.go`):

- Its listeners on ports 80 and 443 map NAME to that vhost
  (`olsweb.Server.WebmailHost`), as long as `httpd_config.conf` includes
  `conf/sifruno-webmail.conf` and that file is there; the log says when it is
  not. A website that already has the name, or its www. form, keeps it; no new
  website and no alias gets it (409 `mail_host_name`), since people type their
  mail passwords there.
- `/etc/sifruno/webmail/mail-cert.pem` holds the public certificates of
  `/etc/stalwart/tls/mail.pem`, never its key: webmail talks only to a mail
  server that shows exactly that certificate. `webmailFollower` writes it once
  Stalwart confirmed that it reads that one, which it is asked again after
  each start of the broker, and has OpenLiteSpeed restart gracefully for a new
  one, since webmail shows the same certificate to browsers. It looks
  again every hour, and every minute while something of that failed.
- What webmail keeps of an address (contacts, settings, open sessions) goes
  with the mailbox. The broker runs one fixed command as `sifwebmail`, with no
  other group, an empty environment and the address on its input:
  `/usr/local/lsws/lsphp83/bin/php
  /usr/local/lib/sifruno/webmail/sifruno/forget.php`, for at most 20 seconds.
  It runs before a mailbox is made, here or by a move: when it fails, no
  mailbox is made (503 `webmail_data`), as its new owner could find the last
  one's contacts. And it runs after a mailbox is deleted or email is turned
  off, again when either is repeated, and before the account goes: when that
  fails, the deletion stands, the log says so, and the data goes before the
  address is used again.

### Mailboxes from the old server

A website that came from a cPanel server (Migration, below) can have its old mailboxes here with the passwords people already have
(`mailmove.go`, `store_mailmove.go`), then their old mail (Old mail, below),
and in the end the keys that this takes go (Finishing, below). The panel offers it to administrators only.

| `/v1/accounts/{id}/mail-move` | Input | Answer |
| --- | --- | --- |
| `GET` | | the mailboxes a move made that are still here, each with its `state` (what the record says, when Stalwart does not answer within 5 seconds), and `copy_until`, when its copy key ends, until it is finished |
| `POST /look` | `migration`, `expected_revision`, `cpanel` (WHM login only) | the old server's mailboxes of the account's own domain, with a size for each and whether its password can come along; how many other domains of the old account have; `forwarding`, where the mail of the domain's other addresses goes there |
| `POST /file` | one JSON line with `size` and `expected_revision`, then the backup file's bytes | a migration that is the domain's mail out of that file (From a backup file, below) |
| `POST /mailboxes` | `migration`, `expected_revision`, `cpanel` and `mailboxes`: 1 to 20 of `name`, `size_mb`, `password` (`old`, or `new` with `new_password`) | as `GET` |
| `POST /copy` | `migration`, `expected_revision`, `name` | copies that mailbox's old mail for up to 20 minutes; as `GET`, where its `copy` has the `state` (`running`, `paused`, `stopped`, `done`), the `problem` that stopped it, the counts `found`, `copied`, `not_copied`, `doubled` and `added`, `later`, `up_to`, and with a backup file `from_file`, `newest` and `last_from_file` (types in `mailcopy.go`) |
| `POST /stop` | | as `GET`, once the running copy of the account has ended, or after 30 seconds |
| `POST /finish` | `expected_revision`, `names` (1 to 100) | ends the move of these mailboxes: their copy keys go; as `GET`, where each has `finish` (`begun`, `done`) |
| `GET /report/{name}` | | the first 100 messages that were not copied, with folder, date, size and reason, and the first 100 folders whose mail went into another one |

`/look` and `/mailboxes` need an active account whose email is on, and an open migration
to a cPanel server whose host key was confirmed. They run three or four fixed commands
on the old server and change nothing there: `whmapi1 domainuserdata` for the
domain, which names the account that has it (the website's domain may be an
added one there), `uapi Email list_pops_with_disk`, and as that account
`head -c` of its `etc/<domain>/shadow` and, for a look, `find` for the two
folders that show whether the mail is kept as Maildir or mdbox. An address
that is taken here, or that this server gives to no mailbox, is listed with
that `status`. Each has seven minutes, two of them for the old server, and goes
on when the caller gives up.

For a migration with the old server's WHM login the broker runs none of
cPanel's tools over SSH, only the commands on the account's files. What the
tools would print the panel asks of WHM and sends along as `cpanel`
(`CPanelAnswers`): `domainuserdata` and `list_pops_with_disk` for both requests,
and for a look what the forwarders are read from (below). The same parsers read
it, each answer up to 8 MiB as a command's output, and `domainuserdata` has to
name the website's domain. A missing one of the first two is `whm_output`, of
the others `unread`. Such a migration without `cpanel` is refused, and so is
`cpanel` with any other. The two requests may be that large only while such a
migration is open, 16 and 32 KiB otherwise.

What is particular about it:

- The password comes along as its hash, which is a credential. It is read
  again for each request and is in this process's memory alone, between the
  SSH connection and the request to Stalwart. No answer, error, journal row,
  file or log has it (`TestNoPasswordHashLeavesTheMove` searches them). The
  one exception is a move from a backup file, below.
- Stalwart 1.3.2 and 1.4.0 take a text they do not know as a hash as the
  password itself: a mailbox that is locked on the old server (`!$6$...`) would
  open with that text. So only whole hashes of the forms they were seen to
  check are taken (`cpsource/mail.go`), and any other mailbox needs a new
  password. After one is set, the broker signs in with the hash's text, over
  the management port. Unless that is clearly refused, the mailbox gets a
  random password at once, before the request is answered.
- A mailbox begins with a random password that nobody is told. With it the
  broker makes the copy key: an app password that ends after 30 days and may
  only sign in over IMAP from 127.0.0.1, make folders, add messages, undo what
  those taught the spam filter, and remove itself. Only the mailbox itself can
  make one, so it cannot be made later. It is kept in
  `<state>/mailmove/<account id>/<name>/key` (root, 0700 and 0600) for the copy
  of the old mail, with the end Stalwart was given for it (`copy_until`). One
  that cannot be kept there is removed at Stalwart again.
- The record (bucket `hostbroker-mailmove-v1`) keeps Stalwart's id of each
  mailbox the move made, and the move sets a password in no other: not in one
  of the same name made since, and not in one a person has given a password.
  `making` is a mailbox that was cut off. `emailFollower` gives it a random
  password, at the broker's start or when Stalwart answers again, and it is
  `needs_password` from then on. It may be brought again, or given a password
  as any mailbox, with which the broker makes the copy key it may lack; when
  Stalwart did not take the old one (`hash_refused`), it
  is brought again with a new password only. One that was cut off before its id was known is left as it is.
- Whether a person has set a password is read from the email journal: the
  record keeps the number of the newest row it knows, and a later
  `mailbox_password` row for an unfinished mailbox that Stalwart did not refuse
  means that one may have been set. The move then never sets another, and the
  mailbox is `needs_password` until a password is set and confirmed (`ready`).
  This covers a broker that was stopped between the row and the password, and
  an older broker, which writes the journal and does not know the record.
- What stays open with an older broker started in between: while it runs,
  nobody shuts a mailbox that was cut off. One in which it set a password, or
  failed to, is not shut afterwards either, since a person's password would go
  with it; if that change failed and Stalwart had taken the hash's text for the
  password, the text still opens it. A person's own next password ends that.
  And the journal keeps 50 rows: after more than that, an unfinished mailbox is
  left alone, and has to be given a password or be deleted.
- Everything that can be refused is, before the first mailbox is made. When
  Stalwart stops in the middle, the answer is 503 `mail_move_stopped` with the
  `mailbox`, and those before it are here; `mail_move_unsaved` is the same with
  this server's disk as the cause. 503 `mail_move_not_started` came before the
  first mailbox. An old server that does not end a command in time is a
  migration's failure, with the step `no_answer`.
- The email journal has the ordinary rows (`mailbox_created`,
  `mailbox_password`, `mailbox_quota`), since an older broker refuses a row it
  does not know.

Deleting a mailbox, turning email off and deleting the account remove what is
kept.

#### From a backup file

Who has no login to the old server any more, but a full cPanel backup of the
account (`cpmove-USER.tar.gz`), moves the mailboxes from that (`mailfile.go`,
`mailfile_linux.go`, `cpmove/mail.go`). `POST /file` takes it and makes a
migration of the kind `mail_file`, which `/look`, `/mailboxes`, `/copy` and
`/v1/migrations/{id}/finish` then take like one to a server. No other step of a
migration does, it serves the domain it was made for alone, and the backup file
of a website's move (`archive`) is none for these.

The file is not kept. While it arrives, what belongs to the website's own domain
is unpacked into `/var/lib/sifruno-mailfile/<id>/`, root's, 0600 in folders of
0700, and the rest is read past:

| Here | Out of the file |
| --- | --- |
| `mail/<mailbox>/` | the messages below `homedir/mail/<domain>/` |
| `shadow` | `homedir/etc/<domain>/shadow`, the hashes of the passwords |
| `forwards.json` | `va/<domain>` and `vad/<domain>`, its forwarders: names and addresses, and of a program only that there is one, since its command can hold a secret |
| `mail.json` | what was found: the mailboxes, their sizes and forms |

- **`shadow` is a credential that is kept**, unlike over SSH, because nobody can
  ask the person for the file at each request. It is there until the migration
  ends: with Finish or Disconnect, or by the sweep after 24 hours. It is in no
  record, log, error or answer (`TestMailFileOnTheDisk` searches them).
- The folder is beside the broker's state and not in it. An update and a rollback
  copy the state whole and keep three copies (`sifruno-rollback`, `RB_STATE`), in
  which the hashes and the mail would lie for months
  (`TestMailFileIsInNoKeptCopy`). When a state is put back, what was unpacked is
  not: the sweep removes a folder that no record names, and a record whose folder
  is gone. Until then that migration has ended for every request (409
  `mail_move_ended`).
- The migration's id is in the answer to `POST /file` and nowhere else. When the
  caller has gone before the record is made, what was unpacked is removed and
  there is no record. One that goes in the moment after leaves a migration that
  nobody knows, for the sweep.
- cPanel documents which folders a backup file has, and says that this can
  change at any time. What its documentation says and what is assumed stands in
  `cpmove/mail.go` and `cpsource/backupfile.go`.
- The file is not trusted. It is read with the guards of a website's backup
  file (`cpmove/read.go`). Only regular files and folders are made, and second
  names of messages (next point); other links, devices and pipes are left out
  and counted (`left_out`), with what lies more than 16 folders deep or in a
  folder that no mailbox can have. Every name is opened below a folder that is held
  open, without following a link. A message over 50 MiB is an empty file of its
  size, so that the report can name it. There may be 2,000,000 entries of the
  domain's mail and as many others, and 5,000 mailboxes.
- A message that somebody copied to another folder is one file with two names on
  the old server (Dovecot's `maildir_copy_with_hardlinks`, on by default), and
  one that two mailboxes got can be. `tar` stores the second as a hard link. It is
  one more message here when it leads to one of the domain's mail that was
  unpacked before it, in the same mailbox or in another. It gets a second name on
  the disk too (`linkat`), so many links to one large message fill no
  disk, and a file of its own where a file can have no more names. Nothing writes
  to either name: a copy reads it and makes a file of its own for the program.
  Both have one date, as on the old server. Its size counts each time and for each
  mailbox, since the mail server keeps both.
- A hard link in a message's place that leads elsewhere is a message without its
  bytes: to the account's own mailbox, to another domain's mail, to a mailbox that
  this server cannot have, all of which are read past, or to nothing. It counts
  for the mailbox that it lies in: as `missing` in the look, and in a copy as
  `not_copied`, with the reason `not_in_file` in the report. Here it is an empty
  file with the mode 0400, which the listing for the copy marks. A copy over SSH
  or with the WHM login brings it, since it is a file like any other there.
- It may take what is free beyond what this server keeps free, less the largest
  mailbox once more, since a copy needs that at the mail server. Each file and
  each folder counts 4 KiB besides its size. A twentieth of the files and folders
  that the filesystem can hold stays free too (inodes, on ext4 a fixed number),
  and a mailbox may have 10,000 folders on the disk and the domain 1,000,000.
- An upload that is cut off, a file that is damaged, not cPanel's, of an account
  without the domain, or without mail for it leaves nothing. The answer is
  `mail_file` (or `space`) with a sentence, after all of the upload was read.
- When the migration ends, `shadow` and `forwards.json` are gone at the answer. The
  mail can be half a million files, which take a minute and more to delete, and
  every step of every migration would wait for that. So the folder is renamed to
  `.forgotten-<id>`, which no request finds, and deleted beside the answer. What a
  broker that stopped left of it, the sweep deletes, at the next start at the
  latest. The next upload waits for it, since it needs the room.
- A copy lists and fetches from these folders itself, in the form rsync has, and
  a round's files are copies, since the program that reads them has no rights.
  Nothing moves there, so the first listing of which all came is the last.
  A message is known by its file name as over SSH, so one that came over a
  connection is not added again from a file, nor the other way round.
- Mail that came to the old server after the backup is not in it. `up_to`
  therefore stays what the last copy over a connection made it, and `newest` is
  the date of the newest message in the file, by the date of its file. One that
  is still to come does not count.
- `from_file` and `newest` say what the mail that is here came from, so they
  change only when a copy is `done`, and in the first one: a later copy over a
  connection that fails takes the sentence about mail after the backup away from
  nobody. `last_from_file` is of the copy that is on, or was the last.
- A file that does not have a message proves nothing about it. What an earlier
  source could not deliver therefore stays in `not_copied` and in the report, and
  in `found`, when the next copy is from a file: until the message is here, or a
  file has it, whose list then says what becomes of it. The books of the copy
  keep mailcopy's ID of each message in the report for that, and of each one that
  was `unfetched`, and the program says which of them the file lacks. Of those
  beyond the first 100 only the number is kept. A list of a server is all that
  there is, and replaces everything. Books from before there were IDs are read as
  they are; a message that they name stays until a server is asked again, unless
  the file has one that looks the same and cannot be copied either.
- An older broker refuses what it does not know: while such a migration is open,
  every migration, and of a website whose mailboxes came from a file alone the
  mailboxes' move. End these migrations before going back to one; email itself
  goes on.

#### Its forwarders and default address

A look reads them too (`mailforwards.go`, `cpsource/forwards.go`) and says of
each what could be made of it here. It makes none: the panel makes them as any
other, with `forwarder-set` and `catch-all`, and so there is no operation of
the broker for it. `forwarding` is missing in the answer of an older broker.

| In `forwarding` | What it is |
| --- | --- |
| `forwarders` | one row for each address: `name`, `status`, `to` (the addresses its mail reaches in the end, at most 10) and `why` |
| `default` | the default address, `none` when mail to addresses that do not exist is refused there: `status`, `name` (the mailbox of the domain that gets it), or `to` and `why` |
| `domain_to` | the domain that this mail goes to instead of the default address |
| `autoresponders`, `lists` | addresses that answer by themselves, and mailing lists. Neither comes along; a mailbox here can be given an automatic reply (Automatic replies and spam, above) |
| `unread` | the parts the old server did not show (`forwarders`, `default`, `domain`, `autoresponders`, `lists`): nobody knows whether there are any |

`status` is `free` (the same can be made now), `here`, `other` (here it leads
elsewhere), `mailbox` (the address is a mailbox there too, which comes along
without its forwarding), `taken` (it is a mailbox here), `needs_mailbox` (it
leads to an address of the domain that is no mailbox here) or `stays`. `why`
says what cannot come along: a `program`, `file`, system `user`, `fail`,
`blackhole`, `defer`, `include` or `unknown`; a `name` this server does not
take; a `circle`; `many` (more than 10 addresses); for the default address
also `address` (no mailbox of the domain) and `domain` (out of use because of
`domain_to`).

- They are five more fixed commands that change nothing: `uapi Email
  list_forwarders`, `list_default_address`, `list_domain_forwarders`,
  `list_auto_responders` and `list_lists`, as the account. Together they have 30
  seconds, on top of the time for the mailboxes. A part that is refused, too
  large (8 MiB) or not in the documented form is `unread`, and the mailboxes
  are listed all the same. So are forwarders with more than 5,000 destinations
  in all or 100 in one, and a default address that is blank or missing: the
  documentation does not say that such mail is refused then.
- The old server lists a forwarder with several addresses as several rows, one
  for each. A forwarder that leads to another forwarder of the domain gets that
  one's addresses, since none may lead to a forwarder here. Each name is
  followed once, so a long chain costs no more than its destinations.
- The documentation names what a forwarder can lead to and not how a list
  writes it. It is read as Exim writes a redirection
  (`cpsource/forwards.go` says which part is documented and which assumed), and
  what does not fit is `unknown`.
- Of a program, file or system user only the kind is told, and not the command
  or path: a command can hold a secret. The addresses belong to other people:
  they are in this answer, and in no error, log or journal.

### Old mail

`POST /copy` copies the old mail of one such mailbox (`store_mailcopy.go`), in
passes: rsync lists the old mailbox, a round of up to 5,000 messages or 1 GiB
that are not here yet is chosen, fetched and added, and so on. The copy is
`done` when its second or a later listing brings nothing more. The first is
never the last: a message that somebody opens while rsync lists the folders
moves, and can be missed. It is `paused` when its 20 minutes are over, or
after five listings, and the next request goes on from there. One mailbox on this server is copied at a time.

rsync needs the old account's name and home. Over SSH `whmapi1 domainuserdata`
says them each time. With the WHM login nobody is asked: the move's record keeps
both from when a mailbox was last brought (`source_user`, `source_home`), so
that a copy goes on when the panel was restarted and has no login any more. The
account can be renamed on the old server, or moved to another home, and a record
from before that has no home: the copy then stops with `old_mailbox`. The next
look that gets through writes the two into the record, when it found mailboxes
of the domain on a server of the record's `source_host`. Nothing else in the
record changes with a look. What came from backup files alone has no
`source_host`: a look at any server with mailboxes of the domain writes the two
there, and the record goes on without a server. A look into a backup file writes
nothing.

What a later copy brought is `added`: the messages that came since the copy was
last `done`, over as many requests as that took. One that was only moved on the
old server is not among them. `later` says that there was such a copy before; it
is false for the first, whose `added` is all of the old mail. The counts cannot
say it: everything that is on the old server now may be new, when the mailbox was
empty before or a mail program took its mail away. `up_to` is the time before which all old mail is
here or in the report. It is when the listing before the last one was asked
for, since one listing can miss a message that moves just then and the next has
it. A copy that is not `done` leaves it as it was.

- **The old server is only read**, by `rsync` as the old account's user over
  the migration's SSH connection. Links, devices and pipes are not
  followed or fetched, nor another file system. The list may have 128 MiB and
  500,000 messages, and rsync 512 MiB of memory here.
- **The broker opens no message.** What the old server sends goes into a stage,
  which the program `sifruno-mailcopy` (`internal/mailcopy`) reads, in a unit of
  its own (`mailcopy_unit_linux.go`): a user that exists only for that run, no
  capability, the stage read-only at `/run/sifruno-mail`, no address but
  127.0.0.1, 512 MiB, 32 tasks, no core dump, and a time after which systemd
  ends it. Its standard files are sockets: systemd may not take a pipe from the
  broker under SELinux. It gets the copy key on its standard input and adds the
  messages over IMAP. What it says is checked against what the broker knows
  (`internal/mailcopy/broker.go`).
- **Nothing twice, nothing lost.** Before a batch goes out, the broker writes
  down which messages it has and what the folder held (`intent`), and once it
  arrived adds them to the list of what is here (`copied`). A copy that was cut
  off compares the folder with `intent` first. When other mail arrived in the
  same moment and nobody can say what is here, the batch is sent again and
  counted as `doubled`. `TestMailCopyCutOffAnywhere` cuts a copy off before
  each write.
- **It ends with its mailbox.** Suspending or deleting the account, deleting
  the mailbox, turning email off and stopping the broker end the copy
  before they answer, or after ten seconds. The mailbox is known by Stalwart's
  id, before and after each round, so one that was made anew under the same
  name gets nothing. A broker that was killed leaves a program without its
  standard input, which ends; the next broker stops the unit, empties the stage
  and shows the copy as `interrupted`.
- **The spam filter does not learn from it.** Stalwart takes each message added
  to Junk as a sample for the filter of all mailboxes. The broker notes which
  samples the mailbox has before (`samples`) and removes the new ones after;
  `emailFollower` does what is left when Stalwart did not answer.
- Messages over 50 MiB, and those the mail server refuses, stay on the old
  server and are in the report, with neither sender nor subject. Those the old
  server lists and does not hand over are its `unfetched`.

What is kept is beside the key: `copy`, `copied`, `intent` and `samples`, root's
alone. An older broker leaves these files as they are. Each `problem` is
explained in `mailcopy.go`; the log has more on `failed` and `unsaved`.

### Finishing

`POST /finish` ends the move of mailboxes, once the domain's new mail arrives
here (`mailfinish.go`, `store_mailfinish.go`). It needs neither the old server nor
an open migration. The mailboxes, their mail and their passwords stay as they
are. What can be refused is refused before the first mailbox: one that no move
brought, or that is not `ready` (409 `mail_copy_not_ready`), one that is being
copied (409 `mail_copy_busy`; the others can be finished meanwhile), and a
suspended website, whose keys cannot remove themselves. Then each in turn:

1. The record says `begun`, and nothing is copied into the mailbox any more.
2. A last batch that got no answer is looked for in the mailbox, as the next
   copy would, so that the report counts it. If nobody can say, or another
   mailbox is being copied, it stays among those that were found and are not
   counted as copied.
3. What the copy taught the spam filter is taken back, which needs the key.
4. The key removes itself. Neither the broker's API key nor anyone else but the
   mailbox may do it. The broker then signs in with it: only when Stalwart
   answers 401 is it gone. An error, no answer, and the 403 of a mailbox that is
   shut leave it open, with 503 `mail_finish_key` and the `mailbox`. So does
   step 3 when Stalwart does not do it.
5. Its file and what is kept for copying go. `copy` stays, which is the report.
6. The record says `done`.

A broker that is stopped anywhere in between leaves `begun`, and asking again
does the steps once more. The key's file is there for as long as the key may
open something. `TestMailFinishCutOffAnywhere` cuts before each write and each
change at Stalwart, also with the change made and its answer lost.

Other causes have their own answers. 503 `mail_move_unsaved`: this server's disk
does not take a write. 503 `mail_finish_state`: the record or a file cannot be
read; the log says which. For the file of a key, nobody here can then ask whether
the key is gone. It ends 30 days after it was made, and Finish goes on once that
file is right or was removed by hand. 409 `mail_copy_busy` with a `mailbox`: a
copy began just before its `begun` and did not end when it was asked to. With a
`mailbox` in the answer, that one is at `begun` and those before it are finished.
Without one, nothing was begun.

Between two mailboxes other changes of email on this server go first. The
website, its revision and the record are then checked again. A mailbox that was
deleted meanwhile is left out. 503 `mail_move_stopped` names the first one that
was not begun because the check failed, for example when the website was
suspended.

A key also counts as gone when it was refused from the start: it ended, or its
mailbox is gone. What is kept for a mailbox that was deleted, or made anew under
its name, is removed, and nothing is asked of the new one. A finished mailbox
cannot be copied into again, nor brought again until it is deleted.

One key can stay behind: when the answer to its making was lost, nobody here has
its secret, and it ends after its 30 days.

## Migration

Migration v1 (the product plan's Phase 1) moves one website account
from a cPanel server, over root SSH, into a Sifruno account of the same
name. Its files and databases are copied once: what changes on the old
website after that does not come along. Mail stays on the old server; its
mailboxes can be made here afterwards (Mailboxes from the old server, above),
with a later copy for new mail. DNS stays as it is until a person changes it;
the old zone's records are kept for an import. The panel's website job
(`internal/wizard`, kind `migration`) drives it; the broker does every
root step. The design, with the owner's choices recorded from Jev on
2026-11-24:

- Source access. `POST /v1/migrations` (`host`, `port`, `reason`) makes a
  new ed25519 key for this migration only, in `<state>/migrate/<id>/`
  (root 0700, key 0600), and reads the source's host keys with
  `ssh-keyscan`. Nothing is trusted yet. The panel shows each key's SHA-256
  fingerprint and a one-line command the admin runs as root on the old
  server: it appends `restrict <key> sifruno-migration-<id>` on a line of
  its own (`printf '\n%s\n'`, so a last line without a new line stays
  whole) to `/root/.ssh/authorized_keys` (Jev: admin pastes the line, 0.88, over
  typing the root password once). Sifruno never sees a source password.
  `POST /v1/migrations/{id}/host-key` (`fingerprint`, `reason`) pins the
  offered key whose fingerprint the admin compared with the old server's
  own (`ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`); before that no
  command runs there. A migration lives 24 hours, at most 16 at a time.
  An expired one is ended as a finish ends it, with the key the broker
  still holds, by a sweep that runs in the background at start and every
  30 minutes, and before a new migration opens; a folder no record names
  is removed then too.
- Every source command is fixed: `internal/cpsource` builds it from fixed
  words and names that passed strict patterns, and cites cPanel's public
  API page for each (`whmapi1 listaccts`, `domainuserdata`,
  `php_get_vhost_versions`, `export_zone_files`; `uapi Mysql
  list_databases`, `list_users`);
  `crontab -l -u`; SQL to the source's MariaDB on standard input (`SHOW
  CREATE USER` for each user's `mysql_native_password` hash, the
  `mysql.db` grant table); the dump tool; `printf '%s\n'
  "$SSH_CONNECTION"` for the address the source sees this server come
  from. ssh runs as
  `/usr/bin/ssh -F /dev/null -T` with `BatchMode`,
  `StrictHostKeyChecking=yes`, only the migration's key and known_hosts
  under the alias `sifruno-migration-source`, no agent, no password
  prompt, no forwarding, as root.
- With the old server's WHM login (D-0005), `POST /v1/migrations` carries
  `via: "whm"`, and the record keeps it. The panel, as itself and never as
  root, holds the WHM login in memory for that connection only, adds the
  broker's public key line through WHM's API, and fetches over HTTPS what
  the copy asks of cPanel: WHM API 1 `listaccts` for the account,
  `domainuserdata`, `php_get_vhost_versions` for its virtual host, and
  UAPI `Mysql list_databases` and `list_users` through `uapi_cpanel`, and
  for the certificate step alone `fetch_vhost_ssl_components` for the
  site's virtual host. (It also asks `export_zone_files` for the domain's
  DNS zone and keeps the answer itself; the broker is not sent it.) Plan, `migrate-files`, `migrate-database` and
  `migrate-certificate` carry them as `cpanel` (at most 1
  MiB a request) and the broker reads them with the same `cpsource`
  parsers and checks as the same answers over SSH: they are the old
  server's word either way. For such a migration the broker runs no
  `whmapi1` or `uapi` over SSH (a hijacked or broken cPanel refuses there;
  rsync, the dump, `crontab -l` and SQL are not cPanel's tools and still
  run over SSH), refuses a step without `cpanel`, and does not list
  accounts itself; an SSH migration refuses `cpanel`.
- `GET /v1/migrations/{id}/accounts` lists the source's accounts, each
  with its main domain's PHP package from `php_get_vhost_versions` when
  the old server answers it (a server that does not still lists its
  accounts; the panel lists them the same way through WHM, and a backup
  file's one account has its `userdata` `phpversion`);
  `POST /v1/migrations/{id}/plan` (`username`, `reason`) reads one: its
  domain, home and document root (which must be `<home>/public_html`), PHP
  package, databases and users (a database or user whose name lacks the
  `<user>_` prefix, or holds other characters than letters, digits and _,
  stays on the old server with a `not_carried` note saying why and what to
  do; the rest still moves), each user's hash and grants, its crontab, the address the source sees
  this server come from (`client_address`, empty when its sshd does not
  say: verify then fails every folder open to some addresses only), and
  the tier. For the tier
  rsync fetches only the `.htaccess` files of the home and public_html, and
  public_html's own `.user.ini`, into a root-only staging folder, and
  `internal/htaccess` scans and converts them there. The answer carries the hashes: the panel hands them to its
  database service on standard input and records none.
- The domain's DNS zone (issue #159). A plan over SSH ends with `whmapi1
  export_zone_files` for the domain, and a backup file's takes
  `dnszones/<domain>.db`; the answer's `dns_zone` is that zone file as text,
  at most 256 KiB. The broker does not parse it, keeps no copy and writes
  no record from it: the panel keeps it with the move and offers its
  records later, through `SetDNSRecords` like any other import. A zone that
  cannot be had (an old server from before cPanel's function or without
  its DNS role, a zone that is too large or empty) never stops the plan:
  `dns_zone` is empty and a `dns` item in `not_carried` says why. A backup
  file that never held one says so in an `info` item, which keeps no
  cutover gate closed.
- Tier (Jev: refuse what is not Native, 0.96; then D-0003, 0.93: build a
  fail-closed converter first). Only OpenLiteSpeed serves hosted accounts
  today. Native means rewrite rules, access rules the converter
  turns into OpenLiteSpeed config (`internal/htaccess` convert.go: deny
  all, deny all with a `<Files>`/`<FilesMatch>` allow-list such as
  Akismet's, IP lists, `<IfModule [!]mod_authz_core.c>` pairs that agree,
  Basic password folders), and lines OpenLiteSpeed ignores that a handling
  class covers (`internal/htaccess` handling.go): harmless to ignore
  (Expires, FileETag, compression, caching and security headers, plain
  `AddType`, `AddDefaultCharset`), handled by Sifruno (cPanel's PHP handler
  block, `Options -Indexes`), converted (redirects, error pages, and the
  root `.htaccess`'s `php_value` and `php_flag` lines of the settings
  phpsettings.go lists, with checked values), or a warning (CORS and
  `X-Robots-Tag` headers). The
  plan lists each converted file and what it became (`converted`), the
  warnings (`tier_warnings`: those headers; a `memory_limit` above the
  1024 MiB a new account's PHP may use, which the copy lowers to it; a
  `.user.ini` in public_html that makes PHP run a file before or after
  every script, such as Wordfence's extended protection, which this
  server's PHP does not read; and a PHP handler naming
  another version than the plan's, which the panel shows as notes that keep
  the cutover gate closed until accepted), or why a site was refused, line by
  line (`tier_refusals`, "file line N (directive): reason", paths relative
  to public_html), with `tier_access` when an access rule is the reason and
  `tier_fix` naming the lines to change. A site with anything else
  OpenLiteSpeed would ignore (an unconverted access rule, an unknown
  directive, a line no class covers, a `.htaccess` below a converted folder
  or in the home above public_html, or a rewrite rule whose result could be
  a file path, which OpenLiteSpeed would serve without the folder's check)
  is not put live, not even on the preview. The panel stops before it
  creates anything; only an access rule would open a folder, and only then
  does its message say so. `migrate-files` scans and converts the copied
  files again and refuses before they reach the home.
- Protected folders (`folders.go`, needs human review). When the copy
  converts, `migrate-files` puts the folders live before `cp` runs: each
  realm's user file is read from the root-only staging copy by handle,
  never following a link, must lie in the source home, and keeps only
  `user:hash` lines whose hash OpenLiteSpeed checks against the password
  alone: `$apr1$`, `{SHA}`, `$2y$` and `$2b$`. A crypt hash (DES, `$1$`,
  `$5$`, `$6$`) refuses the copy and names the user whose password must be
  set again, because OpenLiteSpeed 1.9.4 would also accept its stored text
  as the password (owner's review over Jev's 0.59 for keeping them); it is
  written root-owned to
  `/var/lib/sifruno-realms/<site>/realmN.htpasswd`, readable by the web
  server user alone through an ACL (Jev: root copy, 0.91, over reading the
  tenant's file). Then the folders are journaled as one `folders`
  operation and the site list is written, tested and reloaded, or the
  files are removed and the copy stops (`tier`). olsweb renders one regex
  context per folder with rewriting off inside it. The answer lists the
  folders and the URLs verify checks: 403 for a closed folder, 401 for a
  password folder, the same for the first real subfolder below each of
  them (by name, a name a URL holds as it is, from the staged copy), 200
  for up to three real files a closed folder leaves open, and each folder
  open to some addresses only with its rule, from which verify works out
  what each site must answer the address it sees verify come from (D-0002).
  The root `.htaccess`'s redirects, error pages and PHP settings join the
  same journaled set; olsweb writes the PHP settings as the vhost's
  `phpIniOverride`, `memory_limit` no larger than the account's memory
  (each lsphp process's address space), so they are in force before `cp`
  makes the files reachable.
  A delete removes the site's realm files. The folders are a
  snapshot: a later edit of the tenant's `.htaccess` or user file changes
  nothing.
- `POST /v1/accounts/{id}/migrate-files` (`migration`,
  `expected_revision`, `reason`) copies as a restore does. The account must
  be active, at its revision, and its name the source account's; the
  broker reads the source's home itself. On the old server the sender
  runs as the account, never as root: `--rsync-path=/usr/sbin/runuser -u
  <account> -- /usr/bin/rsync` (rsync hands it to the source's shell as it
  is; every word is fixed or the checked account name). A tenant that
  swaps a folder for a link to `/root`, or holds a hard link to a file it
  may not read, gets nothing it could not read itself; what the account
  may not read stops the copy (rsync 23) with that reason. The `.htaccess`
  fetch for the tier runs the same way. Here rsync runs as root into a fresh
  staging folder under `/var/lib/sifruno-restore` (root 0700), with
  no owner copied (the staged files are root's, then root's and the site's
  group as a restore's are, so they never count against its quota),
  `--sparse`, setuid and setgid bits dropped, no device
  or special files, one filesystem, and the mail, settings, logs, `.ssh`,
  `ssl` and cache folders of a cPanel home left out. The source's disk
  figure only decides whether the copy starts: the staging disk is read
  every 2 seconds while rsync runs, and rsync is stopped (`space`) before
  the margin is crossed. The staged home and
  public_html get the modes the broker records (0750); a public_html that
  is a link is refused. Then the staging folder becomes root:<site group>
  0750 and `cp` runs as the site's user, then the mode fix, exactly as the
  restore's copy does, so files keep the old server's modes, and the web
  server's access is granted again. Root writes nothing
  into a path the tenant controls, and the tenant never holds the key.
  For a live site the unchanged site list is then installed once more
  (`ApplySites`, a graceful restart), while the account is still busy:
  OpenLiteSpeed reads a site's `.htaccess` (its rewrite rules) only when it
  restarts, and the protected folders' restart ran before the files were
  in the home (D-0004). If it fails, the step is `reload`: the files are
  in place, but the rewrites are not in force.
- Group read (D-0001). The copy gives files the site's own group, so what
  the old web server read through the group alone (a 0640 file, a 0750
  folder, group `nobody` on cPanel or `apache` on a plain Apache) would
  be closed to OpenLiteSpeed. rsync marks the groups (`-g
  --groupmap=nobody:<site gid>,apache:<site gid>,*:0`, by the source's
  group names); before `groupStaged` takes the marks away, each marked
  folder with group read and traverse, or regular file with group read,
  that others may not read is listed. On the staged copy, while the
  staging folder is root's alone, each gets one named ACL entry for the
  web server user (`r--`, `r-x` on a folder), reached from the staged
  home's handle one folder at a time without following a link, with the
  mask equal to the group bits so the mode stays; `cp --preserve=mode`
  carries the ACL into the home. Nothing else changes: no mode, no group,
  no other path. A folder the group may only traverse (0710) gets
  nothing, so a file below it stays closed to the web server.
- `POST /v1/accounts/{id}/migrate-database` (`migration`, `database`,
  `expected_revision`, `reason`): the database must exist here (the panel
  made it, with the same name, and the user with the same hash, so
  wp-config.php needs no edit), be listed on the source under the account,
  and hold no view, trigger, routine or event there (one that does is
  refused as `database_objects`, naming them). The dump streams over
  SSH into the staging folder under the same 32 GiB cap and disk margin as
  a backup, and loads as the site's user through the restore's temporary
  MariaDB user. Every table's rows are then counted on both sides (the
  source after its dump); the answer lists them, and the panel reports a
  difference.
- `POST /v1/accounts/{id}/migrate-certificate` (`migration`,
  `expected_revision`, `reason`) copies the certificate the old site
  serves, so the moved site answers https before its DNS changes. The
  account must be live, the old server's account of the same name and
  domain (as for `migrate-files`), and the old server is asked for WHM API
  1 `fetch_vhost_ssl_components`, filtered to the virtual host whose
  `servername` is the account's domain, so no other site's key is printed.
  It is copied only when the leaf is not self-signed, is valid now and for
  7 days more, covers the account's own domain as a browser checks it
  (a wildcard counts), chains through its own text and the CA bundle (in
  any order) to an authority in this system's trust store, with at most 4
  certificates served (the root left out), and its key is an EC P-256 or
  P-384 or RSA 2048 to 4096 key that matches it. It is then installed by
  the certificate operation's own steps (staged, journaled, tested), with
  one difference from `SetCertificate`'s fit: a copied leaf may name more
  than the site's domains (its `www.`, `mail.` and other names there),
  and only the site's domains among them are mapped on the HTTPS listener;
  a leaf whose names are not all plain domains, or more than a site has,
  records no `names` and covers the account's own domain. One that cannot
  be used, or none, answers `copied: false` with `refused` (`no_certificate`,
  `self_signed`, `not_yet_valid`, `expired`, `expires_soon`,
  `other_domain`, `untrusted`, `key_mismatch` or `unusable`) and plain
  words in `detail`, and changes nothing; the move goes on. The key is in
  no record, journal row, answer or error: only in the staged pair and the
  site's live files, as an issued certificate's.
- `POST /v1/accounts/{id}/temporary-https` (`expected_revision`, `reason`)
  is for a moved site left without a certificate (Temporary https, above).
- `POST /v1/migrations/{id}/finish` (`reason`) removes the key's line from
  the source (`sed` on whole lines `restrict ssh-ed25519 <blob>
  sifruno-migration-<id>`), proves it in the same sign-in (`grep -c -F`
  then counts the lines of root's `authorized_keys` that still hold
  `<blob>`, and only its count of 0 is a proof), and removes the local
  folder and record whatever the source answered. It signs in once: a
  second sign-in to prove it would be refused, and OpenSSH 9.8 and later
  (`PerSourcePenalties`, on by default) hold each refused sign-in against
  this server's address, so a source would refuse this panel for a while
  after a few moves. A line not proved removed (the source unreachable,
  the removal refused, a line the removal does not match that still holds
  the key, a cPanel or WHM migration whose host key was never confirmed) is
  kept as a stale line before the migration is forgotten: its server, SSH port and the exact
  line to remove. `GET /v1/migrations/stale` lists them; `POST
  /v1/migrations/{id}/stale-cleared` (`reason`) drops one once the admin
  removed it by hand. A finish of a migration already ended answers its
  stale line, never "removed"; one with neither is not found.
- Locks: `migrateMu` guards the records only; no source command runs
  under it, so a plan waiting for `backupMu` behind a long backup never
  holds up the admin's finish.
- A failed step answers 422 `migration_failed` with the step, the
  broker's own words (`detail`) and, apart from them, the end of the error
  output only (`output`): what a source command printed on standard output
  can hold password hashes. The panel shows `output` under Technical
  details only and explains each step (D-0006): `unreachable`,
  `key_refused` and `host_key_changed` are read from ssh's own message
  (`connect` when it names none), `cpanel_tool` is whmapi1 or uapi exiting
  with an error, `cpanel_output` is their answer not in its documented
  JSON, `account_missing` an account the old server does not have; then
  `host_key`, `source`, `tier`, `space`, `fetch`, `copy`, `reload`,
  `database`, `database_objects`, `dump`, `import`, `compare` and
  `remove_key`.
  Copies run one at a time with backups (they share the staging root and
  the temporary users), and their root-side leftovers go through the
  backup leftover list.

Not in v1: IPv6 source addresses, a certificate the old server's
authority does not vouch for (the copy then has temporary https until a
certificate for it is issued), parked and addon domains (listed, not added;
`www.` of the moved domain is added as an alias), the Compat
tier, and a panel page to change a converted password folder's users.

Known gaps, found in review and not fixed in v1:

- The plan's `.htaccess` fetch does not bring a folder reached through a
  link, so such a site plans as Native; the copy's own scan then refuses
  it (`tier`) and the panel's job removes the account it made. Fail-closed,
  but later than the plan promises.
- A finish, or an expiry, does not stop a copy already running with the
  key (up to its two hours).
- A home holding files the account may not read (root's, another
  user's) cannot be moved until they are given to the account or removed
  on the old server.
- Grants are copied as the narrower set: a grant on a name with an
  unescaped `_` covers that one database only, and one on a `%` pattern is
  left out (the job notes it).
- A source host that resolves to a private (RFC 1918) address is
  accepted: admins move sites from their own private networks.
- The plan fetches only `.htaccess` files, so a password folder whose user
  file is missing, outside the home or holds a hash shape this server does
  not keep plans as Native and is refused at the copy (`tier`).
- Verify expects a folder open to some addresses only to answer the old
  site's client as the address the source's sshd saw this server come
  from. If the site's HTTP reaches the old server another way (a proxy or
  CDN in front of it, IPv6 where SSH used IPv4), the check can fail; it
  fails closed, and a person checks the folder and accepts.

### From a cPanel backup file

`POST /v1/migrations/archive` takes a backup file the admin uploaded
(`cpmove-USER.tar.gz`, `USER.tar.gz`, `backup-…_USER.tar.gz`): one framing
line with its exact `size` (at most 32 GiB) and the reason, then the bytes
(`decodeFramed`, as a file upload). The broker writes it as
`/var/lib/sifruno-mailfile/<id>/archive`, root 0600, in a folder of its own
(root 0700), after a room check. That is beside the state, which an update and a
rollback copy whole; a file that an older broker put in
`<state>/migrate/<id>/` serves there until its migration ends. The broker reads
it with `cpmove.Read` (docs/migration-design.md): one TAR stream, every size, count and path
bounded (100,000 files and folders, and two million more of mail, logs and
the other parts that do not move, one per message in a mailbox), names
outside the archive's one top folder refused, links out of the home, hard links and special files left out with a reason (a website's `.htaccess` that is one, or that leads out of the home from above the website, stops the move instead), setuid,
setgid and sticky bits dropped. The record has `via: "archive"`, no host,
port or keys, and what the file holds (account, domain, databases, the
old home's path, what does not move); it lives 24 hours like any
migration, and finishing or expiring it deletes the file before the answer. The
record goes too when the file is not there: a state that was put back can name
one, and no copy of the state has it. The upload runs
outside `migrateMu`; its id is reserved meanwhile so the sweep does not
take its folder for a stray one.

The steps are the SSH path's with the file as the source: the plan reads
the file's metadata and stages only its `.htaccess` files for the tier;
the copy extracts the home (`homedir/`, the same parts left out as the
SSH copy's excludes) through an `os.Root` into the root-only staging
folder, within the free space margin, and from there it is the same
`placeFiles` as rsync's staged copy: groups and modes, the scan and
conversion again, protected folders first, `cp` as the site's user. A
database step extracts `mysql/DB.sql` alone and loads it as the site's user
through the temporary MariaDB user; with no live database to count
against, each table's source count is the copy's. The certificate step
reads `apache_tls/DOMAIN` and checks it as an SSH move's certificate. No
command runs on any other server.

The same route takes a DirectAdmin user backup
(`user.ADMIN.NAME.tar.zst` or `.tar.gz`), a CyberPanel website backup
(`backup-DOMAIN-DATE.tar.gz`) and a Plesk backup of one subscription
(`backup_DOMAIN_DATE.tar`): the four are told apart by what is in the file,
never by its name. `internal/dabackup`, `internal/cyberbackup` and
`internal/pleskbackup` read those three into the same model. The record's
`archive.panel` is `directadmin`, `cyberpanel` or `plesk`, empty for cPanel,
and a file that no longer reads as that panel's is refused. The operations and their fields are the same. A backup
that reads and is not moved fails at `archive_refused`, with the reader's
words. In a DirectAdmin backup `domains/DOMAIN/public_html` is the home's
`public_html`: an `.htaccess` in `domains/` or the domain's folder is treated
as one in the home (`home_htaccess`), and an `AuthUserFile` under
`domains/DOMAIN/public_html` is read from `public_html`. In a Plesk backup
`httpdocs` is the home's `public_html`, and a link by the old name leads to
it; the old home is `/var/www/vhosts/DOMAIN`. A release from
before this field cannot read such a record (docs/installation.md, going
back). A file in zstd is read as one in gzip is, with the same bounds on
what it may unpack to; one that needs more than 128 MiB of memory to unpack
(`zstd --long`, which none of these panels is known to use) is refused. No
backup from a real DirectAdmin, CyberPanel or Plesk server has been read
yet.

### From another Linux server

`POST /v1/migrations` with `via: "server"` opens a migration to a server
that is not cPanel (Plesk, DirectAdmin, HestiaCP, CyberPanel, a plain
Apache or nginx server with PHP-FPM) exactly as the SSH path does: its own key, the host
keys read and one confirmed before any command runs, the same lifetime,
finish and stale lines. Its key line goes onto the server only after the
host key is confirmed, so one stopped or expired before then records no
stale line: there is none to remove. What it reads is the web server's own view of its
configuration, through `internal/sitesource`'s fixed commands, each run as
root over the migration's SSH with every path checked first:

- `GET /v1/migrations/{id}/sites` lists the websites: `nginx -T` (every
  file nginx read), `httpd -S` or `apache2ctl -S` (the files that hold
  virtual hosts, each then read with `head -c`, from `/etc/httpd`,
  `/etc/apache2` or DirectAdmin's users' folders only, at most 64 of 1 MiB),
  `httpd -M` or `apache2ctl -M` (`ApacheModulesCommand`, which PHP module
  Apache loads),
  OpenLiteSpeed's `httpd_config.conf` and each virtual host's `vhost.conf`
  or `vhconf.conf` below `/usr/local/lsws/conf`, and DirectAdmin's
  `/etc/openlitespeed` (and its `conf.d`) and each user's
  `/usr/local/directadmin/data/users/USER/openlitespeed.conf` (no file read
  through a link; a link's name and target printed instead; each at most
  1 MiB, base64 so one file's lines cannot pass for another file, at most
  16 MiB in all; `include` lines followed only to files the command
  printed), each PHP-FPM's main configuration and the files its `include`
  lines name below `/etc`, `/opt/plesk/php`, `/usr/local/phpXY` or
  DirectAdmin's users' `php-fpmXY.conf` files, and the
  `/var/www/vhosts/system/DOMAIN/etc/php-fpm.conf` Plesk writes for a
  domain it gives a PHP-FPM of its own, when root owns it, its `etc` and
  the domain's folder, with no link (at most five deep and 1000 files; an
  include line in a DirectAdmin user's file, or a relative one in Plesk's
  per-domain file, is not followed, and each line not followed is named),
  else the pool folders file by file:
  each pool's section, `listen`, `prefix` and PHP setting lines, and each
  `php-fpm -v`, `stat` of
  each document root (which must be a folder below `/var/www`, `/srv`,
  `/home` or `/usr/share/nginx/html`) and of every folder on its way, and
  wp-config.php read as the folder's owner (`runuser -u`). A link anywhere
  on the way is refused, and so is a folder on the way that another user
  could swap for one: each must be root's without group or other write,
  or the document root's own owner's when that is not root. A root-owned
  document root is refused too when `find -P` finds anything in it that
  another user owns, or a folder the group or others may write, since
  root reads it. Each site comes with its domain, aliases,
  folder, owner, PHP, the database wp-config.php names, the name it gets
  here, and what does not move (`not_carried`) or stops it (`refused`,
  each with its file and line). No password or hash is in the answer.
  A domain nginx passes on (`proxy_pass`) to an Apache virtual host for the
  same name, at the address and port it listens on, is listed once, as
  Apache's site, with a note that nginx in front is not carried; each
  nginx line there is judged, and one that answered requests before
  Apache saw them (a `return`, a `rewrite`, an `allow` or `deny`, PHP
  handed to PHP-FPM by nginx) refuses the site, naming the line. A domain
  that OpenLiteSpeed and nginx or Apache both name is refused.
- `POST /v1/migrations/{id}/plan` with `site` (the domain) and `username`
  (the account name here) reads that site again. A site whose block has a
  line `sitesource` does not convert answers a plan that is not Native,
  line by line, and the panel makes nothing. A WordPress site's database
  moves under the account's prefix (`wordpress` becomes
  `<account>_wordpress`, its user `<account>_wpuser`) with the same
  password: the plan carries the user's mysql_native_password hash made
  from wp-config.php's password, which the broker keeps no copy of. The
  site owner writes wp-config.php and the dump runs as the database's
  root, so the database moves only when the site proves it is its own: it
  is not one of the server's own (`mysql`, `information_schema`,
  `performance_schema`, `sys`), its user is not `root` (whom MariaDB's
  `unix_socket` and MySQL's `auth_socket` let in from root with any
  password), the user wp-config.php names signs in to the old server's
  database at localhost with the password it gives, and that user has a
  grant on that database (`mysql.db`, as for cPanel). The sign-in
  (`sitesource.DatabaseSignInCommand`) runs over the migration's SSH, as
  root there, on the database's own socket: `mariadb` or `mysql` reads the
  user and password as an option file on standard input
  (`--defaults-extra-file=/dev/stdin`, each value quoted), with HOME
  pointing nowhere so root's own `~/.my.cnf` cannot take their place, and
  prints `CURRENT_USER()`, which must be that user at localhost. So the
  check holds whatever way the user signs in, MySQL 8's
  `caching_sha2_password` too. A database wp-config.php does not name
  plainly, one on another server, or one the site does not prove is its
  own does not move, and the plan says why.
  A site with no wp-config.php moves a database the admin typed in the
  panel: the plan and `migrate-database` take `typed_database` (`name`,
  `user`, `password`), refused for a WordPress site, a cPanel move and a
  backup file. The broker proves it is the site's with the same checks,
  the typed password on standard input only (`typedServerDatabase`),
  carries it under the account's prefix with the hash made from that
  password, and proves it again before the dump. The site's own
  configuration is not changed: the plan names the new database and user
  to put there before cutover. The password is in no plan, error,
  command or record.
  The folder owner's crontab is read
  (never root's). The website's links meet the link rule every Source's
  links meet (`archiveLinks`) before anything is made or staged: the
  document root is listed with `rsync --list-only` as the copy reads it
  (the sender as its owner, the copy's filesystem and nginx's `.htaccess`
  exclude) into the model of a home a cPanel move builds (`cpmove.Home`),
  with an nginx site's converted rules where the copy writes them. The
  copy holds that folder alone, so the model is the folder alone: a link
  that climbs out of it is refused, wherever it then leads, and the links
  are named as the copy stages them, below `public_html`. The refusals are
  the other Sources' own, with "the website's folder" where theirs name
  the home.
  For the tier the document root's `.htaccess` files, and the
  `.user.ini` at its top, are fetched as its owner and scanned, as for
  cPanel; for an nginx site its converted rules
  (`sitesource.ConvertNginx`) are written as the `.htaccess` files the
  scan converts instead, with that `.user.ini` beside them, and the
  `.htaccess` files nginx never read are named as left out. The PHP
  settings PHP-FPM applied there are laid over the root `.htaccess`'s in
  PHP-FPM's order (`serverPHPSettings`):
  1. the website's PHP-FPM pool's `php_value`, `php_flag`,
     `php_admin_value` and `php_admin_flag` lines. `FPMPoolsCommand` reads
     them with their line numbers, and `ResolvePHP` finds the pool where
     the handler points, or the only one for an Apache virtual host with
     none. The first line of a kind wins, and a `php_admin` line wins over
     a `php_value` one and locks the setting;
  2. nginx's `fastcgi_param PHP_VALUE`, as the PHP location received it,
     from the location, its server block or nginx's `http` block, the
     nearest that sets any `fastcgi_param`. It changes a locked setting's
     value and leaves the lock. Its `PHP_ADMIN_VALUE`, by the same rule,
     goes over it and locks the setting, as PHP-FPM applies it after
     `PHP_VALUE`;
  3. the `.user.ini`, which counts only when the site's PHP there is
     PHP-FPM, and not for a setting the pool locked with a `php_admin`
     line or nginx with `PHP_ADMIN_VALUE`.

  For an OpenLiteSpeed site the virtual host's `phpIniOverride` takes the
  pool's place (`htaccess.OLSPHPSettings`), its `.user.ini` counts only
  when the LSPHP program's `env` sets `LSPHP_ENABLE_USER_INI=on`, and the
  `.htaccess` PHP lines are named as not carried, since OpenLiteSpeed
  never read them. Its other `.htaccess` lines, which OpenLiteSpeed did
  not apply either, are converted and applied here, and the plan says so.
  An `error_reporting` value that is not a number (`E_ALL & ~E_NOTICE`)
  is named as not carried with the number the old server's PHP made of
  it: PHP reads the setting with C's `atoi`, and LSPHP passes the value
  as it stands, so such a value was 0 there and the website reported no
  errors. `docs/proofs/server-openlitespeed/transcript.txt` checks this
  reading against a real OpenLiteSpeed 1.9.5 and LSPHP 8.3.37.

  For an Apache site whose PHP was mod_php the virtual host's own
  `php_value`, `php_flag`, `php_admin_value` and `php_admin_flag` lines
  take the pool's place (`sitesource.ParseApacheLoaded`): its top-level
  lines, then its `<Directory>` section for the document root over them,
  then the root `.htaccess` over both, where a `php_admin` line locks its
  setting against what comes after. A line in an `<IfModule>` for PHP's
  module counts exactly when that condition held under Apache's list of
  loaded modules (`apacheModules`); an Apache that lists none leaves the
  version to the virtual host's sections when they name one only, with a
  note asking to check. A `<Directory>` path counts as Apache cleans it
  (`//`, `/./` and `..` as `path.Clean` reads them). A line in any other
  section is named as not carried; one in a `<Directory>` with a wildcard
  or a regular expression, or a `<DirectoryMatch>`, with a note that
  whether it applied to the site is not known
  (`docs/proofs/server-move-modphp-notes`).
  `docs/proofs/server-move-apache-sections/transcript.txt` checks
  this reading against Apache 2.4.58 with mod_php 8.3.6.

  Which PHP ran an Apache site is first judged by the handler Apache's
  main server gives PHP files (`ApacheMain.handler`, read by
  `ParseApacheMainLoaded` from the files `httpd -t -D DUMP_INCLUDES`
  lists): its `SetHandler` and `AddHandler` lines for PHP files at the top
  level and in `<Files>`, `<FilesMatch>`, `<Directory>` and `<IfModule>`
  sections, merged under the virtual host's as Apache merges them, with a
  section for a module held exactly when `httpd -M` lists it and, for a
  shared one, its `LoadModule` line came first. Debian's `php8.x-fpm.conf`
  enabled beside mod_php hands PHP files to PHP-FPM, RHEL's `php.conf`
  hands them to `www.sock` unless mod_php is loaded, and DirectAdmin's
  virtual host `AddHandler` in `<If "-f %{REQUEST_FILENAME}">` goes over
  its main server's. Where the main server's line hands PHP to PHP-FPM,
  the site's pool is the one at that socket and the virtual host's PHP
  lines are named as having done nothing; where it hands PHP to mod_php
  (`ServerSite.ModPHP`), no pool is taken, the plan names the line, and
  the version is the one the `LoadModule` line's library names
  (Debian's `libphp8.3.so`), or else the one of the PHP package the old
  server's rpm says installed that file (`ModPHPPackagesCommand`, run only
  then: `php`, or Remi's `phpXY-php`, of the module's major version), or
  else, with a note that says why the package did not decide and asks to
  check it, the server's only PHP-FPM of the same major version. A site
  that only its virtual host's own PHP lines make mod_php
  (`PHPValue.ModPHP`, `ApacheMain.vhostModPHP`) takes the version the
  library names the same way, without asking rpm, and otherwise falls
  back as such a site does. A line Sifruno cannot
  judge (a condition, a pattern, a `<Directory>` with wildcards that may
  hold the site's files) is a note, and the virtual host decides alone.
  A Plesk domain's own PHP-FPM names no version in its file, so the site
  takes the one the systemd unit Plesk starts it with runs
  (`plesk-phpXY-fpm_DOMAIN_N.service`, read by `FPMPoolsCommand` with its
  `ExecStart` lines), else the server's only one, or none with a note. The
  `php.ini` that unit names is not carried, and the plan names it.
  `docs/proofs/server-move-main-php/transcript.txt` checks this against
  Apache 2.4.58 with mod_php 8.3.6 and PHP-FPM 8.3.6.

  For a mod_php site the main server's own `php_value`, `php_flag`,
  `php_admin_value` and `php_admin_flag` lines count too: those at its top
  level, in `<IfModule>` sections that hold, and in a `<Directory>` for
  the site's DocumentRoot or a folder above it. They are laid under the
  virtual host's as mod_php merges them (`mergePHP`): the main server's
  top level, then the virtual host's, then the `<Directory>` sections by
  the length of their path, the main server's first for one folder; a
  `php_admin` line locks its setting against every later one. A line
  that names the old server's own session, cache, log or temporary folder
  is named and not carried, as a pool's is, and one in any other section
  or condition is a note. A PHP-FPM site gets one note that those lines did
  nothing for it. `AddType application/x-httpd-php .php` hands PHP files to
  mod_php as `AddHandler` does where no handler line holds for them.
  `docs/proofs/server-move-main-phpvalue/transcript.txt` checks both
  against Apache 2.4.58 with mod_php 8.3.6 and PHP-FPM 8.3.6.

  The plan names the file and line each came from, and says which ones
  the old server locked with a `php_admin` line. The copy (`placeFiles`)
  carries the same into the vhost's `phpIniOverride`, a locked one as
  `php_admin_value` or `php_admin_flag`, so the site's own `ini_set`
  cannot change it here either (`docs/proofs/server-move-leftovers`).
  Settings the old server gave single folders (an Apache `<Directory>`
  under mod_php, a folder's `.user.ini` where PHP read them, an
  OpenLiteSpeed context that only sets PHP) carry as the conversion's
  `PHPFolders`. `serverPHPSettings` and `modPHPSettings` lay them as the
  old server did, and the plan lists them per folder. The copy writes one
  context per folder while the folder exists (`docs/proofs/folder-php`).
  The preflight fetches every folder's `.user.ini`; for an nginx site,
  `keepFolderUserINIs` moves each into its folder beside nginx's converted
  rules, following no link.
- `migrate-files` reads the site by the account's domain again and copies
  its document root with rsync, the sender as the folder's owner
  (`runuser -u OWNER -- /usr/bin/rsync`, root only when root owns the
  folder), into the root-only staging folder as `public_html`, with the
  groups `nobody`, `apache`, `www-data` and `nginx` marked for the web
  server's read (D-0001). An nginx site's `.htaccess` files stay behind and
  its converted rules are written in their place, and a WordPress site's
  `wp-config.php` has its first `DB_NAME`, `DB_USER` and `DB_HOST`
  pointed at the names here, on that staged copy. What was staged is
  then walked into the model and judged by the link rule again, since
  the folder may have changed since the plan, before `placeFiles`
  does what it does for cPanel: the scan and conversion again, protected
  folders first, `cp` as the site's user.
- `migrate-database` takes the name here; the broker reads the site's
  wp-config.php again and copies only the database it names, dumped on the
  source under its own name and loaded under the one here.
- `migrate-certificate` reads the certificate and key files the site's
  block names, as root, from `/etc/letsencrypt`, `/etc/pki`, `/etc/ssl`,
  the web server's folders, Plesk's `var/certificates` and a DirectAdmin
  user's `domains` folder only (`sitesource.TLSRead`), and checks them as
  an SSH move's. A file that is both, as Plesk's, is read once and parted
  into its certificates and its one private key. For HestiaCP's and
  VestaCP's files in the user's home it reads the panel's own copy below
  `/usr/local/hestia/data/users` or `/usr/local/vesta/data/users`, after
  `stat` shows each folder on the way and the file root's alone, no link
  (`TLSPathCommand`, `ParseTLSPath`). An Apache site's
  `SSLCertificateChainFile` is read whenever it is set, and its
  `SSLCACertificateFile` only without one and beside a certificate file
  with the leaf alone, as mod_ssl sends the chain (`serverTLSChain`); the
  certificate step installs the shortest chain that verifies. A chain or
  CA file the copy needs but cannot use stops it, naming the file. A
  virtual host that sets neither takes the main server's line
  (`apacheMain`: `ApacheIncludesCommand`, then the files it lists in
  Apache's configuration folders, read by `ApacheIncludes.FilesCommand`,
  then `ApacheMain.Inherit`), and the refusal names that line. A virtual
  host that turns TLS on and names no certificate takes the main server's
  certificate and key the same way, and a relative certificate, key,
  chain or CA path is read below the last `ServerRoot`; the plan's notes
  name those lines. An Apache that lists no files, or files that cannot
  be read, leaves a note on each site with a certificate and no chain of
  its own, and on each relative path, and the listing goes on. The same
  walk gives a `${VARIABLE}` that no file it read sets the value of the
  Define table `httpd -S` printed (`ParseApacheDefineTable`,
  `ParseApacheMainDefined`), only where no line Apache read at or after
  that line can have changed it; it asks the old server nothing more.

Not carried from such a server yet: a database of a site that is not
WordPress unless the admin types it in (no file says which one it uses),
a WordPress database whose user is not a localhost user, mail, DNS and
FTP, aliases (named, not added), a domain that OpenLiteSpeed and nginx
or Apache both name, two blocks for one domain that serve it
differently, and a password folder whose document root is not a
`public_html` (its user file cannot be found in the copy).

## Export

A website can leave as a cPanel account backup, `cpmove-USER.tar.gz`,
written by `cpmove.Write` (docs/migration-design.md, Export).

| Route | Operation |
| --- | --- |
| `POST /v1/accounts/{id}/export` | `databases`, `include_key`, `reason`. Writes the file and answers when it is ready (up to two hours). |
| `GET /v1/accounts/{id}/export` | `none`; `running` with its step (`databases`, `files`) and the bytes written so far; or `ready` with the name, size, databases, whether the certificate is in, and when it expires. Never waits for a running export. |
| `GET /v1/accounts/{id}/export/file` | The finished file, `application/gzip`, with its length. |
| `POST /v1/accounts/{id}/export/delete` | `reason`. Removes the finished file; 409 while one runs. |

The checks come first and make nothing: the input; the account settled
(no unfinished operation of its own, as for a backup); the databases the
account's own (its prefix, not inside another account's, at most 16, as
the panel's registry names them for a backup); a live website (else 422
`backup_failed`, step `site`); and what only root controls. One export runs
at a time on the server (409).

Then the export's record (`hostbroker-export-v1` in the broker's database:
who asked, why, its folder) is written before anything is made. It is not
in the accounts' journal: an export changes no account, as a backup does
not. The steps:

1. Databases, under the backup lock. Each is checked as root, as for a
   backup: it must exist and hold tables and rows only. The account's
   database users are read as root from `mysql.user` and `mysql.db` (its
   prefix only): the `mysql_native_password` hash, and the grants on the
   exported databases. Each database is then dumped as the site's user:
   root makes a temporary user `sifruno_rst_<16 hex>` granted only
   `SELECT, LOCK TABLES` on it, with at most 5 connections at once, listed
   on the backup leftover list before it is made; its option file is root:<site group> 0440 in a staging folder
   root:<site group> 0750; `mariadb-dump --single-transaction
   --skip-triggers --hex-blob --no-tablespaces` runs as the site's user
   and its output comes back on a pipe into `<state>/export/<id>/DB.sql`
   (root 0600), capped at the free space beyond the margin (step `space`)
   and 32 GiB (step `dump`). The user is dropped and the option file
   removed after each dump.
2. Files. The home is read through an `os.Root` of the recorded home, which
   must be the account's: links are written as links and never followed,
   only entries the account's user owns go in, `.ssh` (this server's keys)
   stays out, and devices, sockets and FIFOs are left out. A file that
   shrinks while it is read, or stops being a regular file of the
   account's, stops the export (step `files`); one that is gone is left
   out.
3. The certificate and its key go in as `apache_tls/DOMAIN` only with
   `include_key`, read from the site's TLS folder (root 0700, files root
   0600) and only when the chain's leaf is the one the record names (step
   `certificate`).
4. The file is written as `.part` (root 0600) and renamed. It may use the
   free space beyond the margin (step `space`) and at most 32 GiB, what a
   move into Sifruno takes back (step `size`), in two hours (step `time`).
   The dumps are removed.

A finished file is removed once the panel has passed all of it on (the
panel then asks the delete), or 24 hours after it was made. A sweep at
start and every 30 minutes removes expired files, a deleted account's file,
a running record left by a broker that stopped half way, and any folder no
record names; an interrupted dump's temporary users and staging folder go
with the backup leftovers. A failed step answers 422 `backup_failed` with
the step and a plain sentence.

## Verification cost

Every request checks every account's files: its passwd and group identity (from
one cached parse, reused only while both files are the same objects with the
same change times), its home's identity and owner, and its ownership marker.
That check starts no process. The account list also reads each home's mode
and public_html, for `site_folder_changed`. The password-lock and expiry observation
needs `passwd --status` and `chage --list`, two processes per account, and
running it for all accounts on every request is what limited the broker to
about a hundred. It now runs for the account an operation touches and for a
rotating batch of 16 accounts per request, so an outside change to lock or
expiry is noticed when that account is next touched or when the rotation
reaches it, not on the very next request. With 16 accounts or fewer nothing
changes: all are fully checked every time.

`BenchmarkStoreScale` measures the store and journal at the account bound with
the fake native system. Native costs are measured on the dev VM.
