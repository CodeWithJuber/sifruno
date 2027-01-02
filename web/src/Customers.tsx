import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { Info, LoaderCircle, Plus, RefreshCw, Search } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { PageActions } from "@/components/page-actions";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { formatBytes, formatDateTime } from "@/lib/format";
import { peopleCount } from "@/lib/customer-people";
import { checkEmail, checkName, checkUsername, checkWebsites, keptUsername, loginState, profileOf } from "@/lib/customers-api";
import { choiceNote, createFailure, deadEndWords, givenMeanwhile, madeByThisRequest, newCustomerFromAddress, noFreeWebsite, websiteChoices, withoutNewCustomer } from "@/lib/new-customer";
import type { WebsiteChoice } from "@/lib/new-customer";
import type { CustomerLogin, CustomerSetupLink } from "@/lib/customers-api";
import { loginDisk, loginWebsites, searchFromAddress, websitesCount, websitesSummary } from "@/lib/people";
import type { LoginWebsites } from "@/lib/people";
import { resellerLine } from "@/lib/resellers";
import { searchFromRows } from "@/lib/website-view";
import type { Website } from "@/lib/websites-api";
import { filterCustomers } from "@/shell/palette";
import { useAddressFilter } from "@/WebsitesPage";
import type { Job } from "@/lib/customer-websites";
import { GiveWebsite } from "@/customers/GiveWebsite";
import { giveFromAddress, withoutGive } from "@/lib/reseller-websites";
import { Mine, useMine, panel, nearFull } from "@/customers/common";
import type { Change, Profile, Outcome } from "@/customers/common";
import { useLoginActions } from "@/customers/actions";
import type { Preset } from "@/customers/actions";
import { useCustomers } from "@/customers/model";
import { leftForSubmit, ProfileFields, WebsitePicker } from "@/customers/forms";
import type { ProfileErrors } from "@/customers/forms";
import { LoginMenu, tones } from "@/customers/LoginMenu";

// Customers: the list of Customer logins, one row each: the username with
// the name the admin keeps for it (or the email, when there is no name), its
// websites, the disk they use, and a sign-in state only when it is not the
// usual one. View as customer stays on the row; every other change is in the
// row's menu. A new login is made in a dialog, which then shows its one-time
// setup link, so the link stays where the admin is looking. The link lives
// only in that dialog's state. Coloured text uses div or span, as on the
// other new screens.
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
//
// What the list and one customer's page (customers/CustomerPage.tsx) share is
// under customers/: the reads and changes (model.ts), the dialogs
// (actions.tsx, forms.tsx) and the menu (LoginMenu.tsx).

// A stop on the form: a dead end with what happened, why and the next step.
// made: the login was made but its link was lost, so the next step is
// "Make the link again".
type Stop = { problem: Problem; testId: string; made?: string };

