import { Plus, TriangleAlert } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { SectionHeader } from "@/components/section-header";
import { SettingRow } from "@/components/setting-row";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { isBranded } from "@/lib/product";
import { address, maxForwarders } from "@/lib/website-email-api";
import type { Forwarder, NamedBy, WebsiteEmail } from "@/lib/website-email-api";

// The addresses that pass their mail on, and where mail for an address that
// does not exist goes.

// "a.test, b.test and 3 more".
export function Websites({ by }: { by: NamedBy }) {
  return <><bdi translate="no" className="wrap-anywhere">{by.domains.join(", ")}</bdi>{by.more > 0 && ` and ${by.more} more`}</>;
}

// Addresses of the domain that forwarders name and that do not exist here.
// Whose forwarders they are, other websites' perhaps, only an admin is told.
export function MissingAddresses({ email }: { email: WebsiteEmail }) {
  if (email.missing.length === 0) return null;
  return <Alert variant="warning" data-testid="missing-addresses">
    <AlertTitle>{email.hosted ? "Mail to addresses that do not exist is lost" : "Forwarders name addresses of this domain"}</AlertTitle>
    <AlertDescription className="flex min-w-0 flex-col gap-2 text-foreground">
      <div>{email.hosted ? "Mail is passed on to these addresses, which do not exist here:" : "Forwarders on this server pass mail on to these addresses. This server has no mailbox for them:"}</div>
      <ul role="list" className="flex max-h-48 flex-col gap-1 overflow-y-auto">
        {email.missing.map((m) => <li key={m.address}>
          <bdi translate="no" className="font-medium wrap-anywhere">{m.address}</bdi>
          {m.named_by && <span className="block text-xs" data-testid="missing-named-by">From a forwarder of <Websites by={m.named_by} /></span>}
        </li>)}
        {email.missing_more > 0 && <li data-testid="missing-more">and {email.missing_more} more</li>}
      </ul>
      <div>{email.hosted ? "Make a mailbox for each, or that mail is lost." : "From the moment email is on here, that mail is lost until each has a mailbox."}</div>
    </AlertDescription>
  </Alert>;
}

function Lost({ addresses }: { addresses: string[] }) {
  if (addresses.length === 0) return null;
  return <div className="mt-1 flex flex-col gap-1 text-sm text-foreground" data-testid="forwarder-lost">
    {addresses.map((a) => <p key={a} className="flex items-start gap-2 text-foreground">
      <TriangleAlert aria-hidden="true" className="mt-0.5 size-4 shrink-0 text-warning" />
      <span className="min-w-0 wrap-anywhere">Mail to <bdi translate="no">{a}</bdi> is lost: that address no longer exists.</span>
    </p>)}
    <p className="text-foreground">Change this forwarder.</p>
  </div>;
}

export function Forwarders({ email, busy, host, removes, allows, onNew, onChange, onDelete }: {
  email: WebsiteEmail; busy: boolean;
  // A forwarder may be deleted: also while the website is suspended, by an admin.
  removes: boolean;
  // The host's name for a customer, undefined for the host itself.
  host?: string;
  allows: (action: string) => boolean; onNew: () => void; onChange: (f: Forwarder) => void; onDelete: (f: Forwarder) => void;
}) {
  const full = email.forwarders.length >= maxForwarders;
  return <>
    <SectionHeader id="email-forwarders-heading" title="Forwarders"
      actions={!email.forwarders_off && email.live && allows("forwarders") && <Button variant="outline" disabled={busy || full} onClick={onNew} data-testid="open-new-forwarder"><Plus aria-hidden="true" />New forwarder</Button>}>
      Addresses that send their mail on to other addresses.
    </SectionHeader>
    {email.forwarders_off && <Alert variant="info" data-testid="forwarders-off">
      <AlertTitle>This server's mail server has no forwarders yet</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2">
        <div>Mailboxes work as before. {host ? `Ask ${host} to update ${isBranded() ? "this panel" : "Sifruno"}.` : "Run the installer again on the server to add them."}</div>
        {!host && <Disclosure label="Technical details">
          <p className="wrap-anywhere">Run install.sh as root with the options it was installed with, --email and --mail-host NAME among them; /etc/sifruno/install-options lists them. It gives the panel's key in Stalwart the right to manage mailing lists, and stops the mail server for a moment.</p>
        </Disclosure>}
      </AlertDescription>
    </Alert>}
    {!email.forwarders_off && email.forwarders.length === 0 && <p className="text-sm" data-testid="no-forwarders">No forwarders yet.</p>}
    {full && <p className="text-sm" data-testid="forwarders-full">This website has the most forwarders it may have ({maxForwarders}). Delete one to make another.</p>}
    {email.forwarders.length > 0 && <ul role="list" className="flex flex-col divide-y divide-border border-t border-border" data-testid="forwarders">
      {email.forwarders.map((f) => {
        const from = address(f.name, email.domain);
        return <li key={f.name} className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1 py-3 text-sm" data-testid="forwarder" data-name={f.name}>
          <div className="flex min-w-0 grow basis-52 flex-col gap-1">
            <bdi translate="no" className="self-start font-medium wrap-anywhere">{from}</bdi>
            <div className="flex min-w-0 gap-2 text-muted-foreground">
              <span className="shrink-0">To</span>
              <ul role="list" className="flex min-w-0 flex-col">{f.to.map((a) => <li key={a}><bdi translate="no" className="wrap-anywhere">{a}</bdi></li>)}</ul>
            </div>
            <Lost addresses={f.lost} />
          </div>
          {removes && <div className="flex shrink-0 gap-1">
            {email.live && allows("forwarders/change") && <Button type="button" variant="ghost" size="sm" className="pointer-coarse:min-h-11" disabled={busy} onClick={() => onChange(f)} data-testid="open-change-forwarder">Change<span className="sr-only"> where {from} passes mail on to</span></Button>}
            {allows("forwarders/delete") && <Button type="button" variant="ghost" size="sm" className="text-destructive pointer-coarse:min-h-11" disabled={busy} onClick={() => onDelete(f)} data-testid="open-delete-forwarder">Delete<span className="sr-only"> {from}</span></Button>}
          </div>}
        </li>;
      })}
    </ul>}
  </>;
}

export function CatchAll({ email, busy, removes, allows, onOpen }: { email: WebsiteEmail; busy: boolean; removes: boolean; allows: (action: string) => boolean; onOpen: () => void }) {
  const on = email.catch_all !== "";
  // Only a mailbox can be chosen, so without one there is nothing to turn on;
  // a suspended website's can only be turned off, by an admin.
  const can = allows("catch-all") && (email.live ? on || email.mailboxes.length > 0 : on && removes);
  return <SettingRow id="email-catch-all" testId="email-catch-all" data-on={String(on)} className="border-t border-border pb-0" title="Mail to addresses that do not exist"
    state={<p data-testid="catch-all-now"><span data-testid="catch-all-state">{on ? "Kept" : "Refused"}</span>{on
      ? <>: it goes to <bdi translate="no" className="font-medium text-foreground">{email.catch_all}</bdi> (the catch-all), with the spam sent to guessed addresses.</>
      : ", and the sender is told."}</p>}>
    {can && <Button variant="outline" size="sm" className="pointer-coarse:min-h-11" disabled={busy} onClick={onOpen} data-testid="open-catch-all">{email.live ? "Change" : "Turn off"}</Button>}
  </SettingRow>;
}
