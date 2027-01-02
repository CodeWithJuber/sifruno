import { useCallback, useEffect, useLayoutEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { cn } from "cn";
import { ExternalLink, Plus, Trash2, TriangleAlert } from "lucide-react";
import { InstallerSteps } from "@/components/command-line";
import { CopyButton } from "@/BackupParts";
import { Disclosure } from "@/components/disclosure";
import { PanelTrustNote } from "@/components/panel-trust-note";
import { PageActions } from "@/components/page-actions";
import { ProblemAlert } from "@/components/problem-alert";
import { ShowSecret } from "@/components/show-secret";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { checkConfirmName, checkConnectionLimit, checkDatabaseChoice, checkPassword, checkSuffix, connectionDetails, databasesFor, fullName, phpMyAdminNotSetUp, suffixLimit, madeFor, madeForLabel } from "@/lib/databases-api";
import type { MadeFor, NameKind, NewDatabaseUser, SiteDatabase } from "@/lib/databases-api";
import { panelNameSetUp } from "@/lib/dns-help";
import { hostLabel } from "@/lib/your-host";
import { usePageTitle } from "@/hooks/use-product-name";
import { useShell } from "@/shell/context";
import { usePlanRoom } from "@/websites/plan-tools";
import { useHostName } from "@/websites/state";
import type { Announcer, Problem } from "@/websites/state";
import { useSiteDatabases } from "@/websites/use-site-databases";
import type { DeleteTarget } from "@/websites/use-site-databases";
import { ActionMenu, BusyButton, Outcome } from "./WebsitesPage";

// One website's Databases, in one card: the databases with the users that
// reach each, what an app is told to connect, and the users with what they
// reach. New database makes the user with it, as one job; New user, a new
// password and Delete each open a dialog, and Delete asks for the name to
// be typed.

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
  return <div className="flex items-stretch" dir="ltr">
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
    <ShowSecret shown={shown} onToggle={setShown} controls={field.id} />
  </div>;
}

const passwordHint = "12 to 128 characters. Save it now: the panel cannot show it again.";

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

// The database, and by default a user of the same name that can use it: two
// requests, the database first. Both are checked here before either is sent.
function NewDatabaseDialog({ open, onOpenChange, username, busy, problem, announcer, onCreate }: { open: boolean; onOpenChange: (open: boolean) => void; username: string; busy: boolean; problem?: Problem; announcer: Announcer; onCreate: (suffix: string, password?: string) => void }) {
  const [values, setValues] = useState({ suffix: "", password: "" });
  const [withUser, setWithUser] = useState(true);
  useEffect(() => { if (open) { setValues({ suffix: "", password: "" }); setWithUser(true); } }, [open]);
  const checkName = (value: string) => checkSuffix("database", username, value) ?? (withUser ? checkSuffix("user", username, value) : undefined);
  const checkUserPassword = (value: string) => withUser ? checkPassword(value) : undefined;
  const { errors, bind, markEdited, fieldId } = useUserValidity("new-database", { suffix: { label: "Name", check: checkName }, password: { label: "Password", check: checkUserPassword } }, values, announcer);
  const change = (name: keyof typeof values, value: string) => { markEdited(name); setValues((current) => ({ ...current, [name]: value })); };
  return <FormDialog open={open} onOpenChange={onOpenChange} busy={busy} title="New database" problem={problem} problemId="new-database-problem" testId="new-database-dialog"
    submit={withUser ? "Create database and user" : "Create database"} busyLabel="Creating…" onSubmit={() => { if (!checkName(values.suffix) && !checkUserPassword(values.password)) onCreate(values.suffix, withUser ? values.password : undefined); }}>
    <Field data-invalid={errors.suffix ? true : undefined}>
      <FieldLabel htmlFor={fieldId("suffix")}>Name</FieldLabel>
      <SuffixInput field={bind("suffix")} username={username} kind="database" value={values.suffix} onChange={(suffix) => change("suffix", suffix)} />
      <Hint id={fieldId("suffix")}>Lowercase letters, digits or _{values.suffix && <> · <code translate="no" data-testid="new-database-full-name">{fullName(username, values.suffix)}</code></>}</Hint>
      <FieldProblem id={fieldId("suffix")} message={errors.suffix} />
    </Field>
    <label className="flex items-start gap-2 text-sm text-foreground">
      <Checkbox className="mt-0.5" checked={withUser} onCheckedChange={(next) => setWithUser(next === true)} data-testid="new-database-with-user" />
      <span>Also make a user with the same name, for the app that uses it</span>
    </label>
    {withUser && <Field data-invalid={errors.password ? true : undefined}>
      <FieldLabel htmlFor={fieldId("password")}>Password for the user</FieldLabel>
      <PasswordInput field={bind("password")} value={values.password} onChange={(password) => change("password", password)} />
      <Hint id={fieldId("password")}>{passwordHint}</Hint>
      <FieldProblem id={fieldId("password")} message={errors.password} />
    </Field>}
  </FormDialog>;
}

