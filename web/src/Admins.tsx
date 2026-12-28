import { useCallback, useEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { Link } from "@tanstack/react-router";
import { CircleAlert, CircleCheck, KeyRound, Link2, Plus, RotateCcw, Trash2, UserRound } from "lucide-react";
import { ConfirmForm, Name, SetupLinkOnce, useOwnPasskey } from "@/components/confirm-identity";
import type { Confirm, Proof } from "@/components/confirm-identity";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Dialog, DialogContent } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { addAdmin, adminProblem, adminState, checkAdminName, linksEndToo, listAdmins, listProblem, newAdminLink, notDone, removeAdmin, resetAdmin, tokensStay, waitingAdmins } from "@/lib/admins-api";
import type { AdminList, AdminLogin, AdminSetupLink, Confirmation } from "@/lib/admins-api";
import { AuthError } from "@/lib/auth-api";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { listApiTokens } from "@/lib/tokens-api";
import { useShell } from "@/shell/context";

// This panel › Admins, a page under Security: who the admins are, and
// adding, resetting and removing the others. Each change opens one dialog
// that says what it does and asks for this admin's own password and code, or
// passkey. A setup link is shown once, in the dialog that made it, and lives
// only in that dialog's state. The base styles colour <p> outside Tailwind's
// layers, so coloured text uses div or span, as on the other new screens.

const panel = "rounded-lg border border-border bg-card";

type Action = keyof typeof notDone;

// ---- Behaviour ------------------------------------------------------------------

function useAdmins() {
  const { revision, setPageResource } = useShell();
  const [list, setList] = useState<AdminList>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    let live = true;
    setLoading(true);
    listAdmins().then(
      (next) => { if (live) { setList(next); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(listProblem(error)); setLoading(false); } },
    );
    return () => { live = false; };
  }, [revision, attempt]);
  useEffect(() => { setPageResource("admins", { data: list, loading, error: problem?.what, loadedAt }); }, [list, loading, problem, loadedAt, setPageResource]);
  return { list, problem, loading, reload: useCallback(() => setAttempt((value) => value + 1), []) };
}

// ---- Pieces ---------------------------------------------------------------------

type FormProps = { proof: Proof; csrf: string; waiting: (value: boolean) => void; onCancel: () => void };
// What every change to an admin shares: who confirms it, and how a refusal reads.
const change = (action: Action, username: string, { proof, waiting }: FormProps) =>
  ({ id: "admin", action, proof, waiting, notDone: notDone[action], problem: (error: unknown) => adminProblem(error, action, username) });

function AddForm({ admins, onLink, ...rest }: FormProps & { admins: readonly string[]; onLink: (link: AdminSetupLink) => void }) {
  const [username, setUsername] = useState("");
  const [error, setError] = useState<string>();
  const field = useRef<HTMLInputElement>(null);
  const fail = (text: string) => { setError(text); field.current?.focus(); return true; };
  const confirm: Confirm = {
    ...change("add", username, rest),
    stop: () => { const wrong = checkAdminName(username, admins); setError(undefined); return wrong ? fail(wrong) : false; },
    takes: (refusal) => refusal instanceof AuthError && (refusal.code === "username_taken" || refusal.code === "invalid_username") && fail(refusal.message),
    send: async (confirmation: Confirmation) => onLink(await addAdmin(rest.csrf, username, confirmation)),
  };
  return <ConfirmForm confirm={confirm} onCancel={rest.onCancel} title="Add an admin" label="Add admin" busyLabel="Adding…" icon={<Plus aria-hidden="true" data-icon="inline-start" />}
    description="They can do everything on this server, as you can: every website, customer, backup and setting. They can also remove you.">
    <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor="admin-username">Their username</FieldLabel>
      <FieldDescription id="admin-username-hint" className="text-start">They sign in with it. Lowercase letters, digits, dots, dashes or underscores.</FieldDescription>
      <Input id="admin-username" name="admin-username" ref={field} value={username} required maxLength={32} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no"
        aria-invalid={error ? true : undefined} aria-describedby={error ? "admin-username-hint admin-username-error" : "admin-username-hint"}
        onChange={(event) => { setUsername(event.target.value.trim().toLowerCase()); setError(undefined); }} data-testid="admin-username" />
      {error && <FieldError id="admin-username-error" data-testid="admin-username-error">{error}</FieldError>}
    </Field>
  </ConfirmForm>;
}

