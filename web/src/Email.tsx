import { useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import { ChevronRight, Info } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { contactView, getHostContact, readRoute } from "@/lib/host-contact";
import { emailPage, emailViewFor, hostFactsOf } from "@/lib/email-page";
import type { ContactRead, EmailBlock } from "@/lib/email-page";
import type { ContactView } from "@/lib/host-contact";
import { useShell } from "@/shell/context";
import { HostContactLines } from "@/shell/HostContact";

// Email: what this panel does for email today and where a customer's email
// lives. Sifruno hosts no mailboxes yet, so the page explains and offers no
// control. A customer (or an admin viewing as one) reads the customer's
// view; an admin the host's side. The words are lib/email-page.ts; this
// file is layout.

function Block({ block, contact }: { block: EmailBlock; contact: ContactView }) {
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
      return <HostContactLines view={contact} testId="email-host" className="rounded-lg border border-border bg-card p-4 text-sm" />;
    case "link":
      return <Link to={block.to} hash={block.hash} className="inline-flex w-fit items-center gap-1 text-sm font-medium text-primary underline-offset-4 hover:underline" data-testid={block.testId}>
        {block.text}<ChevronRight className="size-4 shrink-0 rtl:rotate-180" aria-hidden="true" />
      </Link>;
  }
}

// The host's contact as this page knows it. The shell reads it once per
// session but keeps no word of a read in progress or one that failed (both
// leave it unset), so while the shell has none this page reads it itself,
// and says nothing about whether one is set until a read succeeds.
function useContactRead(): ContactRead<ContactView> {
  const { hostContact, viewer } = useShell();
  const allowed = viewer.can(readRoute);
  const [own, setOwn] = useState<ContactRead<ContactView>>({ state: "loading" });
  useEffect(() => {
    if (hostContact || !allowed) return;
    const controller = new AbortController();
    setOwn({ state: "loading" });
    getHostContact({ signal: controller.signal })
      .then((record) => setOwn({ state: "read", view: contactView(record) }))
      .catch(() => { if (!controller.signal.aborted) setOwn({ state: "failed" }); });
    return () => controller.abort();
  }, [hostContact, allowed]);
  if (hostContact) return { state: "read", view: contactView(hostContact) };
  return allowed ? own : { state: "failed" };
}

export function Email() {
  const { viewer } = useShell();
  const read = useContactRead();
  const page = emailPage(emailViewFor(viewer.restricted), hostFactsOf(read));
  const contact = read.state === "read" ? read.view : {};
  return <div className="flex max-w-3xl min-w-0 flex-col gap-8" data-testid="email-page" data-view={page.view}>
    <Alert variant="info" data-testid="email-lead">
      <Info aria-hidden="true" />
      <AlertTitle>{page.lead.title}</AlertTitle>
      <AlertDescription className="text-foreground">{page.lead.text}</AlertDescription>
    </Alert>
    {page.sections.map((section) => <section key={section.id} id={section.id} aria-labelledby={`${section.id}-heading`} className="flex scroll-mt-20 flex-col gap-3" data-testid={section.id}>
      <h2 id={`${section.id}-heading`}>{section.heading}</h2>
      {section.blocks.map((block, i) => <Block key={i} block={block} contact={contact} />)}
    </section>)}
  </div>;
}
