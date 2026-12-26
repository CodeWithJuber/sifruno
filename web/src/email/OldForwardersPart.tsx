import { useRef } from "react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Checkbox } from "@/components/ui/checkbox";
import { Progress } from "@/components/ui/progress";
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { canMake, checkRows, extraWords, kindWords, leadsAway, nothingThere, rowLabel, unreadMatters, unreadWords } from "@/lib/old-forwards";
import type { OldRow } from "@/lib/old-forwards";
import type { MailMoveLook } from "@/lib/mail-move";
import type { WebsiteEmail } from "@/lib/website-email-api";
import { Outcome } from "@/WebsitesPage";
import { BusyButton } from "@/websites/busy-button";
import type { OldForwards } from "./old-forwards-state";

// The part "Forwarders on the old server" of the card "Bring mailboxes from
// the old server" (MailMoveCard.tsx), while it is connected: a row for each
// forwarder of the domain and one for its default address. Those that can be
// made here have a tick; each of the others says why it cannot come along and
// what to do. They are made as any other forwarder or catch-all.

function GoesTo({ look, row }: { look: MailMoveLook; row: OldRow }) {
  const kind = kindWords(look, row.name);
  return <ul role="list" className="flex flex-col">
    {row.to.map((one) => <li key={one}><bdi translate="no" className="wrap-anywhere">{one}</bdi></li>)}
    {kind && <li>{kind}</li>}
  </ul>;
}

