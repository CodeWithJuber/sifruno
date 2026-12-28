import { createContext, useCallback, useContext, useEffect, useId, useMemo, useRef, useState } from "react";
import type { FocusEvent, FormEvent, ReactNode, RefObject } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { cn } from "cn";
import { Menu } from "@base-ui/react/menu";
import { Check, CircleCheck, Copy, Ellipsis, Eye, Globe, Info, Link2, LoaderCircle, LogOut, Pause, Play, Plus, Power, RefreshCw, Search, SearchX, Store, Trash2, UserPen, UserRound, Users, UsersRound } from "lucide-react";
import { CustomerPeopleDialog } from "@/account/people";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { SetupLinkOnce } from "@/components/confirm-identity";
import { EmailSetupLink, LinkOpensNothing } from "@/components/email-setup-link";
import { PanelTrustNote } from "@/components/panel-trust-note";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { formatBytes, formatDateTime } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { peopleCount, peopleLine } from "@/lib/customer-people";
import { allCustomers, checkEmail, checkName, checkUsername, checkWebsites, CustomersApiError, keptUsername, loginState, maxWebsites, ownCustomers, profileFieldFor, profileOf, setReseller, setupLinkURL } from "@/lib/customers-api";
import { choiceNote, createFailure, deadEndWords, givenMeanwhile, madeByThisRequest, newCustomerFromAddress, noFreeWebsite, setupLinkWords, websiteChoices, withoutNewCustomer } from "@/lib/new-customer";
import type { WebsiteChoice } from "@/lib/new-customer";
import { copyOutcome, setupMessage } from "@/lib/setup-welcome";
import type { CustomerList, CustomerLogin, CustomerSetupLink, ResellerGrant } from "@/lib/customers-api";
import { changeableWebsites, customerFieldFor, loginDisk, loginWebsites, onlyLoginOf, searchFromAddress, unownedWords, websitesCount, websitesSummary, websitesToSend } from "@/lib/people";
import type { LoginWebsites } from "@/lib/people";
import { customersStay, customersUnder, endedLine, offWords, onlyResellersWebsites, resellerFirst, resellerLine, resellerMenuLabel, savedLine, withCustomer } from "@/lib/resellers";
import { searchFromRows, stateFact } from "@/lib/website-view";
import { listWebsites, WebsitesApiError } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { filterCustomers } from "@/shell/palette";
import { useAddressFilter } from "@/WebsitesPage";
import { CustomerWebsitesDialog, JobNotice } from "@/customers/CustomerWebsites";
import type { CustomerWebsitesJob, JobOutcome } from "@/customers/CustomerWebsites";
import { canChangeCustomerWebsites, jobsFor, mergeSites, menuLabel } from "@/lib/customer-websites";
import type { Job } from "@/lib/customer-websites";
import { canCloseCustomer, CloseCustomerDialog, CloseNoticeAlert, closeMenuLabel } from "@/customers/CloseCustomer";
import type { CloseNotice } from "@/customers/CloseCustomer";
import { GiveWebsite } from "@/customers/GiveWebsite";
import { ResellerForm, ResellerStays } from "@/customers/Resellers";
import { makesWebsites } from "@/lib/auth-api";
import { giveFromAddress, withoutGive } from "@/lib/reseller-websites";

// Customers: the list of Customer logins first, one line each: who it is
// for (the name and contact email the admin keeps), its websites by name,
// how many, the disk they use together and whether the customer can sign
// in, with the one everyday action (View as customer); the rarer changes
// (Edit name and email among them) sit in the row's menu. A new login is made in a dialog,
// which then shows its one-time setup link, so the link stays where the
// admin is looking. The link lives only in that dialog's state. Coloured
// text uses div or span, as on the other new screens.
//
// Two things here are easy to take for each other, so every text names
// which it is. Turning sign-in off stops the customer signing in to the
// panel; their websites keep running. Suspending a website (its Settings
// tab, or all of a customer's at once from its row here) takes it
// offline; the customer can still sign in.
//
// A reseller has this page too, for its own customers (mine): the same list
// and the same changes, without what only the server's admin can do (view the
// panel as a customer, its people, suspending and closing) and with words that
// are true for someone who is a host to its customers and has one itself.

const Mine = createContext(false);
const useMine = () => useContext(Mine);

const panel = "rounded-lg border border-border bg-card";

function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof CustomersApiError || error instanceof WebsitesApiError) return { what: error.message, why: error.why, next: error.next, technical: error.technical, status: error.status };
  if (error instanceof Error && error.message) return { what, why: error.message, next: "Reload the page and try again.", technical: error.name, status: 0 };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: "unknown error", status: 0 };
}

// ---- Behaviour --------------------------------------------------------------

// A change the admin confirms in the dialog. "off" signs the customer out,
// so it is confirmed; turning a login on again is not.
// add: a website to pick for a customer that does not have it yet.
type Change = { kind: "websites" | "link" | "remove" | "off"; login: CustomerLogin; add?: string };
// What was done, and after a removed login how many websites no customer
// login can open any more.
type Notice = { text: string; unowned: number };
// The profile: the name and contact email the admin keeps for a login.
type Profile = { name: string; email: string };
type Outcome<T> = { ok: true; value: T } | { ok: false; problem: Problem; field?: "username" | "websites" | "name" | "email" };

// The Customers page's state and verbs: the logins and the websites they can
// be given, loading and its problems, the last notice, which row is busy,
// and the changes. The screen below only lays them out.
function useCustomers(mine: boolean) {
  const api = mine ? ownCustomers : allCustomers;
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
    api.list({ signal: controller.signal }).then(
      (next) => { if (live) { setList(next); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, "The customer logins could not be loaded.")); setLoading(false); } },
    );
    listWebsites({ signal: controller.signal }).then(
      (next) => { if (live) { setSites(next); setSitesRead(true); setSitesProblem(undefined); } },
      (error: unknown) => { if (live) setSitesProblem(problemFrom(error, "The websites could not be loaded.")); },
    );
    return () => { live = false; controller.abort(); };
  }, [api, revision, attempt]);
  useEffect(() => {
    setPageResource("customers", { data: list, loading, error: problem?.what, loadedAt });
  }, [list, loading, problem, loadedAt, setPageResource]);

  const reload = useCallback(() => setAttempt((value) => value + 1), []);
  const byId = useMemo(() => new Map(sites.map((site) => [site.account_id, site])), [sites]);
  const siteOf = useCallback((id: string) => byId.get(id), [byId]);
  const domainOf = useCallback((id: string) => byId.get(id)?.domain, [byId]);
  // The websites only this login can open, by name where the list has them. A
  // reseller has every website its customers have, so none is left alone.
  const unownedAfter = useCallback((login: CustomerLogin) => mine ? [] : onlyLoginOf(login.username, list?.items ?? []).filter((id) => !sitesRead || byId.has(id)), [mine, list, sitesRead, byId]);

  const viewAs = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined);
    try { await shell.viewAs(login.username); }
    catch (error) { setProblem(problemFrom(error, `The panel could not open ${login.username}'s view.`)); setBusy(""); }
  };
  const turnOn = async (login: CustomerLogin) => {
    setBusy(login.username); setProblem(undefined); setNotice("");
    try { await api.setDisabled(login.username, false); setNotice(`${login.username} can sign in again.`); reload(); }
    catch (error) { setProblem(problemFrom(error, "Sign-in was not turned on.")); }
    finally { setBusy(""); }
  };
  const create = async (username: string, websites: string[], profile: Profile): Promise<Outcome<CustomerSetupLink>> => {
    try {
      const link = await api.create(username, websites, profile);
      setNotice(""); reload();
      return { ok: true, value: link };
    } catch (error) {
      const next = problemFrom(error, "The login was not made.");
      return { ok: false, problem: next, field: profileFieldFor(next.status, next.technical) ?? customerFieldFor(next.status, next.technical) };
    }
  };
  // The name and contact email the admin keeps for a login; an empty one
  // clears it.
  const saveProfile = async (login: CustomerLogin, profile: Profile): Promise<Outcome<CustomerLogin>> => {
    try {
      const value = await api.setProfile(login.username, profile.name, profile.email);
      setNotice(`Saved the name and email of ${login.username}.`); reload();
      return { ok: true, value };
    } catch (error) {
      const next = problemFrom(error, "The name and email were not saved.");
      return { ok: false, problem: next, field: profileFieldFor(next.status, next.technical) };
    }
  };
  // The logins as they are now, read again just before a create (to see what
  // changed while the form was open) and after an unconfirmed one. The page's
  // list takes the answer too.
  const fresh = async (): Promise<CustomerLogin[] | undefined> => {
    try { const next = await api.list(); setList(next); setLoadedAt(new Date()); return next.items; }
    catch { return undefined; }
  };
  // A new setup link for a login this job has just made, whose first link
  // was lost on the way.
  const relink = async (username: string): Promise<Outcome<CustomerSetupLink>> => {
    try { const link = await api.newLink(username); setNotice(""); reload(); return { ok: true, value: link }; }
    catch (error) { return { ok: false, problem: problemFrom(error, "No setup link was made.") }; }
  };
  const apply = async ({ kind, login }: Change, websites: string[]): Promise<Outcome<CustomerLogin | CustomerSetupLink>> => {
    try {
      let value: CustomerLogin | CustomerSetupLink;
      if (kind === "websites") { const saved = await api.setWebsites(login.username, websites); value = saved; setNotice(`${login.username} now has ${websitesCount(saved.websites.length)}.`); }
      else if (kind === "link") { value = await api.newLink(login.username); setNotice(""); }
      else if (kind === "off") {
        value = await api.setDisabled(login.username, true);
        const { until, certain } = offWords(login, list?.items ?? []);
        setNotice(`${login.username} is signed out and cannot sign in until ${until}. ${certain && `${certain} `}${login.websites.length === 1 ? "Their website is not changed and keeps" : "Their websites are not changed and keep"} running.`);
      } else {
        const unowned = unownedAfter(login).length;
        value = await api.remove(login.username);
        setNotice(`Removed ${login.username}'s login. ${mine ? "Nothing was deleted, and the websites are still yours" : "Nothing on the server was deleted"}${unowned === 0 ? "." : unowned === 1 ? "; 1 website now has no customer." : `; ${unowned} websites now have no customer.`}`, unowned);
      }
      reload();
      return { ok: true, value };
    } catch (error) {
      const what = kind === "websites" ? "The websites were not changed." : kind === "link" ? (login.setup === "done" ? "Sign-in was not reset, and no link was made." : "No new setup link was made.") : kind === "off" ? "Sign-in was not turned off." : "The login was not removed.";
      return { ok: false, problem: problemFrom(error, what) };
    }
  };

  // Lets a customer have customers of its own, and make websites; without a
  // grant that ends. Answers what went wrong, if anything did.
  const saveReseller = async (login: CustomerLogin, grant?: ResellerGrant): Promise<Problem | undefined> => {
    try {
      await setReseller(login.username, grant);
      setNotice(grant ? savedLine(login.username, grant) : endedLine(login.username)); reload();
      return undefined;
    } catch (error) { return problemFrom(error, "The reseller was not changed."); }
  };

  // A website the server changed, as it answered (Suspend or Resume
  // websites), so its row shows the new state before the list is read again.
  const applySite = useCallback((site: Website) => setSites((now) => mergeSites(now, [site])), []);

  const count = !list ? 0 : mine ? list.items.length : loginCount(list);
  const full = list ? count >= list.capacity : false;
  return { api, applySite, count, list, sites, sitesRead, loading, problem, sitesProblem, notice: said, busy, full, siteOf, domainOf, unownedAfter, reload, viewAs, turnOn, create, saveProfile, saveReseller, fresh, relink, apply };
}

