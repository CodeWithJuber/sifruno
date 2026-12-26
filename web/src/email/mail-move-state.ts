import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { batches, bringMailboxes, choicesOf, disconnectedWords, getMailMove, lookMailMove, lookNow, madeWords, mailMoveFailed, mailMoveProblem } from "@/lib/mail-move";
import type { Choice, Choices, MailMove, MailMoveLook, MailMoveProblem } from "@/lib/mail-move";
import { cancelSource, confirmFingerprint, getSource, openSource } from "@/lib/migration-api";
import type { MigrationSource } from "@/lib/migration-api";
import type { WebsiteEmail } from "@/lib/website-email-api";
import { WordPressApiError } from "@/lib/wordpress-api";
import { useRead } from "@/websites/state";
import type { Announcer } from "@/websites/state";

// The behaviour of the card "Bring mailboxes from the old server"
// (MailMoveCard.tsx): what it loads and sends, one step at a time, and the
// life of a password typed for a mailbox, which is in this state only until
// it is sent.

// The open connection's id is in the address (/email?source=ID), as on the
// page that moves a website, so that a reload comes back to it: the line
// that let Sifruno in need not be run again.
function useSourceInAddress(): [string | undefined, (id: string | undefined) => void] {
  const navigate = useNavigate();
  const raw = useRouterState({ select: (s) => (s.location.search as Record<string, unknown>).source });
  const set = useCallback((id: string | undefined) => {
    void navigate({ to: "/email", search: (prev: Record<string, unknown>) => ({ ...prev, source: id }), replace: true, resetScroll: false });
  }, [navigate]);
  return [typeof raw === "string" && /^[a-f0-9]{32}$/.test(raw) ? raw : undefined, set];
}

export type MailMoveStep = "open" | "connect" | "confirm" | "look" | "bring" | "disconnect";
const failed: Record<MailMoveStep, string> = {
  open: "The connection to the old server could not be opened again.",
  connect: "Sifruno could not connect to the old server.",
  confirm: "The fingerprint was not confirmed.",
  look: mailMoveFailed.look,
  bring: mailMoveFailed.bring,
  disconnect: "The connection was not closed.",
};

