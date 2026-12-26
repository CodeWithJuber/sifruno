import { useCallback, useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { ExternalLink, LifeBuoy, LoaderCircle, Mail, Phone, RefreshCw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import { contactFields, contactProblems, contactView, emptyValues, fieldLabel, getHostContact, hasContact, HostContactError, maxBytes, sameValues, saveHostContact, trimValues, valuesOf, whatFailed } from "@/lib/host-contact";
import type { ContactField, ContactValues, ContactView, HostContact } from "@/lib/host-contact";
import { hostLabel } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";
import { cn } from "cn";

// The host's name and support contact: the lines a customer sees (on its
// Home and at the foot of its menu) and the admin's form on Settings, Your
// business. The checks, the links and the requests are lib/host-contact.ts;
// this file is layout.

// The name and the ways to reach the host, each a link: email opens the
// mail program, phone dials, the support page opens in a new tab. Only the
// parts contactView passed are here, so nothing is empty or a broken link.
// The name and addresses are the host's own text: not translated, and kept
// in their own direction in a right-to-left page.
export function HostContactLines({ view, testId, tone = "page", className }: { view: ContactView; testId: string; tone?: "page" | "sidebar"; className?: string }) {
  const link = tone === "sidebar"
    ? "text-sidebar-foreground underline-offset-4 hover:underline"
    : "text-primary underline-offset-4 hover:underline";
  const icon = tone === "sidebar" ? "text-sidebar-muted-foreground" : "text-muted-foreground";
  const row = "flex min-w-0 items-start gap-2";
  return <div className={cn("flex min-w-0 flex-col gap-1.5", className)} data-testid={testId}>
    {view.name && <p className={cn("min-w-0 font-medium wrap-anywhere", tone === "sidebar" ? "text-sidebar-foreground" : "text-foreground")} data-testid={`${testId}-name`}><bdi translate="no">{view.name}</bdi></p>}
    {(view.email || view.phone || view.url) && <ul role="list" className="flex min-w-0 flex-col gap-1">
      {view.email && <li className={row}><Mail className={cn("mt-0.5 size-4 shrink-0", icon)} aria-hidden="true" />
        <a href={view.email.href} className={cn("min-w-0 wrap-anywhere", link)} data-testid={`${testId}-email`}><span className="sr-only">Email </span><bdi translate="no">{view.email.text}</bdi></a></li>}
      {view.phone && <li className={row}><Phone className={cn("mt-0.5 size-4 shrink-0", icon)} aria-hidden="true" />
        <a href={view.phone.href} className={cn("min-w-0 wrap-anywhere tabular-nums", link)} data-testid={`${testId}-phone`}><span className="sr-only">Call </span><bdi translate="no" dir="ltr">{view.phone.text}</bdi></a></li>}
      {view.url && <li className={row}><ExternalLink className={cn("mt-0.5 size-4 shrink-0 rtl:-scale-x-100", icon)} aria-hidden="true" />
        <a href={view.url.href} target="_blank" rel="noopener noreferrer" className={cn("min-w-0 wrap-anywhere", link)} data-testid={`${testId}-url`}>
          Support page<span className="sr-only"> (opens in a new tab)</span></a></li>}
    </ul>}
  </div>;
}

// The foot of a customer's menu, on every page: who the host is and how to
// reach them. Nothing at all when the admin set nothing (or it could not
// be read): the menu then looks as it did.
export function SidebarHostContact({ contact }: { contact: HostContact | undefined }) {
  const view = contactView(contact);
  if (!hasContact(view)) return null;
  return <section aria-labelledby="sidebar-host-heading" className="flex min-w-0 flex-col gap-1.5 rounded-lg px-2 py-2 text-xs" data-testid="sidebar-host-contact">
    <h2 id="sidebar-host-heading" className="flex items-center gap-2 text-xs font-medium text-sidebar-muted-foreground"><LifeBuoy className="size-4 shrink-0" aria-hidden="true" />Your host</h2>
    <HostContactLines view={view} tone="sidebar" testId="sidebar-host" />
  </section>;
}

// The host's lines for a customer's Home, under its "Your host" heading;
// nothing when none is set.
export function HomeHostContact({ className }: { className?: string }) {
  const { hostContact } = useShell();
  const view = contactView(hostContact);
  if (!hasContact(view)) return null;
  return <HostContactLines view={view} testId="customer-host" className={cn("text-sm", className)} />;
}

// ---- The admin's form -------------------------------------------------------

const hints: Record<ContactField, string> = {
  name: `As your customers know you. Up to ${maxBytes.name} letters; fewer in scripts such as Arabic or Hindi.`,
  email: "Where customers write for help, such as support@example.com.",
  phone: "Digits, spaces and + - ( ) . only.",
  url: "Your help or contact page, an https:// address.",
};
const inputType: Record<ContactField, string> = { name: "text", email: "email", phone: "tel", url: "url" };
const autoComplete: Record<ContactField, string> = { name: "organization", email: "email", phone: "tel", url: "url" };

// Settings, Your business: the four fields, what a customer will see as it
// is typed, and Save. A field's problem shows once it was changed and left,
// or on Save; a stale save offers to load what is saved now.
export function YourBusiness() {
  const ids = useId();
  const { viewer, setHostContact } = useShell();
  const load = useCallback((signal: AbortSignal) => getHostContact({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<HostContact>(undefined, load, whatFailed.read);
  const [values, setValues] = useState<ContactValues>(emptyValues);
  const [shown, setShown] = useState<Partial<Record<ContactField, boolean>>>({});
  const [serverWhy, setServerWhy] = useState<{ field: ContactField; why: string; value: string }>();
  const [stale, setStale] = useState(false);
  const change = useChange<"save">();
  const refs = useRef<Partial<Record<ContactField, HTMLInputElement | null>>>({});
  // The form takes what is saved when it loads, after a save, and when the
  // admin asks for it after a stale save; a refresh keeps what is typed.
  const adopt = useRef(true);
  // The revision those values had. A save names it, not the newest one read:
  // another admin's save, seen by a refresh while this form was changed, is
  // then refused as changed meanwhile instead of being written over.
  const from = useRef(0);
  const saved = data ? valuesOf(data) : emptyValues;
  const dirty = !sameValues(values, saved);
  useEffect(() => {
    if (!data || (!adopt.current && dirty)) return;
    adopt.current = false;
    from.current = data.revision;
    setValues(valuesOf(data));
    setShown({});
    // Only a new answer decides; typing does not.
  }, [data]);

  const trimmed = trimValues(values);
  const problems = contactProblems(trimmed);
  const why = (field: ContactField) => (serverWhy?.field === field && values[field] === serverWhy.value ? serverWhy.why : "") || (shown[field] ? problems[field] ?? "" : "");
  const preview = contactView(trimmed);
  const savedView = contactView(data);

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (change.busy || !data) return;
    setValues(trimmed);
    setShown({ name: true, email: true, phone: true, url: true });
    setServerWhy(undefined);
    setStale(false);
    const first = contactFields.find((field) => problems[field]);
    if (first) { refs.current[first]?.focus(); return; }
    let refused: ContactField | undefined;
    const ok = await change.run("save", whatFailed.save, async () => {
      try {
        return await saveHostContact(trimmed, from.current, viewer.session?.csrf_token ?? "");
      } catch (error) {
        if (error instanceof HostContactError) {
          if (error.field) { refused = error.field; setServerWhy({ field: error.field, why: error.why, value: trimmed[error.field] }); }
          setStale(error.stale);
        }
        throw error;
      }
    }, (record) => {
      adopt.current = true;
      replace(record);
      setHostContact(record);
      return hasContact(contactView(record)) ? `Saved. Customers now see ${hostLabel(record.name)} and how to reach you.` : "Saved. Customers see “your host”, without a name or contact.";
    });
    // The field the server refused, once the form is enabled again.
    if (!ok && refused) { const field = refused; window.requestAnimationFrame(() => refs.current[field]?.focus()); }
  };
  const loadSaved = () => { adopt.current = true; change.reset(); setStale(false); retry(); };

  const failure = change.failed("save");
  const notice = change.said("save");
  return <section id="your-business" aria-labelledby="your-business-heading" className="flex scroll-mt-20 flex-col gap-3" data-testid="your-business">
    <div>
      <h2 id="your-business-heading" tabIndex={-1} className="outline-none">Your business</h2>
      <div className="mt-1 text-sm text-muted-foreground">Your customers see this as their host: on their Home and at the foot of their menu, on every page.</div>
    </div>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="your-business-problem" />}
    {!data && !problem && <div className="flex flex-col gap-3" role="status" aria-label="Loading your business details…"><Skeleton className="h-9 w-full max-w-md" /><Skeleton className="h-9 w-full max-w-md" /></div>}
    {data && <>
      {!hasContact(savedView) && <p className="text-sm text-foreground" data-testid="your-business-not-set">Nothing is set yet: customers see “your host”, without a name or contact.</p>}
      <div className="grid min-w-0 items-start gap-6 lg:grid-cols-[minmax(0,1fr)_18rem]">
        <form className="flex min-w-0 flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate data-testid="your-business-form">
          <FieldGroup className="gap-4">
            {contactFields.map((field) => {
              const message = why(field);
              return <Field key={field} data-invalid={message ? true : undefined}>
                <FieldLabel htmlFor={`${ids}-${field}`}>{fieldLabel[field]}</FieldLabel>
                <Input ref={(node) => { refs.current[field] = node; }} id={`${ids}-${field}`} type={inputType[field]} autoComplete={autoComplete[field]} spellCheck={false}
                  dir={field === "name" ? "auto" : "ltr"} value={values[field]} disabled={Boolean(change.busy)}
                  aria-invalid={message ? true : undefined} aria-describedby={[`${ids}-${field}-hint`, message ? `${ids}-${field}-error` : ""].filter(Boolean).join(" ")}
                  onChange={(event) => { const value = event.target.value; setValues((v) => ({ ...v, [field]: value })); }}
                  onBlur={() => { if (values[field]) setShown((s) => ({ ...s, [field]: true })); }}
                  data-testid={`your-business-${field}`} />
                <FieldDescription id={`${ids}-${field}-hint`}>{hints[field]}</FieldDescription>
                {message && <FieldError id={`${ids}-${field}-error`} data-testid={`your-business-${field}-error`}><span className="sr-only">Error: </span>{message}</FieldError>}
              </Field>;
            })}
          </FieldGroup>
          {failure && !serverWhy && <ProblemAlert problem={failure} testId="your-business-save-problem">
            {stale && <Button type="button" variant="outline" size="sm" onClick={loadSaved} data-testid="your-business-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
          </ProblemAlert>}
          {stale && <p className="text-sm text-muted-foreground" data-testid="your-business-stale-hint">Loading what is saved replaces what you typed here.</p>}
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <Button type="submit" disabled={Boolean(change.busy)} focusableWhenDisabled data-testid="your-business-save">
              {change.busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" /> : null}{change.busy ? "Saving…" : "Save"}
            </Button>
            <p role="status" className="min-w-0 text-sm wrap-anywhere text-muted-foreground" data-testid="your-business-status">{notice || (dirty ? "Not saved yet." : "")}</p>
          </div>
        </form>
        <aside aria-labelledby="your-business-preview-heading" className="min-w-0 rounded-lg border border-border bg-card p-4" data-testid="your-business-preview">
          <h3 id="your-business-preview-heading" className="text-sm font-medium text-muted-foreground">What your customers see</h3>
          <div className="mt-3 flex flex-col gap-2 rounded-lg border border-border bg-background p-3 text-sm">
            <h4 className="flex items-center gap-2 text-sm font-medium text-foreground"><LifeBuoy className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />Your host</h4>
            {hasContact(preview)
              ? <HostContactLines view={preview} testId="your-business-preview-lines" />
              : <p className="text-muted-foreground" data-testid="your-business-preview-empty">No name or contact: the panel says “your host”.</p>}
          </div>
        </aside>
      </div>
    </>}
  </section>;
}