// The people a customer added have logins of their own, and count for the
// server; a reseller's number is of customers.
const loginCount = (list: CustomerList) => list.items.reduce((sum, login) => sum + 1 + login.people.length, 0);

// ---- Pieces -----------------------------------------------------------------

// The websites a login may reach, as checkboxes. In the New customer job
// each line also says who the website already opens for (noteOf). none: what
// to say when there is no website to choose, for a reseller's customer.
function WebsitePicker({ sites, selected, onChange, error, noteOf, legend = "Websites", none }: { sites: readonly Website[]; selected: readonly string[]; onChange: (next: string[]) => void; error?: string; noteOf?: (id: string) => string; legend?: string; none?: string }) {
  const id = useId();
  const mine = useMine();
  const { viewer } = useShell();
  if (sites.length === 0 && none) return <div className="text-sm wrap-anywhere text-foreground" data-testid="no-website-to-pick">{none}</div>;
  if (sites.length === 0 && mine && !makesWebsites(viewer.session)) return <div className="text-sm text-foreground">You have no website to give them. Ask your host for one.</div>;
  if (sites.length === 0) return <div className="flex flex-col items-start gap-2 text-sm text-foreground">
    <span>Create the customer's website first, then give this login access to it.</span>
    <Link to="/websites/new" className={cn(buttonVariants({ variant: "outline", size: "sm" }))}><Plus aria-hidden="true" data-icon="inline-start" />New website</Link>
  </div>;
  return <FieldSet className="gap-2" aria-describedby={error ? `${id}-error` : undefined} aria-invalid={error ? true : undefined} data-invalid={error ? true : undefined}>
    <FieldLegend variant="label" className={legend === "Websites" ? undefined : "sr-only"}>{legend}</FieldLegend>
    <div className="grid max-h-64 gap-1 overflow-y-auto rounded-lg border border-border p-2 sm:grid-cols-2">
      {sites.map((site) => <label key={site.account_id} className="flex min-h-9 cursor-pointer items-center gap-2 rounded-lg px-2 py-1 text-sm text-foreground hover:bg-muted pointer-coarse:min-h-11">
        <Checkbox name="websites" value={site.account_id} checked={selected.includes(site.account_id)} data-testid="pick-website" data-domain={site.domain}
          onCheckedChange={(checked) => onChange(checked ? [...selected, site.account_id] : selected.filter((value) => value !== site.account_id))} />
        <span className="flex min-w-0 flex-col">
          <bdi className="wrap-anywhere" translate="no">{site.domain}</bdi>
          {noteOf?.(site.account_id) && <span className="text-xs text-muted-foreground wrap-anywhere" data-testid="pick-website-note">{noteOf(site.account_id)}</span>}
        </span>
      </label>)}
    </div>
    {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
  </FieldSet>;
}

// The New customer job's three steps, named at the top of each view: the
// customer (username, and the name and email the admin keeps) and the
// websites on the form, then the setup link.
const jobSteps = ["Customer", "Websites", "Setup link"] as const;
function JobSteps({ at }: { at: "form" | "link" }) {
  return <ol role="list" aria-label="Steps of New customer" className="m-0 flex list-none flex-wrap gap-x-4 gap-y-1 p-0 text-xs" data-testid="new-customer-steps">
    {jobSteps.map((name, index) => {
      const done = at === "link" && index < 2;
      const now = at === "form" ? index < 2 : index === 2;
      return <li key={name} aria-current={now ? "step" : undefined} className={`flex items-center gap-1.5 ${now ? "font-medium text-foreground" : "text-muted-foreground"}`} data-state={done ? "done" : now ? "now" : "next"}>
        <span className={`flex size-5 items-center justify-center rounded-full border text-[0.6875rem] tabular-nums ${now ? "border-primary bg-primary text-primary-foreground" : done ? "border-success text-success" : "border-border"}`} aria-hidden="true">{done ? <Check className="size-3" /> : index + 1}</span>
        {name}{done && <span className="sr-only"> (done)</span>}
      </li>;
    })}
  </ol>;
}

// A step's heading on the form, with one line on what it is for.
function StepHeading({ n, title, id, children }: { n: number; title: string; id: string; children: ReactNode }) {
  return <div className="flex flex-col gap-0.5">
    <h3 id={id} className="text-sm font-medium text-foreground"><span className="text-muted-foreground tabular-nums">{n}.</span> {title}</h3>
    <div className="text-sm text-muted-foreground">{children}</div>
  </div>;
}

type ProfileErrors = { name?: string; email?: string };

// A field left for its form's own submit button is not checked on the way:
// the submit checks it, and an error shown (or cleared) now would move the
// button between press and release, so the press would do nothing.
const leftForSubmit = (event: FocusEvent<HTMLInputElement>) => {
  const next = event.relatedTarget;
  return next instanceof HTMLButtonElement && next.type === "submit" && next.form === event.currentTarget.form;
};

// The name and contact email the admin keeps for a login: both optional and
// for the admin's records. The customer never sees them, and the panel writes
// to the address only when the admin emails a setup link. Each is checked when it is left and on submit. New customer and
// Edit name and email share them.
function ProfileFields({ id, profile, errors, onChange, onErrors, nameRef, emailRef }: {
  id: string; profile: Profile; errors: ProfileErrors;
  onChange: (next: Profile) => void; onErrors: (next: ProfileErrors) => void;
  nameRef: RefObject<HTMLInputElement | null>; emailRef: RefObject<HTMLInputElement | null>;
}) {
  const mine = useMine();
  return <>
    <Field data-invalid={errors.name ? true : undefined}>
      <FieldLabel htmlFor={`${id}-name`}>Name (optional)</FieldLabel>
      <FieldDescription id={`${id}-name-hint`} className="text-start">The person or business this login is for.</FieldDescription>
      <Input id={`${id}-name`} name="name" ref={nameRef} value={profile.name} autoComplete="off" spellCheck={false} translate="no" dir="auto"
        aria-invalid={errors.name ? true : undefined} aria-describedby={errors.name ? `${id}-name-hint ${id}-name-error` : `${id}-name-hint`}
        onBlur={(event) => { if (!leftForSubmit(event)) onErrors({ ...errors, name: checkName(profile.name) }); }}
        onChange={(event) => { const name = event.target.value; onChange({ ...profile, name }); if (errors.name) onErrors({ ...errors, name: checkName(name) }); }} data-testid="customer-name" />
      {errors.name && <FieldError id={`${id}-name-error`} data-testid="customer-name-error">{errors.name}</FieldError>}
    </Field>
    <Field data-invalid={errors.email ? true : undefined}>
      <FieldLabel htmlFor={`${id}-email`}>Contact email (optional)</FieldLabel>
      <FieldDescription id={`${id}-email-hint`} className="text-start">{mine ? "Kept for your records. Your host can see it; your customer cannot." : "Kept for your records. The panel writes to it only when you email a setup link."}</FieldDescription>
      {/* type="text": an email field would change an address with a non-Latin domain before it is saved. */}
      <Input id={`${id}-email`} name="email" type="text" inputMode="email" ref={emailRef} value={profile.email} autoComplete="off" autoCapitalize="none" spellCheck={false} translate="no"
        aria-invalid={errors.email ? true : undefined} aria-describedby={errors.email ? `${id}-email-hint ${id}-email-error` : `${id}-email-hint`}
        onBlur={(event) => { if (!leftForSubmit(event)) onErrors({ ...errors, email: checkEmail(profile.email) }); }}
        onChange={(event) => { const email = event.target.value; onChange({ ...profile, email }); if (errors.email) onErrors({ ...errors, email: checkEmail(email) }); }} data-testid="customer-email" />
      {errors.email && <FieldError id={`${id}-email-error`} data-testid="customer-email-error">{errors.email}</FieldError>}
    </Field>
  </>;
}

// One copy button's result, for the role="status" region beside it. The
// button stays enabled so a failed copy can be retried; refused() makes the
// text ready for the keyboard and says where it is. The same words twice
// in a row are announced again.
function useCopy() {
  const [message, setMessage] = useState("");
  const [failed, setFailed] = useState(false);
  const last = useRef("");
  const copy = async (text: string, refused: () => string) => {
    let next: string;
    try { await navigator.clipboard.writeText(text); next = copyOutcome(true, ""); setFailed(false); }
    catch { next = refused(); setFailed(true); }
    if (next === last.current) next += " ";
    last.current = next;
    setMessage("");
    requestAnimationFrame(() => setMessage(next));
  };
  return { message, failed, copy };
}

// The link, shown once, inside the dialog that made it, with a ready-to-send
// message around it (setupMessage). Each copy result goes to its own
// role="status" region; if the clipboard is refused, the link (or the
// message, shown for it) is selected for the keyboard. Either leaves the
// panel by copy, or in an email the panel sends when the admin asks
// (EmailSetupLink): the link is never put in a mailto: or any other address,
// since it is a credential until used. job: the last step of New
// customer. emailing: such an email is on its way, so the dialog stays.
function SetupLinkView({ link, onDone, emailing, onEmailing, job = false }: { link: CustomerSetupLink; onDone: () => void; emailing: boolean; onEmailing: (busy: boolean) => void; job?: boolean }) {
  const url = setupLinkURL(link.setup_link, window.location.origin);
  const linkCopy = useCopy();
  const messageCopy = useCopy();
  const message = linkCopy.message;
  const failed = linkCopy.failed;
  const field = useRef<HTMLInputElement>(null);
  const messageBox = useRef<HTMLDetailsElement>(null);
  const messageField = useRef<HTMLTextAreaElement>(null);
  const words = setupLinkWords(link.username, link.setup_expires_at, formatDateTime);
  const text = setupMessage({ username: link.username, name: link.name, link: url });
  const copy = () => linkCopy.copy(url, () => { field.current?.focus(); field.current?.select(); return copyOutcome(false, "The link"); });
  const copyMessage = () => messageCopy.copy(text, () => {
    if (messageBox.current) messageBox.current.open = true;
    messageField.current?.focus(); messageField.current?.select();
    return copyOutcome(false, "The message", "is selected below");
  });
  return <div className="grid gap-4" data-testid="setup-link-panel">
    <DialogHeader>
      {job && <JobSteps at="link" />}
      <DialogTitle className="leading-snug wrap-anywhere">{job ? <>3. Send <bdi translate="no">{link.username}</bdi> their setup link</> : <>Send this link to <bdi translate="no">{link.username}</bdi></>}</DialogTitle>
      <DialogDescription className="text-start" data-testid="setup-link-purpose">{job ? `The login ${link.username} is made. ` : ""}{words.purpose}</DialogDescription>
    </DialogHeader>
    <Field>
      <FieldLabel htmlFor="setup-link-value">Setup link</FieldLabel>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input id="setup-link-value" ref={field} readOnly value={url} className="min-w-0 flex-1 font-mono" translate="no" spellCheck={false} autoComplete="off" onFocus={(event) => event.currentTarget.select()} aria-describedby="setup-link-lifetime" data-testid="setup-link-value" />
        <Button type="button" variant="outline" className="min-w-24" onClick={() => void copy()} data-testid="copy-setup-link">{message.startsWith("Copied") ? <Check aria-hidden="true" data-icon="inline-start" /> : <Copy aria-hidden="true" data-icon="inline-start" />}Copy link</Button>
      </div>
      <FieldDescription id="setup-link-lifetime" className="text-start" data-testid="setup-link-lifetime">{words.lifetime}</FieldDescription>
      <span role="status" className={`min-h-5 text-sm ${failed ? "text-destructive" : "text-muted-foreground"}`}>{message}</span>
    </Field>
    <div className="flex flex-col gap-1 text-sm" data-testid="setup-link-tell">
      <h3 className="text-sm font-medium text-foreground">What to tell <bdi translate="no">{link.username}</bdi></h3>
      <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-muted-foreground">
        {words.tell.map((line) => <li key={line}>{line}</li>)}
      </ul>
      <div className="mt-2 flex flex-col items-start gap-2" data-testid="setup-message">
        <Button type="button" variant="outline" onClick={() => void copyMessage()} aria-describedby="setup-message-about" data-testid="copy-setup-message">{messageCopy.message.startsWith("Copied") ? <Check aria-hidden="true" data-icon="inline-start" /> : <Copy aria-hidden="true" data-icon="inline-start" />}Copy message</Button>
        <span id="setup-message-about" className="text-muted-foreground">A message to send them, with the link, what they need and where they sign in afterwards.</span>
        <span role="status" className={`min-h-5 ${messageCopy.failed ? "text-destructive" : "text-muted-foreground"}`} data-testid="copy-setup-message-status">{messageCopy.message}</span>
        <details ref={messageBox} className="w-full min-w-0" data-testid="setup-message-details">
          <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Show the message</summary>
          <Textarea ref={messageField} readOnly value={text} aria-label={`Message for ${link.username}`} spellCheck={false} autoComplete="off" rows={12} className="mt-2 max-h-72 min-w-0 field-sizing-fixed text-sm [overflow-wrap:anywhere]"
            onFocus={(event) => event.currentTarget.select()} data-testid="setup-message-text" />
        </details>
      </div>
    </div>
    <EmailSetupLink username={link.username} link={link.setup_link} email={link.email} off={link.disabled} onBusy={onEmailing} />
    <PanelTrustNote place="setup-link" admin testId="setup-link-trust" />
    <DialogFooter>
      <Button type="button" autoFocus disabled={emailing} focusableWhenDisabled onClick={onDone} data-testid="hide-setup-link">Done</Button>
    </DialogFooter>
  </div>;
}

type Preset = { website?: string; username?: string };
// A stop on the form: a dead end with what happened, why and the next step.
// made: the login was made but its link was lost, so the next step is
// "Make the link again".
type Stop = { problem: Problem; testId: string; made?: string };

// New customer: the username with the customer's name and contact email
// (both optional), the websites, then (in SetupLinkView) the setup link. The submit button stays enabled; the checks run on submit and
// after a field is left, and focus goes to the first field with a problem.
// Just before the create the logins are read again, so a username taken or
// a website given to someone else meanwhile is said before anything is
// made. With no website free to give, the form offers to make one; New
// website then brings the admin back here with it picked and the username
// kept (preset, from the address).
function NewLoginForm({ route, sites, sitesRead, logins, capacity, preset, create, fresh, relink, onCreated, onCancel, onMakeWebsite, onWebsitesChanged }: {
  // The list the logins come from, for Technical details.
  route: string;
  sites: readonly Website[]; sitesRead: boolean; logins: readonly CustomerLogin[]; capacity: number | undefined; preset: Preset;
  create: (username: string, websites: string[], profile: Profile) => Promise<Outcome<CustomerSetupLink>>;
  fresh: () => Promise<CustomerLogin[] | undefined>;
  relink: (username: string) => Promise<Outcome<CustomerSetupLink>>;
  onCreated: (link: CustomerSetupLink) => void; onCancel: () => void; onMakeWebsite: (username: string) => void; onWebsitesChanged: () => void;
}) {
  const mine = useMine();
  const [username, setUsername] = useState(preset.username ?? "");
  // With one website on the server, it is the one to give; a website named
  // in the address is picked once the list has it.
  const [picked, setPicked] = useState<string[]>(() => preset.website && sites.some((site) => site.account_id === preset.website) ? [preset.website] : sites.length === 1 ? [sites[0].account_id] : []);
  const presetApplied = useRef(Boolean(preset.website && sites.some((site) => site.account_id === preset.website)));
  useEffect(() => {
    if (presetApplied.current || !preset.website || !sites.some((site) => site.account_id === preset.website)) return;
    presetApplied.current = true;
    setPicked((current) => current.includes(preset.website as string) ? current : [...current, preset.website as string]);
  }, [sites, preset.website]);
  const [userError, setUserError] = useState<string>();
  const [profile, setProfile] = useState<Profile>({ name: "", email: "" });
  const [profileErrors, setProfileErrors] = useState<ProfileErrors>({});
  const profileName = useRef<HTMLInputElement>(null);
  const profileEmail = useRef<HTMLInputElement>(null);
  const [sitesError, setSitesError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [stop, setStop] = useState<Stop>();
  // The given-meanwhile warning was shown for these websites: a second press
  // shares them.
  const acknowledged = useRef<string>("");
  const userField = useRef<HTMLInputElement>(null);
  const choices = useMemo(() => websiteChoices(sites, logins), [sites, logins]);
  const ordered = useMemo(() => { const byId = new Map(sites.map((site) => [site.account_id, site])); return choices.map((choice) => byId.get(choice.id)).filter((site): site is Website => Boolean(site)); }, [choices, sites]);
  const noteOf = useCallback((id: string) => { const choice = choices.find((c) => c.id === id); return choice ? choiceNote(choice) : ""; }, [choices]);
  // Once the login is made (its link lost), the job no longer offers to
  // make a website for it: the list now shows this login on its websites.
  // A reseller gives the ones it has, whoever has them already.
  const nothingFree = !mine && sitesRead && noFreeWebsite(choices) && !stop?.made;
  const full = capacity !== undefined && logins.length >= capacity;
  // The rule is in the hint above the field; an error says only what is wrong.
  const checkUser = (value: string, taken = logins.map((login) => login.username)) => !value ? "Enter a username." : checkUsername(value) ? "This username does not fit the rule above." : mine && keptUsername(value) ? keptUsername(value) : taken.includes(value) ? "Another login has this username. Choose another." : undefined;
  const focusUser = () => userField.current?.focus();
  const focusSites = () => document.querySelector<HTMLElement>("[data-testid=pick-website]")?.focus();
  const makeWebsite = () => {
    const problem = checkUser(username);
    setUserError(problem);
    if (problem) { focusUser(); return; }
    onMakeWebsite(username);
  };
  const shownChoices = useRef<WebsiteChoice[]>(choices);
  shownChoices.current = choices;

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const userProblem = checkUser(username);
    const nameProblem = checkName(profile.name);
    const emailProblem = checkEmail(profile.email);
    const sitesProblem = checkWebsites(picked);
    setUserError(userProblem); setProfileErrors({ name: nameProblem, email: emailProblem }); setSitesError(sitesProblem);
    if (userProblem) { focusUser(); return; }
    if (nameProblem) { profileName.current?.focus(); return; }
    if (emailProblem) { profileEmail.current?.focus(); return; }
    if (sitesProblem) { focusSites(); return; }
    setBusy(true); setStop(undefined);
    const shown = shownChoices.current;
    // What changed while the form was open. If the read fails, the server
    // still decides.
    const before = await fresh();
    if (before) {
      const taken = checkUser(username, before.map((login) => login.username));
      if (taken) { setUserError(taken); setBusy(false); focusUser(); return; }
      const meanwhile = givenMeanwhile(picked, shown, before);
      const key = meanwhile.map((item) => item.id).sort().join(",");
      if (meanwhile.length > 0 && acknowledged.current !== key) {
        acknowledged.current = key;
        const words = deadEndWords("given-meanwhile", { username, domains: meanwhile.map((item) => item.domain), customers: [...new Set(meanwhile.flatMap((item) => item.customers))], mine });
        setStop({ problem: { ...words, technical: "GET " + route + ", read again before the create, shows the website on another login; nothing was sent", status: 409 }, testId: "given-meanwhile" });
        setBusy(false);
        return;
      }
    }
    const outcome = await create(username, picked, profileOf(profile.name, profile.email));
    if (outcome.ok) { onCreated(outcome.value); return; }
    const { problem } = outcome;
    const kind = createFailure(problem.status, problem.technical);
    if (kind === "taken") {
      const words = deadEndWords("taken", { username, mine });
      setUserError(`${words.why} ${words.next}`); focusUser();
    } else if (kind === "limit" || kind === "reseller-limit") {
      setStop({ problem: { ...problem, ...deadEndWords(kind, { username, capacity, mine }) }, testId: "create-login-problem" });
    } else if (kind === "website-gone") {
      const words = deadEndWords("website-gone", { username });
      setSitesError(`${words.why} ${words.next}`); onWebsitesChanged(); focusSites();
    } else if (kind === "unconfirmed" && before) {
      const after = await fresh();
      if (after && madeByThisRequest(before, after, username, picked)) {
        setStop({ problem: { ...problem, ...deadEndWords("made-no-link", { username, why: problem.why }) }, testId: "made-no-link", made: username });
      } else setStop({ problem, testId: "create-login-problem" });
    } else if (outcome.field === "name" || outcome.field === "email") {
      const field = outcome.field;
      setProfileErrors((now) => ({ ...now, [field]: problem.why }));
      (field === "name" ? profileName : profileEmail).current?.focus();
    } else if (outcome.field === "websites") setSitesError(problem.why);
    else setStop({ problem, testId: "create-login-problem" });
    setBusy(false);
  };
  const linkAgain = async () => {
    if (!stop?.made) return;
    const made = stop.made;
    const outcome = await relink(made);
    if (outcome.ok) { onCreated(outcome.value); return; }
    // The login is still there: say so with the failure, and keep the button.
    setStop({ problem: { ...outcome.problem, what: `The login ${made} is made, but no setup link was made.` }, testId: "made-no-link", made });
  };

  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid grid-cols-[minmax(0,1fr)] gap-5" aria-labelledby="new-login-title" data-testid="create-login">
    <DialogHeader>
      {!mine && <JobSteps at="form" />}
      <DialogTitle id="new-login-title">New customer</DialogTitle>
      <DialogDescription className="text-start">{mine ? "A login of their own to this panel, for the websites of yours that you choose. You then get a link to send them." : "A login of their own to this panel, for the websites you choose. The customer manages those websites, never the server."}</DialogDescription>
    </DialogHeader>
    {full && <ProblemAlert problem={{ ...deadEndWords(mine ? "reseller-limit" : "limit", { username, capacity, mine }), technical: `GET ${route}: ${logins.length} of at most ${capacity} logins`, status: 409 }} testId="customer-limit" />}
    <section className="grid gap-3" aria-labelledby="step-customer">
      <StepHeading n={1} title="Customer" id="step-customer">What they type to sign in, and for your records who they are.</StepHeading>
      <Field data-invalid={userError ? true : undefined}>
        <FieldLabel htmlFor="login-username">Username</FieldLabel>
        <FieldDescription id="login-username-hint" className="text-start">Lowercase, 3–32 characters, starting with a letter{mine && ", without a dot"}.</FieldDescription>
        <Input id="login-username" name="username" ref={userField} value={username} required autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={32} translate="no"
          aria-invalid={userError ? true : undefined} aria-describedby={userError ? "login-username-hint login-username-error" : "login-username-hint"}
          onBlur={(event) => { if (username && !leftForSubmit(event)) setUserError(checkUser(username)); }}
          onChange={(event) => { const value = event.target.value.toLowerCase(); setUsername(value); if (userError) setUserError(checkUser(value)); }} data-testid="login-username" />
        {userError && <FieldError id="login-username-error" data-testid="login-username-error">{userError}</FieldError>}
      </Field>
      <ProfileFields id="new-customer" profile={profile} errors={profileErrors} onChange={setProfile} onErrors={setProfileErrors} nameRef={profileName} emailRef={profileEmail} />
    </section>
    <section className="grid gap-3" aria-labelledby="step-websites">
      <StepHeading n={2} title="Websites" id="step-websites">The websites this customer may open and manage. They never see the others.</StepHeading>
      {nothingFree && <Alert variant="info" data-testid="no-free-website">
        <Info aria-hidden="true" />
        <AlertTitle>{sites.length === 0 ? "There is no website to give yet" : "Every website already has a customer"}</AlertTitle>
        <AlertDescription className="flex flex-col items-start gap-2">
          <div>{sites.length === 0 ? "Make this customer's website first." : "You can share one of them below, or make this customer a website of their own."} You come back here with it picked and the username kept.</div>
          <Button type="button" variant="outline" size="sm" className="h-auto max-w-full shrink py-1.5 text-start whitespace-normal" onClick={makeWebsite} data-testid="make-website-for-customer"><Plus aria-hidden="true" data-icon="inline-start" />Make a new website for this customer</Button>
        </AlertDescription>
      </Alert>}
      {ordered.length > 0 && <WebsitePicker sites={ordered} selected={picked} noteOf={noteOf} legend="Websites for this customer" onChange={(next) => { setPicked(next); if (sitesError) setSitesError(checkWebsites(next)); }} error={sitesError} />}
      {mine && sitesRead && sites.length === 0 && <WebsitePicker sites={sites} selected={picked} onChange={setPicked} />}
      {sites.length === 0 && sitesError && <FieldError data-testid="no-website-error">{sitesError}</FieldError>}
      {!mine && !nothingFree && sitesRead && !stop?.made && <Button type="button" variant="link" size="sm" className="h-auto w-fit max-w-full shrink justify-start px-0 text-start whitespace-normal" onClick={makeWebsite} data-testid="make-website-for-customer">Or make a new website for this customer</Button>}
    </section>
    {stop && <ProblemAlert problem={stop.problem} testId={stop.testId}>
      {stop.made && <Button type="button" variant="outline" size="sm" onClick={() => void linkAgain()} data-testid="make-link-again"><RefreshCw aria-hidden="true" data-icon="inline-start" />Make the link again</Button>}
    </ProblemAlert>}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>{stop?.made ? "Close" : "Cancel"}</Button>
      <Button type="submit" disabled={busy || sites.length === 0 || full || Boolean(stop?.made)} data-testid="create-login-submit">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Plus aria-hidden="true" data-icon="inline-start" />}{busy ? "Creating…" : "Create login"}
      </Button>
    </DialogFooter>
  </form>;
}