export function useMailMove({ email, reload, announcer }: { email: WebsiteEmail; reload: () => void; announcer: Announcer }) {
  const id = email.account_id;
  const record = useRead<MailMove>(undefined, (signal) => getMailMove(id, { signal }), mailMoveFailed.read);
  const { retry: readRecord, replace: replaceRecord } = record;
  const [sourceId, setSourceId] = useSourceInAddress();
  const [source, setSource] = useState<MigrationSource>();
  // The person asked for the form.
  const [asked, setAsked] = useState(false);
  const [fingerprint, setFingerprint] = useState("");
  const [seen, setSeen] = useState<MailMoveLook>();
  const [own, setOwn] = useState<Choices>({});
  const [busy, setBusy] = useState<MailMoveStep>();
  const [failure, setFailure] = useState<{ step: MailMoveStep; problem: MailMoveProblem }>();
  const [progress, setProgress] = useState<{ done: number; total: number }>();
  const [notice, setNotice] = useState("");
  const running = useRef(false), mounted = useRef(true);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; }; }, []);

  // Another change of the page (a password set, a mailbox deleted) may have
  // settled one of the mailboxes that were brought.
  const shown = useRef(email);
  useEffect(() => { if (shown.current !== email) { shown.current = email; readRecord(); } }, [email, readRecord]);

  const made = record.data?.mailboxes ?? [];
  const look = seen && lookNow(seen, email, made);
  const choices = look ? choicesOf(look, own) : {};

  // The connection is over, or was never one for this card.
  const leave = () => { setSource(undefined); setSourceId(undefined); setFingerprint(""); setSeen(undefined); };

  const run = async (step: MailMoveStep, work: () => Promise<void>): Promise<boolean> => {
    if (running.current) return false;
    running.current = true;
    setBusy(step); setFailure(undefined); setNotice("");
    try {
      await work();
      return mounted.current;
    } catch (error) {
      if (!mounted.current) return false;
      const problem = mailMoveProblem(error, failed[step]);
      // The choices stay for the next connection.
      if (problem.code === "ended" || (problem.status === 404 && step !== "connect")) { leave(); setAsked(true); }
      setFailure({ step, problem });
      return false;
    } finally {
      running.current = false;
      if (mounted.current) setBusy(undefined);
    }
  };

  const lookThrough = (migration: string) => run("look", async () => {
    const next = await lookMailMove(id, email.revision, migration);
    if (mounted.current) setSeen(next);
  });
  const open = async (migration: string) => {
    let pinned = false;
    const ok = await run("open", async () => {
      const opened = await getSource(migration);
      if (!mounted.current) return;
      // A move with a WHM login, or from another kind of server.
      if (opened.via !== "") { leave(); return; }
      pinned = opened.pinned_fingerprint !== "";
      setSource(opened); setFingerprint(opened.pinned_fingerprint);
    });
    if (ok && pinned) await lookThrough(migration);
  };

  // A reload comes back to the open connection, on the page of a website the
  // card is for; on another one's when the person asks.
  const offered = record.data?.offered;
  const reopened = useRef(false);
  useEffect(() => {
    if (!offered || !sourceId || reopened.current || source) return;
    reopened.current = true;
    void open(sourceId);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [offered, sourceId, source]);

  return {
    record, made, source, look, choices, busy, failure, progress, notice, fingerprint, setFingerprint,
    // The line to run on the old server stays in sight until a look got
    // through: that is what a first one most often fails for.
    stage: !source ? (asked ? "connect" : "closed") : look ? "choose" : busy === "look" ? "looking" : "confirm",
    ask: () => { setNotice(""); setAsked(true); if (sourceId && !source) void open(sourceId); },
    dismiss: () => { setAsked(false); setFailure(undefined); },
    choose: (name: string, change: Partial<Choice>) => setOwn((all) => ({ ...all, [name]: { ...choices[name], ...change } })),
    chooseAll: (on: boolean) => setOwn((all) => ({ ...all, ...Object.fromEntries(Object.entries(choices).map(([name, c]) => [name, { ...c, ticked: on }])) })),
    connect: (host: string, port: number) => run("connect", async () => {
      const opened = await openSource(host, port);
      if (!mounted.current) return;
      setSource(opened); setSourceId(opened.id);
    }),
    confirm: async () => {
      if (!source || !fingerprint) return;
      const pinned = source.pinned_fingerprint === fingerprint || await run("confirm", async () => { const next = await confirmFingerprint(source.id, fingerprint); if (mounted.current) setSource(next); });
      if (pinned) await lookThrough(source.id);
    },
    lookAgain: () => source ? lookThrough(source.id) : Promise.resolve(false),
    // Ten mailboxes at a time: those made stay when a later batch fails.
    bring: () => run("bring", async () => {
      if (!source || !look) return;
      const parts = batches(look, choices), total = parts.reduce((sum, part) => sum + part.length, 0);
      let revision = email.revision, done = 0, last: MailMove | undefined;
      try {
        for (const part of parts) {
          setProgress({ done, total });
          last = await bringMailboxes(id, revision, source.id, part);
          if (!mounted.current) return;
          revision = last.revision; done += part.length;
          replaceRecord(last);
          const sent = new Set(part.map((m) => m.name));
          setOwn((all) => Object.fromEntries(Object.entries(all).filter(([name]) => !sent.has(name))));
        }
        if (last) announcer.say("mail-move", `${madeWords(last.mailboxes)}.`);
      } finally {
        // The page's new read brings the record's with it.
        if (mounted.current) { setProgress(undefined); reload(); }
      }
    }),
    disconnect: () => source ? run("disconnect", async () => {
      const words = await cancelSource(source.id).then(disconnectedWords, (error: unknown) => {
        if (error instanceof WordPressApiError && error.status === 404) return "The connection had ended already.";
        throw error;
      });
      if (!mounted.current) return;
      leave(); setOwn({}); setAsked(false); setNotice(words); announcer.say("mail-move", words);
    }) : Promise.resolve(false),
  };
}
