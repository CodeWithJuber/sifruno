import { useEffect, useRef, useState } from "react";
import type { FormEvent, ReactNode } from "react";
import { HardDrive, Upload } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress, ProgressLabel, ProgressValue } from "@/components/ui/progress";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { dateLabel } from "@/lib/api";
import { formatBytes } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { boxNotes, checkChoices, fileWords, leftOutWords, madeWords, othersWords, staysWords, ticked, toBring, unfinishedHeading, unfinishedWords, unreadableMail } from "@/lib/mail-move";
import { newerIsFile, readyBoxes, toBeCopied } from "@/lib/mail-copy";
import { allFinished, lands, moveUnderWay, stepsOf } from "@/lib/mail-finish";
import type { Choices, MailMoveLook, MovedMailbox, OldMailbox } from "@/lib/mail-move";
import { archiveElsewhere, checkArchiveFile } from "@/lib/migration-archive";
import { checkSourceHost, checkSourcePort, preferredHostKey } from "@/lib/migration-api";
import { problemBody } from "@/lib/move-page";
import { address } from "@/lib/website-email-api";
import type { WebsiteEmail } from "@/lib/website-email-api";
import { AddKeyLine, ConfirmHostKey, SSHAddressFields, StopConfirm, WHMLoginForm, focusFirst, useWHMForm } from "@/MoveParts";
import { Outcome } from "@/WebsitesPage";
import { BusyButton } from "@/websites/busy-button";
import type { Announcer } from "@/websites/state";
import { MailCopyPart } from "./MailCopyPart";
import { MailFinishPart } from "./MailFinishPart";
import { useMailArrival } from "./mail-finish-state";
import { OldForwardersPart } from "./OldForwardersPart";
import { MovedPasswordDialog, MovedSizeDialog } from "./mail-move-dialogs";
import { useMailMove } from "./mail-move-state";
import { panel, sizeOf } from "./parts";

// "Bring mailboxes from the old server", for an admin, on the Email page of
// a website that was moved here from cPanel: connect to the old server with
// its WHM login or over SSH as root, in the steps and words of the page that
// moves a website, or upload a cPanel backup file that has them, look which
// mailboxes there are, tick them, and they are made here with
// their old passwords. The domain's forwarders and its default address can
// come along too (OldForwardersPart.tsx). Then their old mail can be copied
// (MailCopyPart.tsx), and once it is here the steps follow that move the
// domain's new mail and finish (MailFinishPart.tsx). For another website it is one line that opens
// the card, since the panel keeps no more than its newest moves and a
// website may have come from cPanel in another way. While the website is
// suspended or its email is off, only an open connection is left of it, which
// whoever made it can close.

type Way = "whm" | "ssh" | "file";

const mbOf = (bytes: number) => sizeOf(bytes / (1024 * 1024));

