import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { ArrowRight, Check, Circle, CircleCheck, CircleMinus, CircleSlash, CircleX, Eye, EyeOff, FileArchive, KeyRound, LoaderCircle, Lock, Minus, RefreshCw, Server, ShieldAlert, ShieldCheck, Terminal, X } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { dateLabel } from "@/lib/api";
import { checkAcceptReason, checkOptionalSSHPort, checkSourceHost, checkSourcePort, checkWHMAddress, checkWHMSecret, preferredHostKey } from "@/lib/migration-api";
import type { MoveExtras, SourceAccount, WHMLogin } from "@/lib/migration-api";
import type { MovePhp } from "@/lib/migration-php";
import { certificateNote, hostsLine } from "@/lib/migration-record";
import type { MigrationRecord, TableDifference } from "@/lib/migration-record";
import { comparisonResult, failureTechnical, finishingNote, finishingStep, gateBadge, goneNotice, groupNotes, moveRoute, moveStatus, moveSteps, notePart, plainSteps, readsWebsite, rereadSoon, stepsEnded, stepsInView, undoing, websiteGone } from "@/lib/move-page";
import type { LastStep, RoutePoint } from "@/lib/move-page";
import { getWebsite } from "@/lib/websites-api";
import { jobProgress, validJobId } from "@/lib/wordpress-api";
import type { JobStep, WebsiteJob } from "@/lib/wordpress-api";
import { MoveFromBackup } from "@/MoveFromBackup";
import { CopyBlock, FingerprintChoice, MoveStage, NoteGroups, PhpChoiceField, ProblemBox, StopConfirm, focusFirst, movePanel } from "@/MoveParts";
import { StatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { formatBytes } from "@/lib/format";
import { MoveFromServer } from "@/MoveFromServer";
import { acts, cutoverActs, storedQueue, useCPanelMove, useCutover, useMoveAddress, useMoveJob, useMoveQueue, useStaleKeys } from "@/move-state";
import { filterAccounts, listCount, maxQueue, selectionProblem, shownState, toggleShown } from "@/lib/move-queue";
import type { QueueItem } from "@/lib/move-queue";
import { MoveBusyNote, MoveHistory, useRecentMoves } from "@/move/MoveHistory";
import { QueueReview, QueueRun } from "@/move/MoveQueue";
import { useShell } from "@/shell/context";
import type { MoveFrom } from "@/move-state";
import { Explanation, TechnicalDetails } from "@/NewWebsite";

// "Move a website here": where the website is now, then that kind of
// move's steps (MoveFromCPanel below, MoveFromBackup, MoveFromServer), then
// the move's own page (MoveJob): the copy, the comparison and Cutover.
// What each screen loads and sends lives in move-state.ts; the words built
// from the server's answers in lib/move-page.ts.

// Key lines the panel could not prove removed from an old server: each
// says which line to remove and where, until the admin says it is done.
// Nothing failed here; the old server needs care, so it is a warning.
function StaleKeys() {
  const { keys, problem, busy, cleared } = useStaleKeys();
  if (!keys.length && !problem) return null;
  return <Alert variant="warning" data-testid="move-stale-keys">
    <KeyRound aria-hidden="true" />
    <AlertTitle>Remove {keys.length === 1 ? "a move's key" : `${keys.length} move keys`} from old servers</AlertTitle>
    <AlertDescription className="flex flex-col gap-3">
      <div>On each server, delete the line from <code>/root/.ssh/authorized_keys</code>, then mark it done.</div>
      {problem && <ProblemBox problem={problem} />}
      <ul role="list" className="flex flex-col gap-2">{keys.map((k) => <li key={k.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card p-3" data-testid={`stale-${k.id}`}>
        <span className="min-w-0 text-sm break-words"><bdi className="font-medium break-all" translate="no">{k.host}</bdi> (SSH port {k.port}): the line ending in <code translate="no" className="break-all">{k.line}</code>
          <span className="block text-xs text-muted-foreground">Since {dateLabel(k.since)}. {k.detail}</span></span>
        <Button size="sm" variant="outline" disabled={busy === k.id} onClick={() => cleared(k.id)}>Done<span className="sr-only">: the line is gone from {k.host}</span></Button>
      </li>)}</ul>
    </AlertDescription>
  </Alert>;
}

// ---- Connect, confirm, choose -------------------------------------------------

// The WHM login's two kinds and an empty login, as on main.
type Secret = "token" | "password";
const emptyLogin: WHMLogin = { address: "", token: "", password: "", ssh_port: "", tls_fingerprint: "" };

// ---- Where the website is now -------------------------------------------------

// The first question, answered with one press: each choice opens its steps,
// and the address keeps the choice and the open Source (useMoveAddress).
const sources: { value: MoveFrom; title: string; what: string; icon: typeof Server }[] = [
  { value: "cpanel", title: "cPanel server", what: "Sign in with WHM, or run one line as root.", icon: Server },
  { value: "archive", title: "cPanel backup file", what: "Upload the full backup file from cPanel.", icon: FileArchive },
  { value: "server", title: "Another Linux server", what: "Apache or nginx with PHP-FPM, or OpenLiteSpeed (CyberPanel or DirectAdmin), over SSH as root.", icon: Terminal },
];

export function MoveWebsite() {
  const { from, source, go } = useMoveAddress();
  // The first question's page also lists the recent moves, from the
  // server's own list of jobs (admin only), so a move started earlier is
  // found again here; the steps of each kind of move do not read it.
  const { viewer } = useShell();
  const readsMoves = !from && !viewer.restricted && viewer.can("GET /api/v1/websites/jobs");
  const recent = useRecentMoves(readsMoves);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (!from) headingRef.current?.focus(); }, [from]);
  const back = () => go({});
  // The open Source follows the move into the address, replacing the entry,
  // so Back still returns to the question.
  const keep = (kind: MoveFrom) => (id: string | undefined) => { if (id !== source) go({ from: kind, source: id }, true); };
  if (from === "archive") return <div className="flex w-full max-w-3xl flex-col gap-4"><MoveFromBackup onBack={back} /></div>;
  if (from === "cpanel") return <MoveFromCPanel onBack={back} resumeId={source} onSource={keep("cpanel")} />;
  if (from === "server") return <div className="flex w-full max-w-3xl flex-col gap-4"><StaleKeys /><MoveFromServer onBack={back} resumeId={source} onSource={keep("server")} /></div>;
  return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="move-website" data-stage="from">
    <StaleKeys />
    <PendingQueue onOpen={() => go({ from: "cpanel" })} />
    {readsMoves && !recent.problem && <MoveBusyNote jobs={recent.jobs} />}
    <section className="flex flex-col gap-4" aria-labelledby="move-from-heading" data-testid="move-from">
      <div className="flex flex-col gap-1">
        <h2 id="move-from-heading" ref={headingRef} tabIndex={-1} className="outline-none">Where is the website now?</h2>
        <p>The old website keeps running until you change DNS.</p>
      </div>
      <ul role="list" className="grid gap-3 md:grid-cols-3">
        {sources.map((s) => <li key={s.value}>
          <button type="button" onClick={() => go({ from: s.value })} data-testid={`move-from-${s.value}`}
            className="flex h-full w-full flex-col items-start gap-2 rounded-lg border border-border bg-card p-4 text-start transition-colors hover:border-primary hover:bg-muted">
            <s.icon aria-hidden="true" className="size-6 text-primary" />
            {/* The space keeps the title and its line apart in the button's name. */}
            <span className="text-base font-semibold text-foreground">{s.title}</span>{" "}
            <span className="text-sm text-muted-foreground">{s.what}</span>
          </button>
        </li>)}
      </ul>
    </section>
    {readsMoves && <MoveHistory recent={recent} />}
  </div>;
}

