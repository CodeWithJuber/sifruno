import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { Menu } from "@base-ui/react/menu";
import { Check, CircleCheck, Copy, Ellipsis, Eye, Globe, Link2, LoaderCircle, Plus, Power, Trash2, UserRound, Users } from "lucide-react";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { PanelTrustNote } from "@/components/panel-trust-note";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { formatDateTime } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { checkUsername, checkWebsites, createCustomer, CustomersApiError, listCustomers, loginState, newSetupLink, removeCustomer, setCustomerDisabled, setCustomerWebsites, setupLinkURL } from "@/lib/customers-api";
import type { CustomerList, CustomerLogin, CustomerSetupLink } from "@/lib/customers-api";
import { customerFieldFor, websitesLine } from "@/lib/people";
import { listWebsites, WebsitesApiError } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";

// Customers: the list of Customer logins first, one line each, with its
// state and the one everyday action (View as customer); the rarer changes
// sit in the row's menu. A new login is made in a dialog, which then shows
// its one-time setup link, so the link stays where the admin is looking.
// The link lives only in that dialog's state. Coloured text uses div or
// span, as on the other new screens.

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
type Outcome<T> = { ok: true; value: T } | { ok: false; problem: Problem; field?: "username" | "websites" };

// The Customers page's state and verbs: the logins and the websites they can
// be given, loading and its problems, the last notice, which row is busy,
// and the changes. The screen below only lays them out.
function useCustomers() {
  const shell = useShell();
  const { revision, setPageResource } = shell;
  const [list, setList] = useState<CustomerList>();
  const [sites, setSites] = useState<Website[]>([]);
  const [problem, setProblem] = useState<Problem>();
  const [sitesProblem, setSitesProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const [notice, setNotice] = useState("");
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
      (next) => { if (live) { setSites(next); setSitesProblem(undefined); } },
      (error: unknown) => { if (live) setSitesProblem(problemFrom(error, "The websites could not be loaded.")); },
    );
    return () => { live = false; controller.abort(); };
  }, [revision, attempt]);
  useEffect(() => {
    setPageResource("customers", { data: list, loading, error: problem?.what, loadedAt });
  }, [list, loading, problem, loadedAt, setPageResource]);

  const reload = useCallback(() => setAttempt((value) => value + 1), []);
  const domains = useMemo(() => new Map(sites.map((site) => [site.account_id, site.domain])), [sites]);
  const domainOf = useCallback((id: string) => domains.get(id), [domains]);

  const viewAs = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined);
    try { await shell.viewAs(login.username); }
    catch (error) { setProblem(problemFrom(error, `The panel could not open ${login.username}'s view.`)); setBusy(""); }
  };
  const turnOn = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined); setNotice("");
    try { await setCustomerDisabled(login.username, false); setNotice(`${login.username} can sign in again.`); reload(); }
    catch (error) { setProblem(problemFrom(error, "The login was not turned on.")); }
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
      else if (kind === "off") { value = await setCustomerDisabled(login.username, true); setNotice(`${login.username} is signed out and cannot sign in until you turn the login on.`); }
      else { value = await removeCustomer(login.username); setNotice(`Removed ${login.username}. Its websites stay on the server.`); }
      reload();
      return { ok: true, value };
    } catch (error) {
      const what = kind === "websites" ? "The websites were not changed." : kind === "link" ? "No new setup link was made." : kind === "off" ? "The login was not turned off." : "The login was not removed.";
      return { ok: false, problem: problemFrom(error, what) };
    }
  };

  const full = list ? list.items.length >= list.capacity : false;
  return { list, sites, loading, problem, sitesProblem, notice, busy, full, domainOf, reload, viewAs, turnOn, create, apply };
}

// ---- Pieces -----------------------------------------------------------------

