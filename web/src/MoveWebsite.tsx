import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { ArrowRight, CircleCheck, CircleX, Eye, EyeOff, KeyRound, RefreshCw, ShieldAlert, ShieldCheck } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { dateLabel } from "@/lib/api";
import { acceptMigration, cancelSource, certificateToConfirm, checkAcceptReason, checkOptionalSSHPort, checkSourceHost, checkSourcePort, checkWHMAddress, checkWHMSecret, clearStaleKey, confirmFingerprint, connectWHM, getMigrationJob, listSourceAccounts, listStaleKeys, openSource, preferredHostKey, readyMigration, startMigration, verifyMigration } from "@/lib/migration-api";
import type { MigrationSource, SourceAccount, StaleKey, WHMCertificate, WHMLogin } from "@/lib/migration-api";
import { phpChoiceFor, phpLine } from "@/lib/migration-php";
import type { PhpChoice } from "@/lib/migration-php";
import { certificateNote, hostsLine } from "@/lib/migration-record";
import type { MigrationRecord } from "@/lib/migration-record";
import { jobProgress, validJobId } from "@/lib/wordpress-api";
import type { WebsiteJob } from "@/lib/wordpress-api";
import { MoveFromBackup } from "@/MoveFromBackup";
import { CopyBlock, movePanel, PhpChoiceField, ProblemBox, StepOutline, StopConfirm } from "@/MoveParts";
import { MoveFromServer } from "@/MoveFromServer";
import { Explanation, problemFrom, StepList, TechnicalDetails } from "@/NewWebsite";
import type { Problem } from "@/NewWebsite";
import { useShell } from "@/shell/context";

// "Move a website here": connect to the old cPanel server with its WHM
// login (D-0005), which adds a key made for this move for root, confirm
// the server's SSH fingerprint once, pick the account, follow the copy,
// then compare and cut over. The WHM login is kept in this form's state
// until it is sent, then cleared; the panel holds it in memory for this
// move only. Without WHM, the admin adds the key line there themselves.

// Key lines the panel could not prove removed from an old server: each
// says which line to remove and where, until the admin says it is done.
// Nothing failed here; the old server needs care, so it is a warning.
function StaleKeys() {
  const [keys, setKeys] = useState<StaleKey[]>([]);
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    listStaleKeys({ signal: controller.signal }).then(setKeys, (error: unknown) => {
      if (!controller.signal.aborted) setProblem(problemFrom(error, "The key lines left on old servers could not be listed."));
    });
    return () => controller.abort();
  }, []);
  const cleared = (id: string) => {
    setBusy(id); setProblem(undefined);
    clearStaleKey(id).then(() => setKeys((list) => list.filter((k) => k.id !== id)), (error: unknown) => setProblem(problemFrom(error, "The key line was not taken off the list."))).finally(() => setBusy(""));
  };
  if (!keys.length && !problem) return null;
  return <Alert variant="warning" role={undefined} data-testid="move-stale-keys">
    <KeyRound aria-hidden="true" />
    <AlertTitle>Remove {keys.length === 1 ? "a migration key line" : `${keys.length} migration key lines`} from old servers</AlertTitle>
    <AlertDescription className="flex flex-col gap-3">
      <div>Sifruno could not confirm that these old servers removed the key it used. On each server, delete the line from <code>/root/.ssh/authorized_keys</code>, then mark it done here.</div>
      {problem && <ProblemBox problem={problem} />}
      <ul role="list" className="flex flex-col gap-2">{keys.map((k) => <li key={k.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border bg-card p-3" data-testid={`stale-${k.id}`}>
        <span className="min-w-0 text-sm break-all"><bdi className="font-medium">{k.host}</bdi> (SSH port {k.port}): the line ending in <code>{k.line}</code>
          <span className="block text-xs text-muted-foreground">Since {dateLabel(k.since)}. {k.detail}</span></span>
        <Button size="sm" variant="outline" disabled={busy === k.id} onClick={() => cleared(k.id)}>I removed it<span className="sr-only"> from {k.host}</span></Button>
      </li>)}</ul>
    </AlertDescription>
  </Alert>;
}

// ---- Connect, confirm, choose -------------------------------------------------

type Stage = "connect" | "confirm" | "choose";
type Way = "whm" | "ssh";
type Secret = "token" | "password";

// The move's steps, each with what happens in it, shown beside every stage
// so the person knows where they are and what comes next.
const moveSteps: Record<Way, { title: string; what: string }[]> = {
  whm: [
    { title: "Connect with WHM", what: "Sifruno signs in to WHM with your login, lists the accounts, and adds a key for this move to root's SSH keys." },
    { title: "Confirm the SSH key", what: "You confirm the old server's SSH fingerprint once; every copy step checks it." },
    { title: "Choose the website", what: "The account keeps its name, files, databases, users and passwords." },
    { title: "Copy and compare", what: "Files and databases are copied over SSH, then the copy is compared with the old site." },
    { title: "Remove the key", what: "The key leaves the old server over SSH, or through WHM if SSH cannot, and is deleted here." },
  ],
  ssh: [
    { title: "Add the key over SSH", what: "You run one command as root on the old server to add a key for this move." },
    { title: "Confirm the SSH key", what: "You compare the old server's SSH fingerprint and confirm it once." },
    { title: "Choose the website", what: "The account keeps its name, files, databases, users and passwords." },
    { title: "Copy and compare", what: "Files and databases are copied over SSH, then the copy is compared with the old site." },
    { title: "Remove the key", what: "The key is removed from the old server and deleted here." },
  ],
};

