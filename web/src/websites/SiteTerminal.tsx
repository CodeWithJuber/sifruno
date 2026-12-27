import { useCallback, useEffect, useId, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { CircleStop, ClipboardPaste, Copy, Info, SquareTerminal, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Kbd } from "@/components/ui/kbd";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import { closeTerminal, droppedWords, endedWords, getSetting, openTerminal, quietWords, readRoute, saveRoute, showTerminal, TerminalError, terminalsSection, typeInTerminal, unanswered, whatFailed } from "@/lib/terminal-api";
import type { TerminalSetting } from "@/lib/terminal-api";
import { FrameReader, Typing } from "@/lib/terminal-wire";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { panel } from "@/WebsitesPage";
import { problemFrom, useRead } from "./state";
import type { Problem } from "./state";
import type { TerminalScreen } from "./terminal-screen";

// Terminal, an admin's tab of a website: a shell as the website's own Linux
// user. The requests and the words are lib/terminal-api.ts, the order of what
// is typed lib/terminal-wire.ts, the screen terminal-screen.ts, which is loaded
// when a terminal is opened. This file is the page around them.
//
// A terminal lives as long as the page shows it: the server ends it when the
// answer it is shown with is cut, whatever cut it.

// How a terminal ended: in the server's words, or in a problem. shown: it was
// open, so what it showed stays on the page.
interface End { words: string; problem?: Problem; shown: boolean }

export function SiteTerminal({ site }: { site: Website }) {
  const { viewer } = useShell();
  const { data, problem, loading, retry } = useRead<TerminalSetting>(undefined, (signal) => getSetting({ signal }), whatFailed.read, viewer.can(readRoute));
  // Which terminal of this visit is on the page; 0 before the first.
  const [visit, setVisit] = useState(0);
  const [end, setEnd] = useState<End>();
  const openRef = useRef<HTMLButtonElement>(null);
  const boxRef = useRef<HTMLDivElement>(null);
  const running = site.state === "active";
  const open = visit > 0 && !end;

  const start = () => { setEnd(undefined); setVisit((n) => n + 1); };
  const ended = useCallback((how: End) => { setEnd(how); }, []);
  // Back to the button, unless the person has gone on to something else. The
  // shell puts a lost focus on the page's main region.
  useEffect(() => {
    if (!end) return;
    const active = document.activeElement;
    if (!active || active === document.body || active.id === "panel-main" || boxRef.current?.contains(active)) openRef.current?.focus();
  }, [end]);

  return <section className={`${panel} flex flex-col gap-4 p-4 md:p-5`} aria-labelledby="site-terminal-heading" data-testid="site-terminal" data-phase={open ? "open" : end ? "ended" : "closed"}>
    <div className="flex flex-col gap-1">
      <h2 id="site-terminal-heading" tabIndex={-1} className="outline-none">Terminal</h2>
      <div className="max-w-prose text-sm text-muted-foreground">A command line as this website's own user, <code translate="no">{site.username}</code>, in its files. It can do what the website can do, and nothing else on this server.</div>
    </div>
    {problem && !data && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="site-terminal-problem" />}
    {!data && !problem && <div role="status" aria-label="Loading whether terminals are turned on…"><Skeleton className="h-9 w-40" /></div>}
    {data && !data.on && visit === 0 && <Alert variant="info" data-testid="site-terminal-off">
      <Info aria-hidden="true" />
      <AlertTitle>Terminals are turned off</AlertTitle>
      <AlertDescription>
        <div className="text-foreground">They are off on every server until an admin turns them on. {viewer.can(saveRoute) && <Link to="/settings" hash={terminalsSection} className="text-primary underline underline-offset-4 hover:decoration-2" data-testid="site-terminal-settings">Turn them on in Settings</Link>}</div>
      </AlertDescription>
    </Alert>}
    {data && (data.on || visit > 0) && <>
      <p className="flex max-w-prose items-start gap-2 text-sm text-foreground" data-testid="site-terminal-warning">
        <TriangleAlert className="size-4 translate-y-0.5 text-warning" aria-hidden="true" />
        <span>The website's own programs can see what is typed here, so never type a password of this server in it.</span>
      </p>
      {!running && !open && <Alert variant="info" data-testid="site-terminal-suspended">
        <Info aria-hidden="true" />
        <AlertTitle>{site.state === "suspended" ? "This website is suspended" : "This website is not running"}</AlertTitle>
        <AlertDescription><div className="text-foreground">{site.state === "suspended" ? "Nothing runs as its user until you resume it, on its Settings tab." : "Its hosting account needs a check first. The Overview tab says what is wrong."}</div></AlertDescription>
      </Alert>}
      {visit > 0 && (!end || end.shown) && <div ref={boxRef}><OpenTerminal key={visit} site={site} onEnd={ended} /></div>}
      {end && (end.problem
        ? <ProblemAlert problem={end.problem} testId="site-terminal-failed" />
        : <Alert variant="info" role="status" data-testid="site-terminal-ended">
          <CircleStop aria-hidden="true" />
          <AlertTitle>This terminal has ended</AlertTitle>
          <AlertDescription><div className="text-foreground" data-testid="site-terminal-ended-why">{end.words}</div></AlertDescription>
        </Alert>)}
      {!open && <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        <Button ref={openRef} onClick={start} disabled={!running} aria-describedby="site-terminal-rules" data-testid="site-terminal-open"><SquareTerminal data-icon="inline-start" aria-hidden="true" />{end?.shown ? "Open again" : "Open terminal"}</Button>
      </div>}
      <p id="site-terminal-rules" className="max-w-prose text-sm text-muted-foreground">A terminal ends, with everything that runs in it, when you leave this page or press no key for 15 minutes. Activity shows who opened one and when, never what was typed.</p>
    </>}
  </section>;
}

// Keys a phone's keyboard does not have.
const phoneKeys: readonly { label: string; name?: string; keys: string }[] = [
  { label: "Esc", keys: "\x1b" }, { label: "Tab", keys: "\t" }, { label: "Ctrl+C", keys: "\x03" }, { label: "Ctrl+D", keys: "\x04" },
  { label: "↑", name: "Up", keys: "\x1b[A" }, { label: "↓", name: "Down", keys: "\x1b[B" }, { label: "←", name: "Left", keys: "\x1b[D" }, { label: "→", name: "Right", keys: "\x1b[C" },
];

// One terminal, from the press of the button to its end. It opens when it
// appears; its key in the parent makes the next one a new one.
function OpenTerminal({ site, onEnd }: { site: Website; onEnd: (end: End) => void }) {
  const ids = useId();
  const { viewer } = useShell();
  const csrf = useRef("");
  csrf.current = viewer.session?.csrf_token ?? "";
  const [phase, setPhase] = useState<"opening" | "open" | "ended">("opening");
  const [quiet, setQuiet] = useState(0);
  const [note, setNote] = useState("");
  const [ending, setEnding] = useState(false);
  const rootRef = useRef<HTMLDivElement>(null);
  const hostRef = useRef<HTMLDivElement>(null);
  const endRef = useRef<HTMLButtonElement>(null);
  const noteRef = useRef<HTMLParagraphElement>(null);
  const screen = useRef<TerminalScreen>(undefined);
  const typing = useRef<Typing>(undefined);
  const id = useRef("");
  const accountId = site.account_id, domain = site.domain;

  useEffect(() => {
    const host = hostRef.current;
    if (!host) return;
    // Aborted when the page goes away, which ends the terminal.
    const page = new AbortController();
    let done = false;
    let shownYet = false;
    let behind = false;
    // When the page last said that something was dropped.
    let toldAt = -Infinity;
    const finish = (end: Omit<End, "shown">) => {
      if (done || page.signal.aborted) return;
      done = true;
      typing.current?.stop();
      screen.current?.end();
      page.abort();
      setPhase("ended"); setQuiet(0); setNote("");
      onEnd({ ...end, shown: shownYet });
    };
    const fail = (error: unknown, what: string) => { finish({ words: "", problem: problemFrom(error, what) }); };
    const run = async () => {
      const { openScreen } = await import("./terminal-screen");
      if (page.signal.aborted) return;
      const shown = openScreen(host, {
        label: `Terminal of ${domain}`, describedBy: `${ids}-leave`,
        onType: (bytes) => {
          if (typing.current?.type(bytes) === false) setNote("That is too much to paste, so nothing of it was typed. Upload it as a file on the Files tab instead.");
          // A key already on its way does not take away what was just said.
          else if (performance.now() - toldAt > 2000) setNote("");
        },
        onAnswer: (bytes) => typing.current?.answer(bytes),
        onResize: (columns, rows) => typing.current?.resize(columns, rows),
        onLeave: () => endRef.current?.focus(),
      });
      screen.current = shown;
      const size = shown.size();
      const opened = await openTerminal(accountId, size, csrf.current, page.signal);
      id.current = opened;
      const sender = new Typing({
        send: (input) => typeInTerminal(accountId, opened, input, csrf.current, page.signal), unanswered,
        failed: (error) => {
          if (!(error instanceof TerminalError && error.status === 404)) { fail(error, whatFailed.type); return; }
          // It has ended, and the last frame says why. A page that is far
          // behind with what the terminal showed leaves out the rest of that.
          window.setTimeout(() => { behind = true; }, 1000);
          window.setTimeout(() => { fail(error, whatFailed.type); }, 10000);
        },
      });
      typing.current = sender;
      const reader = await showTerminal(accountId, opened, page.signal);
      shownYet = true;
      setPhase("open");
      shown.focus();
      const now = shown.size();
      if (now.columns !== size.columns || now.rows !== size.rows) sender.resize(now.columns, now.rows);
      const frames = new FrameReader();
      for (;;) {
        const { value, done: over } = await reader.read();
        if (over) break;
        for (const frame of frames.push(value)) {
          if (frame.kind === "shown") { if (!behind) await shown.show(frame.bytes); }
          else if (frame.kind === "quiet") setQuiet(frame.seconds);
          else if (frame.kind === "dropped") { sender.dropped(); toldAt = performance.now(); setNote(droppedWords); }
          else { finish({ words: endedWords(frame) }); return; }
        }
      }
      finish({ words: endedWords(undefined) });
    };
    run().catch((error: unknown) => {
      // Once it was open, an answer that breaks off is a lost connection.
      if (shownYet && !(error instanceof Error && "why" in error)) finish({ words: endedWords(undefined) });
      else fail(error, whatFailed.open);
    });
    return () => {
      page.abort();
      typing.current?.stop();
      screen.current?.dispose();
      typing.current = undefined; screen.current = undefined; id.current = "";
    };
    // A terminal is one website's, and this component is keyed by its visit.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accountId]);

  // All of it in view, with the way out below it; on a screen too low for
  // that, from its top.
  useEffect(() => {
    const root = rootRef.current;
    if (phase === "open" && root) root.scrollIntoView({ block: root.offsetHeight > window.innerHeight - 96 ? "start" : "nearest" });
  }, [phase]);

  // What the page has to say is below the terminal, and may be below the window.
  useEffect(() => { if (note) noteRef.current?.scrollIntoView({ block: "nearest" }); }, [note]);

  const press = (keys: string) => { typing.current?.type(new TextEncoder().encode(keys)); };
  const copy = async () => {
    const text = screen.current?.selection() ?? "";
    if (!text) { setNote("Select some text in the terminal first, then copy it."); return; }
    try { await navigator.clipboard.writeText(text); setNote("Copied."); } catch { setNote("The browser did not let the panel copy. Press Ctrl+C in the terminal while the text is selected."); }
    screen.current?.focus();
  };
  const paste = async () => {
    try { const text = await navigator.clipboard.readText(); setNote(""); screen.current?.paste(text); } catch { setNote("The browser did not let the panel read what you copied. Press Ctrl+V in the terminal instead."); }
    screen.current?.focus();
  };
  const stop = async () => {
    if (ending) return;
    setEnding(true);
    // The end arrives with the terminal's own answer.
    try { await closeTerminal(accountId, id.current, csrf.current); } catch { setNote("The terminal did not end. Leave this page to end it."); setEnding(false); }
  };

  const live = phase === "open";
  return <div ref={rootRef} className="flex min-w-0 scroll-mt-20 scroll-mb-4 flex-col gap-3" data-testid="terminal" data-phase={phase}>
    <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
      <span role="status"><StatusLight tone={live ? "success" : "neutral"} label={live ? "Open" : phase === "opening" ? "Opening…" : "Ended"} /></span>
      {live && <div className="flex flex-wrap gap-2">
        <Button variant="outline" size="sm" onClick={() => void copy()} data-testid="terminal-copy"><Copy data-icon="inline-start" aria-hidden="true" />Copy</Button>
        <Button variant="outline" size="sm" onClick={() => void paste()} data-testid="terminal-paste"><ClipboardPaste data-icon="inline-start" aria-hidden="true" />Paste</Button>
      </div>}
    </div>
    {quiet > 0 && live && <Alert variant="warning" role="alert" data-testid="terminal-quiet">
      <TriangleAlert aria-hidden="true" />
      <AlertTitle>This terminal is about to end</AlertTitle>
      <AlertDescription><div className="text-foreground">{quietWords(quiet)}</div></AlertDescription>
    </Alert>}
    {/* The screen reads left to right in every language. The space inside is on
        this box, for the screen measures the one it fills. */}
    <div dir="ltr" translate="no" className="h-[28rem] max-h-[70dvh] min-w-0 rounded-lg border border-input bg-card p-2 focus-within:outline-2 focus-within:outline-offset-2 focus-within:outline-ring" data-testid="terminal-box">
      <div ref={hostRef} className="size-full min-w-0 overflow-hidden" data-testid="terminal-screen" />
    </div>
    {live && <>
      <div className="hidden flex-wrap gap-2 pointer-coarse:flex" role="group" aria-label="Keys a phone does not have" data-testid="terminal-keys">
        {/* The press must not take the keyboard away from the terminal. */}
        {phoneKeys.map((key) => <Button key={key.label} variant="outline" size="sm" aria-label={key.name} onPointerDown={(event) => event.preventDefault()} onClick={() => press(key.keys)}>{key.label}</Button>)}
      </div>
      <p className="hidden text-sm text-muted-foreground pointer-coarse:block">On a phone, commands work and programs that fill the screen, such as nano, are cramped: turn the phone on its side, or use a computer.</p>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <p id={`${ids}-leave`} className="text-sm text-muted-foreground pointer-coarse:hidden" data-testid="terminal-leave">Tab goes to the shell. To leave the terminal with the keyboard, press <Kbd>Ctrl</Kbd> <Kbd>Shift</Kbd> <Kbd>Enter</Kbd>.</p>
        <Button ref={endRef} variant="outline" size="sm" onClick={() => void stop()} data-testid="terminal-end"><CircleStop data-icon="inline-start" aria-hidden="true" />End terminal</Button>
      </div>
    </>}
    <p ref={noteRef} role="status" className="max-w-prose scroll-mb-4 text-sm text-foreground empty:hidden" data-testid="terminal-note">{note}</p>
  </div>;
}