// What a change is called and what it does, said before it is done. A
// login that finished setup gets "Reset sign-in": a new link then replaces
// its password, authenticator app and passkeys. One that has not is only
// sent a new link. logins: for the reseller of a login that is turned off.
function changeWords({ kind, login }: Change, logins: readonly CustomerLogin[]): { title: string; done: string; keep: string; description: string } {
  const reset = login.setup === "done";
  const { until, certain } = offWords(login, logins);
  switch (kind) {
    case "websites": return { title: "Websites for", done: "Save websites", keep: "Cancel", description: "The change applies to the customer's next click." };
    case "link": return reset
      ? { title: "Reset sign-in for", done: "Reset and make link", keep: "Cancel", description: "The customer's password, authenticator app and passkeys stop working and their sessions end. They choose new ones from a setup link, which you send them." }
      : { title: "New setup link for", done: "Make new link", keep: "Cancel", description: "The old link stops working." };
    case "off": return { title: "Turn off sign-in for", done: "Turn off sign-in", keep: "Keep sign-in on", description: `The customer is signed out now and cannot sign in to the panel until ${until}. ${certain || "Their websites are not changed."}` };
    case "remove": return { title: "Remove the login of", done: "Remove login", keep: "Keep the login", description: "The customer is signed out and cannot sign in again." };
  }
}

