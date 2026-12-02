// How to point a domain at this server: the one DNS record to add. Shown
// folded under the domain that needs it (a new website's setup, Domains
// and SSL).
export function DnsHelp({ id, domain, hidden }: { id: string; domain: string; hidden: boolean }) {
  return <div id={id} hidden={hidden} className="mt-2 rounded-lg border border-border bg-muted p-4" data-testid="dns-help">
    <div className="flex flex-col gap-3">
      <h3 className="text-sm font-medium break-words">Point <bdi translate="no">{domain}</bdi> at this server</h3>
      <dl className="grid grid-cols-[max-content_minmax(0,1fr)] gap-x-6 gap-y-1 text-sm">
        <dt className="text-muted-foreground">Type</dt><dd className="font-medium text-foreground" translate="no">A</dd>
        <dt className="text-muted-foreground">Name</dt><dd className="break-words text-foreground" translate="no">{domain}</dd>
        <dt className="text-muted-foreground">Points to</dt><dd className="text-foreground">This server's public IP address</dd>
      </dl>
      <p className="text-sm">Add it where you manage the domain's DNS. It can take a few hours to reach everyone.</p>
    </div>
  </div>;
}
