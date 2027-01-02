import { useId, useRef, useState } from "react";
import type { FocusEvent, FormEvent, RefObject } from "react";
import { Link } from "@tanstack/react-router";
import { cn } from "cn";
import { Check, Copy, LoaderCircle, Plus } from "lucide-react";
import { Disclosure } from "@/components/disclosure";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { EmailSetupLink } from "@/components/email-setup-link";
import { PanelTrustNote } from "@/components/panel-trust-note";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { formatDateTime } from "@/lib/format";
import { peopleLine } from "@/lib/customer-people";
import { checkEmail, checkName, checkWebsites, maxWebsites, profileOf, setupLinkURL } from "@/lib/customers-api";
import { setupLinkWords } from "@/lib/new-customer";
import { copyOutcome, setupMessage } from "@/lib/setup-welcome";
import type { CustomerLogin, CustomerSetupLink } from "@/lib/customers-api";
import { changeableWebsites, unownedWords, websitesCount, websitesToSend } from "@/lib/people";
import type { LoginWebsites } from "@/lib/people";
import { customersStay, customersUnder, offWords, onlyResellersWebsites, resellerFirst, withCustomer } from "@/lib/resellers";
import { stateFact } from "@/lib/website-view";
import type { Website } from "@/lib/websites-api";
import { useShell } from "@/shell/context";
import { makesWebsites } from "@/lib/auth-api";

import { useMine, panel, inlineLink } from "@/customers/common";
import type { Change, Profile, Outcome } from "@/customers/common";

// The forms of a customer login, in the dialogs of the Customers list and of
// one customer's page.

// ---- Pieces -----------------------------------------------------------------

// The websites a login may reach, as checkboxes. In the New customer job
// each line also says who the website already opens for (noteOf). none: what
// to say when there is no website to choose, for a reseller's customer.
export function WebsitePicker({ sites, selected, onChange, error, noteOf, legend = "Websites", none }: { sites: readonly Website[]; selected: readonly string[]; onChange: (next: string[]) => void; error?: string; noteOf?: (id: string) => string; legend?: string; none?: string }) {
  const id = useId();
  const mine = useMine();
  const { viewer } = useShell();
  if (sites.length === 0 && none) return <div className="text-sm wrap-anywhere text-foreground" data-testid="no-website-to-pick">{none}</div>;
  if (sites.length === 0 && mine && !makesWebsites(viewer.session)) return <div className="text-sm text-foreground">You have no website to give them. Ask your host for one.</div>;
  if (sites.length === 0) return <div className="flex flex-col items-start gap-2 text-sm text-foreground">
    <span>Create the customer's website first, then give this login access to it.</span>
    <Link to="/websites/new" className={cn(buttonVariants({ variant: "outline", size: "sm" }))}><Plus aria-hidden="true" data-icon="inline-start" />New website</Link>
  </div>;
  return <FieldSet className="gap-2" aria-describedby={error ? `${id}-error` : undefined} aria-invalid={error ? true : undefined} data-invalid={error ? true : undefined}>
    <FieldLegend variant="label" className={legend === "Websites" ? undefined : "sr-only"}>{legend}</FieldLegend>
    <div className="grid max-h-56 grid-cols-[minmax(0,1fr)] overflow-y-auto rounded-lg border border-border p-1">
      {sites.map((site) => <label key={site.account_id} className="flex min-h-9 cursor-pointer items-center gap-2 rounded-lg px-2 py-1 text-sm text-foreground hover:bg-muted pointer-coarse:min-h-11">
        <Checkbox name="websites" value={site.account_id} checked={selected.includes(site.account_id)} data-testid="pick-website" data-domain={site.domain}
          onCheckedChange={(checked) => onChange(checked ? [...selected, site.account_id] : selected.filter((value) => value !== site.account_id))} />
        <span className="flex min-w-0 flex-col">
          <bdi className="wrap-anywhere" translate="no">{site.domain}</bdi>
          {noteOf?.(site.account_id) && <span className="text-xs text-muted-foreground wrap-anywhere" data-testid="pick-website-note">{noteOf(site.account_id)}</span>}
        </span>
      </label>)}
    </div>
    {error && <FieldError id={`${id}-error`}>{error}</FieldError>}
  </FieldSet>;
}

export type ProfileErrors = { name?: string; email?: string };

// A field left for its form's own submit button is not checked on the way:
// the submit checks it, and an error shown (or cleared) now would move the
// button between press and release, so the press would do nothing.
export const leftForSubmit = (event: FocusEvent<HTMLInputElement>) => {
  const next = event.relatedTarget;
  return next instanceof HTMLButtonElement && next.type === "submit" && next.form === event.currentTarget.form;
};