const emptyLogin: WHMLogin = { address: "", token: "", password: "", ssh_port: "", tls_fingerprint: "" };

// Where the website is now: the first question of the move.
type From = "cpanel" | "archive" | "server";
const sources: { value: From; title: string; what: string }[] = [
  { value: "cpanel", title: "cPanel server", what: "You can sign in to the old server's WHM, or run one command there as root." },
  { value: "archive", title: "cPanel backup file", what: "You have the full account backup the old host's cPanel made (a cpmove or backup .tar.gz file)." },
  { value: "server", title: "Another Linux server (Apache or nginx)", what: "Websites Apache or nginx serves with PHP-FPM: a plain server, DirectAdmin, or Plesk or HestiaCP running one web server. You can sign in to it as root over SSH." },
];

export function MoveWebsite() {
  const [from, setFrom] = useState<From>();
  const [choice, setChoice] = useState<From>("cpanel");
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (!from) headingRef.current?.focus(); }, [from]);
  if (from === "archive") return <div className="flex w-full max-w-3xl flex-col gap-4"><MoveFromBackup onBack={() => setFrom(undefined)} /></div>;
  if (from === "cpanel") return <MoveFromCPanel onBack={() => setFrom(undefined)} />;
  if (from === "server") return <div className="flex w-full max-w-3xl flex-col gap-4"><StaleKeys /><MoveFromServer onBack={() => setFrom(undefined)} /></div>;
  return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="move-website" data-stage="from">
    <StaleKeys />
    <section className={`${movePanel} flex flex-col gap-6`} aria-labelledby="move-from-heading" data-testid="move-from">
      <div className="flex flex-col gap-1">
        <h2 id="move-from-heading" ref={headingRef} tabIndex={-1} className="outline-none">Where is the website now?</h2>
        <p>Sifruno copies one website at a time: its files, databases, scheduled jobs and certificate. The old site keeps running until you change DNS.</p>
      </div>
      <form onSubmit={(e) => { e.preventDefault(); setFrom(choice); }} className="flex flex-col gap-6">
        <RadioGroup value={choice} onValueChange={(value) => setChoice(value === "archive" || value === "server" ? value : "cpanel")} aria-labelledby="move-from-heading">
          {sources.map((s) => <FieldLabel key={s.value} htmlFor={`move-from-${s.value}`}>
            <Field orientation="horizontal">
              <RadioGroupItem value={s.value} id={`move-from-${s.value}`} data-testid={`move-from-${s.value}`} />
              <FieldContent>
                <FieldTitle>{s.title}</FieldTitle>
                <FieldDescription>{s.what}</FieldDescription>
              </FieldContent>
            </Field>
          </FieldLabel>)}
        </RadioGroup>
        <div><Button type="submit" data-testid="move-from-continue">Continue<ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" /></Button></div>
      </form>
    </section>
  </div>;
}

