import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { CircleCheck, ExternalLink, Info, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { StepList } from "@/components/job-steps";
import { ProblemAlert } from "@/components/problem-alert";
import { RetryButton } from "@/components/retry-button";
import { ShowSecret } from "@/components/show-secret";
import { createWebsite, findWebsite, foundState, jobSaid, lostSaid, readJob, readWebsite, removeManage, retryPause, saveManage, ServersError, serverName, setWebsiteState, siteAddress, unknownWhy, whatFailed, withoutPassword } from "@/lib/servers-api";
import type { Job, Managed, NewWebsite, Other, Said, Website } from "@/lib/servers-api";
import { reasonCount, reasonHint, reasonLabel, reasonProblem, trimReason } from "@/lib/suspend-reason";
import { checkAdminEmail, checkAdminPassword, checkAdminUser, checkDomain, checkPhpVersion, checkTitle, defaultPhpVersion, phpVersions } from "@/lib/wordpress-api";
import { phpLabel } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { SuspensionReason } from "@/websites/SuspensionReason";
import { problemFrom, useChange } from "@/websites/state";
import type { Problem } from "@/websites/state";
import "./new-website.css";

// Managing websites on another server, from the Servers page: the second
// token, suspend and resume, and a new WordPress website. A change is sent
// once. When its answer is lost the form does not offer it again: it reads
// the website on that server and says what it is now.

type Close = { onDone: (message: Said) => void; onCancel: () => void };

const useCsrf = () => useShell().viewer.session?.csrf_token ?? "";
const Name = ({ children }: { children: string }) => <bdi translate="no" className="wrap-anywhere">{children}</bdi>;
const Head = ({ title, children }: { title: ReactNode; children?: ReactNode }) => <DialogHeader>
  <DialogTitle className="leading-snug wrap-anywhere">{title}</DialogTitle>
  {children && <DialogDescription className="text-start wrap-anywhere">{children}</DialogDescription>}
</DialogHeader>;

// ---- The second token -------------------------------------------------------

export function ManageForm({ server, revision, onDone, onCancel }: { server: Other; revision: number } & Close) {
  const csrf = useCsrf();
  const ids = useId();
  const change = useChange<"save">();
  const [token, setToken] = useState("");
  const [missing, setMissing] = useState("");
  const busy = Boolean(change.busy);
  const name = serverName(server);
  const failed = change.failed("save");
  const save = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    if (!token.trim()) {
      setMissing("Paste the Websites only token you created on that server.");
      document.getElementById(`${ids}-token`)?.focus();
      return;
    }
    void change.run("save", whatFailed.manage, () => saveManage(server.id, token, revision, csrf),
      () => { onDone({ done: `This panel can now manage websites on ${name}.`, more: "Use the menu of the server, or of one of its websites below." }); return ""; });
  };
  return <form method="post" onSubmit={save} noValidate className="grid min-w-0 gap-4" data-testid="server-manage-form">
    <Head title={<>{server.manage ? "Replace the token for managing websites on" : "Manage websites on"} <Name>{name}</Name></>}>
      With a second token this panel can suspend a website there, resume it, and make a new WordPress website. Deleting a website stays with that server's own panel.
    </Head>
    <Alert variant="warning" data-testid="server-manage-warning">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>Read this before you save it</AlertTitle>
      <AlertDescription>
        <ul className="flex list-disc flex-col gap-1 ps-4">
          <li>The token can do more than this page does: it can also delete websites on that server, and change their PHP version, disk limit and plan.</li>
          <li>It is kept on this server. Whoever breaks into this server could do all of that there.</li>
          <li>Revoking the token on that server, under Security, API tokens, ends it at once.</li>
        </ul>
      </AlertDescription>
    </Alert>
    <Field data-invalid={missing ? true : undefined}>
      <FieldLabel htmlFor={`${ids}-token`}>Websites only token</FieldLabel>
      <Input id={`${ids}-token`} type="password" dir="ltr" autoComplete="off" spellCheck={false} value={token} disabled={busy} aria-invalid={missing ? true : undefined}
        aria-describedby={`${ids}-hint${missing ? ` ${ids}-error` : ""}`} onChange={(event) => { setToken(event.target.value); setMissing(""); }} data-testid="server-manage-token" />
      <FieldDescription id={`${ids}-hint`} className="text-start">Create it on that server under Security, API tokens, with Websites only access. It is never shown again.</FieldDescription>
      {missing && <FieldError id={`${ids}-error`} data-testid="server-manage-token-error"><span className="sr-only">Error: </span>{missing}</FieldError>}
    </Field>
    {failed && <ProblemAlert problem={failed} testId="server-manage-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <BusyButton type="submit" busy={busy} busyLabel="Checking…" data-testid="server-manage-save">Save the token</BusyButton>
    </DialogFooter>
  </form>;
}

export function StopManageForm({ server, revision, onDone, onCancel }: { server: Other; revision: number } & Close) {
  const csrf = useCsrf();
  const change = useChange<"remove">();
  const busy = Boolean(change.busy);
  const name = serverName(server);
  const failed = change.failed("remove");
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    void change.run("remove", whatFailed.unmanage, () => removeManage(server.id, revision, csrf),
      () => { onDone({ done: `This panel no longer manages websites on ${name}.`, more: "Revoke the token on that server too, under Security, API tokens." }); return ""; });
  };
  return <form method="post" onSubmit={submit} className="grid min-w-0 gap-4" data-testid="server-unmanage-form">
    <Head title={<>Stop managing websites on <Name>{name}</Name>?</>}>This panel forgets the second token and only looks at that server from then on. Its websites stay as they are. The token still exists there until you revoke it under Security, API tokens.</Head>
    {failed && <ProblemAlert problem={failed} testId="server-unmanage-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Keep it</Button>
      <BusyButton type="submit" variant="destructive" busy={busy} busyLabel="Removing…" data-testid="server-unmanage-confirm">Stop managing</BusyButton>
    </DialogFooter>
  </form>;
}

// ---- Suspend and resume -------------------------------------------------------

// The website as that server has it now: the last look's answer, or nothing
// while there is none. A new look takes the old answer away first, so a state
// from before a change is never shown after it.
function useWebsiteThere(site: Managed) {
  const [now, setNow] = useState<Website>();
  const [problem, setProblem] = useState<Problem>();
  const [looking, setLooking] = useState(true);
  const round = useRef(0);
  const look = async () => {
    const mine = ++round.current;
    setNow(undefined); setLooking(true);
    const [value, error] = await readWebsite(site.server, site.id).then((v) => [v, undefined] as const, (e: unknown) => [undefined, e] as const);
    if (round.current !== mine) return;
    setNow(value); setProblem(value ? undefined : problemFrom(error, whatFailed.website)); setLooking(false);
  };
  useEffect(() => { void look(); return () => { round.current += 1; }; }, []); // once for each opening
  return { now, problem, looking, look };
}

// lost is a change from before whose answer was lost: what was asked for, and
// what this panel's server says of it.
export function StateForm({ site, lost, onDone, onCancel }: { site: Managed; lost?: { wanted: "suspended" | "active"; detail: string } } & Close) {
  const csrf = useCsrf();
  const ids = useId();
  const there = useWebsiteThere(site);
  const change = useChange<"state">();
  const [reason, setReason] = useState("");
  // What was asked for, once its answer was lost.
  const [asked, setAsked] = useState(lost?.wanted);
  const busy = Boolean(change.busy);
  const failed = change.failed("state");
  const now = there.now;
  const wanted = now?.state === "suspended" ? "active" : "suspended";
  const wrong = wanted === "suspended" ? reasonProblem(reason) : "";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy || !now) return;
    if (wrong) { document.getElementById(`${ids}-reason`)?.focus(); return; }
    void change.run("state", wanted === "suspended" ? whatFailed.suspend : whatFailed.resume,
      () => setWebsiteState(site.server, now, wanted, trimReason(reason), csrf).catch((error: unknown) => {
        // The form tells this at once; the second look goes its own way.
        if (error instanceof ServersError && error.unknown) { setAsked(wanted); void there.look(); }
        throw error;
      }),
      (after) => { onDone({ done: `${after.domain} was ${wanted === "suspended" ? "suspended" : "resumed"} on ${site.serverName}.`, more: after.warning ? `That server says: ${after.warning}` : undefined }); return ""; });
  };

  if (asked) {
    const found = now && foundState(now, asked);
    return <div className="grid min-w-0 gap-4" data-testid="server-state-unknown">
      <Head title={<Name>{site.domain}</Name>} />
      {failed ? <ProblemAlert problem={failed} testId="server-state-problem" /> : <Alert variant="warning" data-testid="server-state-problem">
        <TriangleAlert aria-hidden="true" /><AlertTitle>{`It is not known whether the website was ${asked === "suspended" ? "suspended" : "resumed"}`}</AlertTitle>
        {lost?.detail && <AlertDescription className="wrap-anywhere">{unknownWhy(lost.detail)}</AlertDescription>}
      </Alert>}
      <div role="status">{there.problem
        ? <ProblemAlert problem={there.problem} testId="server-state-look-problem" />
        : !found ? <span className="text-sm text-muted-foreground" data-testid="server-state-looking">Asking that server what the website is now…</span>
        : <Alert variant={found.done ? "success" : "info"} role={undefined} data-testid="server-state-found" data-done={found.done}>
          {found.done ? <CircleCheck aria-hidden="true" /> : <Info aria-hidden="true" />}<AlertTitle className="wrap-anywhere">{found.text}</AlertTitle>
        </Alert>}</div>
      <DialogFooter>
        <RetryButton size="default" onRetry={there.look} retrying={there.looking} data-testid="server-state-look">Look again</RetryButton>
        <Button type="button" onClick={() => onDone(lostSaid(site.domain, site.serverName, asked, now))} data-testid="server-state-close">Close</Button>
      </DialogFooter>
    </div>;
  }
  return <form method="post" onSubmit={submit} noValidate className="grid min-w-0 gap-4" data-testid="server-state-form" data-wanted={now && wanted}>
    <Head title={!now ? <Name>{site.domain}</Name> : <>{wanted === "suspended" ? "Suspend" : "Resume"} <Name>{site.domain}</Name>?</>}>
      {!now ? <>On <Name>{site.serverName}</Name>.</> : wanted === "suspended"
        ? <>This is done on <Name>{site.serverName}</Name>. Visitors see an error page at once, and its PHP and scheduled jobs stop. Nothing is deleted; Resume brings it back.</>
        : <>This is done on <Name>{site.serverName}</Name>. Visitors see the website again.</>}
    </Head>
    {!now && !there.problem && <div role="status" aria-label="Asking that server…"><Skeleton className="h-16" /></div>}
    {there.problem && !now && <ProblemAlert problem={there.problem} onRetry={there.look} testId="server-state-look-problem" />}
    {now && wanted === "active" && now.reason && <div className="text-sm"><SuspensionReason reason={now.reason} /></div>}
    {now && wanted === "suspended" && <Field data-invalid={wrong ? true : undefined} className="min-w-0">
      <FieldLabel htmlFor={`${ids}-reason`}>{reasonLabel}</FieldLabel>
      <Input id={`${ids}-reason`} type="text" dir="auto" autoComplete="off" value={reason} disabled={busy} onChange={(event) => setReason(event.target.value)}
        aria-invalid={wrong ? true : undefined} aria-describedby={`${ids}-hint ${ids}-count${wrong ? ` ${ids}-error` : ""}`} data-testid="server-state-reason" />
      <FieldDescription id={`${ids}-hint`} className="text-start wrap-anywhere">{reasonHint}</FieldDescription>
      <div id={`${ids}-count`} className="text-xs text-muted-foreground tabular-nums">{reasonCount(reason)}</div>
      {wrong && <FieldError id={`${ids}-error`} className="wrap-anywhere" data-testid="server-state-reason-error">{wrong}</FieldError>}
    </Field>}
    {failed && <ProblemAlert problem={failed} testId="server-state-problem" />}
    {busy && <div role="status" className="text-sm text-muted-foreground">That server is at work. It can take some minutes. If you close this, the change goes on there.</div>}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>{wanted === "suspended" ? "Keep it live" : "Cancel"}</Button>
      <BusyButton type="submit" variant={wanted === "suspended" ? "destructive" : "default"} busy={busy} disabled={!now} busyLabel={wanted === "suspended" ? "Suspending…" : "Resuming…"} data-testid="server-state-confirm">
        {wanted === "suspended" ? "Suspend website" : "Resume website"}
      </BusyButton>
    </DialogFooter>
  </form>;
}

