import { useEffect, useId, useState } from "react";
import type { FormEvent } from "react";
import { Link } from "@tanstack/react-router";
import { Check, LoaderCircle } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Skeleton } from "@/components/ui/skeleton";
import { CustomersApiError, listCustomers, maxWebsites, setCustomerWebsites } from "@/lib/customers-api";
import type { CustomerLogin } from "@/lib/customers-api";
import { resellerLine } from "@/lib/resellers";
import { customerChanges, fixedChoice, loginsOfWebsite } from "@/lib/website-customers";
import { useRetry } from "@/hooks/use-retry";

// Which customer logins can open one website, changed from its page. It
// saves each login's websites with the call the Customers page uses, and
// says the same before it does.

function problemFrom(error: unknown, what: string): Problem {
  if (error instanceof CustomersApiError) return { what: error.message, why: error.why, next: error.next, technical: error.technical, status: error.status };
  return { what, why: "Something unexpected went wrong in the panel.", next: "Reload the page and try again.", technical: error instanceof Error ? error.name : "unknown error", status: 0 };
}

export function ChangeCustomersDialog({ open, onOpenChange, websiteId, domain, onSaved }: {
  open: boolean; onOpenChange: (open: boolean) => void; websiteId: string; domain: string;
  // Something was saved, all of it or part.
  onSaved: (all: boolean) => void;
}) {
  return <Dialog open={open} onOpenChange={onOpenChange}>
    <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="change-customers-dialog">
      <ChangeCustomers websiteId={websiteId} domain={domain} onSaved={onSaved} onClose={() => onOpenChange(false)} />
    </DialogContent>
  </Dialog>;
}

function ChangeCustomers({ websiteId, domain, onSaved, onClose }: { websiteId: string; domain: string; onSaved: (all: boolean) => void; onClose: () => void }) {
  const id = useId();
  const [logins, setLogins] = useState<CustomerLogin[]>();
  const [had, setHad] = useState<ReadonlySet<string>>(new Set());
  const [picked, setPicked] = useState<ReadonlySet<string>>(new Set());
  const { attempt, retry, settle } = useRetry();
  const [busy, setBusy] = useState(false);
  // Why the logins could not be read, and why a save failed.
  const [unread, setUnread] = useState<Problem>();
  const [problem, setProblem] = useState<Problem>();
  useEffect(() => {
    const controller = new AbortController();
    listCustomers({ signal: controller.signal }).then(
      (list) => {
        const now = new Set(loginsOfWebsite(list.items, websiteId));
        setLogins([...list.items].sort((a, b) => a.username.localeCompare(b.username)));
        // A failed save reads again; what it said stays on screen.
        setHad(now); setPicked(now); setUnread(undefined); settle();
      },
      (error: unknown) => { if (!controller.signal.aborted) { setUnread(problemFrom(error, "The customer logins could not be read.")); settle(); } },
    );
    return () => controller.abort();
  }, [websiteId, attempt, settle]);

  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || !logins) return;
    setBusy(true); setProblem(undefined);
    const saved: string[] = [];
    try {
      const now = (await listCustomers()).items;
      for (const change of customerChanges(now, websiteId, had, picked)) {
        await setCustomerWebsites(change.username, change.websites);
        saved.push(change.username);
      }
      if (saved.length) onSaved(true);
      onClose();
    } catch (error) {
      const failed = problemFrom(error, "The customers were not changed.");
      setProblem(saved.length ? { ...failed, why: `${failed.why} The change for ${saved.join(" and ")} was saved before this.` } : failed);
      if (saved.length) { onSaved(false); void retry(); }
      setBusy(false);
    }
  };

  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid="change-customers-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Customers of <bdi translate="no">{domain}</bdi></DialogTitle>
      <DialogDescription className="text-start">Each ticked customer login can open this website. The change applies to the customer's next click.</DialogDescription>
    </DialogHeader>
    {!logins && !unread && <div aria-busy="true"><span className="sr-only">Loading the customer logins…</span><Skeleton className="h-12 w-full" /></div>}
    {logins && logins.length === 0 && <div className="text-sm text-foreground">There is no customer login yet. <Link to="/customers" className="text-primary underline underline-offset-4 hover:decoration-2">Make one on Customers</Link>.</div>}
    {logins && logins.length > 0 && <div className="grid max-h-64 gap-1 overflow-y-auto rounded-lg border border-border p-2" role="group" aria-label="Customer logins">
      {logins.map((login) => {
        const fixed = fixedChoice(login, websiteId, maxWebsites);
        const reseller = resellerLine(login, logins);
        return <label key={login.username} className="flex min-h-9 cursor-pointer items-center gap-2 rounded-lg px-2 py-1 text-sm text-foreground hover:bg-muted pointer-coarse:min-h-11">
          <Checkbox checked={picked.has(login.username)} disabled={busy || fixed !== ""} aria-describedby={fixed ? `${id}-${login.username}` : undefined} data-testid="pick-customer" data-username={login.username}
            onCheckedChange={(checked) => setPicked((before) => { const next = new Set(before); if (checked) next.add(login.username); else next.delete(login.username); return next; })} />
          <span className="flex min-w-0 flex-col">
            <bdi className="wrap-anywhere" translate="no">{login.username}</bdi>
            {reseller && <span className="text-xs text-muted-foreground wrap-anywhere" data-testid="pick-customer-reseller">{reseller}</span>}
            {fixed && <span id={`${id}-${login.username}`} className="text-xs text-muted-foreground wrap-anywhere" data-testid="pick-customer-why">
              {fixed === "only" ? "This is the login's only website. To take it away, remove the login on Customers." : `This login already has ${maxWebsites} websites, the most one can have.`}
            </span>}
          </span>
        </label>;
      })}
    </div>}
    {!logins && unread && <ProblemAlert problem={unread} testId="change-customers-problem" onRetry={retry} />}
    {problem && <ProblemAlert problem={problem} testId="change-customers-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onClose}>Cancel</Button>
      <Button type="submit" disabled={busy || !logins || logins.length === 0} data-testid="confirm-customers">
        {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Check aria-hidden="true" data-icon="inline-start" />}
        {busy ? "Saving…" : "Save customers"}
      </Button>
    </DialogFooter>
  </form>;
}
