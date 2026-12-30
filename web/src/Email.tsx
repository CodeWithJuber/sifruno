import { useEffect, useState } from "react";
import type { ReactNode } from "react";
import { Link } from "@tanstack/react-router";
import { ChevronRight } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { SettingRows } from "@/components/setting-row";
import { buttonVariants } from "@/components/ui/button";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldLabel } from "@/components/ui/field";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { linkedTo } from "@/email/parts";
import { WebsiteEmailPanel } from "@/email/WebsiteEmailPanel";
import { contactView, getHostContact, readRoute } from "@/lib/host-contact";
import { emailPage, emailViewFor, hostFactsOf } from "@/lib/email-page";
import type { ContactRead, EmailBlock } from "@/lib/email-page";
import type { ContactView } from "@/lib/host-contact";
import { getWebsiteEmail } from "@/lib/website-email-api";
import type { WebsiteEmail } from "@/lib/website-email-api";
import { listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { HostContactLines } from "@/shell/HostContact";
import { useRead } from "@/websites/state";

// Email. On a server that hosts it (install.sh --email): the chosen
// website's mailboxes, mail program settings and DNS records
// (email/WebsiteEmailPanel.tsx). On one that does not: the page that says
// where a customer's email lives, in the customer's view or the host's side
// of it; those words are lib/email-page.ts. This file picks between them.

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
      return <HostContactLines view={contact} testId="email-host" className="text-sm" />;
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

// The explaining page of a server that hosts no email, or one section of it
// (only) as a card.
function Explaining({ only }: { only?: string }) {
  const { viewer } = useShell();
  const read = useContactRead();
  const page = emailPage(emailViewFor(viewer.restricted), hostFactsOf(read));
  const contact = read.state === "read" ? read.view : {};
  useHashScroll();
  return <div className="flex min-w-0 flex-col gap-4" data-testid="email-explaining">
    {!only && <div className="flex max-w-prose flex-col gap-1" data-testid="email-lead">
      <h2>{page.lead.title}</h2>
      <p className="text-sm">{page.lead.text}</p>
    </div>}
    <SettingRows>
      {page.sections.filter((section) => !only || section.id === only).map((section) => <section key={section.id} id={section.id} aria-labelledby={`${section.id}-heading`} className="flex scroll-mt-20 flex-col gap-2 py-4" data-testid={section.id}>
        <h2 id={`${section.id}-heading`} className="text-sm font-medium">{section.heading}</h2>
        <Disclosure label={<>Show<span className="sr-only"> {section.heading}</span></>} open={linkedTo(section.id)} bodyClassName="gap-3 text-foreground">
          {section.blocks.map((block, i) => <Block key={i} block={block} contact={contact} />)}
        </Disclosure>
      </section>)}
    </SettingRows>
  </div>;
}

// A link to one of the page's sections (/email#email-website) arrives before
// the section does: go there once it is shown.
function useHashScroll() {
  useEffect(() => {
    const id = window.location.hash.slice(1);
    if (id) document.getElementById(id)?.scrollIntoView();
  }, []);
}

const loading = <div aria-busy="true" className="flex flex-col gap-3" data-testid="email-loading">
  <span className="sr-only">Loading email…</span>
  <Skeleton className="h-10 w-full max-w-xs" />
  <Skeleton className="h-40 w-full" />
</div>;

// One website's email: read here, keyed by the website so that nothing of
// one website is shown under another.
// chooser is left out where the server hosts no email: there the page is
// about the server, not one website.
function ForWebsite({ accountId, chooser }: { accountId: string; chooser: ReactNode }) {
  const read = useRead<WebsiteEmail>("email", (signal) => getWebsiteEmail(accountId, { signal }), "This website's email could not be loaded.");
  if (read.data && !read.data.available) return <Explaining />;
  return <>
    {(read.data || read.problem) && chooser}
    {read.problem && <ProblemAlert problem={read.problem} onRetry={read.retry} testId="email-problem" />}
    {read.data ? <Managed email={read.data} replace={read.replace} reload={read.retry} /> : !read.problem && loading}
  </>;
}

// While a website's email is off, its mail lives elsewhere: how to keep it
// arriving when the domain points here stays on the page, where the DNS help
// on Domains and SSL links to it (lib/dns-help.ts).
function Managed({ email, replace, reload }: { email: WebsiteEmail; replace: (next: WebsiteEmail) => void; reload: () => void }) {
  const { viewer } = useShell();
  useHashScroll();
  return <>
    <WebsiteEmailPanel email={email} replace={replace} reload={reload} />
    {!email.hosted && <Explaining only={viewer.restricted ? "email-dns" : "email-dns-admin"} />}
  </>;
}

export function Email({ site, onSite }: { site: string; onSite: (accountId: string) => void }) {
  const { viewer } = useShell();
  const sites = useRead<Website[]>(undefined, (signal) => listWebsites({ signal }), "Your websites could not be loaded.");
  // A website whose delete is half done has no email to show.
  const list = sites.data?.filter((w) => w.state !== "partly_deleted");
  const chosen = list?.find((w) => w.account_id === site) ?? list?.[0];
  return <div className="flex max-w-3xl min-w-0 flex-col gap-4" data-testid="email-page" data-view={emailViewFor(viewer.restricted)}>
    {sites.problem && <ProblemAlert problem={sites.problem} onRetry={sites.retry} testId="email-sites-problem" />}
    {!list && !sites.problem && loading}
    {list && !chosen && <Empty className="border" data-testid="email-no-website">
      <EmptyHeader>
        <EmptyTitle level={2}>No website yet</EmptyTitle>
        <EmptyDescription>Email needs a website's domain. {viewer.restricted ? "Your host has not given this login a website." : "Make a website first."}</EmptyDescription>
      </EmptyHeader>
      {!viewer.restricted && <Link to="/websites/new" className={buttonVariants()}>New website</Link>}
    </Empty>}
    {chosen && <ForWebsite key={chosen.account_id} accountId={chosen.account_id} chooser={list && list.length > 1 && <Field className="max-w-sm">
      <FieldLabel htmlFor="email-site">Website</FieldLabel>
      <NativeSelect id="email-site" className="w-full" value={chosen.account_id} onChange={(e) => onSite(e.target.value)} data-testid="email-site">
        {list.map((w) => <NativeSelectOption key={w.account_id} value={w.account_id}>{w.domain}</NativeSelectOption>)}
      </NativeSelect>
    </Field>} />}
  </div>;
}