// The websites a login may reach, as checkboxes.
function WebsitePicker({ sites, selected, onChange, error }: { sites: readonly Website[]; selected: readonly string[]; onChange: (next: string[]) => void; error?: string }) {
  const id = useId();
  if (sites.length === 0) return <div className="flex flex-col items-start gap-2 text-sm text-foreground">
    <span>Make a website first, then give a login to it.</span>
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

const changeText = {
  websites: { title: (name: string) => `Websites for ${name}`, done: "Save websites", what: "" },
  link: { title: (name: string) => `New setup link for ${name}?`, done: "Make new link", what: "" },
  off: { title: (name: string) => `Turn off ${name}?`, done: "Turn off", what: "The customer is signed out at once and cannot sign in until you turn the login on. Their websites keep running." },
  remove: { title: (name: string) => `Remove ${name}?`, done: "Remove login", what: "The customer is signed out and cannot sign in again. Their websites stay on the server." },
} as const;

// A change to one login: its websites, a new setup link, turning it off or
// removing it. Each names what it does before it does it.
function ChangeForm({ change, sites, apply, onDone, onCancel }: {
  change: Change; sites: readonly Website[];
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
  const text = changeText[kind];
  const description = kind === "link"
    ? (login.setup === "done" ? "The customer's password and authenticator app stop working and their sessions end. They choose new ones from the link." : "The old link stops working.")
    : kind === "websites" ? "The change applies to the customer's next click." : text.what;
  const destructive = kind === "remove" || kind === "off";
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid={`${kind}-form`}>
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{text.title(login.username)}</DialogTitle>
      <DialogDescription className="text-start">{description}</DialogDescription>
    </DialogHeader>
    {kind === "websites" && <WebsitePicker sites={sites} selected={picked} onChange={(next) => { setPicked(next); if (sitesError) setSitesError(checkWebsites(next)); }} error={sitesError} />}
    {problem && <ProblemAlert problem={problem} testId={`${kind}-problem`} />}
    <DialogFooter>
      <Button type="button" variant="outline" autoFocus={kind !== "websites"} disabled={busy} onClick={onCancel}>{destructive ? "Keep the login" : "Cancel"}</Button>
      <Button type="submit" variant={destructive ? "destructive" : "default"} disabled={busy} data-testid={`confirm-${kind}`}>
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : kind === "remove" ? <Trash2 aria-hidden="true" data-icon="inline-start" /> : kind === "off" ? <Power aria-hidden="true" data-icon="inline-start" /> : kind === "link" ? <Link2 aria-hidden="true" data-icon="inline-start" /> : <Check aria-hidden="true" data-icon="inline-start" />}
        {busy ? "Saving…" : text.done}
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
          <Menu.Item className={menuItem} onClick={() => onChange({ kind: "link", login })} data-testid="new-link"><Link2 aria-hidden="true" />New setup link</Menu.Item>
          {login.disabled
            ? <Menu.Item className={menuItem} onClick={onTurnOn} data-testid="turn-on"><Power aria-hidden="true" />Turn on</Menu.Item>
            : <Menu.Item className={menuItem} onClick={() => onChange({ kind: "off", login })} data-testid="turn-off"><Power aria-hidden="true" />Turn off</Menu.Item>}
          <Menu.Item className={`${menuItemBase} text-destructive`} onClick={() => onChange({ kind: "remove", login })} data-testid="remove-login"><Trash2 aria-hidden="true" />Remove</Menu.Item>
        </Menu.Popup>
      </Menu.Positioner>
    </Menu.Portal>
  </Menu.Root>;
}

const tones: Record<ReturnType<typeof loginState>["tone"], "success" | "warning" | "outline"> = { ready: "success", waiting: "outline", attention: "warning", off: "outline" };

// One row per login: name, websites, state, then the actions. A table from
// a wide container down; on a phone each row stacks into a short card.
function LoginTable({ list, domainOf, busy, onViewAs, onTurnOn, onChange }: {
  list: CustomerList; domainOf: (id: string) => string | undefined; busy: string;
  onViewAs: (login: CustomerLogin) => void; onTurnOn: (login: CustomerLogin) => void; onChange: (change: Change) => void;
}) {
  return <div className="@container">
    <table className="w-full text-sm @max-xl:block" aria-labelledby="logins-heading" data-testid="logins-list">
      <thead className="@max-xl:hidden">
        <tr className="border-b border-border text-start text-xs text-muted-foreground">
          <th scope="col" className="h-10 px-3 text-start font-medium">Customer</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Websites</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">State</th>
          <th scope="col" className="h-10 px-3 text-end font-medium"><span className="sr-only">Actions</span></th>
        </tr>
      </thead>
      <tbody className="@max-xl:flex @max-xl:flex-col @max-xl:gap-2">
        {list.items.map((login) => {
          const state = loginState(login);
          const line = websitesLine(login.websites, domainOf);
          return <tr key={login.username} className="border-b border-border last:border-0 @max-xl:grid @max-xl:grid-cols-[minmax(0,1fr)_auto] @max-xl:gap-x-3 @max-xl:gap-y-1 @max-xl:rounded-lg @max-xl:border @max-xl:p-3 @max-xl:last:border" data-testid="login-row" data-username={login.username}>
            <th scope="row" className="px-3 py-2 text-start font-medium @max-xl:p-0">
              <span className="flex min-w-0 items-center gap-2"><UserRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /><bdi className="wrap-anywhere text-foreground" translate="no">{login.username}</bdi></span>
            </th>
            <td className="px-3 py-2 text-foreground @max-xl:col-span-2 @max-xl:row-start-2 @max-xl:p-0">
              {line.names.length === 0 && line.removed === 0 ? <span className="text-muted-foreground">None</span> : <>
                {line.names.map((name, index) => <span key={name}>{index > 0 && ", "}<Link to="/websites/sites/$accountId" params={{ accountId: login.websites.find((id) => domainOf(id) === name) ?? "" }} className="wrap-anywhere text-primary underline-offset-4 hover:underline" translate="no">{name}</Link></span>)}
                {line.more > 0 && <span className="text-muted-foreground"> and {line.more} more</span>}
                {line.removed > 0 && <span className="text-muted-foreground">{line.names.length > 0 ? ", " : ""}{line.removed === 1 ? "1 removed website" : `${line.removed} removed websites`}</span>}
              </>}
            </td>
            <td className="px-3 py-2 @max-xl:col-start-2 @max-xl:row-start-1 @max-xl:p-0">
              <span className="flex flex-wrap items-center gap-2">
                <Badge variant={tones[state.tone]} data-testid="login-state">{state.label}</Badge>
                {login.setup === "pending" && login.setup_expires_at && !login.disabled && <span className="text-xs text-muted-foreground tabular-nums">until <time dateTime={login.setup_expires_at}>{formatDateTime(login.setup_expires_at)}</time></span>}
              </span>
            </td>
            <td className="px-3 py-2 @max-xl:col-span-2 @max-xl:row-start-3 @max-xl:p-0 @max-xl:pt-1">
              <span className="flex items-center justify-end gap-2 @max-xl:justify-start">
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
  const { list, sites, loading, problem, sitesProblem, notice, busy, full } = model;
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
          {list && <span className="text-sm text-muted-foreground tabular-nums" data-testid="logins-count">{list.items.length} of {list.capacity}</span>}
        </div>
        {newButton}
      </div>
      {full && <Alert variant="info"><Users aria-hidden="true" /><AlertTitle>This panel keeps at most {list?.capacity} logins. Remove an unused one to add another.</AlertTitle></Alert>}
      {notice && <Alert variant="success" role="status" data-testid="customers-notice"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
      {sitesProblem && <ProblemAlert problem={sitesProblem} onRetry={model.reload} testId="customer-sites-problem" />}
      {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} The list below is from the last successful read.` } : problem} onRetry={model.reload} testId="customers-problem" />}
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
          : <LoginTable list={list} domainOf={model.domainOf} busy={busy} onViewAs={(login) => void model.viewAs(login)} onTurnOn={(login) => void model.turnOn(login)} onChange={(change) => open({ view: "change", change })} />}
    </section>
    {/* The link view keeps the dialog open against a stray click outside. */}
    <Dialog open={dialogOpen} disablePointerDismissal={dialog?.view === "link"} onOpenChange={(next) => { if (!next) close(); }} onOpenChangeComplete={(next) => { if (!next) setDialog(undefined); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="customer-dialog" finalFocus={() => dialog?.view === "link" ? listHeading.current ?? true : true}>
        {dialog?.view === "new" && <NewLoginForm key={round} sites={sites} taken={list?.items.map((item) => item.username) ?? []} create={model.create} onCreated={showLink} onCancel={close} />}
        {dialog?.view === "change" && <ChangeForm key={round} change={dialog.change} sites={sites} apply={model.apply} onCancel={close}
          onDone={(result) => { if ("setup_link" in result) showLink(result); else close(); }} />}
        {dialog?.view === "link" && <SetupLinkView key={round} link={dialog.link} onDone={close} />}
      </DialogContent>
    </Dialog>
  </div>;
}
