import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { acceptMigration, cancelSource, certificateToConfirm, clearStaleKey, confirmFingerprint, connectWHM, getMigrationJob, getSource, installKey, listSites, listSourceAccounts, listStaleKeys, openSource, preferredHostKey, readyMigration, signInWHM, startMigration, uploadArchive, verifyMigration } from "@/lib/migration-api";
import { adoptJobs, busyRetryMs, checkBeforeStart, drives, droppedConnection, idsToRead, nextIndex, queueStorageKey, readDelay, readFailure, readQueue, runningIndex, sameHostKey, startRefusal, stopQueue, storeQueue } from "@/lib/move-queue";
import type { JobRead, MoveQueue, QueueItem, QueueProblem } from "@/lib/move-queue";
import type { MigrationSource, RootLogin, SourceAccount, StaleKey, WHMCertificate, WHMLogin } from "@/lib/migration-api";
import type { ArchiveSource } from "@/lib/migration-archive";
import { phpChoiceFor } from "@/lib/migration-php";
import type { PhpChoice } from "@/lib/migration-php";
import type { ServerSite, TypedDatabaseFields } from "@/lib/migration-server";
import { connectionOver, needsWHMLogin, stoppedMessage } from "@/lib/move-page";
import { listWebsiteJobs, WordPressApiError } from "@/lib/wordpress-api";
import type { WebsiteJob } from "@/lib/wordpress-api";
import { problemFrom } from "@/NewWebsite";
import type { Problem } from "@/NewWebsite";
import { useShell } from "@/shell/context";
import { useRetry } from "@/hooks/use-retry";

// The behaviour of "Move a website here", one hook per screen: what each
// screen loads, polls and sends, and its busy, problem and result state.
// The screens (MoveWebsite, MoveFromBackup, MoveFromServer) hold layout and
// what the person is typing; the API calls and the life of a secret live
// here, so a reviewer reads them in one place.

// Each step the person starts: what the status line announces while it
// runs, and the title of the problem when it fails. Never the other way
// round: a screen reader hears the step, not a failure, when it starts.
export interface MoveAct { doing: string; failed: string }
export const acts = {
  whm: { doing: "Connecting to WHM…", failed: "Sifruno could not connect to the old server's WHM." },
  ssh: { doing: "Connecting to the old server…", failed: "Sifruno could not connect to the old server." },
  confirm: { doing: "Confirming the SSH key…", failed: "The fingerprint was not confirmed." },
  accounts: { doing: "Listing the hosting accounts…", failed: "The old server's hosting accounts could not be listed." },
  signIn: { doing: "Signing in to WHM…", failed: "Sifruno could not sign in to WHM." },
  sites: { doing: "Reading the websites…", failed: "The old server's websites could not be listed." },
  addKey: { doing: "Adding the key…", failed: "Sifruno could not add its key on the old server." },
  start: { doing: "Starting the move…", failed: "The move was not started." },
  stop: { doing: "Removing the key…", failed: "The move's key was not removed." },
  resume: { doing: "Opening the move…", failed: "This move could not be opened again." },
  next: { doing: "Starting the next website…", failed: "The next website's move was not started." },
} satisfies Record<string, MoveAct>;

// One step at a time: busy names it, a failure becomes the panel's problem
// (what, why, next) and retry runs the same step again.
function useMoveRun() {
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<Problem>();
  const [retry, setRetry] = useState<() => Promise<void>>();
  // Whether it was opening a move again that failed, and may still work.
  const [unopened, setUnopened] = useState(false);
  const clear = useCallback(() => { setProblem(undefined); setRetry(undefined); setUnopened(false); }, []);
  const run = useCallback(async function step(act: MoveAct, work: () => Promise<void>, again = false): Promise<void> {
    setBusy(act.doing);
    // Run again from the problem, that stays until this has ended, and with
    // it the button that was pressed.
    if (!again) clear();
    try { await work(); if (again) clear(); } catch (error) { setProblem(problemFrom(error, act.failed)); setRetry(() => () => step(act, work, true)); setUnopened(act === acts.resume && !connectionOver(error)); } finally { setBusy(""); }
  }, [clear]);
  return { busy, problem, retry, reopen: unopened ? retry : undefined, run, clear };
}

// ---- Where the move is, in the address ------------------------------------------

