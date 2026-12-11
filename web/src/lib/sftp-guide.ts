// The SFTP guide on a website's Files tab: how to find or make an SSH key,
// which half to paste into the panel and which value goes in which field of
// the person's SFTP app. Pure data and helpers, so node tests check them
// without a browser; this module imports nothing.
//
// Every step is true of this server as the installer sets it up
// (scripts/install/install.sh, sshd_policy: keys only, no password, SFTP
// only) and of what the API reports (internal/api/sftp_keys.go: host, port,
// username, folder). Each app's steps follow that app's own documentation,
// read on 2026-12-11:
//   FileZilla  https://filezillapro.com/docs/v3/basic-usage-instructions/connect-to-sftp-with-a-private-key-in-filezilla/
//              https://wiki.filezilla-project.org/Howto
//   WinSCP     https://winscp.net/eng/docs/ui_login
//              https://winscp.net/eng/docs/ui_login_authentication
//              https://winscp.net/eng/docs/ui_puttygen
//   Cyberduck  https://docs.cyberduck.io/protocols/sftp/
//              https://docs.cyberduck.io/tutorials/sftp_publickeyauth/
//              https://docs.cyberduck.io/cyberduck/bookmarks/
//              https://docs.cyberduck.io/cyberduck/connection/
//   OpenSSH    https://man.openbsd.org/sftp.1, https://man.openbsd.org/ssh-keygen.1,
//              https://man.openbsd.org/ssh.1
//   Windows    https://learn.microsoft.com/en-us/windows-server/administration/openssh/openssh_keymanagement

// ---- Values -------------------------------------------------------------------------

// The values a step can show, from GET /api/v1/websites/sites/{id}/sftp-keys.
export type ValueName = "host" | "username" | "port" | "folder";

export interface ConnectionValues { host?: string; port?: number; username?: string; folder?: string }

// SSH's standard port. The API reports it for every server (sftp_keys.go,
// sftpPort); the installer leaves sshd's own port as it is, so a server
// whose SSH was moved listens elsewhere and the guide never states it as
// certain.
export const standardPort = 22;

// The words a step uses for a value the panel could not read.
const placeholders: Record<ValueName, string> = {
  host: "the server address",
  username: "the username",
  port: "the port",
  folder: "the website folder",
};

export interface ShownValue { name: ValueName; text: string; known: boolean }

// One value as a step shows it: the website's own, or plain words when the
// panel could not read it (the API failed or has not answered yet).
export function shownValue(name: ValueName, values: ConnectionValues | undefined): ShownValue {
  const raw = values?.[name];
  const text = typeof raw === "number" ? (Number.isInteger(raw) && raw > 0 && raw < 65536 ? String(raw) : "") : (raw ?? "").trim();
  return text ? { name, text, known: true } : { name, text: placeholders[name], known: false };
}

