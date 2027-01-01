import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { FocusEvent, FormEvent, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Info, Plus, Trash2, TriangleAlert } from "lucide-react";
import { CommandLine, InstallerFill, InstallerSteps } from "@/components/command-line";
import { DnsHelp, DnsWords, dnsTitle } from "@/components/dns-help";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { aliasHttps, alwaysHttps, certificateOrigin, certificatesNotSetUp, checkDomain, checkRedirectFrom, checkRedirectTo, exampleOtherDomain, maxAliases, maxRedirects, normalizeDomain, redirectKind } from "@/lib/site-domains-api";
import type { SiteDomains as Domains, WebsiteRedirect } from "@/lib/site-domains-api";
import { addressFrom, recordNames, renewalMissed, renewalNotice, startsOpen } from "@/lib/dns-help";
import { siteTab } from "@/lib/site-page";
import { aliasFact, certificateFact } from "@/lib/website-view";
import { dayLabel } from "@/lib/websites-api";
import { extraDomains } from "@/lib/plan-counts";
import { hostLabel, nextStepFor, onlyYourHostCan } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { usePlanRoom, usePlanToolsOff } from "@/websites/plan-tools";
import { useHostName } from "@/websites/state";
import type { Announcer, Problem } from "@/websites/state";
import { DnsZoneSection } from "@/websites/DnsZoneSection";
import { OwnCertificate } from "@/websites/OwnCertificate";
import { useSiteDomains } from "@/websites/use-site-domains";
import { BusyButton, Outcome, StatusLight } from "./WebsitesPage";

// One website's Domains and SSL: the domains first (the Main domain and its
// aliases, each with its HTTPS state, and under the one that does not point
// here the record to set), then the certificate and "Always use HTTPS" as
// settings rows, the redirects and the DNS zone. Adding opens a dialog;
// removing asks first and names what goes.

const panel = "rounded-lg border border-border bg-card";
const rowPad = "px-4 py-3 md:px-6";
const headPad = "flex flex-wrap items-center justify-between gap-3 p-4 md:px-6";

// How to point the website's Main domain (and its www, when that is one of
// its domains) at this server. It starts open while the API says one of
// those names does not reach this server, the website has no certificate
// of its own yet, or its certificate has missed its renewal while this
// server can renew certificates (with certificates not set up, pointing
// the domain does not renew it, so the card starts closed); otherwise it
// is one click away. canCheck: the login may use "Check now", which the
// card offers only with this server's address to compare with.
const pointDomainCard = "point-domain-card";
const offersCheck = (site: Domains, canCheck: boolean) => canCheck && Boolean(site.point_to);

function PointDomain({ site, fine, admin, hostName, canCheck }: { site: Domains; fine: boolean; admin: boolean; hostName?: string; canCheck: boolean }) {
  const names = recordNames(site.domain, site.aliases.map((alias) => alias.name));
  // Fixed once: from then on the person opens and closes it.
  const [open] = useState(() => startsOpen(site, names, new Date(), certificatesNotSetUp(site)));
  return <div id={pointDomainCard}>
    <Disclosure open={open} testId="point-domain" bodyClassName="max-w-2xl ps-0" label={<span data-testid="show-point-domain">{fine ? <>Check where <bdi translate="no">{site.domain}</bdi> points</> : <DnsWords words={dnsTitle(site.domain)} />}</span>}>
      <DnsHelp id="dns-main-domain" domain={site.domain} names={names} address={addressFrom(site.point_to)} admin={admin} hostName={hostName} accountId={site.account_id} check={offersCheck(site, canCheck) ? { accountId: site.account_id } : undefined} />
    </Disclosure>
  </div>;
}