const inlineLink = "wrap-anywhere text-primary underline underline-offset-4 hover:decoration-2";

// What turning sign-in off, or removing the login, does not do: it does not
// suspend or delete a website. The websites are named with their state, each
// a link to its Settings tab, where Suspend website is.
function WebsitesStay({ kind, info, read, unowned }: { kind: "off" | "remove"; info: LoginWebsites; read: boolean; unowned: readonly string[] }) {
  // Not read: every website the login was given counts as missing.
  const mine = useMine();
  const count = read ? info.sites.length : info.missing;
  const many = count !== 1;
  const none = count === 0;
  return <Alert variant="info" data-testid={`${kind}-websites`}>
    <Info aria-hidden="true" />
    <AlertTitle>{none ? "This login has no websites on this server" : kind === "off" ? `This does not suspend ${many ? "their websites" : "their website"}` : `${many ? "Their websites stay" : "Their website stays"} ${mine ? "with you" : "on the server"}`}</AlertTitle>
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
        ? <div>{mine ? "To take a website offline instead, ask your host." : read ? `To take a website offline instead, open ${many ? "its link above" : "the link above"} and use Suspend website.` : "To take a website offline instead, open it from Websites and use Suspend website on its Settings tab."}</div>
        : !mine && read && info.sites.length > 0 && <div data-testid="remove-unowned">{unownedWords(unowned.length, info.sites.length)}</div>}
    </AlertDescription>}
  </Alert>;
}