function MoveFromCPanel({ onBack }: { onBack: () => void }) {
  const navigate = useNavigate();
  const [way, setWay] = useState<Way>("whm");
  const [stage, setStage] = useState<Stage>("connect");
  const [host, setHost] = useState("");
  const [port, setPort] = useState("22");
  // The WHM login lives only in this state until it is sent; it is cleared
  // once the connection is made, and never stored.
  const [login, setLogin] = useState<WHMLogin>(emptyLogin);
  const [secret, setSecret] = useState<Secret>("token");
  const [showSecret, setShowSecret] = useState(false);
  const [certificate, setCertificate] = useState<WHMCertificate>();
  const [touched, setTouched] = useState(false);
  const [source, setSource] = useState<MigrationSource>();
  const [fingerprint, setFingerprint] = useState("");
  const [accounts, setAccounts] = useState<SourceAccount[]>();
  // The account whose PHP version is not installed here, shown with the
  // choice before its move starts.
  const [review, setReview] = useState<SourceAccount>();
  const [php, setPhp] = useState<PhpChoice>("install");
  // The summary replaces the table and its Move button, so focus moves to
  // the summary's heading.
  const reviewRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { if (review) reviewRef.current?.focus(); }, [review]);
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<Problem>();
  // retry runs the step that failed again: every failure's next step ends
  // with "press Try again".
  const [retry, setRetry] = useState<() => void>();
  const [ended, setEnded] = useState("");
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, [stage, way]);
  // The certificate check replaces the Connect button that had focus, so
  // focus moves to its title: read first, then Tab reaches Trust.
  const certificateRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (certificate) certificateRef.current?.focus(); }, [certificate]);

  const hostProblem = checkSourceHost(host), portProblem = checkSourcePort(port);
  const addressProblem = checkWHMAddress(login.address), secretProblem = checkWHMSecret(secret, secret === "token" ? login.token : login.password), sshPortProblem = checkOptionalSSHPort(login.ssh_port);
  const run = async (what: string, work: () => Promise<void>) => {
    setBusy(what); setProblem(undefined); setRetry(undefined);
    try { await work(); } catch (error) { setProblem(problemFrom(error, what)); setRetry(() => () => void run(what, work)); } finally { setBusy(""); }
  };
  const setField = (name: keyof WHMLogin, value: string) => setLogin((l) => ({ ...l, [name]: value }));

  const connectWithWHM = (pinned: string) => {
    void run("Sifruno could not connect to the old server's WHM.", async () => {
      try {
        const connected = await connectWHM({ ...login, tls_fingerprint: pinned }, secret);
        setLogin(emptyLogin); setShowSecret(false); setCertificate(undefined);
        setSource(connected.source); setAccounts(connected.accounts);
        setFingerprint(preferredHostKey(connected.source.host_keys)?.fingerprint ?? ""); setStage("confirm");
      } catch (error) {
        const unconfirmed = certificateToConfirm(error);
        if (!unconfirmed) throw error;
        // Not an error to fix: the certificate is shown for the person to
        // compare and trust. The login was not sent.
        setCertificate(unconfirmed);
      }
    });
  };
  const submitWHM = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (addressProblem || secretProblem || sshPortProblem) return;
    setCertificate(undefined);
    connectWithWHM(login.tls_fingerprint);
  };
  // The confirmed certificate stays pinned for this address: Try again and
  // Connect reuse it, and changing the address forgets it.
  const trust = (fingerprint: string) => {
    setLogin((l) => ({ ...l, tls_fingerprint: fingerprint })); setCertificate(undefined);
    connectWithWHM(fingerprint);
  };
  const connect = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (hostProblem || portProblem) return;
    void run("Sifruno could not connect to the old server.", async () => {
      const opened = await openSource(host, Number(port));
      setSource(opened); setFingerprint(""); setStage("confirm");
    });
  };
  const confirm = (event: FormEvent) => {
    event.preventDefault();
    if (!source || !fingerprint) return;
    void run("The fingerprint was not confirmed.", async () => {
      const pinned = await confirmFingerprint(source.id, fingerprint);
      setSource(pinned);
      // The WHM path listed the accounts already, through WHM.
      if (!accounts) setAccounts(await listSourceAccounts(pinned.id));
      setStage("choose");
    });
  };
  const reload = () => { if (source) void run("The old server's accounts could not be listed.", async () => { setReview(undefined); setAccounts(await listSourceAccounts(source.id)); }); };
  const move = (account: SourceAccount) => {
    if (!source) return;
    void run("The move was not started.", async () => {
      const job = await startMigration(source.id, account.user, { php: phpChoiceFor(account.php_plan, php) });
      void navigate({ to: "/websites/move/$jobId", params: { jobId: job.id } });
    });
  };
  // An account whose PHP version this server does not have is shown with
  // the choice first; any other moves at once, as before.
  const choose = (account: SourceAccount) => {
    if (account.php_plan && !account.php_plan.php_installed) { setReview(account); setPhp("install"); setProblem(undefined); return; }
    move(account);
  };
  const cancel = () => {
    if (!source) return;
    void run("The migration key was not removed.", async () => {
      const result = await cancelSource(source.id);
      // detail says how the key went: proved over SSH, or through WHM.
      setEnded(result.removed_from_source ? `Stopped. ${result.detail || "The old server no longer accepts the migration key."} This server deleted its own copy of the key.` : `Stopped. This server deleted the migration key. ${result.detail}`);
      setSource(undefined); setAccounts(undefined); setReview(undefined); setStage("connect");
    });
  };
  const switchWay = (next: Way) => { setWay(next); setTouched(false); setProblem(undefined); setRetry(undefined); setCertificate(undefined); setLogin(emptyLogin); };

  const heading = (children: ReactNode) => <h2 ref={headingRef} tabIndex={-1} className="outline-none">{children}</h2>;
  const current = stage === "connect" ? 0 : stage === "confirm" ? 1 : 2;
  const secretId = secret === "token" ? "move-whm-token" : "move-whm-password";
  const stop = <StopConfirm label="Stop and remove the key" title="Stop this move?" busy={Boolean(busy)} onStop={cancel} testId="move-stop"
    what={`Sifruno deletes the key it made for this move, here and on ${source?.host ?? "the old server"}. Nothing is copied. To move a website from that server later, start again.`} />;
  const preferred = source ? preferredHostKey(source.host_keys) : undefined;
  // In the connect forms the submit button runs the failed step again with
  // what the form holds now, so after a failure it is the one "Try again"
  // the problem's next step names, not a second button beside Connect.
  const connectLabel = busy ? "Connecting…" : problem ? "Try again" : "Connect";

  return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="move-website" data-stage={stage} data-way={way}>
    <StaleKeys />
    {ended && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle>{ended}</AlertTitle></Alert>}
    <div className={movePanel}>
      <StepOutline steps={moveSteps[source?.via === "whm" ? "whm" : way]} current={current} />
    </div>

    {stage === "connect" && way === "whm" && <section className={`${movePanel} flex flex-col gap-6`} data-testid="move-connect-whm">
      <div className="flex flex-col gap-1">
        {heading("Connect with the old server's WHM login")}
        <p>Move one website account from a cPanel server. Its email and DNS stay where they are; the old site keeps running until you change DNS.</p>
      </div>
      <form noValidate onSubmit={submitWHM} className="flex flex-col gap-6" autoComplete="off">
        <FieldGroup>
          <Field data-invalid={touched && Boolean(addressProblem)}>
            <FieldLabel htmlFor="move-whm-address">WHM address</FieldLabel>
            <FieldDescription id="move-whm-address-help">Such as https://server1.example.com:2087. The port is 2087 unless you give another.</FieldDescription>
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
            <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">SSH port, if it is not 22</summary>
            <Field data-invalid={touched && Boolean(sshPortProblem)} className="mt-3 max-w-40">
              <FieldLabel htmlFor="move-whm-ssh-port">SSH port</FieldLabel>
              <Input id="move-whm-ssh-port" value={login.ssh_port} placeholder="22" onChange={(e) => setField("ssh_port", e.target.value.trim())} inputMode="numeric" autoComplete="off"
                aria-invalid={touched && Boolean(sshPortProblem)} aria-describedby={touched && sshPortProblem ? "move-whm-ssh-port-error" : undefined} />
              {touched && sshPortProblem && <FieldError id="move-whm-ssh-port-error">{sshPortProblem}</FieldError>}
            </Field>
          </details>
        </FieldGroup>
        {certificate && <Alert variant="warning" data-testid="move-certificate">
          <ShieldAlert aria-hidden="true" />
          <AlertTitle ref={certificateRef} tabIndex={-1} className="outline-none">Check WHM's certificate before you go on</AlertTitle>
          <AlertDescription className="flex flex-col gap-3">
            <div>This server does not trust WHM's certificate. cPanel's own self-signed certificate looks like this; so would another machine pretending to be the old server. Your login was not sent.</div>
            <div className="flex flex-col gap-1">
              <span className="font-medium">SHA-256 fingerprint</span>
              <code className="rounded-lg border border-border bg-card p-2 font-mono text-xs break-all text-foreground" data-testid="move-certificate-fingerprint">{certificate.fingerprint}</code>
              <span className="text-xs break-all">{certificate.subject}</span>
            </div>
            <div><span className="font-medium">Next step:</span> Compare it with WHM's certificate on the old server (in WHM: Service Configuration, Manage Service SSL Certificates). Trust it only if it is the same.</div>
            <div className="flex flex-wrap gap-2">
              <Button type="button" disabled={Boolean(busy)} onClick={() => trust(certificate.fingerprint)} data-testid="move-certificate-trust"><ShieldCheck aria-hidden="true" data-icon="inline-start" />Trust this certificate</Button>
              <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={() => setCertificate(undefined)}>Cancel</Button>
            </div>
          </AlertDescription>
        </Alert>}
        {problem && <ProblemBox problem={problem} />}
        {!certificate && <div><Button type="submit" disabled={Boolean(busy)} data-testid="move-whm-connect">{connectLabel}</Button></div>}
      </form>
      <Separator />
      <div className="flex flex-col items-start gap-2 text-sm">
        <span className="text-muted-foreground">No WHM access on the old server?</span>
        <div className="flex flex-wrap gap-2">
          <Button type="button" variant="outline" onClick={() => switchWay("ssh")} data-testid="move-use-ssh">Use SSH instead (no WHM access)</Button>
          <Button type="button" variant="outline" onClick={onBack} data-testid="move-back">Back</Button>
        </div>
      </div>
    </section>}

    {stage === "connect" && way === "ssh" && <section className={`${movePanel} flex flex-col gap-6`} data-testid="move-connect-ssh">
      <div className="flex flex-col gap-1">
        {heading("Connect to the old server over SSH")}
        <p>Without WHM, you add Sifruno's key on the old server yourself: the next step shows one command to run there as root.</p>
      </div>
      <form noValidate onSubmit={connect} className="flex flex-col gap-6">
        <FieldGroup>
          <Field data-invalid={touched && Boolean(hostProblem)}>
            <FieldLabel htmlFor="move-host">Old server</FieldLabel>
            <FieldDescription id="move-host-help">Its host name or IPv4 address, such as server1.example.com.</FieldDescription>
            <Input id="move-host" value={host} onChange={(e) => setHost(e.target.value.trim())} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} inputMode="url" enterKeyHint="next"
              aria-invalid={touched && Boolean(hostProblem)} aria-describedby={touched && hostProblem ? "move-host-help move-host-error" : "move-host-help"} data-testid="move-host" />
            {touched && hostProblem && <FieldError id="move-host-error">{hostProblem}</FieldError>}
          </Field>
          <Field data-invalid={touched && Boolean(portProblem)} className="max-w-40">
            <FieldLabel htmlFor="move-port">SSH port</FieldLabel>
            <Input id="move-port" value={port} onChange={(e) => setPort(e.target.value.trim())} inputMode="numeric" autoComplete="off" enterKeyHint="go"
              aria-invalid={touched && Boolean(portProblem)} aria-describedby={touched && portProblem ? "move-port-error" : undefined} data-testid="move-port" />
            {touched && portProblem && <FieldError id="move-port-error">{portProblem}</FieldError>}
          </Field>
        </FieldGroup>
        {problem && <ProblemBox problem={problem} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={Boolean(busy)} data-testid="move-connect">{connectLabel}</Button>
          <Button type="button" variant="outline" onClick={() => switchWay("whm")}>Connect with the WHM login instead</Button>
          <Button type="button" variant="outline" onClick={onBack}>Back</Button>
        </div>
      </form>
    </section>}

    {stage === "confirm" && source && source.via === "whm" && preferred && <section className={`${movePanel} flex flex-col gap-6`} data-testid="move-confirm">
      <div className="flex flex-col gap-1">
        {heading(<>Confirm the SSH key of <bdi>{source.host}</bdi></>)}
        <p>Sifruno added its key for this move to root's SSH keys through WHM. WHM does not report the server's own SSH key, so Sifruno read it from SSH port {source.port} just now. Confirm it once: every copy step checks that the old server still shows it. The key expires {dateLabel(source.expires_at)}.</p>
      </div>
      <form onSubmit={confirm} className="flex flex-col gap-6">
        <div className="flex flex-col gap-2">
          <span className="text-sm font-medium">{preferred.type} fingerprint</span>
          <code className="rounded-lg border border-border bg-muted p-3 font-mono text-xs break-all text-foreground" data-testid="move-fp">{preferred.fingerprint}</code>
        </div>
        <details className="text-sm">
          <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Check it on the old server yourself</summary>
          <p className="mt-2">As root on the old server, run <code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> (or the file of the type above). It prints the same fingerprint. If it does not, stop: something else answered at this address.</p>
        </details>
        {problem && <ProblemBox problem={problem} onRetry={retry} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={!fingerprint || Boolean(busy)} data-testid="move-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />{busy ? "Checking…" : "Confirm and continue"}</Button>
          {stop}
        </div>
      </form>
    </section>}

    {stage === "confirm" && source && source.via !== "whm" && <section className={`${movePanel} flex flex-col gap-6`} data-testid="move-confirm">
      <div className="flex flex-col gap-1">
        {heading(<>Let Sifruno in to <bdi>{source.host}</bdi></>)}
        <p>Sifruno made a key for this move only. It signs in as root to read and copy the account, and is removed from both servers when the move ends. It expires {dateLabel(source.expires_at)}.</p>
      </div>
      <CopyBlock id="move-install" label="1. Run this as root on the old server" value={source.install_command} />
      <form onSubmit={confirm} className="flex flex-col gap-6">
        <RadioGroup value={fingerprint} onValueChange={(value) => setFingerprint(String(value))} aria-labelledby="move-fp-legend" aria-describedby="move-fp-help">
          <div id="move-fp-legend" className="text-sm font-medium">2. Confirm the old server's fingerprint</div>
          <p id="move-fp-help" className="text-sm">On the old server, run <code>ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code> (or the file of the same type below). Choose the line whose fingerprint is exactly the same. If none matches, stop: something else answered at this address.</p>
          {source.host_keys.map((key) => <FieldLabel key={key.fingerprint} htmlFor={`fp-${key.type}`}>
            <Field orientation="horizontal">
              <RadioGroupItem value={key.fingerprint} id={`fp-${key.type}`} data-testid={`move-fp-${key.type}`} />
              <FieldContent>
                <FieldTitle>{key.type}</FieldTitle>
                <FieldDescription className="font-mono text-xs break-all">{key.fingerprint}</FieldDescription>
              </FieldContent>
            </Field>
          </FieldLabel>)}
        </RadioGroup>
        {problem && <ProblemBox problem={problem} onRetry={retry} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={!fingerprint || Boolean(busy)} data-testid="move-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />{busy ? "Checking…" : "The fingerprint matches"}</Button>
          {stop}
        </div>
      </form>
    </section>}

    {stage === "choose" && source && <section className={`${movePanel} flex flex-col gap-6`} data-testid="move-choose">
      <div className="flex flex-col gap-1">
        {heading(<>Choose the website to move from <bdi>{source.host}</bdi></>)}
        <p>The account keeps its name and its folder <code>/home/&lt;name&gt;/public_html</code>, and its databases keep their names, users and passwords.</p>
      </div>
      {problem && <ProblemBox problem={problem} onRetry={retry} />}
      {accounts && accounts.length === 0 && <p className="text-foreground">The old server has no hosting accounts, so there is nothing to move from it. Press Stop and remove the key, then connect to the server that holds the website.</p>}
      {/* On a phone each account is a stacked row with its Move button in
          reach; from the sm width up it is a table. */}
      {accounts && accounts.length > 0 && !review && <ul role="list" aria-label="Accounts on the old server" className="flex flex-col gap-2 sm:hidden" data-testid="move-accounts-stacked">
        {accounts.map((a) => <li key={a.user} className="flex flex-col gap-2 rounded-lg border border-border p-3" data-user={a.user}>
          <div className="flex flex-wrap items-baseline justify-between gap-2"><code>{a.user}</code><span className="text-sm text-muted-foreground tabular-nums">{a.disk_used_mib} MiB</span></div>
          <div className="text-sm break-all text-foreground"><bdi>{a.domain}</bdi></div>
          <div className="flex flex-wrap items-center gap-2 text-sm">{a.php_plan ? <>PHP {a.php_plan.php}{!a.php_plan.php_installed && <Badge variant="warning">Not installed</Badge>}</> : <span className="text-muted-foreground">PHP {a.php_source || "not named"}</span>}</div>
          {a.problem ? <div className="text-xs text-muted-foreground">{a.problem}</div>
            : <Button variant="outline" className="w-full" onClick={() => choose(a)} disabled={Boolean(busy)} aria-label={`Move ${a.domain}`}>Move</Button>}
        </li>)}
      </ul>}
      {accounts && accounts.length > 0 && !review && <div className="hidden sm:block"><Table data-testid="move-accounts">
        <TableHeader><TableRow><TableHead scope="col">Account</TableHead><TableHead scope="col">Main domain</TableHead><TableHead scope="col">PHP</TableHead><TableHead scope="col" className="text-end">Disk</TableHead><TableHead scope="col"><span className="sr-only">Action</span></TableHead></TableRow></TableHeader>
        <TableBody>{accounts.map((a) => <TableRow key={a.user} data-user={a.user}>
          <TableCell><code>{a.user}</code></TableCell>
          <TableCell className="break-all"><bdi>{a.domain}</bdi>{a.problem && <div className="mt-1 text-xs whitespace-normal text-muted-foreground">{a.problem}</div>}</TableCell>
          <TableCell data-testid={`move-php-${a.user}`}>{a.php_plan ? <span className="flex flex-wrap items-center gap-2">{a.php_plan.php}{!a.php_plan.php_installed && <Badge variant="warning">Not installed</Badge>}</span> : <span className="text-muted-foreground">{a.php_source || "Not named"}</span>}</TableCell>
          <TableCell className="text-end tabular-nums">{a.disk_used_mib} MiB</TableCell>
          <TableCell className="text-end">{!a.problem && <Button size="sm" variant="outline" onClick={() => choose(a)} disabled={Boolean(busy)} aria-label={`Move ${a.domain}`} data-testid={`move-start-${a.user}`}>Move</Button>}</TableCell>
        </TableRow>)}</TableBody>
      </Table></div>}
      {review?.php_plan && <div className="flex flex-col gap-4 border-t border-border pt-6" data-testid="move-account-summary">
        <h3 ref={reviewRef} tabIndex={-1} className="text-base break-all outline-none"><bdi>{review.domain}</bdi></h3>
        <dl className="grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_minmax(0,1fr)]">
          <dt className="text-muted-foreground">Account name here</dt><dd><code>{review.user}</code></dd>
          <dt className="text-muted-foreground">Disk</dt><dd>{review.disk_used_mib} MiB</dd>
          <dt className="text-muted-foreground">PHP</dt><dd data-testid="move-account-php">{phpLine(review.php_plan, review.php_source)}</dd>
        </dl>
        <PhpChoiceField id="move-account-php" plan={review.php_plan} choice={php} onChoice={setPhp} disabled={Boolean(busy)} />
        <div className="flex flex-wrap gap-2">
          <Button type="button" onClick={() => move(review)} disabled={Boolean(busy)} data-testid="move-account-start">{busy === "The move was not started." ? "Starting…" : "Move this website"}</Button>
          <Button type="button" variant="outline" onClick={() => { setReview(undefined); setProblem(undefined); }} disabled={Boolean(busy)} data-testid="move-account-back">Back to the accounts</Button>
        </div>
      </div>}
      <div className="flex flex-wrap gap-2">
        <Button type="button" variant="outline" onClick={reload} disabled={Boolean(busy)}><RefreshCw aria-hidden="true" data-icon="inline-start" />List again</Button>
        {stop}
      </div>
    </section>}
    <div role="status" className="sr-only">{busy}</div>
  </div>;
}

// ---- The move's progress, comparison and cutover --------------------------------

// Locked needs care (nothing failed: the comparison found lines to check);
// allowed is done; ready is the one thing to notice on the page.
const gateText: Record<MigrationRecord["gate"], { title: string; tone: "default" | "success" | "warning" }> = {
  closed: { title: "Cutover locked", tone: "warning" },
  open: { title: "Cutover allowed", tone: "success" },
  accepted: { title: "Cutover allowed with accepted red lines", tone: "success" },
  ready: { title: "Ready: point DNS here", tone: "default" },
};

function Comparison({ job, onChanged }: { job: WebsiteJob; onChanged: (job: WebsiteJob) => void }) {
  const m = job.migration!;
  const v = m.verify;
  const [reason, setReason] = useState("");
  const [touched, setTouched] = useState(false);
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<Problem>();
  const reasonProblem = checkAcceptReason(reason);
  const act = (what: string, work: () => Promise<WebsiteJob>) => {
    setBusy(what); setProblem(undefined);
    work().then(onChanged, (error: unknown) => setProblem(problemFrom(error, what))).finally(() => setBusy(""));
  };
  const accept = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (!reasonProblem) act("The red lines were not accepted.", () => acceptMigration(job.id, reason));
  };
  const gate = gateText[m.gate];
  return <section className="flex flex-col gap-4" aria-labelledby="move-compare" data-testid="move-comparison" data-gate={m.gate}>
    <div className="flex flex-wrap items-center justify-between gap-2">
      <h3 id="move-compare">Compare with the old site</h3>
      <Badge variant={gate.tone} data-testid="move-gate">{gate.title}</Badge>
    </div>
    <p>The copy runs on this server under its own domain; visitors still reach the old server. To look at it yourself, add this line to your computer's hosts file, open the site, then remove the line.</p>
    <CopyBlock id="move-hosts" label="Hosts file line" value={hostsLine(m.address, job.domain)} />
    {v?.running && <p role="status" className="text-foreground" data-testid="move-verify-running">Comparing the copy with the old site…</p>}
    {v && !v.running && <div className="flex flex-col gap-2" data-testid="move-verify">
      <div className="text-sm font-medium" data-testid="move-verdict">{v.verdict}</div>
      {(v.why || v.next) && <Explanation problem={v} />}
      {v.ran && <div className="text-sm text-muted-foreground tabular-nums">Pages: {v.pages_compared} compared, {v.pages_pass} the same, {v.pages_warn} to check, {v.pages_fail} different. Closed URLs (passwords, deny rules, address lists): {v.probes_pass} as the old site, {v.probes_fail} not.</div>}
      {v.problems.length > 0 && <ul className="list-disc ps-6 text-sm" data-testid="move-verify-problems">{v.problems.map((problem) => <li key={problem}>{problem}</li>)}</ul>}
      {v.lines.length > 0 && <TechnicalDetails>{v.lines.join("\n")}</TechnicalDetails>}
    </div>}
    {m.notes.length > 0 && <div className="flex flex-col gap-2" data-testid="move-notes">
      <h4 className="text-sm font-medium">To check before cutover</h4>
      <ul className="list-disc ps-6 text-sm">{m.notes.map((note) => <li key={note}>{note}</li>)}</ul>
    </div>}
    {m.tables.length > 0 && <TechnicalDetails>{m.tables.map((t) => `${t.database}.${t.table}: ${t.source} rows on the old server, ${t.copy} in the copy`).join("\n")}</TechnicalDetails>}
    {problem && <ProblemBox problem={problem} />}
    {m.gate !== "ready" && <div className="flex flex-wrap gap-2">
      <Button variant="outline" disabled={Boolean(busy) || v?.running} onClick={() => act("The comparison was not started.", () => verifyMigration(job.id))} data-testid="move-verify-again"><RefreshCw aria-hidden="true" data-icon="inline-start" />Compare again</Button>
      {(m.gate === "open" || m.gate === "accepted") && <Button disabled={Boolean(busy)} onClick={() => act("The website was not marked ready.", () => readyMigration(job.id))} data-testid="move-ready">Mark ready for cutover</Button>}
    </div>}
    {m.gate === "closed" && v?.ran && !v.running && <form onSubmit={accept} className="flex flex-col gap-4 rounded-lg border border-border p-4" data-testid="move-accept">
      <Field data-invalid={touched && Boolean(reasonProblem)}>
        <FieldLabel htmlFor="move-reason">Accept the red lines on purpose</FieldLabel>
        <FieldDescription id="move-reason-help">If you checked each line and the copy is right anyway, say why. The reason and your name go into the activity log.</FieldDescription>
        <Textarea id="move-reason" rows={3} value={reason} onChange={(e) => setReason(e.target.value)} aria-invalid={touched && Boolean(reasonProblem)}
          aria-describedby={touched && reasonProblem ? "move-reason-help move-reason-error" : "move-reason-help"} data-testid="move-reason" />
        {touched && reasonProblem && <FieldError id="move-reason-error">{reasonProblem}</FieldError>}
      </Field>
      <div><Button type="submit" variant="outline" disabled={Boolean(busy)} data-testid="move-accept-submit">Accept and open the gate</Button></div>
    </form>}
    {m.gate === "ready" && <div className="flex flex-col gap-2" data-testid="move-dns">
      <h4 className="text-sm font-medium">Change these DNS records where the domain's DNS is kept</h4>
      <Table>
        <TableHeader><TableRow><TableHead scope="col">Name</TableHead><TableHead scope="col">Type</TableHead><TableHead scope="col">Points to</TableHead></TableRow></TableHeader>
        <TableBody>{m.dns.map((r) => <TableRow key={r.name}><TableCell className="break-all"><bdi>{r.name}</bdi></TableCell><TableCell>{r.type}</TableCell><TableCell><code>{r.value}</code></TableCell></TableRow>)}</TableBody>
      </Table>
      <p>Leave the MX and other mail records as they are: email stays on the old server. Keep the old server running for 14 days, so you can switch back.</p>
      <p data-testid="move-certificate">{certificateNote(m)}</p>
    </div>}
    <div role="status" className="sr-only">{busy}</div>
  </section>;
}