// A list of several websites this browser started and has not closed: it
// is picked up on the cPanel steps.
function PendingQueue({ onOpen }: { onOpen: () => void }) {
  const [queue] = useState(storedQueue);
  if (!queue) return null;
  return <Alert variant="info" data-testid="move-queue-pending">
    <AlertTitle>A list of {queue.items.length} websites from <bdi translate="no">{queue.host}</bdi> is open</AlertTitle>
    <AlertDescription className="flex flex-col gap-2">
      <div>Its moves go on on the server; this browser kept the accounts still waiting.</div>
      <div><Button size="sm" onClick={onOpen} data-testid="move-queue-pending-open">Open the list</Button></div>
    </AlertDescription>
  </Alert>;
}

// ---- A cPanel server: connect, confirm, choose ----------------------------------

// The PHP version a hosting account runs there, and whether this server
// has it.
function PhpCell({ plan, source }: { plan?: MovePhp; source: string }) {
  if (!plan) return <span className="text-muted-foreground">PHP {source || "not named"}</span>;
  return <span className="flex flex-wrap items-center gap-2">PHP {plan.php}{!plan.php_installed && <Badge variant="warning">Not installed</Badge>}</span>;
}

function MoveFromCPanel({ onBack, resumeId, onSource }: { onBack: () => void; resumeId: string | undefined; onSource: (id: string | undefined) => void }) {
  // A list of several accounts takes over the page while it is open; its
  // connections are its own, so the single move does not resume one.
  const mq = useMoveQueue();
  const move = useCPanelMove(mq.queue ? undefined : resumeId);
  const { way, stage, certificate, source, fingerprint, accounts, review, php, ended, busy, problem, retry } = move;
  // The open Source goes into the address; a stopped or lost one leaves it.
  useEffect(() => {
    if (mq.queue) return;
    if (source) onSource(source.id);
    else if (!busy && (ended || problem)) onSource(undefined);
  }, [mq.queue, source, busy, ended, problem, onSource]);
  // Several accounts at once (the WHM way only): the filter, the ticks, and
  // the combined review. WHM's address and the certificate the admin
  // trusted are kept for the list's next connections; the login is not.
  const [query, setQuery] = useState("");
  const [selected, setSelected] = useState<string[]>([]);
  const [picking, setPicking] = useState(false);
  const [pickTouched, setPickTouched] = useState(false);
  const [place, setPlace] = useState<{ address: string; tls: string }>();
  const [host, setHost] = useState("");
  const [port, setPort] = useState("22");
  // The WHM login lives only in this state until it is sent; it is cleared
  // once the connection is made, and never stored.
  const [login, setLogin] = useState<WHMLogin>(emptyLogin);
  const [secret, setSecret] = useState<Secret>("token");
  const [showSecret, setShowSecret] = useState(false);
  const [touched, setTouched] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, [stage, way]);
  // After Stop the notice takes focus (it says what was removed) and the
  // empty form shows no errors until it is used again.
  const endedRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (ended) { setTouched(false); endedRef.current?.focus(); } }, [ended]);
  // The summary replaces the table and its Move button, so focus moves to
  // the summary's heading.
  const reviewRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (review) reviewRef.current?.focus(); }, [review]);
  // The certificate check replaces the Connect button that had focus, so
  // focus moves to its title: read first, then Tab reaches Trust.
  const certificateRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (certificate) certificateRef.current?.focus(); }, [certificate]);

  const hostProblem = checkSourceHost(host), portProblem = checkSourcePort(port);
  const addressProblem = checkWHMAddress(login.address), secretProblem = checkWHMSecret(secret, secret === "token" ? login.token : login.password), sshPortProblem = checkOptionalSSHPort(login.ssh_port);
  const setField = (name: keyof WHMLogin, value: string) => setLogin((l) => ({ ...l, [name]: value }));
  const submitWHM = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (addressProblem || secretProblem || sshPortProblem) { focusFirst(Boolean(addressProblem) && "move-whm-address", Boolean(secretProblem) && secretId, Boolean(sshPortProblem) && "move-whm-ssh-port"); return; }
    connectWithWHM(login.tls_fingerprint);
  };
  const submitSSH = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (hostProblem || portProblem) { focusFirst(Boolean(hostProblem) && "move-host", Boolean(portProblem) && "move-port"); return; }
    move.connectSSH(host, Number(port));
  };
  const confirm = (event: FormEvent) => { event.preventDefault(); move.confirm(); };
  const switchWay = (next: "whm" | "ssh") => { setTouched(false); setLogin(emptyLogin); move.switchWay(next); };
  const connectWithWHM = (pinned: string) => move.connectWHM({ ...login, tls_fingerprint: pinned }, secret, () => { setPlace({ address: login.address, tls: pinned }); setLogin(emptyLogin); setShowSecret(false); setSelected([]); setQuery(""); setPicking(false); });
  // The confirmed certificate stays pinned for this address: Try again and
  // Connect reuse it, and changing the address forgets it.
  const trust = (fingerprint: string) => {
    setLogin((l) => ({ ...l, tls_fingerprint: fingerprint }));
    connectWithWHM(fingerprint);
  };

  const steps = moveSteps[source?.via === "whm" ? "whm" : way];
  const current = stage === "connect" ? 0 : stage === "confirm" ? 1 : 2;
  const secretId = secret === "token" ? "move-whm-token" : "move-whm-password";
  const stop = <StopConfirm label="Stop and remove the key" title="Stop this move?" busy={Boolean(busy)} onStop={move.cancel} testId="move-stop"
    what={`The panel deletes the key it made for this move, here and on ${source?.host ?? "the old server"}. Nothing is copied. To move a website from that server later, start again.`} />;
  const preferred = source ? preferredHostKey(source.host_keys) : undefined;
  // In the connect forms the submit button runs the failed step again with
  // what the form holds now, so after a failure it is the one "Try again"
  // the problem's next step names, not a second button beside Connect.
  const connectLabel = busy ? "Connecting…" : problem ? "Try again" : "Connect";
  const emailStays = <p className="text-foreground">Email and DNS stay on the old server. The old website keeps running until you change DNS.</p>;
  const stage_ = (props: { title: ReactNode; lead?: ReactNode; testId: string; children: ReactNode }) =>
    <MoveStage steps={steps} current={current} headingRef={headingRef} how={emailStays} {...props} />;

  const several = source?.via === "whm";
  const shown = accounts ? filterAccounts(accounts, query) : [];
  const allShown = shownState(selected, shown);
  const pickProblem = selectionProblem(selected.length);
  const tick = (user: string, on: boolean) => setSelected((list) => accounts ? accounts.map((a) => a.user).filter((u) => u === user ? on : list.includes(u)) : list);
  const pickSelected = () => { setPickTouched(true); if (!pickProblem) { setPicking(true); move.backToAccounts(); } };
  const begin = (items: QueueItem[]) => {
    if (!source || !accounts) return;
    mq.begin({ source, accounts, place: { address: place?.address || source.host, ssh_port: String(source.port), tls_fingerprint: place?.tls ?? "" }, items });
    move.handOver(); setPicking(false); setSelected([]); onSource(undefined);
  };
  if (mq.queue) return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="move-website" data-stage="queue">
    <StaleKeys />
    <QueueRun mq={mq} />
  </div>;

  return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="move-website" data-stage={stage} data-way={way}>
    <StaleKeys />
    {ended && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle ref={endedRef} tabIndex={-1} className="outline-none">{ended}</AlertTitle></Alert>}

    {stage === "connect" && way === "whm" && stage_({ title: "Connect to the old server's WHM", testId: "move-connect-whm", children: <>
      <form noValidate onSubmit={submitWHM} className="flex flex-col gap-6" autoComplete="off">
        {certificate && <Alert variant="warning" data-testid="move-certificate">
          <ShieldAlert aria-hidden="true" />
          <AlertTitle ref={certificateRef} tabIndex={-1} className="outline-none">Check WHM's certificate</AlertTitle>
          <AlertDescription className="flex flex-col gap-3">
            <div>This server does not trust it yet, so your login was not sent. cPanel's own certificate looks like this; so would another machine.</div>
            <div className="flex flex-col gap-1">
              <span className="font-medium">SHA-256 fingerprint</span>
              <code className="rounded-lg border border-border bg-card p-2 font-mono text-xs break-all text-foreground" data-testid="move-certificate-fingerprint">{certificate.fingerprint}</code>
              <span className="text-xs break-all">{certificate.subject}</span>
            </div>
            <div><span className="font-medium">Next step:</span> In WHM, open Service Configuration › Manage Service SSL Certificates. Trust it only if the fingerprint is the same.</div>
            <div className="flex flex-wrap gap-2">
              <Button type="button" disabled={Boolean(busy)} onClick={() => trust(certificate.fingerprint)} data-testid="move-certificate-trust"><ShieldCheck aria-hidden="true" data-icon="inline-start" />Trust this certificate</Button>
              <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={move.dismissCertificate}>Cancel</Button>
            </div>
          </AlertDescription>
        </Alert>}
        <FieldGroup>
          <Field data-invalid={touched && Boolean(addressProblem)}>
            <FieldLabel htmlFor="move-whm-address">WHM address</FieldLabel>
            <FieldDescription id="move-whm-address-help">Such as server1.example.com:2087</FieldDescription>
            <Input id="move-whm-address" name="whm-address" value={login.address} onChange={(e) => setLogin((l) => ({ ...l, address: e.target.value, tls_fingerprint: "" }))} inputMode="url" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} enterKeyHint="next" required
              aria-invalid={touched && Boolean(addressProblem)} aria-describedby={touched && addressProblem ? "move-whm-address-help move-whm-address-error" : "move-whm-address-help"} data-testid="move-whm-address" />
            {touched && addressProblem && <FieldError id="move-whm-address-error">{addressProblem}</FieldError>}
          </Field>
          <FieldSet>
            <FieldLegend variant="label">Sign in to WHM as root with</FieldLegend>
            <RadioGroup value={secret} onValueChange={(value) => { setSecret(value === "password" ? "password" : "token"); setShowSecret(false); }} className="flex flex-col gap-2 sm:flex-row sm:gap-6">
              <Field orientation="horizontal"><RadioGroupItem value="token" id="move-whm-kind-token" data-testid="move-whm-kind-token" /><FieldLabel htmlFor="move-whm-kind-token" className="font-normal">An API token (recommended)</FieldLabel></Field>
              <Field orientation="horizontal"><RadioGroupItem value="password" id="move-whm-kind-password" data-testid="move-whm-kind-password" /><FieldLabel htmlFor="move-whm-kind-password" className="font-normal">Root's password</FieldLabel></Field>
            </RadioGroup>
          </FieldSet>
          <Field data-invalid={touched && Boolean(secretProblem)}>
            <FieldLabel htmlFor={secretId}>{secret === "token" ? "WHM API token" : "Root's password"}</FieldLabel>
            <FieldDescription id="move-whm-secret-help">{secret === "token" ? "In WHM: Development, Manage API Tokens, Generate Token. " : ""}Sifruno uses it in memory for this move only. It is never stored, logged or shown again.</FieldDescription>
            <div className="flex gap-2">
              {/* autocomplete off: this is another server's login, not one for this panel to save. */}
              <Input id={secretId} name={secretId} className={`min-w-0 flex-1`} type={showSecret ? "text" : "password"} value={secret === "token" ? login.token : login.password}
                onChange={(e) => setField(secret, e.target.value)} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} enterKeyHint="go" required
                aria-invalid={touched && Boolean(secretProblem)} aria-describedby={touched && secretProblem ? "move-whm-secret-help move-whm-secret-error" : "move-whm-secret-help"} data-testid="move-whm-secret" />
              <Button type="button" variant="outline" className="shrink-0" aria-pressed={showSecret} aria-controls={secretId} onClick={() => setShowSecret((v) => !v)}>
                {showSecret ? <EyeOff aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}Show
              </Button>
            </div>
            {touched && secretProblem && <FieldError id="move-whm-secret-error">{secretProblem}</FieldError>}
          </Field>
          <details className="text-sm" open={Boolean(sshPortProblem && touched)}>
            <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">SSH port, if it is not 22</summary>
            <Field data-invalid={touched && Boolean(sshPortProblem)} className="mt-3 max-w-40">
              <FieldLabel htmlFor="move-whm-ssh-port">SSH port</FieldLabel>
              <Input id="move-whm-ssh-port" value={login.ssh_port} onChange={(e) => setField("ssh_port", e.target.value.trim())} inputMode="numeric" autoComplete="off"
                aria-invalid={touched && Boolean(sshPortProblem)} aria-describedby={touched && sshPortProblem ? "move-whm-ssh-port-error" : undefined} />
              {touched && sshPortProblem && <FieldError id="move-whm-ssh-port-error">{sshPortProblem}</FieldError>}
            </Field>
          </details>
        </FieldGroup>
        {problem && <ProblemBox problem={problem} />}
        <div className="flex flex-wrap gap-2">
          {!certificate && <Button type="submit" disabled={Boolean(busy)} data-testid="move-whm-connect">{connectLabel}</Button>}
          <Button type="button" variant="outline" onClick={() => switchWay("ssh")} data-testid="move-use-ssh">No WHM login? Use SSH</Button>
          <Button type="button" variant="ghost" onClick={onBack} data-testid="move-back">Back</Button>
        </div>
      </form>
    </> })}

    {stage === "connect" && way === "ssh" && stage_({ title: "Connect to the old server over SSH", lead: "Next you run one line there as root.", testId: "move-connect-ssh", children: <>
      <form noValidate onSubmit={submitSSH} className="flex flex-col gap-6">
        <FieldGroup className="sm:flex-row">
          <Field data-invalid={touched && Boolean(hostProblem)} className="sm:flex-1">
            <FieldLabel htmlFor="move-host">Old server</FieldLabel>
            <FieldDescription id="move-host-help">Host name or IPv4 address</FieldDescription>
            <Input id="move-host" value={host} onChange={(e) => setHost(e.target.value.trim())} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} inputMode="url" enterKeyHint="next"
              aria-invalid={touched && Boolean(hostProblem)} aria-describedby={touched && hostProblem ? "move-host-help move-host-error" : "move-host-help"} data-testid="move-host" />
            {touched && hostProblem && <FieldError id="move-host-error">{hostProblem}</FieldError>}
          </Field>
          <Field data-invalid={touched && Boolean(portProblem)} className="sm:max-w-32">
            <FieldLabel htmlFor="move-port">SSH port</FieldLabel>
            <FieldDescription id="move-port-help">Usually 22</FieldDescription>
            <Input id="move-port" value={port} onChange={(e) => setPort(e.target.value.trim())} inputMode="numeric" autoComplete="off" enterKeyHint="go"
              aria-invalid={touched && Boolean(portProblem)} aria-describedby={touched && portProblem ? "move-port-help move-port-error" : "move-port-help"} data-testid="move-port" />
            {touched && portProblem && <FieldError id="move-port-error">{portProblem}</FieldError>}
          </Field>
        </FieldGroup>
        {problem && <ProblemBox problem={problem} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={Boolean(busy)} data-testid="move-connect">{connectLabel}</Button>
          <Button type="button" variant="outline" onClick={() => switchWay("whm")}>Use the WHM login instead</Button>
          <Button type="button" variant="ghost" onClick={onBack}>Back</Button>
        </div>
      </form>
    </> })}

    {stage === "confirm" && source && source.via === "whm" && preferred && stage_({ title: <>Confirm the SSH key of <bdi translate="no">{source.host}</bdi></>, lead: `Read just now from SSH port ${source.port}. Every copy step checks it.`, testId: "move-confirm", children: <>
      <form onSubmit={confirm} className="flex flex-col gap-6">
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium">{preferred.type} fingerprint</span>
          <code className="rounded-lg border border-border bg-muted p-3 font-mono text-xs break-all text-foreground" data-testid="move-fp">{preferred.fingerprint}</code>
        </div>
        <details className="text-sm">
          <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">Check it on the old server yourself</summary>
          <p className="mt-2">As root there, run <code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> (or the file of the type above). It prints the same fingerprint. If it does not, stop: something else answered at this address. The panel's key for this move expires {dateLabel(source.expires_at)}.</p>
        </details>
        {problem && <ProblemBox problem={problem} onRetry={retry} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={!fingerprint || Boolean(busy)} data-testid="move-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />{busy ? "Checking…" : "Confirm and continue"}</Button>
          {stop}
        </div>
      </form>
    </> })}

    {stage === "confirm" && source && source.via !== "whm" && stage_({ title: <>Add the key on <bdi translate="no">{source.host}</bdi></>, lead: "Run this line as root there, then confirm its SSH key.", testId: "move-confirm", children: <>
      <CopyBlock id="move-install" label="1. Run this as root on the old server" value={source.install_command} />
      <form onSubmit={confirm} className="flex flex-col gap-6">
        <FingerprintChoice keys={source.host_keys} value={fingerprint} onChange={move.setFingerprint} label="2. Pick the old server's SSH key" />
        {problem && <ProblemBox problem={problem} onRetry={retry} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={!fingerprint || Boolean(busy)} data-testid="move-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />{busy ? "Checking…" : "The fingerprint matches"}</Button>
          {stop}
        </div>
      </form>
    </> })}

    {stage === "choose" && source && stage_({ title: <>Choose the website on <bdi translate="no">{source.host}</bdi></>, lead: "Each hosting account keeps its name, files and databases.", testId: "move-choose", children: <>
      {problem && <ProblemBox problem={problem} onRetry={retry} />}
      {accounts && accounts.length === 0 && <p className="text-foreground">The old server has no hosting accounts. Stop the move, then connect to the server that has the website.</p>}
      {picking && accounts && <QueueReview accounts={accounts} selected={selected} busy={Boolean(busy)} onBack={() => setPicking(false)} onStart={begin} />}
      {several && accounts && accounts.length > 1 && !review && !picking && <div className="flex flex-col gap-3 rounded-lg border border-border p-3" data-testid="move-several">
        <Field>
          <FieldLabel htmlFor="move-filter">Find a hosting account</FieldLabel>
          <Input id="move-filter" type="search" value={query} onChange={(e) => setQuery(e.target.value)} autoComplete="off" autoCapitalize="none" spellCheck={false} placeholder="Name or domain" aria-describedby="move-list-count" data-testid="move-filter" />
        </Field>
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
          <label className="flex min-h-9 items-center gap-2 text-sm text-foreground pointer-coarse:min-h-11">
            <Checkbox checked={allShown === "all"} indeterminate={allShown === "some"} disabled={shown.length === 0} onCheckedChange={() => setSelected(toggleShown(accounts, selected, shown))} data-testid="move-select-shown" />
            Select all shown ({shown.length})
          </label>
          <span id="move-list-count" className="text-sm text-muted-foreground tabular-nums" role="status" data-testid="move-list-count">{listCount(accounts.length, shown.length, selected.length)}</span>
        </div>
        <div className="flex flex-col gap-1">
          <div className="flex flex-wrap gap-2">
            <Button type="button" onClick={pickSelected} disabled={Boolean(busy)} aria-describedby={pickTouched && pickProblem ? "move-selected-error" : "move-selected-help"} data-testid="move-selected">Move the selected ({selected.length})</Button>
            {selected.length > 0 && <Button type="button" variant="ghost" onClick={() => { setSelected([]); setPickTouched(false); }} data-testid="move-selected-clear">Clear the selection</Button>}
          </div>
          {pickTouched && pickProblem ? <FieldError id="move-selected-error">{pickProblem}</FieldError>
            : <p id="move-selected-help" className="text-xs">You review them together first. One is copied at a time, at most {maxQueue} in a list.</p>}
        </div>
        {shown.length === 0 && <p className="text-sm text-foreground" data-testid="move-filter-none">No hosting account matches “<bdi>{query.trim()}</bdi>”.</p>}
      </div>}
      {/* On a phone each hosting account is a stacked row with its Move
          button in reach; from the sm width up it is a table. */}
      {accounts && accounts.length > 0 && !review && !picking && <ul role="list" aria-label="Hosting accounts on the old server" className="flex flex-col gap-2 sm:hidden" data-testid="move-accounts-stacked">
        {shown.map((a) => <li key={a.user} className="flex flex-col gap-2 rounded-lg border border-border p-3" data-user={a.user}>
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            {several ? <label className="flex min-w-0 items-start gap-2 text-sm font-medium break-all text-foreground">
              <Checkbox className="mt-0.5" checked={selected.includes(a.user)} onCheckedChange={(on) => tick(a.user, on)} data-testid={`move-pick-stacked-${a.user}`} /><bdi translate="no">{a.domain}</bdi>
            </label> : <span className="text-sm font-medium break-all text-foreground"><bdi translate="no">{a.domain}</bdi></span>}
            <span className="text-sm text-muted-foreground tabular-nums">{formatBytes(a.disk_used_mib * 1024 * 1024)}</span></div>
          <div className="flex flex-wrap items-center gap-2 text-sm"><code translate="no">{a.user}</code><PhpCell plan={a.php_plan} source={a.php_source} /></div>
          {a.problem ? <div className="text-xs text-muted-foreground">{a.problem}</div>
            : <Button variant="outline" className="w-full" onClick={() => move.choose(a)} disabled={Boolean(busy)} aria-label={`Move ${a.domain}`} data-testid={`move-start-${a.user}`}>Move</Button>}
        </li>)}
      </ul>}
      {accounts && accounts.length > 0 && !review && !picking && <div className="hidden sm:block"><Table data-testid="move-accounts">
        <TableHeader><TableRow>{several && <TableHead scope="col" className="w-8"><span className="sr-only">Selected</span></TableHead>}<TableHead scope="col">Main domain</TableHead><TableHead scope="col">Hosting account</TableHead><TableHead scope="col">PHP</TableHead><TableHead scope="col" className="text-end">Disk</TableHead><TableHead scope="col"><span className="sr-only">Action</span></TableHead></TableRow></TableHeader>
        <TableBody>{shown.map((a: SourceAccount) => <TableRow key={a.user} data-user={a.user} data-state={selected.includes(a.user) ? "selected" : undefined}>
          {several && <TableCell><Checkbox checked={selected.includes(a.user)} onCheckedChange={(on) => tick(a.user, on)} aria-label={`Select ${a.domain}`} data-testid={`move-pick-${a.user}`} /></TableCell>}
          <TableCell className="break-all whitespace-normal"><bdi className="font-medium text-foreground" translate="no">{a.domain}</bdi>{a.problem && <div className="mt-1 text-xs break-normal wrap-break-word text-muted-foreground">{a.problem}</div>}</TableCell>
          <TableCell><code translate="no">{a.user}</code></TableCell>
          <TableCell data-testid={`move-php-${a.user}`}><PhpCell plan={a.php_plan} source={a.php_source} /></TableCell>
          <TableCell className="text-end tabular-nums">{formatBytes(a.disk_used_mib * 1024 * 1024)}</TableCell>
          <TableCell className="text-end">{!a.problem && <Button size="sm" variant="outline" onClick={() => move.choose(a)} disabled={Boolean(busy)} aria-label={`Move ${a.domain}`} data-testid={`move-start-${a.user}`}>Move</Button>}</TableCell>
        </TableRow>)}</TableBody>
      </Table></div>}
      {review?.php_plan && <div className="flex flex-col gap-4" data-testid="move-account-summary">
        <h3 ref={reviewRef} tabIndex={-1} className="text-base break-all outline-none"><bdi translate="no">{review.domain}</bdi></h3>
        <dl className="grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_minmax(0,1fr)]">
          <dt className="text-muted-foreground">Hosting account</dt><dd><code translate="no">{review.user}</code>, {formatBytes(review.disk_used_mib * 1024 * 1024)}</dd>
          <dt className="text-muted-foreground">PHP</dt><dd data-testid="move-account-php">PHP {review.php_plan.php}{review.php_source && ` (${review.php_source} on the old server)`}</dd>
        </dl>
        <PhpChoiceField id="move-account-php" plan={review.php_plan} choice={php} onChoice={move.setPhp} disabled={Boolean(busy)} />
        <div className="flex flex-wrap gap-2">
          <Button type="button" onClick={() => move.start(review)} disabled={Boolean(busy)} data-testid="move-account-start">{busy === acts.start.doing ? "Starting…" : "Move this website"}</Button>
          <Button type="button" variant="outline" onClick={move.backToAccounts} disabled={Boolean(busy)} data-testid="move-account-back">Back to the list</Button>
        </div>
      </div>}
      <div className="flex flex-wrap gap-2">
        {!review && !picking && <Button type="button" variant="outline" onClick={() => { setSelected([]); move.reload(); }} disabled={Boolean(busy)}><RefreshCw aria-hidden="true" data-icon="inline-start" />List again</Button>}
        {stop}
      </div>
    </> })}
    <div role="status" className="sr-only">{busy}</div>
  </div>;
}

// ---- The move's page: progress, comparison and Cutover --------------------------

// One line of "Check before Cutover": a note in the server's words, or a
// table whose rows differ.
type Note = { text: string } | { table: TableDifference };

// The comparison and Cutover. The gate decides the one main action: mark
// ready when it is open, compare again while it is locked, and once ready
// the DNS records to change, first. While the move still runs its own last
// steps (finishing), none is offered: the move's next save would undo it.
function Cutover({ job, finishing, onChanged }: { job: WebsiteJob; finishing: LastStep | undefined; onChanged: (job: WebsiteJob) => void }) {
  const m = job.migration!;
  const v = m.verify;
  const [reason, setReason] = useState("");
  const [touched, setTouched] = useState(false);
  const { busy, problem, compare, accept, markReady } = useCutover(job.id, onChanged);
  const reasonProblem = checkAcceptReason(reason);
  const submitAccept = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (!reasonProblem) void accept(reason);
  };
  const comparing = Boolean(v?.running) || finishing === "compare";
  const result = comparisonResult(v, m.gate, finishing === "compare");
  const allowed = m.gate === "open" || m.gate === "accepted";
  // The notes and the tables whose rows differ, by part: a table is a database's.
  const notes = groupNotes<Note>([...m.notes.map((text) => ({ text })), ...m.tables.map((table) => ({ table }))], (n) => "table" in n ? "database" : notePart(n.text));
  const technical = [v?.verdict, ...(v?.lines ?? []), ...m.tables.map((t) => `${t.database}.${t.table}: ${t.source} rows on the old server, ${t.copy} in the copy`)].filter(Boolean).join("\n");

  const dns = m.gate === "ready" && <section className="flex flex-col gap-4 rounded-lg border border-border bg-muted p-4" aria-labelledby="move-dns-heading" data-testid="move-dns">
    <h3 id="move-dns-heading">Point <bdi translate="no">{job.domain}</bdi> at this server</h3>
    <ol className="flex list-decimal flex-col gap-4 ps-6 text-sm text-foreground">
      {/* Email stays on the old server, but an MX record that names the domain itself (a cPanel zone's default) would follow the records below to this server, which takes mail only for a website whose email is on. */}
      <li data-testid="move-dns-mail">Before you change the domain's records, look at its MX record. If it names <bdi translate="no">{job.domain}</bdi> itself, or an alias of it, email would follow the domain here, and this server takes it only once email is on for the website here. To keep the email where it is, first point the MX record at a name of its own, such as <bdi translate="no">mail.{job.domain}</bdi> with an A record holding the address of the server the email is on now, and check any SPF record that says a or mx. A name that email programs use, such as <bdi translate="no">mail.{job.domain}</bdi> or <bdi translate="no">webmail.{job.domain}</bdi>, follows the domain here as well when it is an alias (CNAME) of it: give it an A record with that address instead. Leave the other email records as they are.</li>
      <li><div className="flex flex-col gap-2">
        <span>Where the domain's DNS is managed, change these records:</span>
        <ul role="list" className="flex flex-col gap-2 sm:hidden" data-testid="move-dns-records">
          {m.dns.map((r) => <li key={r.name} className="flex flex-col gap-1 rounded-lg border border-border bg-card p-3">
            <bdi translate="no" className="font-medium break-words text-foreground">{r.name}</bdi>
            <span className="text-muted-foreground">{r.type} record, points to <code translate="no" className="break-words text-foreground">{r.value}</code></span>
          </li>)}
        </ul>
        <div className="hidden sm:block">
          <Table>
            <TableHeader><TableRow><TableHead scope="col">Name</TableHead><TableHead scope="col">Type</TableHead><TableHead scope="col">Points to</TableHead></TableRow></TableHeader>
            <TableBody>{m.dns.map((r) => <TableRow key={r.name}><TableCell className="break-all whitespace-normal"><bdi translate="no">{r.name}</bdi></TableCell><TableCell>{r.type}</TableCell><TableCell className="break-all whitespace-normal"><code translate="no">{r.value}</code></TableCell></TableRow>)}</TableBody>
          </Table>
        </div>
        <CopyBlock id="move-dns-address" label="The address they point to" value={m.address} />
      </div></li>
      <li>Keep the old server running for 14 days, so you can switch back.</li>
    </ol>
    <p className="text-sm">DNS changes can take a few hours to reach everyone. <span data-testid="move-certificate">{certificateNote(m)}</span></p>
  </section>;

  return <section className="flex flex-col gap-6" aria-labelledby="move-compare" data-testid="move-comparison" data-gate={m.gate}>
    {dns}
    <div className="flex flex-col gap-3" data-testid="move-verify">
      <h3 id="move-compare">Comparison with the old website</h3>
      <div className="flex flex-col gap-1">
        <div role={comparing ? "status" : undefined} data-testid={comparing ? "move-verify-running" : "move-verdict"}>
          <StatusLight tone={comparing ? "info" : result.tone === "muted" ? "neutral" : result.tone} label={result.title} at={v && !comparing && v.finished_at ? v.finished_at : undefined} lead="finished" />
        </div>
        {result.counts && <div className="ps-4 text-sm text-muted-foreground">{result.counts}</div>}
      </div>
      {v && !comparing && !v.cutover_allowed && (v.why || v.next) && <Explanation problem={v} />}
      {v && v.problems.length > 0 && <ul className="list-disc ps-6 text-sm" data-testid="move-verify-problems">{v.problems.map((p) => <li key={p}>{p}</li>)}</ul>}
    </div>
    {problem && <ProblemBox problem={problem} />}
    {finishing && <p className="text-sm text-foreground" data-testid="move-finishing" data-step={finishing}>{finishingNote}</p>}
    {m.gate !== "ready" && !finishing && <div className="flex flex-wrap gap-2">
      {allowed && <Button disabled={Boolean(busy)} onClick={() => void markReady()} data-testid="move-ready">{busy === cutoverActs.ready.doing ? "Marking it ready…" : "Mark ready for Cutover"}</Button>}
      <Button variant={allowed ? "outline" : "default"} disabled={Boolean(busy) || v?.running} onClick={() => void compare()} data-testid="move-verify-again"><RefreshCw aria-hidden="true" data-icon="inline-start" />Compare again</Button>
    </div>}
    {notes.length > 0 && <div className="flex flex-col gap-1" data-testid="move-notes">
      <h4 className="text-sm font-medium">Check before Cutover</h4>
      <NoteGroups groups={notes} render={(n) => "table" in n
        ? <>Table <code translate="no">{n.table.database}.{n.table.table}</code> has {n.table.source} rows on the old server and {n.table.copy} in the copy.</>
        : n.text} />
    </div>}
    {technical && <TechnicalDetails>{technical}</TechnicalDetails>}
    {m.gate === "closed" && v?.ran && !v.running && !finishing && <details className="text-sm" data-testid="move-accept-open">
      <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">The copy is right anyway? Accept the differences</summary>
      <form onSubmit={submitAccept} className="mt-3 flex flex-col gap-4 rounded-lg border border-border p-4" data-testid="move-accept">
        <Field data-invalid={touched && Boolean(reasonProblem)}>
          <FieldLabel htmlFor="move-reason">Why the copy is right</FieldLabel>
          <FieldDescription id="move-reason-help">Your reason and name go into the move's Activity.</FieldDescription>
          <Textarea id="move-reason" rows={3} value={reason} onChange={(e) => setReason(e.target.value)} aria-invalid={touched && Boolean(reasonProblem)}
            aria-describedby={touched && reasonProblem ? "move-reason-help move-reason-error" : "move-reason-help"} data-testid="move-reason" />
          {touched && reasonProblem && <FieldError id="move-reason-error">{reasonProblem}</FieldError>}
        </Field>
        <div><Button type="submit" variant="outline" disabled={Boolean(busy)} data-testid="move-accept-submit">Accept and allow Cutover</Button></div>
      </form>
    </details>}
    <details className="text-sm" data-testid="move-preview">
      <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">Look at the copy before Cutover</summary>
      <div className="mt-3 flex flex-col gap-3">
        <p className="text-foreground">Add this line to your computer's hosts file, open the website, then remove the line. Visitors still reach the old server.</p>
        <CopyBlock id="move-hosts" label="Hosts file line" value={hostsLine(m.address, job.domain)} />
      </div>
    </details>
    <div role="status" className="sr-only">{busy}</div>
  </section>;
}

