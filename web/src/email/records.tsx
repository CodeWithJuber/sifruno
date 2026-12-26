import { useState } from "react";
import { CopyValue } from "@/components/dns-help";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { StatusLight } from "@/components/ui/status-light";
import { dnsChanges, hasDkim, recordHost, stateWords } from "@/lib/website-email-api";
import type { RecordState, WebsiteEmail } from "@/lib/website-email-api";
import { BusyButton } from "@/websites/busy-button";
import { panel } from "./parts";

// The DNS records the domain's mail needs: how each stands in the zone this
// server hosts, values to copy where the zone is elsewhere, and one button
// that writes them here after showing what it changes.

const tones: Record<RecordState, "success" | "warning" | "neutral"> = { ok: "success", missing: "warning", different: "warning", unknown: "neutral" };

function where(email: WebsiteEmail): string {
  switch (email.dns.state) {
    case "hosted": return "This server hosts the domain's DNS zone, so it can check the records and write them. Other places see a change only if the domain's name servers point here.";
    case "elsewhere": return "This server does not host the domain's DNS, so it cannot check the records. Add them where the domain's DNS is hosted.";
    case "unread": return "The DNS zone on this server could not be read just now, so the records are not checked. Reload the page to try again.";
  }
}

export function MailRecords({ email, canWrite, busy, disabled, problem, onOpen, onWrite }: {
  email: WebsiteEmail; canWrite: boolean; busy: boolean; disabled: boolean; problem?: Problem; onOpen: () => void; onWrite: () => Promise<boolean>;
}) {
  const [asking, setAsking] = useState(false);
  const changes = email.dns.state === "hosted" ? dnsChanges(email) : [];
  const allOk = email.records.length > 0 && email.records.every((r) => r.state === "ok");
  return <section id="email-records" aria-labelledby="email-records-heading" className={panel} data-testid="email-records" data-dns={email.dns.state}>
    <h2 id="email-records-heading" tabIndex={-1} className="outline-none">DNS records for email</h2>
    <p className="text-sm text-muted-foreground" data-testid="records-where">{where(email)}</p>
    <ul role="list" className="flex flex-col divide-y divide-border rounded-lg border border-border">
      {email.records.map((r) => {
        const host = recordHost(r.name, email.domain);
        return <li key={`${r.type} ${r.name}`} className="flex min-w-0 flex-col gap-2 p-3 text-sm" data-testid="email-record" data-name={r.name} data-type={r.type} data-state={r.state}>
          <div className="flex flex-wrap items-center justify-between gap-2">
            <Badge variant="outline" className="font-mono">{r.type}</Badge>
            {r.state !== "unknown" && <StatusLight tone={tones[r.state]} label={stateWords[r.state]} />}
          </div>
          <div className="flex min-w-0 flex-col gap-1">
            <span className="text-muted-foreground">Name</span>
            <CopyValue value={host} label={`name of the ${r.type} record`} testId="record-host" />
          </div>
          <div className="flex min-w-0 flex-col gap-1">
            <span className="text-muted-foreground">{r.type === "MX" ? "Value (priority and server)" : "Value"}</span>
            <CopyValue value={r.value} label={`value of the ${r.type} record`} testId="record-value" />
          </div>
          {r.current.length > 0 && <div className="flex min-w-0 flex-col gap-1" data-testid="record-current">
            <span className="text-muted-foreground">In the zone now</span>
            {r.current.map((v) => <code key={v} dir="ltr" translate="no" className="font-mono wrap-anywhere text-foreground">{v}</code>)}
          </div>}
          {r.blocked && <p className="text-foreground" data-testid="record-blocked">{r.blocked}</p>}
        </li>;
      })}
    </ul>
    {!hasDkim(email) && <p className="text-sm text-muted-foreground" data-testid="dkim-pending">The mail server is still making the key that signs outgoing mail (DKIM). Reload the page in a minute to see its record.</p>}
    {allOk && <p className="text-sm text-foreground" data-testid="records-all-ok">All these records are in the zone.</p>}
    {canWrite && changes.length > 0 && <div><Button disabled={disabled} onClick={() => { onOpen(); setAsking(true); }} id="email-write-records" data-testid="open-write-dns">Write these records</Button></div>}
    {problem && !asking && <ProblemAlert problem={problem} testId="write-dns-problem" />}

    <Dialog open={asking} onOpenChange={(next) => { if (!next && !busy) setAsking(false); }}>
      <DialogContent className="sm:max-w-lg" showCloseButton={false} data-testid="write-dns-dialog">
        <DialogHeader>
          <DialogTitle className="leading-snug">Write the email records?</DialogTitle>
          <DialogDescription className="wrap-anywhere">These records of <bdi translate="no">{email.domain}</bdi> change in the zone on this server. Other records, and other values of the same name, stay.{changes.some((c) => c.type === "MX") && " Changing MX moves the domain's new mail to this server: make the mailboxes first."}</DialogDescription>
        </DialogHeader>
        <ul role="list" className="flex min-w-0 flex-col gap-3">
          {changes.map((c) => {
            return <li key={`${c.type} ${c.name}`} className="flex min-w-0 flex-col gap-1" data-testid="dns-change">
              <span className="font-medium wrap-anywhere">{c.type} <bdi translate="no">{recordHost(c.name, email.domain)}</bdi></span>
              {c.now.map((v) => <span key={v} className="wrap-anywhere text-muted-foreground">Removes <code dir="ltr" translate="no" className="font-mono">{v}</code></span>)}
              {c.after.map((v) => <span key={v} className="wrap-anywhere">Writes <code dir="ltr" translate="no" className="font-mono">{v}</code></span>)}
            </li>;
          })}
        </ul>
        {problem && <ProblemAlert problem={problem} testId="write-dns-dialog-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>Cancel</DialogClose>
          <BusyButton type="button" busy={busy} busyLabel="Writing…" disabled={changes.length === 0} onClick={() => void onWrite().then((ok) => { if (ok) setAsking(false); })} data-testid="confirm-write-dns">Write records</BusyButton>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </section>;
}