function Activity({ m }: { m: MigrationRecord }) {
  return <details className="text-sm" data-testid="move-activity">
    <summary className="w-fit cursor-pointer text-muted-foreground hover:text-foreground">Activity log ({m.activity.length})</summary>
    <ol role="list" className="mt-2 flex flex-col gap-2">{m.activity.map((a, i) => <li key={`${a.at}-${i}`} className="flex flex-col">
      <span className="text-xs text-muted-foreground">{dateLabel(a.at)} · {a.actor}</span><span>{a.what}</span>
    </li>)}</ol>
  </details>;
}

export function MoveJob({ jobId }: { jobId: string }) {
  const { revision } = useShell();
  const badId = !validJobId(jobId);
  const [job, setJob] = useState<WebsiteJob>();
  const [problem, setProblem] = useState<Problem>();
  const [attempt, setAttempt] = useState(0);
  const headingRef = useRef<HTMLHeadingElement>(null);

  // Poll while the copy or a comparison runs.
  useEffect(() => {
    if (badId) return;
    let live = true;
    let timer: number | undefined;
    const controller = new AbortController();
    const poll = async () => {
      try {
        const next = await getMigrationJob(jobId, { signal: controller.signal });
        if (!live) return;
        setJob(next); setProblem(undefined);
        if (next.state === "running" || next.migration?.verify?.running) timer = window.setTimeout(() => void poll(), 2000);
      } catch (error) {
        if (!live) return;
        const found = problemFrom(error, "The move's progress could not be loaded.");
        setProblem(found);
        if (found.status === 0 || found.status >= 500) timer = window.setTimeout(() => void poll(), 5000);
      }
    };
    void poll();
    return () => { live = false; window.clearTimeout(timer); controller.abort(); };
  }, [badId, jobId, revision, attempt]);
  const view = job ? job.state : "other";
  useEffect(() => { headingRef.current?.focus(); }, [view]);

  if (badId) return <ProblemBox problem={{ what: "This move was not found.", why: "The address does not point to a move.", next: "Start again from Move a website here.", technical: "job id is not 32 lowercase hex characters", status: 404 }} />;
  if (!job) return problem ? <ProblemBox problem={problem} onRetry={() => setAttempt((n) => n + 1)} /> : <div className="w-full max-w-3xl" aria-busy="true"><span role="status" className="sr-only">Loading the move</span><Skeleton className="h-52 w-full" /></div>;

  const m = job.migration!;
  const { done, total } = jobProgress(job);
  const heading = (children: ReactNode) => <h2 ref={headingRef} tabIndex={-1} className="break-words outline-none">{children}</h2>;
  const name = job.domain || m.source_user;
  const stepsDone = `${done} of ${total} steps done`;
  return <section className={`${movePanel} flex w-full max-w-3xl flex-col gap-6`} aria-busy={job.state === "running" || undefined} data-testid="move-job" data-state={job.state}>
    <div className="flex items-start gap-3">
      {job.state === "succeeded" ? <CircleCheck className="size-6 shrink-0 translate-y-0.5 text-success" aria-hidden="true" /> : job.state === "failed" ? <CircleX className="size-6 shrink-0 translate-y-0.5 text-destructive" aria-hidden="true" /> : null}
      <div className="flex min-w-0 flex-col gap-1">
        {heading(job.state === "running" ? <>Moving <bdi>{name}</bdi> from <bdi>{m.source_host}</bdi></> : job.state === "succeeded" ? <><bdi>{name}</bdi> is copied to this server</> : <>The move of <bdi>{name}</bdi> stopped</>)}
        {job.state === "running" && <p>This can take a while for a large site. You can leave this page: the move keeps running on the server.</p>}
      </div>
    </div>
    {/* What went wrong is the panel's problem alert: what, why, the next
        step, and the step, job and the tool's words under Technical details. */}
    {job.state === "failed" && <ProblemBox problem={{ what: job.error?.what || "The website was not moved.", why: job.error?.why ?? "", next: job.error?.next || "Start again from Move a website here.",
      technical: [job.error?.step && `Step: ${job.error.step}`, `Job: ${job.id}`, job.error?.technical].filter(Boolean).join("\n"), status: 0 }} />}
    {problem && <ProblemBox problem={problem} onRetry={() => setAttempt((n) => n + 1)} />}
    {job.state === "running" && <Progress value={done} max={total} getAriaValueText={() => stepsDone} data-testid="move-progress">
      <ProgressLabel>Copying the website</ProgressLabel>
      <ProgressValue>{() => stepsDone}</ProgressValue>
    </Progress>}
    {job.state === "succeeded" && <Comparison job={job} onChanged={setJob} />}
    <StepList steps={job.steps} ended={job.state !== "running"} />
    <Activity m={m} />
    {job.state !== "running" && <Separator />}
    <div className="flex flex-wrap gap-2 empty:hidden">
      {job.state === "succeeded" && job.result?.account_id && <Link to="/websites/sites/$accountId" params={{ accountId: job.result.account_id }} className={buttonVariants({ variant: "outline" })}>Open the website's page<ArrowRight className="rtl:rotate-180" aria-hidden="true" data-icon="inline-end" /></Link>}
      {job.state === "failed" && <Link to="/websites/move" className={buttonVariants()}>Move a website here</Link>}
    </div>
  </section>;
}
