import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import type { FormEvent, ReactNode } from "react";
import { Link, useNavigate, useRouterState } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowLeft, ArrowRight, Circle, CircleAlert, CircleCheck, CircleMinus, CircleX, ExternalLink, Info, Undo2, UserRoundPlus } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { DnsHelp, DnsWords, dnsTitle } from "@/components/dns-help";
import { ProblemAlert } from "@/components/problem-alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { dateLabel } from "@/lib/api";
import { makesWebsites } from "@/lib/auth-api";
import { appChecks, checkDatabasePassword, checkDiskGB, createAppSite, createPhpSite, createWordPressSite, defaultPhpVersion, defaultQuotaMiB, diskGB, diskMiB, fieldChecks, getWebsiteApps, getWebsiteJob, httpReason, httpReasonDetail, jobProgress, phpVersions, refusedField, usesHttps, validJobId, websiteKinds, WordPressApiError } from "@/lib/wordpress-api";
import type { ListedApp, JobResult, JobStep, StepState, WebsiteJob, WebsiteKind, WordPressField, WordPressInput } from "@/lib/wordpress-api";
import { useLeaveGuard } from "@/lib/leave-guard";
import { installedHint, installedOnly, phpHint, phpOptions, settlePhp } from "@/lib/new-website-php";
import { customerFromAddress, newCustomerSearch } from "@/lib/new-customer";
import { websiteEmail } from "@/lib/email-page";
import { heldOnCopy, notPutLive, stillGoesOut } from "@/lib/test-copy";
import { giveSearch, madeFor, makerProblem, whoseNow } from "@/lib/reseller-websites";
import { contactHost, hostLabel } from "@/lib/your-host";
import { MakerGate } from "@/websites/MakeWebsites";
import type { Maker } from "@/websites/MakeWebsites";
import { OwnPlanChoice, PlanChoice } from "@/websites/PlanChoice";
import { useShell } from "@/shell/context";
import { useWordPressAdminClick } from "@/shell/use-wordpress-admin";
import { useNewSitePhp } from "@/websites/use-new-site-php";
import { useHostName, useRead } from "@/websites/state";
import { PlanToolsOff, usePlanToolsOff, useReadToolsOff } from "@/websites/plan-tools";
import { usePointTo } from "@/websites/use-site-domains";
import "./new-website.css";
import { RetryButton } from "@/components/retry-button";
import { ShowSecret } from "@/components/show-secret";
import { useRetry } from "@/hooks/use-retry";

// The "New website" wizard: a form for a WordPress site, a PHP site or a
// listed app, then
// the setup progress at its own URL (so a reload keeps it), then the result.
// The passwords (WordPress admin, database user) live only in the form's
// state until the request is sent; they are never written to storage, the
// URL or router state.
//
// A reseller that an admin lets make websites has the same form and progress
// page (maker): one of its plans in place of a disk limit, whom the website is
// for, and words for somebody who has a host.

const panel = "rounded-lg border border-border bg-card p-4 md:p-6";
// Both the form and the setup page are one calm column.
const column = "flex w-full max-w-2xl flex-col gap-4";
// Links drawn as buttons. cn() merges the variant's classes the way the Button
// component does (otherwise border-transparent can win over the outline
// border). lg is the size of a page's call to action.
const linkButton = (variant: "default" | "outline" | "ghost", size: "default" | "lg" = "default") =>
  cn(buttonVariants({ variant, size }));

export interface Problem { what: string; why: string; next: string; technical: string; status: number }

export function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof WordPressApiError) return { what: error.message, why: error.detail, next: error.next, technical: error.technical, status: error.status };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
}

// Spacing here comes from gaps on parents, and coloured text uses div: <p> is
// muted by default (docs/design-system.md).

export function TechnicalDetails({ children, className = "" }: { children: ReactNode; className?: string }) {
  return <Disclosure label="Technical details" technical className={className}>{children}</Disclosure>;
}

export function Explanation({ problem }: { problem: Pick<Problem, "why" | "next"> }) {
  return <div className="flex flex-col gap-1 text-sm">
    {problem.why && <div className="text-foreground">{problem.why}</div>}
    {/* next can list things the setup could not remove, one per line. */}
    {problem.next && <div className="whitespace-pre-line text-muted-foreground"><span className="font-medium text-foreground">Next step:</span> {problem.next}</div>}
  </div>;
}

// New website can be a step of the admin's New customer job: opened as
// /websites/new?customer=<username>, it keeps that username in the address
// through the setup's progress page, whose ready page then leads back to the
// job with the new website picked. The username is not a secret.
function useForCustomer(): string | undefined {
  const search = useRouterState({ select: (s) => s.location.search as Record<string, unknown> });
  return customerFromAddress(search);
}
const forCustomerSearch = (customer: string | undefined) => customer ? { customer } : {};
// The route that makes a customer login: the ready page offers a login only
// to a viewer who may use it.
const createLoginRoute = "POST /api/v1/session/customers";

// ---- What the form keeps between the form and the job page -------------------

// What the form holds: the WordPress fields, the website type, and for a PHP
// site whether it gets a database and that database user's password. quota_mib
// is the disk limit as typed, in GB: diskMiB() makes the number that is sent.
// plan: "" for none, which a reseller cannot choose. customer: the reseller's
// customer it is for, or "".
type FormField = WordPressField | "database_password" | "plan" | "customer";
interface FormValues extends WordPressInput { kind: WebsiteKind; app: string; quota_mib: string; database: "none" | "create"; database_password: string; plan: string; customer: string }
type Draft = Omit<FormValues, "admin_password" | "database_password">;
const draftKey = "sifruno-new-website-draft";
const emptyDraft: Draft = { kind: "wordpress", app: "", domain: "", title: "", admin_user: "", admin_email: "", php_version: defaultPhpVersion, quota_mib: "", database: "none", plan: "", customer: "" };

// Set by "Back to the form" on a failed setup, read once by the form. Never
// holds a password.
let retryDraft: Draft | undefined;

// Older drafts may predate the website type, the disk limit or the customer.
type Later = "kind" | "app" | "database" | "quota_mib" | "plan" | "customer";
// The disk limit is kept as disk_gb, so that a number an earlier panel kept
// in MB is not read as GB.
type StoredDraft = Omit<Draft, Later> & Partial<Pick<Draft, Later>> & { disk_gb?: string };
function validDraft(value: unknown): value is StoredDraft {
  if (typeof value !== "object" || value === null) return false;
  const record = value as Record<string, unknown>;
  return (["domain", "title", "admin_user", "admin_email", "php_version"] as const).every((key) => typeof record[key] === "string" && (record[key] as string).length <= 1000)
    && (record.disk_gb === undefined || (typeof record.disk_gb === "string" && !checkDiskGB(record.disk_gb)))
    && (record.app === undefined || (typeof record.app === "string" && /^[a-z]{0,32}$/.test(record.app)))
    && (record.kind === undefined || (websiteKinds as readonly unknown[]).includes(record.kind))
    && (record.plan === undefined || (typeof record.plan === "string" && /^([0-9a-f]{32})?$/.test(record.plan)))
    && (record.customer === undefined || (typeof record.customer === "string" && record.customer.length <= 32))
    && (record.database === undefined || record.database === "none" || record.database === "create");
}