// The move's steps, one line each, with the detail of a step folded under
// it. A step still marked running on a move that has ended was cut short
// (for example by a panel restart).
type ShownState = JobStep["state"] | "stopped";
const stepWords: Record<ShownState, string> = { pending: "Waiting", running: "In progress", done: "Done", failed: "Failed", undone: "Undone", skipped: "Skipped", stopped: "Stopped" };
function StepIcon({ state }: { state: ShownState }) {
  const Icon = { pending: Circle, running: LoaderCircle, done: CircleCheck, failed: CircleX, undone: CircleMinus, skipped: CircleMinus, stopped: CircleMinus }[state];
  const tone = state === "done" ? "text-success" : state === "failed" ? "text-destructive" : state === "running" ? "text-primary motion-safe:animate-spin" : "text-muted-foreground";
  return <Icon className={`size-4 shrink-0 translate-y-0.5 ${tone}`} aria-hidden="true" />;
}
function MoveSteps({ steps, ended, shownAbove }: { steps: JobStep[]; ended: boolean; shownAbove: string }) {
  return <ol role="list" aria-labelledby="move-steps-heading" className="flex flex-col gap-2" data-testid="job-steps">
    {steps.map((step) => {
      const state: ShownState = ended && step.state === "running" ? "stopped" : step.state;
      const line = <span className="flex min-w-0 flex-1 items-start gap-2"><StepIcon state={state} /><span className={state === "failed" ? "font-medium text-foreground" : "text-foreground"}>{step.title}<span className="sr-only">: {stepWords[state]}</span></span></span>;
      // The failed step's words are the error card's body: open, they would say it all again.
      const open = (state === "failed" || state === "running") && step.message !== shownAbove;
      return <li key={step.name} data-state={state} aria-current={state === "running" ? "step" : undefined} className="text-sm">
        {step.message || step.technical ? <details open={open}>
          <summary className="flex cursor-pointer list-none items-start gap-2 [&::-webkit-details-marker]:hidden">{line}<span className="text-xs text-muted-foreground">{stepWords[state]}</span></summary>
          <div className="mt-1 flex flex-col gap-2 ps-6">
            {step.message && <p className="text-xs break-words">{step.message}</p>}
            {step.technical && <TechnicalDetails className="text-xs">{step.technical}</TechnicalDetails>}
          </div>
        </details> : <div className="flex items-start gap-2">{line}<span className="text-xs text-muted-foreground">{stepWords[state]}</span></div>}
      </li>;
    })}
  </ol>;
}