// A change to one login: its websites, a new setup link, turning sign-in
// off or removing it. Each names what it does before it does it.
// logins: every login on the page, for what a reseller and its customers have
// to do with the change.
function ChangeForm({ change, logins, sites: listed, info, sitesRead, unowned, apply, onDone, onCancel }: {
  change: Change; logins: readonly CustomerLogin[]; sites: readonly Website[]; info: LoginWebsites; sitesRead: boolean; unowned: readonly string[];
  apply: (change: Change, websites: string[]) => Promise<Outcome<CustomerLogin | CustomerSetupLink>>;
  onDone: (result: CustomerLogin | CustomerSetupLink) => void; onCancel: () => void;
}) {
  const { kind, login, add = "" } = change;
  // A customer of a reseller gets only what the reseller has.
  const reseller = logins.find((other) => other.username === login.under);
  const sites = reseller ? listed.filter((site) => reseller.websites.includes(site.account_id)) : listed;
  const under = customersUnder(login.username, logins);
  const stay = kind === "off" || kind === "link" ? customersStay(kind, login.username, under) : undefined;
  const [picked, setPicked] = useState<string[]>(() => { const now = changeableWebsites(login.websites, sitesRead ? sites : undefined); return add && !now.includes(add) ? [...now, add] : now; });
  const added = sites.find((site) => site.account_id === add)?.domain;
  const [sitesError, setSitesError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (kind === "websites") { const error = checkWebsites(picked); setSitesError(error); if (error) return; }
    setBusy(true); setProblem(undefined);
    const outcome = await apply(change, kind === "websites" ? websitesToSend(picked, login.websites, sitesRead ? listed : undefined, maxWebsites) : picked);
    if (outcome.ok) { onDone(outcome.value); return; }
    setProblem(outcome.problem); setBusy(false);
  };
  const words = changeWords(change, logins);
  const destructive = kind === "remove" || kind === "off";
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid={`${kind}-form`}>
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{words.title} <bdi translate="no">{login.username}</bdi>{kind === "websites" ? "" : "?"}</DialogTitle>
      <DialogDescription className="text-start wrap-anywhere">{added && <span data-testid="website-picked"><bdi translate="no">{added}</bdi> is picked below. Nothing is saved yet. </span>}{words.description}</DialogDescription>
    </DialogHeader>
    {kind === "websites" && reseller && sites.length > 0 && <div className="text-sm wrap-anywhere text-muted-foreground" data-testid="only-resellers-websites">{onlyResellersWebsites(login.username, reseller.username)}</div>}
    {kind === "websites" && <WebsitePicker sites={sites} selected={picked} none={reseller && sitesRead ? resellerFirst(login.username, reseller.username) : undefined} noteOf={under.length > 0 ? (id) => withCustomer(id, login.username, logins) : undefined} onChange={(next) => { setPicked(next); if (sitesError) setSitesError(checkWebsites(next)); }} error={sitesError} />}
    {kind !== "websites" && login.people.length > 0 && <div className="text-sm wrap-anywhere text-foreground" data-testid="change-people">{peopleLine(kind, login.people)}</div>}
    {stay && <Alert variant="info" data-testid="customers-stay">
      <Store aria-hidden="true" />
      <AlertTitle className="wrap-anywhere">{stay.title}</AlertTitle>
      <AlertDescription className="wrap-anywhere">{stay.text}</AlertDescription>
    </Alert>}
    {(kind === "off" || kind === "remove") && <WebsitesStay kind={kind} info={info} read={sitesRead} unowned={unowned} />}
    {problem && <ProblemAlert problem={problem} testId={`${kind}-problem`} />}
    <DialogFooter>
      <Button type="button" variant="outline" autoFocus={kind !== "websites"} disabled={busy} onClick={onCancel}>{words.keep}</Button>
      <Button type="submit" variant={destructive ? "destructive" : "default"} disabled={busy || (kind === "websites" && sites.length === 0)} data-testid={`confirm-${kind}`}>
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : kind === "remove" ? <Trash2 aria-hidden="true" data-icon="inline-start" /> : kind === "off" ? <Power aria-hidden="true" data-icon="inline-start" /> : kind === "link" ? <Link2 aria-hidden="true" data-icon="inline-start" /> : <Check aria-hidden="true" data-icon="inline-start" />}
        {busy ? "Saving…" : words.done}
      </Button>
    </DialogFooter>
  </form>;
}