// The non-secret fields are kept for this tab only, so "Back to the form"
// still works after a reload of the progress page.
function saveDraft(jobId: string, draft: Draft) {
  const { kind, app, domain, title, admin_user, admin_email, php_version, quota_mib, database, plan, customer } = draft;
  try { sessionStorage.setItem(draftKey, JSON.stringify({ jobId, kind, app, domain, title, admin_user, admin_email, php_version, disk_gb: quota_mib, database, plan, customer })); }
  catch { /* Optional: private windows can refuse storage; the form then keeps only the domain. */ }
}
function loadDraft(jobId: string): Draft | undefined {
  try {
    const value: unknown = JSON.parse(sessionStorage.getItem(draftKey) ?? "null");
    if (!validDraft(value) || (value as { jobId?: unknown }).jobId !== jobId) return undefined;
    const { kind = "wordpress", app = "", domain, title, admin_user, admin_email, php_version, disk_gb: quota_mib = "", database = "none", plan = "", customer = "" } = value;
    return { kind, app, domain, title, admin_user, admin_email, php_version, quota_mib, database, plan, customer };
  } catch { return undefined; /* Unreadable or refused storage: start from the job's domain. */ }
}
function forgetDraft() {
  try { sessionStorage.removeItem(draftKey); }
  catch { /* Nothing was stored if storage is refused. */ }
}

// ---- Form -------------------------------------------------------------------

const labels: Record<FormField, string> = {
  domain: "Domain", title: "Site title", php_version: "PHP version", quota_mib: "Disk limit (GB)",
  admin_user: "Username", admin_email: "Email address", admin_password: "Password",
  database_password: "Database password", plan: "Plan", customer: "Customer",
};
// Only the fields on the form are checked, so a plan is asked for only where
// the reseller's field is.
const formChecks: Record<FormField, (value: string) => string | undefined> = {
  ...fieldChecks, quota_mib: (value) => checkDiskGB(value), database_password: checkDatabasePassword, plan: (value) => value ? undefined : "Choose a plan.", customer: () => undefined,
};
const fieldId = (name: FormField) => `nw-${name.replace("_", "-")}`;
type Control = HTMLInputElement | HTMLSelectElement;

const kindChoices: { value: WebsiteKind; title: string; description: string }[] = [
  { value: "wordpress", title: "WordPress", description: "Installed and ready to sign in to." },
  { value: "php", title: "PHP website", description: "Empty, for your own code." },
  { value: "app", title: "Another app", description: "" },
];

// One app of the list: what it is for and who publishes it.
function AppChoice({ app }: { app: ListedApp }) {
  return <Field orientation="horizontal" className="py-3">
    <RadioGroupItem value={app.id} id={`nw-app-${app.id}`} />
    <FieldContent>
      <FieldLabel htmlFor={`nw-app-${app.id}`}><span translate="no">{app.name}</span></FieldLabel>
      <FieldDescription className="text-start">{app.about} By {app.maker}.</FieldDescription>
    </FieldContent>
  </Field>;
}

// A field inside a closed fold-out is opened before the person is sent to it.
const openAround = (el: Control) => { const fold = el.closest("details"); if (fold) fold.open = true; };
// The fields that need no line under their label.
const noHint: readonly FormField[] = ["title", "admin_user"];

// Field feedback follows the browser's :user-invalid: nothing is marked until
// the person has changed a field and left it, or tried to submit. aria-invalid
// and the error link in aria-describedby follow the same state, and an error
// that appears on leaving a field is read once through one polite live region.
function useUserValidity(values: FormValues, checks: typeof formChecks) {
  // The chosen app changes some rules; the callbacks below read the latest.
  const rules = useRef(checks);
  rules.current = checks;
  const controls = useRef<Partial<Record<FormField, Control | null>>>({});
  // Used where :user-invalid is missing, and after a submit attempt.
  const edited = useRef(new Set<FormField>());
  const interacted = useRef(new Set<FormField>());
  const announced = useRef(new Set<FormField>());
  const announcedField = useRef<FormField | undefined>(undefined);
  const timer = useRef<number | undefined>(undefined);
  const [found, setErrors] = useState<Partial<Record<FormField, string>>>({});
  // What the server refused, at the field it named. It does not stop the next
  // try, which may go through: a domain can be free again.
  const [refused, setRefused] = useState<Partial<Record<FormField, string>>>({});
  const errors = { ...refused, ...Object.fromEntries(Object.entries(found).filter(([, message]) => message)) } as Partial<Record<FormField, string>>;
  const [announcement, setAnnouncement] = useState("");

  const userInvalid = (name: FormField, el: Control) => {
    let native = false;
    try { native = el.matches(":user-invalid"); } catch { native = false; /* Older browser: rely on the interaction flags below. */ }
    return native || (interacted.current.has(name) && !el.validity.valid);
  };

  const sync = useCallback((name: FormField, mode: "quiet" | "leave" | "submit") => {
    const el = controls.current[name];
    if (!el) {
      // The field left the form (the other website type): so does its error.
      setErrors((current) => current[name] === undefined ? current : { ...current, [name]: undefined });
      return;
    }
    if (mode === "submit") interacted.current.add(name);
    const invalid = mode === "submit" || userInvalid(name, el);
    const message = invalid ? (el.validationMessage || rules.current[name](el.value) || "Check this value.") : "";
    setErrors((current) => (current[name] ?? "") === message ? current : { ...current, [name]: message || undefined });
    if (invalid) {
      // After a submit the browser moves focus to the first invalid field,
      // which reads its error, so those are not announced again.
      if (mode === "submit") announced.current.add(name);
      if (mode === "leave" && !announced.current.has(name)) {
        announced.current.add(name);
        window.clearTimeout(timer.current);
        setAnnouncement("");
        announcedField.current = name;
        // Wait until the next field has been read out.
        timer.current = window.setTimeout(() => setAnnouncement(`${labels[name]}: Error: ${message}`), 500);
      }
    } else {
      announced.current.delete(name);
      if (announcedField.current === name) { window.clearTimeout(timer.current); setAnnouncement(""); announcedField.current = undefined; }
    }
  }, []);

  // The contract's rules become the fields' custom validity, so the browser's
  // own validation (and :user-invalid) applies them.
  // Only the fields on the form are checked: the other website type's are not
  // rendered, so they have no control.
  useLayoutEffect(() => {
    for (const name of Object.keys(formChecks) as FormField[]) {
      const el = controls.current[name];
      if (el) el.setCustomValidity(rules.current[name](values[name]) ?? "");
    }
    for (const name of Object.keys(formChecks) as FormField[]) sync(name, "quiet");
  }, [values, sync]);

  useEffect(() => () => window.clearTimeout(timer.current), []);

  const bind = (name: FormField) => ({
    id: fieldId(name),
    name,
    ref: (el: Control | null) => { controls.current[name] = el; },
    onBlur: () => { if (edited.current.has(name)) interacted.current.add(name); sync(name, "leave"); },
    onInvalid: () => { const el = controls.current[name]; if (el) openAround(el); sync(name, "submit"); },
    "aria-invalid": errors[name] ? ("true" as const) : ("false" as const),
    "aria-describedby": [noHint.includes(name) ? "" : `${fieldId(name)}-hint`, errors[name] ? `${fieldId(name)}-error` : ""].filter(Boolean).join(" ") || undefined,
  });
  const clearRefusal = (name?: FormField) => setRefused((current) => name === undefined ? {} : current[name] ? { ...current, [name]: undefined } : current);
  const markEdited = (name: FormField) => { edited.current.add(name); clearRefusal(name); };
  // Shows the server's words at the field and goes there; false when the form
  // has no such field.
  const refuse = (name: string | undefined, message: string) => {
    const el = name === undefined ? null : controls.current[name as FormField];
    if (!el || !message) return false;
    flushSync(() => setRefused({ [name as FormField]: message }));
    openAround(el);
    el.focus();
    return true;
  };
  return { errors, announcement, bind, markEdited, clearRefusal, refuse };
}

