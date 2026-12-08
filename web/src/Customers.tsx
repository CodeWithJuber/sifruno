import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { Menu } from "@base-ui/react/menu";
import { Check, CircleCheck, Copy, Ellipsis, Eye, Globe, Info, Link2, LoaderCircle, Plus, Power, Search, SearchX, Trash2, UserRound, Users } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { PanelTrustNote } from "@/components/panel-trust-note";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { formatBytes, formatDateTime } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { checkUsername, checkWebsites, createCustomer, CustomersApiError, listCustomers, loginState, newSetupLink, removeCustomer, setCustomerDisabled, setCustomerWebsites, setupLinkURL } from "@/lib/customers-api";
import type { CustomerList, CustomerLogin, CustomerSetupLink } from "@/lib/customers-api";
import { customerFieldFor, filterLogins, loginDisk, loginWebsites, onlyLoginOf, searchFromAddress, unownedWords, websitesCount, websitesSummary } from "@/lib/people";
import type { LoginWebsites } from "@/lib/people";
import { searchFromRows, stateFact } from "@/lib/website-view";
import { listWebsites, WebsitesApiError } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { useAddressFilter } from "@/WebsitesPage";

// Customers: the list of Customer logins first, one line each: its
// websites by name, how many, the disk they use together and whether the
// customer can sign in, with the one everyday action (View as customer);
// the rarer changes sit in the row's menu. A new login is made in a dialog,
// which then shows its one-time setup link, so the link stays where the
// admin is looking. The link lives only in that dialog's state. Coloured
// text uses div or span, as on the other new screens.
//
// Two things here are easy to take for each other, so every text names
// which it is. Turning sign-in off stops the customer signing in to the
// panel; their websites keep running. Suspending a website (its Settings
// tab) takes it offline; the customer can still sign in.

const panel = "rounded-lg border border-border bg-card";

function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof CustomersApiError || error instanceof WebsitesApiError) return { what: error.message, why: error.why, next: error.next, technical: error.technical, status: error.status };
  if (error instanceof Error && error.message) return { what, why: error.message, next: "Reload the page and try again.", technical: error.name, status: 0 };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: "unknown error", status: 0 };
}

// ---- Behaviour --------------------------------------------------------------

// A change the admin confirms in the dialog. "off" signs the customer out,
// so it is confirmed; turning a login on again is not.
type Change = { kind: "websites" | "link" | "remove" | "off"; login: CustomerLogin };
// What was done, and after a removed login how many websites no customer
// login can open any more.
type Notice = { text: string; unowned: number };
type Outcome<T> = { ok: true; value: T } | { ok: false; problem: Problem; field?: "username" | "websites" };

