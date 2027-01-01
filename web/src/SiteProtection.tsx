import { useEffect, useRef, useState } from "react";
import type { ReactNode } from "react";
import { Info, Plus, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { PageActions } from "@/components/page-actions";
import { ProblemAlert } from "@/components/problem-alert";
import { RowItem, RowLink, RowMenu } from "@/components/row-menu";
import { SectionHeader } from "@/components/section-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Shell } from "@/email/dialogs";
import { PasswordField } from "@/email/parts";
import { emptyFields, maxNote, protectionRoutes } from "@/lib/site-protection-api";
import type { FieldProblems, FileRule, ProtectedFolder, ProtectionField } from "@/lib/site-protection-api";
import { hostLabel, nextStepFor, onlyYourHostCan } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { useHostName } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { MalwareScan } from "@/websites/malware-scan";
import { useSiteProtection } from "@/websites/use-site-protection";
import { SiteFirewall } from "@/firewall/SiteFirewall";
import { Outcome } from "./WebsitesPage";

// One website's Protection: the folders that ask a visitor for a user name
// and a password, each with its users, and the addresses the website refuses.
// Rules that came with the website's own files are listed below them, to read
// only, and the website's malware scan comes last (websites/malware-scan.tsx).
// Each dialog is mounted only while it is open, so what was typed, a
// password too, is gone when it closes.

const card = "flex scroll-mt-20 flex-col gap-3 rounded-lg border border-border bg-card p-4 md:p-6";
const rows = "flex flex-col divide-y divide-border border-t border-border";
const typed = { autoComplete: "off", autoCapitalize: "none", autoCorrect: "off", spellCheck: false, translate: "no", dir: "ltr" } as const;

type Open = { kind: "protect" } | { kind: "block" } | { kind: "add-user" | "unprotect"; folder: string } | { kind: "password" | "remove-user"; folder: string; user: string };

const Path = ({ children }: { children: string }) => <bdi translate="no" className="wrap-anywhere">{children}</bdi>;

// ---- The dialogs --------------------------------------------------------------------

interface Common { busy: boolean; problem?: Problem; refused?: FieldProblems; onClose: () => void }

// What is wrong with each field: one left empty, and what the server said of
// it. Focus goes to the first field marked. own: the fields this form has; a
// problem with none of them is the dialog's own.
function useMarks(own: readonly ProtectionField[], refused?: FieldProblems) {
  const [marks, setMarks] = useState<FieldProblems>({});
  const [round, setRound] = useState(0);
  const box = useRef<HTMLDivElement>(null);
  const mark = (next: FieldProblems) => { setMarks(next); setRound((n) => n + 1); };
  useEffect(() => { if (refused) mark(refused); }, [refused]);
  useEffect(() => { if (round > 0) box.current?.querySelector<HTMLElement>('[aria-invalid="true"]')?.focus(); }, [round]);
  return {
    marks, box,
    // Marks what is empty, and says whether nothing was.
    complete: (values: FieldProblems) => { const empty = emptyFields(values); mark(empty); return Object.keys(empty).length === 0; },
    clear: (field: ProtectionField) => setMarks((now) => now[field] ? { ...now, [field]: undefined } : now),
    atField: own.some((field) => refused?.[field]),
  };
}

function TextField({ id, label, hint, error, value, onChange, maxLength, translated }: { id: string; label: string; hint: ReactNode; error?: string; value: string; onChange: (value: string) => void; maxLength: number; translated?: boolean }) {
  return <Field data-invalid={error ? true : undefined}>
    <FieldLabel htmlFor={id}>{label}</FieldLabel>
    <Input id={id} {...(translated ? { autoComplete: "off" } : typed)} type="text" maxLength={maxLength} value={value} aria-invalid={error ? true : undefined}
      aria-describedby={error ? `${id}-hint ${id}-error` : `${id}-hint`} onChange={(event) => onChange(event.target.value)} data-testid={id} />
    <FieldDescription id={`${id}-hint`} className="wrap-anywhere">{hint}</FieldDescription>
    {error && <FieldError id={`${id}-error`} data-testid={`${id}-error`}>{error}</FieldError>}
  </Field>;
}

// A user's name and password: for a new folder's first user, or for one more
// of the folder given.
function UserDialog({ folder, busy, problem, refused, onClose, onSave }: Common & { folder?: string; onSave: (folder: string, user: string, password: string) => void }) {
  const [path, setPath] = useState("");
  const [user, setUser] = useState("");
  const [password, setPassword] = useState("");
  const { marks, box, complete, clear, atField } = useMarks(folder === undefined ? ["folder", "user", "password"] : ["user", "password"], refused);
  const submit = () => { if (complete({ ...(folder === undefined ? { folder: path } : {}), user, password })) onSave(folder ?? path, user.trim(), password); };
  return <Shell title={folder === undefined ? "Protect a folder" : <>Add a user to <Path>{folder}</Path></>}
    description={folder === undefined ? "Visitors need this user name and password to open the folder and everything in it." : "They open the folder with their own user name and password."}
    busy={busy} problem={atField ? undefined : problem} onClose={onClose} onSubmit={submit} confirm={folder === undefined ? "Protect folder" : "Add user"} busyLabel={folder === undefined ? "Protecting…" : "Adding…"} testId={folder === undefined ? "protect-dialog" : "add-user-dialog"}>
    <div ref={box} className="contents">
      {folder === undefined && <TextField id="protect-folder" label="Folder" maxLength={400} value={path} error={marks.folder} onChange={(next) => { clear("folder"); setPath(next); }}
        hint={<>A folder the website has, such as <code translate="no">members</code> or <code translate="no">shop/private</code>, with the same capitals as in Files.</>} />}
      <TextField id="protect-user" label="User name" maxLength={64} value={user} error={marks.user} onChange={(next) => { clear("user"); setUser(next); }} hint="Letters, digits and . _ @ - without spaces." />
      <PasswordField id="protect-password" value={password} error={marks.password} onChange={(next) => { clear("password"); setPassword(next); }} />
    </div>
  </Shell>;
}

function PasswordDialog({ folder, user, busy, problem, refused, onClose, onSave }: Common & { folder: string; user: string; onSave: (password: string) => void }) {
  const [password, setPassword] = useState("");
  const { marks, box, complete, clear, atField } = useMarks(["password"], refused);
  return <Shell title={<>New password for <Path>{user}</Path></>} description={<>It opens <Path>{folder}</Path> only. The old password stops working at once.</>}
    busy={busy} problem={atField ? undefined : problem} onClose={onClose} onSubmit={() => { if (complete({ password })) onSave(password); }} confirm="Set password" busyLabel="Setting…" testId="folder-password-dialog">
    <div ref={box} className="contents"><PasswordField id="protect-password" value={password} error={marks.password} onChange={(next) => { clear("password"); setPassword(next); }} /></div>
  </Shell>;
}

// yours: the address this browser comes from, as a website here would see it.
// The server asks before it is blocked, and is told that the person wants it.
function BlockDialog({ yours, busy, problem, refused, onClose, onSave }: Common & { yours?: string; onSave: (address: string, note: string, own: boolean) => void }) {
  const [address, setAddress] = useState("");
  const [note, setNote] = useState("");
  const { marks, box, complete, clear, atField } = useMarks(["address", "note", "confirm_own_address"], refused);
  const own = marks.confirm_own_address;
  const submit = () => { if (complete({ address })) onSave(address.trim(), note.trim(), Boolean(own)); };
  return <Shell title="Block an address" description="Visitors from it get an error page (403) on the whole website."
    busy={busy} problem={atField ? undefined : problem} onClose={onClose} onSubmit={submit} confirm={own ? "Block my address too" : "Block address"} danger={Boolean(own)} busyLabel="Blocking…" testId="block-dialog">
    <div ref={box} className="contents">
      <TextField id="block-address" label="IP address or network" maxLength={64} value={address} error={marks.address} onChange={(next) => { clear("address"); clear("confirm_own_address"); setAddress(next); }}
        hint={<>The visitor’s own, as in the access log: <code translate="no">203.0.113.7</code>, or <code translate="no">203.0.113.0/24</code> for 256 addresses.{yours && <> Yours is <bdi translate="no" data-testid="your-address">{yours}</bdi>.</>}</>} />
      <TextField id="block-note" label="Note (optional)" maxLength={maxNote} value={note} error={marks.note} onChange={(next) => { clear("note"); setNote(next); }} hint="Why it is blocked, for whoever reads the list later." translated />
      <div role="status">{own && <Alert variant="warning" data-testid="block-own-address">
        <TriangleAlert aria-hidden="true" />
        <AlertTitle>You would block yourself</AlertTitle>
        <AlertDescription className="wrap-anywhere">{own} This panel stays open to you.</AlertDescription>
      </Alert>}</div>
    </div>
  </Shell>;
}

// ---- The page -------------------------------------------------------------------------

function Folder({ folder, site, users, can, onOpen }: { folder: ProtectedFolder; site?: string; users: boolean; can: boolean; onOpen: (open: Open) => void }) {
  const { path } = folder;
  return <li className="flex flex-col gap-1 py-3 text-sm last:pb-0" data-testid="protected-folder" data-path={path}>
    <div className="flex items-center gap-3">
      <bdi translate="no" className="min-w-0 grow font-medium wrap-anywhere rtl:text-right">{path}</bdi>
      {can && <RowMenu label={`Actions for the folder ${path}`} testId="folder-actions">
        {site && <RowLink href={site} testId="visit-folder">Visit the folder</RowLink>}
        {users && <RowItem testId="open-add-user" onClick={() => onOpen({ kind: "add-user", folder: path })}>Add a user</RowItem>}
        <RowItem danger testId="open-unprotect" onClick={() => onOpen({ kind: "unprotect", folder: path })}>Remove the protection</RowItem>
      </RowMenu>}
    </div>
    <ul role="list" aria-label={`Users of ${path}`} className="flex flex-col ps-4">
      {folder.users.map((user) => <li key={user} className="flex min-h-8 items-center gap-3 pointer-coarse:min-h-11" data-testid="folder-user" data-user={user}>
        <bdi translate="no" className="min-w-0 grow wrap-anywhere text-muted-foreground rtl:text-right">{user}</bdi>
        {can && <RowMenu label={`Actions for ${user} in ${path}`} testId="user-actions">
          <RowItem testId="open-password" onClick={() => onOpen({ kind: "password", folder: path, user })}>New password</RowItem>
          {/* Without a user nobody could open the folder. */}
          {folder.users.length > 1 && <RowItem danger testId="open-remove-user" onClick={() => onOpen({ kind: "remove-user", folder: path, user })}>Remove user</RowItem>}
        </RowMenu>}
      </li>)}
    </ul>
  </li>;
}

function FileRules({ rules }: { rules: FileRule[] }) {
  return <section aria-labelledby="file-rules-heading" className={card} data-testid="file-rules">
    <SectionHeader id="file-rules-heading" title="Rules from the website’s files">They came with the website’s .htaccess files and hold too. This page does not change them.</SectionHeader>
    <ul role="list" className={rows}>
      {rules.map((rule) => <li key={`${rule.path} ${rule.rule} ${rule.file ?? ""}`} className="flex flex-col gap-1 py-3 text-sm last:pb-0" data-testid="file-rule">
        <bdi translate="no" className="font-medium wrap-anywhere rtl:text-right">{rule.path}</bdi>
        <span className="wrap-anywhere">{rule.rule.charAt(0).toUpperCase() + rule.rule.slice(1)}</span>
        <span className="text-xs text-muted-foreground wrap-anywhere">{rule.file ? <>From <Path>{rule.file}</Path></> : "Brought along when the website moved here"}</span>
      </li>)}
    </ul>
  </section>;
}

function HowItWorks() {
  return <Disclosure label="How this works" testId="protection-help">
    <p>A password holds for the folder and all below it, pages, pictures and PHP alike, on every domain of the website. A page that WordPress makes, such as <code translate="no">/shop</code>, is no folder: set a password for it in WordPress.</p>
    <p>With a password on <code translate="no">wp-admin</code>, visitors may be asked for it on other pages too, because some plugins load <code translate="no">/wp-admin/admin-ajax.php</code> for everybody.</p>
    <p>In a protected folder, rewrite rules in a .htaccess file do not work. If a link on the server shows the same files at another address of the website, that address does not ask.</p>
    <p>The password stays with the folder’s name. A folder that you rename or move in Files opens without a password until you protect it again under its new name.</p>
    <p>A blocked address is the visitor’s own, the one in the access log, also when Cloudflare stands in front of the website. An office or a mobile network can share one address among many people, and an address at home can change.</p>
    <p>Only IPv4 addresses can be blocked here. A visitor who comes through Cloudflare over IPv6 can be blocked at Cloudflare.</p>
  </Disclosure>;
}

export function SiteProtection({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const p = useSiteProtection(accountId);
  const [open, setOpen] = useState<Open>();
  const foldersHeading = "protected-folders-heading", blockedHeading = "blocked-addresses-heading";

  const domain = p.data?.site.domain;
  useEffect(() => {
    if (!domain) return;
    document.title = `Protection · ${domain} · Sifruno`;
  }, [domain]);

  const region = <div aria-live="polite" className="sr-only" data-testid="protection-announcer">{p.announcement}</div>;
  if (!p.data) return <div className="flex w-full flex-col gap-4" data-testid="site-protection">
    {p.problem
      ? <ProblemAlert problem={p.problem} onRetry={p.problem.status === 404 ? undefined : p.reload} testId="protection-problem" />
      : p.loading && <div className={card} aria-busy="true"><span className="sr-only">Loading the protected folders…</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-28 w-full" /></div>}
    {region}
  </div>;

  const { site, now } = p.data;
  const live = site.state === "active";
  const can = live && viewer.can(protectionRoutes.change);
  const mayProtect = can && !now.container;
  const full = now.folders_left < 1 || now.users_left < 1;
  const show = (next: Open) => { p.reset(); setOpen(next); };
  const close = () => setOpen(undefined);
  // The dialog or the row is gone after a change, so focus goes to its list.
  const after = (heading: string) => (ok: boolean) => { if (ok) { setOpen(undefined); window.requestAnimationFrame(() => document.getElementById(heading)?.focus()); } };
  const common = (name: "protect_folder" | "add_user" | "set_password" | "remove_user" | "unprotect_folder" | "block_address") => ({ busy: p.busy === name, problem: p.failed(name), refused: p.refused, onClose: close });
  const unblockFailed = p.failure?.name.startsWith("unblock:") ? p.failure.problem : undefined;
  const aboutBlocked = p.said((name) => name === "block_address" || name.startsWith("unblock:"));
  const aboutFolders = aboutBlocked ? "" : p.notice;

  return <div className="flex w-full flex-col gap-4" data-testid="site-protection" data-account-id={now.account_id}>
    {p.problem && <ProblemAlert problem={{ ...p.problem, next: `${p.problem.next} The lists are from the last successful read.` }} onRetry={p.reload} testId="protection-problem" />}
    {mayProtect && !full && <PageActions><Button onClick={() => show({ kind: "protect" })} data-testid="open-protect"><Plus aria-hidden="true" />Protect a folder</Button></PageActions>}
    {!live && <Alert variant="info" data-testid="protection-not-live">
      <Info aria-hidden="true" />
      <AlertTitle>{site.state === "suspended" ? "Suspended: visitors see an error page" : "The protection cannot change now"}</AlertTitle>
      <AlertDescription>{site.state === "suspended"
        ? nextStepFor(viewer.restricted, "Resume the website on its Settings page to change its protection.", `This website was suspended by ${hostLabel(hostName)}. ${onlyYourHostCan("resume it", hostName)}`)
        : nextStepFor(viewer.restricted, "The hosting account needs a check first. Its Settings page says what to do.", `The hosting account needs a check first. ${onlyYourHostCan("run that check", hostName)}`)}</AlertDescription>
    </Alert>}
    {now.container && <Alert variant="info" data-testid="protection-container">
      <Info aria-hidden="true" />
      <AlertTitle>An app in a container answers for this website</AlertTitle>
      <AlertDescription>Visitors never reach the website’s folders, so no folder can ask for a password. Set one in the app itself. Blocked addresses work.</AlertDescription>
    </Alert>}

    <section id="protected-folders" aria-labelledby={foldersHeading} className={card}>
      <SectionHeader id={foldersHeading} title="Protected folders" tabIndex={-1}>The browser asks a visitor for a user name and a password before it opens one.</SectionHeader>
      {!open && <Outcome text={aboutFolders} testId="folders-notice" />}
      {mayProtect && full && <p className="text-sm" data-testid="folders-full">{now.folders_left < 1 ? "This website has the most folders with rules it can have. Remove the protection of one to protect another." : "The protected folders have the most users they can have together. Remove one to add another."}</p>}
      {now.folders.length === 0
        ? <p className="text-sm text-muted-foreground" data-testid="folders-empty">No protected folders</p>
        : <ul role="list" aria-labelledby={foldersHeading} className={rows} data-testid="protected-folders">
          {now.folders.map((folder) => <Folder key={folder.path} folder={folder} can={can} users={now.users_left > 0 && !now.container} onOpen={show}
            site={now.container ? undefined : new URL(folder.path, site.url).href} />)}
        </ul>}
    </section>

    <section id="blocked-addresses" aria-labelledby={blockedHeading} className={card}>
      <SectionHeader id={blockedHeading} title="Blocked addresses" tabIndex={-1}
        actions={can && now.blocked_left > 0 && <Button variant={mayProtect && !full ? "outline" : "default"} disabled={Boolean(p.busy)} onClick={() => show({ kind: "block" })} data-testid="open-block"><Plus aria-hidden="true" />Block an address</Button>}>
        Visitors from these addresses get an error page (403) on the whole website.
      </SectionHeader>
      {!open && <Outcome text={aboutBlocked} testId="blocked-notice" />}
      {can && now.blocked_left < 1 && <p className="text-sm" data-testid="blocked-full">This website blocks the most addresses it can. Unblock one to block another, or block a network in place of its single addresses.</p>}
      {unblockFailed && <ProblemAlert problem={unblockFailed} testId="unblock-problem" />}
      {now.blocked.length === 0
        ? <p className="text-sm text-muted-foreground" data-testid="blocked-empty">No blocked addresses</p>
        : <ul role="list" aria-labelledby={blockedHeading} className={rows} data-testid="blocked-addresses">
          {now.blocked.map(({ address, note }) => <li key={address} className="flex items-center gap-3 py-3 text-sm last:pb-0" data-testid="blocked-address" data-address={address}>
            <div className="flex min-w-0 grow flex-col gap-1">
              <bdi translate="no" className="font-medium tabular-nums wrap-anywhere rtl:text-right">{address}</bdi>
              {note && <span className="text-muted-foreground wrap-anywhere">{note}</span>}
            </div>
            {can && <BusyButton type="button" variant="ghost" size="sm" className="shrink-0 pointer-coarse:min-h-11" busy={p.busy === `unblock:${address}`} busyLabel="Unblocking…" disabled={Boolean(p.busy)}
              onClick={() => void p.save({ change: "unblock_address", address }).then(after(blockedHeading))} data-testid="unblock">Unblock<span className="sr-only"> {address}</span></BusyButton>}
          </li>)}
        </ul>}
    </section>

    <SiteFirewall accountId={now.account_id} wordpressSite={site.kind === "wordpress"} live={live} />
    {now.file_rules.length > 0 && <FileRules rules={now.file_rules} />}
    <HowItWorks />
    <MalwareScan accountId={now.account_id} live={live} announcer={p.announcer} />

    {open?.kind === "protect" && <UserDialog {...common("protect_folder")} onSave={(folder, user, password) => void p.save({ change: "protect_folder", folder, user, password }).then(after(foldersHeading))} />}
    {open?.kind === "add-user" && <UserDialog {...common("add_user")} folder={open.folder} onSave={(folder, user, password) => void p.save({ change: "add_user", folder, user, password }).then(after(foldersHeading))} />}
    {open?.kind === "password" && <PasswordDialog {...common("set_password")} folder={open.folder} user={open.user} onSave={(password) => void p.save({ change: "set_password", folder: open.folder, user: open.user, password }).then(after(foldersHeading))} />}
    {open?.kind === "remove-user" && <Shell {...common("remove_user")} title={<>Remove <Path>{open.user}</Path> from <Path>{open.folder}</Path>?</>} description="This user name and password do not open the folder any more. The other users stay."
      cancel="Keep the user" confirm="Remove user" busyLabel="Removing…" danger testId="remove-user-dialog" onSubmit={() => void p.save({ change: "remove_user", folder: open.folder, user: open.user }).then(after(foldersHeading))} />}
    {open?.kind === "unprotect" && <Shell {...common("unprotect_folder")} title={<>Remove the protection of <Path>{open.folder}</Path>?</>} description={`${now.file_rules.some((rule) => rule.path === open.folder) ? "The rule from the website’s files for this folder counts again" : "Everybody can open the folder then"}, and its users and their passwords are deleted. Its files stay as they are.`}
      cancel="Keep it" confirm="Remove protection" busyLabel="Removing…" danger testId="unprotect-dialog" onSubmit={() => void p.save({ change: "unprotect_folder", folder: open.folder }).then(after(foldersHeading))} />}
    {open?.kind === "block" && <BlockDialog {...common("block_address")} yours={now.your_address}
      onSave={(address, note, own) => void p.save({ change: "block_address", address, ...(note ? { note } : {}), ...(own ? { confirm_own_address: true } : {}) }).then(after(blockedHeading))} />}
    {region}
  </div>;
}