// Steps, folded: the failed step, or the one running now, and "Show all
// 10 steps" for the rest. A move's page is read on a phone, where the
// whole list pushed the rest of the page down.
function StepsPanel({ job, ended }: { job: WebsiteJob; ended: boolean }) {
  const m = job.migration!;
  const [all, setAll] = useState(false);
  const steps = plainSteps(job.steps, m.verify, m.gate);
  const { focus, line } = stepsInView(job, ended);
  const shown = all ? steps : focus >= 0 ? [steps[focus]] : [];
  return <section className="flex flex-col gap-3 text-sm" aria-labelledby="move-steps-heading" data-testid="move-steps-details">
    <h3 className="text-sm font-normal text-muted-foreground"><span id="move-steps-heading" className="font-medium text-foreground">Steps</span> <span className="tabular-nums">({line})</span></h3>
    {shown.length > 0 && <div id="move-steps-list"><MoveSteps steps={shown} ended={ended} shownAbove={job.state === "failed" || undoing(job) ? job.error?.why ?? "" : ""} /></div>}
    <div><Button type="button" variant="outline" size="sm" aria-expanded={all} aria-controls={shown.length > 0 ? "move-steps-list" : undefined} onClick={() => setAll((v) => !v)}>
      {all ? "Show fewer steps" : `Show all ${steps.length} steps`}
    </Button></div>
  </section>;
}

