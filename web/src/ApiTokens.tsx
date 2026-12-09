import { useCallback, useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { Check, CircleAlert, CircleCheck, Copy, KeyRound, LoaderCircle, Plus, Trash2 } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { checkTokenName, createApiToken, defaultExpiryDays, expiresOn, expiryChoices, listApiTokens, revokeApiToken, TokensApiError } from "@/lib/tokens-api";
import type { ApiToken, CreatedToken, TokenList } from "@/lib/tokens-api";
import { useShell } from "@/shell/context";

// This panel › API tokens, a page under Security. The tokens come first, one line each, with when each
// was last used and when it expires. New API token opens a dialog that
// makes the token and then shows it once, for a program such as the WHMCS
// module; the token lives only in that dialog's state, and the server
// cannot show it again. The base styles colour <p> outside Tailwind's
// layers, so coloured text uses div or span, as on the other new screens.

const panel = "rounded-lg border border-border bg-card";

function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof TokensApiError) return { what: error.message, why: error.why, next: error.next, technical: error.technical, status: error.status };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
}

// ---- Behaviour --------------------------------------------------------------

type Outcome<T> = { ok: true; value: T } | { ok: false; problem: Problem };

// The page's state and verbs: the token list and its loading, the last
// notice, and making and revoking a token.
function useApiTokens() {
  const { revision, setPageResource } = useShell();
  const [list, setList] = useState<TokenList>();
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const [notice, setNotice] = useState("");

  useEffect(() => {
    let live = true;
    const controller = new AbortController();
    setLoading(true);
    listApiTokens({ signal: controller.signal }).then(
      (next) => { if (live) { setList(next); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); } },
      (error: unknown) => { if (live) { setProblem(problemFrom(error, "The API tokens could not be loaded.")); setLoading(false); } },
    );
    return () => { live = false; controller.abort(); };
  }, [revision, attempt]);
  useEffect(() => {
    setPageResource("api-tokens", { data: list, loading, error: problem?.what, loadedAt });
  }, [list, loading, problem, loadedAt, setPageResource]);
  const reload = useCallback(() => setAttempt((value) => value + 1), []);

  const create = async (name: string, days: number): Promise<Outcome<CreatedToken>> => {
    try { const made = await createApiToken(name, days); setNotice(""); reload(); return { ok: true, value: made }; }
    catch (error) { return { ok: false, problem: problemFrom(error, "The token was not created.") }; }
  };
  const revoke = async (item: ApiToken): Promise<Outcome<ApiToken>> => {
    try { const revoked = await revokeApiToken(item.id); setNotice(`Revoked ${revoked.name}. Programs that used it can no longer reach the panel.`); reload(); return { ok: true, value: revoked }; }
    catch (error) { return { ok: false, problem: problemFrom(error, "The token was not revoked.") }; }
  };
  const full = list ? list.items.length >= list.capacity : false;
  return { list, problem, loading, notice, full, reload, create, revoke };
}

// ---- Pieces -----------------------------------------------------------------