// The design system's field error. Not an alert: the form's live region
// reads an error once, after the person has left the field.
function FieldProblem({ name, message }: { name: FormField; message?: string }) {
  if (!message) return null;
  return <FieldError id={`${fieldId(name)}-error`}><span className="sr-only">Error: </span>{message}</FieldError>;
}

// The WordPress admin's email field: what the address is for, and the
// Email page's own sentence for this reader that the email may not arrive
// (websiteEmail in email-page.ts). A field's description is read with the
// field on every focus, so it holds two short sentences and no link: a link
// would be read each time, and leaving the form loses every entry. The
// website's Overview links to the Email page.
const emailHint = (view: "admin" | "customer") => `WordPress sends password resets to this address. ${websiteEmail[view].notSent}`;

function Hint({ name, children }: { name: FormField; children: ReactNode }) {
  return <FieldDescription id={`${fieldId(name)}-hint`} className="text-start">{children}</FieldDescription>;
}

export function NewWebsite() {
  const { viewer } = useShell();
  return viewer.restricted ? <MakerGate>{(maker) => <WebsiteForm maker={maker} />}</MakerGate> : <WebsiteForm />;
}

// maker: what a reseller chooses from; an admin's form has none.
function WebsiteForm({ maker }: { maker?: Maker }) {
  const navigate = useNavigate();
  const { viewer } = useShell();
  const hostName = useHostName();
  const forCustomer = useForCustomer();
  // Only a viewer who may make customer logins is told it goes back to one.
  const customer = forCustomer && viewer.can(createLoginRoute) ? forCustomer : undefined;
  // Read without side effects here (StrictMode calls initialisers twice);
  // the handoff is cleared in the effect below.
  const [restored] = useState(() => Boolean(retryDraft));
  const [values, setValues] = useState<FormValues>(() => ({ ...emptyDraft, ...retryDraft, admin_password: "", database_password: "" }));
  // With one plan there is nothing to choose. A plan or a customer that is
  // not there any more is taken out of what "Back to the form" brought back.
  const only = maker?.plans.length === 1 ? maker.plans[0].id : "";
  const plan = maker && !maker.plans.some((p) => p.id === values.plan) ? only : values.plan;
  const forTheirs = maker && !maker.customers?.some((c) => c.username === values.customer) ? "" : values.customer;
  if (plan !== values.plan || forTheirs !== values.customer) setValues({ ...values, plan, customer: forTheirs });
  const [showPassword, setShowPassword] = useState(false);
  const [showDatabasePassword, setShowDatabasePassword] = useState(false);
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  // The apps the server offers, read when "Another app" is chosen.
  const isApp = values.kind === "app";
  const loadApps = useCallback((signal: AbortSignal) => getWebsiteApps({ signal }), []);
  const apps = useRead<ListedApp[]>(undefined, loadApps, "The list of apps could not be loaded.", isApp);
  const app = isApp ? apps.data?.find((a) => a.id === values.app) ?? apps.data?.[0] : undefined;
  const leastQuota = Math.max(defaultQuotaMiB, app?.min_disk_mib ?? 0);
  const checks: typeof formChecks = app ? { ...formChecks, ...appChecks(app), quota_mib: (value) => checkDiskGB(value, leastQuota, app.name) } : formChecks;
  const { errors, announcement, bind, markEdited, clearRefusal, refuse } = useUserValidity(values, checks);
  const wordpress = values.kind === "wordpress";
  const php_site = values.kind === "php";
  // A reseller's plan can leave databases out; an admin has every tool.
  const noDatabases = Boolean(maker?.plans.find((p) => p.id === plan)?.tools_off.includes("databases"));
  const withDatabase = php_site && !noDatabases && values.database === "create";
  // What signs in at the end, for the field's words; a PHP site has none.
  const signsIn = wordpress ? "WordPress" : app?.name;

  useEffect(() => { retryDraft = undefined; }, []);

  // The Site title follows the Domain until the person types their own.
  const [ownTitle, setOwnTitle] = useState(() => Boolean(retryDraft?.title));
  // The PHP version follows the server's status until the person picks
  // one; "Back to the form" brings back the one they picked.
  const php = useNewSitePhp();
  const [phpChosen, setPhpChosen] = useState(() => Boolean(retryDraft));
  useEffect(() => {
    if (!php.status) return;
    const status = php.status;
    setValues((current) => {
      const version = settlePhp(current.php_version, phpChosen, phpVersions, status, defaultPhpVersion);
      return version === current.php_version ? current : { ...current, php_version: version };
    });
  }, [php.status, phpChosen]);
  // An app runs on fewer versions than the server offers.
  const offered: readonly string[] = app ? app.php_versions : phpVersions;
  useEffect(() => {
    if (!app) return;
    setValues((current) => app.php_versions.includes(current.php_version) ? current
      : { ...current, php_version: settlePhp(current.php_version, false, app.php_versions, php.status, app.php_versions[0]) });
  }, [app, php.status]);
  const allPhp = phpOptions(offered, php.status);
  const phpChoices = maker ? installedOnly(allPhp) : allPhp;
  const phpChoice = phpChoices.find((choice) => choice.version === values.php_version);
  const change = (name: FormField, value: string) => {
    markEdited(name);
    if (name === "title") setOwnTitle(true);
    if (name === "php_version") setPhpChosen(true);
    setValues((current) => ({ ...current, [name]: value, ...(name === "domain" && !ownTitle ? { title: value } : {}) }));
  };
  // Leaving with entries asks first; a successful create leaves on purpose.
  const entered = Boolean(values.domain || values.quota_mib || values.admin_user || values.admin_email || values.admin_password || values.database_password);
  const [created, setCreated] = useState(false);
  useLeaveGuard(entered && !created, "Leave without creating the website? Your entries are lost.");
  // Choosing a type or the database keeps every entry, so switching back
  // and forth loses nothing; only the fields of the chosen type are sent.
  const choose = (name: "kind" | "app" | "database", value: unknown) => {
    if (name === "app" && typeof value === "string") setValues((current) => ({ ...current, app: value }));
    if (name === "kind" && (websiteKinds as readonly unknown[]).includes(value)) setValues((current) => ({ ...current, kind: value as WebsiteKind }));
    if (name === "database" && (value === "none" || value === "create")) setValues((current) => ({ ...current, database: value }));
  };

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || (isApp && !app)) return;
    // checkValidity marks each wrong field (its error shows under it) with no
    // browser bubble. Skip fieldsets, which also match :invalid.
    if (!event.currentTarget.checkValidity()) {
      const first = event.currentTarget.querySelector<Control>("input:invalid, select:invalid");
      if (first) { openAround(first); first.focus(); }
      return;
    }
    setBusy(true);
    setProblem(undefined);
    clearRefusal();
    // A plan gives the disk limit, so a typed one is left out.
    const plan = values.plan || undefined;
    const options = { plan, customer: values.customer || undefined };
    const input = { ...values, quota_mib: plan ? "" : diskMiB(values.quota_mib) };
    try {
      const job = input.kind === "php"
        ? await createPhpSite({ domain: input.domain, php_version: input.php_version, quota_mib: input.quota_mib, database: withDatabase ? "create" : "none", database_password: withDatabase ? input.database_password : "" }, options)
        : app ? await createAppSite({ ...input, app: app.id }, app, options) : await createWordPressSite(input, options);
      // saveDraft copies the non-secret fields only.
      saveDraft(job.id, { ...input, quota_mib: plan ? "" : values.quota_mib, app: app?.id ?? "" });
      flushSync(() => setCreated(true));
      setValues((current) => ({ ...current, admin_password: "", database_password: "" }));
      await navigate({ to: "/websites/jobs/$jobId", params: { jobId: job.id }, search: forCustomerSearch(customer) });
    } catch (error) {
      setCreated(false);
      setBusy(false);
      const what = "The website was not created.";
      const refusal = maker ? makerProblem(error, what, "create", hostName) : problemFrom(error, what);
      if (!refuse(refusedField(error), refusal.why)) setProblem(refusal);
    }
  };

  const diskHere = !maker && !values.plan;
  // What More options holds now, so that it need not be opened to be read.
  const rare = [phpChoice?.label ?? `PHP ${values.php_version}`, diskHere ? `${(!errors.quota_mib && values.quota_mib) || diskGB(leastQuota)} GB of disk` : ""].filter(Boolean).join(", ");
  const about = kindChoices.find((choice) => choice.value === values.kind)?.description;

  return <div className={column} data-testid="new-website">
    {customer && <Alert variant="info" data-testid="new-website-for-customer">
      <UserRoundPlus aria-hidden="true" />
      <AlertTitle className="wrap-anywhere">This website is for the new customer <bdi translate="no">{customer}</bdi></AlertTitle>
      <AlertDescription>When it is ready, you go back to New customer to finish.</AlertDescription>
    </Alert>}
    {maker && <p className="text-sm text-muted-foreground tabular-nums" data-testid="maker-allowance">{maker.line}</p>}
    {restored && <Alert variant="info">
      <Info aria-hidden="true" />
      <AlertTitle>Your entries are back, except the passwords</AlertTitle>
    </Alert>}
    <section className={panel}>
      <h2 id="nw-form-heading" className="sr-only">Website details</h2>
      <form method="post" onSubmit={(event) => void submit(event)} noValidate data-testid="new-website-form">
        <FieldGroup className="gap-6">
          <div className="flex flex-col gap-2" data-testid="website-type">
            <span id="nw-kind-legend" className="text-sm font-semibold text-foreground">Website type</span>
            <RadioGroup variant="segmented" name="kind" aria-labelledby="nw-kind-legend" aria-describedby="nw-kind-about" value={values.kind} onValueChange={(value) => choose("kind", value)} className="w-full">
              {/* The label keeps each choice findable by its field id; it takes no room of its own. */}
              {kindChoices.map((choice) => <label key={choice.value} htmlFor={`nw-kind-${choice.value}`} className="contents">
                <RadioGroupItem id={`nw-kind-${choice.value}`} value={choice.value} className="min-w-0 flex-1 px-2">{choice.title}</RadioGroupItem>
              </label>)}
            </RadioGroup>
            <div id="nw-kind-about" className="text-sm text-muted-foreground empty:hidden">{about}</div>
          </div>
          {isApp && <FieldSet data-testid="app-choice">
            <FieldLegend id="nw-app-legend" variant="label">App</FieldLegend>
            {apps.problem && !apps.data && <ProblemAlert problem={apps.problem} onRetry={apps.retry} testId="apps-unread" />}
            {!apps.data && !apps.problem && <Skeleton className="h-40 w-full" />}
            {apps.data && <RadioGroup name="app" aria-labelledby="nw-app-legend" value={app?.id ?? ""} onValueChange={(value) => choose("app", value)} className="gap-0 divide-y divide-border">
              {apps.data.map((choice) => <AppChoice key={choice.id} app={choice} />)}
            </RadioGroup>}
            {app && <FieldDescription className="text-start" data-testid="app-updates">Installs {app.name} {app.version}. The panel does not update it: use {app.name}’s own admin pages.</FieldDescription>}
          </FieldSet>}
          <Field data-invalid={errors.domain ? true : undefined}>
            <FieldLabel htmlFor={fieldId("domain")}>{labels.domain}</FieldLabel>
            <Hint name="domain">Without http://, such as example.com</Hint>
            <Input {...bind("domain")} className="user-invalid:border-destructive" type="text" inputMode="url" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} maxLength={253} required
              value={values.domain} onChange={(e) => change("domain", e.target.value.trim().toLowerCase())} />
            <FieldProblem name="domain" message={errors.domain} />
          </Field>
          {(wordpress || app?.site_name) && <Field data-invalid={errors.title ? true : undefined}>
            <FieldLabel htmlFor={fieldId("title")}>{wordpress ? labels.title : "Site name"}</FieldLabel>
            <Input {...bind("title")} className="user-invalid:border-destructive" type="text" autoComplete="off" required
              value={values.title} onChange={(e) => change("title", e.target.value)} />
            <FieldProblem name="title" message={errors.title} />
          </Field>}
          {php_site && !noDatabases && <div className="flex flex-col gap-4" data-testid="database-choice">
            <label className="flex w-fit items-start gap-3 text-sm font-medium text-foreground pointer-coarse:min-h-11">
              <Checkbox className="translate-y-0.5" checked={withDatabase} onCheckedChange={(checked) => choose("database", checked ? "create" : "none")} />
              <span>Create a database</span>
            </label>
            {withDatabase && <Field data-invalid={errors.database_password ? true : undefined}>
              <FieldLabel htmlFor={fieldId("database_password")}>{labels.database_password}</FieldLabel>
              <Hint name="database_password">12 to 128 characters. Keep it: the panel does not.</Hint>
              <div className="flex gap-2">
                <Input {...bind("database_password")} className="min-w-0 flex-1 user-invalid:border-destructive" type={showDatabasePassword ? "text" : "password"} autoComplete="new-password" autoCapitalize="none" autoCorrect="off" spellCheck={false} required
                  value={values.database_password} onChange={(e) => change("database_password", e.target.value)} />
                <ShowSecret shown={showDatabasePassword} onToggle={setShowDatabasePassword} controls={fieldId("database_password")} what="database password" />
              </div>
              <FieldProblem name="database_password" message={errors.database_password} />
            </Field>}
          </div>}
          {maker
            ? <OwnPlanChoice control={bind("plan")} plans={maker.plans} value={values.plan} onChange={(value) => change("plan", value)}><FieldProblem name="plan" message={errors.plan} /></OwnPlanChoice>
            : <PlanChoice id="nw-plan" value={values.plan} onChange={(plan) => setValues((current) => ({ ...current, plan }))} none="The server’s usual limits. The disk limit is under More options." disabled={busy} />}
          {maker?.customers && maker.customers.length > 0 && <Field data-invalid={errors.customer ? true : undefined}>
            <FieldLabel htmlFor={fieldId("customer")}>{labels.customer} (optional)</FieldLabel>
            <Hint name="customer">They can open the website when it is ready.</Hint>
            <NativeSelect {...bind("customer")} className="max-w-full" autoComplete="off" value={values.customer} onChange={(e) => change("customer", e.target.value)} data-testid="for-customer">
              <NativeSelectOption value="">No customer yet</NativeSelectOption>
              {maker.customers.map((c) => <NativeSelectOption key={c.username} value={c.username}>{c.name ? `${c.username} (${c.name})` : c.username}</NativeSelectOption>)}
            </NativeSelect>
            <FieldProblem name="customer" message={errors.customer} />
          </Field>}
          {maker?.unread && <ProblemAlert problem={maker.unread.problem} onRetry={maker.unread.retry} retrying={maker.unread.retrying} testId="for-customer-unread" />}
          {signsIn && <div className="border-t border-border pt-4"><FieldSet className="gap-6">
            <FieldLegend className="mb-6">{signsIn} sign-in</FieldLegend>
            <Field data-invalid={errors.admin_user ? true : undefined}>
              <FieldLabel htmlFor={fieldId("admin_user")}>{labels.admin_user}</FieldLabel>
              <Input {...bind("admin_user")} className="user-invalid:border-destructive" type="text" autoComplete="username" autoCapitalize="none" autoCorrect="off" spellCheck={false} maxLength={60} required
                value={values.admin_user} onChange={(e) => change("admin_user", e.target.value)} />
              <FieldProblem name="admin_user" message={errors.admin_user} />
            </Field>
            <Field data-invalid={errors.admin_email ? true : undefined}>
              <FieldLabel htmlFor={fieldId("admin_email")}>{labels.admin_email}</FieldLabel>
              {wordpress
                ? <Hint name="admin_email"><span data-testid="admin-email-hint">{emailHint(maker ? "customer" : "admin")}</span></Hint>
                : <Hint name="admin_email">{websiteEmail[maker ? "customer" : "admin"].notSent}</Hint>}
              <Input {...bind("admin_email")} className="user-invalid:border-destructive" type="email" autoComplete="email" autoCapitalize="none" autoCorrect="off" spellCheck={false} maxLength={100} required
                value={values.admin_email} onChange={(e) => change("admin_email", e.target.value)} />
              <FieldProblem name="admin_email" message={errors.admin_email} />
            </Field>
            <Field data-invalid={errors.admin_password ? true : undefined}>
              <FieldLabel htmlFor={fieldId("admin_password")}>{labels.admin_password}</FieldLabel>
              <Hint name="admin_password">12 to 128 characters. The panel does not keep it.</Hint>
              <div className="flex gap-2">
                <Input {...bind("admin_password")} className="min-w-0 flex-1 user-invalid:border-destructive" type={showPassword ? "text" : "password"} autoComplete="new-password" autoCapitalize="none" autoCorrect="off" spellCheck={false} required
                  value={values.admin_password} onChange={(e) => change("admin_password", e.target.value)} />
                <ShowSecret shown={showPassword} onToggle={setShowPassword} controls={fieldId("admin_password")} />
              </div>
              <FieldProblem name="admin_password" message={errors.admin_password} />
            </Field>
          </FieldSet></div>}
          {/* A reseller with no PHP version to choose has to see why, and anyone that the installed ones could not be checked. */}
          <Disclosure testId="new-website-more" open={phpChoices.length === 0 || php.checkFailed || undefined} bodyClassName="max-w-full gap-6 ps-0 pt-2 text-foreground"
            label={<>More options <span className="text-muted-foreground">({rare})</span></>}>
            <Field data-invalid={errors.php_version ? true : undefined}>
              <FieldLabel htmlFor={fieldId("php_version")}>{labels.php_version}</FieldLabel>
              <Hint name="php_version"><span data-testid="php-version-hint">{app && phpChoice?.state === "installed" && !php.checkFailed ? `${app.name} runs on this version.` : maker ? installedHint(phpChoices, php.checkFailed, values.kind === "wordpress" ? "wordpress" : "php", contactHost(hostName)) : phpHint(phpChoice, php.checkFailed, values.kind === "wordpress" ? "wordpress" : "php")}</span></Hint>
              {/* Each option names its state, so the choice reads out complete. */}
              <NativeSelect {...bind("php_version")} className="max-w-full" autoComplete="off" required
                value={values.php_version} onChange={(e) => change("php_version", e.target.value)} data-testid="php-version-select">
                {phpChoices.map((choice) => <NativeSelectOption key={choice.version} value={choice.version} disabled={choice.disabled} data-state={choice.state}>{choice.label}</NativeSelectOption>)}
              </NativeSelect>
              <FieldProblem name="php_version" message={errors.php_version} />
            </Field>
            {diskHere && <Field data-invalid={errors.quota_mib ? true : undefined}>
              <FieldLabel htmlFor={fieldId("quota_mib")}>{labels.quota_mib}</FieldLabel>
              <Hint name="quota_mib">Leave empty for {diskGB(leastQuota)} GB.</Hint>
              <Input {...bind("quota_mib")} className="max-w-32 tabular-nums user-invalid:border-destructive" type="text" inputMode="decimal" autoComplete="off" placeholder={diskGB(leastQuota)}
                value={values.quota_mib} onChange={(e) => change("quota_mib", e.target.value.trim())} />
              <FieldProblem name="quota_mib" message={errors.quota_mib} />
            </Field>}
          </Disclosure>
          {problem && <ProblemAlert problem={problem} testId="new-website-problem" />}
          <div className="flex flex-wrap items-center gap-3">
            {/* Stays focusable while busy, so focus is not lost and a second press does nothing. */}
            <Button type="submit" size="lg" disabled={busy} focusableWhenDisabled data-testid="create-website">
              {busy && <progress className="wizard-spinner" aria-hidden="true" />}
              {busy ? "Creating…" : "Create website"}
            </Button>
            {customer
              ? <Link to="/customers" search={newCustomerSearch({ username: customer })} className={linkButton("ghost", "lg")} data-testid="cancel-to-new-customer">Back to New customer</Link>
              : <Link to="/websites" className={linkButton("ghost", "lg")}>Cancel</Link>}
          </div>
        </FieldGroup>
      </form>
      <div aria-live="polite" className="sr-only" data-testid="field-announcer">{announcement}</div>
    </section>
  </div>;
}