// The kind of move and its open Source live in the address (?from=cpanel
// &source=ID), so a reload or the browser's Back comes back to the same
// step. A secret never does: after a reload the person types it again.
export type MoveFrom = "cpanel" | "archive" | "server";
const froms: readonly string[] = ["cpanel", "archive", "server"];
export function useMoveAddress() {
  const navigate = useNavigate();
  const search = useRouterState({ select: (s) => s.location.search as Record<string, unknown> });
  const from = typeof search.from === "string" && froms.includes(search.from) ? search.from as MoveFrom : undefined;
  const source = typeof search.source === "string" && /^[a-f0-9]{32}$/.test(search.source) ? search.source : undefined;
  const go = (next: { from?: MoveFrom; source?: string }, replace = false) => {
    const query: Record<string, string> = {};
    if (next.from) query.from = next.from;
    if (next.from && next.source) query.source = next.source;
    void navigate({ to: "/websites/move", search: query, replace });
  };
  return { from, source, go };
}

// ---- A cPanel server, with the WHM login or over SSH --------------------------

export type CPanelWay = "whm" | "ssh";
export type CPanelStage = "connect" | "confirm" | "signin" | "choose";

// The steps of a move from a cPanel server. The WHM login is not kept
// here: the screen holds it until it is sent and clears it once the
// connection is made (sent), as before; the panel's server holds it in
// memory for this move only (D-0005). Without WHM, the admin adds the key
// line on the old server themselves. resumeId opens a Source this browser
// had open before a reload. When the panel no longer has the login, after a
// restart, the connection stays and the person signs in again (signin).
export function useCPanelMove(resumeId: string | undefined) {
  const navigate = useNavigate();
  const { busy, problem, retry, reopen, run, clear } = useMoveRun();
  const [way, setWay] = useState<CPanelWay>("whm");
  const [stage, setStage] = useState<CPanelStage>("connect");
  const [certificate, setCertificate] = useState<WHMCertificate>();
  const [source, setSource] = useState<MigrationSource>();
  const [fingerprint, setFingerprint] = useState("");
  const [accounts, setAccounts] = useState<SourceAccount[]>();
  // The hosting account whose PHP version is not installed here, shown
  // with the choice before its move starts.
  const [review, setReview] = useState<SourceAccount>();
  const [php, setPhp] = useState<PhpChoice>("install");
  const [plan, setPlan] = useState("");
  const [ended, setEnded] = useState("");

  // signedOut: the sign-in step was reached because the panel lost the login,
  // and nobody has tried to sign in yet.
  const [signedOut, setSignedOut] = useState(false);
  const askLogin = useCallback(() => { setAccounts(undefined); setReview(undefined); setSignedOut(true); setStage("signin"); }, []);

  // Lists the hosting accounts of a connection whose SSH key is confirmed.
  // Without the WHM login the step is to sign in again; a connection that is
  // over is left, since only a new one helps.
  const list = useCallback(async (opened: MigrationSource) => {
    setReview(undefined);
    try {
      setAccounts(await listSourceAccounts(opened.id));
    } catch (error) {
      if (needsWHMLogin(error)) askLogin();
      else if (connectionOver(error)) { setSource(undefined); setAccounts(undefined); setStage("connect"); }
      throw error;
    }
    setStage("choose");
  }, [askLogin]);

  // Back to the step the Source had reached: confirmed sources list their
  // hosting accounts; others ask for the SSH key again.
  const resumed = useRef(false);
  useEffect(() => {
    if (!resumeId || resumed.current) return;
    resumed.current = true;
    void run(acts.resume, async () => {
      const opened = await getSource(resumeId);
      if (opened.via === "server" || opened.via === "mail_file") throw new Error("not a cPanel move");
      setSource(opened); setWay(opened.via === "whm" ? "whm" : "ssh");
      if (opened.pinned_fingerprint) {
        setFingerprint(opened.pinned_fingerprint);
        // A list that failed otherwise can be asked for again: over SSH beside
        // the key line, which may not have been run there yet.
        try { await list(opened); } catch (error) { if (!needsWHMLogin(error) && !connectionOver(error)) setStage(opened.via === "whm" ? "choose" : "confirm"); throw error; }
        return;
      }
      setFingerprint(opened.via === "whm" ? preferredHostKey(opened.host_keys)?.fingerprint ?? "" : ""); setStage("confirm");
    });
  }, [resumeId, run, list]);

  const startMove = (account: SourceAccount) => {
    if (!source) return;
    void run(acts.start, async () => {
      const job = await startMigration(source.id, account.user, { php: phpChoiceFor(account.php_plan, php), plan }).catch((error: unknown) => {
        if (needsWHMLogin(error)) askLogin();
        throw error;
      });
      void navigate({ to: "/websites/move/$jobId", params: { jobId: job.id } });
    });
  };
  return {
    way, stage, signedOut, certificate, source, fingerprint, accounts, review, php, plan, ended, busy, problem, retry, reopen,
    setFingerprint, setPhp, setPlan,
    switchWay: (next: CPanelWay) => { setWay(next); clear(); setCertificate(undefined); },
    // Sends the WHM login once. A certificate this server does not trust
    // is not an error to fix: it is shown for the person to compare and
    // trust, and the login was not sent.
    connectWHM: (login: WHMLogin, kind: Parameters<typeof connectWHM>[1], sent: () => void) => {
      setCertificate(undefined);
      void run(acts.whm, async () => {
        try {
          const connected = await connectWHM(login, kind);
          sent(); setCertificate(undefined);
          setSource(connected.source); setAccounts(connected.accounts);
          setFingerprint(preferredHostKey(connected.source.host_keys)?.fingerprint ?? ""); setStage("confirm");
        } catch (error) {
          const unconfirmed = certificateToConfirm(error);
          if (!unconfirmed) throw error;
          setCertificate(unconfirmed);
        }
      });
    },
    dismissCertificate: () => setCertificate(undefined),
    // Gives the open connection its WHM login back, sent once as above.
    signIn: (login: WHMLogin, kind: Parameters<typeof connectWHM>[1], sent: () => void) => {
      if (!source) return;
      setCertificate(undefined); setSignedOut(false);
      void run(acts.signIn, async () => {
        try {
          const opened = await signInWHM(source.id, login, kind);
          sent(); setSource(opened);
          await list(opened);
        } catch (error) {
          const unconfirmed = certificateToConfirm(error);
          if (!unconfirmed) { if (connectionOver(error)) { setSource(undefined); setStage("connect"); } throw error; }
          setCertificate(unconfirmed);
        }
      });
    },
    connectSSH: (host: string, port: number) => void run(acts.ssh, async () => {
      setSource(await openSource(host, port)); setFingerprint(""); setStage("confirm");
    }),
    confirm: () => {
      if (!source || !fingerprint) return;
      void run(acts.confirm, async () => {
        const pinned = await confirmFingerprint(source.id, fingerprint);
        setSource(pinned);
        // The WHM path listed the hosting accounts already, through WHM.
        if (accounts) setStage("choose"); else await list(pinned);
      });
    },
    reload: () => { if (source) void run(acts.accounts, () => list(source)); },
    // A hosting account whose PHP version this server does not have is
    // shown with the choice first; any other moves at once.
    choose: (account: SourceAccount) => {
      if (account.php_plan && !account.php_plan.php_installed) { setReview(account); setPhp("install"); clear(); return; }
      startMove(account);
    },
    start: startMove,
    backToAccounts: () => { setReview(undefined); clear(); },
    // The open, confirmed connection goes to a list of several accounts
    // (useMoveQueue), which starts its first account on it; this screen
    // lets go of it without stopping it.
    handOver: () => { setSource(undefined); setAccounts(undefined); setReview(undefined); setStage("connect"); clear(); },
    cancel: () => {
      if (!source) return;
      void run(acts.stop, async () => {
        setEnded(stoppedMessage(await cancelSource(source.id)));
        setSource(undefined); setAccounts(undefined); setReview(undefined); setCertificate(undefined); setStage("connect");
      });
    },
  };
}

