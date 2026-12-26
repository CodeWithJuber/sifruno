import { useState } from "react";
import type { ReactNode } from "react";
import { Check } from "lucide-react";
import { CopyValue } from "@/components/dns-help";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { formatDateTime } from "@/lib/format";
import { toCopyAgain } from "@/lib/mail-copy";
import { arrivalTechnical, arrivalWords, cameAt, dayWords, finishArrival, finishBoxes, finishEnds, hereWords, lands, lookedUpLongAgo, mxFix, mxFixWords, mxToCopy, notAllNew, notFollowed, nothingLeft, refusedWords, ttlWords } from "@/lib/mail-finish";
import type { Boxes } from "@/lib/mail-finish";
import type { MailMove, MailMoveLook } from "@/lib/mail-move";
import { notHere } from "@/lib/old-forwards";
import type { NotHere } from "@/lib/old-forwards";
import { address } from "@/lib/website-email-api";
import type { WebsiteEmail } from "@/lib/website-email-api";
import { BusyButton } from "@/websites/busy-button";
import { Shell } from "./dialogs";
import type { MailCopying } from "./mail-copy-state";
import type { MailArriving } from "./mail-finish-state";

// "Move the domain's new mail here": the steps once the old mail is here. New
// mail is pointed to this server, what came to the old one until then is
// copied, and the move is finished. A step gets a tick only for what was
// looked up: Email Routing on the old server cannot be seen from here, and
// whether everything new was copied nobody can tell.

function Step({ n, title, done = false, testId, children }: { n: number; title: string; done?: boolean; testId: string; children: ReactNode }) {
  return <li className="flex gap-3" data-testid={testId} data-done={String(done)}>
    <span aria-hidden="true" className={`flex size-6 shrink-0 items-center justify-center rounded-full border text-xs font-medium tabular-nums ${done ? "border-primary bg-primary text-primary-foreground" : "border-border text-foreground"}`}>
      {done ? <Check className="size-4" /> : n}
    </span>
    <div className="flex min-w-0 grow flex-col gap-2 text-sm">
      <h4 className="font-medium">{title}{done && <span className="sr-only"> (done)</span>}</h4>
      {children}
    </div>
  </li>;
}

const Next = ({ children }: { children: ReactNode }) => <p className="text-foreground wrap-anywhere"><span className="font-medium">Next step:</span> {children}</p>;

// What changes for whom, as sentences or, when it is much, as a list. A
// paragraph names its colour: the dialog and the step make theirs grey.
function NotHereText({ of: { first, lead, list, rest }, testId }: { of: NotHere; testId: string }) {
  if (!first && !lead && !rest) return null;
  if (list.length === 0) return <p className="text-foreground wrap-anywhere" data-testid={testId}>{[first, rest].filter(Boolean).join(" ")}</p>;
  return <div className="flex flex-col gap-1 text-foreground wrap-anywhere" data-testid={testId}>
    {first && <p className="text-foreground">{first}</p>}
    <p className="text-foreground">{lead}</p>
    <ul className="flex list-disc flex-col gap-1 ps-5">{list.map((line) => <li key={line}>{line}</li>)}</ul>
    {rest && <p className="text-foreground">{rest}</p>}
  </div>;
}

// Goes to the button that writes the records, further down the page.
function toRecords() {
  const target = document.getElementById("email-write-records") ?? document.getElementById("email-records-heading");
  target?.scrollIntoView({ block: "center" });
  target?.focus({ preventScroll: true });
}