// ---- Job progress and result --------------------------------------------------

// "stopped": a step still marked running on a job that has ended, for example
// one interrupted by a panel restart.
type ShownState = StepState | "stopped";
const stepLabels: Record<ShownState, string> = { pending: "Waiting", running: "In progress", done: "Done", failed: "Failed", undone: "Undone", skipped: "Skipped", stopped: "Stopped" };
function StepIcon({ state }: { state: ShownState }) {
  // The state is written for every step, so icons are decorative.
  if (state === "running") return <progress className="wizard-spinner translate-y-0.5 text-primary" aria-hidden="true" />;
  const Icon = { pending: Circle, done: CircleCheck, failed: CircleX, undone: Undo2, skipped: CircleMinus, stopped: CircleMinus }[state];
  const tone = state === "done" ? "text-success" : state === "failed" ? "text-destructive" : "text-muted-foreground";
  return <Icon className={`size-4 shrink-0 translate-y-0.5 ${tone}`} aria-hidden="true" />;
}

// One list, one line a step. The icon says done, running and waiting; the
// other states are also written out.
const plain: readonly ShownState[] = ["pending", "running", "done"];
function StepList({ steps, ended }: { steps: JobStep[]; ended: boolean }) {
  // role="list" keeps list semantics in Safari once list markers are removed.
  return <ol role="list" aria-label="Steps" className="flex flex-col gap-3" data-testid="job-steps">
    {steps.map((step) => {
      const state: ShownState = ended && step.state === "running" ? "stopped" : step.state;
      return <li key={step.name} aria-current={state === "running" ? "step" : undefined} data-state={state} className="flex items-start gap-3 text-sm">
        <StepIcon state={state} />
        <div className="min-w-0 flex-1">
          <span className={state === "running" ? "font-semibold text-foreground" : state === "pending" || state === "skipped" ? "text-muted-foreground" : "text-foreground"}>{step.title}</span>
          <span className={plain.includes(state) ? "sr-only" : state === "failed" ? "text-destructive" : "text-muted-foreground"}> · {stepLabels[state]}</span>
          {step.message && <div className="break-words text-muted-foreground">{step.message}</div>}
          {step.technical && <TechnicalDetails className="mt-1">{step.technical}</TechnicalDetails>}
        </div>
      </li>;
    })}
  </ol>;
}