// The Main domain's certificate has missed its renewal (renewalMissed, the
// state Home lists as "certificate not renewed" and links here for): the
// tab says so first, with when it ends, why and the next step
// (renewalNotice). Where the step is on this page, "Go to" opens the Main
// domain's card below, under Domains (it starts open in this state), and
// moves focus to the check, or to the card's title for the record.
// Where it is the website's folder, "Go to" opens an admin's
// Settings, and a customer's Files when its login may open it (canFiles:
// the Files page's needs, as Home links it); otherwise its step is its
// host, with no button. With certificates not set up on this server,
// nothing on the panel does it, so there is no button. A command for the
// server is shown in a block of its own (CommandLine). The tab shows it
// only while the website runs (live, below); its state goes in all the
// same, so the notice never gives a running website's cause to one that
// is suspended or needs a check.
const goClass = "w-fit pointer-coarse:min-h-11";
function RenewalMissed({ site, admin, hostName, canCheck, canFiles }: { site: Domains; admin: boolean; hostName?: string; canCheck: boolean; canFiles: boolean }) {
  const missed = renewalMissed(site.https);
  if (!missed) return null;
  const check = offersCheck(site, canCheck);
  const words = renewalNotice({ domain: site.domain, day: dayLabel(missed.until), daysLeft: missed.daysLeft, copied: site.https.source === "copied", canCheck: check, address: addressFrom(site.point_to), admin, hostName,
    certificatesOff: certificatesNotSetUp(site), folderChanged: site.site_folder_changed, state: site.state, canFiles });
  const go = words.go;
  const toCard = () => {
    const card = document.getElementById(pointDomainCard)?.querySelector("details");
    if (!card) return;
    card.open = true;
    const target = (go?.to === "check" ? card.querySelector<HTMLElement>('[data-testid="dns-check-now"]') : null) ?? card.querySelector<HTMLElement>("summary");
    target?.focus({ preventScroll: true });
    target?.scrollIntoView({ block: "center" });
  };
  return <Alert variant="warning" data-testid="certificate-not-renewed" data-days-left={missed.daysLeft} data-copied={String(site.https.source === "copied")} data-why={words.why}>
    <TriangleAlert aria-hidden="true" />
    <AlertTitle className="wrap-anywhere" data-testid="certificate-not-renewed-title"><DnsWords words={words.title} /></AlertTitle>
    <AlertDescription className="flex flex-col gap-2 wrap-anywhere">
      <div data-testid="certificate-not-renewed-when">{words.when}</div>
      <div data-testid="certificate-not-renewed-cause"><DnsWords words={words.cause} /></div>
      <div className="font-medium" data-testid="certificate-not-renewed-next"><DnsWords words={words.next} /></div>
      {(go?.to === "check" || go?.to === "record") && <Button type="button" variant="outline" size="sm" className={goClass} onClick={toCard} data-testid="certificate-not-renewed-go">{go.label}</Button>}
      {go?.to === "settings" && <Link to="/websites/sites/$accountId/settings" params={{ accountId: site.account_id }} className={buttonVariants({ variant: "outline", size: "sm", className: goClass })} data-testid="certificate-not-renewed-go">{go.label}</Link>}
      {go?.to === "files" && <Link to="/websites/sites/$accountId/files" params={{ accountId: site.account_id }} className={buttonVariants({ variant: "outline", size: "sm", className: goClass })} data-testid="certificate-not-renewed-go">{go.label}</Link>}
      {words.after && <div className="text-muted-foreground" data-testid="certificate-not-renewed-after">{words.after}</div>}
      {words.command && <CommandLine command={words.command} testId="certificate-not-renewed-command" />}
      {words.fill && <InstallerFill fill={words.fill} testId="certificate-not-renewed-fill" />}
    </AlertDescription>
  </Alert>;
}

// ---- Field feedback -----------------------------------------------------------

type Check = (value: string) => string | undefined;

// Field feedback follows the browser's :user-invalid: nothing is marked until
// the person has changed a field and left it, or tried to submit. The rule
// is the field's custom validity, so the browser's own validation applies it
// and moves focus to the first invalid field on submit; aria-invalid and the
// error's place in aria-describedby follow the same state, and an error that
// appears on leaving a field is read once through the live region.
function useField(id: string, label: string, check: Check, value: string, announcer: Announcer) {
  const el = useRef<HTMLInputElement | null>(null);
  const edited = useRef(false);
  const interacted = useRef(false);
  const announced = useRef(false);
  const rule = useRef(check);
  rule.current = check;
  const [error, setError] = useState("");

  const sync = useCallback((mode: "quiet" | "leave" | "submit") => {
    const input = el.current;
    if (!input) return;
    if (mode === "submit") interacted.current = true;
    let native = false;
    try { native = input.matches(":user-invalid"); } catch { native = false; /* Older browser: the interaction flags below decide. */ }
    const invalid = mode === "submit" || native || (interacted.current && !input.validity.valid);
    const message = invalid ? (rule.current(input.value) || input.validationMessage || "Check this value.") : "";
    setError((current) => current === message ? current : message);
    if (!invalid) {
      announced.current = false;
      announcer.clear(id);
    } else if (mode === "submit") {
      // Focus goes to the first invalid field, which reads its error.
      announced.current = true;
      if (input.form?.querySelector("input:invalid") === input && document.activeElement !== input) input.focus();
    } else if (mode === "leave" && !announced.current) {
      announced.current = true;
      announcer.say(id, `${label}: Error: ${message}`);
    }
  }, [announcer, id, label]);

  useLayoutEffect(() => {
    el.current?.setCustomValidity(rule.current(value) ?? "");
    sync("quiet");
  });

  const props = {
    id,
    ref: (node: HTMLInputElement | null) => { el.current = node; },
    onBlur: (event: FocusEvent<HTMLInputElement>) => {
      if (edited.current) interacted.current = true;
      // Leaving for the form's own submit button: the submit checks the
      // field, and an error shown now would move the button between press
      // and release, so the press would do nothing.
      const next = event.relatedTarget;
      if (next instanceof HTMLButtonElement && next.type === "submit" && next.form === event.currentTarget.form) return;
      sync("leave");
    },
    onInvalid: () => sync("submit"),
    "aria-invalid": error ? ("true" as const) : ("false" as const),
    "aria-describedby": [`${id}-hint`, error ? `${id}-error` : ""].filter(Boolean).join(" "),
  };
  return { props, error, markEdited: () => { edited.current = true; } };
}