// The Customers page's state and verbs: the logins and the websites they can
// be given, loading and its problems, the last notice, which row is busy,
// and the changes. The screen below only lays them out.
function useCustomers() {
  const shell = useShell();
  const { revision, setPageResource } = shell;
  const [list, setList] = useState<CustomerList>();
  const [sites, setSites] = useState<Website[]>([]);
  // False until the websites were read once: until then a login's websites
  // are a number, not names, and none is called removed.
  const [sitesRead, setSitesRead] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [sitesProblem, setSitesProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const [said, setSaid] = useState<Notice>();
  const setNotice = (text: string, unowned = 0) => setSaid(text ? { text, unowned } : undefined);
  const [busy, setBusy] = useState("");

  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    setLoading(true);
    listCustomers({ signal: controller.signal }).then(
      (next) => { if (live) { setList(next); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, "The customer logins could not be loaded.")); setLoading(false); } },
    );
    listWebsites({ signal: controller.signal }).then(
      (next) => { if (live) { setSites(next); setSitesRead(true); setSitesProblem(undefined); } },
      (error: unknown) => { if (live) setSitesProblem(problemFrom(error, "The websites could not be loaded.")); },
    );
    return () => { live = false; controller.abort(); };
  }, [revision, attempt]);
  useEffect(() => {
    setPageResource("customers", { data: list, loading, error: problem?.what, loadedAt });
  }, [list, loading, problem, loadedAt, setPageResource]);

  const reload = useCallback(() => setAttempt((value) => value + 1), []);
  const byId = useMemo(() => new Map(sites.map((site) => [site.account_id, site])), [sites]);
  const siteOf = useCallback((id: string) => byId.get(id), [byId]);
  const domainOf = useCallback((id: string) => byId.get(id)?.domain, [byId]);
  // The websites only this login can open, by name where the list has them.
  const unownedAfter = useCallback((login: CustomerLogin) => onlyLoginOf(login.username, list?.items ?? []).filter((id) => !sitesRead || byId.has(id)), [list, sitesRead, byId]);

  const viewAs = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined);
    try { await shell.viewAs(login.username); }
    catch (error) { setProblem(problemFrom(error, `The panel could not open ${login.username}'s view.`)); setBusy(""); }
  };
  const turnOn = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined); setNotice("");
    try { await setCustomerDisabled(login.username, false); setNotice(`${login.username} can sign in again.`); reload(); }
    catch (error) { setProblem(problemFrom(error, "Sign-in was not turned on.")); }
    finally { setBusy(""); }
  };
  const create = async (username: string, websites: string[]): Promise<Outcome<CustomerSetupLink>> => {
    try {
      const link = await createCustomer(username, websites);
      setNotice(""); reload();
      return { ok: true, value: link };
    } catch (error) {
      const next = problemFrom(error, "The login was not made.");
      return { ok: false, problem: next, field: customerFieldFor(next.status, next.technical) };
    }
  };
  const apply = async ({ kind, login }: Change, websites: string[]): Promise<Outcome<CustomerLogin | CustomerSetupLink>> => {
    try {
      let value: CustomerLogin | CustomerSetupLink;
      if (kind === "websites") { value = await setCustomerWebsites(login.username, websites); setNotice(`${login.username} now has ${websites.length === 1 ? "1 website" : `${websites.length} websites`}.`); }
      else if (kind === "link") { value = await newSetupLink(login.username); setNotice(""); }
      else if (kind === "off") {
        value = await setCustomerDisabled(login.username, true);
        setNotice(`${login.username} is signed out and cannot sign in until you turn sign-in on again. ${login.websites.length === 1 ? "Their website is not changed and keeps" : "Their websites are not changed and keep"} running.`);
      } else {
        const unowned = unownedAfter(login).length;
        value = await removeCustomer(login.username);
        setNotice(`Removed ${login.username}'s login. Nothing on the server was deleted${unowned === 0 ? "." : unowned === 1 ? "; 1 website now has no customer." : `; ${unowned} websites now have no customer.`}`, unowned);
      }
      reload();
      return { ok: true, value };
    } catch (error) {
      const what = kind === "websites" ? "The websites were not changed." : kind === "link" ? (login.setup === "done" ? "Sign-in was not reset, and no link was made." : "No new setup link was made.") : kind === "off" ? "Sign-in was not turned off." : "The login was not removed.";
      return { ok: false, problem: problemFrom(error, what) };
    }
  };

  const full = list ? list.items.length >= list.capacity : false;
  return { list, sites, sitesRead, loading, problem, sitesProblem, notice: said, busy, full, siteOf, domainOf, unownedAfter, reload, viewAs, turnOn, create, apply };
}

// ---- Pieces -----------------------------------------------------------------