function PointHere({ n, email, look: seen, arriving }: { n: number; email: WebsiteEmail; look?: MailMoveLook; arriving: MailArriving }) {
  const { arrival, at, known, problem, looking, look } = arriving;
  const found = arrival && arrivalWords(arrival, email.domain), technical = arrival ? arrivalTechnical(arrival) : "", fix = arrival ? mxFix(email, arrival) : "", record = mxToCopy(email);
  // Without a look the general sentence says all that is known.
  const forwarders = seen && notHere(seen, email, known !== undefined && found?.where === "here");
  return <Step n={n} title="Point the domain's mail to this server" done={known !== undefined && found?.where === "here"} testId="mail-step-mx">
    {(looking || !arrival && !problem) && <LookingUp />}
    {found && at && <p className="text-foreground wrap-anywhere" data-testid="mail-arrival" data-where={known ? found.where : "unknown"}>
      {known ? <>{found.words} <span className="text-muted-foreground">Looked up at {formatDateTime(at, "auto")}.</span></>
        : <>{!looking && "Where new mail arrives now is not known. "}The last answer, of {formatDateTime(at, "auto")}, was: {found.words}</>}
    </p>}
    {found?.next && <Next>{found.next}</Next>}
    {(problem || found?.where !== "here") && <p className="text-foreground wrap-anywhere" data-testid="mail-refused">{refusedWords(email, seen)}</p>}
    {forwarders && <NotHereText of={forwarders} testId="mail-forwarders-missing" />}
    {fix && <div className="flex flex-col gap-2" data-testid="mail-mx-fix" data-fix={fix}>
      {fix !== "waits" && found?.where !== "here" && <p data-testid="mail-ttl">{ttlWords}</p>}
      <p className="text-foreground">{mxFixWords[fix]}</p>
      {fix === "copy" && record && <dl className="grid min-w-0 gap-x-4 gap-y-2 sm:grid-cols-[max-content_minmax(0,1fr)]">
        <dt className="text-muted-foreground">Name</dt><dd className="min-w-0"><CopyValue value={record.host} label="name of the MX record" testId="mail-mx-host" /></dd>
        <dt className="text-muted-foreground">Value (priority and server)</dt><dd className="min-w-0"><CopyValue value={record.value} label="value of the MX record" testId="mail-mx-value" /></dd>
      </dl>}
    </div>}
    {technical && <details>
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">Technical details</summary>
      <div translate="no" className="mt-2 rounded-lg border border-border p-3 font-mono text-xs wrap-anywhere whitespace-pre-wrap">{technical}</div>
    </details>}
    {problem && <ProblemAlert problem={problem} testId="mail-arrival-problem" />}
    {(arrival || problem) && <div className="flex flex-wrap gap-2">
      {(fix === "write" || fix === "blocked") && <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={toRecords} data-testid="mail-to-records">Go to the DNS records</Button>}
      <BusyButton type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" busy={looking} busyLabel="Looking…" onClick={() => void look(true)} data-testid="mail-look-again">Look again</BusyButton>
    </div>}
  </Step>;
}

const LookingUp = () => <p role="status" className="flex items-center gap-2"><progress className="wizard-spinner" aria-hidden="true" />Looking up where new mail arrives…</p>;

export interface FinishChoice { names: string[]; disconnect: boolean }