// ---- Another Linux server -------------------------------------------------------

export type ServerStage = "connect" | "confirm" | "letin" | "choose";

// The steps of a move from another Linux server. Root's password or
// private key is not kept here: the screen holds it until it is sent and
// clears it once it was used, right or wrong (forget), as before. resumeId
// opens a Source this browser had open before a reload, at its SSH key or
// at adding the key.
export function useServerMove(resumeId: string | undefined) {
  const navigate = useNavigate();
  const { busy, problem, retry, run } = useMoveRun();
  const [stage, setStage] = useState<ServerStage>("connect");
  const [source, setSource] = useState<MigrationSource>();
  const [fingerprint, setFingerprint] = useState("");
  const [sites, setSites] = useState<ServerSite[]>();
  const [picked, setPicked] = useState("");
  const [account, setAccount] = useState("");
  const [php, setPhp] = useState<PhpChoice>("install");
  const [plan, setPlan] = useState("");
  const [ended, setEnded] = useState("");
  const pick = (domain: string, list = sites) => { setPicked(domain); setPhp("install"); setAccount(list?.find((s) => s.domain === domain)?.account ?? ""); };
  const readSites = async (id: string) => {
    const list = await listSites(id);
    setSites(list);
    pick(list.find((s) => s.movable)?.domain ?? list[0]?.domain ?? "", list);
    setStage("choose");
  };
  const resumed = useRef(false);
  useEffect(() => {
    if (!resumeId || resumed.current) return;
    resumed.current = true;
    void run(acts.resume, async () => {
      const opened = await getSource(resumeId);
      if (opened.via !== "server") throw new Error("not a move from another Linux server");
      setSource(opened); setFingerprint(opened.pinned_fingerprint); setStage(opened.pinned_fingerprint ? "letin" : "confirm");
    });
  }, [resumeId, run]);
  const site = sites?.find((s) => s.domain === picked);
  return {
    stage, source, fingerprint, sites, picked, site, account, php, plan, ended, busy, problem, retry,
    setFingerprint, setAccount, setPhp, setPlan, pick,
    connect: (host: string, port: number) => void run(acts.ssh, async () => {
      setSource(await openSource(host, port, { via: "server" })); setFingerprint(""); setStage("confirm");
    }),
    confirm: () => {
      if (!source || !fingerprint) return;
      void run(acts.confirm, async () => { setSource(await confirmFingerprint(source.id, fingerprint)); setStage("letin"); });
    },
    // With no login the admin ran the key line there; with one, the panel
    // adds the key with it once.
    letIn: (login: RootLogin | undefined, forget: () => void) => {
      if (!source) return;
      if (!login) { void run(acts.sites, () => readSites(source.id)); return; }
      void run(acts.addKey, async () => {
        try {
          await installKey(source.id, login);
        } finally {
          forget();
        }
        await readSites(source.id);
      });
    },
    reread: () => { if (source) void run(acts.sites, () => readSites(source.id)); },
    // database is what the admin typed for a website that is not
    // WordPress. The screen holds it until the move starts; forget clears
    // it then. A refused start keeps it, so it can be corrected.
    start: (database: TypedDatabaseFields | undefined, forget: () => void) => {
      if (!source || !site || !site.movable) return;
      void run(acts.start, async () => {
        const job = await startMigration(source.id, account, { site: site.domain, php: phpChoiceFor(site.php_plan, php), database, plan });
        forget();
        void navigate({ to: "/websites/move/$jobId", params: { jobId: job.id } });
      });
    },
    cancel: (forget: () => void) => {
      if (!source) return;
      void run(acts.stop, async () => {
        setEnded(stoppedMessage(await cancelSource(source.id)));
        setSource(undefined); setSites(undefined); forget(); setStage("connect");
      });
    },
  };
}