// The name and contact email the admin keeps for a login: both optional and
// for the admin's records. The customer never sees them, and the panel writes
// to the address only when the admin emails a setup link. Each is checked
// when it is left and on submit. New customer and Edit name and email share
// them. mine: a reseller's own customer, whom the host sees too.
export function ProfileFields({ id, mine, profile, errors, onChange, onErrors, nameRef, emailRef }: {
  id: string; mine: boolean; profile: Profile; errors: ProfileErrors;
  onChange: (next: Profile) => void; onErrors: (next: ProfileErrors) => void;
  nameRef: RefObject<HTMLInputElement | null>; emailRef: RefObject<HTMLInputElement | null>;
}) {
  return <>
    <Field data-invalid={errors.name ? true : undefined}>
      <FieldLabel htmlFor={`${id}-name`}>Name (optional)</FieldLabel>
      <FieldDescription id={`${id}-name-hint`} className="text-start">The person or business.</FieldDescription>
      <Input id={`${id}-name`} name="name" ref={nameRef} value={profile.name} autoComplete="off" spellCheck={false} translate="no" dir="auto"
        aria-invalid={errors.name ? true : undefined} aria-describedby={errors.name ? `${id}-name-hint ${id}-name-error` : `${id}-name-hint`}
        onBlur={(event) => { if (!leftForSubmit(event)) onErrors({ ...errors, name: checkName(profile.name) }); }}
        onChange={(event) => { const name = event.target.value; onChange({ ...profile, name }); if (errors.name) onErrors({ ...errors, name: checkName(name) }); }} data-testid="customer-name" />
      {errors.name && <FieldError id={`${id}-name-error`} data-testid="customer-name-error">{errors.name}</FieldError>}
    </Field>
    <Field data-invalid={errors.email ? true : undefined}>
      <FieldLabel htmlFor={`${id}-email`}>Contact email (optional)</FieldLabel>
      <FieldDescription id={`${id}-email-hint`} className="text-start">{mine ? "For your records. Your host can see it; your customer cannot." : "For your records. The panel writes to it when you email a setup link or the answer to a request, and about disk space and failed cron jobs if you turn those on in Settings, Alerts."}</FieldDescription>
      {/* type="text": an email field would change an address with a non-Latin domain before it is saved. */}
      <Input id={`${id}-email`} name="email" type="text" inputMode="email" ref={emailRef} value={profile.email} autoComplete="off" autoCapitalize="none" spellCheck={false} translate="no"
        aria-invalid={errors.email ? true : undefined} aria-describedby={errors.email ? `${id}-email-hint ${id}-email-error` : `${id}-email-hint`}
        onBlur={(event) => { if (!leftForSubmit(event)) onErrors({ ...errors, email: checkEmail(profile.email) }); }}
        onChange={(event) => { const email = event.target.value; onChange({ ...profile, email }); if (errors.email) onErrors({ ...errors, email: checkEmail(email) }); }} data-testid="customer-email" />
      {errors.email && <FieldError id={`${id}-email-error`} data-testid="customer-email-error">{errors.email}</FieldError>}
    </Field>
  </>;
}

// One copy button's result, for the role="status" region beside it. The
// button stays enabled so a failed copy can be retried; refused() makes the
// text ready for the keyboard and says where it is. The same words twice
// in a row are announced again.
function useCopy() {
  const [message, setMessage] = useState("");
  const [failed, setFailed] = useState(false);
  const last = useRef("");
  const copy = async (text: string, refused: () => string) => {
    let next: string;
    try { await navigator.clipboard.writeText(text); next = copyOutcome(true, ""); setFailed(false); }
    catch { next = refused(); setFailed(true); }
    if (next === last.current) next += " ";
    last.current = next;
    setMessage("");
    requestAnimationFrame(() => setMessage(next));
  };
  return { message, failed, copy };
}

