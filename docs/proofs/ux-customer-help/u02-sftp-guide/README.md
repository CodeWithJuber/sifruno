# The SFTP guide (ux-customer-help, u02)

A customer who is used to FTP with a password opened a website's Files
tab, found "How SFTP works" with one terminal command, and did not know
how to make a key, which half to paste, or which box of their app takes
which value. Under SFTP access there is now a guide, "Connect with an
SFTP app":

- it says that sign-in is by SSH key, never by password, which is the
  installer's sshd policy;
- tabs pick the app: FileZilla, WinSCP, Cyberduck or Terminal (OpenSSH
  `sftp`). The choice is kept on the page only;
- each tab has three steps: use the key you have or make one, add its
  public half to this website, and fill in the app's fields, with the
  website's own server address and username in the steps and a Copy
  button on each;
- "If it does not connect" covers a refused key, a refused or timed-out
  connection, the host key question, a password prompt, and where the
  files are.

The guide changes no request: it reads what SFTP access already reads.

**Rules, in node tests** (`web/src/lib/sftp-guide.test.mjs`, run with
`node --test web/src/lib/*.test.mjs`): every step of every app, what the
add step says for each state of the website and of its key list, the
`sftp` command for a name, an IPv6 address and a value that cannot go in
a command line, and that no sentence a customer reads names a server
file or service.

**The panel, in a browser.** `npm run panel:build`, `vite preview` on
127.0.0.1 from `web/`, then
`node sftp-guide-proof.mjs <origin> <out-dir> web/src/lib/customer-routes.json`.
The script answers every `/api/` request in the browser with synthetic
JSON. No panel server, root broker, SSH server or dev VM is involved,
and **no SFTP connection was made**. The example key in the script is
built from zero bytes; it is nobody's key.

- the unit as first built: 134 PASS, 0 FAIL;
- after the review's findings were fixed (see "Found by review"), with
  the script extended: 242 PASS, 0 FAIL on the unit's build;
- on this branch, with the other two units and the root's changes:
  `integrated-transcript.txt`, 242 PASS, 0 FAIL.

The checks cover, as a customer and as an admin, at 390 and 1440 px:

- **The tabs**, by pointer and by keyboard, and each app's steps with
  the website's own values in them.
- **Copy.** Each value has its own Copy button and its own status line.
  A refused clipboard says so in visible text, and a second copy is
  announced again. On a touch screen the button is 44 px.
- **The add step, by state.** No key yet; one key; a full list (Add SSH
  key is not offered, so the step says to remove a key first); a
  suspended website (the key signs in once the website is resumed); a
  login that cannot add keys (send the host the `.pub` line only).
- **The port.** "Usually 22", never as a certain fact, and who to ask.
- **The `sftp` command.** It can be copied only when it holds the
  website's real values. An IPv6 address goes in square brackets.
- **When SFTP access cannot be read.** The steps name the values
  instead of showing them, and the note points to the section's alert.
- **A customer's words.** No server file, service or firewall is named
  to a customer; the host is named when its name is set.
- **Layout.** No horizontal scroll at either width.

The two older Files proofs ran on the same build, because the guide
sits in the Files tab: see the batch's results in the pull request.

Screenshots are from the run on this branch, all as a customer:
`guide-filezilla-customer-390.png`, `guide-filezilla-customer-1440.png`,
`guide-terminal-customer-390.png` and `guide-troubles-customer-390.png`.

## What each app's steps rest on

The steps follow each app's own documentation, read on 2026-12-11; the
pages are listed at the top of `web/src/lib/sftp-guide.ts`. Nobody
clicked through FileZilla, WinSCP or Cyberduck for this proof. Where a
page did not say something, the guide does not claim it: Cyberduck's
pages name no port field in the connection window, so that step says
"if the window has a Port box".

## Found by review

A second reader went through the first build. What changed:

- **The first build could lead a reader to destroy the key they
  had.** It started with `ssh-keygen`. A person who already has
  `id_ed25519` and answers "y" to the overwrite question loses that key,
  and every server that trusted it stops letting them in. The steps now
  look in `.ssh` first, say to use the key that is there, and say to
  answer "n" if `ssh-keygen` ever asks to overwrite.
- The first build said the passphrase could be left empty. It now
  explains what a passphrase does and says to choose one.
- "It can sign in as soon as it is added" was said for a suspended
  website, whose account is locked until it is resumed.
- With a full key list the step said to press Add SSH key, which is not
  on the page then.
- Copy could copy a command that still held a placeholder.
- A refused clipboard said nothing a sighted person could see, and all
  the Copy buttons shared one status line.
- After a read that cannot succeed by trying again (the website is
  gone, or partly deleted), the note promised that trying again helps.
- The first build said that SFTP is paused while the hosting account
  "needs a check". Nothing in the account service locks such an account,
  so the sentence was removed.
- "Upload there to publish" was not verified and was removed.
- PuTTYgen's EdDSA offers Ed448 as well, which the server does not
  accept; the step now says 255 bits.

## What the panel cannot tell a customer

- **The real SSH port.** The API reports 22 for every server and cannot
  see a port that was moved, so the guide says "usually 22" and who to
  ask.
- **The server's host key fingerprint.** The panel cannot read it. The
  guide tells a customer to ask the host for it, and tells an admin the
  command that prints it.

Both need a server route before the guide can show them.

## Not run

- No SFTP or SSH connection, no real server, no dev VM.
- `docs/proofs/sftp-keys/proof.mjs`, an older proof that needs a real
  server, looked for the removed "How SFTP works" heading. Its marker
  was changed to the guide's heading; it was not run.
- A screen reader, a real touch device, the dark theme and a
  right-to-left language were not tried.