// ---- A cPanel backup file -------------------------------------------------------

// The file stays on this server, root's only, until the move ends or 24
// hours pass; stopping deletes it. An upload in progress is the one thing
// on these pages that leaving would lose, so the screen guards it.
export function useBackupMove() {
  const navigate = useNavigate();
  const [progress, setProgress] = useState<{ sent: number; total: number }>();
  const [source, setSource] = useState<ArchiveSource>();
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<Problem>();
  const [ended, setEnded] = useState("");
  const [php, setPhp] = useState<PhpChoice>("install");
  const [plan, setPlan] = useState("");
  const controller = useRef<AbortController | undefined>(undefined);
  useEffect(() => () => controller.current?.abort(), []);
  return {
    progress, source, busy, problem, ended, php, setPhp, plan, setPlan,
    uploading: Boolean(progress),
    clearProblem: () => setProblem(undefined),
    upload: (file: File) => {
      controller.current = new AbortController();
      setBusy("Uploading the backup file…"); setProblem(undefined); setEnded(""); setProgress({ sent: 0, total: file.size });
      return uploadArchive(file, (sent, total) => setProgress({ sent, total }), { signal: controller.current.signal })
        .then((s) => { setSource(s); setPhp("install"); return true; },
          (error: unknown) => { setProblem(problemFrom(error, "The backup file was not taken.")); return false; })
        .finally(() => { setBusy(""); setProgress(undefined); });
    },
    stopUpload: () => controller.current?.abort(),
    start: () => {
      if (!source) return;
      setBusy(acts.start.doing); setProblem(undefined);
      startMigration(source.id, source.archive.user, { php: phpChoiceFor(source.php_plan, php), plan }).then(
        (job) => void navigate({ to: "/websites/move/$jobId", params: { jobId: job.id } }),
        (error: unknown) => { setProblem(problemFrom(error, acts.start.failed)); setBusy(""); });
    },
    discard: () => {
      if (!source) return;
      setBusy("Deleting the file…"); setProblem(undefined);
      cancelSource(source.id).then(
        () => { setSource(undefined); setEnded("Stopped. The uploaded backup file was deleted from this server."); },
        (error: unknown) => setProblem(problemFrom(error, "The uploaded file was not deleted."))).finally(() => setBusy(""));
    },
  };
}