// A new token, with its name and how long it works. The submit button stays
// enabled; the name is checked when left and on submit.
function NewTokenForm({ names, create, onCreated, onCancel }: { names: readonly string[]; create: (name: string, days: number) => Promise<Outcome<CreatedToken>>; onCreated: (made: CreatedToken) => void; onCancel: () => void }) {
  const taken = (value: string) => names.some((name) => name.toLowerCase() === value.toLowerCase());
  // Most panels make their first token for WHMCS.
  const [name, setName] = useState(() => taken("WHMCS") ? "" : "WHMCS");
  const [days, setDays] = useState(defaultExpiryDays);
  const [nameError, setNameError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const nameField = useRef<HTMLInputElement>(null);
  const check = (value: string) => checkTokenName(value) ?? (taken(value) ? "Another token has this name. Choose another." : undefined);
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const error = check(name);
    setNameError(error);
    if (error) { nameField.current?.focus(); return; }
    setBusy(true); setProblem(undefined);
    const outcome = await create(name, days);
    if (outcome.ok) { onCreated(outcome.value); return; }
    if (outcome.problem.status === 422 || outcome.problem.status === 409) { setNameError(outcome.problem.why); nameField.current?.focus(); }
    else setProblem(outcome.problem);
    setBusy(false);
  };
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" aria-labelledby="create-token-heading" data-testid="create-token">
    <DialogHeader>
      <DialogTitle id="create-token-heading">New API token</DialogTitle>
      <DialogDescription className="text-start">For one program, so you can revoke it alone.</DialogDescription>
    </DialogHeader>
    <Field data-invalid={nameError ? true : undefined}>
      <FieldLabel htmlFor="token-name">Name</FieldLabel>
      <FieldDescription id="api-name-hint" className="text-start">Where it is used, such as WHMCS.</FieldDescription>
      <Input id="token-name" name="token-name" ref={nameField} value={name} required autoComplete="off" spellCheck={false} maxLength={64} onFocus={(event) => event.currentTarget.select()}
        aria-invalid={nameError ? true : undefined} aria-describedby={nameError ? "api-name-hint api-name-error" : "api-name-hint"}
        onBlur={() => { if (name) setNameError(check(name)); }}
        onChange={(event) => { setName(event.target.value); if (nameError) setNameError(check(event.target.value)); }} data-testid="token-name" />
      {nameError && <FieldError id="api-name-error" data-testid="api-name-error"><span className="sr-only">Error: </span>{nameError}</FieldError>}
    </Field>
    <Field>
      <FieldLabel htmlFor="token-expiry">Works for</FieldLabel>
      <NativeSelect id="token-expiry" name="token-expiry" className="w-full" value={String(days)} onChange={(event) => setDays(Number(event.target.value))} aria-describedby="token-expiry-hint" data-testid="token-expiry">
        {expiryChoices.map((choice) => <NativeSelectOption key={choice} value={String(choice)}>{choice === 365 ? "1 year" : `${choice} days`}</NativeSelectOption>)}
      </NativeSelect>
      <FieldDescription id="token-expiry-hint" className="text-start">Until about {new Intl.DateTimeFormat(undefined, { dateStyle: "medium" }).format(expiresOn(days))}.</FieldDescription>
    </Field>
    {problem && <ProblemAlert problem={problem} testId="create-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy} data-testid="create-token-submit">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Plus aria-hidden="true" data-icon="inline-start" />}{busy ? "Creating…" : "Create token"}
      </Button>
    </DialogFooter>
  </form>;
}

// The token, shown once, in the dialog that made it. The copy result goes
// to one role="status" region beside the button, which stays enabled so a
// failed copy can be retried; if the clipboard is refused, the token is
// selected for the keyboard.
function NewTokenView({ made, onDone }: { made: CreatedToken; onDone: () => void }) {
  const [copy, setCopy] = useState<"copied" | "failed">();
  const [message, setMessage] = useState("");
  const field = useRef<HTMLInputElement>(null);
  const lastMessage = useRef("");
  const report = (ok: boolean) => {
    let next = ok ? "Copied" : "Copy failed. The token is selected: press Ctrl+C or ⌘C.";
    // VoiceOver skips a message identical to the last one.
    if (next === lastMessage.current) next += " ";
    lastMessage.current = next;
    setCopy(ok ? "copied" : "failed");
    setMessage("");
    requestAnimationFrame(() => setMessage(next));
  };
  const copyToken = async () => {
    try { await navigator.clipboard.writeText(made.token); report(true); }
    catch { field.current?.focus(); field.current?.select(); report(false); }
  };
  return <div className="grid gap-4" data-testid="new-token">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Copy the token for <bdi translate="no">{made.name}</bdi></DialogTitle>
      <DialogDescription className="text-start">The panel shows it only now. It works until {formatDateTime(made.expires_at)}.</DialogDescription>
    </DialogHeader>
    <Field>
      <FieldLabel htmlFor="new-token-value">Token</FieldLabel>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input id="new-token-value" ref={field} readOnly value={made.token} className="min-w-0 flex-1 font-mono" translate="no" spellCheck={false} autoComplete="off" autoCapitalize="none" autoCorrect="off"
          aria-describedby="new-token-hint" onFocus={(event) => event.currentTarget.select()} data-testid="new-token-value" />
        <Button type="button" variant="outline" className="min-w-24" onClick={() => void copyToken()} data-testid="copy-token">
          {copy === "copied" ? <Check aria-hidden="true" data-icon="inline-start" /> : <Copy aria-hidden="true" data-icon="inline-start" />}Copy token
        </Button>
      </div>
      <span role="status" className={`min-h-5 text-sm ${copy === "failed" ? "text-destructive" : "text-muted-foreground"}`} data-testid="copy-status">{message}</span>
      <FieldDescription id="new-token-hint" className="text-start">The program sends it in each request's <code className="text-foreground" translate="no">Authorization</code> header.</FieldDescription>
    </Field>
    <DialogFooter>
      <Button type="button" onClick={onDone} data-testid="hide-token">Done</Button>
    </DialogFooter>
  </div>;
}

function RevokeForm({ item, revoke, onRevoked, onCancel, cancelRef }: { item: ApiToken; revoke: (item: ApiToken) => Promise<Outcome<ApiToken>>; onRevoked: () => void; onCancel: () => void; cancelRef: React.RefObject<HTMLButtonElement | null> }) {
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    setBusy(true); setProblem(undefined);
    const outcome = await revoke(item);
    if (outcome.ok) { onRevoked(); return; }
    setProblem(outcome.problem); setBusy(false);
  };
  return <form method="post" onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid="revoke-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Revoke <bdi translate="no">{item.name}</bdi>?</DialogTitle>
      <DialogDescription className="text-start">Programs that use it stop working at once. To connect them again, make a new token.</DialogDescription>
    </DialogHeader>
    <div className="text-sm text-muted-foreground">Starts with <code className="text-foreground" translate="no">{item.prefix}</code> · last used {item.last_used_at ? formatDateTime(item.last_used_at) : "never"}</div>
    {problem && <ProblemAlert problem={problem} testId="revoke-problem" />}
    <DialogFooter>
      <Button ref={cancelRef} type="button" variant="outline" disabled={busy} onClick={onCancel} data-testid="cancel-revoke">Keep it</Button>
      <Button type="submit" variant="destructive" disabled={busy} focusableWhenDisabled data-testid="confirm-revoke">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Trash2 aria-hidden="true" data-icon="inline-start" />}{busy ? "Revoking…" : "Revoke token"}
      </Button>
    </DialogFooter>
  </form>;
}

