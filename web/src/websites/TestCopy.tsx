import { useId, useRef, useState } from "react";
import type { FormEvent, ReactNode, RefObject } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { SectionHeader } from "@/components/section-header";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { allowanceLine, hasRoom, makerProblem } from "@/lib/reseller-websites";
import { copyHas, copyOfWords, goesLive, hasCopiesWords, heldOnCopy, notCopied, stillGoesOut, suggestedCopyDomain } from "@/lib/test-copy";
import { checkDomain, copyButton, createTestCopy, refusedField } from "@/lib/wordpress-api";
import type { WebsiteDetail } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { BusyButton } from "@/websites/busy-button";
import { useAllowance } from "@/websites/MakeWebsites";
import { CopyRow, PutLiveButton, PutLiveDialog, PutLiveStatus, usePutLiveRight } from "@/websites/PutLive";
import type { PutLiveState } from "@/websites/PutLive";
import type { Named } from "@/lib/put-live";
import { problemFrom, useHostName } from "@/websites/state";

// A test copy of a WordPress website (lib/test-copy.ts): what two websites are
// to each other, said at the top of both, and the Overview's "Test copy",
// where one is made. The job that makes it has New website's own page.

const link = "text-primary underline-offset-4 hover:underline pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center";

function SiteName({ id, domain, testId }: { id: string; domain: string; testId: string }) {
  return <Link to="/websites/sites/$accountId" params={{ accountId: id }} className={`${link} wrap-anywhere`} data-testid={testId}><bdi translate="no">{domain}</bdi></Link>;
}

// The lines under the website's name.
export function CopyLines({ site }: { site: WebsiteDetail }) {
  const of = site.copy_of, copies = site.copies ?? [];
  if (!of && copies.length === 0) return null;
  const words = of && copyOfWords(of);
  return <div className="flex flex-wrap items-center gap-x-6 gap-y-1 text-sm text-muted-foreground">
    {of && words && <div className="min-w-0 wrap-anywhere" data-testid="website-copy-of" data-deleted={of.deleted || undefined}>
      {words.before}{words.domain && (of.deleted ? <bdi translate="no">{words.domain}</bdi> : <SiteName id={of.account_id} domain={words.domain} testId="website-copy-of-link" />)}{words.after}
    </div>}
    {copies.length > 0 && <div className="min-w-0 wrap-anywhere" data-testid="website-copies">
      {hasCopiesWords(copies.length)}{copies.map((copy, index) => <span key={copy.account_id}>{index > 0 && ", "}<SiteName id={copy.account_id} domain={copy.domain} testId="website-copy-link" /></span>)}
    </div>}
  </div>;
}

