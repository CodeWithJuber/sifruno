import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { cn } from "cn";
import { Database, ExternalLink, Eye, EyeOff, Plus, Trash2, TriangleAlert, UserRound } from "lucide-react";
import { InstallerSteps } from "@/components/command-line";
import { CopyButton } from "@/BackupParts";
import { PanelTrustNote } from "@/components/panel-trust-note";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { checkConfirmName, checkConnectionLimit, checkDatabaseChoice, checkPassword, checkSuffix, connectionDetails, databasesFor, fullName, phpMyAdminNotSetUp, suffixLimit, madeFor, madeForLabel } from "@/lib/databases-api";
import type { MadeFor, NameKind, NewDatabaseUser, SiteDatabase } from "@/lib/databases-api";
import { panelNameSetUp } from "@/lib/dns-help";
import { hostLabel } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useHostName } from "@/websites/state";
import type { Announcer, Problem } from "@/websites/state";
import { useSiteDatabases } from "@/websites/use-site-databases";
import type { DeleteTarget } from "@/websites/use-site-databases";
import { ActionMenu, BusyButton, Outcome } from "./WebsitesPage";

// One website's Databases: open phpMyAdmin, the databases with the users
// that reach each, and the users with what they reach. New database, New
// user, a new password and Delete each open a dialog; Delete asks for the
// name to be typed.

const panel = "rounded-lg border border-border bg-card";

// ---- Field feedback -----------------------------------------------------------

type Check = (value: string) => string | undefined;
type Control = HTMLInputElement | HTMLSelectElement;
interface FieldSpec { label: string; check: Check }

// Field feedback follows the browser's :user-invalid: nothing is marked until
// the person has changed a field and left it, or tried to submit. The submit
// button stays enabled; the browser moves focus to the first invalid field.
function useUserValidity<F extends string>(form: string, fields: Record<F, FieldSpec>, values: Record<F, string>, announcer: Announcer) {
  const controls = useRef<Partial<Record<F, Control | null>>>({});
  const edited = useRef(new Set<F>());
  const interacted = useRef(new Set<F>());
  const announced = useRef(new Set<F>());
  const spec = useRef(fields);
  spec.current = fields;
  const [errors, setErrors] = useState<Partial<Record<F, string>>>({});
  const fieldId = useCallback((name: F) => `${form}-${name}`, [form]);

  const sync = useCallback((name: F, mode: "quiet" | "leave" | "submit") => {
    const el = controls.current[name];
    if (!el) return;
    if (mode === "submit") interacted.current.add(name);
    let native = false;
    try { native = el.matches(":user-invalid"); } catch { native = false; /* Older browser: rely on the interaction flags below. */ }
    const invalid = mode === "submit" || native || (interacted.current.has(name) && !el.validity.valid);
    const message = invalid ? (el.validationMessage || spec.current[name].check(el.value) || "Check this value.") : "";
    setErrors((current) => (current[name] ?? "") === message ? current : { ...current, [name]: message || undefined });
    if (invalid) {
      if (mode === "submit") announced.current.add(name);
      if (mode === "leave" && !announced.current.has(name)) {
        announced.current.add(name);
        announcer.say(fieldId(name), `${spec.current[name].label}: Error: ${message}`);
      }
    } else {
      announced.current.delete(name);
      announcer.clear(fieldId(name));
    }
  }, [announcer, fieldId]);

  useLayoutEffect(() => {
    const names = Object.keys(spec.current) as F[];
    for (const name of names) controls.current[name]?.setCustomValidity(spec.current[name].check(values[name]) ?? "");
    for (const name of names) sync(name, "quiet");
  });

  const bind = (name: F) => ({
    id: fieldId(name),
    name,
    ref: (el: Control | null) => { controls.current[name] = el; },
    onBlur: () => { if (edited.current.has(name)) interacted.current.add(name); sync(name, "leave"); },
    onInvalid: () => sync(name, "submit"),
    "aria-invalid": errors[name] ? ("true" as const) : ("false" as const),
    "aria-describedby": [`${fieldId(name)}-hint`, errors[name] ? `${fieldId(name)}-error` : ""].filter(Boolean).join(" "),
  });
  const markEdited = (name: F) => { edited.current.add(name); };
  return { errors, bind, markEdited, fieldId };
}

function FieldProblem({ id, message }: { id: string; message?: string }) {
  if (!message) return null;
  return <FieldError id={`${id}-error`}><span className="sr-only">Error: </span>{message}</FieldError>;
}