function LinkForm({ admin, onLink, ...rest }: FormProps & { admin: AdminLogin; onLink: (link: AdminSetupLink) => void }) {
  const u = admin.username;
  return <ConfirmForm confirm={{ ...change("setup-link", u, rest), send: async (c: Confirmation) => onLink(await newAdminLink(rest.csrf, u, c)) }} onCancel={rest.onCancel}
    title={<>New setup link for <Name>{u}</Name></>} label="Make the link" busyLabel="Making…" icon={<Link2 aria-hidden="true" data-icon="inline-start" />}
    description={admin.setup === "expired" ? "The link you sent before has run out. The new one works once, for 24 hours." : "The link you sent before stops working. The new one works once, for 24 hours."} />;
}

function ResetForm({ admin, others, onLink, keepRef, ...rest }: FormProps & { admin: AdminLogin; others: readonly string[]; onLink: (link: AdminSetupLink) => void; keepRef: RefObject<HTMLButtonElement | null> }) {
  const u = admin.username;
  return <ConfirmForm confirm={{ ...change("reset-sign-in", u, rest), send: async (c: Confirmation) => onLink(await resetAdmin(rest.csrf, u, c)) }} onCancel={rest.onCancel}
    title={<>Reset the sign-in of <Name>{u}</Name>?</>} label="Reset sign-in" busyLabel="Resetting…" danger keepRef={keepRef} icon={<RotateCcw aria-hidden="true" data-icon="inline-start" />}
    description="For an admin who lost their password or authenticator app.">
    <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-sm text-muted-foreground">
      <li>They are signed out everywhere now.</li>
      <li>Their password, authenticator app and passkeys stop working.</li>
      <li>You get a setup link to send them. They cannot sign in until they have used it.</li>
      {others.length > 0 && <li data-testid="admin-links-end">{linksEndToo} <Name>{others.join(", ")}</Name></li>}
    </ul>
  </ConfirmForm>;
}

function RemoveForm({ admin, others, onRemoved, keepRef, ...rest }: FormProps & { admin: AdminLogin; others: readonly string[]; onRemoved: (removed: AdminLogin) => void; keepRef: RefObject<HTMLButtonElement | null> }) {
  const u = admin.username;
  // undefined while they are read, or when they cannot be.
  const [tokens, setTokens] = useState<string[]>();
  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    listApiTokens({ signal: controller.signal }).then((read) => { if (live) setTokens(read.items.filter((item) => !item.expired).map((item) => item.name)); }, () => {});
    return () => { live = false; controller.abort(); };
  }, []);
  return <ConfirmForm confirm={{ ...change("remove", u, rest), send: async (c: Confirmation) => onRemoved(await removeAdmin(rest.csrf, u, c)) }} onCancel={rest.onCancel}
    title={<>Remove <Name>{u}</Name>?</>} label="Remove admin" busyLabel="Removing…" danger keep="Keep them" keepRef={keepRef} icon={<Trash2 aria-hidden="true" data-icon="inline-start" />}
    description={admin.setup === "done" ? "They are signed out everywhere now and cannot sign in again." : "Their setup link stops working, so they cannot sign in."}>
    <div className="flex flex-col gap-2 text-sm text-muted-foreground" data-testid="admin-remove-stays">
      <div>Websites, customers and backups stay as they are. So do setup links they sent to customers, until those run out.</div>
      {others.length > 0 && <div data-testid="admin-links-end">{linksEndToo} <Name>{others.join(", ")}</Name></div>}
      <div data-testid="admin-remove-tokens">{tokensStay(tokens)}{tokens && tokens.length > 0 && <> <span className="text-foreground" translate="no">{tokens.map((name, i) => <span key={name}>{i > 0 && ", "}<bdi className="wrap-anywhere">{name}</bdi></span>)}</span></>}</div>
      <Link to="/security/api-tokens" className="w-fit font-medium text-primary underline underline-offset-4">Open API tokens</Link>
    </div>
  </ConfirmForm>;
}

const tones = { ready: "success", waiting: "secondary", attention: "warning" } as const;