// ---- A new WordPress website ------------------------------------------------------

const empty: NewWebsite = { domain: "", title: "", admin_user: "", admin_email: "", admin_password: "", php_version: defaultPhpVersion };
const checks: Record<keyof NewWebsite, (value: string) => string | undefined> = { domain: checkDomain, title: checkTitle, admin_user: checkAdminUser, admin_email: checkAdminEmail, admin_password: checkAdminPassword, php_version: checkPhpVersion };
const fields = Object.keys(checks) as (keyof NewWebsite)[];
const isField = (name: string | undefined): name is keyof NewWebsite => name !== undefined && name in checks;

export function CreateForm({ server, onDone, onCancel, onAsked }: { server: Other; onAsked: () => void } & Close) {
  const csrf = useCsrf();
  const ids = useId();
  const change = useChange<"create">();
  const [values, setValues] = useState<NewWebsite>(empty);
  const [wrong, setWrong] = useState<Partial<Record<keyof NewWebsite, string>>>({});
  const [shown, setShown] = useState(false);
  const [job, setJob] = useState<Job>();
  const [lost, setLost] = useState(false);
  const busy = Boolean(change.busy);
  const failed = change.failed("create");
  const name = serverName(server);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const found: typeof wrong = {};
    for (const field of fields) { const problem = checks[field](values[field]); if (problem) found[field] = problem; }
    setWrong(found);
    const first = fields.find((field) => found[field]);
    if (first) { document.getElementById(`${ids}-${first}`)?.focus(); return; }
    void change.run("create", whatFailed.create, () => createWebsite(server.id, values, csrf).catch((error: unknown) => {
      if (error instanceof ServersError) {
        const at = error.field;
        if (error.unknown) { setLost(true); setValues(withoutPassword); onAsked(); } else if (isField(at)) setWrong({ [at]: error.why });
      }
      throw error;
    }), (made) => { setJob(made); setValues(empty); onAsked(); return ""; });
  };
  if (job) return <JobView server={server} jobId={job.id} domain={job.domain} first={job} onDone={onDone} onCancel={onCancel} />;
  if (lost) return <LostView server={server} domain={values.domain} problem={failed} onDone={onDone} onCancel={onCancel} />;

  const field = (key: keyof NewWebsite, label: string, hint: string, input: ReactNode) => <Field data-invalid={wrong[key] ? true : undefined}>
    <FieldLabel htmlFor={`${ids}-${key}`}>{label}</FieldLabel>
    {input}
    {hint && <FieldDescription id={`${ids}-${key}-hint`} className="text-start">{hint}</FieldDescription>}
    {wrong[key] && <FieldError id={`${ids}-${key}-error`} className="wrap-anywhere" data-testid={`server-create-${key}-error`}><span className="sr-only">Error: </span>{wrong[key]}</FieldError>}
  </Field>;
  const bind = (key: keyof NewWebsite, hint: string) => ({
    id: `${ids}-${key}`, disabled: busy, value: values[key], autoCapitalize: "none", spellCheck: false, "data-testid": `server-create-${key}`,
    "aria-invalid": wrong[key] ? true : undefined, "aria-describedby": [hint && `${ids}-${key}-hint`, wrong[key] && `${ids}-${key}-error`].filter(Boolean).join(" ") || undefined,
  } as const);
  // The last refusal is about what was typed before.
  const set = (key: keyof NewWebsite, value: string) => { change.reset(); setValues((current) => ({ ...current, [key]: value })); setWrong((current) => ({ ...current, [key]: undefined })); };
  const text = (key: keyof NewWebsite, label: string, hint = "", more: { type?: string; autoComplete?: string; inputMode?: "url"; lower?: boolean } = {}) => {
    const { lower, ...rest } = more;
    return field(key, label, hint, <Input {...bind(key, hint)} type="text" autoComplete="off" {...rest} onChange={(event) => set(key, lower ? event.target.value.trim().toLowerCase() : event.target.value)} />);
  };
  const refusedField = failed && fields.some((key) => wrong[key]);
  return <form method="post" onSubmit={submit} noValidate className="grid min-w-0 gap-4" data-testid="server-create-form">
    <Head title={<>New WordPress website on <Name>{name}</Name></>}>That server makes it, with its usual disk limit and no plan. For more choices, use New website in its own panel.</Head>
    <FieldGroup className="gap-4">
      {text("domain", "Domain", "Without http://, such as example.com", { inputMode: "url", lower: true })}
      {text("title", "Site title")}
      {text("admin_user", "WordPress username")}
      {text("admin_email", "WordPress email", "", { type: "email" })}
      {field("admin_password", "WordPress password", "12 to 128 characters. It is sent to that server and not kept here.", <div className="flex gap-2">
        <Input {...bind("admin_password", "x")} className="min-w-0 flex-1" type={shown ? "text" : "password"} autoComplete="new-password" onChange={(event) => set("admin_password", event.target.value)} />
        <ShowSecret shown={shown} onToggle={setShown} controls={`${ids}-admin_password`} disabled={busy} />
      </div>)}
      {field("php_version", "PHP version", "That server says so if it does not have this version.", <NativeSelect {...bind("php_version", "x")} className="max-w-full" autoComplete="off" onChange={(event) => set("php_version", event.target.value)}>
        {phpVersions.map((version) => <NativeSelectOption key={version} value={version}>{phpLabel(version)}</NativeSelectOption>)}
      </NativeSelect>)}
    </FieldGroup>
    {failed && !refusedField && <ProblemAlert problem={failed} testId="server-create-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <BusyButton type="submit" busy={busy} busyLabel="Asking that server…" data-testid="server-create-confirm">Create website</BusyButton>
    </DialogFooter>
  </form>;
}