// The link, shown once, inside the dialog that made it, with a ready-to-send
// message around it (setupMessage). Each copy result goes to its own
// role="status" region; if the clipboard is refused, the link (or the
// message, shown for it) is selected for the keyboard. Either leaves the
// panel by copy, or in an email the panel sends when the admin asks
// (EmailSetupLink): the link is never put in a mailto: or any other address,
// since it is a credential until used. emailing: such an email is on its way,
// so the dialog stays.
export function SetupLinkView({ link, onDone, emailing, onEmailing }: { link: CustomerSetupLink; onDone: () => void; emailing: boolean; onEmailing: (busy: boolean) => void }) {
  const url = setupLinkURL(link.setup_link, window.location.origin);
  const linkCopy = useCopy();
  const messageCopy = useCopy();
  const message = linkCopy.message;
  const failed = linkCopy.failed;
  const field = useRef<HTMLInputElement>(null);
  const messageBox = useRef<HTMLDivElement>(null);
  const messageField = useRef<HTMLTextAreaElement>(null);
  const words = setupLinkWords(link.username, link.setup_expires_at, formatDateTime);
  const text = setupMessage({ username: link.username, name: link.name, link: url });
  const copy = () => linkCopy.copy(url, () => { field.current?.focus(); field.current?.select(); return copyOutcome(false, "The link"); });
  const copyMessage = () => messageCopy.copy(text, () => {
    const fold = messageBox.current?.querySelector("details");
    if (fold) fold.open = true;
    messageField.current?.focus(); messageField.current?.select();
    return copyOutcome(false, "The message", "is selected below");
  });
  return <div className="grid gap-4" data-testid="setup-link-panel">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Send this link to <bdi translate="no">{link.username}</bdi></DialogTitle>
      <DialogDescription className="text-start" data-testid="setup-link-purpose">{words.purpose}</DialogDescription>
    </DialogHeader>
    <Field>
      <FieldLabel htmlFor="setup-link-value">Setup link</FieldLabel>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input id="setup-link-value" ref={field} readOnly value={url} className="min-w-0 flex-1 font-mono" translate="no" spellCheck={false} autoComplete="off" onFocus={(event) => event.currentTarget.select()} aria-describedby="setup-link-lifetime" data-testid="setup-link-value" />
        <Button type="button" variant="outline" className="min-w-24" onClick={() => void copy()} data-testid="copy-setup-link">{message.startsWith("Copied") ? <Check aria-hidden="true" data-icon="inline-start" /> : <Copy aria-hidden="true" data-icon="inline-start" />}Copy link</Button>
      </div>
      <FieldDescription id="setup-link-lifetime" className="text-start" data-testid="setup-link-lifetime">{words.lifetime}</FieldDescription>
      <span role="status" className={`text-sm empty:sr-only ${failed ? "text-destructive" : "text-muted-foreground"}`}>{message}</span>
    </Field>
    <div className="text-sm text-foreground" data-testid="setup-link-tell">{words.tell.map((line) => <div key={line}>{line}</div>)}</div>
    <div ref={messageBox} className="flex min-w-0 flex-col items-start gap-2" data-testid="setup-message">
      <Button type="button" variant="outline" size="sm" onClick={() => void copyMessage()} data-testid="copy-setup-message">{messageCopy.message.startsWith("Copied") && <Check aria-hidden="true" data-icon="inline-start" />}Copy message</Button>
      <span role="status" className={`text-sm empty:sr-only ${messageCopy.failed ? "text-destructive" : "text-muted-foreground"}`} data-testid="copy-setup-message-status">{messageCopy.message}</span>
      <Disclosure label="Show the message" className="w-full" testId="setup-message-details">
        <Textarea ref={messageField} readOnly value={text} aria-label={`Message for ${link.username}`} spellCheck={false} autoComplete="off" rows={10} className="max-h-60 min-w-0 field-sizing-fixed text-sm text-foreground [overflow-wrap:anywhere]"
          onFocus={(event) => event.currentTarget.select()} data-testid="setup-message-text" />
      </Disclosure>
    </div>
    <EmailSetupLink username={link.username} link={link.setup_link} email={link.email} off={link.disabled} onBusy={onEmailing} />
    <PanelTrustNote place="setup-link" admin testId="setup-link-trust" />
    <DialogFooter>
      <Button type="button" autoFocus disabled={emailing} focusableWhenDisabled onClick={onDone} data-testid="hide-setup-link">Done</Button>
    </DialogFooter>
  </div>;
}

// What a change is called and what it does, said before it is done. A
// login that finished setup gets "Reset sign-in": a new link then replaces
// its password, authenticator app and passkeys. One that has not is only
// sent a new link. logins: for the reseller of a login that is turned off.
function changeWords({ kind, login }: Change, logins: readonly CustomerLogin[]): { title: string; done: string; keep: string; description: string } {
  const reset = login.setup === "done";
  const { until, certain } = offWords(login, logins);
  switch (kind) {
    case "websites": return { title: "Websites for", done: "Save websites", keep: "Cancel", description: "Tick the websites they may open." };
    case "link": return reset
      ? { title: "Reset sign-in for", done: "Reset and make link", keep: "Cancel", description: "They are signed out, and their password, authenticator app and passkeys stop working. You get a setup link to send them." }
      : { title: "New setup link for", done: "Make new link", keep: "Cancel", description: "The old link stops working." };
    case "off": return { title: "Turn off sign-in for", done: "Turn off sign-in", keep: "Keep sign-in on", description: `The customer is signed out now and cannot sign in to the panel until ${until}. ${certain || "Their websites are not changed."}` };
    case "remove": return { title: "Remove the login of", done: "Remove login", keep: "Keep the login", description: "The customer is signed out and cannot sign in again." };
  }
}

