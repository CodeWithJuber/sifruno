import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { CircleCheck, Eye, EyeOff, FileWarning, ShieldCheck } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldError, FieldGroup, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Textarea } from "@/components/ui/textarea";
import { checkSourceHost, checkSourcePort } from "@/lib/migration-api";
import type { RootLogin } from "@/lib/migration-api";
import { checkAccountName, checkPrivateKey, checkRootPassword, checkTypedDatabase, serverName, takesTypedDatabase, typedDatabaseFields } from "@/lib/migration-server";
import type { SiteItem, TypedDatabase } from "@/lib/migration-server";
import { groupNotes, moveSteps, notePart } from "@/lib/move-page";
import { CopyBlock, FingerprintChoice, MoveStage, NoteGroups, PhpChoiceField, ProblemBox, StopConfirm, focusFirst } from "@/MoveParts";
import { acts, useServerMove } from "@/move-state";
import { TechnicalDetails } from "@/NewWebsite";

// "Move a website here" from another Linux server: one whose websites
// Apache or nginx serves with PHP-FPM, or OpenLiteSpeed with LSPHP
// (CyberPanel). The admin connects over SSH and
// confirms the server's fingerprint; then the panel's key for this move
// gets onto the server, by a line the admin runs there as root, or with
// root's password or a private key (useServerMove keeps it until it is
// sent, then clears it). The panel then reads the websites the web server
// serves and shows, for the one picked, what moves and what will not,
// before anything is made here. For a website that is not WordPress the
// admin may type its database's name, user and password; the screen holds
// them until the move starts, then clears them.

const steps = moveSteps.server;
type Way = "command" | "password" | "key";
const ways: { value: Way; title: string }[] = [
  { value: "command", title: "Run one line as root there (recommended)" },
  { value: "password", title: "Root's password" },
  { value: "key", title: "A private key root accepts" },
];
const noDatabase: TypedDatabase = { name: "", user: "", password: "" };
const how = <p>The key is removed from both servers when the move ends. Email, DNS and FTP accounts stay on the old server, and the old websites keep running until you change DNS.</p>;

// One thing that does not move, or stops the move: plain words, and the
// file and line it came from under Technical details.
function ItemText({ item }: { item: SiteItem }) {
  return <span className="flex min-w-0 flex-col gap-1">
    <span className="text-foreground">{item.text}</span>
    {item.where && <TechnicalDetails className="text-xs">{item.where}</TechnicalDetails>}
  </span>;
}

function ItemList({ items, testid }: { items: SiteItem[]; testid: string }) {
  return <ul role="list" className="flex flex-col gap-2 text-sm" data-testid={testid}>
    {items.map((item, i) => <li key={i} className="flex gap-2">
      <FileWarning aria-hidden="true" className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" />
      <ItemText item={item} />
    </li>)}
  </ul>;
}

