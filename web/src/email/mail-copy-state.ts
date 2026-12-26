import { useEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { copyIsOn, copyMail, copyNews, mailCopyFailed, stopMailCopy, tickedToCopy, toGoOn } from "@/lib/mail-copy";
import type { inOrder } from "@/lib/mail-copy";
import { getMailMove, mailMoveProblem } from "@/lib/mail-move";
import type { LookFirst, MailMove, MailMoveProblem } from "@/lib/mail-move";
import type { WebsiteEmail } from "@/lib/website-email-api";
import type { Announcer } from "@/websites/state";

// The behaviour of "Copy the old mail" (MailCopyPart.tsx). The panel copies
// by itself (internal/mailmove); this starts and stops that, reads how far it
// is while it is on, and hands a new connection to a copy that waits for one.

const everyMs = 3000, waitingMs = 10000;
// While a copy goes on, every so many reads take the page's list of
// mailboxes along, whose sizes grow meanwhile.
const listEvery = 10;

interface Input {
  email: WebsiteEmail;
  record: MailMove | undefined;
  order: ReturnType<typeof inOrder>;
  replaceRecord: (next: MailMove) => void;
  // Reads the page's list and the record together.
  refresh: (known?: MailMove) => Promise<MailMove | undefined>;
  announcer: Announcer;
  mounted: RefObject<boolean>;
  // The open connection to the old server that mail can come over.
  connection: string | undefined;
  // What to press there before a mailbox that was not found is copied again.
  first: LookFirst;
  // The card is at something that changes the website, or its connection.
  held: boolean;
  // The connection turned out to be over.
  ended: () => void;
}

export function useMailCopy({ email, record, order, replaceRecord, refresh, announcer, mounted, connection, first, held, ended }: Input) {
  const id = email.account_id;
  const [own, setOwn] = useState<Record<string, boolean>>({});
  const [busy, setBusy] = useState<"copy" | "stop">();
  const [failure, setFailure] = useState<{ step: "copy" | "stop"; names: string[]; problem: MailMoveProblem }>();
  // The last read did not get through: what is shown may be old. over: no
  // further one will.
  const [stale, setStale] = useState<{ over: boolean; problem: MailMoveProblem }>();
  const running = useRef(false);
  const on = record !== undefined && copyIsOn(record);

  const latest = useRef({ record, refresh, replaceRecord, first });
  latest.current = { record, refresh, replaceRecord, first };

  // What changed is said once, whoever changed it.
  const before = useRef<MailMove>(undefined), said = useRef("");
  useEffect(() => {
    const was = before.current;
    before.current = record;
    if (!record) return;
    const news = was ? copyNews(was, record, latest.current.first) : "";
    if (news && news !== said.current) announcer.say("mail-copy", news);
    if (news) said.current = news;
    // The copy does what was asked for after all, or another page asked.
    const { copy: job } = record;
    if (job && !job.stopping && job.waiting === "") setFailure((f) => f?.step === "copy" && f.names.every((name) => job.mailboxes.includes(name)) ? undefined : f);
    if (!copyIsOn(record)) setFailure((f) => f?.step === "stop" ? undefined : f);
  }, [record, announcer]);

  const pace = record?.copy && record.copy.waiting !== "" ? waitingMs : everyMs;
  useEffect(() => {
    if (!on) { setStale(undefined); return; }
    let timer = 0, live = true, count = 0;
    const next = (ms: number) => { if (live) timer = window.setTimeout(() => void look(), ms); };
    const look = async () => {
      const turn = order.begin();
      count += 1;
      try {
        const now = await getMailMove(id);
        if (!live || !mounted.current) return;
        setStale(undefined);
        // A mailbox that is finished, or a website that was suspended,
        // changes the rest of the page too.
        const states = (move: MailMove | undefined) => JSON.stringify([move?.copy?.mailboxes, move?.copy?.waiting, move?.mailboxes.map((m) => [m.name, m.state, m.copy?.state])]);
        if (states(now) !== states(latest.current.record) || count % listEvery === 0) await latest.current.refresh(now);
        else if (order.take(turn)) latest.current.replaceRecord(now);
      } catch (error) {
        if (!live || !mounted.current) return;
        // getMailMove's error carries the whole problem.
        const problem = error as MailMoveProblem, over = [401, 403, 404].includes(problem.status);
        setStale({ over, problem });
        if (over) return;
        next(waitingMs);
        return;
      }
      next(pace);
    };
    next(pace);
    return () => { live = false; window.clearTimeout(timer); };
  }, [on, pace, id, order, mounted]);

  // After a refusal or no answer the page is read again, and shows what is.
  // A problem that this answers is not shown beside it: a stop whose answer
  // was lost, or a connection that the copy is said to wait for already.
  const run = async (step: "copy" | "stop", names: string[], what: string, work: () => Promise<MailMove>): Promise<boolean> => {
    if (running.current) return false;
    running.current = true;
    setBusy(step); setFailure(undefined); said.current = "";
    try {
      const move = await work();
      if (!mounted.current) return false;
      order.changed();
      replaceRecord(move);
      if (step === "stop") await refresh(move);
      else setOwn({});
      return mounted.current;
    } catch (error) {
      if (!mounted.current) return false;
      const problem = mailMoveProblem(error, what), over = problem.code === "ended";
      const now = problem.status === 401 ? undefined : await refresh();
      if (!mounted.current) return false;
      const isSo = now && (step === "stop" ? !copyIsOn(now) || now.copy?.stopping
        : over ? now.copy?.waiting === "connection" : problem.code === "stopped" && names.every((name) => now.copy?.mailboxes.includes(name)));
      if (over) ended();
      if (!isSo) setFailure({ step, names, problem });
      return Boolean(isSo) && !over;
    } finally {
      running.current = false;
      if (mounted.current) setBusy(undefined);
    }
  };

  const copy = (names: string[]) => {
    if (!connection || names.length === 0) return Promise.resolve(false);
    const what = record?.copy ? mailCopyFailed.goOn : mailCopyFailed.start;
    return run("copy", names, what, () => copyMail(id, email.revision, connection, names, what));
  };

  // A copy that waits for a connection gets the one that is open here, once.
  const handed = useRef(""), waits = toGoOn(record);
  useEffect(() => {
    if (!connection || waits.length === 0 || held || busy || handed.current === connection) return;
    handed.current = connection;
    void copy(waits);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [connection, waits.length, held, busy]);

  return {
    on, busy, failure, stale, connection, first, held,
    names: record ? tickedToCopy(record, own) : [],
    tick: (name: string, to: boolean) => setOwn((all) => ({ ...all, [name]: to })),
    copy,
    stop: () => run("stop", [], mailCopyFailed.stop, () => stopMailCopy(id)),
  };
}
export type MailCopying = ReturnType<typeof useMailCopy>;
