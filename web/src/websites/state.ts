import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import type { Problem } from "@/components/problem-alert";
import { hostLabel, hostNameOf, serverWordsForCustomer } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import type { PageId } from "@/shell/pages";

// The behaviour every screen of a website shares: one read of the server
// that the shell's refresh repeats, one change at a time with its busy state,
// its outcome or its problem, and one polite live region. Each screen's own
// module (use-site-*.ts) builds its verbs on these, so the screen files hold
// layout only.

export type { Problem };

// Where a customer's own step ends: what is left is for the host, by its
// name when the admin set one.
const askHost = (hostName?: string) => `If it keeps failing, contact ${hostLabel(hostName)}.`;

// The host's name for the sentences a screen writes (Settings, Your
// business), when one is set and passes the checks; undefined otherwise,
// and while it is being read, so the generic words stay.
export function useHostName(): string | undefined {
  const { hostContact } = useShell();
  return hostNameOf(hostContact);
}

// The next step for a customer. An error's next is the admin's step, and
// may name the server, its services or its logs, which a customer cannot
// reach. A client that knows both readers carries customerNext: undefined
// when next suits both, otherwise the part a customer's own login can do,
// and then the host is who to ask. A client that does not (websites-api.ts,
// ssh-keys.ts) names the server only when the server itself failed (no
// answer, or HTTP 5xx), so those steps are replaced.
function customerStep(e: Error & { next: string; status: number }, hostName?: string): string {
  if ("customerNext" in e) {
    const own = (e as { customerNext?: unknown }).customerNext;
    return typeof own === "string" ? [own, askHost(hostName)].filter(Boolean).join(" ") : e.next;
  }
  return e.status === 0 || e.status >= 500 ? `Reload the page, then try again. ${askHost(hostName)}` : e.next;
}

// Every API error of the websites area carries what happened, why, what to
// do next and the request; anything else is the panel's own failure.
// restricted is the shell's viewer.restricted: a customer's session, or an
// admin viewing as a customer. Left out, the step is the admin's. hostName
// names the host in a customer's step (useHostName), and in a reason where
// the server hands a step to whoever runs it (serverWordsForCustomer).
export function problemFrom(error: unknown, what: string, restricted = false, hostName?: string): Problem {
  if (error instanceof Error && "why" in error && "next" in error && "technical" in error && "status" in error) {
    const e = error as Error & { why: string; next: string; technical: string; status: number };
    return {
      what: e.message, why: restricted ? serverWordsForCustomer(e.why, hostName) : e.why,
      next: restricted ? customerStep(e, hostName) : e.next, technical: e.technical, status: e.status,
    };
  }
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
}

// problemFrom for whoever is reading the screen: a screen that calls an API
// client itself (Files) uses this, so its errors follow the reader too.
export function useProblemFrom(): (error: unknown, what: string) => Problem {
  const { viewer } = useShell();
  const restricted = viewer.restricted;
  const hostName = useHostName();
  return useCallback((error: unknown, what: string) => problemFrom(error, what, restricted, hostName), [restricted, hostName]);
}