// The job's facts; with result, what the finished site has.
function JobFacts({ job, result }: { job: WebsiteJob; result?: JobResult }) {
  const { viewer } = useShell();
  const fact = "text-muted-foreground", value = "text-foreground";
  return <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-2 text-sm" data-testid="job-facts">
    {/* The heading names the domain, except where it says what failed. */}
    {job.state === "failed" && <><dt className={fact}>Domain</dt><dd className={`break-words ${value}`}><bdi translate="no">{job.domain}</bdi></dd></>}
    <dt className={fact}>Website type</dt><dd className={`wrap-anywhere ${value}`} data-testid="job-kind">{job.app?.name ?? (job.kind === "php" ? "PHP website" : "WordPress")}{job.copy_of && <>, a test copy of <bdi translate="no">{job.copy_of.domain}</bdi></>}</dd>
    {job.for && viewer.restricted && job.for.customer && <><dt className={fact}>For your customer</dt><dd className={`wrap-anywhere ${value}`} data-testid="job-for-customer"><bdi translate="no">{job.for.customer}</bdi></dd></>}
    {job.for && !viewer.restricted && <><dt className={fact}>Asked for by</dt><dd className={`wrap-anywhere ${value}`} data-testid="job-made-for">{madeFor(job.for)}</dd></>}
    <dt className={fact}>Hosting account</dt><dd className={value} data-testid="job-username">{job.username ? <code>{job.username}</code> : "Chosen in the first step"}</dd>
    {!result && <><dt className={fact}>Started</dt><dd className={value}>{dateLabel(job.created_at)}</dd></>}
    {result && job.kind === "wordpress" && <><dt className={fact}>WordPress version</dt><dd className={value} data-testid="job-wordpress-version">{result.wordpress_version}</dd></>}
    {result && job.app && <><dt className={fact}>Version installed</dt><dd className={value} data-testid="job-app-version">{job.app.version}</dd></>}
    {result && job.kind === "php" && <>
      {job.php_version && <><dt className={fact}>PHP version</dt><dd className={value} data-testid="job-php-version">{job.php_version}</dd></>}
      <dt className={fact}>Database</dt>
      <dd className={value} data-testid="job-database">{result.database ? <><code>{result.database}</code>, with the user <code>{result.database}</code> and the password you chose</> : "None"}</dd>
    </>}
  </dl>;
}