// ---- A move's page --------------------------------------------------------------

// The move's job, polled every 2 seconds while the copy, a comparison or
// any step still runs (a move can end while its key step finishes), and
// every 5 while the panel cannot reach the server. An answer from a button
// (Compare again) that says a comparison now runs starts the polling again:
// before, the page said "Comparing…" until it was reloaded.
const busyJob = (job: WebsiteJob) => job.state === "running" || Boolean(job.migration?.verify?.running) || job.steps.some((s) => s.state === "running");
export function useMoveJob(jobId: string, enabled: boolean) {
  const { revision } = useShell();
  const [job, setJob] = useState<WebsiteJob>();
  const [problem, setProblem] = useState<Problem>();
  const { attempt, retry, settle } = useRetry();
  useEffect(() => {
    if (!enabled) { settle(); return; }
    let live = true;
    let timer: number | undefined;
    const controller = new AbortController();
    const poll = async () => {
      try {
        const next = await getMigrationJob(jobId, { signal: controller.signal });
        if (!live) return;
        setJob(next); setProblem(undefined); settle();
        if (busyJob(next)) timer = window.setTimeout(() => void poll(), 2000);
      } catch (error) {
        if (!live) return;
        const found = problemFrom(error, "The move's progress could not be loaded.");
        setProblem(found); settle();
        if (found.status === 0 || found.status >= 500) timer = window.setTimeout(() => void poll(), 5000);
      }
    };
    void poll();
    return () => { live = false; window.clearTimeout(timer); controller.abort(); };
  }, [enabled, jobId, revision, attempt, settle]);
  return {
    job, problem,
    reload: retry,
    setJob: (next: WebsiteJob) => { setJob(next); if (busyJob(next)) void retry(); },
  };
}

// The comparison and Cutover's buttons: compare again, accept the
// differences with a reason, mark ready. Each answer is the new job.
export const cutoverActs = {
  compare: { doing: "Starting the comparison…", failed: "The comparison was not started." },
  accept: { doing: "Accepting the differences…", failed: "The differences were not accepted." },
  ready: { doing: "Marking it ready…", failed: "The website was not marked ready." },
} satisfies Record<string, MoveAct>;
export function useCutover(jobId: string, onChanged: (job: WebsiteJob) => void) {
  const [busy, setBusy] = useState("");
  const [problem, setProblem] = useState<Problem>();
  const act = (step: MoveAct, work: () => Promise<WebsiteJob>) => {
    setBusy(step.doing); setProblem(undefined);
    return work().then((job) => { onChanged(job); return true; }, (error: unknown) => { setProblem(problemFrom(error, step.failed)); return false; }).finally(() => setBusy(""));
  };
  return {
    busy, problem,
    compare: () => act(cutoverActs.compare, () => verifyMigration(jobId)),
    accept: (reason: string) => act(cutoverActs.accept, () => acceptMigration(jobId, reason)),
    markReady: () => act(cutoverActs.ready, () => readyMigration(jobId)),
  };
}

// Key lines the panel could not prove removed from old servers, until the
// admin says each is gone.
export function useStaleKeys() {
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
  return {
    keys, problem, busy,
    cleared: (id: string) => {
      setBusy(id); setProblem(undefined);
      clearStaleKey(id).then(() => setKeys((list) => list.filter((k) => k.id !== id)), (error: unknown) => setProblem(problemFrom(error, "The key line was not taken off the list."))).finally(() => setBusy(""));
    },
  };
}

// ---- Several hosting accounts from one cPanel server, as one list -----------------

// The list is kept in this browser's storage (lib/move-queue.ts says what:
// names, domains, PHP choices and job ids, never a login or a
// fingerprint), so a reload picks it up; the moves themselves are read
// back from the server.
function loadQueue(): MoveQueue | undefined {
  try { return readQueue(window.localStorage.getItem(queueStorageKey)); } catch { return undefined; }
}
function saveQueue(q: MoveQueue | undefined) {
  try {
    if (q) window.localStorage.setItem(queueStorageKey, storeQueue(q));
    else window.localStorage.removeItem(queueStorageKey);
  } catch { /* storage refused: the list lives on this page only */ }
}
export const storedQueue = loadQueue;