// Edit name and email: the admin's record of who a login is for. Both are
// sent; an empty one clears it. A value the server refuses is marked at its
// field; any other refusal says what happened, why and what to do next, with
// the server's code under Technical details.
function ProfileForm({ login, save, onDone, onCancel }: {
  login: CustomerLogin; save: (login: CustomerLogin, profile: Profile) => Promise<Outcome<CustomerLogin>>;
  onDone: () => void; onCancel: () => void;
}) {
  const mine = useMine();
  const [profile, setProfile] = useState<Profile>({ name: login.name, email: login.email });
  const [errors, setErrors] = useState<ProfileErrors>({});
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const nameRef = useRef<HTMLInputElement>(null);
  const emailRef = useRef<HTMLInputElement>(null);
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const checked = { name: checkName(profile.name), email: checkEmail(profile.email) };
    setErrors(checked);
    if (checked.name) { nameRef.current?.focus(); return; }
    if (checked.email) { emailRef.current?.focus(); return; }
    setBusy(true); setProblem(undefined);
    const outcome = await save(login, profileOf(profile.name, profile.email));
    if (outcome.ok) { onDone(); return; }
    setBusy(false);
    const { field, problem: refused } = outcome;
    if (field === "name" || field === "email") {
      setErrors((now) => ({ ...now, [field]: refused.why }));
      (field === "name" ? nameRef : emailRef).current?.focus();
      return;
    }
    setProblem(refused);
  };
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid="profile-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Name and email for <bdi translate="no">{login.username}</bdi></DialogTitle>
      <DialogDescription className="text-start">For your records: who this login is for and how to reach them. {mine ? "Your host can see them; the customer cannot." : "The customer does not see them."} An empty field clears it.</DialogDescription>
    </DialogHeader>
    <ProfileFields id="edit-customer" profile={profile} errors={errors} onChange={setProfile} onErrors={setErrors} nameRef={nameRef} emailRef={emailRef} />
    {problem && <ProblemAlert problem={problem} testId="profile-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy} data-testid="confirm-profile">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Check aria-hidden="true" data-icon="inline-start" />}
        {busy ? "Saving…" : "Save name and email"}
      </Button>
    </DialogFooter>
  </form>;
}

