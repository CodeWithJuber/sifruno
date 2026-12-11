// The SFTP guide on a website's Files tab: how to make an SSH key, which
// half to paste into the panel and which value goes in which field of the
// person's SFTP app. Pure data and helpers, so node tests check them without
// a browser; this module imports nothing.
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
// space, quote or shell character. The account service's user names and the
// panel's host names always are; anything else gets the generic words.
const plainToken = /^[A-Za-z0-9][A-Za-z0-9._-]*$/;

// The terminal command that opens SFTP, with the website's own user and
// server: "sftp user@host", and "-P port" only when the port is not 22.
// Placeholders in capitals when a value is missing or not plain.
export function sftpCommand(values: ConnectionValues | undefined): string {
  const user = values?.username && plainToken.test(values.username) ? values.username : "USERNAME";
  const host = values?.host && plainToken.test(values.host) ? values.host : "SERVER";
  const port = values?.port;
  const portPart = typeof port === "number" && Number.isInteger(port) && port > 0 && port < 65536 && port !== standardPort ? `-P ${port} ` : "";
  return `sftp ${portPart}${user}@${host}`;
}

// ---- Steps --------------------------------------------------------------------------

// A step is a run of parts: plain words, a value of the website's (shown
// with a Copy button), a command or file name (code), or the name of a
// field, menu or button in the app (ui, shown in its own words).
export type Part = string | { value: ValueName } | { code: string } | { ui: string } | { command: "connect" };

const v = (name: ValueName): Part => ({ value: name });
const code = (text: string): Part => ({ code: text });
const ui = (text: string): Part => ({ ui: text });

export type AppId = "filezilla" | "winscp" | "cyberduck" | "terminal";