// A new website whose answer was lost. Nothing here asks for it again.
// detail is what this panel's server says of it, when it was asked for before.
export function LostView({ server, domain, problem, detail = "", onDone, onCancel }: { server: Other; domain: string; problem?: Problem; detail?: string } & Close) {
  const [found, setFound] = useState<Website | "none">();
  const [failed, setFailed] = useState<Problem>();
  const name = serverName(server);
  const look = async () => {
    try {
      const { website } = await findWebsite(server.id, domain);
      setFound(website ?? "none"); setFailed(undefined);
    } catch (error) { setFailed(problemFrom(error, whatFailed.find)); }
  };
  useEffect(() => { void look(); }, []); // once for each opening
  const there = found !== undefined && found !== "none";
  return <div className="grid min-w-0 gap-4" data-testid="server-create-unknown">
    <Head title={<Name>{domain}</Name>} />
    {problem
      ? <ProblemAlert problem={problem} testId="server-create-problem" />
      : <Alert variant="warning"><TriangleAlert aria-hidden="true" /><AlertTitle>It is not known whether this website is being made</AlertTitle>
        <AlertDescription className="wrap-anywhere">{unknownWhy(detail)}</AlertDescription></Alert>}
    <div role="status">{failed
      ? <ProblemAlert problem={failed} testId="server-create-look-problem" />
      : found && <Alert variant={there ? "success" : "info"} role={undefined} data-testid="server-create-found" data-found={there}>
        {there ? <CircleCheck aria-hidden="true" /> : <Info aria-hidden="true" />}
        <AlertTitle className="wrap-anywhere">{there ? `${domain} is on that server now.` : `${domain} is not in that server's list yet.`}</AlertTitle>
        <AlertDescription className="wrap-anywhere">{there ? "It may still be at work on the last steps. Open that server's panel to see them." : "Making a website takes some minutes, so look again. If it is not there in 15 minutes, open that server's panel to see why before you ask for it anew. That server never makes a second website for the same domain."}</AlertDescription>
      </Alert>}</div>
    <DialogFooter>
      <RetryButton size="default" onRetry={look} data-testid="server-create-look">Look again</RetryButton>
      <Button type="button" onClick={() => there ? onDone({ done: `${domain} is on ${name} now.` }) : onCancel()} data-testid="server-create-close">Close</Button>
    </DialogFooter>
  </div>;
}