// One row per token, with its name, start, last use, expiry and Revoke. A table from
// a wide container down; on a phone each row stacks into a short card.
function TokenTable({ list, onRevoke }: { list: TokenList; onRevoke: (item: ApiToken) => void }) {
  return <div className="@container">
    <table className="w-full text-sm @max-xl:block" aria-labelledby="tokens-heading" data-testid="tokens-list">
      <thead className="@max-xl:hidden">
        <tr className="border-b border-border text-xs text-muted-foreground">
          <th scope="col" className="h-10 px-3 text-start font-medium">Name</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Starts with</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Last used</th>
          <th scope="col" className="h-10 px-3 text-start font-medium">Expires</th>
          <th scope="col" className="h-10 px-3 text-end font-medium"><span className="sr-only">Action</span></th>
        </tr>
      </thead>
      <tbody className="@max-xl:flex @max-xl:flex-col @max-xl:gap-2">
        {list.items.map((item) => <tr key={item.id} className="border-b border-border last:border-0 @max-xl:grid @max-xl:grid-cols-[minmax(0,1fr)_auto] @max-xl:items-center @max-xl:gap-x-3 @max-xl:gap-y-1 @max-xl:rounded-lg @max-xl:border @max-xl:p-3 @max-xl:last:border" data-testid="token-row" data-name={item.name}>
          <th scope="row" className="px-3 py-2 text-start font-medium @max-xl:p-0">
            <span className="flex min-w-0 flex-wrap items-center gap-2"><KeyRound className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /><bdi className="wrap-anywhere text-foreground" translate="no">{item.name}</bdi>{item.expired && <Badge variant="destructive">Expired</Badge>}</span>
          </th>
          <td className="px-3 py-2 @max-xl:hidden"><code className="text-muted-foreground" translate="no">{item.prefix}</code></td>
          <td className="px-3 py-2 text-muted-foreground tabular-nums @max-xl:col-start-1 @max-xl:row-start-2 @max-xl:p-0"><span className="@xl:hidden">Last used </span>{item.last_used_at ? <time dateTime={item.last_used_at} title={formatDateTime(item.last_used_at)}>{formatRelative(item.last_used_at)}</time> : "never"}</td>
          <td className="px-3 py-2 text-muted-foreground tabular-nums @max-xl:col-start-1 @max-xl:row-start-3 @max-xl:p-0"><span className="@xl:hidden">{item.expired ? "Expired " : "Expires "}</span><time dateTime={item.expires_at} title={formatDateTime(item.expires_at)}>{formatRelative(item.expires_at)}</time></td>
          <td className="px-3 py-2 text-end @max-xl:col-start-2 @max-xl:row-span-3 @max-xl:row-start-1 @max-xl:p-0">
            <Button variant="destructive" size="sm" onClick={() => onRevoke(item)} data-testid="revoke-token"><Trash2 aria-hidden="true" data-icon="inline-start" />Revoke<span className="sr-only"> the token {item.name}</span></Button>
          </td>
        </tr>)}
      </tbody>
    </table>
  </div>;
}