export interface GuideApp {
  id: AppId;
  name: string;
  // The systems the app runs on, in words.
  systems: string;
  // Make a key, or use one you have.
  key: Part[][];
  // Which line to paste under Add SSH key.
  publicHalf: Part[];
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

const opensshKey: Part[][] = [
  ["Open PowerShell on Windows, or Terminal on macOS or Linux, and run ", code(keygenCommand), "."],
  ["Press Enter to keep the file it suggests. A passphrase protects the key on your computer; you can leave it empty."],
  ["It makes two files in the ", code(".ssh"), " folder of your home folder (", code("C:\\Users\\you\\.ssh"), " on Windows, ", code("~/.ssh"), " on macOS and Linux): ", code("id_ed25519"), ", the private key, which never leaves your computer, and ", code("id_ed25519.pub"), ", its public half."],
  ["On Windows, if ", code("ssh-keygen"), " is not found, add OpenSSH Client in Windows' Optional features."],
];

const opensshPublic: Part[] = ["Open ", code("id_ed25519.pub"), " in a text editor and copy its one line, which starts with ", code("ssh-ed25519"), "."];

export const guideApps: readonly GuideApp[] = [
  {
    id: "filezilla",
    name: "FileZilla",
    systems: "Windows, macOS and Linux",
    key: [
      ["FileZilla cannot make a key. Make one with ssh-keygen:"],
      ...opensshKey,
    ],
    publicHalf: opensshPublic,
    connect: [
      ["Open ", ui("File › Site Manager"), " and press ", ui("New Site"), "."],
      [ui("Protocol"), ": ", ui("SFTP – SSH File Transfer Protocol"), "."],
      [ui("Host"), ": ", v("host"), ". ", ui("Port"), ": leave it empty for the usual port, 22, or type the one your host gave you."],
      [ui("Logon Type"), ": ", ui("Key file"), ". ", ui("User"), ": ", v("username"), "."],
      [ui("Key file"), ": press Browse and choose the private key, ", code("id_ed25519"), " (not the .pub file). On a Mac, press ", code("Cmd+Shift+G"), " and type ", code("~/.ssh"), " to reach the hidden folder. When FileZilla offers to convert the key to its own .ppk format, accept and save the new file."],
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
      ["WinSCP makes keys with PuTTYgen, which comes with it. In WinSCP's Login dialog choose ", ui("Tools › PuTTYgen"), "."],
      ["Choose the key type ", ui("EdDSA"), " (Ed25519), press ", ui("Generate"), " and move the mouse over the blank area until the bar is full."],
      ["Type a passphrase if you want one, then press ", ui("Save private key"), ". That .ppk file is the private key; it never leaves your computer."],
      ["Already have a key from ssh-keygen? Choose it as the private key below, and WinSCP offers to convert it to its own format."],
    ],
    publicHalf: ["Copy all the text in PuTTYgen's box ", ui("Public key for pasting into OpenSSH authorized_keys file"), ". Not the file from ", ui("Save public key"), ": the server refuses that format."],
    connect: [
      ["In the Login dialog, select ", ui("New Site"), ". ", ui("File protocol"), ": ", ui("SFTP"), "."],
      [ui("Host name"), ": ", v("host"), ". ", ui("Port number"), ": WinSCP fills in 22, the usual port; change it only if your host gave you another."],
      [ui("User name"), ": ", v("username"), ". Leave ", ui("Password"), " empty."],
      ["Press ", ui("Advanced"), ", open ", ui("SSH › Authentication"), ", and in ", ui("Private key file"), " choose your .ppk file. Press ", ui("OK"), "."],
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
      ["Make a key with ssh-keygen. Cyberduck reads it as it is, with no conversion; a PuTTY .ppk key works too."],
      ...opensshKey,
    ],
    publicHalf: opensshPublic,
    connect: [
      ["Choose ", ui("File › Open Connection…"), ", or press ", ui("Open Connection"), " in the toolbar."],
      ["In the menu at the top, choose ", ui("SFTP"), "."],
      [ui("Server"), ": ", v("host"), ". ", ui("Username"), ": ", v("username"), "."],
      [ui("SSH Private Key"), ": choose ", code("id_ed25519"), " in the .ssh folder of your home folder. Leave ", ui("Password"), " empty."],
      ["Press ", ui("Connect"), ". If the key has a passphrase, Cyberduck asks for it."],
    ],
    sources: [
      "https://docs.cyberduck.io/protocols/sftp/",
      "https://docs.cyberduck.io/tutorials/sftp_publickeyauth/",
      "https://docs.cyberduck.io/cyberduck/bookmarks/",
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
      ["A key kept elsewhere: add ", code("-i"), " and the private key's path. Another port from your host: add ", code("-P"), " and the port."],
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

// The step text without markup, for tests and for a screen reader summary.
export function stepText(step: readonly Part[], values: ConnectionValues | undefined): string {
  return step.map((part) => typeof part === "string" ? part
    : "value" in part ? shownValue(part.value, values).text
    : "code" in part ? part.code
    : "ui" in part ? part.ui
    : sftpCommand(values)).join("");
}

// ---- What to do with the panel ------------------------------------------------------

export interface KeyState {
  // How many keys the website has; undefined when the panel could not read them.
  keys?: number;
  // The account's state from the API: "active", "suspended" or another.
  state?: string;
  // Whether this login may add keys (Add SSH key is shown).
  changeable: boolean;
  // A customer's session, or an admin viewing as one.
  restricted: boolean;
  // "your host", or the host's name with it (lib/your-host.ts hostLabel).
  host: string;
}

// The step that puts the public half on this website, by what the page
// shows: Add SSH key when this login may, the host otherwise.
export function addKeyStep(state: KeyState): string {
  const already = state.keys && state.keys > 0
    ? state.keys === 1
      ? " This website already has 1 SSH key; if it is the key on your computer, skip this step."
      : ` This website already has ${state.keys} SSH keys; if one of them is the key on your computer, skip this step.`
    : "";
  if (state.keys === undefined) return `Paste it under Add SSH key in SFTP access once this section has loaded. It can sign in as soon as it is added.`;
  if (state.changeable) return `Press Add SSH key above and paste it there. It can sign in as soon as it is added.${already}`;
  if (state.state !== undefined && state.state !== "active" && state.state !== "suspended") return `Keys cannot be added while the hosting account needs a check. ${state.restricted ? `Send the line to ${state.host} and ask them to add it once the account is checked.` : "Check the hosting account, then add the key here."}${already}`;
  return state.restricted
    ? `Your login cannot add keys here. Send the line to ${state.host} and ask them to add it to this website.${already}`
    : `This login may not change SSH keys. Ask an admin who may to add it to this website.${already}`;
}

// A line about whether SFTP can sign in now at all, or "" when it can.
export function signInNote(state: { state?: string; keys?: number }): string {
  if (state.state === "suspended") return "SFTP cannot sign in while the website is suspended, even with a key that is on the list.";
  if (state.state !== undefined && state.state !== "active") return "SFTP is paused while the hosting account needs a check.";
  return "";
}

// The server's address is the website's own domain when the panel has no
// host name of its own (sftp_keys.go, websiteSFTP); that name reaches this
// server only once the domain's DNS points here.
export function hostIsDomain(host: string | undefined, domain: string | undefined): boolean {
  return Boolean(host && domain && host.toLowerCase() === domain.toLowerCase());
}

// ---- When it does not connect -------------------------------------------------------

export interface Trouble { id: string; title: string; steps: Part[][] }

// What goes wrong and what to do, by who is reading: an admin gets the
// step it can take on this server, a customer the question for its host.
// The host key's fingerprint is not something the panel can read, so the
// guide never shows one.
export function troubles(context: { restricted: boolean; host: string; hostIsDomain: boolean }): Trouble[] {
  // "Ask …" starts a sentence; "ask …" goes on after a comma or colon.
  const ask = (what: string) => `Ask ${context.host} ${what}`;
  const askOn = (what: string) => `ask ${context.host} ${what}`;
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
          ? [ask("which port SSH uses on this server, and whether it is open to your network."), " Then put that port in the app's port field."]
          : ["Check which port sshd listens on, on this server, and that the firewall lets it through. Give customers that port if it is not 22."],
        ...(context.hostIsDomain ? [["The server address is the website's own domain, which reaches this server only once the domain's DNS points here."] as Part[]] : []),
      ],
    },
    {
      id: "hostkey",
      title: "The app asks whether to trust the server's host key",
      steps: [
        ["This comes the first time you connect. The host key proves that the server you reached is this one. The panel cannot show its fingerprint, so ", context.restricted ? askOn("for the server's SSH host key fingerprint") : "read it on the server with ssh-keygen -l -f on each /etc/ssh/ssh_host_*_key.pub file", " and compare it before you accept."],
        ["Once accepted, the app remembers the key and warns you if it ever changes. If that warning appears later, do not connect: ", context.restricted ? askOn("whether the server's key was changed.") : "find out first whether the server's key was changed."],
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
        ["You start in your home folder, which belongs to ", v("username"), ". The website's files are in ", v("folder"), ": open it, and upload there to publish."],
        ["A key opens the files only, never a shell, so commands such as ssh do not work with it."],
      ],
    },
  ];
}