// New customer: the username with the customer's name and contact email
// (both optional) and the websites in one form, then (in SetupLinkView) the
// setup link. The submit button stays enabled; the checks run on submit and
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
  // Said only of a website that already opens for someone.
  const noteOf = useCallback((id: string) => { const choice = choices.find((c) => c.id === id); return choice && choice.customers.length > 0 ? choiceNote(choice) : ""; }, [choices]);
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

  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid grid-cols-[minmax(0,1fr)] gap-4" aria-labelledby="new-login-title" data-testid="create-login">
    <DialogHeader>
      <DialogTitle id="new-login-title">New customer</DialogTitle>
      <DialogDescription className="text-start">{mine ? "They get a sign-in of their own for the websites of yours that you choose." : "They get a sign-in of their own for the websites you choose."}</DialogDescription>
    </DialogHeader>
    {full && <ProblemAlert problem={{ ...deadEndWords(mine ? "reseller-limit" : "limit", { username, capacity, mine }), technical: `GET ${route}: ${logins.length} of at most ${capacity} logins`, status: 409 }} testId="customer-limit" />}
    <Field data-invalid={userError ? true : undefined}>
      <FieldLabel htmlFor="login-username">Username</FieldLabel>
      <Input id="login-username" name="username" ref={userField} value={username} required autoComplete="off" autoCapitalize="none" spellCheck={false} maxLength={32} translate="no"
        aria-invalid={userError ? true : undefined} aria-describedby={userError ? "login-username-hint login-username-error" : "login-username-hint"}
        onBlur={(event) => { if (username && !leftForSubmit(event)) setUserError(checkUser(username)); }}
        onChange={(event) => { const value = event.target.value.toLowerCase(); setUsername(value); if (userError) setUserError(checkUser(value)); }} data-testid="login-username" />
      <FieldDescription id="login-username-hint" className="text-start">What they type to sign in. 3 to 32 lowercase letters, digits, {mine ? "dashes or underscores" : "dots, dashes or underscores"}, starting with a letter.</FieldDescription>
      {userError && <FieldError id="login-username-error" data-testid="login-username-error">{userError}</FieldError>}
    </Field>
    <ProfileFields id="new-customer" mine={mine} profile={profile} errors={profileErrors} onChange={setProfile} onErrors={setProfileErrors} nameRef={profileName} emailRef={profileEmail} />
    {nothingFree && <Alert variant="info" data-testid="no-free-website">
      <Info aria-hidden="true" />
      <AlertTitle>{sites.length === 0 ? "There is no website to give yet" : "Every website already has a customer"}</AlertTitle>
      <AlertDescription className="flex flex-col items-start gap-2">
        <div>{sites.length === 0 ? "Make their website first." : "Share one below, or make a new one."} You come back here with it picked.</div>
        <Button type="button" variant="outline" size="sm" className="h-auto max-w-full shrink py-1 text-start whitespace-normal" onClick={makeWebsite} data-testid="make-website-for-customer">Make a new website for this customer</Button>
      </AlertDescription>
    </Alert>}
    {ordered.length > 0 && <WebsitePicker sites={ordered} selected={picked} noteOf={noteOf} onChange={(next) => { setPicked(next); if (sitesError) setSitesError(checkWebsites(next)); }} error={sitesError} />}
    {mine && sitesRead && sites.length === 0 && <WebsitePicker sites={sites} selected={picked} onChange={setPicked} />}
    {sites.length === 0 && sitesError && <FieldError data-testid="no-website-error">{sitesError}</FieldError>}
    {!mine && !nothingFree && sitesRead && !stop?.made && <Button type="button" variant="link" size="sm" className="-mt-2 h-auto w-fit max-w-full shrink justify-start px-0 text-start whitespace-normal" onClick={makeWebsite} data-testid="make-website-for-customer">Or make a new website for this customer</Button>}
    {stop && <ProblemAlert problem={stop.problem} testId={stop.testId}>
      {stop.made && <Button type="button" variant="outline" size="sm" onClick={() => void linkAgain()} data-testid="make-link-again"><RefreshCw aria-hidden="true" data-icon="inline-start" />Make the link again</Button>}
    </ProblemAlert>}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>{stop?.made ? "Close" : "Cancel"}</Button>
      <Button type="submit" disabled={busy || sites.length === 0 || full || Boolean(stop?.made)} data-testid="create-login-submit">
        {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}{busy ? "Creating…" : "Create login"}
      </Button>
    </DialogFooter>
  </form>;
}

