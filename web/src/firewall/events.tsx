import { CircleCheck } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { RowItem, RowMenu } from "@/components/row-menu";
import { Badge } from "@/components/ui/badge";
import { formatDateTime } from "@/lib/format";
import { plainMessage, ruleAllowed } from "@/lib/firewall-api";
import type { FirewallEvent } from "@/lib/firewall-api";

// The requests the web application firewall matched last, newest first: when,
// for which website, from which address, and the rule that matched, in the
// panel's words. The rule set's own words, the request and every rule it
// matched are under "Technical details", left to right as the request had
// them. Used on the Security page (every website) and on a website's
// Protection page (that website only). Only recent matches are there: the
// Panel helper keeps the last 100 on the server and the last 50 of each
// website, so one website's noise does not push another's out.

// A change that worked, where it was made (as WebsitesPage's Outcome, which
// the Security page does not load).
export function Outcome({ text, testId }: { text: string; testId: string }) {
  if (!text) return null;
  return <div className="flex items-start gap-2 text-sm text-foreground" data-testid={testId}><CircleCheck className="size-4 shrink-0 translate-y-0.5 text-success" aria-hidden="true" />{text}</div>;
}

export function FirewallEventList({ events, more, websites, labelledBy, onRuleOff, busy }: {
  events: FirewallEvent[];
  more: boolean;
  // Name the website on each row: the server's list has several.
  websites?: boolean;
  labelledBy: string;
  // Switch the rule off for the event's website, where it can be.
  onRuleOff?: (event: FirewallEvent) => void;
  busy?: boolean;
}) {
  if (events.length === 0) return <p className="text-sm text-muted-foreground" data-testid="firewall-events-empty">No recent matched requests</p>;
  return <>
    <ul role="list" aria-labelledby={labelledBy} className="flex flex-col divide-y divide-border border-t border-border" data-testid="firewall-events">
      {events.map((event) => <li key={`${event.id} ${event.at}`} className="flex items-start gap-3 py-3 text-sm last:pb-0" data-testid="firewall-event" data-rule={event.rule_id} data-blocked={String(event.blocked)} data-summary={String(event.summary)} data-account-id={event.account_id ?? ""}>
        <div className="flex min-w-0 grow flex-col gap-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-medium wrap-anywhere">{event.summary ? "A request that matched many rules" : plainMessage(event.message)}</span>
            {event.status > 0 && <Badge variant={event.blocked ? "destructive" : "outline"}>{event.blocked ? "Refused" : "Let through"}</Badge>}
          </div>
          <div className="flex flex-wrap gap-x-3 gap-y-1 text-muted-foreground">
            <time dateTime={event.at} className="whitespace-nowrap tabular-nums">{formatDateTime(event.at)}</time>
            {websites && <bdi translate="no" className="wrap-anywhere" data-testid="firewall-event-website">{event.website ?? event.host}</bdi>}
            <span>From <bdi translate="no" className="tabular-nums wrap-anywhere">{event.address}</bdi></span>
            {!event.summary && <span className="whitespace-nowrap">Rule <span translate="no" className="tabular-nums">{event.rule_id}</span></span>}
          </div>
          {event.summary && <p className="text-muted-foreground" data-testid="firewall-event-summary">The firewall kept no details of which rules, so that one request cannot fill its log. In Block mode such a request is refused.</p>}
          <Disclosure label="Technical details" technical testId="firewall-event-details">
            {`${event.method || "(method not logged)"} ${event.host}${event.path}\n${event.status > 0 ? `HTTP ${event.status}${event.blocked ? "" : " (let through: the request went on)"}` : "HTTP status not logged"}\nRequest ID ${event.id}\n\n`}
            {event.summary ? "No rule messages kept (too many matched)." : event.rules.map((rule) => `${rule.id}  ${rule.message}${rule.matched ? `\n        matched: ${rule.matched}` : ""}`).join("\n")}
          </Disclosure>
        </div>
        {onRuleOff && event.account_id && ruleAllowed(event.rule_id) && <RowMenu label={`Actions for the request at ${formatDateTime(event.at)}`} disabled={busy} testId="firewall-event-actions">
          <RowItem onClick={() => onRuleOff(event)} testId="firewall-rule-off">Switch rule {event.rule_id} off for this website</RowItem>
        </RowMenu>}
      </li>)}
    </ul>
    {more && <p className="text-sm text-muted-foreground" data-testid="firewall-events-more">Only recent matches are shown. Older ones are in the firewall’s log on the server, for a while.</p>}
  </>;
}