// The row's rarer actions, in a Base UI menu. The design system has no menu
// component yet, so this one lives here, built from the same tokens as a
// dialog (overlay surface, border, 8px corners).
const menuItemBase = "flex min-h-9 cursor-default items-center gap-2 rounded-lg px-3 text-sm outline-none select-none data-highlighted:bg-muted pointer-coarse:min-h-11 [&_svg]:size-4 [&_svg]:shrink-0";
const menuItem = `${menuItemBase} text-foreground`;
function RowMenu({ login, disabled, onChange, onProfile, onPeople, onReseller, onTurnOn, jobs, onJob, onClose }: { login: CustomerLogin; disabled: boolean; onChange: (change: Change) => void; onProfile?: () => void; onPeople?: () => void; onReseller?: () => void; onTurnOn: () => void; jobs?: { suspend: number; resume: number }; onJob: (job: Job) => void; onClose?: () => void }) {
  return <Menu.Root>
    <Menu.Trigger render={<Button variant="outline" size="icon-sm" disabled={disabled} data-testid="login-actions" />}>
      <Ellipsis aria-hidden="true" /><span className="sr-only">More actions for {login.username}</span>
    </Menu.Trigger>
    <Menu.Portal>
      <Menu.Positioner align="end" sideOffset={4} className="z-50 outline-none">
        <Menu.Popup className="min-w-48 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none">
          <Menu.Item className={menuItem} onClick={() => onChange({ kind: "websites", login })} data-testid="change-websites"><Globe aria-hidden="true" />Change websites</Menu.Item>
          {onProfile && <Menu.Item className={menuItem} onClick={onProfile} data-testid="edit-profile"><UserPen aria-hidden="true" />Edit name and email</Menu.Item>}
          {onPeople && <Menu.Item className={menuItem} onClick={onPeople} data-testid="open-people"><UsersRound aria-hidden="true" />People who sign in</Menu.Item>}
          {onReseller && <Menu.Item className={menuItem} onClick={onReseller} data-testid="open-reseller"><Store aria-hidden="true" />{resellerMenuLabel(login)}</Menu.Item>}
          {jobs && jobs.suspend > 0 && <Menu.Item className={menuItem} onClick={() => onJob("suspend")} data-testid="suspend-websites"><Pause aria-hidden="true" />{menuLabel("suspend", jobs.suspend)}</Menu.Item>}
          {jobs && jobs.resume > 0 && <Menu.Item className={menuItem} onClick={() => onJob("resume")} data-testid="resume-websites"><Play aria-hidden="true" />{menuLabel("resume", jobs.resume)}</Menu.Item>}
          <Menu.Item className={menuItem} onClick={() => onChange({ kind: "link", login })} data-testid="new-link"><Link2 aria-hidden="true" />{login.setup === "done" ? "Reset sign-in" : "New setup link"}</Menu.Item>
          {login.disabled
            ? <Menu.Item className={menuItem} onClick={onTurnOn} data-testid="turn-on"><Power aria-hidden="true" />Turn on sign-in</Menu.Item>
            : <Menu.Item className={menuItem} onClick={() => onChange({ kind: "off", login })} data-testid="turn-off"><Power aria-hidden="true" />Turn off sign-in</Menu.Item>}
          {onClose && <Menu.Item className={`${menuItemBase} text-destructive`} onClick={onClose} data-testid="close-customer"><LogOut aria-hidden="true" />{closeMenuLabel}</Menu.Item>}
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
function LoginSites({ login, info, read }: { login: CustomerLogin; info: LoginWebsites; read: boolean | "reading" }) {
  const mine = useMine();
  const link = "wrap-anywhere text-primary underline-offset-4 hover:underline";
  const first = info.sites.slice(0, 2);
  const more = info.sites.length - first.length;
  return <span className="flex flex-col gap-1">
    {first.length > 0 && <span>
      {first.map((site, index) => <span key={site.id}>{index > 0 && ", "}<Link to="/websites/sites/$accountId" params={{ accountId: site.id }} className={link}><bdi translate="no">{site.domain}</bdi></Link></span>)}
      {more > 0 && mine && ` and ${more} more`}
      {more > 0 && !mine && <> and <Link to="/websites" search={{ q: login.username }} className={link} data-testid="login-more-websites">{more} more<span className="sr-only"> websites of {login.username}</span></Link></>}
    </span>}
    <span className="text-xs text-muted-foreground tabular-nums" data-testid="login-websites-count">{websitesSummary(info, read)}</span>
  </span>;
}

// One row per login: the username with the name and contact email the admin
// keeps for it, websites, the disk they use, sign-in, then the actions. A table while the container has room for its columns; narrower
// (a phone) each row stacks into a short card, where the disk line names
// itself because the column heading is gone. In a card the sign-in state sits
// beside the name and moves under it when the two do not fit on one line. A
// name is never split unless it is longer than its column can spare.
function LoginTable({ rows, sitesRead, busy, readOnly, onViewAs, onTurnOn, onChange, onProfile, onPeople, onReseller, jobsOf, onJob, onClose }: {
  // reseller: what the row says of a reseller, or of a customer of one.
  rows: readonly { login: CustomerLogin; info: LoginWebsites; reseller: string }[]; sitesRead: boolean | "reading"; busy: string;
  // An admin viewing the panel as a reseller: the rows, and no way to change them.
  readOnly: boolean;
  // View the panel as the customer, for an admin's own session.
  onViewAs?: (login: CustomerLogin) => void; onTurnOn: (login: CustomerLogin) => void; onChange: (change: Change) => void;
  // Edit name and email, for an admin's own session.
  onProfile?: (login: CustomerLogin) => void;
  // Who else signs in for the customer, for an admin's own session.
  onPeople?: (login: CustomerLogin) => void;
  // Make a reseller, or change its limit, for an admin's own session.
  onReseller?: (login: CustomerLogin) => void;
  // Suspend or Resume websites, for an admin's own session once the websites were read.
  jobsOf?: (login: CustomerLogin) => { suspend: number; resume: number }; onJob: (job: Job, login: CustomerLogin) => void;
  // Close customer, for an admin's own session once the websites were read.
  onClose?: (login: CustomerLogin) => void;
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
        {rows.map(({ login, info, reseller }) => {
          const state = loginState(login);
          const disk = loginDisk(info, sitesRead, formatBytes);
          return <tr key={login.username} className="border-b border-border last:border-0 @max-3xl:flex @max-3xl:flex-wrap @max-3xl:items-center @max-3xl:gap-x-3 @max-3xl:gap-y-1 @max-3xl:rounded-lg @max-3xl:border @max-3xl:p-3 @max-3xl:last:border" data-testid="login-row" data-username={login.username}>
            <th scope="row" className="px-3 py-2 text-start font-medium @max-3xl:order-1 @max-3xl:min-w-0 @max-3xl:grow @max-3xl:p-0">
              <span className="flex max-w-64 min-w-0 items-start gap-2 @max-3xl:max-w-none">
                <UserRound className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
                <span className="flex min-w-0 flex-col">
                  <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
                    <bdi className="min-w-0 break-words text-foreground" translate="no" data-testid="login-name">{login.username}</bdi>
                    {login.name && <bdi className="min-w-0 font-normal wrap-anywhere text-foreground" translate="no" data-testid="login-person">{login.name}</bdi>}
                  </span>
                  {login.email && <bdi className="min-w-0 text-xs font-normal wrap-anywhere text-muted-foreground" translate="no" data-testid="login-email">{login.email}</bdi>}
                  {login.people.length > 0 && <span className="text-xs font-normal text-muted-foreground" data-testid="login-people-count">{peopleCount(login.people.length)}</span>}
                  {reseller && <span className="text-xs font-normal wrap-anywhere text-muted-foreground" data-testid="login-reseller">{reseller}</span>}
                </span>
              </span>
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
                {onViewAs && <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => onViewAs(login)} data-testid="view-as">
                  {busy === login.username ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}View as customer<span className="sr-only"> {login.username}</span>
                </Button>}
                {!readOnly && <RowMenu login={login} disabled={Boolean(busy)} onChange={onChange} onProfile={onProfile ? () => onProfile(login) : undefined} onPeople={onPeople ? () => onPeople(login) : undefined} onReseller={onReseller && !login.under ? () => onReseller(login) : undefined} onTurnOn={() => onTurnOn(login)} jobs={jobsOf?.(login)} onJob={(job) => onJob(job, login)} onClose={onClose ? () => onClose(login) : undefined} />}
              </span>
            </td>
          </tr>;
        })}
      </tbody>
    </table>
  </div>;
}

// ---- The screen -------------------------------------------------------------

type DialogState = { view: "new"; preset: Preset } | { view: "change"; change: Change } | { view: "profile"; login: CustomerLogin } | { view: "reseller"; login: CustomerLogin } | { view: "reseller-stays"; login: CustomerLogin } | { view: "link"; link: CustomerSetupLink; job: boolean } | { view: "give"; website: string; domain: string; customers: readonly CustomerLogin[] };

// The route that makes a customer login; the job is offered only to a viewer
// who may use it.
const createRoute = "POST /api/v1/session/customers";
// The route that keeps a login's name and contact email: admins only.
const profileRoute = "POST /api/v1/session/customers/{username}/profile";

// The route that adds a person to a customer: admins only.
const peopleRoute = "POST /api/v1/session/customers/{username}/people";
// The route that makes a customer a reseller: admins only.
const resellerRoute = "POST /api/v1/session/customers/{username}/reseller";

// mine: a reseller's own customers, not everyone the server hosts.
export function Customers({ mine }: { mine: boolean }) {
  const model = useCustomers(mine);
  const { list, sites, sitesRead, loading, problem, sitesProblem, notice, busy, full } = model;
  // The search is kept in the address (?q=), so the Websites list can link
  // to one customer here and a reload keeps what was typed.
  const [query, setQuery] = useAddressFilter(searchFromAddress, (text: string) => ({ q: text.trim() ? text : undefined }));
  const searching = query.trim() !== "";
  const found = useMemo(() => list ? filterCustomers(list.items, query, model.domainOf) : [], [list, query, model.domainOf]);
  const rows = useMemo(() => found.map((login) => ({ login, info: loginWebsites(login.websites, model.siteOf), reseller: mine ? "" : resellerLine(login, list?.items ?? []) })), [found, model.siteOf, mine, list]);
  const [dialog, setDialog] = useState<DialogState>();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [round, setRound] = useState(0);
  const listHeading = useRef<HTMLHeadingElement>(null);
  const open = (next: DialogState) => { setDialog(next); setRound((value) => value + 1); setDialogOpen(true); };
  const [emailing, setEmailing] = useState(false);
  const close = () => setDialogOpen(false);
  // Also when the dialog was closed while the answer was on its way: the link
  // is in that answer only.
  const showLink = (link: CustomerSetupLink, job = false) => open({ view: "link", link, job });
  const { viewer } = useShell();
  // An admin who views the panel as a reseller reads its customers; the
  // server refuses a change until the admin is back in its own view.
  const readOnly = mine && Boolean(viewer.session?.view_as);
  const canCreate = mine ? !readOnly : viewer.can(createRoute);
  const canProfile = mine ? !readOnly : viewer.can(profileRoute);
  const canReseller = !viewer.restricted && viewer.can(resellerRoute);
  // Who else signs in for a customer. The dialog reads the login from the
  // list, so a change shows in it as soon as the list was read again.
  const canPeople = !viewer.restricted && viewer.can(peopleRoute);
  const [peopleOf, setPeopleOf] = useState("");
  const [peopleOpen, setPeopleOpen] = useState(false);
  const peopleButton = () => document.querySelector<HTMLElement>(`[data-testid="login-row"][data-username="${CSS.escape(peopleOf)}"] [data-testid="login-actions"]`);
  // Suspend or resume all of one customer's websites: an admin's own
  // session only, and only once the websites were read.
  const canJob = canChangeCustomerWebsites(viewer) && sitesRead;
  const [websitesJob, setWebsitesJob] = useState<CustomerWebsitesJob>();
  const [websitesOpen, setWebsitesOpen] = useState(false);
  const [jobOutcome, setJobOutcome] = useState<JobOutcome>();
  const logins = list?.items;
  const jobsOf = useCallback((login: CustomerLogin) => jobsFor(login.username, logins ?? [], model.siteOf), [logins, model.siteOf]);
  const openJob = (job: Job, login: CustomerLogin) => { setJobOutcome(undefined); setWebsitesJob({ job, login }); setWebsitesOpen(true); };
  // Close customer: an admin's own session only, once the websites were read.
  const canClose = canCloseCustomer(viewer) && sitesRead;
  const [closing, setClosing] = useState<CustomerLogin>();
  const [closeOpen, setCloseOpen] = useState(false);
  const [closeNotice, setCloseNotice] = useState<CloseNotice>();
  const underOf = (login: CustomerLogin) => customersUnder(login.username, logins ?? []);
  // A reseller stays while it has customers: closing one would delete its
  // websites and only then be refused, so neither is started.
  const change = (asked: Change) => open(asked.kind === "remove" && underOf(asked.login).length > 0 ? { view: "reseller-stays", login: asked.login } : { view: "change", change: asked });
  const openClose = (login: CustomerLogin) => { if (underOf(login).length > 0) { open({ view: "reseller-stays", login }); return; } setCloseNotice(undefined); setJobOutcome(undefined); setClosing(login); setCloseOpen(true); };
  const closeButton = useCallback(() => closing ? document.querySelector<HTMLElement>(`[data-testid="login-row"][data-username="${CSS.escape(closing.username)}"] [data-testid="login-actions"]`) ?? listHeading.current : null, [closing]);
  // Focus goes back to the row's menu button the job was opened from.
  const rowButton = () => websitesJob ? document.querySelector<HTMLElement>(`[data-testid="login-row"][data-username="${CSS.escape(websitesJob.login.username)}"] [data-testid="login-actions"]`) : null;
  const navigate = useNavigate();
  // /customers?new=1&website=<id>&username=<name> opens the job, from New
  // website or its ready page. The values leave the address once the job is
  // open, so a reload or Back does not open it again; a value that is not a
  // valid website id or username was already left out.
  const search = useRouterState({ select: (s) => s.location.search as Record<string, unknown> });
  const asked = newCustomerFromAddress(search);
  const askedKey = asked.open ? JSON.stringify(asked) : "";
  useEffect(() => {
    if (!askedKey) return;
    const preset = JSON.parse(askedKey) as Preset & { open: boolean };
    if (canCreate) open({ view: "new", preset: { website: preset.website, username: preset.username } });
    void navigate({ to: "/customers", search: (prev: Record<string, unknown>) => withoutNewCustomer(prev), replace: true, resetScroll: false });
    // open is a fresh function each render; the address alone decides.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [askedKey, canCreate, navigate]);
  // /customers?give=<id>: a reseller gives a website it has just made. With
  // one customer that does not have it, the next step opens at once; with none
  // it is New customer.
  const give = mine ? giveFromAddress(search) : undefined;
  const giveReady = Boolean(give && list && sitesRead);
  useEffect(() => {
    if (!give || !giveReady || !list) return;
    const domain = model.domainOf(give);
    const without = list.items.filter((login) => !login.websites.includes(give));
    if (domain && !readOnly) {
      if (without.length > 1) open({ view: "give", website: give, domain, customers: without });
      else if (without.length === 1) open({ view: "change", change: { kind: "websites", login: without[0], add: give } });
      else if (!full) open({ view: "new", preset: { website: give } });
    }
    void navigate({ to: "/customers", search: (prev: Record<string, unknown>) => withoutGive(prev), replace: true, resetScroll: false });
    // As above: the address alone decides, once the lists are there.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [give, giveReady, navigate]);
  // "Make a new website for this customer": New website, which carries the
  // username through its setup and back to this job.
  const makeWebsite = (username: string) => {
    close();
    void navigate({ to: "/websites/new", search: { customer: username } });
  };

  const newButton = canCreate && <Button onClick={() => open({ view: "new", preset: {} })} disabled={full} data-testid="new-login"><Plus aria-hidden="true" data-icon="inline-start" />New customer</Button>;
  // The setup link shows once; leaving while it is on screen loses it.
  useLeaveGuard(dialogOpen && dialog?.view === "link", "Leave this page? The setup link is shown only once.");
  return <Mine value={mine}><div className="flex w-full max-w-5xl flex-col gap-4" data-testid="customers">
    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="logins-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-baseline gap-3">
          <h2 id="logins-heading" ref={listHeading} tabIndex={-1} className="outline-none">{mine ? "Your customers" : "Customer logins"}</h2>
          {list && <span className="text-sm text-muted-foreground tabular-nums" data-testid="logins-count">{model.count} of at most {list.capacity}</span>}
        </div>
        {newButton}
      </div>
      {readOnly && <Alert variant="info" data-testid="customers-read-only"><Eye aria-hidden="true" /><AlertTitle>You can read this list, not change it</AlertTitle><AlertDescription>You are viewing the panel as this reseller. Go back to your own view: Customers there has the same logins, and you can change them.</AlertDescription></Alert>}
      {full && !readOnly && <Alert variant="info" data-testid="customers-full"><Users aria-hidden="true" />{mine
        ? <><AlertTitle>You have as many customers as your login may have</AlertTitle><AlertDescription>Ask your host for more, or remove a customer who no longer needs to sign in.</AlertDescription></>
        : <AlertTitle>This panel keeps at most {list?.capacity} logins. Remove an unused one to add another.</AlertTitle>}</Alert>}
      {jobOutcome && <JobNotice outcome={jobOutcome} />}
      {closeNotice && <CloseNoticeAlert notice={closeNotice} />}
      {notice && <Alert variant="success" role="status" data-testid="customers-notice">
        <CircleCheck aria-hidden="true" />
        <AlertTitle className="wrap-anywhere">{notice.text}</AlertTitle>
        {notice.unowned > 0 && <AlertDescription><Link to="/websites" search={{ customer: "none" }} className={inlineLink} data-testid="show-no-customer">Show websites with no customer</Link></AlertDescription>}
      </Alert>}
      {sitesProblem && <ProblemAlert problem={sitesProblem} onRetry={model.reload} retrying={model.loading} testId="customer-sites-problem" />}
      {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} The list below is from the last successful read.` } : problem} onRetry={model.reload} retrying={model.loading} testId="customers-problem" />}
      {list && (list.items.length >= searchFromRows || searching) && <div className="flex flex-wrap items-center gap-2" role="search" aria-label="Find a customer login" data-testid="logins-filter">
        <div className="relative min-w-0 grow basis-64">
          <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
          <Input type="search" name="login-search" autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={100} className="ps-9" aria-label="Search customer logins by name, email, username or website" placeholder="Name, email, username or website…"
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
              <EmptyTitle>{mine ? "No customers yet" : "No customer logins yet"}</EmptyTitle>
              <EmptyDescription>{mine ? "Give each of your customers a login of their own. They see only the websites you choose for them, and none of your others." : "A customer signs in with their own login and sees only their websites."}</EmptyDescription>
            </EmptyHeader>
          </Empty>
          : rows.length === 0
            ? <Empty className="border border-dashed border-border py-8" data-testid="logins-no-match">
              <EmptyHeader>
                <EmptyMedia variant="icon"><SearchX aria-hidden="true" /></EmptyMedia>
                <EmptyTitle>No customer login matches</EmptyTitle>
                <EmptyDescription className="wrap-anywhere">None of your {list.items.length === 1 ? "1 login" : `${list.items.length} logins`} has &quot;{query.trim()}&quot; in its username, name or email, or in the domain of one of its websites.</EmptyDescription>
              </EmptyHeader>
              <EmptyContent><Button type="button" variant="outline" onClick={() => setQuery("")} data-testid="logins-clear-empty">Clear search</Button></EmptyContent>
            </Empty>
            : <LoginTable rows={rows} sitesRead={sitesRead || (sitesProblem ? false : "reading")} busy={busy} readOnly={readOnly} onViewAs={mine ? undefined : (login) => void model.viewAs(login)} onTurnOn={(login) => void model.turnOn(login)} onChange={change} onReseller={canReseller ? (login) => open({ view: "reseller", login }) : undefined}
              onProfile={canProfile ? (login) => open({ view: "profile", login }) : undefined} onPeople={canPeople ? (login) => { setPeopleOf(login.username); setPeopleOpen(true); } : undefined} jobsOf={canJob ? jobsOf : undefined} onJob={openJob} onClose={canClose ? openClose : undefined} />}
    </section>
    {/* The link view keeps the dialog open against a stray click outside, and
        a reseller's against Escape too. */}
    <Dialog open={dialogOpen} disablePointerDismissal={dialog?.view === "link"} onOpenChange={(next) => { if (!next && !emailing && !(mine && dialog?.view === "link")) close(); }} onOpenChangeComplete={(next) => { if (!next) setDialog(undefined); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="customer-dialog" finalFocus={() => dialog?.view === "link" ? listHeading.current ?? true : true}>
        {dialog?.view === "new" && <NewLoginForm key={round} route={model.api.base} sites={sites} sitesRead={sitesRead} logins={list?.items ?? []} capacity={list?.capacity} preset={dialog.preset}
          create={model.create} fresh={model.fresh} relink={model.relink} onCreated={(link) => showLink(link, true)} onCancel={close} onMakeWebsite={makeWebsite} onWebsitesChanged={model.reload} />}
        {dialog?.view === "change" && <ChangeForm key={round} change={dialog.change} logins={logins ?? []} sites={sites} apply={model.apply} onCancel={close}
          info={loginWebsites(dialog.change.login.websites, model.siteOf)} sitesRead={sitesRead} unowned={model.unownedAfter(dialog.change.login)}
          onDone={(result) => { if ("setup_link" in result) showLink(result); else close(); }} />}
        {dialog?.view === "give" && <GiveWebsite key={round} domain={dialog.domain} customers={dialog.customers} onCancel={close}
          onPick={(login) => open({ view: "change", change: { kind: "websites", login, add: dialog.website } })} onNew={full ? undefined : () => open({ view: "new", preset: { website: dialog.website } })} />}
        {dialog?.view === "profile" && <ProfileForm key={round} login={dialog.login} save={model.saveProfile} onDone={close} onCancel={close} />}
        {dialog?.view === "reseller" && list && <ResellerForm key={round} login={dialog.login} under={underOf(dialog.login)} capacity={list.capacity} save={model.saveReseller} onDone={close} onCancel={close} />}
        {dialog?.view === "reseller-stays" && <ResellerStays username={dialog.login.username} under={underOf(dialog.login)} onShow={() => { setQuery(`under ${dialog.login.username}`); close(); }} onClose={close} />}
        {dialog?.view === "link" && mine && <SetupLinkOnce key={round} id="customer" link={dialog.link} admin={false} send={dialog.link.disabled ? <LinkOpensNothing /> : undefined} onDone={close} />}
        {dialog?.view === "link" && !mine && <SetupLinkView key={round} link={dialog.link} job={dialog.job} onDone={close} emailing={emailing} onEmailing={setEmailing} />}
      </DialogContent>
    </Dialog>
    {canPeople && viewer.session && <CustomerPeopleDialog customer={logins?.find((login) => login.username === peopleOf)} csrf={viewer.session.csrf_token} open={peopleOpen} onOpenChange={setPeopleOpen} onChanged={model.reload} returnFocus={peopleButton} />}
    {canJob && <CustomerWebsitesDialog asked={websitesJob} open={websitesOpen} logins={logins ?? []} siteOf={model.siteOf}
      onOpenChange={(next) => { setWebsitesOpen(next); if (!next && jobOutcome) model.reload(); }} onChanged={model.applySite} onFinished={setJobOutcome} returnFocus={rowButton} />}
    {canClose && <CloseCustomerDialog login={closing} open={closeOpen} logins={logins ?? []} siteOf={model.siteOf}
      onOpenChange={(next) => { setCloseOpen(next); if (!next && closeNotice) model.reload(); }} onFinished={setCloseNotice} returnFocus={closeButton} />}
  </div></Mine>;
}