// A login's websites in its row: the first two by name, each a link to the
// website, then how many more (a link to the Websites list searched for this
// customer). The line under them is said only when the names do not say it:
// none, one that needs a look, or a count.
function LoginSites({ login, info, read }: { login: CustomerLogin; info: LoginWebsites; read: boolean | "reading" }) {
  const mine = useMine();
  const link = "wrap-anywhere text-primary underline-offset-4 hover:underline";
  const first = info.sites.slice(0, 2);
  const more = info.sites.length - first.length;
  const summary = websitesSummary(info, read);
  const plain = info.sites.length > 0 && summary === websitesCount(info.sites.length);
  return <span className="flex min-w-0 flex-col gap-1">
    {first.length > 0 && <span>
      {first.map((site, index) => <span key={site.id}>{index > 0 && ", "}<Link to="/websites/sites/$accountId" params={{ accountId: site.id }} className={link}><bdi translate="no">{site.domain}</bdi></Link></span>)}
      {more > 0 && mine && ` and ${more} more`}
      {more > 0 && !mine && <> and <Link to="/websites" search={{ q: login.username }} className={link} data-testid="login-more-websites">{more} more<span className="sr-only"> websites of {login.username}</span></Link></>}
    </span>}
    <span className={plain ? "sr-only" : "text-xs text-muted-foreground tabular-nums"} data-testid="login-websites-count">{summary}</span>
  </span>;
}

// One row per login, its name a link to the customer's own page (an admin's
// list only). A table while the container has room for its columns;
// narrower (a phone) each row stacks, parted by a line, with the menu beside
// the name. The disk line names itself there because the column heading is
// gone. A name is never split unless it is longer than its column can spare.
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
  const mine = useMine();
  const head = "h-10 px-3 text-start font-medium whitespace-nowrap";
  return <div className="@container">
    <table className="w-full text-sm @max-3xl:block" aria-labelledby="logins-heading" data-testid="logins-list">
      <thead className="@max-3xl:hidden">
        <tr className="border-b border-border text-xs text-muted-foreground">
          <th scope="col" className={head}>Customer</th>
          <th scope="col" className={head}>Websites</th>
          <th scope="col" className={head}>Disk used</th>
          <th scope="col" className="h-10 px-3 text-end font-medium"><span className="sr-only">Actions</span></th>
        </tr>
      </thead>
      <tbody className="@max-3xl:block">
        {rows.map(({ login, info, reseller }) => {
          const state = loginState(login);
          const disk = loginDisk(info, sitesRead, formatBytes);
          return <tr key={login.username} className="border-b border-border last:border-0 @max-3xl:relative @max-3xl:flex @max-3xl:flex-col @max-3xl:gap-1 @max-3xl:py-3" data-testid="login-row" data-username={login.username}>
            <th scope="row" className="px-3 py-3 text-start align-top font-medium @max-3xl:min-w-0 @max-3xl:p-0 @max-3xl:pe-12">
              <span className="flex max-w-72 min-w-0 flex-col items-start gap-1 @max-3xl:max-w-none">
                {mine ? <bdi className="max-w-full min-w-0 break-words text-foreground" translate="no" data-testid="login-name">{login.username}</bdi>
                  : <Link to="/customers/logins/$username" params={{ username: login.username }} className="max-w-full min-w-0 break-words text-primary underline-offset-4 hover:underline" translate="no" data-testid="login-name">{login.username}</Link>}
                {login.name && <bdi className="max-w-full min-w-0 text-xs font-normal wrap-anywhere text-muted-foreground" translate="no" data-testid="login-person">{login.name}</bdi>}
                {login.email && <bdi className="max-w-full min-w-0 text-xs font-normal wrap-anywhere text-muted-foreground" translate="no" data-testid="login-email">{login.email}</bdi>}
                {reseller && <span className="text-xs font-normal wrap-anywhere text-muted-foreground" data-testid="login-reseller">{reseller}</span>}
                {login.people.length > 0 && <span className="text-xs font-normal text-muted-foreground" data-testid="login-people-count">{peopleCount(login.people.length)}</span>}
                {state.tone !== "ready" && <span className="flex flex-wrap items-center gap-2 font-normal">
                  <Badge variant={tones[state.tone]} data-testid="login-state">{state.label}</Badge>
                  {login.setup === "pending" && login.setup_expires_at && !login.disabled && <span className="text-xs text-muted-foreground tabular-nums">until <time dateTime={login.setup_expires_at}>{formatDateTime(login.setup_expires_at)}</time></span>}
                </span>}
              </span>
            </th>
            <td className="px-3 py-3 align-top text-foreground @max-3xl:p-0" data-testid="login-websites"><LoginSites login={login} info={info} read={sitesRead} /></td>
            <td className="px-3 py-3 align-top @max-3xl:p-0 @max-3xl:text-xs" data-testid="login-disk">
              <span className="hidden text-muted-foreground @max-3xl:inline">Disk used: </span>
              <span className={disk.known ? "whitespace-nowrap text-foreground tabular-nums" : "text-muted-foreground"}>{disk.text}</span>
              {disk.note && <span className="block text-xs text-muted-foreground @max-3xl:inline"><span className="hidden @max-3xl:inline"> (</span>{disk.note}<span className="hidden @max-3xl:inline">)</span></span>}
            </td>
            <td className="px-3 py-2 align-top @max-3xl:p-0">
              <span className="flex items-center justify-end gap-2 @max-3xl:justify-start">
                {onViewAs && <Button variant="link" size="sm" className="px-0 whitespace-nowrap" disabled={Boolean(busy)} onClick={() => onViewAs(login)} data-testid="view-as">
                  {busy === login.username && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}View as customer<span className="sr-only"> {login.username}</span>
                </Button>}
                {!readOnly && <span className="@max-3xl:absolute @max-3xl:end-0 @max-3xl:top-2"><LoginMenu login={login} disabled={Boolean(busy)} onChange={onChange} onProfile={onProfile ? () => onProfile(login) : undefined} onPeople={onPeople ? () => onPeople(login) : undefined} onReseller={onReseller && !login.under ? () => onReseller(login) : undefined} onTurnOn={() => onTurnOn(login)} jobs={jobsOf?.(login)} onJob={(job) => onJob(job, login)} onClose={onClose ? () => onClose(login) : undefined} /></span>}
              </span>
            </td>
          </tr>;
        })}
      </tbody>
    </table>
  </div>;
}