export function MoveFromServer({ onBack, resumeId, onSource }: { onBack: () => void; resumeId: string | undefined; onSource: (id: string | undefined) => void }) {
  const move = useServerMove(resumeId);
  const { stage, source, fingerprint, sites, picked, site, account, php, ended, busy, problem, retry } = move;
  // The open Source goes into the address; a stopped or lost one leaves it.
  useEffect(() => {
    if (source) onSource(source.id);
    else if (!busy && (ended || problem)) onSource(undefined);
  }, [source, busy, ended, problem, onSource]);
  const [host, setHost] = useState("");
  const [port, setPort] = useState("22");
  const [touched, setTouched] = useState(false);
  const [way, setWay] = useState<Way>("command");
  // Root's password or key lives only in this state until it is sent; it
  // is cleared once it was used, and never stored.
  const [password, setPassword] = useState("");
  const [privateKey, setPrivateKey] = useState("");
  const [passphrase, setPassphrase] = useState("");
  const [showSecret, setShowSecret] = useState(false);
  // The database typed in for a website that is not WordPress: in this
  // state only, until the move starts or another website is picked.
  const [database, setDatabase] = useState<TypedDatabase>(noDatabase);
  const [showDbPassword, setShowDbPassword] = useState(false);
  useEffect(() => { setDatabase(noDatabase); setShowDbPassword(false); }, [picked]);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => { headingRef.current?.focus(); }, [stage]);
  useEffect(() => { setTouched(false); setShowSecret(false); }, [stage, way, picked]);
  // After Stop the notice takes focus (it says what was removed) and the
  // empty form shows no errors until it is used again.
  const endedRef = useRef<HTMLDivElement>(null);
  useEffect(() => { if (ended) { setTouched(false); endedRef.current?.focus(); } }, [ended]);

  const hostProblem = checkSourceHost(host), portProblem = checkSourcePort(port);
  const secretProblem = way === "password" ? checkRootPassword(password) : way === "key" ? checkPrivateKey(privateKey) : undefined;
  const forgetSecret = () => { setPassword(""); setPrivateKey(""); setPassphrase(""); setShowSecret(false); };
  const forgetDatabase = () => { setDatabase(noDatabase); setShowDbPassword(false); };
  const accountProblem = checkAccountName(account);
  const typed = Boolean(site && takesTypedDatabase(site));
  const dbProblems = typed ? checkTypedDatabase(database) : {};
  const dbField = (key: keyof TypedDatabase) => ({
    value: database[key], onChange: (e: { target: { value: string } }) => { const value = e.target.value; setDatabase((d) => ({ ...d, [key]: value })); },
    autoComplete: "off", autoCapitalize: "none", autoCorrect: "off", spellCheck: false,
    "aria-invalid": touched && Boolean(dbProblems[key]),
    "aria-describedby": touched && dbProblems[key] ? `move-db-${key}-help move-db-${key}-error` : `move-db-${key}-help`,
  });
  const connect = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (hostProblem || portProblem) { focusFirst(Boolean(hostProblem) && "move-server-host", Boolean(portProblem) && "move-server-port"); return; }
    move.connect(host, Number(port));
  };
  const confirm = (event: FormEvent) => { event.preventDefault(); move.confirm(); };
  const letIn = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (secretProblem) { focusFirst(secretId); return; }
    const login: RootLogin = way === "password" ? { password } : { private_key: privateKey.trim(), passphrase };
    move.letIn(way === "command" ? undefined : login, forgetSecret);
  };
  const start = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (accountProblem || dbProblems.name || dbProblems.user || dbProblems.password) {
      focusFirst(Boolean(accountProblem) && "move-account", Boolean(dbProblems.name) && "move-db-name", Boolean(dbProblems.user) && "move-db-user", Boolean(dbProblems.password) && "move-db-password");
      return;
    }
    move.start(typed ? typedDatabaseFields(database) : undefined, forgetDatabase);
  };

  const current = { connect: 0, confirm: 1, letin: 2, choose: 3 }[stage];
  const stop = <StopConfirm label="Stop and remove the key" title="Stop this move?" busy={Boolean(busy)} onStop={() => move.cancel(() => { forgetSecret(); forgetDatabase(); })} testId="move-stop"
    what={`The panel deletes the key it made for this move, here and on ${source?.host ?? "the old server"} if it got there. Nothing is copied. To move a website from that server later, start again.`} />;
  const secretId = way === "password" ? "move-root-password" : "move-root-key";
  const stage_ = (props: { title: ReactNode; lead?: ReactNode; testId: string; children: ReactNode }) =>
    <MoveStage steps={steps} current={current} headingRef={headingRef} how={how} {...props} />;

  return <div className="flex flex-col gap-4" data-testid="move-server" data-stage={stage}>
    {ended && <Alert variant="success" role="status"><CircleCheck aria-hidden="true" /><AlertTitle ref={endedRef} tabIndex={-1} className="outline-none">{ended}</AlertTitle></Alert>}

    {stage === "connect" && stage_({ title: "Connect to the old server over SSH", lead: "Apache or nginx with PHP-FPM, or OpenLiteSpeed (CyberPanel or DirectAdmin), signed in as root.", testId: "move-server-connect", children:
      <form noValidate onSubmit={connect} className="flex flex-col gap-6">
        <FieldGroup className="sm:flex-row">
          <Field data-invalid={touched && Boolean(hostProblem)} className="sm:flex-1">
            <FieldLabel htmlFor="move-server-host">Old server</FieldLabel>
            <FieldDescription id="move-server-host-help">Host name or IPv4 address</FieldDescription>
            <Input id="move-server-host" name="host" value={host} onChange={(e) => setHost(e.target.value.trim())} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} inputMode="url" enterKeyHint="next"
              aria-invalid={touched && Boolean(hostProblem)} aria-describedby={touched && hostProblem ? "move-server-host-help move-server-host-error" : "move-server-host-help"} data-testid="move-host" />
            {touched && hostProblem && <FieldError id="move-server-host-error">{hostProblem}</FieldError>}
          </Field>
          <Field data-invalid={touched && Boolean(portProblem)} className="sm:max-w-32">
            <FieldLabel htmlFor="move-server-port">SSH port</FieldLabel>
            <FieldDescription id="move-server-port-help">Usually 22</FieldDescription>
            <Input id="move-server-port" name="port" value={port} onChange={(e) => setPort(e.target.value.trim())} inputMode="numeric" autoComplete="off" enterKeyHint="go"
              aria-invalid={touched && Boolean(portProblem)} aria-describedby={touched && portProblem ? "move-server-port-help move-server-port-error" : "move-server-port-help"} data-testid="move-port" />
            {touched && portProblem && <FieldError id="move-server-port-error">{portProblem}</FieldError>}
          </Field>
        </FieldGroup>
        {problem && <ProblemBox problem={problem} onRetry={retry} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={Boolean(busy)} data-testid="move-connect">{busy ? "Connecting…" : "Connect"}</Button>
          <Button type="button" variant="ghost" onClick={onBack} data-testid="move-back">Back</Button>
        </div>
      </form> })}

    {stage === "confirm" && source && stage_({ title: <>Confirm the SSH key of <bdi translate="no">{source.host}</bdi></>, lead: "Nothing is sent to the old server before you confirm.", testId: "move-confirm", children:
      <form onSubmit={confirm} className="flex flex-col gap-6">
        <FingerprintChoice keys={source.host_keys} value={fingerprint} onChange={move.setFingerprint} label="The old server's SSH key" />
        {problem && <ProblemBox problem={problem} onRetry={retry} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={!fingerprint || Boolean(busy)} data-testid="move-confirm-fp"><ShieldCheck aria-hidden="true" data-icon="inline-start" />{busy ? "Checking…" : "The fingerprint matches"}</Button>
          {stop}
        </div>
      </form> })}

    {stage === "letin" && source && stage_({ title: <>Add the key on <bdi translate="no">{source.host}</bdi></>, testId: "move-letin", children:
      <form noValidate onSubmit={letIn} className="flex flex-col gap-6" autoComplete="off">
        <FieldSet>
          <FieldLegend variant="label">How the key gets there</FieldLegend>
          <RadioGroup value={way} onValueChange={(value) => { setWay(value === "password" || value === "key" ? value : "command"); setTouched(false); forgetSecret(); }}>
            {ways.map((w) => <FieldLabel key={w.value} htmlFor={`move-way-${w.value}`}>
              <Field orientation="horizontal">
                <RadioGroupItem value={w.value} id={`move-way-${w.value}`} data-testid={`move-way-${w.value}`} />
                <FieldContent>
                  <FieldTitle>{w.title}</FieldTitle>
                </FieldContent>
              </Field>
            </FieldLabel>)}
          </RadioGroup>
        </FieldSet>
        {way === "command" && <CopyBlock id="move-install" label="Run this as root on the old server, then press Continue" value={source.install_command} />}
        {way === "password" && <Field data-invalid={touched && Boolean(secretProblem)}>
          <FieldLabel htmlFor={secretId}>Root's password on the old server</FieldLabel>
          <FieldDescription id="move-secret-help">Sent once to the server you confirmed. Never stored or shown again.</FieldDescription>
          <div className="flex gap-2">
            {/* autocomplete off: this is another server's login, not one for this panel to save. */}
            <Input id={secretId} name="root-password" type={showSecret ? "text" : "password"} className="min-w-0 flex-1" value={password} onChange={(e) => setPassword(e.target.value)}
              autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} enterKeyHint="go"
              aria-invalid={touched && Boolean(secretProblem)} aria-describedby={touched && secretProblem ? "move-secret-help move-secret-error" : "move-secret-help"} data-testid="move-root-password" />
            <Button type="button" variant="outline" className="shrink-0" aria-pressed={showSecret} aria-controls={secretId} onClick={() => setShowSecret((v) => !v)}>
              {showSecret ? <EyeOff aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}Show
            </Button>
          </div>
          {touched && secretProblem && <FieldError id="move-secret-error">{secretProblem}</FieldError>}
        </Field>}
        {way === "key" && <>
          <Field data-invalid={touched && Boolean(secretProblem)}>
            <FieldLabel htmlFor={secretId}>Private key</FieldLabel>
            <FieldDescription id="move-secret-help">The whole key root accepts there, from its -----BEGIN line to its -----END line. Sent once to {source.host} to add the move's key. Never stored, logged or shown again.</FieldDescription>
            <Textarea id={secretId} name="root-private-key" rows={6} className="font-mono text-xs" value={privateKey} onChange={(e) => setPrivateKey(e.target.value)}
              autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false}
              aria-invalid={touched && Boolean(secretProblem)} aria-describedby={touched && secretProblem ? "move-secret-help move-secret-error" : "move-secret-help"} data-testid="move-root-key" />
            {touched && secretProblem && <FieldError id="move-secret-error">{secretProblem}</FieldError>}
          </Field>
          <Field>
            <FieldLabel htmlFor="move-root-passphrase">Its passphrase, if it has one</FieldLabel>
            <Input id="move-root-passphrase" name="root-key-passphrase" type="password" value={passphrase} onChange={(e) => setPassphrase(e.target.value)} autoComplete="off" data-testid="move-root-passphrase" />
          </Field>
        </>}
        {problem && <ProblemBox problem={problem} onRetry={way === "command" ? retry : undefined} />}
        <div className="flex flex-wrap gap-2">
          <Button type="submit" disabled={Boolean(busy)} data-testid="move-letin-go">{busy ? (way === "command" ? "Reading the websites…" : "Adding the key…") : way === "command" ? "Continue" : "Add the key"}</Button>
          {stop}
        </div>
      </form> })}

    {stage === "choose" && source && sites && stage_({ title: <>Choose the website on <bdi translate="no">{source.host}</bdi></>, lead: "Nothing is made here until you press Move this website.", testId: "move-choose", children:
      <form noValidate onSubmit={start} className="flex flex-col gap-6">
        <div className="grid gap-6 lg:grid-cols-[minmax(0,2fr)_minmax(0,3fr)]">
          {sites.length > 5 ? <Field>
            <FieldLabel htmlFor="move-site-select">Website on the old server</FieldLabel>
            <NativeSelect id="move-site-select" value={picked} onChange={(e) => move.pick(e.target.value)} data-testid="move-site-select">
              {sites.map((s) => <NativeSelectOption key={s.domain} value={s.domain}>{s.domain}{s.movable ? "" : " (cannot move as it is)"}</NativeSelectOption>)}
            </NativeSelect>
          </Field> : <>
            <RadioGroup value={picked} onValueChange={(value) => move.pick(String(value))} aria-label="Websites on the old server">
              {sites.map((s) => <FieldLabel key={s.domain} htmlFor={`move-site-${s.domain}`}>
                <Field orientation="horizontal">
                  <RadioGroupItem value={s.domain} id={`move-site-${s.domain}`} data-testid={`move-site-${s.domain}`} />
                  <FieldContent>
                    <FieldTitle className="flex-wrap break-all"><bdi translate="no">{s.domain}</bdi>{!s.movable && <Badge variant="warning">Cannot move as it is</Badge>}</FieldTitle>
                    <FieldDescription className="break-words">{serverName(s)}{s.wordpress ? ", WordPress" : ""}</FieldDescription>
                  </FieldContent>
                </Field>
              </FieldLabel>)}
            </RadioGroup>
          </>}

          {site && <div className="flex min-w-0 flex-col gap-4" data-testid="move-site-summary">
            <h3 className="text-base break-all"><bdi translate="no">{site.domain}</bdi></h3>
            <details className="text-sm" data-testid="move-site-facts"><summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">What moves</summary>
            <dl className="mt-3 grid grid-cols-1 gap-x-6 gap-y-2 text-sm sm:grid-cols-[max-content_minmax(0,1fr)]">
              <dt className="text-muted-foreground">Web server</dt><dd>{serverName(site)}{site.www && <>, also answers <bdi translate="no">www.{site.domain}</bdi></>}</dd>
              {site.doc_root && <><dt className="text-muted-foreground">Files</dt><dd className="break-words"><code translate="no">{site.doc_root}</code>{site.owner && <> (owner <code translate="no">{site.owner}</code>)</>}</dd></>}
              <dt className="text-muted-foreground">PHP</dt><dd data-testid="move-site-php">PHP {site.php_plan?.php ?? site.php}{site.php_source && ` (${site.php_source} on the old server)`}{site.php_plan && !site.php_plan.php_installed && ", not on this server yet"}</dd>
              <dt className="text-muted-foreground">Database</dt><dd className="break-words">{site.database ? <><code translate="no">{site.database}</code>, with its user and password</> : typed ? "Not read from the website: type it below if it has one" : "None found"}</dd>
              <dt className="text-muted-foreground">Certificate</dt><dd>{site.certificate ? "Copied if it is valid for 7 more days" : "None; a temporary one that browsers warn about until this server gets a real one"}</dd>
            </dl></details>
            {site.refused.length > 0 && <Alert variant="warning" data-testid="move-site-refused">
              <FileWarning aria-hidden="true" />
              <AlertTitle>This website cannot move as it is</AlertTitle>
              <AlertDescription className="flex flex-col gap-3">
                <div>Its web server has settings this server does not convert, so the copy would behave differently.</div>
                <ItemList items={site.refused} testid="move-site-refused-list" />
                <div><span className="font-medium">Next step:</span> Leave it on the old server for now, or change those lines there (Technical details names each file and line), then press Read the websites again.</div>
              </AlertDescription>
            </Alert>}
            {site.not_carried.length > 0 && <details className="text-sm" data-testid="move-site-not-carried">
              <summary className="w-fit cursor-pointer py-1 text-muted-foreground hover:text-foreground">What will not move, or moves differently ({site.not_carried.length})</summary>
              {/* By part, databases open: a database left behind is the one to see first. */}
              <div className="mt-2"><NoteGroups groups={groupNotes(site.not_carried, (item) => notePart(item.text, item.part))} render={(item) => <ItemText item={item} />} testId="move-site-not-carried-list" /></div>
            </details>}
            {site.movable && site.php_plan && !site.php_plan.php_installed && <PhpChoiceField id="move-site-php" plan={site.php_plan} choice={php} onChoice={move.setPhp} disabled={Boolean(busy)} />}
            {site.movable && <Field data-invalid={touched && Boolean(accountProblem)} className="max-w-sm">
              <FieldLabel htmlFor="move-account">Hosting account name here</FieldLabel>
              <FieldDescription id="move-account-help">3 to 32 lowercase letters, digits or _</FieldDescription>
              <Input id="move-account" name="account" value={account} onChange={(e) => move.setAccount(e.target.value.trim())} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} enterKeyHint="go"
                aria-invalid={touched && Boolean(accountProblem)} aria-describedby={touched && accountProblem ? "move-account-help move-account-error" : "move-account-help"} data-testid="move-account" />
              {touched && accountProblem && <FieldError id="move-account-error">{accountProblem}</FieldError>}
            </Field>}
            {typed && <FieldSet className="max-w-xl" data-testid="move-site-database">
              <FieldLegend variant="label">The website's database, if it has one</FieldLegend>
              <FieldDescription>This website is not WordPress, so Sifruno cannot tell which database it uses. Type the ones its configuration gives, or leave all three empty to move it without a database.</FieldDescription>
              <details className="text-sm text-muted-foreground">
                <summary className="w-fit cursor-pointer py-1 hover:text-foreground">What Sifruno does with them</summary>
                <p className="mt-1">Sifruno signs in to the old server's database with them to check that the database is this website's, then copies it under the account's name. It does not change the website's configuration, so the move names what to put there.</p>
              </details>
              <FieldGroup className="sm:flex-row">
                <Field data-invalid={touched && Boolean(dbProblems.name)} className="sm:flex-1">
                  <FieldLabel htmlFor="move-db-name">Database name</FieldLabel>
                  <FieldDescription id="move-db-name-help">On the old server</FieldDescription>
                  <Input id="move-db-name" name="database-name" {...dbField("name")} data-testid="move-db-name" />
                  {touched && dbProblems.name && <FieldError id="move-db-name-error">{dbProblems.name}</FieldError>}
                </Field>
                <Field data-invalid={touched && Boolean(dbProblems.user)} className="sm:flex-1">
                  <FieldLabel htmlFor="move-db-user">Database user</FieldLabel>
                  <FieldDescription id="move-db-user-help">The one the website signs in with</FieldDescription>
                  <Input id="move-db-user" name="database-user" {...dbField("user")} data-testid="move-db-user" />
                  {touched && dbProblems.user && <FieldError id="move-db-user-error">{dbProblems.user}</FieldError>}
                </Field>
              </FieldGroup>
              <Field data-invalid={touched && Boolean(dbProblems.password)}>
                <FieldLabel htmlFor="move-db-password">That user's password</FieldLabel>
                <FieldDescription id="move-db-password-help">Sent once when the move starts. Never stored or shown again.</FieldDescription>
                <div className="flex gap-2">
                  {/* autocomplete off: this is the old website's database login, not one for this panel to save. */}
                  <Input id="move-db-password" name="database-password" type={showDbPassword ? "text" : "password"} className="min-w-0 flex-1" {...dbField("password")} enterKeyHint="go" data-testid="move-db-password" />
                  <Button type="button" variant="outline" className="shrink-0" aria-pressed={showDbPassword} aria-controls="move-db-password" onClick={() => setShowDbPassword((v) => !v)}>
                    {showDbPassword ? <EyeOff aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}Show
                  </Button>
                </div>
                {touched && dbProblems.password && <FieldError id="move-db-password-error">{dbProblems.password}</FieldError>}
              </Field>
            </FieldSet>}
          </div>}
        </div>
        {problem && <ProblemBox problem={problem} onRetry={retry} />}
        <div className="flex flex-wrap gap-2">
          {site?.movable && <Button type="submit" disabled={Boolean(busy)} data-testid="move-site-start">{busy === acts.start.doing ? "Starting…" : "Move this website"}</Button>}
          <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={move.reread}>Read the websites again</Button>
          {stop}
        </div>
      </form> })}
    <div role="status" className="sr-only">{busy}</div>
  </div>;
}