// One read of the server, again on the header's refresh, on retry and on
// reload. With a page id it reports to the shell, which drives the refresh
// button and the footer. enabled false waits (a log tab not yet opened).
export function useRead<T>(pageId: PageId | undefined, load: (signal: AbortSignal) => Promise<T>, what: string, enabled = true) {
  const { revision, setPageResource, viewer } = useShell();
  // Looked at when a load fails, so a change of viewer starts no new read.
  const restricted = useRef(viewer.restricted);
  restricted.current = viewer.restricted;
  const hostName = useRef<string | undefined>(undefined);
  hostName.current = useHostName();
  // Two answers can arrive before React renders either. A change deciding
  // whether to replace the first needs the last accepted value immediately.
  const [data, renderData] = useState<T>();
  const latest = useRef<T>(undefined);
  const setData = useCallback((value: T) => { latest.current = value; renderData(value); }, []);
  const [problem, setProblem] = useState<Problem>();
  const [loading, setLoading] = useState(enabled);
  const [loadedAt, setLoadedAt] = useState<Date>();
  const [attempt, setAttempt] = useState(0);
  const loader = useRef(load);
  loader.current = load;
  // How many changes' answers this screen has taken. A read that
  // was already on its way when one came may hold what the change replaced
  // (a website's state before its Suspend): its answer is dropped and the
  // read starts again, so the screen never goes back to it.
  const replaced = useRef(0);
  // Presses of "Try again" whose read has not ended yet (retry's promises).
  const waiting = useRef<(() => void)[]>([]);
  useEffect(() => {
    const settle = () => { for (const done of waiting.current.splice(0)) done(); };
    if (!enabled) { settle(); return; }
    let live = true;
    const controller = new AbortController();
    const asOf = replaced.current;
    const acceptRead = () => {
      if (!live) return false;
      if (replaced.current === asOf) return true;
      // A superseded error is as stale as a superseded result.
      setAttempt((n) => n + 1);
      return false;
    };
    setLoading(true);
    loader.current(controller.signal).then(
      (value) => {
        if (!acceptRead()) return;
        setData(value); setProblem(undefined); setLoadedAt(new Date()); setLoading(false); settle();
      },
      (error: unknown) => {
        if (!acceptRead()) return;
        setProblem(problemFrom(error, what, restricted.current, hostName.current)); setLoading(false); settle();
      },
    );
    return () => { live = false; controller.abort(); };
  }, [revision, attempt, what, enabled, setData]);
  useEffect(() => {
    if (pageId) setPageResource(pageId, { data, loading, error: problem?.what, loadedAt });
  }, [pageId, data, loading, problem, loadedAt, setPageResource]);
  // Settles when the read it starts has an answer or an error, so a
  // ProblemAlert given it as onRetry shows that it is trying, and a second
  // press does not start the read over.
  const retry = useCallback(() => new Promise<void>((done) => {
    waiting.current.push(done);
    setAttempt((value) => value + 1);
  }), []);
  // A local update supersedes an in-flight read but cannot confirm a failed
  // one. Only a full server answer replaces the read and clears its error.
  const updateData = useCallback((value: T) => { replaced.current += 1; setData(value); }, [setData]);
  const replace = useCallback((value: T) => { updateData(value); setProblem(undefined); setLoadedAt(new Date()); }, [updateData]);
  return { data, problem, loading, retry, replace, updateData, latest: () => latest.current };
}

// One polite live region for a screen: a field's error a moment after the
// person leaves it, and the outcome of a change. Each message has an owner,
// so a field that was fixed takes back only its own announcement.
export interface Announcer { say: (owner: string, message: string, delayMs?: number) => void; clear: (owner: string) => void }

export function useAnnouncer(): { text: string; announcer: Announcer } {
  const [text, setText] = useState("");
  const timer = useRef<number | undefined>(undefined);
  const current = useRef<string | undefined>(undefined);
  const say = useCallback((owner: string, message: string, delayMs = 500) => {
    window.clearTimeout(timer.current);
    setText("");
    current.current = owner;
    // Wait until the screen reader has read what received focus.
    timer.current = window.setTimeout(() => setText(message), delayMs);
  }, []);
  const clear = useCallback((owner: string) => {
    if (current.current !== owner) return;
    window.clearTimeout(timer.current);
    setText("");
    current.current = undefined;
  }, []);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  return { text, announcer: useMemo(() => ({ say, clear }), [say, clear]) };
}

// One change at a time. run sends it, and on success keeps the sentence done
// returns as the notice (and says it); on failure keeps the problem with the
// change's name, so the screen shows it where the change was made. It
// resolves true when the change worked.
export function useChange<Name extends string>(announcer?: Announcer) {
  const { viewer } = useShell();
  const restricted = useRef(viewer.restricted);
  restricted.current = viewer.restricted;
  const hostName = useRef<string | undefined>(undefined);
  hostName.current = useHostName();
  const [busy, setBusy] = useState<Name>();
  const [failure, setFailure] = useState<{ name: Name; problem: Problem }>();
  const [notice, setNotice] = useState("");
  // The change the notice is about, so the screen shows it where it was made.
  const [last, setLast] = useState<Name>();
  const mounted = useRef(true);
  const running = useRef(false);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);
  const run = useCallback(async <T,>(name: Name, what: string, work: () => Promise<T>, done: (value: T) => string): Promise<boolean> => {
    if (running.current) return false;
    running.current = true;
    setBusy(name); setFailure(undefined); setNotice("");
    try {
      const value = await work();
      if (!mounted.current) return false;
      const message = done(value);
      setNotice(message); setLast(name);
      if (message) announcer?.say("status", message);
      return true;
    } catch (error) {
      if (mounted.current) setFailure({ name, problem: problemFrom(error, what, restricted.current, hostName.current) });
      return false;
    } finally {
      running.current = false;
      if (mounted.current) setBusy(undefined);
    }
  }, [announcer]);
  const reset = useCallback(() => { setFailure(undefined); setNotice(""); setLast(undefined); }, []);
  const failed = (name: Name) => failure?.name === name ? failure.problem : undefined;
  // The notice of a change, when it was the last one to work.
  const said = (name: Name | ((last: Name) => boolean)) => last !== undefined && (typeof name === "function" ? name(last) : last === name) ? notice : "";
  return { busy, failure, failed, notice, last, said, run, reset };
}