// What turning sign-in off, or removing the login, does not do: it does not
// suspend or delete a website. The websites are named with their state, each
// a link to its Settings page, where Suspend website is.
function WebsitesStay({ kind, info, read, unowned }: { kind: "off" | "remove"; info: LoginWebsites; read: boolean; unowned: readonly string[] }) {
  // Not read: every website the login was given counts as missing.
  const mine = useMine();
  const count = read ? info.sites.length : info.missing;
  const many = count !== 1;
  const none = count === 0;
  return <div className="flex min-w-0 flex-col gap-1 text-sm" data-testid={`${kind}-websites`}>
    <div className="font-medium text-foreground">{none ? "This login has no websites on this server" : kind === "off" ? `This does not suspend ${many ? "their websites" : "their website"}` : `${many ? "Their websites stay" : "Their website stays"} ${mine ? "with you" : "on the server"}`}</div>
    {!none && <>
      <div className="text-muted-foreground">{kind === "off"
        ? `A live website stays live for visitors, and its cron jobs and SFTP keys keep working.`
        : `Nothing is deleted. A live website stays live for visitors.`}</div>
      {info.sites.length > 0 && <ul className="m-0 flex max-h-40 list-none flex-col gap-1 overflow-y-auto p-0" aria-label={many ? "Their websites" : "Their website"}>
        {info.sites.map((site) => <li key={site.id} className="flex flex-wrap items-baseline gap-x-2" data-testid="stay-website" data-state={site.state}>
          <Link to="/websites/sites/$accountId/settings" params={{ accountId: site.id }} className={inlineLink}><bdi translate="no">{site.domain}</bdi><span className="sr-only">, settings</span></Link>
          <span className="text-muted-foreground">{stateFact(site.state).text}{kind === "remove" && unowned.includes(site.id) ? " · no other customer login" : ""}</span>
        </li>)}
      </ul>}
      {!read && <div className="text-muted-foreground">{websitesCount(count)}; {many ? "their names" : "its name"} could not be read.</div>}
      {kind === "off"
        ? <div className="text-muted-foreground">{mine ? "To take a website offline, ask your host." : read ? "To take a website offline, open it above and use Suspend website." : "To take a website offline, open it from Websites and use Suspend website on its Settings page."}</div>
        : !mine && read && info.sites.length > 0 && <div className="text-foreground" data-testid="remove-unowned">{unownedWords(unowned.length, info.sites.length)}</div>}
    </>}
  </div>;
}