export function OldForwardersPart({ email, look, forwards, busy, making, first }: {
  email: WebsiteEmail; look: MailMoveLook; forwards: OldForwards; busy: boolean; making: boolean;
  // Nothing on the card comes before this.
  first: boolean;
}) {
  const heading = useRef<HTMLHeadingElement>(null);
  const { rows, chosen, refused, problem, progress, said } = forwards, { forwarding } = look;
  if (!forwarding) return null;
  const can = rows.filter((row) => canMake(row, email)), ticked = new Set(chosen.map((row) => row.name)), extra = extraWords(look), unread = unreadWords(forwarding, look.file !== undefined);
  const check = can.length > 0 ? checkRows(chosen, email) : "", off = email.forwarders_off && rows.some((row) => row.name !== "" && row.status === "free");
  const make = () => void forwards.make().then((ok) => { if (ok) window.requestAnimationFrame(() => heading.current?.focus()); });
  return <section aria-labelledby="old-forwards-heading" className="flex flex-col gap-4 border-t border-border pt-5" data-testid="old-forwards">
    <h3 id="old-forwards-heading" ref={heading} tabIndex={-1} className="font-medium outline-none">Forwarders on the old server</h3>
    {said && <Outcome text={said} testId="old-forwards-said" />}
    {nothingThere(look) ? <p className="text-sm wrap-anywhere" data-testid="old-forwards-none">The old server has no forwarders for <bdi translate="no">{look.domain}</bdi>, and it refuses mail to addresses that do not exist. There is nothing to make here.</p>
      : rows.length > 0 && <p className="text-sm text-muted-foreground wrap-anywhere">Where mail to other addresses of <bdi translate="no">{look.domain}</bdi> goes there.{can.length > 0 && " Tick what you want here too."} {look.file ? "This is as it was when the backup was made." : "Nothing on the old server changes."}</p>}
    {unread && (unreadMatters(forwarding) ? <Alert variant="warning" data-testid="old-forwards-unread">
      <AlertTitle>{look.file ? "The backup file does not show all of it" : "The old server did not show all of it"}</AlertTitle>
      <AlertDescription className="text-foreground">{unread}</AlertDescription>
    </Alert> : <p className="text-sm" data-testid="old-forwards-unread">{unread}</p>)}
    {off && <Alert variant="info" data-testid="old-forwards-off">
      <AlertTitle>This server's mail server has no forwarders yet</AlertTitle>
      <AlertDescription className="text-foreground">Forwarders cannot be made until it has them. Under Forwarders, further down, it says how to add them.</AlertDescription>
    </Alert>}
    {rows.length > 0 && !nothingThere(look) && <Table data-testid="old-forwards-rows">
      <TableHeader><TableRow>
        <TableHead scope="col" className="w-8">{can.length > 0
          ? <Checkbox checked={chosen.length === can.length} indeterminate={chosen.length > 0 && chosen.length < can.length} disabled={busy} onCheckedChange={() => forwards.tickAll(can.map((row) => row.name), chosen.length < can.length)} aria-label="Make all of them here" data-testid="old-forward-tick-all" />
          : <span className="sr-only">Make it here</span>}</TableHead>
        <TableHead scope="col">Mail to</TableHead>
        <TableHead scope="col" className="hidden sm:table-cell sm:w-2/5">Goes to</TableHead>
      </TableRow></TableHeader>
      <TableBody>{rows.map((row) => {
        const label = rowLabel(row, look.domain), can = canMake(row, email);
        return <TableRow key={row.name} data-testid="old-forward" data-name={row.name} data-status={row.status} data-state={can && ticked.has(row.name) ? "selected" : undefined}>
          <TableCell className="align-top">{can && <Checkbox className="mt-0.5" checked={ticked.has(row.name)} disabled={busy} onCheckedChange={(on) => forwards.tick(row.name, on)} aria-label={row.name ? `Make ${label} here` : "Take in mail to addresses that do not exist here too"} data-testid="old-forward-tick" />}</TableCell>
          <TableCell className="align-top whitespace-normal">
            <div className="flex flex-col gap-1">
              <div>{row.name ? <bdi translate="no" className="wrap-anywhere">{label}</bdi> : label}</div>
              <div className="text-xs text-muted-foreground sm:hidden"><span>Goes to</span><GoesTo look={look} row={row} /></div>
              {row.note && <span className="text-xs text-muted-foreground wrap-anywhere" data-testid="old-forward-note">{row.note}</span>}
              {can && Object.hasOwn(refused, row.name) && <span className="text-sm text-destructive wrap-anywhere" data-testid="old-forward-refused">It was not made. {refused[row.name]}</span>}
            </div>
          </TableCell>
          <TableCell className="hidden align-top whitespace-normal sm:table-cell"><GoesTo look={look} row={row} /></TableCell>
        </TableRow>;
      })}</TableBody>
    </Table>}
    {leadsAway(can.filter((row) => ticked.has(row.name)), look.domain) && <p className="text-sm" data-testid="old-forwards-away">Mail passed on to another provider still shows the original sender, so a provider with strict checks, such as Gmail, may put it in spam or refuse it, and nobody is told.</p>}
    {problem && <ProblemAlert problem={problem} testId="old-forwards-problem" />}
    {progress && <div className="flex flex-col gap-2" data-testid="old-forwards-progress">
      <p role="status" className="text-sm">Making them: {progress.done} of {progress.total} {progress.done === 1 ? "is" : "are"} here. Keep this page open.</p>
      <Progress value={progress.done} max={progress.total} aria-label="Forwarders made" />
    </div>}
    {check && <p className="text-sm text-destructive" data-testid="old-forwards-check">{check}</p>}
    {can.length > 0 && <div><BusyButton type="button" variant={first ? "default" : "outline"} busy={making} busyLabel="Making them…" disabled={busy || check !== ""} onClick={make} data-testid="old-forwards-make">Make them here</BusyButton></div>}
    {extra.length > 0 && <div className="flex flex-col gap-1 text-sm" data-testid="old-forwards-extra">
      <p className="font-medium">What does not come along</p>
      <ul className="flex list-disc flex-col gap-1 ps-5 marker:text-muted-foreground">{extra.map((words) => <li key={words} className="wrap-anywhere">{words}</li>)}</ul>
    </div>}
  </section>;
}