// The Move's route: the old server, the copy, the comparison with its
// numbers, and Cutover, as one line with the point the move is at lit.
const routeDot: Record<RoutePoint["state"], string> = {
  done: "border-primary bg-card text-primary",
  current: "border-primary bg-primary text-primary-foreground",
  next: "border-border bg-card text-muted-foreground",
  failed: "border-destructive bg-destructive-surface text-destructive",
  locked: "border-warning bg-warning-surface text-warning",
  none: "border-border bg-muted text-muted-foreground",
};
const routeWords: Record<RoutePoint["state"], string> = { done: "done", current: "now", next: "not yet", failed: "stopped", locked: "waiting for you", none: "does not apply" };
function MoveRoute({ points }: { points: RoutePoint[] }) {
  return <ol aria-label="The move's route" className="grid grid-cols-4 gap-2" data-testid="move-route">
    {points.map((p) => <li key={p.key} aria-current={p.state === "current" ? "step" : undefined} data-state={p.state}
      className={`relative flex min-w-0 flex-col items-center gap-1 text-center after:absolute after:start-1/2 after:top-3 after:w-full after:border-t-2 last:after:hidden ${p.state === "done" ? "after:border-primary" : "after:border-border"}`}>
      <span aria-hidden="true" className={`relative z-10 flex size-6 items-center justify-center rounded-full border-2 ${routeDot[p.state]}`}>
        {p.state === "done" ? <Check className="size-4" /> : p.state === "failed" ? <X className="size-4" /> : p.state === "locked" ? <Lock className="size-3" /> : p.state === "none" ? <Minus className="size-3" /> : p.state === "current" ? <span className="size-2 rounded-full bg-primary-foreground" /> : null}
      </span>
      <span className="text-xs font-medium text-foreground">{p.label}<span className="sr-only">: {routeWords[p.state]}</span></span>
      {/* The old server's name stays on one line, cut with an ellipsis, whole in its title and in "From" beside Steps. */}
      {p.detail && (p.key === "source"
        ? <span className="block max-w-full truncate text-xs text-muted-foreground" title={p.detail}><bdi translate="no">{p.detail}</bdi></span>
        : <span className="max-w-full text-xs break-words text-muted-foreground tabular-nums">{p.detail}</span>)}
    </li>)}
  </ol>;
}