function Hint({ id, children }: { id: string; children: ReactNode }) {
  return <FieldDescription id={`${id}-hint`}>{children}</FieldDescription>;
}

type Bound = ReturnType<ReturnType<typeof useUserValidity<string>>["bind"]>;

// A name field: the hosting account's prefix, then what the person types.
function SuffixInput({ field, username, kind, value, onChange }: { field: Bound; username: string; kind: NameKind; value: string; onChange: (value: string) => void }) {
  return <div className="flex items-stretch">
    <span className="inline-flex items-center rounded-s-lg border border-e-0 border-input bg-muted px-3 font-mono text-sm text-muted-foreground" aria-hidden="true" translate="no" data-testid={`${field.id}-prefix`}>{username}_</span>
    <Input {...field} className="min-w-0 flex-1 rounded-s-none font-mono user-invalid:border-destructive" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" maxLength={suffixLimit(kind, username)} required
      value={value} onChange={(e) => onChange(e.target.value.trim().toLowerCase())} />
  </div>;
}

function PasswordInput({ field, value, onChange }: { field: Bound; value: string; onChange: (value: string) => void }) {
  const [shown, setShown] = useState(false);
  return <div className="flex gap-2">
    <Input {...field} className="min-w-0 flex-1 user-invalid:border-destructive" type={shown ? "text" : "password"} autoComplete="new-password" autoCapitalize="none" autoCorrect="off" spellCheck={false} required
      value={value} onChange={(e) => onChange(e.target.value)} />
    <Button type="button" variant="outline" className="shrink-0" aria-pressed={shown} aria-controls={field.id} onClick={() => setShown((current) => !current)}>
      {shown ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}Show<span className="sr-only"> password</span>
    </Button>
  </div>;
}

const passwordHint = "12 to 128 characters. The panel does not keep it.";