// One row per admin. A table from a wide container down; on a phone each
// row stacks into a short card.
function AdminTable({ list, me, onOpen }: { list: AdminList; me?: string; onOpen: (view: "setup-link" | "reset-sign-in" | "remove", admin: AdminLogin) => void }) {
  return <div className="@container">
    <table className="w-full text-sm @max-xl:block" aria-labelledby="admins-heading" data-testid="admins-list">
      <thead className="@max-xl:hidden">
        <tr className="border-b border-border text-xs text-muted-foreground">
          <th scope="col" className="h-10 px-3 text-start font-medium">Username</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Sign-in</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Added</th>
          <th scope="col" className="h-10 px-3 text-end font-medium"><span className="sr-only">Actions</span></th>
        </tr>
      </thead>
      <tbody className="@max-xl:flex @max-xl:flex-col @max-xl:gap-2">
        {list.items.map((admin) => {
          const state = adminState(admin);
          const own = admin.username === me;
          return <tr key={admin.username} className="border-b border-border last:border-0 @max-xl:flex @max-xl:flex-col @max-xl:gap-2 @max-xl:rounded-lg @max-xl:border @max-xl:p-3 @max-xl:last:border" data-testid="admin-row" data-name={admin.username} data-setup={admin.setup}>
            <th scope="row" className="px-3 py-2 text-start font-medium @max-xl:p-0">
              <span className="flex min-w-0 flex-wrap items-center gap-2"><UserRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /><Name>{admin.username}</Name>{own && <Badge variant="outline" data-testid="admin-you">You</Badge>}</span>
            </th>
            <td className="px-3 py-2 @max-xl:p-0">
              <span className="flex flex-wrap items-center gap-2"><Badge variant={tones[state.tone]} data-testid="admin-state">{state.label}</Badge>
                {admin.setup === "pending" && admin.setup_expires_at && <span className="text-muted-foreground">link works until {formatDateTime(admin.setup_expires_at)}</span>}</span>
            </td>
            <td className="px-3 py-2 text-muted-foreground tabular-nums @max-xl:p-0"><span className="@xl:hidden">Added </span><time dateTime={admin.created_at} title={formatDateTime(admin.created_at)}>{formatRelative(admin.created_at)}</time></td>
            <td className="px-3 py-2 @max-xl:p-0">
              <span className="flex flex-wrap justify-end gap-2 @max-xl:justify-start">
                {own ? <Link to="/account" className={buttonVariants({ variant: "outline", size: "sm" })} data-testid="admin-own-account">Open your Account</Link>
                  : me && <>
                    {admin.setup === "done"
                      ? <Button variant="outline" size="sm" onClick={() => onOpen("reset-sign-in", admin)} data-testid="admin-reset"><RotateCcw aria-hidden="true" data-icon="inline-start" />Reset sign-in<span className="sr-only"> of {admin.username}</span></Button>
                      : <Button variant="outline" size="sm" onClick={() => onOpen("setup-link", admin)} data-testid="admin-new-link"><Link2 aria-hidden="true" data-icon="inline-start" />New setup link<span className="sr-only"> for {admin.username}</span></Button>}
                    <Button variant="destructive" size="sm" onClick={() => onOpen("remove", admin)} data-testid="admin-remove"><Trash2 aria-hidden="true" data-icon="inline-start" />Remove<span className="sr-only"> {admin.username}</span></Button>
                  </>}
              </span>
            </td>
          </tr>;
        })}
      </tbody>
    </table>
  </div>;
}

// ---- The screen -----------------------------------------------------------------

type DialogState = { view: "add" } | { view: "setup-link" | "reset-sign-in" | "remove"; admin: AdminLogin } | { view: "shown"; link: AdminSetupLink };

