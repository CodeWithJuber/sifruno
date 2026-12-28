import { useEffect, useRef, useState } from "react";
import { Check, Copy, LoaderCircle, Send, Sparkles } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from "@/components/ui/dialog";
import { Skeleton } from "@/components/ui/skeleton";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { destinationLine, getSettings, preview, readRoute, send, whatFailed } from "@/lib/aihelp-api";
import type { AIHelp, Answer, Preview, Suggestion } from "@/lib/aihelp-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { useProblemFrom, useRead } from "@/websites/state";
import { Changed, ReviewChange, SuggestionCards } from "@/websites/SuggestedChange";
import type { Changes } from "@/websites/SuggestedChange";
import { useRetry } from "@/hooks/use-retry";

// "Explain these errors" beside a website's error log (lib/aihelp-api.ts),
// only for an admin and only while AI help is on. The dialog shows the exact
// text first; Send names it. The answer is shown as text and nothing else:
// no markup, no links. A change it suggests is a card under it, made only by
// a person (SuggestedChange.tsx).

export function ExplainErrors({ site, active, changes }: { site: Website; active: boolean; changes: Changes }) {
  const { viewer } = useShell();
  // A read that fails shows no button: the log stays usable.
  const settings = useRead<AIHelp>(undefined, (signal) => getSettings({ signal }), whatFailed.read, active && viewer.can(readRoute));
  const [open, setOpen] = useState(false);
  if (!viewer.can(readRoute) || !settings.data?.on) return null;
  return <Dialog open={open} onOpenChange={setOpen}>
    <DialogTrigger render={<Button variant="outline" size="sm" data-testid="explain-errors" />}>
      <Sparkles data-icon="inline-start" aria-hidden="true" />Explain these errors
    </DialogTrigger>
    <DialogContent className="sm:max-w-2xl" data-testid="explain-dialog">
      <DialogHeader>
        <DialogTitle>Explain these errors</DialogTitle>
        <DialogDescription>A model reads lines of this website's error log and says what may be wrong.</DialogDescription>
      </DialogHeader>
      {open && <Explain site={site} changes={changes} />}
    </DialogContent>
  </Dialog>;
}

function Explain({ site, changes }: { site: Website; changes: Changes }) {
  const accountId = site.account_id;
  const { viewer } = useShell();
  const csrf = viewer.session?.csrf_token ?? "";
  const problemFrom = useProblemFrom();
  const [shown, setShown] = useState<Preview>();
  const [answer, setAnswer] = useState<Answer>();
  const [problem, setProblem] = useState<Problem>();
  const [sending, setSending] = useState(false);
  const { attempt, retry, settle } = useRetry();
  const [review, setReview] = useState<Suggestion>();
  const [changed, setChanged] = useState("");
  const live = useRef(true);
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => { live.current = true; return () => { live.current = false; }; }, []);
  useEffect(() => {
    let current = true;
    const controller = new AbortController();
    setShown(undefined); setAnswer(undefined); setReview(undefined); setChanged("");
    preview(accountId, csrf, controller.signal).then(
      (value) => { if (current) { setShown(value); setProblem(undefined); settle(); } },
      (error) => { if (current) { setProblem(problemFrom(error, whatFailed.preview)); settle(); } });
    return () => { current = false; controller.abort(); };
  }, [accountId, attempt, settle]);
  // The heading takes focus when the answer comes, and again after a review.
  useEffect(() => { if (answer && !review) heading.current?.focus(); }, [answer, review]);

  const submit = () => {
    if (!shown || sending) return;
    setSending(true); setProblem(undefined);
    send(accountId, shown.id, csrf).then(
      (value) => { if (live.current) { setAnswer(value); setSending(false); } },
      (error) => { if (live.current) { setProblem(problemFrom(error, whatFailed.send)); setSending(false); } });
  };

  if (review) {
    return <ReviewChange suggestion={review} site={site} changes={changes} onLeave={() => setReview(undefined)}
      onDone={(said) => { setChanged(said); setReview(undefined); }} />;
  }

  return <>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retryLabel="Show the text again" testId="explain-problem" />}
    {!shown && !problem && <div role="status" aria-label="Preparing the text…"><Skeleton className="h-40 w-full" /></div>}
    {answer && <div className="flex min-w-0 flex-col gap-2" data-testid="explain-answer">
      <h3 ref={heading} tabIndex={-1} className="text-sm font-medium outline-none">Written by AI. It can be wrong.{changed ? "" : " Nothing on the server was changed."}</h3>
      {/* Text only: React escapes it, and nothing in it is a link or markup. */}
      <div dir="auto" className="max-h-96 overflow-auto rounded-lg border border-border bg-card p-3 text-sm wrap-anywhere whitespace-pre-wrap" data-testid="explain-answer-text">{answer.answer}</div>
      {answer.cut && <p className="text-sm text-muted-foreground" data-testid="explain-cut">The answer stops early: it reached the limit on its length.</p>}
      {changed ? <Changed said={changed} others={answer.suggestions.length > 1} /> : <SuggestionCards suggestions={answer.suggestions} onReview={setReview} />}
    </div>}
    {shown && !answer && <div className="flex min-w-0 flex-col gap-3">
      <p className="text-sm wrap-anywhere" data-testid="explain-destination">
        Nothing has been sent yet. Send gives the text below to <bdi translate="no" className="font-medium">{shown.service}</bdi>, model <bdi translate="no" className="font-medium">{shown.model}</bdi>. {destinationLine(shown)}
      </p>
      <p className="text-sm text-muted-foreground">Secrets, addresses and names were taken out of the log lines, but this can miss something. Read the text before you send it.</p>
      <div className="max-h-[45dvh] overflow-auto rounded-lg border border-border bg-muted" role="region" aria-label="The text to send" tabIndex={0}>
        <pre dir="ltr" translate="no" className="m-0 p-3 text-start font-mono text-xs leading-relaxed wrap-anywhere whitespace-pre-wrap text-foreground" data-testid="explain-text">{shown.text}</pre>
      </div>
    </div>}
    <DialogFooter>
      <DialogClose render={<Button variant="outline" data-testid="explain-close" />}>{answer ? "Close" : "Cancel"}</DialogClose>
      {answer && <CopyAnswer text={answer.answer} />}
      {shown && !answer && !problem && <Button onClick={submit} disabled={sending} focusableWhenDisabled data-testid="explain-send">
        {sending ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : <Send className="rtl:-scale-x-100" aria-hidden="true" />}{sending ? "Waiting for the answer…" : "Send"}
      </Button>}
    </DialogFooter>
  </>;
}

function CopyAnswer({ text }: { text: string }) {
  const [copied, setCopied] = useState<"" | "copied" | "failed">("");
  const copy = async () => {
    try { await navigator.clipboard.writeText(text); setCopied("copied"); } catch { setCopied("failed"); }
  };
  return <>
    <span role="status" className="self-center text-xs text-muted-foreground">{copied === "copied" ? "Answer copied" : copied === "failed" ? "Copy failed. Select the text and copy it with the keyboard." : ""}</span>
    <Button onClick={() => void copy()} data-testid="explain-copy">{copied === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}Copy</Button>
  </>;
}