// A dialog's frame: title, a line, the fields, its problem and its buttons.
function FormDialog({ open, onOpenChange, busy, title, description, problem, problemId, submit, busyLabel, onSubmit, testId, children }: {
  open: boolean; onOpenChange: (open: boolean) => void; busy: boolean; title: ReactNode; description?: ReactNode; problem?: Problem; problemId: string;
  submit: ReactNode; busyLabel: string; onSubmit: () => void; testId: string; children: ReactNode;
}) {
  const send = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    // checkValidity marks each wrong field (its error shows under it) with no
    // browser bubble; focus goes to the first.
    if (!event.currentTarget.checkValidity()) { event.currentTarget.querySelector<HTMLElement>(":invalid")?.focus(); return; }
    onSubmit();
  };
  return <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
    <DialogContent className="sm:max-w-md" data-testid={testId}>
      <form method="post" className="contents" onSubmit={send} noValidate>
        <DialogHeader>
          <DialogTitle className="leading-snug">{title}</DialogTitle>
          {description && <DialogDescription>{description}</DialogDescription>}
        </DialogHeader>
        {children}
        {problem && <ProblemAlert problem={problem} testId={problemId} />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid={`${testId}-cancel`}>Cancel</DialogClose>
          <BusyButton type="submit" busy={busy} busyLabel={busyLabel} data-testid={`${testId}-submit`}>{submit}</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

// ---- Dialogs ------------------------------------------------------------------

function NewDatabaseDialog({ open, onOpenChange, username, busy, problem, announcer, onCreate }: { open: boolean; onOpenChange: (open: boolean) => void; username: string; busy: boolean; problem?: Problem; announcer: Announcer; onCreate: (suffix: string) => void }) {
  const [values, setValues] = useState({ suffix: "" });
  useEffect(() => { if (open) setValues({ suffix: "" }); }, [open]);
  const { errors, bind, markEdited, fieldId } = useUserValidity("new-database", { suffix: { label: "Name", check: (value) => checkSuffix("database", username, value) } }, values, announcer);
  return <FormDialog open={open} onOpenChange={onOpenChange} busy={busy} title="New database" problem={problem} problemId="new-database-problem" testId="new-database-dialog"
    submit={<><Plus aria-hidden="true" />Create database</>} busyLabel="Creating…" onSubmit={() => { if (!checkSuffix("database", username, values.suffix)) onCreate(values.suffix); }}>
    <Field data-invalid={errors.suffix ? true : undefined}>
      <FieldLabel htmlFor={fieldId("suffix")}>Name</FieldLabel>
      <SuffixInput field={bind("suffix")} username={username} kind="database" value={values.suffix} onChange={(suffix) => { markEdited("suffix"); setValues({ suffix }); }} />
      <Hint id={fieldId("suffix")}>Lowercase letters, digits or _{values.suffix && <> · <code translate="no" data-testid="new-database-full-name">{fullName(username, values.suffix)}</code></>}</Hint>
      <FieldProblem id={fieldId("suffix")} message={errors.suffix} />
    </Field>
  </FormDialog>;
}

function NewUserDialog({ open, onOpenChange, username, databases, busy, problem, announcer, onCreate }: { open: boolean; onOpenChange: (open: boolean) => void; username: string; databases: SiteDatabase[]; busy: boolean; problem?: Problem; announcer: Announcer; onCreate: (form: NewDatabaseUser) => void }) {
  const { viewer } = useShell();
  // With one database it is chosen; with more, the person picks, as full
  // access to the wrong one (WordPress's, say) is worth a choice.
  const first = databases.length === 1 ? databases[0].name : "";
  const [values, setValues] = useState({ suffix: "", password: "", database: first, connections: "" });
  useEffect(() => { if (open) setValues({ suffix: "", password: "", database: first, connections: "" }); }, [open, first]);
  const { errors, bind, markEdited, fieldId } = useUserValidity("new-user", {
    suffix: { label: "User name", check: (value) => checkSuffix("user", username, value) },
    password: { label: "Password", check: checkPassword },
    database: { label: "Database", check: (value) => checkDatabaseChoice(databases, value) },
    connections: { label: "Connection limit", check: checkConnectionLimit },
  }, values, announcer);
  const change = (name: keyof typeof values, value: string) => { markEdited(name); setValues((current) => ({ ...current, [name]: value })); };
  const submit = () => {
    if (checkSuffix("user", username, values.suffix) || checkPassword(values.password) || checkDatabaseChoice(databases, values.database)) return;
    if (!viewer.restricted && checkConnectionLimit(values.connections)) return;
    const form: NewDatabaseUser = { name_suffix: values.suffix, password: values.password, database: values.database };
    if (!viewer.restricted && values.connections) form.max_user_connections = Number(values.connections);
    onCreate(form);
  };
  return <FormDialog open={open} onOpenChange={onOpenChange} busy={busy} title="New database user" description="It gets full access to one database." problem={problem} problemId="new-user-problem" testId="new-user-dialog"
    submit={<><Plus aria-hidden="true" />Create user</>} busyLabel="Creating…" onSubmit={submit}>
    <Field data-invalid={errors.suffix ? true : undefined}>
      <FieldLabel htmlFor={fieldId("suffix")}>User name</FieldLabel>
      <SuffixInput field={bind("suffix")} username={username} kind="user" value={values.suffix} onChange={(value) => change("suffix", value)} />
      <Hint id={fieldId("suffix")}>Lowercase letters, digits or _{values.suffix && <> · <code translate="no" data-testid="new-user-full-name">{fullName(username, values.suffix)}</code></>}</Hint>
      <FieldProblem id={fieldId("suffix")} message={errors.suffix} />
    </Field>
    <Field data-invalid={errors.password ? true : undefined}>
      <FieldLabel htmlFor={fieldId("password")}>Password</FieldLabel>
      <PasswordInput field={bind("password")} value={values.password} onChange={(value) => change("password", value)} />
      <Hint id={fieldId("password")}>{passwordHint}</Hint>
      <FieldProblem id={fieldId("password")} message={errors.password} />
    </Field>
    <Field data-invalid={errors.database ? true : undefined}>
      <FieldLabel htmlFor={fieldId("database")}>Database</FieldLabel>
      <NativeSelect {...bind("database")} className="w-full" autoComplete="off" required value={values.database} onChange={(e) => change("database", e.target.value)}>
        <NativeSelectOption value="">Choose a database</NativeSelectOption>
        {databases.map((database) => <NativeSelectOption key={database.name} value={database.name}>{database.name}</NativeSelectOption>)}
      </NativeSelect>
      <Hint id={fieldId("database")}>Only this database</Hint>
      <FieldProblem id={fieldId("database")} message={errors.database} />
    </Field>
    {!viewer.restricted && <Field data-invalid={errors.connections ? true : undefined}>
      <FieldLabel htmlFor={fieldId("connections")}>Connection limit (optional)</FieldLabel>
      <Input {...bind("connections")} inputMode="numeric" autoComplete="off" value={values.connections} onChange={(event) => change("connections", event.target.value)} />
      <Hint id={fieldId("connections")}>How many connections this user may hold at once, from 1 to 1000. Leave blank for the default: 25, or the database server's own limit if it has one.</Hint>
      <FieldProblem id={fieldId("connections")} message={errors.connections} />
    </Field>}
  </FormDialog>;
}

function PasswordDialog({ user, made, onClose, busy, problem, announcer, onSave }: { user?: string; made?: MadeFor; onClose: () => void; busy: boolean; problem?: Problem; announcer: Announcer; onSave: (password: string) => void }) {
  const [values, setValues] = useState({ password: "" });
  useEffect(() => { if (user) setValues({ password: "" }); }, [user]);
  const { errors, bind, markEdited, fieldId } = useUserValidity("change-password", { password: { label: "New password", check: checkPassword } }, values, announcer);
  return <FormDialog open={user !== undefined} onOpenChange={(open) => { if (!open) onClose(); }} busy={busy} title={<>New password for <code translate="no">{user}</code></>}
    description={made === "wordpress" ? "WordPress signs in with this user: put the new password in wp-config.php too, or the website stops working." : made === "app" ? "The website’s app signs in with this user: put the new password in its configuration file too, or the website stops working." : "Apps that use this user need the new password too."}
    problem={problem} problemId="change-password-problem" testId="change-password-dialog" submit="Save password" busyLabel="Saving…" onSubmit={() => { if (!checkPassword(values.password)) onSave(values.password); }}>
    <Field data-invalid={errors.password ? true : undefined}>
      <FieldLabel htmlFor={fieldId("password")}>New password</FieldLabel>
      <PasswordInput field={bind("password")} value={values.password} onChange={(password) => { markEdited("password"); setValues({ password }); }} />
      <Hint id={fieldId("password")}>{passwordHint}</Hint>
      <FieldProblem id={fieldId("password")} message={errors.password} />
    </Field>
  </FormDialog>;
}

const deleteCopy: Record<NameKind, { effect: string; action: string } & Record<MadeFor, string>> = {
  database: { effect: "Everything stored in it goes. Its users are kept.", wordpress: "WordPress keeps its pages, posts and settings here: the website goes down.", app: "The website’s app keeps everything here: the website goes down.", website: "If the website's code still uses it, the website goes down.", action: "Delete database" },
  user: { effect: "Apps that sign in as this user stop working. Databases are kept.", wordpress: "WordPress signs in as this user: the website goes down.", app: "The website’s app signs in as this user: the website goes down.", website: "If the website's code still signs in as this user, the website goes down.", action: "Delete user" },
};

function DeleteDialog({ target, onClose, busy, problem, announcer, onDelete }: { target?: DeleteTarget; onClose: () => void; busy: boolean; problem?: Problem; announcer: Announcer; onDelete: (typed: string) => void }) {
  const [values, setValues] = useState({ confirm: "" });
  useEffect(() => { if (target) setValues({ confirm: "" }); }, [target]);
  const copy = deleteCopy[target?.kind ?? "database"];
  const { errors, bind, markEdited, fieldId } = useUserValidity("delete-confirm", { confirm: { label: "Name", check: (value) => checkConfirmName(target?.name ?? "", value) } }, values, announcer);
  return <Dialog open={target !== undefined} onOpenChange={(open) => { if (!open && !busy) onClose(); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-md" data-testid="delete-dialog" initialFocus={() => document.getElementById(fieldId("confirm")) ?? true}>
      <form method="post" className="contents" noValidate onSubmit={(event) => { event.preventDefault(); if (!event.currentTarget.checkValidity()) { event.currentTarget.querySelector<HTMLElement>(":invalid")?.focus(); return; } if (!busy && target) onDelete(values.confirm); }} data-testid="delete-form" data-kind={target?.kind} data-name={target?.name}>
        <DialogHeader>
          <DialogTitle className="leading-snug">Delete <code className="wrap-anywhere" translate="no">{target?.name}</code>?</DialogTitle>
          <DialogDescription>{copy.effect} It cannot be undone.</DialogDescription>
        </DialogHeader>
        {target?.made && <Alert variant="warning" data-testid="delete-made-warning">
          <TriangleAlert aria-hidden="true" />
          <AlertTitle>{madeForLabel[target.made]}</AlertTitle>
          <AlertDescription className="text-start text-foreground">{copy[target.made]}</AlertDescription>
        </Alert>}
        <Field data-invalid={errors.confirm ? true : undefined}>
          <FieldLabel htmlFor={fieldId("confirm")}>Type <code className="wrap-anywhere" translate="no">{target?.name}</code> to confirm</FieldLabel>
          <Input {...bind("confirm")} className="font-mono user-invalid:border-destructive" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" required
            value={values.confirm} onChange={(e) => { markEdited("confirm"); setValues({ confirm: e.target.value }); }} />
          <Hint id={fieldId("confirm")}>Delete works once the name matches.</Hint>
          <FieldProblem id={fieldId("confirm")} message={errors.confirm} />
        </Field>
        {problem && <ProblemAlert problem={problem} testId="delete-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid="cancel-delete">Keep it</DialogClose>
          <BusyButton type="submit" variant="destructive" busy={busy} busyLabel="Deleting…" data-testid="confirm-delete"><Trash2 aria-hidden="true" />{copy.action}</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

// ---- The page -------------------------------------------------------------------

function ConnectionDetails({ databases }: { databases: SiteDatabase[] }) {
  const [name, setName] = useState("");
  const [user, setUser] = useState("");
  const database = databases.find(item => item.name === name) ?? databases.find(item => item.users.length) ?? databases[0];
  const username = database.users.includes(user) ? user : database.users[0] ?? "";
  const text = connectionDetails(database, username);
  return <div className="mt-3 flex min-w-0 flex-col gap-3">
    {databases.length > 1 && <Field>
      <FieldLabel htmlFor="app-database">Database</FieldLabel>
      <NativeSelect id="app-database" className="w-full" value={database.name} onChange={event => { setName(event.target.value); setUser(""); }}>
        {databases.map(item => <NativeSelectOption key={item.name} value={item.name}>{item.name}</NativeSelectOption>)}
      </NativeSelect>
    </Field>}
    {database.users.length > 1 && <Field>
      <FieldLabel htmlFor="app-user">Database user</FieldLabel>
      <NativeSelect id="app-user" className="w-full" value={username} onChange={event => setUser(event.target.value)}>
        {database.users.map(value => <NativeSelectOption key={value} value={value}>{value}</NativeSelectOption>)}
      </NativeSelect>
    </Field>}
    {text ? <>
      <pre dir="ltr" translate="no" className="select-all rounded-md bg-muted p-3 whitespace-pre-wrap wrap-anywhere" data-testid="app-connection">{text}</pre>
      <span className="text-muted-foreground">Use the password set for this user. The panel does not keep it.</span>
      <CopyButton key={text} text={text} label="Copy details" testId="copy-connection" />
    </> : <span>Choose New user to give an app access to this database.</span>}
  </div>;
}

export function SiteDatabases({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const d = useSiteDatabases(accountId);
  const [dialog, setDialog] = useState<"database" | "user">();
  const [passwordFor, setPasswordFor] = useState<string>();
  const [target, setTarget] = useState<DeleteTarget>();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const databasesHeading = useRef<HTMLHeadingElement>(null);
  const usersHeading = useRef<HTMLHeadingElement>(null);

  const domain = d.data?.site.domain;
  useEffect(() => {
    if (!domain) return;
    headingRef.current?.focus();
    document.title = `Databases · ${domain} · Sifruno`;
  }, [domain]);

  if (!d.data) return <div className="flex w-full flex-col gap-4" data-testid="site-databases">
    {d.problem
      ? <ProblemAlert problem={d.problem} onRetry={d.problem.status === 404 ? undefined : d.reload} testId="databases-problem" />
      : d.loading && <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true" data-testid="databases-loading"><span className="sr-only">Loading the databases…</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-28 w-full" /></div>}
    <div aria-live="polite" className="sr-only">{d.announcement}</div>
  </div>;

  const { site, list } = d.data;
  const { username, kind } = site;
  const hasDatabases = list.databases.length > 0;
  const failure = d.failed("phpmyadmin");
  const needsSetup = failure && phpMyAdminNotSetUp(failure);
  // A change worked: close its dialog and move to the list it changed.
  const done = (list: HTMLHeadingElement | null) => (ok: boolean) => {
    if (!ok) return;
    setDialog(undefined); setPasswordFor(undefined); setTarget(undefined);
    window.requestAnimationFrame(() => list?.focus());
  };
  const open = (next: "database" | "user") => { d.reset(); setDialog(next); };

  return <div className="flex w-full flex-col gap-4" data-testid="site-databases" data-account-id={site.account_id}>
    <h2 ref={headingRef} tabIndex={-1} className="sr-only outline-none" data-testid="databases-heading">Databases</h2>
    {d.problem && <ProblemAlert problem={{ ...d.problem, next: `${d.problem.next} The lists are from the last successful read.` }} onRetry={d.reload} testId="databases-problem" />}
    <div className="flex flex-wrap items-center gap-2" data-testid="phpmyadmin">
      <Button onClick={() => open("database")} data-testid="open-new-database"><Plus aria-hidden="true" />New database</Button>
      <Button variant="outline" onClick={() => open("user")} disabled={!hasDatabases} title={hasDatabases ? undefined : "Create a database first"} data-testid="open-new-user"><Plus aria-hidden="true" />New user</Button>
      <BusyButton variant="outline" busy={d.busy === "phpmyadmin"} busyLabel="Opening phpMyAdmin…" disabled={!hasDatabases} title={hasDatabases ? undefined : "Create a database first"} onClick={() => void d.openPhpMyAdmin()} data-testid="open-phpmyadmin">
        <ExternalLink className="rtl:-scale-x-100" aria-hidden="true" />Open phpMyAdmin<span className="sr-only"> (opens in a new tab)</span>
      </BusyButton>
    </div>
    {d.blocked && <Alert variant="warning" role="status" data-testid="phpmyadmin-blocked">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Your browser did not open a new tab</AlertTitle>
      <AlertDescription className="flex flex-col gap-2 text-start text-foreground">
        <div>This link signs in to phpMyAdmin once, within a minute.</div>
        <a href={d.blocked.url} target="_blank" rel="noopener noreferrer" className={cn(buttonVariants({ variant: "default" }), "w-fit")} onClick={d.clearBlocked} data-testid="phpmyadmin-link">
          <ExternalLink className="rtl:-scale-x-100" aria-hidden="true" />Open phpMyAdmin<span className="sr-only"> (opens in a new tab)</span>
        </a>
      </AlertDescription>
    </Alert>}
    {failure && <ProblemAlert problem={needsSetup && viewer.restricted ? { ...failure, next: `Ask ${hostLabel(hostName)} to set up phpMyAdmin.` } : failure} testId="phpmyadmin-problem">
      {needsSetup && !viewer.restricted && <InstallerSteps step={panelNameSetUp} testId="phpmyadmin-install" className="text-foreground" />}
    </ProblemAlert>}
    {!dialog && !passwordFor && !target && <Outcome text={d.notice} testId="databases-notice" />}

    <section className={`${panel} flex flex-col gap-3 p-4 md:p-6`} aria-labelledby="databases-list-heading">
      <div className="flex items-baseline gap-3">
        <h3 id="databases-list-heading" ref={databasesHeading} tabIndex={-1} className="outline-none">Databases</h3>
        <span className="text-sm text-muted-foreground tabular-nums" data-testid="databases-count">{list.databases.length}</span>
      </div>
      {list.databases.length === 0
        ? <Empty className="border border-dashed border-border py-8" data-testid="databases-empty">
          <EmptyHeader>
            <EmptyMedia variant="icon"><Database aria-hidden="true" /></EmptyMedia>
            <EmptyTitle>No databases yet</EmptyTitle>
            <EmptyDescription>Create one, then a user for the app that uses it.</EmptyDescription>
          </EmptyHeader>
        </Empty>
        : <ul role="list" aria-labelledby="databases-list-heading" className="flex flex-col divide-y divide-border rounded-lg border border-border" data-testid="databases-list">
          {list.databases.map((database) => {
            const made = madeFor(username, database.name, kind);
            return <li key={database.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2" data-testid="database-row" data-name={database.name}>
              <Database className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="flex flex-wrap items-center gap-2"><code className="font-medium wrap-anywhere text-foreground" translate="no">{database.name}</code>{made && <Badge variant="secondary">{madeForLabel[made]}</Badge>}</span>
                <span className="text-xs text-muted-foreground" data-testid="database-users">{database.users.length === 0 ? "No user yet" : <>Users: <span translate="no">{database.users.join(", ")}</span></>}</span>
              </div>
              <Button variant="ghost" size="icon-sm" onClick={() => { d.reset(); setTarget({ kind: "database", name: database.name, made }); }} data-testid="delete-database">
                <Trash2 aria-hidden="true" /><span className="sr-only">Delete the database {database.name}</span>
              </Button>
            </li>;
          })}
        </ul>}
      {hasDatabases && <details className="text-sm" data-testid="connection-details">
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Connect an app</summary>
        <ConnectionDetails key={accountId} databases={list.databases} />
      </details>}
    </section>

    <section className={`${panel} flex flex-col gap-3 p-4 md:p-6`} aria-labelledby="users-list-heading">
      <div className="flex items-baseline gap-3">
        <h3 id="users-list-heading" ref={usersHeading} tabIndex={-1} className="outline-none">Database users</h3>
        <span className="text-sm text-muted-foreground tabular-nums" data-testid="users-count">{list.users.length}</span>
      </div>
      {list.users.length === 0
        ? <div className="text-sm text-muted-foreground" data-testid="users-empty">{hasDatabases ? "No users yet" : "Create a database first; a user gets access to one."}</div>
        : <ul role="list" aria-labelledby="users-list-heading" className="flex flex-col divide-y divide-border rounded-lg border border-border" data-testid="users-list">
          {list.users.map((user) => {
            const access = databasesFor(list.databases, user.name);
            const made = madeFor(username, user.name, kind);
            return <li key={user.name} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2" data-testid="user-row" data-name={user.name}>
              <UserRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
              <div className="flex min-w-0 flex-1 flex-col">
                <span className="flex flex-wrap items-center gap-2"><code className="font-medium wrap-anywhere text-foreground" translate="no">{user.name}</code>{made && <Badge variant="secondary">{madeForLabel[made]}</Badge>}</span>
                <span className="text-xs text-muted-foreground" data-testid="user-access">{access.length === 0 ? "No database" : <>Full access to <span translate="no">{access.join(", ")}</span></>}</span>
              </div>
              <ActionMenu label={`Actions for ${user.name}`} testId="user-actions" actions={[
                { label: "Change password", onClick: () => { d.reset(); setPasswordFor(user.name); }, testId: "change-password" },
                { label: "Delete user", danger: true, onClick: () => { d.reset(); setTarget({ kind: "user", name: user.name, made }); }, testId: "delete-user" },
              ]} />
            </li>;
          })}
        </ul>}
    </section>

    {hasDatabases && <details className="text-sm">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">About phpMyAdmin</summary>
      <div className="mt-2 flex flex-col gap-2 text-muted-foreground" data-testid="open-phpmyadmin-hint">
        <span>It opens on its own address, signed in to this website's databases only, for up to an hour.</span>
        <span data-testid="phpmyadmin-definers">Triggers, views and stored routines need this website's own database user.</span>
        <PanelTrustNote place="phpmyadmin" admin={!viewer.restricted} testId="phpmyadmin-trust" />
      </div>
    </details>}

    <NewDatabaseDialog open={dialog === "database"} onOpenChange={(next) => setDialog(next ? "database" : undefined)} username={username} busy={d.busy === "database"} problem={d.failed("database")} announcer={d.announcer}
      onCreate={(suffix) => void d.createDatabase(suffix).then(done(databasesHeading.current))} />
    <NewUserDialog open={dialog === "user"} onOpenChange={(next) => setDialog(next ? "user" : undefined)} username={username} databases={list.databases} busy={d.busy === "user"} problem={d.failed("user")} announcer={d.announcer}
      onCreate={(form) => void d.createUser(form).then(done(usersHeading.current))} />
    <PasswordDialog user={passwordFor} made={passwordFor === undefined ? undefined : madeFor(username, passwordFor, kind)} onClose={() => setPasswordFor(undefined)} busy={d.busy === `password:${passwordFor}`}
      problem={passwordFor ? d.failed(`password:${passwordFor}`) : undefined} announcer={d.announcer} onSave={(password) => { if (passwordFor) void d.changePassword(passwordFor, password).then(done(usersHeading.current)); }} />
    <DeleteDialog target={target} onClose={() => setTarget(undefined)} busy={d.busy === "delete"} problem={d.failed("delete")} announcer={d.announcer}
      onDelete={(typed) => { if (target) void d.remove(target, typed).then(done(target.kind === "database" ? databasesHeading.current : usersHeading.current)); }} />
    <div aria-live="polite" className="sr-only" data-testid="databases-announcer">{d.announcement}</div>
  </div>;
}
