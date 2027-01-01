import { useCallback, useEffect, useRef, useState } from "react";
import { useNavigate, useRouterState } from "@tanstack/react-router";
import { batches, bringMailboxes, broughtWords, canLook, choicesOf, copyOver, disconnectedWords, getMailMove, keyToConfirm, lookFirst, lookMailMove, lookOf, mailMoveFailed, mailMoveProblem, notMade, stageOf, uploadProblem, uploadStopped } from "@/lib/mail-move";
import type { Choice, Choices, MailMove, MailMoveProblem, Seen } from "@/lib/mail-move";
import { cancelSource, certificateToConfirm, confirmFingerprint, connectWHM, getSource, openSource, signInWHM, uploadMailFile } from "@/lib/migration-api";
import type { MigrationSource, WHMCertificate, WHMLogin } from "@/lib/migration-api";
import { getWebsiteEmail } from "@/lib/website-email-api";
import type { WebsiteEmail } from "@/lib/website-email-api";
import { WordPressApiError } from "@/lib/wordpress-api";
import { copyIsOn, inOrder, stopMailCopy } from "@/lib/mail-copy";
import { finished, finishedWords, finishMailMove, mailFinishFailed, stillCopying } from "@/lib/mail-finish";
import type { MailArrival } from "@/lib/mail-finish";
import { useRead } from "@/websites/state";
import type { Announcer } from "@/websites/state";
import { useMailCopy } from "./mail-copy-state";
import { useOldForwards } from "./old-forwards-state";

// The behaviour of the card "Bring mailboxes from the old server"
// (MailMoveCard.tsx): what it loads and sends, one step at a time, and the
// life of a password typed for a mailbox, which is in this state only until
// it is sent.

// The open connection's id is in the address (…/email?source=ID), as on the
// page that moves a website, so that a reload comes back to it: the line
// that let Sifruno in need not be run again.
function useSourceInAddress(): [string | undefined, (id: string | undefined) => void] {
  const navigate = useNavigate();
  const raw = useRouterState({ select: (s) => (s.location.search as Record<string, unknown>).source });
  const pathname = useRouterState({ select: (s) => s.location.pathname });
  const set = useCallback((id: string | undefined) => {
    void navigate({ to: pathname, search: (prev: Record<string, unknown>) => ({ ...prev, source: id }), replace: true, resetScroll: false });
  }, [navigate, pathname]);
  return [typeof raw === "string" && /^[a-f0-9]{32}$/.test(raw) ? raw : undefined, set];
}

export type MailMoveStep = "open" | "connect" | "sign_in" | "confirm" | "look" | "bring" | "forward" | "disconnect" | "finish";
const failed: Record<MailMoveStep, string> = {
  open: "The connection to the old server could not be opened again.",
  connect: "Sifruno could not connect to the old server.",
  sign_in: "Sifruno could not sign in to WHM on the old server.",
  confirm: "The fingerprint was not confirmed.",
  look: mailMoveFailed.look,
  bring: mailMoveFailed.bring,
  forward: "The forwarders were not made.",
  disconnect: "The connection was not closed.",
  finish: mailFinishFailed.finish,
};