// The websites a login may reach, as checkboxes.
function WebsitePicker({ sites, selected, onChange, error }: { sites: readonly Website[]; selected: readonly string[]; onChange: (next: string[]) => void; error?: string }) {
  const id = useId();
  if (sites.length === 0) return <div className="flex flex-col items-start gap-2 text-sm text-foreground">
    <span>Create the customer's website first, then give this login access to it.</span>
    <Link to="/websites/new" className={cn(buttonVariants({ variant: "outline", size: "sm" }))}><Plus aria-hidden="true" data-icon="inline-start" />New website</Link>
  </div>;
  return <FieldSet className="gap-2" aria-describedby={error ? `${id}-error` : undefined} aria-invalid={error ? true : undefined} data-invalid={error ? true : undefined}>
    <FieldLegend variant="label">Websites</FieldLegend>
    <div className="grid max-h-64 gap-1 overflow-y-auto rounded-lg border border-border p-2 sm:grid-cols-2">
      {sites.map((site) => <label key={site.account_id} className="flex min-h-9 cursor-pointer items-center gap-2 rounded-lg px-2 py-1 text-sm text-foreground hover:bg-muted pointer-coarse:min-h-11">
        <Checkbox name="websites" value={site.account_id} checked={selected.includes(site.account_id)} data-testid="pick-website" data-domain={site.domain}
          onCheckedChange={(checked) => onChange(checked ? [...selected, site.account_id] : selected.filter((value) => value !== site.account_id))} />
        <bdi className="wrap-anywhere" translate="no">{site.domain}</bdi>
      </label>)}
    </div>
    {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
  </FieldSet>;
}

// The link, shown once, inside the dialog that made it. The copy result goes
// to one role="status" region beside the button, which stays enabled so a
// failed copy can be retried; if the clipboard is refused, the link is
// selected for the keyboard.
function SetupLinkView({ link, onDone }: { link: CustomerSetupLink; onDone: () => void }) {
  const url = setupLinkURL(link.setup_link, window.location.origin);
  const [message, setMessage] = useState("");
  const [failed, setFailed] = useState(false);
  const field = useRef<HTMLInputElement>(null);
  const last = useRef("");
  const copy = async () => {
    let next: string;
    try { await navigator.clipboard.writeText(url); next = "Copied"; setFailed(false); }
    catch { field.current?.focus(); field.current?.select(); next = "Copy failed. The link is selected: press Ctrl+C or ⌘C."; setFailed(true); }
    if (next === last.current) next += " ";
    last.current = next;
    setMessage("");
    requestAnimationFrame(() => setMessage(next));
  };
  return <div className="grid gap-4" data-testid="setup-link-panel">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Send this link to <bdi translate="no">{link.username}</bdi></DialogTitle>
      <DialogDescription className="text-start">It works once, until {link.setup_expires_at ? formatDateTime(link.setup_expires_at) : "tomorrow"}. Send it privately.</DialogDescription>
    </DialogHeader>
    <Field>
      <FieldLabel htmlFor="setup-link-value">Setup link</FieldLabel>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input id="setup-link-value" ref={field} readOnly value={url} className="min-w-0 flex-1 font-mono" translate="no" spellCheck={false} autoComplete="off" onFocus={(event) => event.currentTarget.select()} data-testid="setup-link-value" />
        <Button type="button" variant="outline" className="min-w-24" onClick={() => void copy()} data-testid="copy-setup-link">{message.startsWith("Copied") ? <Check aria-hidden="true" data-icon="inline-start" /> : <Copy aria-hidden="true" data-icon="inline-start" />}Copy link</Button>
      </div>
      <span role="status" className={`min-h-5 text-sm ${failed ? "text-destructive" : "text-muted-foreground"}`}>{message}</span>
    </Field>
    <PanelTrustNote place="setup-link" admin testId="setup-link-trust" />
    <DialogFooter>
      <Button type="button" autoFocus onClick={onDone} data-testid="hide-setup-link">Done</Button>
    </DialogFooter>
  </div>;
}

// A new login: username and websites. The submit button stays enabled; the
// checks run on submit and after a field is left, and focus goes to the
// first field with a problem.
function NewLoginForm({ sites, taken, create, onCreated, onCancel }: {
  sites: readonly Website[]; taken: readonly string[];
  create: (username: string, websites: string[]) => Promise<Outcome<CustomerSetupLink>>;
  onCreated: (link: CustomerSetupLink) => void; onCancel: () => void;
}) {
  const [username, setUsername] = useState("");
  // With one website on the server, it is the one to give.
  const [picked, setPicked] = useState<string[]>(() => sites.length === 1 ? [sites[0].account_id] : []);
  const [nameError, setNameError] = useState<string>();
  const [sitesError, setSitesError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const nameField = useRef<HTMLInputElement>(null);
  // The rule is in the hint above the field; an error says only what is wrong.
  const checkName = (value: string) => !value ? "Enter a username." : checkUsername(value) ? "This username does not fit the rule above." : taken.includes(value) ? "Another login has this username. Choose another." : undefined;
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const nameProblem = checkName(username);
    const sitesProblem = checkWebsites(picked);
    setNameError(nameProblem); setSitesError(sitesProblem);
    if (nameProblem) { nameField.current?.focus(); return; }
    if (sitesProblem) { document.querySelector<HTMLInputElement>("[data-testid=pick-website]")?.focus(); return; }
    setBusy(true); setProblem(undefined);
    const outcome = await create(username, picked);
    if (outcome.ok) { onCreated(outcome.value); return; }
    if (outcome.field === "username") { setNameError(outcome.problem.why); nameField.current?.focus(); }
    else if (outcome.field === "websites") setSitesError(outcome.problem.why);
    else setProblem(outcome.problem);
    setBusy(false);
  };
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" aria-labelledby="new-login-title" data-testid="create-login">
    <DialogHeader>
      <DialogTitle id="new-login-title">New customer login</DialogTitle>
      <DialogDescription className="text-start">The customer manages these websites, never the server.</DialogDescription>
    </DialogHeader>
    <Field data-invalid={nameError ? true : undefined}>
      <FieldLabel htmlFor="login-username">Username</FieldLabel>
      <FieldDescription id="login-username-hint" className="text-start">Lowercase, 3–32 characters, starting with a letter.</FieldDescription>
      <Input id="login-username" name="username" ref={nameField} value={username} required autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={32} translate="no"
        aria-invalid={nameError ? true : undefined} aria-describedby={nameError ? "login-username-hint login-username-error" : "login-username-hint"}
        onBlur={() => { if (username) setNameError(checkName(username)); }}
        onChange={(event) => { const value = event.target.value.toLowerCase(); setUsername(value); if (nameError) setNameError(checkName(value)); }} data-testid="login-username" />
      {nameError && <FieldError id="login-username-error" data-testid="login-username-error">{nameError}</FieldError>}
    </Field>
    <WebsitePicker sites={sites} selected={picked} onChange={(next) => { setPicked(next); if (sitesError) setSitesError(checkWebsites(next)); }} error={sitesError} />
    {problem && <ProblemAlert problem={problem} testId="create-login-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy || sites.length === 0} data-testid="create-login-submit">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Plus aria-hidden="true" data-icon="inline-start" />}{busy ? "Creating…" : "Create login"}
      </Button>
    </DialogFooter>
  </form>;
}

// What a change is called and what it does, said before it is done. A
// login that finished setup gets "Reset sign-in": a new link then replaces
// its password, authenticator app and passkeys. One that has not is only
// sent a new link.
function changeWords({ kind, login }: Change): { title: string; done: string; keep: string; description: string } {
  const reset = login.setup === "done";
  switch (kind) {
    case "websites": return { title: "Websites for", done: "Save websites", keep: "Cancel", description: "The change applies to the customer's next click." };
    case "link": return reset
      ? { title: "Reset sign-in for", done: "Reset and make link", keep: "Cancel", description: "The customer's password, authenticator app and passkeys stop working and their sessions end. They choose new ones from a setup link, which you send them." }
      : { title: "New setup link for", done: "Make new link", keep: "Cancel", description: "The old link stops working." };
    case "off": return { title: "Turn off sign-in for", done: "Turn off sign-in", keep: "Keep sign-in on", description: "The customer is signed out now and cannot sign in to the panel until you turn sign-in on again." };
    case "remove": return { title: "Remove the login of", done: "Remove login", keep: "Keep the login", description: "The customer is signed out and cannot sign in again." };
  }
}

const inlineLink = "wrap-anywhere text-primary underline underline-offset-4 hover:decoration-2";

// What turning sign-in off, or removing the login, does not do: it does not
// suspend or delete a website. The websites are named with their state, each
// a link to its Settings tab, where Suspend website is.
function WebsitesStay({ kind, info, read, unowned }: { kind: "off" | "remove"; info: LoginWebsites; read: boolean; unowned: readonly string[] }) {
  // Not read: every website the login was given counts as missing.
  const count = read ? info.sites.length : info.missing;
  const many = count !== 1;
  const none = count === 0;
  return <Alert variant="info" data-testid={`${kind}-websites`}>
    <Info aria-hidden="true" />
    <AlertTitle>{none ? "This login has no websites on this server" : kind === "off" ? `This does not suspend ${many ? "their websites" : "their website"}` : `${many ? "Their websites stay" : "Their website stays"} on the server`}</AlertTitle>
    {!none && <AlertDescription className="flex flex-col gap-2">
      <div>{kind === "off"
        ? `${many ? "They are" : "It is"} not changed: a live website stays live for visitors, and its cron jobs and SFTP keys keep working.`
        : `Nothing is deleted and ${many ? "they are" : "it is"} not changed: a live website stays live for visitors.`}</div>
      {info.sites.length > 0 && <ul className="m-0 flex max-h-40 list-none flex-col gap-1 overflow-y-auto p-0" aria-label={many ? "Their websites" : "Their website"}>
        {info.sites.map((site) => <li key={site.id} className="flex flex-wrap items-baseline gap-x-2" data-testid="stay-website" data-state={site.state}>
          <Link to="/websites/sites/$accountId/settings" params={{ accountId: site.id }} className={inlineLink}><bdi translate="no">{site.domain}</bdi><span className="sr-only">, settings</span></Link>
          <span className="text-muted-foreground">{stateFact(site.state).text}{kind === "remove" && unowned.includes(site.id) ? " · no other customer login" : ""}</span>
        </li>)}
      </ul>}
      {!read && <div>{websitesCount(count)}; {many ? "their names" : "its name"} could not be read.</div>}
      {kind === "off"
        ? <div>{read ? `To take a website offline instead, open ${many ? "its link above" : "the link above"} and use Suspend website.` : "To take a website offline instead, open it from Websites and use Suspend website on its Settings tab."}</div>
        : read && info.sites.length > 0 && <div data-testid="remove-unowned">{unownedWords(unowned.length, info.sites.length)}</div>}
    </AlertDescription>}
  </Alert>;
}

// A change to one login: its websites, a new setup link, turning sign-in
// off or removing it. Each names what it does before it does it.
function ChangeForm({ change, sites, info, sitesRead, unowned, apply, onDone, onCancel }: {
  change: Change; sites: readonly Website[]; info: LoginWebsites; sitesRead: boolean; unowned: readonly string[];
  apply: (change: Change, websites: string[]) => Promise<Outcome<CustomerLogin | CustomerSetupLink>>;
  onDone: (result: CustomerLogin | CustomerSetupLink) => void; onCancel: () => void;
}) {
  const { kind, login } = change;
  const [picked, setPicked] = useState<string[]>(login.websites);
  const [sitesError, setSitesError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (kind === "websites") { const error = checkWebsites(picked); setSitesError(error); if (error) return; }
    setBusy(true); setProblem(undefined);
    const outcome = await apply(change, picked);
    if (outcome.ok) { onDone(outcome.value); return; }
    setProblem(outcome.problem); setBusy(false);
  };
  const words = changeWords(change);
  const destructive = kind === "remove" || kind === "off";
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid={`${kind}-form`}>
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{words.title} <bdi translate="no">{login.username}</bdi>{kind === "websites" ? "" : "?"}</DialogTitle>
      <DialogDescription className="text-start">{words.description}</DialogDescription>
    </DialogHeader>
    {kind === "websites" && <WebsitePicker sites={sites} selected={picked} onChange={(next) => { setPicked(next); if (sitesError) setSitesError(checkWebsites(next)); }} error={sitesError} />}
    {(kind === "off" || kind === "remove") && <WebsitesStay kind={kind} info={info} read={sitesRead} unowned={unowned} />}
    {problem && <ProblemAlert problem={problem} testId={`${kind}-problem`} />}
    <DialogFooter>
      <Button type="button" variant="outline" autoFocus={kind !== "websites"} disabled={busy} onClick={onCancel}>{words.keep}</Button>
      <Button type="submit" variant={destructive ? "destructive" : "default"} disabled={busy} data-testid={`confirm-${kind}`}>
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : kind === "remove" ? <Trash2 aria-hidden="true" data-icon="inline-start" /> : kind === "off" ? <Power aria-hidden="true" data-icon="inline-start" /> : kind === "link" ? <Link2 aria-hidden="true" data-icon="inline-start" /> : <Check aria-hidden="true" data-icon="inline-start" />}
        {busy ? "Saving…" : words.done}
      </Button>
    </DialogFooter>
  </form>;
}

// The row's rarer actions, in a Base UI menu. The design system has no menu
// component yet, so this one lives here, built from the same tokens as a
// dialog (overlay surface, border, 8px corners).
const menuItemBase = "flex min-h-9 cursor-default items-center gap-2 rounded-lg px-3 text-sm outline-none select-none data-highlighted:bg-muted pointer-coarse:min-h-11 [&_svg]:size-4 [&_svg]:shrink-0";
const menuItem = `${menuItemBase} text-foreground`;
function RowMenu({ login, disabled, onChange, onTurnOn }: { login: CustomerLogin; disabled: boolean; onChange: (change: Change) => void; onTurnOn: () => void }) {
  return <Menu.Root>
    <Menu.Trigger render={<Button variant="outline" size="icon-sm" disabled={disabled} data-testid="login-actions" />}>
      <Ellipsis aria-hidden="true" /><span className="sr-only">More actions for {login.username}</span>
    </Menu.Trigger>
    <Menu.Portal>
      <Menu.Positioner align="end" sideOffset={4} className="z-50 outline-none">
        <Menu.Popup className="min-w-48 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none">
          <Menu.Item className={menuItem} onClick={() => onChange({ kind: "websites", login })}><Globe aria-hidden="true" />Change websites</Menu.Item>
          <Menu.Item className={menuItem} onClick={() => onChange({ kind: "link", login })} data-testid="new-link"><Link2 aria-hidden="true" />{login.setup === "done" ? "Reset sign-in" : "New setup link"}</Menu.Item>
          {login.disabled
            ? <Menu.Item className={menuItem} onClick={onTurnOn} data-testid="turn-on"><Power aria-hidden="true" />Turn on sign-in</Menu.Item>
            : <Menu.Item className={menuItem} onClick={() => onChange({ kind: "off", login })} data-testid="turn-off"><Power aria-hidden="true" />Turn off sign-in</Menu.Item>}
          <Menu.Item className={`${menuItemBase} text-destructive`} onClick={() => onChange({ kind: "remove", login })} data-testid="remove-login"><Trash2 aria-hidden="true" />Remove login</Menu.Item>
        </Menu.Popup>
      </Menu.Positioner>
    </Menu.Portal>
  </Menu.Root>;
}

const tones: Record<ReturnType<typeof loginState>["tone"], "success" | "warning" | "outline"> = { ready: "success", waiting: "outline", attention: "warning", off: "outline" };

// A login's websites in its row: the first two by name, each a link to the
// website, then how many more (a link to the Websites list searched for this
// customer), and under them the count and what needs a look.
function LoginSites({ login, info, read }: { login: CustomerLogin; info: LoginWebsites; read: boolean }) {
  const link = "wrap-anywhere text-primary underline-offset-4 hover:underline";
  const first = info.sites.slice(0, 2);
  const more = info.sites.length - first.length;
  return <span className="flex flex-col gap-1">
    {first.length > 0 && <span>
      {first.map((site, index) => <span key={site.id}>{index > 0 && ", "}<Link to="/websites/sites/$accountId" params={{ accountId: site.id }} className={link}><bdi translate="no">{site.domain}</bdi></Link></span>)}
      {more > 0 && <> and <Link to="/websites" search={{ q: login.username }} className={link} data-testid="login-more-websites">{more} more<span className="sr-only"> websites of {login.username}</span></Link></>}
    </span>}
    <span className="text-xs text-muted-foreground tabular-nums" data-testid="login-websites-count">{websitesSummary(info, read)}</span>
  </span>;
}

// One row per login: name, websites, the disk they use, sign-in, then the
// actions. A table while the container has room for its columns; narrower
// (a phone) each row stacks into a short card, where the disk line names
// itself because the column heading is gone. In a card the sign-in state sits
// beside the name and moves under it when the two do not fit on one line. A
// name is never split unless it is longer than its column can spare.
function LoginTable({ rows, sitesRead, busy, onViewAs, onTurnOn, onChange }: {
  rows: readonly { login: CustomerLogin; info: LoginWebsites }[]; sitesRead: boolean; busy: string;
  onViewAs: (login: CustomerLogin) => void; onTurnOn: (login: CustomerLogin) => void; onChange: (change: Change) => void;
}) {
  return <div className="@container">
    <table className="w-full text-sm @max-3xl:block" aria-labelledby="logins-heading" data-testid="logins-list">
      <thead className="@max-3xl:hidden">
        <tr className="border-b border-border text-start text-xs text-muted-foreground">
          <th scope="col" className="h-10 px-3 text-start font-medium">Customer</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Websites</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Disk used</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Sign-in</th>
          <th scope="col" className="h-10 px-3 text-end font-medium"><span className="sr-only">Actions</span></th>
        </tr>
      </thead>
      <tbody className="@max-3xl:flex @max-3xl:flex-col @max-3xl:gap-2">
        {rows.map(({ login, info }) => {
          const state = loginState(login);
          const disk = loginDisk(info, sitesRead, formatBytes);
          return <tr key={login.username} className="border-b border-border last:border-0 @max-3xl:flex @max-3xl:flex-wrap @max-3xl:items-center @max-3xl:gap-x-3 @max-3xl:gap-y-1 @max-3xl:rounded-lg @max-3xl:border @max-3xl:p-3 @max-3xl:last:border" data-testid="login-row" data-username={login.username}>
            <th scope="row" className="px-3 py-2 text-start font-medium @max-3xl:order-1 @max-3xl:min-w-0 @max-3xl:grow @max-3xl:p-0">
              <span className="flex max-w-48 min-w-0 items-center gap-2 @max-3xl:max-w-none"><UserRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /><bdi className="min-w-0 break-words text-foreground" translate="no" data-testid="login-name">{login.username}</bdi></span>
            </th>
            <td className="px-3 py-2 text-foreground @max-3xl:order-3 @max-3xl:basis-full @max-3xl:p-0" data-testid="login-websites"><LoginSites login={login} info={info} read={sitesRead} /></td>
            <td className="px-3 py-2 @max-3xl:order-4 @max-3xl:basis-full @max-3xl:p-0" data-testid="login-disk">
              <span className="hidden text-muted-foreground @max-3xl:inline">Disk used: </span>
              <span className={disk.known ? "whitespace-nowrap text-foreground tabular-nums" : "text-muted-foreground"}>{disk.text}</span>
              {disk.note && <span className="block text-xs text-muted-foreground @max-3xl:inline"><span className="hidden @max-3xl:inline"> (</span>{disk.note}<span className="hidden @max-3xl:inline">)</span></span>}
            </td>
            <td className="px-3 py-2 @max-3xl:order-2 @max-3xl:max-w-full @max-3xl:p-0">
              <span className="flex flex-wrap items-center gap-2">
                <Badge variant={tones[state.tone]} data-testid="login-state">{state.label}</Badge>
                {login.setup === "pending" && login.setup_expires_at && !login.disabled && <span className="text-xs text-muted-foreground tabular-nums">until <time dateTime={login.setup_expires_at}>{formatDateTime(login.setup_expires_at)}</time></span>}
              </span>
            </td>
            <td className="px-3 py-2 @max-3xl:order-5 @max-3xl:basis-full @max-3xl:p-0 @max-3xl:pt-1">
              <span className="flex items-center justify-end gap-2 @max-3xl:justify-start">
                <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => onViewAs(login)} data-testid="view-as">
                  {busy === login.username ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}View as customer<span className="sr-only"> {login.username}</span>
                </Button>
                <RowMenu login={login} disabled={Boolean(busy)} onChange={onChange} onTurnOn={() => onTurnOn(login)} />
              </span>
            </td>
          </tr>;
        })}
      </tbody>
    </table>
  </div>;
}