// The mailboxes that were brought, and what is still missing. next: the steps
// that move the domain's new mail are below. ended: they are done.
function Made({ mailboxes, domain, next, ended, connected }: { mailboxes: MovedMailbox[]; domain: string; next: boolean; ended: boolean; connected: boolean }) {
  const heading = madeWords(mailboxes), open = mailboxes.filter((m) => m.state !== "ready");
  const ready = mailboxes.filter((m) => m.state === "ready");
  return <>
    {heading && <Alert variant="info" data-testid="mail-move-made">
      <AlertTitle>{heading}</AlertTitle>
      {!ended && <AlertDescription className="flex flex-col gap-2 text-foreground">
        {ready.some((m) => m.finish === "") && ready.every((m) => !m.copy) && <div><strong>{ready.length === 1 ? "Its" : "Their"} old mail is not here yet.</strong> You can copy it below.</div>}
        {!next && <div data-testid="mail-move-then">New mail still arrives on the old server for as long as the domain's MX record points there. Once the old mail is here, this card leads you through moving the new mail too.</div>}
        <div data-testid="mail-move-keep">Keep the account on the old server until the move is finished.</div>
      </AlertDescription>}
    </Alert>}
    {open.length > 0 && <Alert variant="warning" data-testid="mail-move-unfinished">
      <AlertTitle>{unfinishedHeading(open.length)}</AlertTitle>
      <AlertDescription className="text-foreground">
        <ul role="list" className="flex flex-col gap-2">{open.map((m) => <li key={m.name} data-name={m.name}><bdi translate="no" className="font-medium wrap-anywhere">{address(m.name, domain)}</bdi>: {unfinishedWords(m, connected)}</li>)}</ul>
      </AlertDescription>
    </Alert>}
  </>;
}

// What a person should know about the old server's mail before they choose.
// newer: newer mail comes with a newer backup file (newerIsFile).
function LookNotes({ look, newer }: { look: MailMoveLook; newer: boolean }) {
  const mdbox = unreadableMail(look, "mdbox"), both = unreadableMail(look, "both");
  const names = (list: string[]) => <bdi translate="no" className="wrap-anywhere">{list.join(", ")}</bdi>;
  return <>
    {look.passwords_unread && toBring(look).length > 0 && <Alert variant="warning" data-testid="mail-move-no-passwords">
      <AlertTitle>The old passwords cannot come along</AlertTitle>
      <AlertDescription className="text-foreground">{look.file ? "The backup file" : "The old server"} has no list of passwords for <bdi translate="no">{look.domain}</bdi>{!look.file && ", or did not let Sifruno read it"}. Set a new password for each mailbox you bring.</AlertDescription>
    </Alert>}
    {mdbox.length > 0 && <Alert variant="warning" data-testid="mail-move-mdbox">
      <AlertTitle>Sifruno cannot read this mail</AlertTitle>
      <AlertDescription className="text-foreground">The mail of {names(mdbox)} is in a form Sifruno cannot read (mdbox). In WHM{look.file && " there"}, open Mailbox Conversion, convert the account to maildir, {!look.file ? "then press Look again" : newer ? "make a new backup, and connect with that file" : "then connect to the old server"}. You can bring the mailboxes now and copy their mail after that.</AlertDescription>
    </Alert>}
    {both.length > 0 && <Alert variant="warning" data-testid="mail-move-both-forms">
      <AlertTitle>This mail is there in two forms</AlertTitle>
      <AlertDescription className="text-foreground">{look.file ? "The backup file" : "The old server"} has mail of {names(both)} as maildir and as mdbox, and one of the two is out of date. You can bring the mailboxes, but their old mail is not copied: read it on the old server.</AlertDescription>
    </Alert>}
  </>;
}

// The addresses that stay as they are: here already, not possible here, of
// another domain, or the account's own mailbox.
function Stays({ look }: { look: MailMoveLook }) {
  const boxes = look.mailboxes.filter((box) => staysWords(box) !== "");
  if (boxes.length + look.others.length === 0 && look.account_bytes === 0) return null;
  return <div className="flex flex-col gap-1 text-sm" data-testid="mail-move-stays">
    <p className="font-medium">What does not come along</p>
    <ul className="flex list-disc flex-col gap-1 ps-5 marker:text-muted-foreground">
      {boxes.map((box) => <li key={box.name} data-name={box.name} className="wrap-anywhere"><bdi translate="no">{address(box.name, look.domain)}</bdi> {staysWords(box)}</li>)}
      {look.others.map((other) => <li key={other.domain} data-domain={other.domain} className="wrap-anywhere">{othersWords(other)}</li>)}
      {look.account_bytes > 0 && <li data-testid="mail-move-main-account">The hosting account's own mailbox (Main Account in cPanel) holds {mbOf(look.account_bytes)}. It has no address of its own and stays on the old server.</li>}
    </ul>
  </div>;
}

function Choose({ look, choices, missing, busy, onTick, onTickAll, onSize, onPassword }: {
  look: MailMoveLook; choices: Choices; missing: string[]; busy: boolean;
  onTick: (name: string, on: boolean) => void; onTickAll: (on: boolean) => void; onSize: (box: OldMailbox) => void; onPassword: (box: OldMailbox) => void;
}) {
  const rows = toBring(look), count = ticked(look, choices).length;
  return <Table data-testid="mail-move-boxes">
    <TableHeader><TableRow>
      <TableHead scope="col" className="w-8"><Checkbox checked={count > 0 && count === rows.length} indeterminate={count > 0 && count < rows.length} disabled={busy} onCheckedChange={() => onTickAll(count < rows.length)} aria-label="Bring all of them" data-testid="mail-move-tick-all" /></TableHead>
      <TableHead scope="col">Address</TableHead>
      <TableHead scope="col" className="hidden sm:table-cell">Used there</TableHead>
      <TableHead scope="col" className="hidden sm:table-cell">Size here</TableHead>
      <TableHead scope="col" className="hidden sm:table-cell">Password</TableHead>
      <TableHead scope="col"><span className="sr-only">Change the size</span></TableHead>
    </TableRow></TableHeader>
    <TableBody>{rows.map((box) => {
      const choice = choices[box.name], full = address(box.name, look.domain);
      const password = box.password === "old" ? "Stays the same" : choice.password ? "New one set" : "Needs a new password";
      const lacks = missing.includes(box.name);
      return <TableRow key={box.name} data-testid="mail-move-box" data-name={box.name} data-state={choice.ticked ? "selected" : undefined}>
        <TableCell className="align-top"><Checkbox className="mt-0.5" checked={choice.ticked} disabled={busy} onCheckedChange={(on) => onTick(box.name, on)} aria-label={`Bring ${full}`} data-testid="mail-move-tick" /></TableCell>
        <TableCell className="align-top whitespace-normal">
          <div className="flex flex-col gap-1">
            <bdi translate="no" className="wrap-anywhere">{full}</bdi>
            <span className="text-xs text-muted-foreground sm:hidden">{mbOf(box.used_bytes)} used there, {sizeOf(choice.size_mb)} here. Password: {password.toLowerCase()}.</span>
            {boxNotes(box, choice.size_mb, look.passwords_unread).map((note) => <span key={note} className="text-xs text-muted-foreground">{note}</span>)}
            {box.password === "new" && <div><Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={busy} onClick={() => onPassword(box)} aria-describedby={lacks ? `lacks-${box.name}` : undefined} id={`moved-password-${box.name}`} data-testid="mail-move-password">{choice.password ? "Change the new password" : "Set a password"}<span className="sr-only"> for {full}</span></Button></div>}
            {lacks && <span id={`lacks-${box.name}`} className="text-sm text-destructive" data-testid="mail-move-lacks">Set a password for it, or untick it.</span>}
          </div>
        </TableCell>
        <TableCell className="hidden align-top tabular-nums sm:table-cell">{mbOf(box.used_bytes)}</TableCell>
        <TableCell className="hidden align-top tabular-nums sm:table-cell">{sizeOf(choice.size_mb)}</TableCell>
        <TableCell className="hidden align-top whitespace-normal sm:table-cell">{password}</TableCell>
        <TableCell className="text-end align-top"><Button type="button" variant="ghost" size="icon-sm" className="-my-1 pointer-coarse:size-11" disabled={busy} title="Change size" onClick={() => onSize(box)} data-testid="mail-move-size"><HardDrive aria-hidden="true" /><span className="sr-only">Change the size of {full} here</span></Button></TableCell>
      </TableRow>;
    })}</TableBody>
  </Table>;
}

const Waiting = ({ children }: { children: ReactNode }) =>
  <p role="status" className="flex items-center gap-2 text-sm" data-testid="mail-move-waiting"><progress className="wizard-spinner" aria-hidden="true" />{children}</p>;

// onBring: mailboxes are being made from now on, so what the page said last is
// over.
export function MailMoveCard({ email, replace, reload, announcer, onAllowance, onBring, onUnderWay }: { email: WebsiteEmail; replace: (next: WebsiteEmail) => void; reload: () => void; announcer: Announcer; onAllowance?: () => void; onBring: () => void; onUnderWay: () => void }) {
  const move = useMailMove({ email, replace, reload, announcer, onBring });
  const { record, made, usable, source, look, choices, busy, failure, progress, stage } = move;
  // What the person typed; the old server's name is filled in when it is
  // known, until they change it.
  const [typed, setTyped] = useState<string>();
  const [port, setPort] = useState("22");
  // Who has only a backup file comes back with a newer one.
  const [chosen, setWay] = useState<Way>();
  const way = chosen ?? (record.data && newerIsFile(record.data) ? "file" : "whm");
  const [file, setFile] = useState<File>();
  const [touched, setTouched] = useState(false);
  const [checked, setChecked] = useState(false);
  const [open, setOpen] = useState<{ kind: "size" | "password"; box: OldMailbox }>();
  const heading = useRef<HTMLHeadingElement>(null);
  const steps = usable ? stepsOf(record.data) : undefined;
  const arriving = useMailArrival(email, steps !== undefined, announcer);
  const known = source?.host ?? record.data?.source_host ?? "", host = typed ?? known;
  const whm = useWHMForm(known && `${known}:2087`);
  const hostProblem = checkSourceHost(host), portProblem = checkSourcePort(port);

  // Leaving the page stops the upload, so it asks first.
  useLeaveGuard(move.upload !== undefined, "The backup file is still uploading. Leaving stops the upload, and you would upload the file again.");

  // A new step takes focus to the card's heading, except the first one shown,
  // and except from another part of the page: a connection also ends by
  // itself, while a person is at something else.
  const last = useRef(stage), { empty, setTouched: setWHMTouched, setShown } = whm;
  useEffect(() => {
    if (last.current === stage) return;
    last.current = stage;
    setTouched(false); setChecked(false);
    // A login that was typed goes with its form, and so does a file that is here.
    setFile(undefined);
    empty(); setWHMTouched(false); setShown(false);
    // "Try again" on an opening that failed keeps the focus: it is still there.
    if (busy === "open" && failure?.step === "open") return;
    const at = document.activeElement;
    if (!at || at === document.body || heading.current?.closest("section")?.contains(at)) heading.current?.focus();
  }, [stage]);

  // Said once, by what the page read first: the card does not move about
  // while someone is using it.
  const told = useRef(false);
  useEffect(() => {
    if (told.current || !record.data) return;
    told.current = true;
    if (moveUnderWay(record.data)) onUnderWay();
  }, [record.data, onUnderWay]);

  const offered = record.data?.offered || record.problem !== undefined;
  // What a connection left to say: that it is open, or how closing it went.
  const connection = Boolean(source || failure || move.notice);
  if (email.hosted ? !record.data && !record.problem && !connection : !connection) return null;
  if (email.hosted && !offered && stage === "closed" && (usable || !connection)) return <div>
    <Button type="button" variant="link" className="px-0 pointer-coarse:min-h-11" onClick={() => void move.ask()} data-testid="mail-move-ask">Bring mailboxes from a cPanel server</Button>
    {move.notice && <Outcome text={move.notice} testId="mail-move-notice" />}
  </div>;

  const connect = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (hostProblem || portProblem) { focusFirst(Boolean(hostProblem) && "mail-move-host", Boolean(portProblem) && "mail-move-port"); return; }
    void move.connect(host, Number(port));
  };
  const fileProblem = checkArchiveFile(file, archiveElsewhere.mail);
  const sendFile = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (fileProblem || !file) { focusFirst("mail-move-file"); return; }
    void move.sendFile(file);
  };
  const check = look && checkChoices(email, look, choices, sizeOf);
  const count = look ? ticked(look, choices).length : 0;
  const bring = async () => {
    setChecked(true);
    if (!check || check.problem) return;
    if (check.no_password.length > 0) { focusFirst(`moved-password-${check.no_password[0]}`); return; }
    setChecked(false);
    if (await move.bring()) heading.current?.focus();
  };
  // The button that goes on from a failure, by what the server said. A form
  // with a problem has its own.
  const goOn = (): { onRetry?: () => Promise<void>; retryLabel?: string } => {
    const again = (step: () => Promise<unknown>) => ({ onRetry: () => move.again(step) });
    if (!failure || failure.problem.code === "stopped" || failure.problem.code === "signed_out" || !usable && failure.step !== "disconnect" && failure.step !== "open") return {};
    if (failure.step === "open") return failure.problem.status === 404 ? {} : again(move.ask);
    if (!source) return {};
    if (failure.problem.code === "changed") return { ...again(move.lookAgain), retryLabel: "Look again" };
    switch (failure.step) {
      case "look": return again(move.lookAgain);
      case "confirm": return again(move.confirm);
      case "bring": return again(bring);
      case "disconnect": return again(move.disconnect);
    }
    return {};
  };
  // Finish has its problem in its own dialog.
  const problem = failure && failure.step !== "finish" && <ProblemAlert problem={{ ...failure.problem, why: problemBody(failure.problem.what, failure.problem.why) }} testId="mail-move-problem" {...goOn()} />;
  // A connection that could not be opened again is said above the step: the
  // form gives way while it is tried once more, and its button may not.
  const unopened = failure?.step === "open" && problem, inStep = !unopened && problem;
  const unpacked = source?.via === "mail_file";
  const disconnect = source && <StopConfirm label="Disconnect" title={unpacked ? "Delete what was unpacked of the backup file?" : "Disconnect from the old server?"} busy={Boolean(busy)} onStop={() => void move.disconnect()} testId="mail-move-disconnect"
    what={`${unpacked ? "This server deletes the mail and the scrambled old passwords that it took out of the backup file." : `Sifruno's key is deleted, here and on ${source.host}.`} The mailboxes and the mail that are here stay. ${move.copying.on ? "The copy that is on then waits until someone connects again." : unpacked ? "To bring or copy more later, upload a backup file again." : "To bring or copy more later, connect again."}`} />;
  // The same ways as for a website, and a backup file.
  const switchWay = (to: Way) => { setWay(to); setTouched(false); whm.setTouched(false); whm.empty(); move.switchWay(); };
  const label = busy === "connect" ? "Connecting…" : failure?.step === "connect" ? "Try again" : "Connect", again = failure?.step === "sign_in";
  const buttons = <>
    {way !== "whm" && <Button type="button" variant="ghost" disabled={Boolean(busy)} onClick={() => switchWay("whm")} data-testid="move-use-whm">Use the WHM login instead</Button>}
    {way !== "ssh" && <Button type="button" variant="ghost" disabled={Boolean(busy)} onClick={() => switchWay("ssh")} data-testid="move-use-ssh">{way === "whm" ? "No WHM login? Use SSH" : "Use SSH instead"}</Button>}
    {way !== "file" && <Button type="button" variant="ghost" disabled={Boolean(busy)} onClick={() => switchWay("file")} data-testid="mail-move-use-file">No login at all? Use a backup file</Button>}
    <Button type="button" variant="ghost" disabled={Boolean(busy)} onClick={move.dismiss} data-testid="mail-move-back">Cancel</Button>
  </>;
  const sent = move.upload, percent = sent && sent.total > 0 ? Math.min(100, Math.floor(sent.sent / sent.total * 100)) : 0;
  const fileForm = <form noValidate onSubmit={sendFile} className="flex flex-col gap-6" data-testid="mail-move-file-form">
    <Field data-invalid={touched && Boolean(fileProblem)}>
      <FieldLabel htmlFor="mail-move-file">Backup file (.tar.gz)</FieldLabel>
      <FieldDescription id="mail-move-file-help">cpmove-USER.tar.gz or backup-..._USER.tar.gz, up to 32 GB</FieldDescription>
      <Input id="mail-move-file" type="file" accept=".tar.gz,.tgz,.tar,application/gzip,application/x-tar" disabled={Boolean(busy)} onChange={(e) => { setFile(e.target.files?.[0]); move.switchWay(); }}
        aria-invalid={touched && Boolean(fileProblem)} aria-describedby={touched && fileProblem ? "mail-move-file-help mail-move-file-error" : "mail-move-file-help"} data-testid="mail-move-file" />
      {touched && fileProblem && <FieldError id="mail-move-file-error">{fileProblem}</FieldError>}
    </Field>
    {sent && <div className="flex flex-col gap-2" data-testid="mail-move-upload">
      <Progress value={percent}><ProgressLabel>Uploading the backup file</ProgressLabel><ProgressValue /></Progress>
      <p className="text-sm tabular-nums">{sent.sent < sent.total ? `${formatBytes(sent.sent)} of ${formatBytes(sent.total)} sent. Keep this page open.` : "All of it is sent. The server reads the rest of it. Keep this page open."}</p>
    </div>}
    {inStep}
    <div className="flex flex-wrap gap-2">
      <Button type="submit" disabled={Boolean(busy)} data-testid="mail-move-send"><Upload aria-hidden="true" data-icon="inline-start" />{sent ? "Uploading…" : "Upload"}</Button>
      {/* Once all is sent the server may be at its end with it, and a stop would come too late. */}
      {!sent ? buttons : sent.sent < sent.total && <Button type="button" variant="outline" onClick={move.stopUpload} data-testid="mail-move-stop-upload">Stop the upload</Button>}
    </div>
  </form>;
  const connectForm = way === "file" ? fileForm : way === "whm"
    ? <WHMLoginForm form={whm} certificate={move.certificate} busy={Boolean(busy)} label={label} problem={inStep} onConnect={(login) => void move.connectWHM(login, whm.secret, whm.empty)} onDismiss={move.dismissCertificate}>{buttons}</WHMLoginForm>
    : <form noValidate onSubmit={connect} className="flex flex-col gap-6" data-testid="mail-move-connect-form">
      <SSHAddressFields id="mail-move" host={host} port={port} onHost={setTyped} onPort={setPort} touched={touched} />
      {inStep}
      <div className="flex flex-wrap gap-2">
        <BusyButton type="submit" busy={busy === "connect"} busyLabel="Connecting…" data-testid="move-connect">{label}</BusyButton>
        {buttons}
      </div>
    </form>;
  const ready = record.data !== undefined && readyBoxes(record.data).length > 0;
  const hostKey = source && preferredHostKey(source.host_keys);
  const rows = look ? toBring(look) : [];
  // Old mail is still to come, and it waits for a connection.
  const job = record.data?.copy, toCopy = job !== undefined || record.data !== undefined && readyBoxes(record.data).some(toBeCopied);
  const toConnect = job ? job.waiting === "connection" : toCopy || arriving.known !== undefined && steps !== undefined && steps.here.length > 0 && lands(arriving.known) === "here";
  // Which mail is new only a connection can tell.
  const needed = steps !== undefined && steps.here.length + steps.rest.length > 0;

  return <section id="email-bring" aria-labelledby="email-bring-heading" className={panel} data-testid="mail-move" data-stage={stage}>
    <h2 id="email-bring-heading" ref={heading} tabIndex={-1} className="outline-none">Bring mailboxes from the old server</h2>
    {email.hosted && record.problem && <ProblemAlert problem={record.problem} onRetry={record.retry} testId="mail-move-record-problem" />}
    <Made mailboxes={made} domain={email.domain} connected={stage === "choose"} next={steps !== undefined} ended={record.data !== undefined && allFinished(record.data)} />
    {email.hosted && record.data && <MailCopyPart move={record.data} look={look} usable={usable} copying={move.copying} />}
    {record.data && steps && <MailFinishPart email={email} move={record.data} look={move.lastLook} boxes={steps} arriving={arriving} copying={move.copying} unpacked={source && unpacked}
      busy={Boolean(busy || move.copying.busy)} finishing={busy === "finish"} problem={failure?.step === "finish" ? failure.problem : undefined} onDismiss={move.dismissFinish}
      onFinish={({ names, disconnect }) => move.finish(names, disconnect, arriving.known).then((ok) => { if (ok) window.requestAnimationFrame(() => heading.current?.focus()); return ok; })} />}
    {move.notice && <Outcome text={move.notice} testId="mail-move-notice" />}

    {!usable && <>
      {email.live ? source && <p className="text-sm" data-testid="mail-move-off">Email is off, so no mailbox can be made here. Turn email on to go on, or press Disconnect if you are done.</p>
        : <p className="text-sm" data-testid="mail-move-suspended">This website is suspended or not set up yet, so no mailbox can be made here. Resume it first.</p>}
      {problem}
      {source && <div>{disconnect}</div>}
    </>}

    {usable && (stage === "connect" || stage === "closed" && record.data) && unopened}

    {record.data && usable && stage === "closed" && <>
      {made.length === 0 && <p className="text-sm wrap-anywhere" data-testid="mail-move-lead">Make the mailboxes of <bdi translate="no">{email.domain}</bdi> on {record.data.source_host ? <bdi translate="no">{record.data.source_host}</bdi> : "the old server"} here, with the same passwords. Nothing is deleted there. Their old mail can be copied after that.</p>}
      {inStep}
      {busy === "open" ? <Waiting>Opening the connection to the old server…</Waiting>
        : <div><Button type="button" variant={made.length > 0 && toConnect ? "default" : "outline"} onClick={() => void move.ask()} data-testid="mail-move-open">{made.length > 0 ? "Connect again" : "Connect"}</Button></div>}
    </>}

    {usable && stage === "connect" && (busy === "open" ? <Waiting>Opening the connection to the old server…</Waiting> : <>
      <p className="text-sm" data-testid="mail-move-connect-lead">{way === "file" ? "For when nobody can sign in to the old server as root. Upload a full account backup: in cPanel, open Files, then Backup, or ask your old host for one." : way === "whm" ? "Sign in with the old server's WHM login. Sifruno puts its own key there, and deletes it when you disconnect." : "Connect to the old server over SSH. Next you run one line there as root."}</p>
      {way === "file" && <Disclosure label="What is kept of the file">
        <p>Only the mail, the passwords and the forwarders of <bdi translate="no">{email.domain}</bdi>, for 24 hours at most. The file itself is not kept.</p>
      </Disclosure>}
      {connectForm}
    </>)}

    {usable && stage === "sign_in" && source && <>
      {!again && problem}
      <p className="text-sm wrap-anywhere" data-testid="mail-move-signed-out">Sign in to WHM again to look at <bdi translate="no">{source.host}</bdi> or to bring more mailboxes.{ready && ` Mail can be copied without that until ${dateLabel(source.expires_at)}.`} No WHM login any more? Press Disconnect, then connect over SSH or with a backup file.</p>
      <WHMLoginForm form={whm} server={source.host} certificate={move.certificate} busy={Boolean(busy)} label={busy === "sign_in" ? "Signing in…" : again ? "Try again" : "Sign in"} problem={again && problem} onConnect={(login) => void move.signIn(login, whm.secret, whm.empty)} onDismiss={move.dismissCertificate}>{disconnect}</WHMLoginForm>
    </>}

    {usable && stage === "confirm" && source?.via === "whm" && hostKey && <>
      <p className="text-sm wrap-anywhere" data-testid="mail-move-host-key">Confirm the SSH key of <bdi translate="no">{source.host}</bdi>, read just now from SSH port {source.port}. Every copy step checks it.</p>
      <ConfirmHostKey hostKey={hostKey} expires={source.expires_at} busy={Boolean(busy)} disabled={!move.fingerprint} problem={problem} stop={disconnect} onConfirm={() => void move.confirm()} />
    </>}

    {usable && stage === "confirm" && unpacked && (problem ? <>{problem}<div>{disconnect}</div></> : <Waiting>Looking at the mailboxes in the backup file.</Waiting>)}

    {usable && stage === "confirm" && source && source.via !== "whm" && !unpacked && <AddKeyLine source={source} fingerprint={move.fingerprint} onFingerprint={move.setFingerprint} busy={Boolean(busy)} none="Press Disconnect." problem={problem} stop={disconnect} onConfirm={() => void move.confirm()} />}

    {usable && stage === "looking" && <Waiting>{unpacked ? "Looking at the mailboxes in the backup file." : "Looking at the old server's mailboxes. This can take a minute."}</Waiting>}

    {usable && stage === "choose" && source && look && <>
      {look.file ? <div className="flex flex-col gap-1 text-sm wrap-anywhere" data-testid="mail-move-connected">
        <p>This is the backup file of the hosting account <bdi translate="no">{look.source_user}</bdi>. {fileWords(look.file, look.mailboxes)}</p>
        {look.file.left_out > 0 && <p data-testid="mail-move-left-out">{leftOutWords(look.file.left_out)}</p>}
        <p className="text-muted-foreground">What was taken out of the file is kept until {dateLabel(source.expires_at)}, or until you press Disconnect.</p>
      </div> : <p className="text-sm text-muted-foreground wrap-anywhere" data-testid="mail-move-connected">Connected to <bdi translate="no">{source.host}</bdi> (hosting account <bdi translate="no">{look.source_user}</bdi>), until {dateLabel(source.expires_at)}.</p>}
      <LookNotes look={look} newer={!record.data || newerIsFile(record.data, unpacked)} />
      {rows.length > 0 && <>
        <Choose look={look} choices={choices} missing={checked && check ? check.no_password : []} busy={Boolean(busy)}
          onTick={(name, on) => move.choose(name, { ticked: on })} onTickAll={move.chooseAll} onSize={(box) => setOpen({ kind: "size", box })} onPassword={(box) => setOpen({ kind: "password", box })} />
        <p className="text-sm" data-testid="mail-move-from-now">After that, mail from websites on this server to these addresses arrives here. Mail from elsewhere arrives once the domain's MX record names this server.</p>
      </>}
      {rows.length === 0 && <p className="text-sm" data-testid="mail-move-none">{look.mailboxes.length === 0 ? <>{look.file ? "The backup file" : "The old server"} has no mailboxes of <bdi translate="no">{look.domain}</bdi>.</> : "No mailbox is left to bring."} {move.forwards.chosen.length > 0 && "What can come along besides is below. "}{toCopy || needed ? `The connection is still needed to copy mail.${steps ? " Finish can close it." : ""}` : move.forwards.chosen.length === 0 && (look.file ? "Press Disconnect to delete what was unpacked of the file." : "Press Disconnect to remove Sifruno's key from the old server.")}</p>}
      <Stays look={look} />
      {check?.problem && (checked || check.allowance) && rows.length > 0 && <div role="alert" className="flex flex-wrap items-center gap-3 text-sm text-destructive" data-testid="mail-move-does-not-fit">{check.problem}
        {check.allowance && onAllowance && <Button type="button" variant="outline" size="sm" disabled={Boolean(busy)} onClick={onAllowance} data-testid="mail-move-allowance">Change allowance</Button>}</div>}
      {problem}
      {busy === "look" && <Waiting>Looking again.{!look.file && " This can take a minute."}</Waiting>}
      {progress && <div className="flex flex-col gap-2" data-testid="mail-move-progress">
        <p role="status" className="text-sm">Making mailboxes: {progress.done} of {progress.total} are here. Keep this page open.</p>
        <Progress value={progress.done} max={progress.total} aria-label="Mailboxes made" />
      </div>}
      <div className="flex flex-wrap gap-2">
        {rows.length > 0 && <BusyButton type="button" busy={busy === "bring"} busyLabel="Making them…" disabled={Boolean(busy)} onClick={() => void bring()} data-testid="mail-move-bring">{count === 0 ? "Bring mailboxes" : count === 1 ? "Bring 1 mailbox" : `Bring ${count} mailboxes`}</BusyButton>}
        <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={() => void move.lookAgain()} data-testid="mail-move-look">Look again</Button>
        {disconnect}
      </div>
      <OldForwardersPart email={email} look={look} forwards={move.forwards} busy={Boolean(busy)} making={busy === "forward"} first={rows.length === 0} />
    </>}

    {open?.kind === "size" && choices[open.box.name] && <MovedSizeDialog box={open.box} domain={email.domain} choice={choices[open.box.name]} onClose={() => setOpen(undefined)}
      onSave={(size_mb) => { move.choose(open.box.name, { size_mb }); setOpen(undefined); }} />}
    {open?.kind === "password" && choices[open.box.name] && <MovedPasswordDialog box={open.box} domain={email.domain} choice={choices[open.box.name]} onClose={() => setOpen(undefined)}
      onSave={(password) => { move.choose(open.box.name, { password, ticked: true }); setOpen(undefined); }} />}
  </section>;
}
