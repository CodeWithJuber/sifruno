import { CopyValue } from "@/components/dns-help";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { StatusLight } from "@/components/ui/status-light";
import { dnsChanges, hasDkim, recordHost, stateWords } from "@/lib/website-email-api";
import type { EmailRecord, RecordState, WebsiteEmail } from "@/lib/website-email-api";
import { SectionHeader } from "@/components/section-header";
import { hostLabel } from "@/lib/your-host";
import { BusyButton } from "@/websites/busy-button";
import { usePlanToolsOff } from "@/websites/plan-tools";
import { useHostName } from "@/websites/state";
import { panel } from "./parts";

// The DNS records the domain's mail needs: how each stands in the zone this
// server hosts, values to copy where the zone is elsewhere, and one button
// that writes them here after showing what it changes.

const tones: Record<RecordState, "success" | "warning" | "neutral"> = { ok: "success", missing: "warning", different: "warning", unknown: "neutral" };

function where(email: WebsiteEmail): string {
  switch (email.dns.state) {
    case "hosted": return "Checked in this server's DNS zone. Other places see them only if the domain's name servers point here.";
    case "elsewhere": return "This server does not host the domain's DNS. Add these records where it is hosted.";
    case "unread": return "The DNS zone on this server could not be read, so the records are not checked. Reload the page to try again.";
  }
}

// One record: what to add, with Copy, and what the zone has now.
function Record({ record: r, domain }: { record: EmailRecord; domain: string }) {
  const host = recordHost(r.name, domain);
  const hostName = useHostName();
  // The step is on a page that this customer's plan leaves out.
  const askHost = usePlanToolsOff().includes("dns") && /Domains and SSL page/.test(r.blocked ?? "");
  return <li className="flex min-w-0 flex-col gap-2 py-3 text-sm text-foreground sm:flex-row sm:gap-4" data-testid="email-record" data-name={r.name} data-type={r.type} data-state={r.state}>
    <div className="flex shrink-0 items-center gap-3 sm:w-24 sm:flex-col sm:items-start sm:gap-1">
      <span className="font-medium">{r.type}</span>
      {r.state !== "unknown" && <StatusLight tone={tones[r.state]} label={stateWords[r.state]} />}
    </div>
    <dl className="grid min-w-0 grow gap-x-4 gap-y-1 sm:grid-cols-[4rem_minmax(0,1fr)]">
      <dt className="text-muted-foreground">Name</dt>
      <dd className="min-w-0"><CopyValue value={host} label={`name of the ${r.type} record`} testId="record-host" /></dd>
      <dt className="text-muted-foreground">Value</dt>
      <dd className="min-w-0"><CopyValue value={r.value} label={`value of the ${r.type} record`} testId="record-value" />{r.type === "MX" && <span className="block text-xs text-muted-foreground">The priority, then the mail server. Some DNS hosts have a field for each.</span>}</dd>
      {r.current.length > 0 && r.state !== "ok" && <div className="contents" data-testid="record-current">
        <dt className="text-muted-foreground">Now</dt>
        <dd className="min-w-0">{r.current.map((v) => <code key={v} dir="ltr" translate="no" className="block font-mono wrap-anywhere">{v}</code>)}</dd>
      </div>}
    </dl>
    {r.blocked && <p data-testid="record-blocked">{r.blocked}{askHost && ` This website’s plan does not include DNS records, so ask ${hostLabel(hostName)} to do it.`}</p>}
  </li>;
}

const Records = ({ records, domain }: { records: EmailRecord[]; domain: string }) => <ul role="list" className="flex min-w-0 flex-col divide-y divide-border">
  {records.map((r) => <Record key={`${r.type} ${r.name}`} record={r} domain={domain} />)}
</ul>;

// asking: the dialog that writes the records is open. The page holds it, so
// that Mail health's "Write the records" opens the same dialog.
export function MailRecords({ email, canWrite, busy, disabled, problem, onOpen, onWrite, asking, setAsking }: {
  email: WebsiteEmail; canWrite: boolean; busy: boolean; disabled: boolean; problem?: Problem; onOpen: () => void; onWrite: () => Promise<boolean>; asking: boolean; setAsking: (asking: boolean) => void;
}) {
  const changes = email.dns.state === "hosted" ? dnsChanges(email) : [];
  const right = email.records.filter((r) => r.state === "ok"), rest = email.records.filter((r) => r.state !== "ok");
  const allOk = email.records.length > 0 && rest.length === 0;
  const mxRight = email.records.some((r) => r.type === "MX" && r.state === "ok");
  return <section id="email-records" aria-labelledby="email-records-heading" className={panel} data-testid="email-records" data-dns={email.dns.state}>
    <SectionHeader id="email-records-heading" title="DNS records for email" tabIndex={-1} actions={canWrite && changes.length > 0 && <Button variant="outline" disabled={disabled} onClick={() => { onOpen(); setAsking(true); }} id="email-write-records" data-testid="open-write-dns">Write these records</Button>}>
      <p data-testid="records-where">{where(email)}</p>
    </SectionHeader>
    {!mxRight && <p className="text-sm wrap-anywhere">Mail from elsewhere arrives here only once the MX record points to <bdi translate="no">{email.mail_host}</bdi>.</p>}
    {allOk && <p data-testid="records-all-ok"><StatusLight tone="success" label={email.records.length === 1 ? "The record is right" : `All ${email.records.length} records are right`} /></p>}
    {rest.length > 0 && <Records records={rest} domain={email.domain} />}
    {!hasDkim(email) && <p className="text-sm text-muted-foreground" data-testid="dkim-pending">The record that signs outgoing mail (DKIM) is still being made. Reload the page in a minute.</p>}
    {right.length > 0 && <Disclosure label={allOk ? "Show the records" : right.length === 1 ? "The record that is right" : `The ${right.length} records that are right`} bodyClassName="max-w-none ps-0">
      <Records records={right} domain={email.domain} />
    </Disclosure>}
    <Disclosure label="Where this domain's mail arrives" testId="email-arrival">
      <p className="wrap-anywhere">Mail from elsewhere arrives here only once the domain's MX record points to <bdi translate="no">{email.mail_host}</bdi>. Mail sent from this server to <bdi translate="no">{email.domain}</bdi> arrives here as soon as email is on, even while MX still points to another provider.</p>
    </Disclosure>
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