// What the New user form starts with. left: the database that was just made,
// whose user was not.
interface UserStart { database?: string; suffix?: string; password?: string; left?: boolean }

function NewUserDialog({ start, onClose, username, databases: listed, busy, problem, announcer, onCreate }: { start?: UserStart; onClose: () => void; username: string; databases: SiteDatabase[]; busy: boolean; problem?: Problem; announcer: Announcer; onCreate: (form: NewDatabaseUser) => void }) {
  const { viewer } = useShell();
  const open = start !== undefined;
  // A database made a moment ago is offered before the list has read it.
  const made = start?.database;
  const databases = made && !listed.some((database) => database.name === made) ? [...listed, { name: made, users: [] }] : listed;
  // With one database it is chosen; with more, the person picks, as full
  // access to the wrong one (WordPress's, say) is worth a choice.
  const first = made ?? (databases.length === 1 ? databases[0].name : "");
  const startSuffix = start?.suffix ?? "", startPassword = start?.password ?? "";
  const [values, setValues] = useState({ suffix: "", password: "", database: first, connections: "" });
  useEffect(() => { if (open) setValues({ suffix: startSuffix, password: startPassword, database: first, connections: "" }); }, [open, first, startSuffix, startPassword]);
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
  return <FormDialog open={open} onOpenChange={(next) => { if (!next) onClose(); }} busy={busy} title="New database user"
    description={start?.left ? <>The database <code translate="no">{made}</code> was made. Its user was not.</> : "It gets full access to one database."} problem={problem} problemId="new-user-problem" testId="new-user-dialog"
    submit="Create user" busyLabel="Creating…" onSubmit={submit}>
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
      <NativeSelect {...bind("database")} aria-describedby={errors.database ? `${fieldId("database")}-error` : undefined} className="w-full" autoComplete="off" required value={values.database} onChange={(e) => change("database", e.target.value)}>
        <NativeSelectOption value="">Choose a database</NativeSelectOption>
        {databases.map((database) => <NativeSelectOption key={database.name} value={database.name}>{database.name}</NativeSelectOption>)}
      </NativeSelect>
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
          <FieldLabel htmlFor={fieldId("confirm")}><span>Type <code className="wrap-anywhere" translate="no">{target?.name}</code> to confirm</span></FieldLabel>
          <Input {...bind("confirm")} aria-describedby={errors.confirm ? `${fieldId("confirm")}-error` : undefined} className="font-mono user-invalid:border-destructive" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" required
            value={values.confirm} onChange={(e) => { markEdited("confirm"); setValues({ confirm: e.target.value }); }} />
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

// What an app's configuration asks for. A choice shows only where there is
// one to make.
function ConnectionDetails({ databases, wanted, onWanted }: { databases: SiteDatabase[]; wanted: string; onWanted: (name: string) => void }) {
  const [user, setUser] = useState("");
  const reachable = databases.filter((item) => item.users.length > 0);
  const database = reachable.find((item) => item.name === wanted) ?? reachable[0];
  if (!database) return <div className="text-sm text-muted-foreground">No user can reach a database yet. Make a user to connect an app.</div>;
  const username = database.users.includes(user) ? user : database.users[0];
  const text = connectionDetails(database, username)!;
  return <div className="flex min-w-0 flex-col gap-3">
    {(reachable.length > 1 || database.users.length > 1) && <div className="flex flex-wrap gap-3">
      {reachable.length > 1 && <Field className="w-full sm:w-64">
        <FieldLabel htmlFor="app-database">Database</FieldLabel>
        <NativeSelect id="app-database" className="w-full" value={database.name} onChange={event => { onWanted(event.target.value); setUser(""); }}>
          {reachable.map(item => <NativeSelectOption key={item.name} value={item.name}>{item.name}</NativeSelectOption>)}
        </NativeSelect>
      </Field>}
      {database.users.length > 1 && <Field className="w-full sm:w-64">
        <FieldLabel htmlFor="app-user">Database user</FieldLabel>
        <NativeSelect id="app-user" className="w-full" value={username} onChange={event => setUser(event.target.value)}>
          {database.users.map(value => <NativeSelectOption key={value} value={value}>{value}</NativeSelectOption>)}
        </NativeSelect>
      </Field>}
    </div>}
    <div className="flex flex-wrap items-start gap-x-10 gap-y-3">
      <pre dir="ltr" translate="no" className="m-0 min-w-0 text-start font-mono text-sm leading-relaxed whitespace-pre-wrap text-foreground select-all wrap-anywhere" data-testid="app-connection">{text}</pre>
      <CopyButton key={text} text={text} label="Copy details" testId="copy-connection" />
    </div>
    <div className="text-sm text-muted-foreground">The password is the one set for this user.</div>
  </div>;
}

const part = "flex flex-col gap-3 py-4 md:py-5";

export function SiteDatabases({ accountId }: { accountId: string }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  const d = useSiteDatabases(accountId);
  const room = usePlanRoom("max_databases", d.data?.list.databases.length ?? 0);
  const [creating, setCreating] = useState(false);
  const [newUser, setNewUser] = useState<UserStart>();
  // The name of a database and its user while both are being made, then what
  // was made, until the next action.
  const [pairing, setPairing] = useState(false);
  const [pair, setPair] = useState("");
  const [wanted, setWanted] = useState("");
  const [passwordFor, setPasswordFor] = useState<string>();
  const [target, setTarget] = useState<DeleteTarget>();
  const headingRef = useRef<HTMLHeadingElement>(null);
  const usersHeading = useRef<HTMLHeadingElement>(null);

  const domain = d.data?.site.domain;
  usePageTitle("Databases", domain);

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
  const downloadFailure = d.failed("download");
  const needsSetup = failure && phpMyAdminNotSetUp(failure);
  // A change worked: close its dialog and move to the list it changed.
  const done = (list: HTMLHeadingElement | null) => (ok: boolean) => {
    if (!ok) return;
    setCreating(false); setNewUser(undefined); setPasswordFor(undefined); setTarget(undefined);
    window.requestAnimationFrame(() => list?.focus());
  };
  const reset = () => { setPair(""); d.reset(); };
  const create = async (suffix: string, password?: string) => {
    const name = fullName(username, suffix);
    setPairing(password !== undefined);
    if (await d.createDatabase(suffix)) {
      if (password === undefined) done(headingRef.current)(true);
      else if (await d.createUser({ name_suffix: suffix, password, database: name })) { setPair(name); setWanted(name); done(headingRef.current)(true); }
      // The database is there: finish its user in the user's own form, which
      // shows why it was not made.
      else { setCreating(false); setNewUser({ database: name, suffix, password, left: true }); }
    }
    setPairing(false);
  };
  const openUser = (database?: string) => { reset(); setNewUser({ database }); };

  return <div className="flex w-full flex-col gap-4" data-testid="site-databases" data-account-id={site.account_id}>
    {d.problem && <ProblemAlert problem={{ ...d.problem, next: `${d.problem.next} The lists are from the last successful read.` }} onRetry={d.reload} testId="databases-problem" />}
    <PageActions>
      {hasDatabases && <BusyButton variant="outline" busy={d.busy === "phpmyadmin"} busyLabel="Opening phpMyAdmin…" onClick={() => { setPair(""); void d.openPhpMyAdmin(); }} data-testid="open-phpmyadmin">
        <ExternalLink className="rtl:-scale-x-100" aria-hidden="true" />Open phpMyAdmin<span className="sr-only"> (opens in a new tab)</span>
      </BusyButton>}
      <Button disabled={room?.full} onClick={() => { reset(); setCreating(true); }} data-testid="open-new-database"><Plus data-icon="inline-start" aria-hidden="true" />New database</Button>
    </PageActions>
    <div className={`${panel} divide-y divide-border px-4 md:px-6`}>
      <section id="database-list" className={`${part} scroll-mt-20`} aria-labelledby="databases-list-heading">
        <h2 id="databases-list-heading" ref={headingRef} tabIndex={-1} className="sr-only outline-none" data-testid="databases-heading">This website's databases</h2>
        {room && <p className="text-sm text-muted-foreground wrap-anywhere" data-testid="plan-room">{room.words}</p>}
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
        {downloadFailure && <ProblemAlert problem={downloadFailure} testId="download-problem" />}
        {d.busy === "download" && <div className="text-sm text-muted-foreground" data-testid="download-starting">Starting the download…</div>}
        {!creating && !newUser && !passwordFor && !target && <Outcome text={pair && d.notice ? `Created the database ${pair} and a user of the same name. Connect your app with the details below.` : d.notice} testId="databases-notice" />}
        {!hasDatabases
          ? <div className="text-sm text-muted-foreground" data-testid="databases-empty">No databases yet. An app such as a shop or a blog keeps its content in one.</div>
          : <ul role="list" aria-labelledby="databases-list-heading" className="flex flex-col divide-y divide-border" data-testid="databases-list">
            {list.databases.map((database) => {
              const made = madeFor(username, database.name, kind);
              return <li key={database.name} className="flex items-center gap-3 py-2 first:pt-0 last:pb-0" data-testid="database-row" data-name={database.name}>
                <div className="flex min-w-0 flex-1 flex-col gap-1">
                  <code className="text-sm font-medium wrap-anywhere text-foreground" translate="no">{database.name}</code>
                  <span className="text-sm text-muted-foreground wrap-anywhere">
                    {made && <>{madeForLabel[made]} · </>}
                    <span data-testid="database-users">{database.users.length === 0 ? "No user yet" : <>{database.users.length === 1 ? "User" : "Users"}: <bdi translate="no">{database.users.join(", ")}</bdi></>}</span>
                  </span>
                </div>
                <ActionMenu label={`Actions for the database ${database.name}`} testId="database-actions" actions={[
                  { label: "Download database", onClick: () => { reset(); void d.download(database.name); }, testId: "download-database" },
                  { label: "New user for it", onClick: () => openUser(database.name), testId: "database-new-user" },
                  { label: "Delete database", danger: true, onClick: () => { reset(); setTarget({ kind: "database", name: database.name, made }); }, testId: "delete-database" },
                ]} />
              </li>;
            })}
          </ul>}
      </section>

      {hasDatabases && <section className={part} aria-labelledby="connect-heading" data-testid="connection-details">
        <h2 id="connect-heading" className="text-base">Connect an app</h2>
        <ConnectionDetails key={accountId} databases={list.databases} wanted={wanted} onWanted={setWanted} />
      </section>}

      {(hasDatabases || list.users.length > 0) && <section id="database-users" className={`${part} scroll-mt-20`} aria-labelledby="users-list-heading">
        <div className="flex flex-wrap items-center justify-between gap-x-6 gap-y-3">
          <h2 id="users-list-heading" ref={usersHeading} tabIndex={-1} className="text-base outline-none">Database users</h2>
          {hasDatabases && <Button variant="outline" size="sm" onClick={() => openUser()} data-testid="open-new-user"><Plus data-icon="inline-start" aria-hidden="true" />New user</Button>}
        </div>
        {list.users.length === 0
          ? <div className="text-sm text-muted-foreground" data-testid="users-empty">No users yet</div>
          : <ul role="list" aria-labelledby="users-list-heading" className="flex flex-col divide-y divide-border" data-testid="users-list">
            {list.users.map((user) => {
              const access = databasesFor(list.databases, user.name);
              const made = madeFor(username, user.name, kind);
              return <li key={user.name} className="flex items-center gap-3 py-2 first:pt-0 last:pb-0" data-testid="user-row" data-name={user.name}>
                <div className="flex min-w-0 flex-1 flex-col gap-1">
                  <code className="text-sm font-medium wrap-anywhere text-foreground" translate="no">{user.name}</code>
                  <span className="text-sm text-muted-foreground wrap-anywhere" data-testid="user-access">{access.length === 0 ? "No database" : <>Full access to <bdi translate="no">{access.join(", ")}</bdi></>}</span>
                </div>
                <ActionMenu label={`Actions for ${user.name}`} testId="user-actions" actions={[
                  { label: "Change password", onClick: () => { reset(); setPasswordFor(user.name); }, testId: "change-password" },
                  { label: "Delete user", danger: true, onClick: () => { reset(); setTarget({ kind: "user", name: user.name, made }); }, testId: "delete-user" },
                ]} />
              </li>;
            })}
          </ul>}
      </section>}

      {hasDatabases && <div className="py-3">
        <Disclosure label="About phpMyAdmin">
          <div className="flex flex-col gap-2" data-testid="open-phpmyadmin-hint">
            <span>It opens on its own address, signed in to this website's databases only, for up to an hour.</span>
            <span data-testid="phpmyadmin-definers">Triggers, views and stored routines need this website's own database user.</span>
            <PanelTrustNote place="phpmyadmin" admin={!viewer.restricted} testId="phpmyadmin-trust" />
          </div>
        </Disclosure>
      </div>}
    </div>

    <NewDatabaseDialog open={creating} onOpenChange={setCreating} username={username} busy={d.busy === "database" || (pairing && d.busy === "user")} problem={d.failed("database")} announcer={d.announcer}
      onCreate={(suffix, password) => void create(suffix, password)} />
    <NewUserDialog start={newUser} onClose={() => setNewUser(undefined)} username={username} databases={list.databases} busy={d.busy === "user"} problem={d.failed("user")} announcer={d.announcer}
      onCreate={(form) => void d.createUser(form).then(done(usersHeading.current))} />
    <PasswordDialog user={passwordFor} made={passwordFor === undefined ? undefined : madeFor(username, passwordFor, kind)} onClose={() => setPasswordFor(undefined)} busy={d.busy === `password:${passwordFor}`}
      problem={passwordFor ? d.failed(`password:${passwordFor}`) : undefined} announcer={d.announcer} onSave={(password) => { if (passwordFor) void d.changePassword(passwordFor, password).then(done(usersHeading.current)); }} />
    <DeleteDialog target={target} onClose={() => setTarget(undefined)} busy={d.busy === "delete"} problem={d.failed("delete")} announcer={d.announcer}
      onDelete={(typed) => { if (target) void d.remove(target, typed).then(done(target.kind === "database" ? headingRef.current : usersHeading.current)); }} />
    <div aria-live="polite" className="sr-only" data-testid="databases-announcer">{d.announcement}</div>
  </div>;
}