function FinishDialog({ email, move, look, arriving, copyOn, connected, file, busy, problem, onClose, onFinish }: {
  email: WebsiteEmail; move: MailMove; look?: MailMoveLook; arriving: MailArriving; copyOn: boolean; connected: boolean; file: boolean; busy: boolean; problem?: Problem; onClose: () => void; onFinish: (choice: FinishChoice) => void;
}) {
  const [own, setOwn] = useState<Record<string, boolean>>({});
  const [close, setClose] = useState<boolean>();
  const boxes = finishBoxes(move), chosen = boxes.filter((box) => own[box.name] ?? (box.ticked || boxes.length === 1));
  const names = chosen.map((box) => box.name), disconnect = connected && (close ?? nothingLeft(move, names));
  const { known, at, looking } = arriving, mail = finishArrival(known, email.domain), loses = mail.alarm && !looking || chosen.some((box) => box.loses);
  const again = copyOn || toCopyAgain(move).length > 0, lookedUp = known && at ? ` Looked up at ${formatDateTime(at, "auto")}.` : "";
  const forwarders = notHere(look, email, known !== undefined && lands(known) === "here");
  return <Shell title="Finish the move?" description={finishEnds} busy={busy} problem={problem} onClose={onClose} onSubmit={() => onFinish({ names, disconnect })}
    confirm={loses ? "Finish anyway" : "Finish"} busyLabel="Finishing…" cancel="Not yet" danger={loses} disabled={names.length === 0 || looking} testId="mail-finish-dialog">
    <ul role="list" className="flex max-h-72 flex-col divide-y divide-border overflow-y-auto rounded-lg border border-border" data-testid="mail-finish-boxes">{boxes.map((box, i) => {
      const id = `mail-finish-${i}`, full = <bdi translate="no" className="font-medium wrap-anywhere">{address(box.name, email.domain)}</bdi>;
      return <li key={box.name} className="flex items-start gap-3 p-3" data-testid="mail-finish-box" data-name={box.name} data-loses={String(box.loses)}>
        {boxes.length > 1 && <Checkbox id={id} className="mt-0.5" checked={names.includes(box.name)} disabled={busy} onCheckedChange={(to) => setOwn((all) => ({ ...all, [box.name]: to }))} aria-describedby={`${id}-words`} data-testid="mail-finish-tick" />}
        <div className="flex min-w-0 flex-col gap-1">
          {boxes.length > 1 ? <label htmlFor={id}>{full}</label> : full}
          <p id={`${id}-words`} className={box.loses ? "text-foreground wrap-anywhere" : "wrap-anywhere"}>{box.words}</p>
        </div>
      </li>;
    })}</ul>
    {names.length === 0 && <p role="alert" className="text-destructive">Tick at least one mailbox.</p>}
    {copyOn && <p data-testid="mail-finish-stops">Old mail is being copied now. That is stopped first.</p>}
    {looking ? <LookingUp />
      : mail.alarm ? <Alert variant="warning" data-testid="mail-finish-arrival"><AlertDescription className="text-foreground wrap-anywhere">{mail.words}{lookedUp}</AlertDescription></Alert>
      : <p className="wrap-anywhere" data-testid="mail-finish-arrival">{mail.words}{lookedUp}</p>}
    {arriving.problem && <div><BusyButton type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" busy={looking} busyLabel="Looking…" disabled={busy} onClick={() => void arriving.look(true)} data-testid="mail-finish-look">Look again</BusyButton></div>}
    <NotHereText of={forwarders} testId="mail-finish-forwarders" />
    <p className="text-foreground" data-testid="mail-finish-day">{dayWords(again, file)}</p>
    {connected && <label className="flex items-start gap-3"><Checkbox className="mt-0.5" checked={disconnect} disabled={busy} onCheckedChange={setClose} data-testid="mail-finish-disconnect" />
      <span>{file ? "Also delete what this server unpacked of the backup file, with the scrambled old passwords in it." : "Also close the connection to the old server. Sifruno's key is then taken away there."}</span></label>}
  </Shell>;
}

// look: the last one through the old server's mailboxes and forwarders, if
// there was one.
// connected: a connection to the old server is open, that Finish can close.
// copying.connection is one that mail can come over. file: that is what was
// unpacked of a backup file, or the last copies were from one.
export function MailFinishPart({ email, move, look, boxes, arriving, copying, connected, file, busy, finishing, problem, onFinish, onDismiss }: {
  email: WebsiteEmail; move: MailMove; look?: MailMoveLook; boxes: Boxes; arriving: MailArriving; copying: MailCopying; connected: boolean; file: boolean; busy: boolean; finishing: boolean; problem?: Problem;
  onFinish: (choice: FinishChoice) => Promise<boolean>; onDismiss: () => void;
}) {
  const [asking, setAsking] = useState(false);
  const { here, rest, stuck, begun } = boxes, old = hereWords(boxes, move.domain), names = toCopyAgain(move), came = cameAt(move), cut = notAllNew(move);
  const ask = () => {
    onDismiss(); setAsking(true);
    // What the dialog says of new mail is not to be an old answer.
    if (!arriving.looking && (!arriving.known || lookedUpLongAgo(arriving.at))) void arriving.look();
  };
  const copyNew = () => void copying.copy(names).then((ok) => window.requestAnimationFrame(() => {
    if (ok) document.getElementById("email-copy-heading")?.focus();
    else document.querySelector('[data-testid="mail-copy-problem"]')?.scrollIntoView({ block: "center" });
  }));
  const going = here.length + rest.length + stuck.length > 0;
  const finish = <>
    {going && <>
      <p className="text-foreground" data-testid="mail-step-day">{dayWords(copying.on || names.length > 0, file)}</p>
      <p>Finishing removes Sifruno's keys for copying. Mail that is still on the old server after that can no longer be copied.</p>
    </>}
    {begun.length > 0 && <Alert variant="warning" data-testid="mail-finish-begun"><AlertDescription className="text-foreground">Finishing the move did not get to the end for {begun.length === 1 ? <bdi translate="no" className="wrap-anywhere">{address(begun[0].name, move.domain)}</bdi> : `${begun.length} mailboxes`}. Press Finish again.</AlertDescription></Alert>}
    <div><BusyButton type="button" variant={begun.length > 0 ? "default" : "outline"} busy={finishing} busyLabel="Finishing…" disabled={busy} onClick={ask} data-testid="mail-finish">Finish</BusyButton></div>
  </>;

  return <section aria-labelledby="email-switch-heading" className="flex flex-col gap-4 border-y border-border py-4" data-testid="mail-switch">
    <h3 id="email-switch-heading" className="font-medium">{going ? "Move the domain's new mail here" : "Finish the move"}</h3>
    {!going ? <div className="flex flex-col gap-2 text-sm">{finish}</div> : <ol role="list" className="flex flex-col gap-5">
      <Step n={1} title="Copy the old mail" done={old.done} testId="mail-step-old"><p className="text-foreground wrap-anywhere" data-testid="mail-old-words">{old.words}</p></Step>
      <PointHere n={2} email={email} look={look} arriving={arriving} />
      <Step n={3} title="Change Email Routing on the old server" testId="mail-step-routing">
        <p>Once new mail arrives here, open cPanel there, then Email Routing, and set <bdi translate="no" className="wrap-anywhere">{move.domain}</bdi> to Remote Mail Exchanger. Otherwise the websites on the old server go on delivering its mail there. Sifruno cannot see whether this was done.</p>
      </Step>
      <Step n={4} title="Copy new mail" testId="mail-step-new">
        {file ? <p data-testid="mail-new-file">Once new mail arrives here, make a new backup in cPanel on the old server. {connected ? "Press Disconnect further down, connect with that file" : "Connect with that file further down"}, and copy again. Only what is not here yet is added. Do it once more after a day, before you finish.</p>
          : <p>Once new mail arrives here, copy what came to the old server until then. Do it once more after a day, before you finish.</p>}
        {came && !copying.on && <p className="text-foreground" data-testid="mail-came">{came}</p>}
        {cut && !copying.on && <p className="text-foreground wrap-anywhere" data-testid="mail-new-cut">{cut}</p>}
        {copying.on ? <p data-testid="mail-new-on">Mail is being copied, or waits to be. The list above says how far it is.</p>
          : names.length === 0 ? <p data-testid="mail-new-none">No more mail can be copied. The list above says why.</p>
          : copying.connection ? <div><BusyButton type="button" variant={arriving.known && lands(arriving.known) === "here" ? "default" : "outline"} busy={copying.busy === "copy"} busyLabel="Starting…" disabled={busy} onClick={copyNew} data-testid="mail-copy-new">Copy new mail</BusyButton></div>
          : <p data-testid="mail-new-connect">{file ? "Connect with the new backup file first, or to the old server, further down." : "Connect to the old server first, further down."} The button is here once it is connected.</p>}
        <p className="text-muted-foreground" data-testid="mail-not-followed">{notFollowed}</p>
      </Step>
      <Step n={5} title="Finish" testId="mail-step-finish">{finish}</Step>
    </ol>}
    {asking && <FinishDialog email={email} move={move} look={look} arriving={arriving} copyOn={copying.on} connected={connected} file={file} busy={finishing} problem={problem} onClose={() => { setAsking(false); onDismiss(); }}
      onFinish={(choice) => void onFinish(choice).then((ok) => { if (ok) setAsking(false); })} />}
  </section>;
}