// The making of a website there, read every two seconds until it has ended. A
// server that is slow, off or asks to wait is asked again later and later;
// after any other answer, such as a refused token, it is not asked until the
// person says so.
export function JobView({ server, jobId, domain, first, onDone, onCancel }: { server: Other; jobId: string; domain: string; first?: Job } & Close) {
  const [job, setJob] = useState<Job | undefined>(first);
  const [problem, setProblem] = useState<Problem>();
  const [again, setAgain] = useState(false);
  const [round, setRound] = useState(0);
  const name = serverName(server);
  useEffect(() => {
    let live = true;
    let timer: number | undefined;
    let tries = 0;
    const controller = new AbortController();
    const poll = async () => {
      try {
        const next = await readJob(server.id, jobId, { signal: controller.signal });
        if (!live) return;
        tries = 0;
        setJob(next); setProblem(undefined);
        if (next.state === "running") timer = window.setTimeout(() => void poll(), 2000);
      } catch (error) {
        if (!live) return;
        const later = error instanceof ServersError && error.later;
        setProblem(problemFrom(error, whatFailed.job)); setAgain(later);
        if (later) timer = window.setTimeout(() => void poll(), retryPause(tries++));
      }
    };
    void poll();
    return () => { live = false; window.clearTimeout(timer); controller.abort(); };
  }, [server.id, jobId, round]);
  const ended = job !== undefined && job.state !== "running";
  const close = () => ended ? onDone(jobSaid(job, name)) : onCancel();
  return <div className="grid min-w-0 gap-4" data-testid="server-job" data-state={job?.state}>
    <Head title={<>{job?.state === "succeeded" ? "Made:" : job?.state === "failed" ? "Not made:" : "Making"} <Name>{domain}</Name></>}>
      {ended ? <>On <Name>{name}</Name>.</> : <><Name>{name}</Name> does it. You can close this: it goes on there, and the Servers page leads back here.</>}
    </Head>
    {problem && <ProblemAlert problem={problem} onReload={() => setRound((n) => n + 1)} testId="server-job-problem" />}
    {problem && !ended && <div role="status" className="text-sm text-muted-foreground" data-testid="server-job-asking" data-again={again}>{again
      ? "This page asks that server again by itself."
      : "This page has stopped asking that server. If it was making the website, it goes on with it."}</div>}
    {job?.failure && <ProblemAlert problem={{ ...job.failure, status: 0 }} testId="server-job-failure" />}
    {job ? <StepList steps={job.steps} ended={ended} /> : !problem && <Skeleton className="h-32" />}
    <div role="status" className="sr-only">{job?.state === "succeeded" ? "The website was made." : job?.state === "failed" ? "The website was not made." : ""}</div>
    <DialogFooter>
      {job?.state === "succeeded" && <Button variant="outline" nativeButton={false} render={<a href={siteAddress(job)} target="_blank" rel="noopener noreferrer" />} data-testid="server-job-open">
        Open the website<ExternalLink className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> in a new tab</span>
      </Button>}
      <Button type="button" onClick={close} data-testid="server-job-close">{ended ? "Done" : "Close"}</Button>
    </DialogFooter>
  </div>;
}