function Activity({ m }: { m: MigrationRecord }) {
  return <details className="text-sm" data-testid="move-activity">
    <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">Activity ({m.activity.length})</summary>
    <ol role="list" className="mt-2 flex flex-col gap-2">{m.activity.map((a, i) => <li key={`${a.at}-${i}`} className="flex flex-col">
      <span className="text-xs text-muted-foreground">{dateLabel(a.at)} · {a.actor}</span><span>{a.what}</span>
    </li>)}</ol>
  </details>;
}

// The job as useMoveJob keeps it: what getMigrationJob read, with when its
// website was deleted and the revision a delete was asked at
// (lib/migration-api.ts); move-state.ts types it as the plain job, so the
// two are read as optional.
type ReadMove = WebsiteJob & Partial<MoveExtras>;

// A copied move a delete was asked for: the website's own read tells
// whether it is partly deleted (lib/move-page.ts websiteGone). Read once
// for each delete revision. A read that fails leaves the page as it was.
function useMoveWebsite(job: ReadMove | undefined) {
  const accountId = job && readsWebsite(job) ? job.result?.account_id ?? "" : "";
  const revision = job?.delete_revision ?? 0;
  const [site, setSite] = useState<{ key: string; state: string }>();
  const key = `${accountId}@${revision}`;
  useEffect(() => {
    if (!accountId) return;
    const controller = new AbortController();
    getWebsite(accountId, { signal: controller.signal }).then(
      (read) => setSite({ key, state: read.state }),
      () => { if (!controller.signal.aborted) setSite({ key, state: "" }); });
    return () => controller.abort();
  }, [accountId, key]);
  const read = accountId && site?.key === key ? site : undefined;
  return { site: read, reading: Boolean(accountId) && !read };
}