// The Overview's section. makes: whether this login makes websites; without
// it, only a copy and a website that has one have the section. live is how
// putting a copy live goes, or went last.
export function TestCopySection({ site, makes, live }: { site: WebsiteDetail; makes: boolean; live: PutLiveState }) {
  const ids = useId();
  const [open, setOpen] = useState(false);
  const [busy, setBusy] = useState(false);
  const [putting, setPutting] = useState<Named>();
  const field = useRef<HTMLInputElement>(null);
  const right = usePutLiveRight(site);
  const of = site.copy_of;
  // A copy is made from the website itself, unless only the copy is left.
  const offers = makes && (!of || of.deleted);
  const own = of ? right.copies[0] : undefined;
  return <section className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 md:p-5" aria-labelledby={`${ids}-heading`} data-testid="test-copy">
    <SectionHeader id={`${ids}-heading`} title="Test copy" level={3} actions={(offers || own) && <>
      {own && <PutLiveButton copy={own} state={live} onOpen={setPutting} />}
      {offers && <Button variant="outline" size="sm" onClick={() => setOpen(true)} data-testid="test-copy-open">Make a test copy</Button>}
    </>}>
      {of ? heldOnCopy : copyHas}
    </SectionHeader>
    {of && <div className="flex max-w-prose flex-col gap-2 text-sm text-foreground" data-testid="test-copy-facts">
      <div>{stillGoesOut}</div>
      {own && <div>{goesLive}</div>}
    </div>}
    {right.why && <div className="max-w-prose text-sm text-foreground wrap-anywhere" data-testid="put-live-not-here">{right.why}</div>}
    {!of && right.copies.length > 0 && <ul aria-label="Test copies" className="m-0 flex list-none flex-col divide-y divide-border p-0" data-testid="put-live-copies">
      {right.copies.map((copy) => <CopyRow key={copy.account_id} copy={copy} state={live} onOpen={setPutting} />)}
    </ul>}
    <PutLiveStatus state={live} />
    <PutLiveDialog site={site} copy={putting} state={live} onClose={() => setPutting(undefined)} />
    {offers && <Dialog open={open} onOpenChange={(next) => { if (!busy) setOpen(next); }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" initialFocus={field} data-testid="test-copy-dialog">
        <CopyForm site={site} field={field} busy={busy} setBusy={setBusy} />
      </DialogContent>
    </Dialog>}
  </section>;
}

function Fact({ children }: { children: ReactNode }) {
  return <li className="wrap-anywhere">{children}</li>;
}

function CopyForm({ site, field, busy, setBusy }: { site: WebsiteDetail; field: RefObject<HTMLInputElement | null>; busy: boolean; setBusy: (busy: boolean) => void }) {
  const ids = useId();
  const navigate = useNavigate();
  const { viewer } = useShell();
  const hostName = useHostName();
  const reseller = viewer.restricted;
  const [domain, setDomain] = useState(() => suggestedCopyDomain(site));
  // The field says what is wrong once it was left or sent, not while typing.
  const [asked, setAsked] = useState(false);
  const [refused, setRefused] = useState("");
  const [problem, setProblem] = useState<Problem>();
  // How many websites a reseller may still make: the copy is one of them.
  const { data: allowance } = useAllowance(reseller);
  const full = allowance !== undefined && !hasRoom(allowance);
  const wrong = refused || (asked ? checkDomain(domain) : "") || "";

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || full) return;
    setAsked(true);
    if (checkDomain(domain)) { field.current?.focus(); return; }
    setBusy(true); setProblem(undefined); setRefused("");
    try {
      const job = await createTestCopy(site, domain);
      await navigate({ to: "/websites/jobs/$jobId", params: { jobId: job.id } });
    } catch (error) {
      setBusy(false);
      const what = "No test copy was made.";
      const found = reseller ? makerProblem(error, what, "create", hostName) : problemFrom(error, what);
      if (refusedField(error) === "domain" && found.why) { setRefused(found.why); field.current?.focus(); } else setProblem(found);
    }
  };

  return <form className="contents" onSubmit={(event) => void submit(event)} noValidate data-testid="test-copy-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Make a test copy of <bdi translate="no">{site.domain}</bdi></DialogTitle>
      <DialogDescription className="text-start">{copyHas} The website stays up and is not changed.</DialogDescription>
    </DialogHeader>
    <Field data-invalid={wrong ? true : undefined} className="min-w-0">
      <FieldLabel htmlFor={`${ids}-domain`}>Domain of the copy</FieldLabel>
      <Input id={`${ids}-domain`} ref={field} type="text" inputMode="url" dir="ltr" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} maxLength={253} value={domain} readOnly={busy}
        onChange={(event) => { setDomain(event.target.value.trim().toLowerCase()); setRefused(""); }} onBlur={() => setAsked(true)}
        aria-invalid={wrong ? true : undefined} aria-describedby={`${ids}-hint${wrong ? ` ${ids}-error` : ""}`} data-testid="test-copy-domain" />
      <FieldDescription id={`${ids}-hint`} className="text-start">A subdomain of the website, or any other domain. To open the copy, point it to this server as for a new website.</FieldDescription>
      {wrong && <FieldError id={`${ids}-error`} className="wrap-anywhere" data-testid="test-copy-domain-error">{wrong}</FieldError>}
    </Field>
    <ul className="m-0 flex list-disc flex-col gap-2 ps-5 text-sm text-foreground marker:text-muted-foreground" data-testid="test-copy-facts">
      <Fact>It is a new website with its own hosting account{site.plan ? <>, on the plan <bdi>{site.plan.name}</bdi></> : ", with the same limits"}.{allowance ? <> <span data-testid="test-copy-allowance">{allowanceLine(allowance, hostName)}</span></> : ""}</Fact>
      <Fact>{heldOnCopy}</Fact>
      <Fact>{stillGoesOut}</Fact>
      <Fact>{notCopied}</Fact>
      <Fact>{goesLive}</Fact>
    </ul>
    {problem && <ProblemAlert problem={problem} testId="test-copy-problem" />}
    <DialogFooter>
      <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid="test-copy-cancel">Cancel</DialogClose>
      <BusyButton type="submit" busy={busy} busyLabel="Starting…" disabled={full} data-testid="test-copy-start">{copyButton}</BusyButton>
    </DialogFooter>
  </form>;
}