// Where a PHP site's files go and how to put them there. SFTP signs in with
// a key only, since the account's password is locked; the key is added under
// SFTP access on the website's Files page.
// The end of New website, while the website has no certificate: how to
// point its domain here, with this server's address from the website's
// read. A link to its Domains and SSL page when the read failed.
function PointNewDomain({ domain, accountId }: { domain: string; accountId?: string }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const { address, names } = usePointTo(accountId);
  return <Disclosure testId="point-new-domain" bodyClassName="max-w-full ps-0 text-foreground" label={<span data-testid="set-up-dns"><DnsWords words={dnsTitle(domain)} /></span>}>
    <DnsHelp id="dns-help" domain={domain} names={names} address={address} admin={!viewer.restricted} hostName={hostName} />
    {address.state === "unread" && accountId && <Link to="/websites/sites/$accountId/domains" params={{ accountId }} className="mt-2 inline-flex text-primary underline underline-offset-4 hover:decoration-2 pointer-coarse:min-h-11 pointer-coarse:items-center" data-testid="dns-help-domains-tab">Domains and SSL</Link>}
  </Disclosure>;
}

function UploadFiles({ job }: { job: WebsiteJob }) {
  if (usePlanToolsOff().includes("files")) return null;
  const placeholder = job.steps.find((step) => step.name === "placeholder");
  return <div className="flex flex-col gap-2 text-sm" data-testid="upload-files">
    <div className="text-foreground">Put your files in <code translate="no">public_html</code>; <code translate="no">index.php</code> or <code translate="no">index.html</code> is the start page.</div>
    {placeholder?.message && <p className="text-sm" data-testid="placeholder-message">{placeholder.message}</p>}
    <Disclosure label="Upload with SFTP">
      <div>To this server as <code translate="no" data-testid="sftp-username">{job.username}</code>, with an SSH key you add under {job.result?.account_id ? <Link to="/websites/sites/$accountId/files" params={{ accountId: job.result.account_id }} hash="sftp-access" className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="sftp-access-link">SFTP access on the Files page</Link> : "SFTP access on the website's Files page"}.</div>
    </Disclosure>
  </div>;
}

const notFound: Problem = { what: "This website setup was not found.", why: "The address does not point to a website setup.", next: "Check the address, or start again from New website.", technical: "job id in the address is not 32 lowercase hex characters; nothing was requested", status: 404 };

