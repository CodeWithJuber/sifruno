import { Link } from "@tanstack/react-router";
import { ChevronRight, Info } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { contactView, hasWayToReach } from "@/lib/host-contact";
import { emailPage, emailViewFor } from "@/lib/email-page";
import type { EmailBlock } from "@/lib/email-page";
import { useShell } from "@/shell/context";
import { HostContactLines } from "@/shell/HostContact";

// Email: what this panel does for email today and where a customer's email
// lives. Sifruno hosts no mailboxes yet, so the page explains and offers no
// control. A customer (or an admin viewing as one) reads the customer's
// view; an admin the host's side. The words are lib/email-page.ts; this
// file is layout.

function Block({ block }: { block: EmailBlock }) {
  const { hostContact } = useShell();
  switch (block.kind) {
    case "p":
      return <p className="text-sm text-foreground wrap-anywhere" data-testid={block.testId}>{block.text}</p>;
    case "list":
      return <div className="flex flex-col gap-2" data-testid={block.testId}>
        <p className="text-sm text-foreground">{block.lead}</p>
        <ul role="list" className="flex list-disc flex-col gap-1 ps-6 text-sm text-foreground marker:text-muted-foreground">
          {block.items.map((item) => <li key={item} className="wrap-anywhere">{item}</li>)}
        </ul>
      </div>;
    case "contact":
      return <HostContactLines view={contactView(hostContact)} testId="email-host" className="rounded-lg border border-border bg-card p-4 text-sm" />;
    case "link":
      return <Link to={block.to} hash={block.hash} className="inline-flex w-fit items-center gap-1 text-sm font-medium text-primary underline-offset-4 hover:underline" data-testid={block.testId}>
        {block.text}<ChevronRight className="size-4 shrink-0 rtl:rotate-180" aria-hidden="true" />
      </Link>;
  }
}

export function Email() {
  const { viewer, hostContact } = useShell();
  const view = contactView(hostContact);
  const page = emailPage(emailViewFor(viewer.restricted), { name: view.name, reachable: hasWayToReach(view) });
  return <div className="flex max-w-3xl min-w-0 flex-col gap-8" data-testid="email-page" data-view={page.view}>
    <Alert variant="info" data-testid="email-lead">
      <Info aria-hidden="true" />
      <AlertTitle>{page.lead.title}</AlertTitle>
      <AlertDescription className="text-foreground">{page.lead.text}</AlertDescription>
    </Alert>
    {page.sections.map((section) => <section key={section.id} id={section.id} aria-labelledby={`${section.id}-heading`} className="flex scroll-mt-20 flex-col gap-3" data-testid={section.id}>
      <h2 id={`${section.id}-heading`}>{section.heading}</h2>
      {section.blocks.map((block, i) => <Block key={i} block={block} />)}
    </section>)}
  </div>;
}
