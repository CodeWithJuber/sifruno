import { useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import { Check, Copy, Mail } from "lucide-react";
import { Button } from "@/components/ui/button";
import { dnsHelp, unknownValue } from "@/lib/dns-help";
import type { Address, Words } from "@/lib/dns-help";

// How to point a domain at this server: the records to set, with this
// server's address and a Copy button on each value a person types
// elsewhere, then the short email check with the Email page for the steps.
// The words are lib/dns-help.ts. Shown folded under the domain that needs
// it: a website's Domains and SSL tab, and the end of New website. The
// caller's summary carries the card's title (dnsTitle).

// Words with the names the panel did not write in <bdi>.
export function DnsWords({ words }: { words: Words }) {
  return <>{words.map((part, index) => typeof part === "string" ? part : <bdi key={index} translate="no">{part.name}</bdi>)}</>;
}

export function dnsTitle(domain: string): Words {
  return dnsHelp({ domain, address: { state: "unknown" }, admin: false }).title;
}

// One value with its own Copy button and status line. A refused clipboard
// says so where the button is, and how to copy it by hand.
function CopyValue({ value, label, testId }: { value: string; label: string; testId: string }) {
  const [state, setState] = useState<"" | "copied" | "failed">("");
  useEffect(() => {
    if (state !== "copied") return;
    const timer = window.setTimeout(() => setState(""), 2000);
    return () => window.clearTimeout(timer);
  }, [state]);
  const copy = async () => {
    setState("");
    try { await navigator.clipboard.writeText(value); setState("copied"); } catch { setState("failed"); }
  };
  return <span className="flex min-w-0 flex-col gap-1">
    <span className="flex min-w-0 flex-wrap items-center gap-1">
      <code className="min-w-0 rounded-lg bg-background px-1 font-mono text-sm wrap-anywhere text-foreground" dir="ltr" translate="no" data-testid={testId}><bdi>{value}</bdi></code>
      <Button type="button" variant="outline" size="icon-xs" className="shrink-0 pointer-coarse:min-h-11 pointer-coarse:min-w-11" onClick={() => void copy()} data-testid={`${testId}-copy`}>
        {state === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}<span className="sr-only">Copy the {label} <bdi>{value}</bdi></span>
      </Button>
    </span>
    <span role="status" className={state === "failed" ? "text-xs text-foreground" : "sr-only"} data-testid={`${testId}-status`}>
      {state === "copied" ? `${label[0].toUpperCase()}${label.slice(1)} copied` : state === "failed" ? "Copy failed. Select the text and copy it with the keyboard." : ""}
    </span>
  </span>;
}

export function DnsHelp({ id, domain, names, address, admin, hostName }: { id: string; domain: string; names?: readonly string[]; address: Address; admin: boolean; hostName?: string }) {
  const view = dnsHelp({ domain, names, address, admin, hostName });
  return <div id={id} className="mt-2 flex flex-col gap-3 rounded-lg border border-border bg-muted p-4 text-sm" data-testid="dns-help" data-address={address.state} data-records={view.records.length}>
    <p className="text-foreground" data-testid="dns-help-where">{view.where}</p>
    <ul role="list" className="flex flex-col gap-2" aria-label="DNS records">
      {view.records.map((record, index) => <li key={record.name} className="rounded-lg border border-border bg-card p-3" data-testid="dns-record" data-name={record.name} data-type={record.type}>
        <dl className="grid grid-cols-[max-content_minmax(0,1fr)] items-start gap-x-4 gap-y-2">
          <dt className="text-muted-foreground">Type</dt>
          <dd className="text-foreground" data-testid="dns-record-type"><span className="font-medium" translate="no">{record.type}</span>{record.typeNote && <span className="text-muted-foreground"> ({record.typeNote})</span>}</dd>
          <dt className="text-muted-foreground">Name</dt>
          <dd className="min-w-0"><CopyValue value={record.name} label="name" testId={`${id}-name-${index}`} /></dd>
          <dt className="text-muted-foreground">Value</dt>
          <dd className="min-w-0">{record.value
            ? <CopyValue value={record.value} label="address" testId={`${id}-value-${index}`} />
            : <span className="text-foreground" data-testid={`${id}-value-${index}`}>{unknownValue}</span>}</dd>
        </dl>
      </li>)}
    </ul>
    {view.address && <p className="text-foreground" role={address.state === "loading" ? "status" : undefined} data-testid="dns-help-address">
      {view.address.why}{view.address.next && <> <span className="text-muted-foreground">{view.address.next}</span></>}
    </p>}
    <p className="text-muted-foreground" data-testid="dns-help-other-type">{view.otherType}</p>
    <p className="text-muted-foreground" data-testid="dns-help-timing">{view.timing}</p>
    <div className="flex items-start gap-2 border-t border-border pt-3" data-testid="dns-help-email">
      <Mail className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
      <p className="min-w-0 text-foreground">{view.email.text}{" "}
        <Link to="/email" hash={view.email.hash} className="font-medium text-primary underline-offset-4 hover:underline pointer-coarse:inline-flex pointer-coarse:min-h-11 pointer-coarse:items-center" data-testid="dns-help-email-link">{view.email.link}</Link>
      </p>
    </div>
  </div>;
}