// This tab's name as a list's driver, made once per page load: a reload
// is a new tab for the list, and signing in to WHM there takes it over.
const thisTab = `tab${Math.random().toString(36).slice(2, 12).padEnd(10, "0")}`;

// What a refused start means: the server's status and its own detail.
function refusalOf(error: unknown) {
  if (!(error instanceof WordPressApiError)) return "other" as const;
  const detail = error.problem.detail;
  return startRefusal(error.status, typeof detail === "string" ? detail : "");
}

// Where WHM is: the queue keeps its address and SSH port (not secret). The
// certificate the admin trusted is resent from this hook's memory only, so
// they are not asked again on this page; after a reload it is asked again.
export interface WHMPlace { address: string; ssh_port: string; tls_fingerprint: string }
export interface QueueSeed { source: MigrationSource; accounts: SourceAccount[]; place: WHMPlace; items: QueueItem[] }
export type QueueAsk = "login" | "confirm" | undefined;

// The list runs one account at a time, because the server makes one
// website at a time (wizard runner.go:74). The first account starts on the
// connection the admin already has. Each move ends its connection when it
// finishes (its last step removes the key), so for each next account the
// admin signs in to WHM again: the page asks for the login, sends it once
// and forgets it, exactly as for one account. When the old server shows
// the same SSH key the admin confirmed for this list, the page confirms it
// again itself; another key stops and asks. Cutover is never started here:
// the list ends at "copied", and each move's own page holds its last steps.
export function useMoveQueue() {
  const [queue, setQueue] = useState<MoveQueue | undefined>(loadQueue);
  const [resumed] = useState(() => Boolean(queue));
  const [jobs, setJobs] = useState<Record<string, JobRead>>({});
  // The open, confirmed connection no move uses yet, and the account list
  // WHM sent with it.
  const [source, setSource] = useState<MigrationSource>();
  const [accounts, setAccounts] = useState<SourceAccount[]>([]);
  // A connection whose SSH key differs from the confirmed one.
  const [offered, setOffered] = useState<MigrationSource>();
  const [certificate, setCertificate] = useState<WHMCertificate>();
  // A start the server refused: the list waits for Try again or Leave it out.
  const [refused, setRefused] = useState<Problem>();
  // The server's one slot was taken when the next start was sent: the list
  // waits and asks again by itself (busyRetryMs), without asking the admin.
  const [slotWait, setSlotWait] = useState(false);
  // The connection the list was using ended (it lasts 24 hours, or the
  // panel restarted): it was dropped, and the WHM login is asked again.
  const [dropped, setDropped] = useState<QueueProblem>();
  // A read of the moves that failed, and how many failed in a row.
  const [readProblem, setReadProblem] = useState<QueueProblem>();
  const { busy, problem, retry, run, clear } = useMoveRun();
  const trusted = useRef("");
  // The SSH key the admin confirmed on this page for this list; after a
  // reload it is asked once again.
  const [confirmedKey, setConfirmedKey] = useState("");
  // The connection a start is in flight on: Stop never ends it, the
  // start's answer decides (the list's driver ends it if no move took it).
  const startingOn = useRef("");
  const stopping = useRef(false);

  const save = useCallback((next: MoveQueue | undefined) => { saveQueue(next); setQueue(next); }, []);
  // Another tab changed the list: follow it (its moves, Stop, Done).
  useEffect(() => {
    const changed = (event: StorageEvent) => { if (event.key === queueStorageKey || event.key === null) setQueue(loadQueue()); };
    window.addEventListener("storage", changed);
    return () => window.removeEventListener("storage", changed);
  }, []);
  const driving = queue ? drives(queue, thisTab) : false;
  stopping.current ||= Boolean(queue?.stopping);
  const update = useCallback((change: (q: MoveQueue) => MoveQueue) => setQueue((q) => { if (!q) return q; const next = change(q); saveQueue(next); return next; }), []);

  // After a reload: a move started but not noted is found in the server's list.
  const adopted = useRef(false);
  useEffect(() => {
    if (!resumed || adopted.current || !queue) return;
    adopted.current = true;
    if (!queue.items.some((i) => !i.job && i.state === "waiting")) return;
    listWebsiteJobs().then((list) => update((q) => adoptJobs(q, list)), () => undefined);
  }, [resumed, queue, update]);

  // Each started move is read back, and read again every 2 seconds until
  // its key step has ended (lib/move-queue.ts holdsSlot). A read that fails
  // is said, and tried again less often each time (readDelay); a 401 stops
  // the reading until the person signs in again.
  const jobIds = queue?.items.flatMap((i) => i.job ? [i.job] : []).join(",") ?? "";
  const jobsRef = useRef(jobs);
  jobsRef.current = jobs;
  useEffect(() => {
    if (!jobIds) return;
    let live = true;
    let timer: number | undefined;
    let failures = 0;
    const controller = new AbortController();
    const items = jobIds.split(",").map((job) => ({ job }));
    const poll = async () => {
      const ids = idsToRead({ items }, jobsRef.current);
      if (ids.length === 0) return;
      let failed: Problem | undefined;
      const reads = await Promise.all(ids.map(async (id): Promise<[string, JobRead | undefined]> => {
        try { return [id, await getMigrationJob(id, { signal: controller.signal })]; } catch (error) {
          const found = problemFrom(error, "");
          if (found.status === 404) return [id, "missing"];
          failed ??= found;
          return [id, undefined];
        }
      }));
      if (!live) return;
      const next = { ...jobsRef.current };
      for (const [id, job] of reads) if (job) next[id] = job;
      jobsRef.current = next;
      setJobs(next);
      if (failed) {
        failures++;
        setReadProblem(readFailure(failed, failures));
        if (failed.status === 401) return;
      } else { failures = 0; setReadProblem(undefined); }
      if (idsToRead({ items }, next).length > 0) timer = window.setTimeout(() => void poll(), readDelay(failures));
    };
    void poll();
    return () => { live = false; window.clearTimeout(timer); controller.abort(); };
  }, [jobIds]);

  // again: from the refusal's "Try again", which stays until the answer.
  const startNext = useCallback((q: MoveQueue, open: MigrationSource, list: SourceAccount[], again = false): Promise<void> => {
    const index = nextIndex(q);
    if (index < 0) return Promise.resolve();
    const item = q.items[index];
    const checked = checkBeforeStart(item, list);
    if ("skip" in checked) { update((x) => ({ ...x, items: x.items.map((i, k) => k === index ? { ...i, state: "skipped", why: checked.skip } : i) })); setRefused(undefined); return Promise.resolve(); }
    startingOn.current = open.id;
    if (!again) setRefused(undefined);
    setDropped(undefined);
    return run(acts.next, async () => {
      try {
        const job = await startMigration(open.id, item.user, checked.php ? { php: checked.php } : {});
        // The move owns the connection now and ends it when it finishes.
        setSource(undefined); setRefused(undefined);
        setJobs((all) => ({ ...all, [job.id]: job }));
        update((x) => ({ ...x, items: x.items.map((i, k) => k === index ? { ...i, job: job.id } : i) }));
      } catch (error) {
        const found = problemFrom(error, acts.next.failed);
        const kind = refusalOf(error);
        // After Stop, a start that did not happen is not offered again;
        // the driver ends its connection (no move took it).
        if (stopping.current) { setRefused(undefined); return; }
        if (kind === "busy") { setRefused(undefined); setSlotWait(true); return; }
        if (kind === "ended" || kind === "login") {
          // The connection is dead: drop it and ask for the WHM login again.
          setSource(undefined); setRefused(undefined);
          if (kind === "login") void cancelSource(open.id).catch(() => undefined);
          setDropped(droppedConnection(kind, found.technical));
          return;
        }
        setRefused(found);
      } finally { startingOn.current = ""; }
    });
  }, [run, update]);

  // While the slot is taken, ask again every busyRetryMs.
  useEffect(() => {
    if (!slotWait) return;
    const timer = window.setTimeout(() => setSlotWait(false), busyRetryMs);
    return () => window.clearTimeout(timer);
  }, [slotWait]);

  // The list's driver: when no copy runs and every started move was read,
  // the next account starts on the open connection, or the page asks for
  // the WHM login. With nothing left, an unused connection is ended.
  // Only the tab that drives the list starts its moves; signing in to WHM
  // in a tab makes it the driver. Any tab may show the login form.
  // The form or the key it asks for stays while its own button runs.
  const ask: QueueAsk = !queue || refused || busy === acts.next.doing || startingOn.current || slotWait || readProblem?.status === 401 ? undefined
    : runningIndex(queue, jobs) >= 0 || queue.items.some((i) => i.job && !jobs[i.job]) || nextIndex(queue) < 0 ? undefined
    : offered ? "confirm" : source && driving ? undefined : "login";
  // A refusal holds the list only while an account waits: Stop in another tab
  // leaves none, and then the connection is still to be ended here.
  useEffect(() => {
    if (!queue || refused && nextIndex(queue) >= 0 || busy || startingOn.current || slotWait) return;
    // Another tab took the list over: a connection no move uses is ended.
    if (!driving) { if (source) { const id = source.id; setSource(undefined); void cancelSource(id).catch(() => undefined); } return; }
    if (runningIndex(queue, jobs) >= 0 || queue.items.some((i) => i.job && !jobs[i.job])) return;
    if (nextIndex(queue) < 0) {
      if (source) { const id = source.id; setSource(undefined); void cancelSource(id).catch(() => undefined); }
      return;
    }
    if (source) void startNext(queue, source, accounts);
  }, [queue, jobs, refused, busy, slotWait, driving, source, accounts, startNext]);

  return {
    queue, jobs, resumed, ask, offered, certificate, busy, problem, retry, refused, confirmedKey, slotWait, dropped, readProblem, driving,
    begin: (seed: QueueSeed) => {
      trusted.current = seed.place.tls_fingerprint;
      stopping.current = false;
      setRefused(undefined);
      setConfirmedKey(seed.source.pinned_fingerprint);
      setAccounts(seed.accounts); setSource(seed.source); setJobs({});
      save({ host: seed.source.host, address: seed.place.address.trim(), ssh_port: seed.place.ssh_port, started: new Date().toISOString(), stopping: false, items: seed.items, driver: thisTab });
    },
    // Sends the WHM login once for the next account; sent() clears it. A
    // changed address forgets the trusted certificate.
    connect: (login: Pick<WHMLogin, "address" | "token" | "password">, kind: "token" | "password", sent: () => void, fingerprint?: string) => {
      if (!queue) return;
      const address = login.address.trim();
      const pinned = fingerprint ?? (address === queue.address ? trusted.current : "");
      setCertificate(undefined); clear();
      // Signing in here makes this tab the list's driver.
      if (queue.driver !== thisTab) update((q) => ({ ...q, driver: thisTab }));
      void run(acts.whm, async () => {
        try {
          const connected = await connectWHM({ address, token: login.token, password: login.password, ssh_port: queue.ssh_port, tls_fingerprint: pinned }, kind);
          sent();
          setDropped(undefined);
          trusted.current = pinned;
          if (address !== queue.address) update((q) => ({ ...q, address }));
          setAccounts(connected.accounts);
          const key = preferredHostKey(connected.source.host_keys)?.fingerprint;
          if (key && sameHostKey(confirmedKey, key)) { setSource(await confirmFingerprint(connected.source.id, key)); return; }
          setOffered(connected.source);
        } catch (error) {
          const unconfirmed = certificateToConfirm(error);
          if (!unconfirmed) throw error;
          setCertificate(unconfirmed);
        }
      });
    },
    dismissCertificate: () => setCertificate(undefined),
    confirm: () => {
      const open = offered;
      const key = open ? preferredHostKey(open.host_keys)?.fingerprint : undefined;
      if (!open || !key) return;
      void run(acts.confirm, async () => {
        const pinned = await confirmFingerprint(open.id, key);
        setConfirmedKey(key); setOffered(undefined); setSource(pinned);
      });
    },
    // The server refused a start: try the same account again, or leave it
    // out and go on with the next one on the same connection.
    // Without the connection, the page asks for the WHM login.
    retryStart: async () => { if (queue && source && driving) await startNext(queue, source, accounts, true); else setRefused(undefined); },
    leaveOut: () => {
      const why = refused ? [refused.what, refused.why].filter(Boolean).join(" ") : "";
      setRefused(undefined);
      update((q) => { const index = nextIndex(q); return index < 0 ? q : { ...q, items: q.items.map((i, k) => k === index ? { ...i, state: "refused", why } : i) }; });
    },
    // Stop: the copy that runs finishes; no other starts. A connection no
    // move uses yet is ended, so its key leaves the old server.
    // A start in flight keeps its connection: if the start is taken, the
    // move ends that connection itself; if not, the driver ends it once
    // the answer is in (nextIndex is -1 after Stop).
    stop: () => {
      stopping.current = true;
      update(stopQueue);
      setRefused(undefined); setSlotWait(false); setDropped(undefined);
      const inFlight = startingOn.current;
      for (const open of [source, offered]) if (open && open.id !== inFlight) void cancelSource(open.id).catch(() => undefined);
      if (!inFlight || source?.id !== inFlight) setSource(undefined);
      setOffered(undefined);
    },
    // The report was read: the list is forgotten here; every move stays on
    // the server, with its own page.
    finish: () => save(undefined),
  };
}