export function useMailMove({ email, replace, reload, announcer, onBring }: { email: WebsiteEmail; replace: (next: WebsiteEmail) => void; reload: () => void; announcer: Announcer; onBring: () => void }) {
  const id = email.account_id;
  const usable = email.hosted && email.live;
  const [sourceId, setSourceId] = useSourceInAddress();
  // While email is off nothing was moved, and the card is there only for a
  // connection that is still open.
  const record = useRead<MailMove>(undefined, (signal) => getMailMove(id, { signal }), mailMoveFailed.read, email.hosted);
  const { retry: readRecord, replace: replaceRecord } = record;
  const [source, setSource] = useState<MigrationSource>();
  // The person asked for the form.
  const [asked, setAsked] = useState(false);
  // The panel no longer has this connection's WHM login: it restarted, or WHM
  // refused the login. Mail is still copied over the connection.
  const [signedOut, setSignedOut] = useState(false);
  const [certificate, setCertificate] = useState<WHMCertificate>();
  const [fingerprint, setFingerprint] = useState("");
  const [seen, setSeen] = useState<Seen>();
  // The same, and it stays when the connection ends: which mailboxes were not
  // brought is still to be known then.
  const [last, setLast] = useState<Seen>();
  const [own, setOwn] = useState<Choices>({});
  const [busy, setBusy] = useState<MailMoveStep>();
  const [failure, setFailure] = useState<{ step: MailMoveStep; problem: MailMoveProblem }>();
  const [progress, setProgress] = useState<{ done: number; total: number }>();
  const [upload, setUpload] = useState<{ sent: number; total: number }>();
  const sending = useRef<AbortController>(undefined);
  const [received, setReceived] = useState<MigrationSource>();
  const [notice, setNotice] = useState("");
  const running = useRef(false), mounted = useRef(true);
  // Pressed on a failure: that stays, with its button, until the step has ended.
  const again = useRef(false);
  useEffect(() => { mounted.current = true; return () => { mounted.current = false; sending.current?.abort(); }; }, []);

  // Another change of the page (a password set, a mailbox deleted) may have
  // settled one of the mailboxes that were brought.
  const shown = useRef(email);
  useEffect(() => { if (shown.current !== email) { shown.current = email; readRecord(); } }, [email, readRecord]);
  // Both as they are now, together, so that the page's list and this card do
  // not say two things meanwhile. A read that fails shows its problem in its
  // own place, unless whoever asked shows it (quiet). known is the record as
  // a change answered it.
  const [order] = useState(inOrder);
  const refresh = async (known?: MailMove, quiet = false): Promise<MailMove | undefined> => {
    const turn = order.begin();
    const [list, next] = await Promise.allSettled([getWebsiteEmail(id), getMailMove(id)]);
    if (!mounted.current) return undefined;
    if (list.status === "fulfilled") { shown.current = list.value; replace(list.value); } else if (!quiet) reload();
    if (!order.take(turn)) return undefined;
    if (next.status === "fulfilled") { replaceRecord(next.value); return next.value; }
    if (known) replaceRecord(known);
    if (!quiet) readRecord();
    return undefined;
  };

  const made = email.hosted ? record.data?.mailboxes ?? [] : [];
  const look = seen && lookOf(seen, email, record.data), lastLook = last && lookOf(last, email, record.data);
  const choices = look ? choicesOf(look, own) : {};

  // The connection is over, or was never one for this card.
  const leave = () => { setSource(undefined); setSourceId(undefined); setFingerprint(""); setSeen(undefined); setSignedOut(false); setCertificate(undefined); };
  const take = (opened: MigrationSource) => {
    setSource(opened); setSourceId(opened.id); setFingerprint(keyToConfirm(opened)); setSeen(undefined); setSignedOut(false);
  };

  const run = async (step: MailMoveStep, work: () => Promise<void>, words = (problem: MailMoveProblem) => problem): Promise<boolean> => {
    if (running.current) return false;
    running.current = true;
    const kept = again.current;
    setBusy(step); setNotice("");
    if (!kept) setFailure(undefined);
    try {
      await work();
      if (kept && mounted.current) setFailure(undefined);
      return mounted.current;
    } catch (error) {
      if (!mounted.current) return false;
      const problem = words(mailMoveProblem(error, failed[step]));
      // The choices stay for the next connection.
      if (problem.code === "ended" || (problem.status === 404 && step !== "connect" && step !== "finish")) { leave(); setAsked(true); }
      if (problem.code === "signed_out" || step === "look") setSignedOut(problem.code === "signed_out");
      setFailure({ step, problem });
      return false;
    } finally {
      running.current = false;
      if (mounted.current) setBusy(undefined);
    }
  };

  const lookThrough = (migration: string) => run("look", async () => {
    forwards.clear();
    const next = await lookMailMove(id, email.revision, migration);
    // What it found may have been made or deleted since the page was read.
    if (mounted.current) await refresh();
    if (mounted.current) { const now = { look: next, email, record: record.data }; setSeen(now); setLast(now); setSignedOut(false); }
  });
  // Sends a WHM login once. A certificate this server does not trust is no
  // failure: it is shown to compare and trust, and the login was not sent.
  const withLogin = (step: "connect" | "sign_in", send: () => Promise<void>) => {
    setCertificate(undefined);
    return run(step, async () => {
      try {
        await send();
      } catch (error) {
        const unconfirmed = certificateToConfirm(error);
        if (!unconfirmed) throw error;
        if (mounted.current) setCertificate(unconfirmed);
      }
    });
  };
  const open = async (migration: string) => {
    let pinned = false;
    const ok = await run("open", async () => {
      const opened = await getSource(migration);
      if (!mounted.current) return;
      // A move from another kind of server.
      if (opened.via === "server") { leave(); return; }
      pinned = canLook(opened);
      setSource(opened); setFingerprint(keyToConfirm(opened));
    });
    if (ok && pinned && usable) await lookThrough(migration);
  };

  // A reload comes back to the open connection, on the page of a website the
  // card is for; on another one's when the person asks. Where no mailbox can
  // be made now, there is nothing to ask for, and it comes back to be closed.
  const offered = record.data?.offered || !usable;
  const reopened = useRef(false);
  useEffect(() => {
    if (!offered || !sourceId || reopened.current || source) return;
    reopened.current = true;
    void open(sourceId);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [offered, sourceId, source]);

  const copying = useMailCopy({
    email, record: email.hosted ? record.data : undefined, order, replaceRecord, refresh: (known) => refresh(known, true), announcer, mounted,
    connection: usable ? copyOver(source?.id, { looked: look !== undefined, signedOut }) : undefined,
    first: lookFirst(source?.via, { looked: look !== undefined, signedOut }),
    held: busy !== undefined,
    ended: () => { leave(); setAsked(true); },
  });

  const forwards = useOldForwards({
    email, look, announcer, onMake: onBring, run: (work) => run("forward", work), here: () => mounted.current,
    // A forwarder settles no mailbox that was brought.
    take: (next) => { shown.current = next; replace(next); },
  });

  // Closes the connection to the old server, and says what became of the key;
  // or deletes what was unpacked of a backup file.
  const closeSource = async (migration: string): Promise<string> => {
    const words = await cancelSource(migration).then((result) => disconnectedWords(result, source?.via === "mail_file"), (error: unknown) => {
      if (error instanceof WordPressApiError && error.status === 404) return "The connection had ended already.";
      throw error;
    });
    if (mounted.current) { leave(); setOwn({}); setAsked(false); }
    return words;
  };

  // What an upload brought is taken once the page no longer guards that upload:
  // its id goes into the address, which the guard would ask about. The website
  // may have changed meanwhile, so the look is this render's.
  useEffect(() => {
    if (!received || upload) return;
    setReceived(undefined);
    take(received);
    void lookThrough(received.id);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [received, upload]);

  return {
    copying, forwards, record, made, usable, source, look, lastLook, choices, busy, failure, progress, notice, fingerprint, setFingerprint,
    // A look that failed and is tried again stays where its problem is.
    stage: stageOf({ source: source !== undefined, asked, signedOut, looked: look !== undefined, looking: busy === "look" && failure?.step !== "look" }),
    certificate, dismissCertificate: () => setCertificate(undefined),
    ask: async () => { setNotice(""); setAsked(true); if (sourceId && !source) await open(sourceId); },
    // The button on a failure does what failed again.
    again: async (step: () => Promise<unknown>) => { again.current = true; try { await step(); } finally { again.current = false; } },
    dismiss: () => { setAsked(false); setFailure(undefined); setCertificate(undefined); },
    // Another way to connect: what was said of the other one is over.
    switchWay: () => { setFailure(undefined); setCertificate(undefined); },
    dismissFinish: () => setFailure((f) => f?.step === "finish" ? undefined : f),
    choose: (name: string, change: Partial<Choice>) => setOwn((all) => ({ ...all, [name]: { ...choices[name], ...change } })),
    chooseAll: (on: boolean) => setOwn((all) => ({ ...all, ...Object.fromEntries(Object.entries(choices).map(([name, c]) => [name, { ...c, ticked: on }])) })),
    connect: (host: string, port: number) => run("connect", async () => {
      const opened = await openSource(host, port);
      if (mounted.current) take(opened);
    }),
    // Uploads a backup file, and looks into what the server unpacked of it. A
    // person who stopped the upload knows why it is not here.
    upload, stopUpload: () => sending.current?.abort(),
    sendFile: async (file: File) => {
      const controller = sending.current = new AbortController();
      let opened: MigrationSource | undefined, all = false;
      await run("connect", async () => {
        setUpload({ sent: 0, total: file.size });
        try {
          opened = await uploadMailFile(id, file, (sent, total) => { all = sent >= total; if (mounted.current) setUpload({ sent, total }); }, { signal: controller.signal });
        } catch (error) {
          if (!controller.signal.aborted) throw error;
          if (mounted.current) setNotice(uploadStopped(all));
        } finally {
          if (mounted.current) setUpload(undefined);
        }
      }, (problem) => uploadProblem(problem, all));
      if (opened && mounted.current) setReceived(opened);
    },
    connectWHM: (login: WHMLogin, kind: Parameters<typeof connectWHM>[1], sent: () => void) => withLogin("connect", async () => {
      const opened = (await connectWHM(login, kind)).source;
      if (!mounted.current) return;
      sent(); take(opened);
    }),
    // Gives the login back to the connection that is open: its key stays, and
    // so does every copy over it.
    signIn: async (login: WHMLogin, kind: Parameters<typeof connectWHM>[1], sent: () => void) => {
      if (!source) return;
      let back = false;
      await withLogin("sign_in", async () => {
        const next = await signInWHM(source.id, login, kind);
        if (!mounted.current) return;
        sent(); setSource(next); back = true;
      });
      if (back) await lookThrough(source.id);
    },
    confirm: async () => {
      if (!source || !fingerprint) return;
      const pinned = source.pinned_fingerprint === fingerprint || await run("confirm", async () => { const next = await confirmFingerprint(source.id, fingerprint); if (mounted.current) setSource(next); });
      if (pinned) await lookThrough(source.id);
    },
    lookAgain: () => source ? lookThrough(source.id) : Promise.resolve(false),
    // Ten mailboxes at a time: those made stay when a later batch fails.
    bring: () => {
      if (!source || !look) return Promise.resolve(false);
      const parts = batches(look, choices), total = parts.reduce((sum, part) => sum + part.length, 0);
      let revision = email.revision, done = 0;
      return run("bring", async () => {
        onBring();
        try {
          for (const part of parts) {
            setProgress({ done, total });
            const last = await bringMailboxes(id, revision, source.id, part);
            if (!mounted.current) return;
            revision = last.revision; done += part.length;
            const sent = new Set(part.map((m) => m.name));
            setOwn((all) => Object.fromEntries(Object.entries(all).filter(([name]) => !sent.has(name))));
            await refresh(last);
            if (done === total) announcer.say("mail-move", broughtWords(last.mailboxes));
          }
        } catch (error) {
          if (mounted.current) await refresh();
          throw error;
        } finally {
          if (mounted.current) setProgress(undefined);
        }
      }, (problem) => notMade(problem, done, total));
    },
    disconnect: () => source ? run("disconnect", async () => {
      const words = await closeSource(source.id);
      if (mounted.current) { setNotice(words); announcer.say("mail-move", words); }
    }) : Promise.resolve(false),
    // Ends the move of the mailboxes named: a copy that is on is stopped
    // first, and the connection is closed after it, if that was asked for.
    // Whatever went wrong, the record is read again. It decides: a lost answer
    // is none to a person whose mailboxes are all finished.
    finish: (names: string[], disconnect: boolean, arrival: MailArrival | undefined) => run("finish", async () => {
      try {
        if (record.data && copyIsOn(record.data)) {
          const stopped = await stopMailCopy(id);
          if (!mounted.current) return;
          order.changed(); replaceRecord(stopped);
          if (copyIsOn(stopped)) throw stillCopying();
        }
        const next = await finishMailMove(id, email.revision, names);
        if (!mounted.current) return;
        order.changed(); replaceRecord(next);
        await refresh(next, true);
      } catch (error) {
        if (!mounted.current) return;
        if (!finished(await refresh(undefined, true), names)) throw error;
      }
      if (!mounted.current) return;
      const words = finishedWords(names, email.domain, arrival);
      setNotice(words); announcer.say("mail-move", words);
      if (!disconnect || !source) return;
      try {
        const closed = await closeSource(source.id);
        if (mounted.current) { setNotice(`${words} ${closed}`); announcer.say("mail-move", `${words} ${closed}`); }
      } catch (error) {
        // The move is finished all the same; the card offers this once more.
        if (mounted.current) setFailure({ step: "disconnect", problem: mailMoveProblem(error, failed.disconnect) });
      }
    }),
  };
}