function FieldProblem({ id, message }: { id: string; message: string }) {
  if (!message) return null;
  return <FieldError id={`${id}-error`} data-testid={`${id}-error`}><span className="sr-only">Error: </span>{message}</FieldError>;
}

const inputProps = { type: "text", autoComplete: "off", autoCapitalize: "none", autoCorrect: "off", spellCheck: false, translate: "no" } as const;

// ---- Add dialogs --------------------------------------------------------------

function AddDomainDialog({ site, open, onOpenChange, busy, problem, announcer, onAdd }: { site: Domains; open: boolean; onOpenChange: (open: boolean) => void; busy: boolean; problem?: Problem; announcer: Announcer; onAdd: (domain: string) => void }) {
  const [domain, setDomain] = useState("");
  const inputRef = useRef<HTMLInputElement>(null);
  useEffect(() => { if (open) setDomain(""); }, [open]);
  const field = useField("add-domain-name", "Domain", (value) => checkDomain(value, site), domain, announcer);
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    // checkValidity marks the field (its error shows under it, focus goes
    // there) without the browser's bubble.
    if (busy || !event.currentTarget.checkValidity()) return;
    onAdd(normalizeDomain(domain));
  };
  return <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
    <DialogContent className="sm:max-w-md" initialFocus={inputRef} data-testid="add-domain-dialog">
      <form method="post" className="contents" onSubmit={submit} noValidate data-testid="add-domain-form">
        <DialogHeader>
          <DialogTitle>Add a domain</DialogTitle>
          <DialogDescription className="wrap-anywhere">It shows the same website as <bdi translate="no">{site.domain}</bdi>.</DialogDescription>
        </DialogHeader>
        <Field data-invalid={field.error ? true : undefined}>
          <FieldLabel htmlFor="add-domain-name">Domain</FieldLabel>
          <Input {...field.props} ref={(node) => { field.props.ref(node); inputRef.current = node; }} name="domain" {...inputProps} inputMode="url" maxLength={253} required
            className="user-invalid:border-destructive" value={domain} onChange={(event) => { field.markEdited(); setDomain(event.target.value); }} data-testid="add-domain-input" />
          <FieldDescription id="add-domain-name-hint" className="wrap-anywhere">For example <span translate="no">{exampleOtherDomain(site.domain)}</span>. Point its DNS here too.</FieldDescription>
          <FieldProblem id="add-domain-name" message={field.error} />
        </Field>
        {problem && <ProblemAlert problem={problem} testId="domains-change-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>Cancel</DialogClose>
          <BusyButton type="submit" busy={busy} busyLabel="Adding…" data-testid="add-domain"><Plus aria-hidden="true" />Add domain</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

function AddRedirectDialog({ site, open, onOpenChange, busy, problem, announcer, onAdd }: { site: Domains; open: boolean; onOpenChange: (open: boolean) => void; busy: boolean; problem?: Problem; announcer: Announcer; onAdd: (from: string, to: string, status: 301 | 302) => void }) {
  const [from, setFrom] = useState("");
  const [to, setTo] = useState("");
  const [status, setStatus] = useState<"301" | "302">("301");
  const fromRef = useRef<HTMLInputElement>(null);
  useEffect(() => { if (open) { setFrom(""); setTo(""); setStatus("301"); } }, [open]);
  const fromField = useField("add-redirect-from", "From", (value) => checkRedirectFrom(value, site), from, announcer);
  const toField = useField("add-redirect-to", "To", (value) => checkRedirectTo(value, from, site), to, announcer);
  const whole = from.trim() !== "" && redirectKind(from) === "domain";
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !event.currentTarget.checkValidity()) return;
    onAdd(from, to, status === "302" ? 302 : 301);
  };
  return <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
    <DialogContent className="sm:max-w-lg" initialFocus={fromRef} data-testid="add-redirect-dialog">
      <form method="post" className="contents" onSubmit={submit} noValidate data-testid="add-redirect-form">
        <DialogHeader>
          <DialogTitle>Add a redirect</DialogTitle>
          <DialogDescription>Send visitors from a path or a whole domain to another address.</DialogDescription>
        </DialogHeader>
        <Field data-invalid={fromField.error ? true : undefined}>
          <FieldLabel htmlFor="add-redirect-from">From</FieldLabel>
          <Input {...fromField.props} ref={(node) => { fromField.props.ref(node); fromRef.current = node; }} name="from" {...inputProps} maxLength={253} required
            className="font-mono user-invalid:border-destructive" value={from} onChange={(event) => { fromField.markEdited(); setFrom(event.target.value); }} data-testid="add-redirect-from" />
          <FieldDescription id="add-redirect-from-hint">A path such as <code translate="no">/old-page</code>, or one of its domains</FieldDescription>
          <FieldProblem id="add-redirect-from" message={fromField.error} />
        </Field>
        <Field data-invalid={toField.error ? true : undefined}>
          <FieldLabel htmlFor="add-redirect-to">To</FieldLabel>
          <Input {...toField.props} name="to" {...inputProps} inputMode="url" maxLength={256} required
            className="font-mono user-invalid:border-destructive" value={to} onChange={(event) => { toField.markEdited(); setTo(event.target.value); }} data-testid="add-redirect-to" />
          <FieldDescription id="add-redirect-to-hint">{whole ? "Another domain's address. The path is kept." : "A full address starting with https:// or http://"}</FieldDescription>
          <FieldProblem id="add-redirect-to" message={toField.error} />
        </Field>
        <FieldSet>
          <FieldLegend variant="label">Kind</FieldLegend>
          <RadioGroup name="status" value={status} onValueChange={(value) => setStatus(value === "302" ? "302" : "301")} className="flex flex-wrap gap-4" data-testid="add-redirect-status">
            <Label htmlFor="add-redirect-301" className="font-normal"><RadioGroupItem value="301" id="add-redirect-301" />Permanent (301)</Label>
            <Label htmlFor="add-redirect-302" className="font-normal"><RadioGroupItem value="302" id="add-redirect-302" />Temporary (302)</Label>
          </RadioGroup>
        </FieldSet>
        {problem && <ProblemAlert problem={problem} testId="redirects-change-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>Cancel</DialogClose>
          <BusyButton type="submit" busy={busy} busyLabel="Adding…" data-testid="add-redirect"><Plus aria-hidden="true" />Add redirect</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

// ---- The page -----------------------------------------------------------------

// The DNS record of an alias that does not reach this server yet. Whether it
// starts open is settled when the row appears: a second such alias does not
// close the record someone is reading.
function AliasRecord({ open, name, children }: { open: boolean; name: string; children: ReactNode }) {
  const [first] = useState(open);
  return <Disclosure open={first} testId="domain-https-note" bodyClassName="max-w-2xl ps-0" label={<span data-testid="show-dns"><DnsWords words={dnsTitle(name)} /></span>}>{children}</Disclosure>;
}

export function SiteDomains({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  // A login that may not change the switch does not see it.
  const canHttps = viewer.can("POST /api/v1/websites/sites/{account_id}/always-https");
  const canOwn = viewer.can("POST /api/v1/websites/sites/{account_id}/own-certificate");
  const canCheckDns = viewer.can("GET /api/v1/websites/sites/{account_id}/dns-check");
  const toolsOff = usePlanToolsOff();
  const canZone = viewer.can("GET /api/v1/websites/sites/{account_id}/dns") && !toolsOff.includes("dns");
  const canFiles = siteTab("files").needs.every(viewer.can) && !toolsOff.includes("files");
  // The plan may leave out more domains and redirects: what is there stays
  // on the page and keeps working.
  const mayChange = !toolsOff.includes("domains");
  const d = useSiteDomains(accountId);
  const [adding, setAdding] = useState<"domain" | "redirect">();
  const [removing, setRemoving] = useState<string>();
  const [removingRoute, setRemovingRoute] = useState<WebsiteRedirect>();
  const domainsHeading = useRef<HTMLHeadingElement>(null);
  const redirectsHeading = useRef<HTMLHeadingElement>(null);
  // Set once a remove or an add worked: its row or dialog is gone, so focus
  // goes to the list's heading.
  const after = useRef<HTMLElement | null>(null);
  const site = d.site;
  const room = usePlanRoom("max_domains", site ? extraDomains(site.domain, site.aliases.map((alias) => alias.name)) : 0);

  const domain = site?.domain;
  useEffect(() => {
    if (!domain) return;
    document.title = `Domains and SSL · ${domain} · Sifruno`;
  }, [domain]);

  const region = <div aria-live="polite" className="sr-only" data-testid="domains-announcer">{d.announcement}</div>;

  if (!site) return <div className="flex w-full flex-col gap-4" data-testid="site-domains">
    {d.problem
      ? <ProblemAlert problem={d.problem} onRetry={d.problem.status === 404 ? undefined : d.reload} testId="domains-problem" />
      : d.loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true"><span className="sr-only">Loading the domains…</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-28 w-full" /></div>}
    {region}
  </div>;

  const live = site.state === "active";
  const mainNames = recordNames(site.domain, site.aliases.map((alias) => alias.name));
  const unread = site.redirect_count - site.redirects.length;
  // Aliases that do not reach this server and are not covered by the Main
  // domain's record. A single one has its record open at once.
  const astray = site.aliases.filter((alias) => alias.https === "waiting_for_dns" && !mainNames.includes(alias.name));
  const openAstray = astray.length === 1 && !startsOpen(site, mainNames, new Date(), certificatesNotSetUp(site));
  // The Main domain's card says "Point …" while something about its names is
  // not fine: no certificate, a copied, temporary or unrenewed one, or an own
  // name (www) that is not on HTTPS. Otherwise it is there to check the DNS.
  const mainNeedsRecord = !site.https.on || Boolean(site.https.temporary) || (site.https.source !== "own" && Boolean(renewalMissed(site.https)))
    || startsOpen(site, mainNames, new Date(), certificatesNotSetUp(site))
    || site.aliases.some((alias) => mainNames.includes(alias.name) && alias.https !== "on");
  // A count is said aloud always and shown only near the limit.
  const countClass = (near: boolean) => near ? "text-sm text-muted-foreground tabular-nums" : "sr-only";
  const removingRedirect = removing ? site.redirects.find((r) => r.from === removing) : undefined;
  const finish = (list: HTMLElement | null) => (ok: boolean) => { if (ok) { after.current = list; setAdding(undefined); setRemoving(undefined); setRemovingRoute(undefined); window.requestAnimationFrame(() => list?.focus()); } };
  const open = (kind: "domain" | "redirect") => { d.reset(); setAdding(kind); };
  // A domain in a notice is one unbroken word up to 253 characters long, so
  // the notices may wrap it anywhere instead of pushing the page sideways.
  const domainsSaid = d.said((name) => name === "add-domain" || name.startsWith("remove-domain"));
  const redirectsSaid = d.said((name) => name === "add-redirect" || name.startsWith("remove-redirect"));

  return <div className="flex w-full flex-col gap-4" data-testid="site-domains" data-account-id={site.account_id}>
    {d.problem && <ProblemAlert problem={{ ...d.problem, next: `${d.problem.next} The lists are from the last successful read.` }} onRetry={d.reload} testId="domains-problem" />}
    {!live && <Alert variant="info" data-testid="domains-not-live">
      <Info aria-hidden="true" />
      <AlertTitle>{site.state === "suspended" ? "Suspended: domains show an error page" : "Domains cannot change now"}</AlertTitle>
      {/* An admin resumes or checks it; a customer is told who can. */}
      <AlertDescription>{site.state === "suspended"
        ? nextStepFor(viewer.restricted, "Resume the website on its Settings page to change them.", `This website was suspended by ${hostLabel(hostName)}. ${onlyYourHostCan("resume it", hostName)}`)
        : nextStepFor(viewer.restricted, "The hosting account needs a check first. Its Settings page says what to do.", `The hosting account needs a check first. ${onlyYourHostCan("run that check", hostName)}`)}</AlertDescription>
    </Alert>}
    {/* Home lists certificates of live websites only, as here. */}
    {/* The panel renews no certificate of the website's own: its card says when it ends. */}
    {live && site.https.source !== "own" && <RenewalMissed site={site} admin={!viewer.restricted} hostName={hostName} canCheck={canCheckDns} canFiles={canFiles} />}

    <section id="domain-list" className={`${panel} scroll-mt-20`} aria-labelledby="domains-list-heading" data-testid="domains-section">
      <div className={headPad}>
        <div className="flex items-baseline gap-3">
          <h2 id="domains-list-heading" ref={domainsHeading} tabIndex={-1} className="outline-none">Domains</h2>
          <span className={countClass(site.aliases.length >= maxAliases - 2)} data-testid="domains-count">{site.aliases.length + 1} of {maxAliases + 1}</span>
        </div>
        {live && mayChange && (site.aliases.length + 1 < maxAliases + 1
          ? <Button onClick={() => open("domain")} data-testid="open-add-domain"><Plus aria-hidden="true" />Add domain</Button>
          : <span className="text-sm text-muted-foreground" data-testid="domains-full">The most a website can have; remove one to add another</span>)}
        {mayChange && room && <p className="w-full text-sm text-muted-foreground wrap-anywhere" data-testid="plan-room">{room.words}</p>}
      </div>
      <ul role="list" className="flex flex-col divide-y divide-border border-t border-border" data-testid="domains-list">
        <li className={`flex items-center gap-3 ${rowPad}`} data-testid="domain-row" data-domain={site.domain}>
          <div className="flex min-w-0 grow flex-col gap-1">
            <bdi translate="no" className="font-medium wrap-anywhere text-foreground rtl:text-right">{site.domain}</bdi>
            <span className="text-xs text-muted-foreground">Main domain</span>
          </div>
          <span className="shrink-0" data-testid="domain-https" data-https={site.https.on ? "on" : "off"}><StatusLight fact={site.https.on ? { tone: "ok", text: "HTTPS" } : certificateFact(site.https, new Date(), certificatesNotSetUp(site))} /></span>
          {/* Keeps the states in one column with the rows that can be removed. */}
          {live && mayChange && site.aliases.length > 0 && <span className="w-8 shrink-0 pointer-coarse:w-11" aria-hidden="true" />}
        </li>
        {site.aliases.map((alias) => <li key={alias.name} className={`flex flex-col gap-2 ${rowPad}`} data-testid="domain-row" data-domain={alias.name} data-https={alias.https}>
          <div className="flex items-center gap-3">
            <div className="flex min-w-0 grow flex-col gap-1">
              <bdi translate="no" className="wrap-anywhere text-foreground rtl:text-right">{alias.name}</bdi>
              <span className="text-xs text-muted-foreground">Alias</span>
            </div>
            <span className="shrink-0" data-testid="domain-https"><StatusLight fact={aliasFact(alias.https, site.https.temporary)} /></span>
            {live && mayChange && <Button type="button" variant="ghost" size="icon-sm" disabled={Boolean(d.busy)} onClick={() => { d.reset(); setRemoving(alias.name); }} data-testid="remove-domain">
              <Trash2 aria-hidden="true" /><span className="sr-only">Remove {alias.name}</span>
            </Button>}
          </div>
          {(alias.https === "off" || alias.https === "not_in_certificate") && <p className="text-sm text-muted-foreground" data-testid="domain-https-note">{aliasHttps(alias.https, !viewer.restricted, hostName).detail}</p>}
          {/* The Main domain's card below covers its www. */}
          {astray.includes(alias) && <AliasRecord open={openAstray} name={alias.name}>
            <DnsHelp id={`dns-${alias.name.replace(/[^a-z0-9-]/g, "-")}`} domain={alias.name} address={addressFrom(site.point_to)} admin={!viewer.restricted} hostName={hostName} accountId={site.account_id} />
          </AliasRecord>}
        </li>)}
      </ul>
      <div className={`flex flex-col gap-2 border-t border-border ${rowPad}`}>
        <PointDomain site={site} fine={!mainNeedsRecord} admin={!viewer.restricted} hostName={hostName} canCheck={canCheckDns} />
        {!mayChange && <div className="text-sm text-muted-foreground wrap-anywhere" data-testid="domains-not-in-plan">This website’s plan does not include changing its domains and redirects. To add or remove one, ask {hostLabel(hostName)}.</div>}
        {d.stillPending && <div className="text-sm text-muted-foreground" data-testid="domains-still-pending">A domain still has no certificate. Reload the page later to check again.</div>}
        {!adding && !removing && domainsSaid && <div className="wrap-anywhere"><Outcome text={domainsSaid} testId="domains-notice" /></div>}
      </div>
    </section>

    {canHttps && <AlwaysHttpsSection site={site} admin={!viewer.restricted} canFiles={canFiles} locked={Boolean(d.busy)} saving={d.busy === "always-https" ? d.httpsTarget : undefined}
      status={d.busy === undefined ? d.said("always-https") : ""} failure={d.failed("always-https")} onChange={(on) => void d.setHttps(on)} />}

    {canOwn && <OwnCertificate site={site} admin={!viewer.restricted} locked={Boolean(d.busy)} busy={d.busy === "own-certificate" || d.busy === "free-certificate" ? d.busy : undefined}
      status={d.busy === undefined ? d.said((name) => name === "own-certificate" || name === "free-certificate") : ""} failure={d.failed("own-certificate") ?? d.failed("free-certificate")}
      onInstall={d.installOwn} onFree={d.goFree} />}

    {(mayChange || site.redirect_count > 0) && <section id="redirects" className={`${panel} scroll-mt-20`} aria-labelledby="redirects-list-heading" data-testid="redirects-section">
      <div className={headPad}>
        <div className="flex items-baseline gap-3">
          <h2 id="redirects-list-heading" ref={redirectsHeading} tabIndex={-1} className="outline-none">Redirects</h2>
          <span className={countClass(site.redirect_count >= maxRedirects - 10)} data-testid="redirects-count">{site.redirect_count} of {maxRedirects}</span>
        </div>
        {live && mayChange && (site.redirect_count < maxRedirects
          ? <Button variant="outline" onClick={() => open("redirect")} data-testid="open-add-redirect"><Plus aria-hidden="true" />Add redirect</Button>
          : <span className="text-sm text-muted-foreground" data-testid="redirects-full">The most a website can have; remove one to add another</span>)}
      </div>
      {unread > 0 && <div className={`text-sm text-muted-foreground border-t border-border ${rowPad}`} data-testid="redirects-unread">{unread === 1 ? "1 redirect could not be read" : `${unread} redirects could not be read`}; they still work. Reload to read them again.</div>}
      {site.redirect_count === 0
        ? <div className={`text-sm text-muted-foreground border-t border-border ${rowPad}`} data-testid="redirects-empty">No redirects</div>
        : site.redirects.length > 0 && <ul role="list" className="flex flex-col divide-y divide-border border-t border-border" data-testid="redirects-list">
          {site.redirects.map((r) => <li key={r.from} className={`flex items-center gap-3 ${rowPad}`} data-testid="redirect-row" data-from={r.from}>
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 font-mono text-sm text-foreground" translate="no">
                <span className="wrap-anywhere">{r.from}</span>
                <ArrowRight className="size-4 shrink-0 text-muted-foreground rtl:rotate-180" aria-hidden="true" /><span className="sr-only">to</span>
                <span className="wrap-anywhere">{r.to}</span>
              </div>
              <span className="text-xs text-muted-foreground tabular-nums">{r.status === 301 ? "Permanent (301)" : "Temporary (302)"}</span>
            </div>
            {live && mayChange && <Button type="button" variant="ghost" size="icon-sm" disabled={Boolean(d.busy)} onClick={() => { d.reset(); setRemovingRoute(r); }} data-testid="remove-redirect">
              <Trash2 aria-hidden="true" /><span className="sr-only">Remove the redirect from {r.from}</span>
            </Button>}
          </li>)}
        </ul>}
      {!adding && !removingRoute && redirectsSaid && <div className={`wrap-anywhere border-t border-border ${rowPad}`}><Outcome text={redirectsSaid} testId="redirects-notice" /></div>}
    </section>}

    {/* A hosting account that needs a check has no zone to read; the alert
        above tells a customer so. */}
    {canZone && !(viewer.restricted && site.state === "recovery_required") && <DnsZoneSection accountId={site.account_id} revision={site.revision} live={live} canCheck={offersCheck(site, canCheckDns)} />}

    <AddDomainDialog site={site} open={adding === "domain"} onOpenChange={(next) => setAdding(next ? "domain" : undefined)} busy={d.busy === "add-domain"} problem={d.failed("add-domain")} announcer={d.announcer}
      onAdd={(name) => void d.addAlias(name).then(finish(domainsHeading.current))} />
    <AddRedirectDialog site={site} open={adding === "redirect"} onOpenChange={(next) => setAdding(next ? "redirect" : undefined)} busy={d.busy === "add-redirect"} problem={d.failed("add-redirect")} announcer={d.announcer}
      onAdd={(from, to, status) => void d.addRedirect(from, to, status).then(finish(redirectsHeading.current))} />

    {/* The safe action comes first, so it has focus when a dialog opens. */}
    <Dialog open={removing !== undefined} onOpenChange={(next) => { if (!next && !d.busy) setRemoving(undefined); }}>
      <DialogContent className="sm:max-w-md" showCloseButton={false} finalFocus={() => after.current ?? true} data-testid="remove-domain-dialog">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">Remove <bdi translate="no">{removing}</bdi>?</DialogTitle>
          <DialogDescription className="wrap-anywhere">
            It no longer shows this website. Files stay as they are.
            {removingRedirect && <> Its redirect to <bdi translate="no">{removingRedirect.to}</bdi> goes too.</>}
          </DialogDescription>
        </DialogHeader>
        {d.failed(`remove-domain:${removing ?? ""}`) && <ProblemAlert problem={d.failed(`remove-domain:${removing ?? ""}`)!} testId="remove-domain-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={Boolean(d.busy)} data-testid="cancel-remove-domain">Keep the domain</DialogClose>
          <BusyButton type="button" variant="destructive" busy={d.busy === `remove-domain:${removing}`} busyLabel="Removing…" onClick={() => { if (removing) void d.removeAlias(removing).then(finish(domainsHeading.current)); }} data-testid="confirm-remove-domain">Remove domain</BusyButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    <Dialog open={removingRoute !== undefined} onOpenChange={(next) => { if (!next && !d.busy) setRemovingRoute(undefined); }}>
      <DialogContent className="sm:max-w-md" showCloseButton={false} finalFocus={() => after.current ?? true} data-testid="remove-redirect-dialog">
        <DialogHeader>
          <DialogTitle className="wrap-anywhere leading-snug">Remove the redirect from <bdi translate="no">{removingRoute?.from}</bdi>?</DialogTitle>
          <DialogDescription className="wrap-anywhere">Visitors are no longer sent to <bdi translate="no">{removingRoute?.to}</bdi>.</DialogDescription>
        </DialogHeader>
        {d.failed(`remove-redirect:${removingRoute?.from ?? ""}`) && <ProblemAlert problem={d.failed(`remove-redirect:${removingRoute?.from ?? ""}`)!} testId="redirects-change-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={Boolean(d.busy)} data-testid="cancel-remove-redirect">Keep the redirect</DialogClose>
          <BusyButton type="button" variant="destructive" busy={d.busy === `remove-redirect:${removingRoute?.from}`} busyLabel="Removing…" onClick={() => { if (removingRoute) void d.removeRedirect(removingRoute).then(finish(redirectsHeading.current)); }} data-testid="confirm-remove-redirect">Remove redirect</BusyButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
    {region}
  </div>;
}

// ---- Certificate and Always use HTTPS -------------------------------------------

// The Main domain's certificate, then the switch, a settings row each. The
// switch changes only while the website is live with a valid certificate;
// otherwise it cannot be pressed, and one line says why and what next.
function AlwaysHttpsSection({ site, admin, canFiles, locked, saving, status, failure, onChange }: { site: Domains; admin: boolean; canFiles: boolean; locked: boolean; saving?: boolean; status: string; failure?: Problem; onChange: (on: boolean) => void }) {
  const hostName = useHostName();
  const state = alwaysHttps(site, new Date(), admin, hostName, canFiles);
  const blocked = state.kind !== "ready";
  const checked = saving ?? site.always_https;
  const cert = certificateFact(site.https, new Date(), certificatesNotSetUp(site));
  const describedBy = ["always-https-hint", blocked ? "always-https-blocked" : "", status ? "always-https-status" : ""].filter(Boolean).join(" ");
  return <SettingRows id="certificate" className="scroll-mt-20" label="Certificate and HTTPS" testId="always-https-section" data-state={state.kind} data-on={String(site.always_https)}>
    <SettingRow level={2} title="Certificate" state={<>
      <div data-testid="certificate-line" data-state={site.https.on ? (cert.tone === "problem" ? "expired" : "on") : "off"}><StatusLight fact={cert} /></div>
      {certificateOrigin(site) && <div data-testid="domain-certificate-origin">{certificateOrigin(site)}</div>}
    </>} />
    <SettingRow level={2} title={<FieldLabel htmlFor="always-https">Always use HTTPS</FieldLabel>}
      state={<span id="always-https-hint" className="sr-only" data-testid="always-https-hint">Sends visitors from http:// to https://</span>}
      below={<>
        {saving !== undefined && <div className="flex items-center gap-2 text-sm text-muted-foreground" data-testid="always-https-saving">
          <progress className="wizard-spinner" aria-hidden="true" />{saving ? "Turning Always use HTTPS on…" : "Turning Always use HTTPS off…"}
        </div>}
        {status && <div id="always-https-status"><Outcome text={status} testId="always-https-status" /></div>}
        {blocked && <div className="flex flex-col gap-2 text-sm wrap-anywhere" data-testid="always-https-blocked">
          {/* "As shown above": the Main domain's card under Domains, open in these states. */}
          <span id="always-https-blocked" className="text-foreground">{state.why} <span className="text-muted-foreground">{state.next}</span></span>
          {/* The installer's step, apart from what the switch's description reads out. */}
          {state.install && <InstallerSteps step={state.install} testId="always-https-install" className="text-foreground" />}
        </div>}
        {failure && <ProblemAlert problem={failure} testId="always-https-problem" />}
      </>}>
      <Switch id="always-https" checked={checked} disabled={blocked} readOnly={locked} aria-busy={saving !== undefined}
        aria-describedby={describedBy} onCheckedChange={(on) => { if (!locked) onChange(on); }} data-testid="always-https-switch" />
    </SettingRow>
  </SettingRows>;
}