// ---- The screen -------------------------------------------------------------

type DialogState = { view: "new" } | { view: "change"; change: Change } | { view: "link"; link: CustomerSetupLink };

export function Customers() {
  const model = useCustomers();
  const { list, sites, sitesRead, loading, problem, sitesProblem, notice, busy, full } = model;
  // The search is kept in the address (?q=), so the Websites list can link
  // to one customer here and a reload keeps what was typed.
  const [query, setQuery] = useAddressFilter(searchFromAddress, (text: string) => ({ q: text.trim() ? text : undefined }));
  const searching = query.trim() !== "";
  const found = useMemo(() => list ? filterLogins(list.items, query, model.domainOf) : [], [list, query, model.domainOf]);
  const rows = useMemo(() => found.map((login) => ({ login, info: loginWebsites(login.websites, model.siteOf) })), [found, model.siteOf]);
  const [dialog, setDialog] = useState<DialogState>();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [round, setRound] = useState(0);
  const listHeading = useRef<HTMLHeadingElement>(null);
  const open = (next: DialogState) => { setDialog(next); setRound((value) => value + 1); setDialogOpen(true); };
  const close = () => setDialogOpen(false);
  const showLink = (link: CustomerSetupLink) => { setDialog({ view: "link", link }); setRound((value) => value + 1); };

  const newButton = <Button onClick={() => open({ view: "new" })} disabled={full} data-testid="new-login"><Plus aria-hidden="true" data-icon="inline-start" />New customer login</Button>;
  // The setup link shows once; leaving while it is on screen loses it.
  useLeaveGuard(dialogOpen && dialog?.view === "link", "Leave this page? The setup link is shown only once.");
  return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="customers">
    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="logins-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-baseline gap-3">
          <h2 id="logins-heading" ref={listHeading} tabIndex={-1} className="outline-none">Customer logins</h2>
          {list && <span className="text-sm text-muted-foreground tabular-nums" data-testid="logins-count">{list.items.length} of at most {list.capacity}</span>}
        </div>
        {newButton}
      </div>
      {full && <Alert variant="info"><Users aria-hidden="true" /><AlertTitle>This panel keeps at most {list?.capacity} logins. Remove an unused one to add another.</AlertTitle></Alert>}
      {notice && <Alert variant="success" role="status" data-testid="customers-notice">
        <CircleCheck aria-hidden="true" />
        <AlertTitle className="wrap-anywhere">{notice.text}</AlertTitle>
        {notice.unowned > 0 && <AlertDescription><Link to="/websites" search={{ customer: "none" }} className={inlineLink} data-testid="show-no-customer">Show websites with no customer</Link></AlertDescription>}
      </Alert>}
      {sitesProblem && <ProblemAlert problem={sitesProblem} onRetry={model.reload} testId="customer-sites-problem" />}
      {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} The list below is from the last successful read.` } : problem} onRetry={model.reload} testId="customers-problem" />}
      {list && (list.items.length >= searchFromRows || searching) && <div className="flex flex-wrap items-center gap-2" role="search" aria-label="Find a customer login" data-testid="logins-filter">
        <div className="relative min-w-0 grow basis-64">
          <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input type="search" name="login-search" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={100} className="ps-9" aria-label="Search customer logins by username or website" placeholder="Username or website…"
            value={query} onChange={(event) => setQuery(event.target.value, true)} data-testid="logins-search" />
        </div>
        {searching && <>
          <span className="text-sm text-muted-foreground tabular-nums" role="status" data-testid="logins-shown">{found.length} of {list.items.length === 1 ? "1 login" : `${list.items.length} logins`}</span>
          <Button type="button" variant="ghost" onClick={() => setQuery("")} data-testid="logins-clear">Clear</Button>
        </>}
      </div>}
      {!list
        ? loading && <div className="flex flex-col gap-3" aria-busy="true"><span className="sr-only">Loading the customer logins…</span><Skeleton className="h-12 w-full" /><Skeleton className="h-12 w-full" /></div>
        : list.items.length === 0
          ? <Empty className="border border-dashed border-border py-8" data-testid="customers-empty">
            <EmptyHeader>
              <EmptyMedia variant="icon"><Users aria-hidden="true" /></EmptyMedia>
              <EmptyTitle>No customer logins yet</EmptyTitle>
              <EmptyDescription>A customer signs in with their own login and sees only their websites.</EmptyDescription>
            </EmptyHeader>
          </Empty>
          : rows.length === 0
            ? <Empty className="border border-dashed border-border py-8" data-testid="logins-no-match">
              <EmptyHeader>
                <EmptyMedia variant="icon"><SearchX aria-hidden="true" /></EmptyMedia>
                <EmptyTitle>No customer login matches</EmptyTitle>
                <EmptyDescription className="wrap-anywhere">None of your {list.items.length === 1 ? "1 login" : `${list.items.length} logins`} has &quot;{query.trim()}&quot; in its username or in the name of one of its websites.</EmptyDescription>
              </EmptyHeader>
              <EmptyContent><Button type="button" variant="outline" onClick={() => setQuery("")} data-testid="logins-clear-empty">Clear search</Button></EmptyContent>
            </Empty>
            : <LoginTable rows={rows} sitesRead={sitesRead} busy={busy} onViewAs={(login) => void model.viewAs(login)} onTurnOn={(login) => void model.turnOn(login)} onChange={(change) => open({ view: "change", change })} />}
    </section>
    {/* The link view keeps the dialog open against a stray click outside. */}
    <Dialog open={dialogOpen} disablePointerDismissal={dialog?.view === "link"} onOpenChange={(next) => { if (!next) close(); }} onOpenChangeComplete={(next) => { if (!next) setDialog(undefined); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="customer-dialog" finalFocus={() => dialog?.view === "link" ? listHeading.current ?? true : true}>
        {dialog?.view === "new" && <NewLoginForm key={round} sites={sites} taken={list?.items.map((item) => item.username) ?? []} create={model.create} onCreated={showLink} onCancel={close} />}
        {dialog?.view === "change" && <ChangeForm key={round} change={dialog.change} sites={sites} apply={model.apply} onCancel={close}
          info={loginWebsites(dialog.change.login.websites, model.siteOf)} sitesRead={sitesRead} unowned={model.unownedAfter(dialog.change.login)}
          onDone={(result) => { if ("setup_link" in result) showLink(result); else close(); }} />}
        {dialog?.view === "link" && <SetupLinkView key={round} link={dialog.link} onDone={close} />}
      </DialogContent>
    </Dialog>
  </div>;
}