export function Admins() {
  const { session } = useShell().viewer;
  const me = session?.username;
  const { list, problem, loading, reload } = useAdmins();
  const passkey = useOwnPasskey(me);
  const [dialog, setDialog] = useState<DialogState>();
  const [open, setOpen] = useState(false);
  const [round, setRound] = useState(0);
  const [notice, setNotice] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const keep = useRef<HTMLButtonElement>(null);
  // While an answer is awaited, and while a link is shown, Escape does not
  // close the dialog: the link would be lost with it.
  const waiting = useRef(false);
  // Set once a change is made: focus then goes to the list's heading, since
  // the row's buttons may be gone. Otherwise the opener gets it back.
  const afterClose = useRef<HTMLElement | null>(null);
  const show = (next: DialogState) => { afterClose.current = null; setNotice(""); setDialog(next); setRound((value) => value + 1); setOpen(true); };
  // The list is read again after every dialog: a change whose answer was
  // lost, or one another admin made meanwhile, shows then.
  const close = () => { setOpen(false); reload(); };
  const done = (text: string) => { afterClose.current = heading.current; setNotice(text); reload(); };
  const shown = (text: string) => (link: AdminSetupLink) => { done(text); setDialog({ view: "shown", link }); setRound((value) => value + 1); };

  useLeaveGuard(open && dialog?.view === "shown", "Leave this page? The setup link is shown only once.");
  const full = list ? list.items.length >= list.capacity : false;
  const ready = list?.items.filter((admin) => admin.setup === "done").length ?? 0;
  const form = me && session ? { proof: { me, passkey }, csrf: session.csrf_token, waiting: (value: boolean) => { waiting.current = value; }, onCancel: close } : undefined;
  return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="admins">
    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="admins-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-baseline gap-3">
          <h2 id="admins-heading" ref={heading} tabIndex={-1} className="outline-none">Admins</h2>
          {list && <span className="text-sm text-muted-foreground tabular-nums" data-testid="admins-count">{list.items.length} of {list.capacity}</span>}
        </div>
        {form && <Button onClick={() => show({ view: "add" })} disabled={!list || full} data-testid="admin-add"><Plus aria-hidden="true" data-icon="inline-start" />Add admin</Button>}
      </div>
      <div className="flex flex-col gap-1 text-sm text-muted-foreground" data-testid="admins-about">
        <div>An admin can do everything on this server: every website, customer, file, database, backup and setting, and add or remove the other admins. All admins are equal.</div>
        <div>For someone who looks after only some websites, <Link to="/customers" className="font-medium text-primary underline underline-offset-4">make a customer login</Link> instead.</div>
      </div>
      {!me && <Alert variant="info" data-testid="admins-key-session"><KeyRound aria-hidden="true" /><AlertTitle>Sign in with your admin username to change admins</AlertTitle><AlertDescription>This browser is signed in with the server's access key, which has no password or code to confirm a change with.</AlertDescription></Alert>}
      {full && <Alert variant="warning" data-testid="admins-full"><CircleAlert aria-hidden="true" /><AlertTitle>The panel keeps at most {list?.capacity} admins</AlertTitle><AlertDescription>Remove one that is no longer needed to add another.</AlertDescription></Alert>}
      {notice && <Alert variant="success" role="status" data-testid="admins-notice"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
      {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} The list below is from the last successful read.` } : problem} onRetry={reload} retrying={loading} testId="admins-problem" />}
      {!list
        ? loading && <div className="flex flex-col gap-3" aria-busy="true" data-testid="admins-loading"><span className="sr-only">Loading the admins…</span><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
        : <AdminTable list={list} me={me} onOpen={(view, admin) => show({ view, admin })} />}
      {me && ready === 1 && <div className="text-sm text-muted-foreground" data-testid="admins-only-one">You are the only admin who can sign in. If you lose your password or authenticator app, you need root on the server to get back in: <code className="text-foreground" translate="no">panelctl admin reset</code>. A second admin could reset your sign-in here.</div>}
    </section>

    {/* A stray click outside must not lose a link or what was typed; a closed
        dialog keeps its last content while it fades out. */}
    <Dialog open={open} disablePointerDismissal onOpenChange={(next) => { if (!next && !waiting.current && dialog?.view !== "shown") close(); }} onOpenChangeComplete={(next) => { if (!next) setDialog(undefined); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="admin-dialog"
        initialFocus={dialog?.view === "remove" || dialog?.view === "reset-sign-in" ? keep : true} finalFocus={() => afterClose.current ?? true}>
        {form && dialog?.view === "add" && <AddForm key={round} {...form} admins={list?.items.map((admin) => admin.username) ?? []} onLink={(link) => shown(`${link.username} was added. They can sign in once they have used the setup link.`)(link)} />}
        {form && dialog?.view === "setup-link" && <LinkForm key={round} {...form} admin={dialog.admin} onLink={shown(`${dialog.admin.username} has a new setup link. The one before does not work any more.`)} />}
        {form && dialog?.view === "reset-sign-in" && <ResetForm key={round} {...form} admin={dialog.admin} others={waitingAdmins(list?.items ?? [], dialog.admin.username)} keepRef={keep} onLink={shown(`The sign-in of ${dialog.admin.username} was reset. They can sign in once they have used the setup link.`)} />}
        {form && dialog?.view === "remove" && <RemoveForm key={round} {...form} admin={dialog.admin} others={waitingAdmins(list?.items ?? [], dialog.admin.username)} keepRef={keep} onRemoved={(removed) => { done(`${removed.username} was removed and signed out.`); setOpen(false); }} />}
        {dialog?.view === "shown" && <SetupLinkOnce key={round} id="admin" admin link={dialog.link} onDone={close} />}
      </DialogContent>
    </Dialog>
  </div>;
}