// A change to one login: its websites, a new setup link, turning sign-in
// off or removing it. Each names what it does before it does it.
// logins: every login on the page, for what a reseller and its customers have
// to do with the change.
export function ChangeForm({ change, logins, sites: listed, info, sitesRead, unowned, apply, onDone, onCancel }: {
  change: Change; logins: readonly CustomerLogin[]; sites: readonly Website[]; info: LoginWebsites; sitesRead: boolean; unowned: readonly string[];
  apply: (change: Change, websites: string[]) => Promise<Outcome<CustomerLogin | CustomerSetupLink>>;
  onDone: (result: CustomerLogin | CustomerSetupLink) => void; onCancel: () => void;
}) {
  const { kind, login, add = "" } = change;
  // A customer of a reseller gets only what the reseller has.
  const reseller = logins.find((other) => other.username === login.under);
  const sites = reseller ? listed.filter((site) => reseller.websites.includes(site.account_id)) : listed;
  const under = customersUnder(login.username, logins);
  const stay = kind === "off" || kind === "link" ? customersStay(kind, login.username, under) : undefined;
  const [picked, setPicked] = useState<string[]>(() => { const now = changeableWebsites(login.websites, sitesRead ? sites : undefined); return add && !now.includes(add) ? [...now, add] : now; });
  const added = sites.find((site) => site.account_id === add)?.domain;
  const [sitesError, setSitesError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    if (kind === "websites") { const error = checkWebsites(picked); setSitesError(error); if (error) return; }
    setBusy(true); setProblem(undefined);
    const outcome = await apply(change, kind === "websites" ? websitesToSend(picked, login.websites, sitesRead ? listed : undefined, maxWebsites) : picked);
    if (outcome.ok) { onDone(outcome.value); return; }
    setProblem(outcome.problem); setBusy(false);
  };
  const words = changeWords(change, logins);
  const destructive = kind === "remove" || kind === "off";
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid={`${kind}-form`}>
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{words.title} <bdi translate="no">{login.username}</bdi>{kind === "websites" ? "" : "?"}</DialogTitle>
      <DialogDescription className="text-start wrap-anywhere">{added && <span data-testid="website-picked"><bdi translate="no">{added}</bdi> is picked below. Nothing is saved yet. </span>}{words.description}</DialogDescription>
    </DialogHeader>
    {kind === "websites" && reseller && sites.length > 0 && <div className="text-sm wrap-anywhere text-muted-foreground" data-testid="only-resellers-websites">{onlyResellersWebsites(login.username, reseller.username)}</div>}
    {kind === "websites" && <WebsitePicker sites={sites} selected={picked} none={reseller && sitesRead ? resellerFirst(login.username, reseller.username) : undefined} noteOf={under.length > 0 ? (id) => withCustomer(id, login.username, logins) : undefined} onChange={(next) => { setPicked(next); if (sitesError) setSitesError(checkWebsites(next)); }} error={sitesError} />}
    {kind !== "websites" && login.people.length > 0 && <div className="text-sm wrap-anywhere text-foreground" data-testid="change-people">{peopleLine(kind, login.people)}</div>}
    {stay && <div className="flex min-w-0 flex-col gap-1 text-sm wrap-anywhere" data-testid="customers-stay">
      <div className="font-medium text-foreground">{stay.title}</div>
      <div className="text-muted-foreground">{stay.text}</div>
    </div>}
    {(kind === "off" || kind === "remove") && <WebsitesStay kind={kind} info={info} read={sitesRead} unowned={unowned} />}
    {problem && <ProblemAlert problem={problem} testId={`${kind}-problem`} />}
    <DialogFooter>
      <Button type="button" variant="outline" autoFocus={kind !== "websites"} disabled={busy} onClick={onCancel}>{words.keep}</Button>
      <Button type="submit" variant={destructive ? "destructive" : "default"} disabled={busy || (kind === "websites" && sites.length === 0)} data-testid={`confirm-${kind}`}>
        {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}
        {busy ? "Saving…" : words.done}
      </Button>
    </DialogFooter>
  </form>;
}

// Edit name and email: the admin's record of who a login is for. Both are
// sent; an empty one clears it. A value the server refuses is marked at its
// field; any other refusal says what happened, why and what to do next, with
// the server's code under Technical details.
export function ProfileForm({ login, save, onDone, onCancel }: {
  login: CustomerLogin; save: (login: CustomerLogin, profile: Profile) => Promise<Outcome<CustomerLogin>>;
  onDone: () => void; onCancel: () => void;
}) {
  const mine = useMine();
  const [profile, setProfile] = useState<Profile>({ name: login.name, email: login.email });
  const [errors, setErrors] = useState<ProfileErrors>({});
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const nameRef = useRef<HTMLInputElement>(null);
  const emailRef = useRef<HTMLInputElement>(null);
  const submit = async (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const checked = { name: checkName(profile.name), email: checkEmail(profile.email) };
    setErrors(checked);
    if (checked.name) { nameRef.current?.focus(); return; }
    if (checked.email) { emailRef.current?.focus(); return; }
    setBusy(true); setProblem(undefined);
    const outcome = await save(login, profileOf(profile.name, profile.email));
    if (outcome.ok) { onDone(); return; }
    setBusy(false);
    const { field, problem: refused } = outcome;
    if (field === "name" || field === "email") {
      setErrors((now) => ({ ...now, [field]: refused.why }));
      (field === "name" ? nameRef : emailRef).current?.focus();
      return;
    }
    setProblem(refused);
  };
  return <form method="post" noValidate onSubmit={(event) => void submit(event)} className="grid gap-4" data-testid="profile-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Name and email for <bdi translate="no">{login.username}</bdi></DialogTitle>
      <DialogDescription className="text-start">The customer does not see them. An empty field clears it.</DialogDescription>
    </DialogHeader>
    <ProfileFields id="edit-customer" mine={mine} profile={profile} errors={errors} onChange={setProfile} onErrors={setErrors} nameRef={nameRef} emailRef={emailRef} />
    {problem && <ProblemAlert problem={problem} testId="profile-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={busy} data-testid="confirm-profile">
        {busy && <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" />}
        {busy ? "Saving…" : "Save name and email"}
      </Button>
    </DialogFooter>
  </form>;
}