// ---- The screen -------------------------------------------------------------

type DialogState = { view: "new" } | { view: "shown"; made: CreatedToken } | { view: "revoke"; item: ApiToken };

export function ApiTokens() {
  const model = useApiTokens();
  const { list, problem, loading, notice, full } = model;
  const [dialog, setDialog] = useState<DialogState>();
  const [open, setOpen] = useState(false);
  const [round, setRound] = useState(0);
  const listHeading = useRef<HTMLHeadingElement>(null);
  const cancelRevoke = useRef<HTMLButtonElement>(null);
  // Set once a token is shown or revoked: focus then goes to the list's
  // heading. Otherwise the dialog gives focus back to its opener.
  const afterClose = useRef<HTMLElement | null>(null);
  const show = (next: DialogState) => { afterClose.current = null; setDialog(next); setRound((value) => value + 1); setOpen(true); };
  const close = () => setOpen(false);

  // The token shows once; leaving while it is on screen loses it.
  useLeaveGuard(open && dialog?.view === "shown", "Leave this page? The new token is shown only once.");
  return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="api-tokens">
    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="tokens-heading">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 items-baseline gap-3">
          <h2 id="tokens-heading" ref={listHeading} tabIndex={-1} className="outline-none">Tokens</h2>
          {list && <span className="text-sm text-muted-foreground tabular-nums" data-testid="tokens-count">{list.items.length} of {list.capacity}</span>}
        </div>
        <Button onClick={() => show({ view: "new" })} disabled={full} data-testid="new-token-open"><Plus aria-hidden="true" data-icon="inline-start" />New API token</Button>
      </div>
      <details className="text-sm">
        <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">What a token can do</summary>
        <div className="mt-2 text-muted-foreground">A program such as your billing system uses it to create, suspend and remove websites as an admin. It cannot sign in, see sessions or manage tokens. Send it only over HTTPS or on this server.</div>
      </details>
      {full && <Alert variant="warning" data-testid="tokens-full"><CircleAlert aria-hidden="true" /><AlertTitle>The panel keeps at most {list?.capacity} tokens</AlertTitle><AlertDescription>Revoke one you no longer use to make another.</AlertDescription></Alert>}
      {notice && <Alert variant="success" role="status" data-testid="tokens-notice"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
      {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} The list below is from the last successful read.` } : problem} onRetry={model.reload} testId="tokens-problem" />}
      {!list
        ? loading && <div className="flex flex-col gap-3" aria-busy="true" data-testid="tokens-loading"><span className="sr-only">Loading the tokens…</span><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
        : list.items.length === 0
          ? <Empty className="border border-dashed border-border" data-testid="tokens-empty">
            <EmptyHeader>
              <EmptyMedia variant="icon"><KeyRound aria-hidden="true" /></EmptyMedia>
              <EmptyTitle>No API tokens yet</EmptyTitle>
              <EmptyDescription>Make one for each program that uses the panel API.</EmptyDescription>
            </EmptyHeader>
          </Empty>
          : <TokenTable list={list} onRevoke={(item) => show({ view: "revoke", item })} />}
    </section>

    {/* The token view stays open against a stray click outside; a closed
        dialog keeps its last content while it fades out. */}
    <Dialog open={open} disablePointerDismissal={dialog?.view !== "revoke"} onOpenChange={(next) => { if (!next) close(); }} onOpenChangeComplete={(next) => { if (!next) setDialog(undefined); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid={dialog?.view === "revoke" ? "revoke-dialog" : "token-dialog"}
        initialFocus={dialog?.view === "revoke" ? cancelRevoke : true} finalFocus={() => afterClose.current ?? true}>
        {dialog?.view === "new" && <NewTokenForm key={round} names={list?.items.map((item) => item.name) ?? []} create={model.create} onCancel={close}
          onCreated={(made) => { afterClose.current = listHeading.current; setDialog({ view: "shown", made }); setRound((value) => value + 1); }} />}
        {dialog?.view === "shown" && <NewTokenView key={round} made={dialog.made} onDone={close} />}
        {dialog?.view === "revoke" && <RevokeForm key={round} item={dialog.item} revoke={model.revoke} cancelRef={cancelRevoke} onCancel={close}
          onRevoked={() => { afterClose.current = listHeading.current; close(); }} />}
      </DialogContent>
    </Dialog>
  </div>;
}