// The website the move made, as a gone one is told on its page: deleted
// since, or partly deleted. What happened, why its last steps are gone and
// what to do next; the ids under Technical details.
function GoneNote({ job, gone }: { job: ReadMove; gone: "removed" | "partly" }) {
  const notice = goneNotice(gone, job);
  const accountId = job.result?.account_id ?? "";
  return <Alert variant={gone === "removed" ? "info" : "warning"} data-testid="move-gone" data-gone={gone}>
    <CircleSlash aria-hidden="true" />
    <AlertTitle>{notice.what}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-3 wrap-anywhere">
      <div className="flex flex-col gap-1">
        {gone === "removed" && job.removed_at && <div className="text-xs text-muted-foreground" data-testid="move-gone-when">Deleted <time dateTime={job.removed_at}>{dateLabel(job.removed_at)}</time></div>}
        <div>{notice.why}</div>
        <div><span className="font-medium">Next step:</span> {notice.next}</div>
      </div>
      <TechnicalDetails>{notice.technical}</TechnicalDetails>
      <div className="flex flex-wrap gap-2">
        {gone === "partly" && accountId && <Link to="/websites/sites/$accountId" params={{ accountId }} className={buttonVariants({ size: "sm" })} data-testid="move-gone-site">Open the website's page<ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" /></Link>}
        <Link to="/websites/move" className={buttonVariants({ size: "sm", variant: gone === "partly" ? "outline" : "default" })} data-testid="move-start-new">Start a new move</Link>
      </div>
    </AlertDescription>
  </Alert>;
}

export function MoveJob({ jobId }: { jobId: string }) {
  const badId = !validJobId(jobId);
  const { job: read, problem, setJob, reload } = useMoveJob(jobId, !badId);
  const job: ReadMove | undefined = read;
  const headingRef = useRef<HTMLHeadingElement>(null);
  const view = job ? job.state : "other";
  useEffect(() => { headingRef.current?.focus(); }, [view]);
  const { site: website, reading } = useMoveWebsite(job);
  // For a moment between its last two steps nothing runs; the page's own
  // reads stop while nothing runs, so it reads again by itself.
  const reloadRef = useRef(reload);
  reloadRef.current = reload;
  useEffect(() => {
    if (!job || !rereadSoon(job)) return;
    const timer = window.setTimeout(() => reloadRef.current(), 2000);
    return () => window.clearTimeout(timer);
  }, [job]);

  if (badId) return <ProblemBox problem={{ what: "This move was not found.", why: "The address does not point to a move.", next: "Start again from Move a website here.", technical: "job id is not 32 lowercase hex characters", status: 404 }} />;
  if (!job) return problem ? <ProblemBox problem={problem} onRetry={reload} /> : <div className="w-full max-w-3xl" aria-busy="true"><span role="status" className="sr-only">Loading the move…</span><Skeleton className="h-52 w-full" /></div>;

  const m = job.migration!;
  const { done, total } = jobProgress(job);
  const name = job.domain || m.source_user;
  const stepsDone = `${done} of ${total} steps done`;
  // A step still marked running on a move that has ended was cut short; a
  // copied move's own last steps, a failed move's key removal and a
  // comparison started again are not (lib/move-page.ts stepsEnded).
  const ended = stepsEnded(job);
  const gate = gateBadge[m.gate];
  // A move that failed still says "running" while the server removes what
  // it made here (lib/move-page.ts undoing): it is told as stopped already.
  const failed = job.state === "failed" || undoing(job);
  // A copied move still comparing, or removing its key: no Cutover action yet.
  const finishing = finishingStep(job);
  // The website it made is gone: deleted since, or partly deleted. Its
  // last steps no longer apply, so none is offered.
  const gone = websiteGone(job, website);
  const notice = gone ? goneNotice(gone, job) : undefined;
  const archive = m.source_host === "a cPanel backup file";
  const light: { tone: StatusTone; label: string } = notice ? { tone: notice.tone, label: notice.label }
    : failed ? { tone: "danger", label: "Stopped" }
    : job.state === "running" ? { tone: "info", label: "Copying" }
    : finishing ? { tone: "info", label: finishing === "compare" ? "Comparing" : "Finishing" }
    : { tone: gate.tone === "default" ? "info" : gate.tone, label: gate.label };
  const title = failed ? <>The move of <bdi translate="no">{name}</bdi> stopped</> : job.state === "running" ? <>Moving <bdi translate="no">{name}</bdi></>
    : gone === "removed" ? <><bdi translate="no">{name}</bdi> was deleted after the move</>
    : gone === "partly" ? <><bdi translate="no">{name}</bdi> was partly deleted after the move</>
    : <><bdi translate="no">{name}</bdi> is copied</>;
  const site = job.state === "succeeded" && job.result?.account_id && !gone
    ? <Link to="/websites/sites/$accountId" params={{ accountId: job.result.account_id }} className={buttonVariants({ variant: "outline" })}>Open the website's page<ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" /></Link> : null;
  return <div className="grid w-full max-w-6xl items-start gap-4 xl:grid-cols-[minmax(0,1fr)_22rem]" aria-busy={job.state === "running" || Boolean(finishing) || undefined} data-testid="move-job" data-state={job.state} data-gone={gone}>
    <section className={`${movePanel} flex flex-col gap-6`} aria-labelledby="move-job-heading">
      <div className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          {gone ? <CircleSlash className={`size-6 shrink-0 ${gone === "partly" ? "text-destructive" : "text-muted-foreground"}`} aria-hidden="true" /> : job.state === "succeeded" ? <CircleCheck className="size-6 shrink-0 text-success" aria-hidden="true" /> : failed ? <CircleX className="size-6 shrink-0 text-destructive" aria-hidden="true" /> : <LoaderCircle className="size-6 shrink-0 text-primary motion-safe:animate-spin" aria-hidden="true" />}
          <h2 id="move-job-heading" ref={headingRef} tabIndex={-1} className="min-w-0 break-words outline-none">{title}</h2>
        </div>
        <span data-testid="move-gate"><StatusLight tone={light.tone} label={light.label} at={(job.state === "running" && !failed) || (finishing && !gone) ? job.updated_at : undefined} lead="updated" /></span>
        <p className="text-foreground" data-testid="move-status">{notice ? notice.status : moveStatus(job, m.gate, archive)}</p>
      </div>
      <MoveRoute points={moveRoute(job, m, gone)} />
      {/* What went wrong is the panel's problem alert: what, why (said
          once), the next step, the step, job and the tool's words under
          Technical details, and the one thing to do, right under it. */}
      {failed && <ProblemBox problem={{ what: job.error?.what || "The website was not moved.", why: job.error?.why ?? "", next: job.error?.next || "Start again from Move a website here.",
        technical: failureTechnical(job.id, job.error), status: 0 }}>
        <Link to="/websites/move" className={buttonVariants({ size: "sm" })} data-testid="move-start-new">Start a new move</Link>
      </ProblemBox>}
      {problem && <ProblemBox problem={problem} onRetry={reload} />}
      {job.state === "running" && !failed && <Progress value={done} max={total} getAriaValueText={() => stepsDone} data-testid="move-progress">
        <ProgressLabel>Copying the website</ProgressLabel>
        <ProgressValue>{() => stepsDone}</ProgressValue>
      </Progress>}
      {gone && <GoneNote job={job} gone={gone} />}
      {/* While the website's own read says whether it is partly deleted, no Cutover action shows. */}
      {job.state === "succeeded" && !gone && reading && <div aria-busy="true" data-testid="move-website-reading"><span role="status" className="sr-only">Checking the website…</span><Skeleton className="h-24 w-full" /></div>}
      {job.state === "succeeded" && !gone && !reading && <Cutover job={job} finishing={finishing} onChanged={setJob} />}
      {site && <div>{site}</div>}
    </section>
    <aside className={`${movePanel} flex flex-col gap-4`} aria-label="Steps and Activity">
      <StepsPanel job={job} ended={ended} />
      <p className="text-xs">From <bdi translate="no">{m.source_host}</bdi>, hosting account <code translate="no">{m.source_user}</code></p>
      <Activity m={m} />
    </aside>
  </div>;
}