export function WebsiteJob({ jobId }: { jobId: string }) {
  const { revision, setPageResource, viewer } = useShell();
  const canGiveLogin = viewer.can(createLoginRoute);
  // A reseller, or an admin who views the panel as it.
  const reseller = viewer.restricted, makes = !reseller || makesWebsites(viewer.session);
  const hostName = useHostName();
  const words = useRef(hostName);
  words.current = hostName;
  const forCustomer = useForCustomer();
  const customer = canGiveLogin ? forCustomer : undefined;
  const navigate = useNavigate();
  const badId = !validJobId(jobId);
  const [job, setJob] = useState<WebsiteJob>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(!badId);
  const [loadedAt, setLoadedAt] = useState<Date>();
  // The admin's username the form sent, to say it once the website is ready.
  // Only this tab's kept entries have it, and they are forgotten then.
  const [signIn, setSignIn] = useState<{ jobId: string; user: string }>();
  const { attempt, retry, settle } = useRetry();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const wordPressClick = useWordPressAdminClick();
  const toolsOff = useReadToolsOff(reseller ? job?.result?.account_id : undefined);

  // Poll every 2 s while the job runs and stop once it has ended. A failed
  // read is retried after 5 s unless it cannot succeed by waiting (signed out,
  // refused, not found).
  useEffect(() => {
    if (badId) return;
    let live = true;
    let timer: number | undefined;
    const controller = new AbortController();
    const poll = async () => {
      setLoading(true);
      try {
        const next = await getWebsiteJob(jobId, { signal: controller.signal });
        if (!live) return;
        setJob(next); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); settle();
        if (next.state === "running") timer = window.setTimeout(() => void poll(), 2000);
        else if (next.state === "succeeded") {
          const user = loadDraft(jobId)?.admin_user;
          if (user) setSignIn({ jobId, user });
          forgetDraft();
        }
      } catch (error) {
        if (!live) return;
        const what = "The setup progress could not be loaded.";
        const found = reseller ? makerProblem(error, what, "read", words.current) : problemFrom(error, what);
        setProblem(found); setLoading(false); settle();
        if (found.status === 0 || found.status === 429 || found.status >= 500) timer = window.setTimeout(() => void poll(), 5000);
      }
    };
    void poll();
    return () => { live = false; window.clearTimeout(timer); controller.abort(); };
  }, [badId, jobId, revision, attempt, reseller, settle]);

  useEffect(() => {
    setPageResource("website-job", { data: job, loading: loading && !job, error: problem?.what, loadedAt });
  }, [job, loading, problem, loadedAt, setPageResource]);

  const view = badId ? "missing" : job ? job.state : problem ? "problem" : "loading";
  // A website move has its own page, with the comparison and the cutover.
  useEffect(() => {
    if (job?.kind === "migration") void navigate({ to: "/websites/move/$jobId", params: { jobId: job.id }, replace: true });
  }, [job, navigate]);
  // Each change of view (progress, result, failure) starts at its heading.
  useEffect(() => { if (view !== "loading") headingRef.current?.focus(); }, [view]);

  // "Back to the form" is a link; on the way it hands the form the entries.
  const keepEntries = () => {
    if (!job) return;
    retryDraft = loadDraft(job.id) ?? { ...emptyDraft, app: job.app?.id ?? "", kind: job.kind === "migration" ? "wordpress" : job.kind, domain: job.domain, customer: job.for?.customer ?? "" };
  };
  const heading = (children: ReactNode) => <h2 id="job-heading" ref={headingRef} tabIndex={-1} className="break-words outline-none">{children}</h2>;

  if (view === "loading") return <div className={column} role="status" aria-label="Loading the setup progress">
    <Skeleton className="h-36 w-full" /><Skeleton className="h-52 w-full" /><span className="sr-only">Loading the setup progress</span>
  </div>;

  if (!job) {
    const shown = badId ? notFound : problem ?? notFound;
    return <section className={column} data-testid="job-problem">
      <Alert variant="destructive">
        <CircleAlert aria-hidden="true" />
        <AlertTitle className="text-base">{heading(shown.what)}</AlertTitle>
        <AlertDescription className="flex flex-col gap-3">
          <Explanation problem={shown} />
          <TechnicalDetails>{shown.technical}</TechnicalDetails>
          <div className="flex flex-wrap gap-2">
            {!badId && <RetryButton size="default" onRetry={retry} />}
            {makes ? <Link to="/websites/new" className={linkButton("default")}>New website</Link> : <Link to="/websites" className={linkButton("default")}>Go to Websites</Link>}
          </div>
        </AlertDescription>
      </Alert>
    </section>;
  }

  const { done, total } = jobProgress(job);
  const running = job.steps.findIndex((step) => step.state === "running");
  // A failed read while the setup goes on: a warning, since the setup itself
  // has not failed and the page keeps asking.
  const readProblem = problem && <Alert variant="warning" role="status" data-testid="job-read-problem">
    <CircleAlert aria-hidden="true" />
    <AlertTitle>{problem.what}</AlertTitle>
    <AlertDescription className="flex flex-col gap-3">
      <Explanation problem={problem} />
      <TechnicalDetails>{problem.technical}</TechnicalDetails>
      <RetryButton className="w-fit" onRetry={retry}>Try again now</RetryButton>
    </AlertDescription>
  </Alert>;

  // A reseller's website is ready once it is on its list, a moment after the
  // last step.
  const handingOver = reseller && done === total ? "Putting the website on your list…" : "";
  if (job.state === "running") return <section className={`${panel} ${column} gap-6`} data-testid="job-running">
    <div className="flex flex-col gap-1">
      {heading(job.copy_of ? <>Making the test copy <bdi translate="no">{job.domain}</bdi></> : <>Creating <bdi translate="no">{job.domain}</bdi></>)}
      {job.copy_of
        ? <p className="text-sm" data-testid="job-copy-of">This takes a few minutes, longer for a large website. You can leave this page; the copy goes on. <bdi translate="no" className="wrap-anywhere">{job.copy_of.domain}</bdi> stays up and is not changed.</p>
        : <p className="text-sm">This takes a few minutes. You can leave this page; the setup goes on.</p>}
      <p className="text-sm text-foreground tabular-nums" data-testid="job-progress">{done} of {total} steps done</p>
    </div>
    {handingOver && <p className="text-sm text-foreground" data-testid="job-handing-over">{handingOver}</p>}
    {readProblem}
    <StepList steps={job.steps} ended={false} />
    <div className="border-t border-border pt-4"><JobFacts job={job} /></div>
    {/* Announces each new step once; the visible list carries the same text. */}
    <div role="status" className="sr-only">{running >= 0 ? `Step ${running + 1} of ${total}: ${job.steps[running].title}.` : handingOver}</div>
  </section>;

  if (job.state === "succeeded" && job.result) {
    const result = job.result;
    const secure = usesHttps(result);
    // Why the website has no certificate yet, as the "ssl" step said it.
    const reason = secure ? "" : httpReason(job);
    const reasonDetail = secure ? "" : httpReasonDetail(job);
    const php = job.kind === "php";
    const app = job.app, copyOf = job.copy_of;
    // Whose a reseller's website is: for itself with the next step, for an
    // admin only when nobody got it.
    const whose = reseller && job.for ? whoseNow(job.for) : undefined;
    const mayGive = Boolean(whose?.give && result.account_id) && !viewer.session?.view_as;
    // The one main button: the next thing to do. Without HTTPS the domain does
    // not point here yet, so the new website's own links do not open.
    const upload = php && !toolsOff.includes("files");
    const lead = customer || mayGive ? "" : !secure || !result.account_id || (php && !upload) ? "manage" : php ? "files" : "admin";
    const signsInAs = !php && signIn?.jobId === job.id ? signIn.user : "";
    return <PlanToolsOff.Provider value={toolsOff}><section className={`${panel} ${column}`} data-testid="job-succeeded" data-kind={job.kind}>
      <div className="flex items-start gap-3">
        <CircleCheck className="size-6 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />
        <div className="flex min-w-0 flex-col gap-1">
          {heading(<><bdi translate="no">{job.domain}</bdi> is ready</>)}
          <p className="text-sm wrap-anywhere" data-testid="site-protocol">{php ? "The PHP website is live" : copyOf ? <>It is a test copy of <bdi translate="no">{copyOf.domain}</bdi></> : `${app?.name ?? "WordPress"} is installed`}, {secure ? "with HTTPS." : "on http for now."}</p>
          {reason && <p className="text-sm text-muted-foreground" data-testid="http-reason">{reason}</p>}
          {reasonDetail && <TechnicalDetails className="mt-1">{reasonDetail}</TechnicalDetails>}
        </div>
      </div>
      {!php && <p className="text-sm wrap-anywhere text-foreground" data-testid="job-sign-in">{copyOf ? <>Sign in with the same username and password as on <bdi translate="no">{copyOf.domain}</bdi>.</> : signsInAs
        ? <>Sign in as <bdi translate="no" className="font-semibold">{signsInAs}</bdi> with the password you chose.</>
        : job.for && !viewer.restricted ? "Whoever made it chose the username and password." : "Sign in with the username and password you chose."}</p>}
      {/* With HTTPS working, the domain already points here. */}
      {!secure && <PointNewDomain domain={job.domain} accountId={result.account_id} />}
      {customer && result.account_id && <Alert variant="info" data-testid="continue-new-customer-note">
        <UserRoundPlus aria-hidden="true" />
        <AlertTitle className="wrap-anywhere">Next: <bdi translate="no">{customer}</bdi>'s login</AlertTitle>
        <AlertDescription className="flex flex-col items-start gap-2">
          <div>This website was made for the new customer <bdi translate="no">{customer}</bdi>. Continue to give them a login to it and get their setup link.</div>
          <Link to="/customers" search={newCustomerSearch({ website: result.account_id, username: customer })} className={linkButton("default")} data-testid="continue-new-customer"><span className="min-w-0 wrap-anywhere">Continue with <bdi translate="no">{customer}</bdi>'s login</span><ArrowRight data-icon="inline-end" className="rtl:rotate-180" aria-hidden="true" /></Link>
        </AlertDescription>
      </Alert>}
      {whose && <Alert variant="info" data-testid="website-whose">
        <UserRoundPlus aria-hidden="true" />
        <AlertTitle className="wrap-anywhere">{whose.title}</AlertTitle>
        <AlertDescription className="flex flex-col items-start gap-2 wrap-anywhere">
          <div>{whose.text}</div>
          {mayGive && <Link to="/customers" search={giveSearch(result.account_id)} className={linkButton("default")} data-testid="give-to-customer">Give it to a customer<ArrowRight data-icon="inline-end" className="rtl:rotate-180" aria-hidden="true" /></Link>}
        </AlertDescription>
      </Alert>}
      {copyOf && <Alert variant="info" data-testid="job-copy-facts">
        <Info aria-hidden="true" />
        <AlertTitle>Before you try things on the copy</AlertTitle>
        <AlertDescription className="flex flex-col gap-2 wrap-anywhere">
          <div>{heldOnCopy}</div>
          <div>{stillGoesOut}</div>
          <div>{notPutLive}</div>
        </AlertDescription>
      </Alert>}
      {!reseller && copyOf?.note && <Alert variant="warning" data-testid="job-copy-note">
        <CircleAlert aria-hidden="true" />
        <AlertTitle>Not everybody who has the website has the copy</AlertTitle>
        <AlertDescription className="wrap-anywhere">{copyOf.note}</AlertDescription>
      </Alert>}
      {!reseller && job.for?.given === "nobody" && <Alert variant="warning" data-testid="website-nobodys">
        <CircleAlert aria-hidden="true" />
        <AlertTitle>No customer has this website</AlertTitle>
        <AlertDescription className="wrap-anywhere">{job.for.why}</AlertDescription>
      </Alert>}
      <div className="flex flex-wrap gap-2">
        {!php && <a href={result.admin_url} target="_blank" rel="noopener noreferrer" className={linkButton(lead === "admin" ? "default" : "outline")} data-testid="open-admin"
          onClick={result.account_id ? wordPressClick({ account_id: result.account_id, domain: job.domain, kind: job.kind, plan: { tools_off: toolsOff } }, result.admin_url) : undefined}>
          {app ? "Open admin" : "WordPress admin"}<ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
        </a>}
        {upload && result.account_id && <Link to="/websites/sites/$accountId/files" params={{ accountId: result.account_id }} search={{ path: "public_html" }} className={linkButton(lead === "files" ? "default" : "outline")} data-testid="open-files">Upload files</Link>}
        <a href={result.url} target="_blank" rel="noopener noreferrer" className={linkButton("outline")} data-testid="open-site">
          {app ? "Open" : "Open website"}<ExternalLink data-icon="inline-end" className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
        </a>
        {result.account_id
          ? <Link to="/websites/sites/$accountId" params={{ accountId: result.account_id }} className={linkButton(lead === "manage" ? "default" : "outline")} data-testid="manage-new-website">Manage this website<ArrowRight data-icon="inline-end" className="rtl:rotate-180" aria-hidden="true" /></Link>
          : <Link to="/websites" className={linkButton(lead === "manage" ? "default" : "outline")} data-testid="go-to-websites">Go to Websites<ArrowRight data-icon="inline-end" className="rtl:rotate-180" aria-hidden="true" /></Link>}
        {/* The other end of New customer: a login for the website just made. */}
        {canGiveLogin && !customer && !copyOf && result.account_id && <Link to="/customers" search={newCustomerSearch({ website: result.account_id })} className={linkButton("ghost")} data-testid="give-customer-login">
          <UserRoundPlus data-icon="inline-start" aria-hidden="true" />Give a customer a login to it
        </Link>}
      </div>
      <div className="flex flex-col gap-4 border-t border-border pt-4">
        <JobFacts job={job} result={result} />
        {php && <UploadFiles job={job} />}
        {app && <p className="text-sm" data-testid="app-after">The panel does not update {app.name}: use its own admin pages.{app.id === "nextcloud" && <> People’s files are in <code translate="no">nextcloud-data</code> in the website’s home folder; backups include them.</>}</p>}
      </div>
    </section></PlanToolsOff.Provider>;
  }

  // Failed (or ended without a usable result).
  const error = job.error ?? { step: "", what: "The website was not created.", why: "A setup step failed and the job stopped.", next: `Go back to the form and try again. If it fails again, ${reseller ? `contact ${hostLabel(hostName)}` : "check the Sifruno service log"}.`, technical: "" };
  const undone = job.steps.some((step) => step.state === "undone");
  // A website that was made and is on nobody's list is not made again: its
  // domain is in use now.
  const again = makes && job.for?.given !== "nobody";
  return <section className={column} data-testid="job-failed">
    <Alert variant="destructive">
      <CircleX aria-hidden="true" />
      <AlertTitle className="text-base">{heading(error.what || "The website was not created.")}</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-3">
        <Explanation problem={error} />
        {undone && <div>Steps marked Undone were removed again.</div>}
        <TechnicalDetails>
          <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-4 gap-y-1">
            {error.step && <><dt>Step</dt><dd>{error.step}</dd></>}
            <dt>Job</dt><dd>{job.id}</dd>
            {error.technical && <><dt>Detail</dt><dd className="whitespace-pre-wrap">{error.technical}</dd></>}
          </dl>
        </TechnicalDetails>
        {!again && <Link to="/websites" className={`${linkButton("outline")} w-fit`} data-testid="go-to-websites">Go to Websites</Link>}
        {again && job.copy_of && <Link to="/websites/sites/$accountId" params={{ accountId: job.copy_of.account_id }} hash="test-copy" className={`${linkButton("default")} w-fit`} data-testid="back-to-source"><ArrowLeft data-icon="inline-start" className="rtl:rotate-180" aria-hidden="true" /><span className="min-w-0 wrap-anywhere">Back to <bdi translate="no">{job.copy_of.domain}</bdi></span></Link>}
        {again && !job.copy_of && <div className="flex flex-wrap items-center gap-3">
          <Link to="/websites/new" search={forCustomerSearch(customer)} onClick={keepEntries} className={linkButton("default")} data-testid="back-to-form"><ArrowLeft data-icon="inline-start" className="rtl:rotate-180" aria-hidden="true" />Back to the form</Link>
          <span>Your entries are kept, except the password.</span>
        </div>}
      </AlertDescription>
    </Alert>
    {readProblem}
    <div className={`${panel} flex flex-col gap-4`}>
      <StepList steps={job.steps} ended />
      <div className="border-t border-border pt-4"><JobFacts job={job} /></div>
    </div>
  </section>;
}