// ---- The screen -------------------------------------------------------------

// mine: a reseller's own customers, not everyone the server hosts.
export function Customers({ mine }: { mine: boolean }) {
  const model = useCustomers(mine);
  const { list, sites, sitesRead, loading, problem, sitesProblem, full } = model;
  // The search is kept in the address (?q=), so the Websites list can link
  // to one customer here and a reload keeps what was typed.
  const [query, setQuery] = useAddressFilter(searchFromAddress, (text: string) => ({ q: text.trim() ? text : undefined }));
  const searching = query.trim() !== "";
  const found = useMemo(() => list ? filterCustomers(list.items, query, model.domainOf) : [], [list, query, model.domainOf]);
  const rows = useMemo(() => found.map((login) => ({ login, info: loginWebsites(login.websites, model.siteOf), reseller: mine ? "" : resellerLine(login, list?.items ?? []) })), [found, model.siteOf, mine, list]);
  const listHeading = useRef<HTMLHeadingElement>(null);
  const actionsButton = useCallback((username: string) => document.querySelector<HTMLElement>(`[data-testid="login-row"][data-username="${CSS.escape(username)}"] [data-testid="login-actions"]`), []);
  const navigate = useNavigate();
  // "Make a new website for this customer": New website, which carries the
  // username through its setup and back to this job. Made before the actions:
  // they draw the open dialog while they are being made.
  const makeWebsite = (username: string) => void navigate({ to: "/websites/new", search: { customer: username } });
  const actions = useLoginActions(model, {
    mine, home: listHeading, actionsButton,
    onShowCustomers: (username) => setQuery(`under ${username}`),
    listDialog: (dialog, { open, close, showLink }) => dialog.view === "new"
      ? <NewLoginForm route={model.api.base} sites={sites} sitesRead={sitesRead} logins={list?.items ?? []} capacity={list?.capacity} preset={dialog.preset}
        create={model.create} fresh={model.fresh} relink={model.relink} onCreated={showLink} onCancel={close} onMakeWebsite={(username) => { close(); makeWebsite(username); }} onWebsitesChanged={model.reload} />
      : <GiveWebsite domain={dialog.domain} customers={dialog.customers} onCancel={close}
        onPick={(login) => open({ view: "change", change: { kind: "websites", login, add: dialog.website } })} onNew={full ? undefined : () => open({ view: "new", preset: { website: dialog.website } })} />,
  });
  const { open, close, canCreate, readOnly, offered } = actions;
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

  const empty = list?.items.length === 0;
  const newButton = canCreate && <Button onClick={() => open({ view: "new", preset: {} })} disabled={full} data-testid="new-login"><Plus aria-hidden="true" data-icon="inline-start" />New customer</Button>;
  // The count says something when it can stop the next step: a reseller's own
  // number, or the server's when it is nearly used up.
  const counted = list && (mine || model.count >= list.capacity * nearFull);
  return <Mine value={mine}><div className="flex w-full flex-col gap-4" data-testid="customers">
    {!empty && <PageActions>{newButton}</PageActions>}
    {readOnly && <Alert variant="info" data-testid="customers-read-only"><Info aria-hidden="true" /><AlertTitle>You can read this list, not change it</AlertTitle><AlertDescription>You are viewing the panel as this reseller. To change it, go back to your own view.</AlertDescription></Alert>}
    {full && !readOnly && <Alert variant="info" data-testid="customers-full"><Info aria-hidden="true" />{mine
      ? <><AlertTitle>You have as many customers as your login may have</AlertTitle><AlertDescription>Ask your host for more, or remove one who no longer needs to sign in.</AlertDescription></>
      : <AlertTitle>This panel keeps at most {list?.capacity} logins. Remove an unused one to add another.</AlertTitle>}</Alert>}
    {actions.notices}
    {sitesProblem && <ProblemAlert problem={sitesProblem} onRetry={model.reload} retrying={model.loading} testId="customer-sites-problem" />}
    {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} The list below is from the last successful read.` } : problem} onRetry={model.reload} retrying={model.loading} testId="customers-problem" />}
    <section className={`${panel} flex flex-col gap-3 p-4 md:px-6`} aria-labelledby="logins-heading">
      <h2 id="logins-heading" ref={listHeading} tabIndex={-1} className="sr-only">{mine ? "Your customers" : "Customer logins"}</h2>
      {counted && <div className="text-sm text-muted-foreground tabular-nums"><span data-testid="logins-count">{model.count} of at most {list.capacity}</span> {mine ? "customers" : "logins"}</div>}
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
          ? <Empty className="px-0 py-0 md:px-0" data-testid="customers-empty">
            <EmptyHeader>
              <EmptyTitle>{mine ? "No customers yet" : "No customer logins yet"}</EmptyTitle>
              <EmptyDescription>A customer signs in with their own login and sees only the websites you choose.</EmptyDescription>
            </EmptyHeader>
            {newButton && <EmptyContent>{newButton}</EmptyContent>}
          </Empty>
          : rows.length === 0
            ? <Empty className="px-0 py-0 md:px-0" data-testid="logins-no-match">
              <EmptyHeader>
                <EmptyTitle>No customer login matches</EmptyTitle>
                <EmptyDescription className="wrap-anywhere">Nothing has &quot;{query.trim()}&quot; in its username, name, email or website.</EmptyDescription>
              </EmptyHeader>
              <EmptyContent><Button type="button" variant="outline" onClick={() => setQuery("")} data-testid="logins-clear-empty">Clear search</Button></EmptyContent>
            </Empty>
            : <LoginTable rows={rows} sitesRead={sitesRead || (sitesProblem ? false : "reading")} {...offered} />}
    </section>
    {actions.dialogs}
  </div></Mine>;
}