// A host name or user name that can go in a command line as it is: no
// space, quote or shell character.
const plainToken = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;
// An IPv6 address, with or without its brackets: hex digits, colons and a
// dotted IPv4 tail, at least two colons.
const ipv6 = /^\[?([0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*)\]$|^([0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*:[0-9A-Fa-f:.]*)$/;

// The host as sftp's destination takes it: a name as it is, an IPv6
// address in square brackets (sftp(1): the destination uses colons for a
// path or port, so an IPv6 address must be in brackets); undefined for
// anything else.
export function commandHost(host: string | undefined): string | undefined {
  if (!host) return undefined;
  if (plainToken.test(host)) return host;
  const match = ipv6.exec(host);
  const address = match?.[1] ?? match?.[2];
  return address ? `[${address}]` : undefined;
}

export interface SftpCommand { text: string; real: boolean }

// The terminal command that opens SFTP, with the website's own user and
// server: "sftp user@host", and "-P port" only when the port is not 22.
// Placeholders in capitals, and real false, when a value is missing or
// cannot go in a command line; only a real command may be copied.
export function sftpCommand(values: ConnectionValues | undefined): SftpCommand {
  const user = values?.username && plainToken.test(values.username) ? values.username : undefined;
  const host = commandHost(values?.host);
  const port = values?.port;
  const portPart = typeof port === "number" && Number.isInteger(port) && port > 0 && port < 65536 && port !== standardPort ? `-P ${port} ` : "";
  return { text: `sftp ${portPart}${user ?? "USERNAME"}@${host ?? "SERVER"}`, real: Boolean(user && host) };
}

// ---- Steps --------------------------------------------------------------------------

// A step is a run of parts: plain words, a value of the website's (shown
// with a Copy button), a command or file name (code), the name of a field,
// menu or button in the app (ui, in its own words), the sftp command, or a
// name the panel did not write, such as the host's (bdi, kept in its own
// direction in a right-to-left page).
export type Part = string | { value: ValueName } | { code: string } | { ui: string } | { command: "connect" } | { bdi: string };

const v = (name: ValueName): Part => ({ value: name });
const code = (text: string): Part => ({ code: text });
const ui = (text: string): Part => ({ ui: text });
const bdi = (text: string): Part => ({ bdi: text });

export type AppId = "filezilla" | "winscp" | "cyberduck" | "terminal";

export interface GuideApp {
  id: AppId;
  name: string;
  // The systems the app runs on, in words.
  systems: string;
  // Find the key you have, or make one.
  key: Part[][];
  // Which line to paste under Add SSH key.
  publicHalf: Part[][];
  // Which field takes which value.
  connect: Part[][];
  // The app's documentation the steps follow.
  sources: string[];
}

// ssh-keygen in a terminal: PowerShell on Windows, Terminal on macOS and
// Linux. -t ed25519 is named, since ssh-keygen's default type differs by
// version and newer types are not among those the server accepts; the
// comment is one the server's rule admits (letters, digits and @ . _ + = :
// , / -), where the default user@computer may not be.
export const keygenCommand = "ssh-keygen -t ed25519 -C my-laptop";
// Listing the .ssh folder: PowerShell's own form (Microsoft's page names the
// folder $env:USERPROFILE\.ssh), and the usual one on macOS and Linux.
export const listWindows = "Get-ChildItem $env:USERPROFILE\\.ssh";
export const listUnix = "ls ~/.ssh";
export const showWindows = "Get-Content $env:USERPROFILE\\.ssh\\id_ed25519.pub";
export const showUnix = "cat ~/.ssh/id_ed25519.pub";

// Find a key first, so that nobody makes a new one over the one they have:
// a key that is overwritten is gone, and every server that trusted it stops
// letting its owner in.
const opensshKey: Part[][] = [
  ["First see whether you already have a key. Open PowerShell on Windows, or Terminal on macOS or Linux, and run ", code(listWindows), " on Windows or ", code(listUnix), " on macOS and Linux."],
  ["If it lists ", code("id_ed25519"), " and ", code("id_ed25519.pub"), ", you have a key: use it, make no new one, and go on to “Add its public half to this website” below. A key with another name, such as ", code("id_rsa"), " with ", code("id_rsa.pub"), ", works too: use its names wherever these steps say id_ed25519."],
  ["If there is no key (or no .ssh folder), run ", code(keygenCommand), ". If it ever asks whether to overwrite a file, answer ", code("n"), ": there is a key there already, and overwriting it would destroy it. Use that key instead."],
  ["Press Enter to keep the file name it suggests. Then it asks for a passphrase, which locks the key file: whoever gets a copy of the file cannot use it without the passphrase, and your app asks you for it when you connect. Choose one; with none, the file alone is enough to sign in."],
  ["It makes two files in the ", code(".ssh"), " folder of your home folder: ", code("id_ed25519"), ", the private key, which never leaves your computer, and ", code("id_ed25519.pub"), ", its public half. On Windows, if ", code("ssh-keygen"), " is not found, add OpenSSH Client in Windows' Optional features."],
];

// The public half, shown in the terminal: Windows may hide file endings,
// so opening the right file by its name is not certain there.
const opensshPublic: Part[][] = [
  ["Show the public half: run ", code(showWindows), " on Windows or ", code(showUnix), " on macOS and Linux. Copy the one line it prints, which starts with ", code("ssh-ed25519"), "."],
  ["Never paste or send the file without .pub: that is the private key, and its text says PRIVATE KEY. The panel refuses it and sends nothing."],
];

// The .ssh folder is hidden on macOS and Linux.
const hiddenFolder: Part[] = ["The .ssh folder is hidden on macOS and Linux. On a Mac, press ", code("Cmd+Shift+G"), " in the file dialog and type ", code("~/.ssh"), "; on Linux, show hidden files in the file dialog."];

export const guideApps: readonly GuideApp[] = [
  {
    id: "filezilla",
    name: "FileZilla",
    systems: "Windows, macOS and Linux",
    key: [
      ["FileZilla cannot make a key, so find or make one with OpenSSH:"],
      ...opensshKey,
    ],
    publicHalf: opensshPublic,
    connect: [
      ["Open ", ui("File › Site Manager"), " and press ", ui("New Site"), "."],
      [ui("Protocol"), ": ", ui("SFTP – SSH File Transfer Protocol"), "."],
      [ui("Host"), ": ", v("host"), ". ", ui("Port"), ": leave it empty for the usual port, 22. If this server's SSH uses another port, type that one."],
      [ui("Logon Type"), ": ", ui("Key file"), ". ", ui("User"), ": ", v("username"), "."],
      [ui("Key file"), ": press Browse and choose the private key, ", code("id_ed25519"), " (not the .pub file). ", ...hiddenFolder, " When FileZilla offers to convert the key to its own .ppk format, accept and save the new file."],
      ["Press ", ui("Connect"), ". If the key has a passphrase, FileZilla asks for it."],
    ],
    sources: [
      "https://filezillapro.com/docs/v3/basic-usage-instructions/connect-to-sftp-with-a-private-key-in-filezilla/",
      "https://wiki.filezilla-project.org/Howto",
    ],
  },
  {
    id: "winscp",
    name: "WinSCP",
    systems: "Windows",
    key: [
      ["Already have a key from ssh-keygen (", code("id_ed25519"), " in your .ssh folder)? Use it and make no new one: choose it as the private key below, and WinSCP offers to convert it to its own format. Its public half is its .pub file."],
      ["Otherwise make one with PuTTYgen, which comes with WinSCP. In WinSCP's Login dialog choose ", ui("Tools › PuTTYgen"), "."],
      ["Choose the key type ", ui("EdDSA"), " and make sure its size is 255 bits (Ed25519): the server does not accept Ed448. Press ", ui("Generate"), " and move the mouse over the blank area until the bar is full."],
      ["Type a passphrase: it locks the key file, so that whoever gets a copy cannot use it without the passphrase, and WinSCP asks you for it when you connect. Then press ", ui("Save private key"), ". That .ppk file is the private key; it never leaves your computer."],
    ],
    publicHalf: [
      ["With PuTTYgen: copy all the text in its box ", ui("Public key for pasting into OpenSSH authorized_keys file"), ". Not the file from ", ui("Save public key"), ": the server refuses that format."],
      ["With a key from ssh-keygen: the one line of its .pub file, or the text WinSCP shows with ", ui("Display Public Key"), " on the ", ui("SSH › Authentication"), " page below. Never the private key: its text says PRIVATE KEY, and the panel refuses it."],
    ],
    connect: [
      ["In the Login dialog, select ", ui("New Site"), ". ", ui("File protocol"), ": ", ui("SFTP"), "."],
      [ui("Hostname"), ": ", v("host"), ". ", ui("Port number"), ": WinSCP fills in 22, the usual port; change it only if this server's SSH uses another."],
      [ui("Username"), ": ", v("username"), ". Leave ", ui("Password"), " empty."],
      ["Press ", ui("Advanced"), ", open ", ui("SSH › Authentication"), ", and in ", ui("Private key file"), " choose your private key. Press ", ui("OK"), "."],
      ["Press ", ui("Login"), ", or ", ui("Save"), " first to keep the site."],
    ],
    sources: [
      "https://winscp.net/eng/docs/ui_login",
      "https://winscp.net/eng/docs/ui_login_authentication",
      "https://winscp.net/eng/docs/ui_puttygen",
    ],
  },
  {
    id: "cyberduck",
    name: "Cyberduck",
    systems: "macOS and Windows",
    key: [
      ["Find or make a key with OpenSSH. Cyberduck reads it as it is, with no conversion; a PuTTY .ppk key works too."],
      ...opensshKey,
    ],
    publicHalf: opensshPublic,
    connect: [
      ["Press ", ui("New Connection"), " in the toolbar, or choose ", ui("File › Open Connection…"), "."],
      ["In the menu at the top, choose ", ui("SFTP"), "."],
      [ui("Server"), ": ", v("host"), ". ", ui("Username"), ": ", v("username"), "."],
      [ui("SSH Private Key"), ": choose ", code("id_ed25519"), " in the .ssh folder of your home folder. ", ...hiddenFolder, " Leave ", ui("Password"), " empty."],
      ["Press ", ui("Connect"), ". If the key has a passphrase, Cyberduck asks for it."],
      // Cyberduck's pages name no port field in this window; they do say it reads Port from ~/.ssh/config.
      ["If this server's SSH uses another port and the window has a ", ui("Port"), " box, type it there. Cyberduck also reads a ", code("Port"), " line for this server in ", code("~/.ssh/config"), " (its SFTP help page says how)."],
    ],
    sources: [
      "https://docs.cyberduck.io/protocols/sftp/",
      "https://docs.cyberduck.io/tutorials/sftp_publickeyauth/",
      "https://docs.cyberduck.io/cyberduck/bookmarks/",
      "https://docs.cyberduck.io/cyberduck/connection/",
    ],
  },
  {
    id: "terminal",
    name: "Terminal",
    systems: "Windows (PowerShell), macOS and Linux",
    key: opensshKey,
    publicHalf: opensshPublic,
    connect: [
      ["Run ", { command: "connect" }, ". sftp finds ", code("id_ed25519"), " in .ssh by itself."],
      ["A key kept elsewhere: add ", code("-i"), " and the private key's path. If this server's SSH uses another port, add ", code("-P"), " and the port."],
      ["Then ", code("cd public_html"), " opens the website's files, ", code("put"), " uploads a file, ", code("get"), " downloads one, ", code("ls"), " lists the folder and ", code("exit"), " ends."],
    ],
    sources: [
      "https://man.openbsd.org/sftp.1",
      "https://man.openbsd.org/ssh-keygen.1",
      "https://man.openbsd.org/ssh.1",
      "https://learn.microsoft.com/en-us/windows-server/administration/openssh/openssh_keymanagement",
    ],
  },
];

export const defaultApp: AppId = "filezilla";

export function appById(id: string): GuideApp {
  return guideApps.find((app) => app.id === id) ?? guideApps[0];
}

// The value names a step list uses, in order, once each.
export function valuesUsed(steps: readonly Part[][]): ValueName[] {
  const seen: ValueName[] = [];
  const add = (name: ValueName) => { if (!seen.includes(name)) seen.push(name); };
  for (const step of steps) for (const part of step) {
    if (typeof part !== "object") continue;
    if ("value" in part) add(part.value);
    // The command carries the username and the server.
    if ("command" in part) { add("username"); add("host"); }
  }
  return seen;
}

// The step text without markup, for tests.
export function stepText(step: readonly Part[], values: ConnectionValues | undefined): string {
  return step.map((part) => typeof part === "string" ? part
    : "value" in part ? shownValue(part.value, values).text
    : "code" in part ? part.code
    : "ui" in part ? part.ui
    : "bdi" in part ? part.bdi
    : sftpCommand(values).text).join("");
}

// The first time an app connects to a server it shows the server's host key
// and asks whether to trust it (ssh_config(5) StrictHostKeyChecking ask, the
// default; WinSCP faq_hostkey; Cyberduck "Verify Host Keys").
export const hostKeyLine = "The first time you connect, the app shows the server's host key and asks whether to trust it. That is normal: the key is how the app knows this server from then on, and it warns you if the key ever changes. How to check it is under “If it does not connect”.";

// ---- What to do with the panel ------------------------------------------------------

export interface KeyState {
  // How many keys the website has; undefined when the panel could not read them.
  keys?: number;
  // The most keys a website may have (the API's max_keys).
  maxKeys?: number;
  // The account's state from the API: "active", "suspended" or another.
  state?: string;
  // Whether this login may add keys here: the account is active or
  // suspended and the login has the PUT route. An admin always has it.
  changeable: boolean;
  // A customer's session, or an admin viewing as one.
  restricted: boolean;
  // "your host", or the host's name with it (lib/your-host.ts hostLabel).
  host: string;
}

const neverPrivate = " Only that one line, never the file without .pub.";

// The step that puts the public half on this website, by what the page
// shows: Add SSH key when this login may and there is room, the host
// otherwise.
export function addKeyStep(state: KeyState): Part[] {
  const keys = state.keys;
  if (keys === undefined) return ["Paste it under Add SSH key in SFTP access once that section shows this website's keys."];
  const already = keys === 0 ? ""
    : keys === 1 ? " This website already has 1 SSH key; if it is the key on your computer, skip this step."
    : ` This website already has ${keys} SSH keys; if one of them is the key on your computer, skip this step.`;
  const active = state.state === "active";
  const suspended = state.state === "suspended";
  if (!active && !suspended) {
    // The account service refuses key changes until the account is checked
    // (sftp_keys.go: recovery_required answers 503).
    return state.restricted
      ? ["Keys cannot be added while the hosting account needs a check. Send ", bdi(state.host), " the line once the account is checked, and ask them to add it.", neverPrivate, already]
      : ["Keys cannot be added while the hosting account needs a check. Check the hosting account first, then add the key here.", already];
  }
  const when = suspended ? " It can sign in once the website is resumed." : " It can sign in as soon as it is added.";
  if (state.changeable && state.maxKeys !== undefined && keys >= state.maxKeys) {
    return [`This website has ${keys} SSH keys, the most it can have, so Add SSH key is not offered. If one of them is the key on your computer, skip this step; otherwise remove a key you no longer use above, then press Add SSH key and paste the line there.`, when];
  }
  if (state.changeable) return ["Press Add SSH key above and paste it there.", when, already];
  // A customer login without the route that changes keys.
  return ["Your login cannot add keys here. Send ", bdi(state.host), " the line and ask them to add it to this website.", neverPrivate, already];
}

// A line about whether SFTP can sign in now at all, or "" when nothing
// stops it. A suspended account is expired and locked (hostaccounts
// native_linux.go: usermod --expiredate 1970-01-02 --lock), so sshd lets no
// key in.
export function signInNote(state: { state?: string }): string {
  return state.state === "suspended" ? "SFTP cannot sign in while the website is suspended, even with a key that is on the list." : "";
}

// The server's address is the website's own domain when the panel has no
// host name of its own (sftp_keys.go, websiteSFTP); that name reaches this
// server only once the domain's DNS points here.
export function hostIsDomain(host: string | undefined, domain: string | undefined): boolean {
  return Boolean(host && domain && host.toLowerCase() === domain.toLowerCase());
}

// What the guide says when the panel could not read SFTP access, by the
// answer's status. A missing website (404) or a partly deleted one (409,
// sftp_keys.go websitePartly) does not come back by trying again; any
// other failure (a server without key support, a damaged record, no
// answer) is explained in the section's alert with its own next step.
export function unreadNote(status: number | undefined): string {
  const base = "The panel could not read this website's SFTP details, so the steps below name the values instead of showing them.";
  if (status === 404 || status === 409) return `${base} The alert above says why; trying again will not bring them back.`;
  return `${base} The alert above says why and what to do; the values appear here once the panel can read them.`;
}

// ---- When it does not connect -------------------------------------------------------

export interface Trouble { id: string; title: string; steps: Part[][] }

// What goes wrong and what to do, by who is reading: an admin gets the
// step it can take on this server, a customer the question for its host
// and no server terms. The host key's fingerprint is not something the
// panel can read, so the guide never shows one.
export function troubles(context: { restricted: boolean; host: string; hostIsDomain: boolean }): Trouble[] {
  const host = bdi(context.host);
  return [
    {
      id: "publickey",
      title: "“Permission denied (publickey)”, “Server refused our key” or “Authentication failed”",
      steps: [
        ["The server did not accept the key the app offered. Check that the username is exactly ", v("username"), ", and that the app uses the private key whose public half is on the list above."],
        ["To compare, run ", code("ssh-keygen -l -f id_ed25519.pub"), " in the .ssh folder (PuTTYgen shows it under ", ui("Key fingerprint"), "): the SHA256 text must match a key's fingerprint on the list."],
        ["A key that was removed here no longer signs in, and no key signs in while the website is suspended."],
      ],
    },
    {
      id: "refused",
      title: "“Connection refused” or “timed out”",
      steps: [
        ["Nothing answered at ", v("host"), " on the port the app used. SFTP uses the server's SSH port: usually 22, but a server can move it, and the panel cannot see which port this one uses."],
        context.restricted
          ? ["Ask ", host, " which port to use for SFTP on this server, and whether it can be reached from your network. Then put that port in the app's port setting."]
          : ["Check which port sshd listens on, on this server, and that the firewall lets it through. Give customers that port if it is not 22."],
        ...(context.hostIsDomain ? [["The server address is the website's own domain, which reaches this server only once the domain's DNS points here."] as Part[]] : []),
      ],
    },
    {
      id: "hostkey",
      title: "The app asks whether to trust the server's host key",
      steps: context.restricted ? [
        ["This comes the first time you connect. The host key proves that the server you reached is this one. The panel cannot show its fingerprint, so ask ", host, " for the server's SSH host key fingerprint and compare it before you accept."],
        ["Once accepted, the app remembers the key and warns you if it ever changes. If that warning appears later, do not connect: ask ", host, " whether the server's key was changed."],
      ] : [
        ["This comes the first time someone connects. The host key proves that the server reached is this one. The panel cannot show its fingerprint; read it on the server with ", code("ssh-keygen -l -f /etc/ssh/ssh_host_ed25519_key.pub"), " (and the other ", code("ssh_host_*_key.pub"), " files), and give customers the fingerprint to compare."],
        ["Once accepted, the app remembers the key and warns if it ever changes. If that warning appears later, do not connect until you know whether the server's key was changed."],
      ],
    },
    {
      id: "password",
      title: "The app asks for a password",
      steps: [
        ["SFTP on this server takes no password at all, only a key. If the app asks for one, it did not offer your key: check the app's private key setting."],
        ["A question for a passphrase is different: that is the passphrase of your key, set when it was made."],
      ],
    },
    {
      id: "where",
      title: "Where the files are",
      steps: [
        ["You start in your home folder, which belongs to ", v("username"), ". The website's files are in ", v("folder"), "."],
        ["A file you upload can arrive with the permissions it had on your computer. The file manager above shows them and can change them."],
        ["A key opens the files only: ssh with it signs in but gives no command line."],
      ],
    },
  ];
}
