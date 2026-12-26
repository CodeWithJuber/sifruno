import { Pencil, Plus, Trash2, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { address, maxForwarders } from "@/lib/website-email-api";
import type { Forwarder, NamedBy, WebsiteEmail } from "@/lib/website-email-api";
import { panel } from "./parts";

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
    {addresses.map((a) => <p key={a} className="flex items-start gap-1.5 text-foreground">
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
  return <section id="email-forwarders" aria-labelledby="email-forwarders-heading" className={panel} data-testid="email-forwarders">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <h2 id="email-forwarders-heading">Forwarders</h2>
      {!email.forwarders_off && email.live && allows("forwarders") && <Button variant="outline" disabled={busy || full} onClick={onNew} data-testid="open-new-forwarder"><Plus aria-hidden="true" />New forwarder</Button>}
    </div>
    <p className="text-sm text-muted-foreground">A forwarder is an address without a mailbox. It passes its mail on to the addresses you choose.</p>
    {email.forwarders_off && <Alert variant="info" data-testid="forwarders-off">
      <AlertTitle>This server's mail server has no forwarders yet</AlertTitle>
      <AlertDescription className="flex min-w-0 flex-col gap-2">
        <div>It was set up before Sifruno had them. Mailboxes and mail work as before. {host ? `Ask ${host} to update Sifruno.` : "Run the installer again on the server to add them."}</div>
        {!host && <details>
          <summary className="w-fit cursor-pointer underline-offset-4 hover:underline pointer-coarse:py-3">Technical details</summary>
          <p className="mt-2 wrap-anywhere">Run install.sh as root with the options it was installed with, --email and --mail-host NAME among them; /etc/sifruno/install-options lists them. It gives the panel's key in Stalwart the right to manage mailing lists, and stops the mail server for a moment.</p>
        </details>}
      </AlertDescription>
    </Alert>}
    {!email.forwarders_off && email.forwarders.length === 0 && <p className="text-sm" data-testid="no-forwarders">No forwarders yet.</p>}
    {full && <p className="text-sm" data-testid="forwarders-full">This website has the most forwarders it may have ({maxForwarders}). Delete one to make another.</p>}
    {email.forwarders.length > 0 && <Table data-testid="forwarders">
      <TableHeader><TableRow>
        <TableHead className="sm:w-2/5">Address</TableHead>
        <TableHead className="hidden sm:table-cell">Passes mail on to</TableHead>
        <TableHead className="text-end"><span className="sr-only">Actions</span></TableHead>
      </TableRow></TableHeader>
      <TableBody>
        {email.forwarders.map((f) => {
          const from = address(f.name, email.domain);
          const to = <ul role="list" className="flex flex-col">{f.to.map((a) => <li key={a}><bdi translate="no" className="wrap-anywhere">{a}</bdi></li>)}</ul>;
          const lost = <Lost addresses={f.lost} />;
          return <TableRow key={f.name} data-testid="forwarder" data-name={f.name}>
            <TableCell className="whitespace-normal sm:min-w-48">
              <bdi translate="no" className="wrap-anywhere">{from}</bdi>
              <div className="mt-1 text-xs text-muted-foreground sm:hidden"><span>Passes mail on to</span>{to}{lost}</div>
            </TableCell>
            <TableCell className="hidden whitespace-normal sm:table-cell">{to}{lost}</TableCell>
            <TableCell className="text-end">
              {removes && <span className="inline-flex justify-end gap-1">
                {email.live && allows("forwarders/change") && <Button type="button" variant="ghost" size="icon-sm" className="pointer-coarse:size-11" disabled={busy} title="Change addresses" onClick={() => onChange(f)} data-testid="open-change-forwarder"><Pencil aria-hidden="true" /><span className="sr-only">Change where {from} passes mail on to</span></Button>}
                {allows("forwarders/delete") && <Button type="button" variant="ghost" size="icon-sm" className="text-destructive pointer-coarse:size-11" disabled={busy} title="Delete forwarder" onClick={() => onDelete(f)} data-testid="open-delete-forwarder"><Trash2 aria-hidden="true" /><span className="sr-only">Delete {from}</span></Button>}
              </span>}
            </TableCell>
          </TableRow>;
        })}
      </TableBody>
    </Table>}
  </section>;
}

export function CatchAll({ email, busy, removes, allows, onOpen }: { email: WebsiteEmail; busy: boolean; removes: boolean; allows: (action: string) => boolean; onOpen: () => void }) {
  const on = email.catch_all !== "";
  // Only a mailbox can be chosen, so without one there is nothing to turn on;
  // a suspended website's can only be turned off, by an admin.
  const can = allows("catch-all") && (email.live ? on || email.mailboxes.length > 0 : on && removes);
  return <section id="email-catch-all" aria-labelledby="email-catch-all-heading" className={panel} data-testid="email-catch-all" data-on={String(on)}>
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex flex-wrap items-center gap-3">
        <h2 id="email-catch-all-heading">Mail for addresses that do not exist</h2>
        <Badge variant="outline" data-testid="catch-all-state">{on ? "Kept" : "Refused"}</Badge>
      </div>
      {can && <Button variant="outline" disabled={busy} onClick={onOpen} data-testid="open-catch-all">{email.live ? "Change" : "Turn off"}</Button>}
    </div>
    <p className="text-sm wrap-anywhere" data-testid="catch-all-now">{on
      ? <>It goes to <bdi translate="no" className="font-medium">{email.catch_all}</bdi>, the catch-all. That mailbox also gets the spam sent to guessed addresses.</>
      : "It is refused, and the sender is told. This is the usual choice. You can have one mailbox take it in instead, called a catch-all."}</p>
  </section>;
}
