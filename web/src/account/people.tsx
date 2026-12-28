import { useEffect, useRef, useState } from "react";
import type { ReactNode, RefObject } from "react";
import { CircleCheck, Link2, LoaderCircle, Plus, Power, RotateCcw, Trash2, UserRound, Users } from "lucide-react";
import { EmailSetupLink } from "@/components/email-setup-link";
import { ConfirmForm, Name, SetupLinkOnce, useOwnPasskey } from "@/components/confirm-identity";
import type { Confirm, Proof } from "@/components/confirm-identity";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Skeleton } from "@/components/ui/skeleton";
import type { Confirmation } from "@/lib/admins-api";
import { AuthError } from "@/lib/auth-api";
import type { AuthSession } from "@/lib/auth-api";
import { addPerson, checkPersonName, listPeople, maxPeople, newPersonLink, peopleListProblem, personNotDone, personProblem, removePerson, setPersonDisabled } from "@/lib/customer-people";
import type { Acting, CustomerPeople, PersonAction } from "@/lib/customer-people";
import { checkName, loginState, maxName } from "@/lib/customers-api";
import type { CustomerLogin, CustomerPerson } from "@/lib/customers-api";
import { formatDateTime } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { useRetry } from "@/hooks/use-retry";

// The people who sign in for a customer beside its own login. The customer
// changes them on Account, confirming each change with its own password and
// code or its passkey; an admin does it from the customer's row on Customers,
// without. Both use the same list and the same forms. A setup link is shown
// once, in the dialog that made it, and lives only in that dialog's state.

const icon = { "aria-hidden": true, "data-icon": "inline-start" } as const;

// ---- The forms --------------------------------------------------------------

interface FormProps { who: Acting; proof?: Proof; waiting: (value: boolean) => void; onCancel: () => void }
type Link = { username: string; setup_link: string; setup_expires_at: string | null };

const confirmFor = ({ proof, waiting }: FormProps, action: PersonAction, username: string, send: (confirmation?: Confirmation) => Promise<void>): Confirm => ({
  id: "person", action, waiting, notDone: personNotDone[action], problem: (error) => personProblem(error, action, username, !proof),
  ...(proof ? { proof, send: (confirmation: Confirmation) => send(confirmation) } : { send: () => send() }),
});

function AddForm({ people, onLink, ...rest }: FormProps & { people: readonly CustomerPerson[]; onLink: (link: Link) => void }) {
  const { who } = rest;
  const [short, setShort] = useState("");
  const [name, setName] = useState("");
  const [error, setError] = useState<{ field: "username" | "name"; text: string }>();
  const username = `${who.customer}.${short}`;
  const fail = (field: "username" | "name", text: string) => { setError({ field, text }); document.getElementById(field === "username" ? "person-username" : "person-name")?.focus(); return true; };
  const confirm: Confirm = {
    ...confirmFor(rest, "add", short ? username : "", async (confirmation) => onLink(await addPerson(who, username, name, confirmation))),
    stop: () => {
      setError(undefined);
      const wrong = checkPersonName(who.customer, short, people.map((person) => person.username), who.admin);
      if (wrong) return fail("username", wrong);
      const wrongName = checkName(name);
      return wrongName ? fail("name", wrongName) : false;
    },
    takes: (refusal) => refusal instanceof AuthError && (refusal.code === "username_taken" || refusal.code === "invalid_username" ? fail("username", refusal.message) : refusal.code === "invalid_name" && fail("name", refusal.message)),
  };
  return <ConfirmForm confirm={confirm} onCancel={rest.onCancel} title={who.admin ? <>Add a person to <Name>{who.customer}</Name></> : "Add a person"} label="Add person" busyLabel="Adding…" icon={<Plus {...icon} />}
    description={`They get their own password and authenticator app, and can do everything ${who.admin ? "the customer" : "you"} can on ${who.admin ? "the customer's" : "your"} websites: files, databases, email and backups. They cannot add or remove people.`}>
    <Field data-invalid={error?.field === "username" ? true : undefined}>
      <FieldLabel htmlFor="person-username">Name they sign in with</FieldLabel>
      <FieldDescription id="person-username-hint" className="text-start">It starts with {who.admin ? "the customer's username" : "your username"}. Choose the part after the dot, such as <span translate="no">ali</span>.</FieldDescription>
      {/* A username reads from left to right in every language. */}
      <div className="flex min-w-0 items-center gap-1" dir="ltr">
        <span id="person-username-start" className="max-w-1/2 shrink-0 truncate text-sm text-muted-foreground" translate="no" title={`${who.customer}.`}>{who.customer}.</span>
        <Input id="person-username" name="person-username" value={short} required maxLength={30} autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" className="min-w-0 flex-1"
          aria-invalid={error?.field === "username" ? true : undefined} aria-describedby={`person-username-start person-username-hint${error?.field === "username" ? " person-username-error" : ""}`}
          onChange={(event) => { setShort(event.target.value.trim().toLowerCase()); setError(undefined); }} data-testid="person-username" />
      </div>
      {error?.field === "username" && <FieldError id="person-username-error" data-testid="person-username-error">{error.text}</FieldError>}
    </Field>
    <Field data-invalid={error?.field === "name" ? true : undefined}>
      <FieldLabel htmlFor="person-name">Who they are (optional)</FieldLabel>
      <Input id="person-name" name="person-name" value={name} autoComplete="off" maxLength={maxName} placeholder="Ali, web designer" aria-invalid={error?.field === "name" ? true : undefined} aria-describedby={error?.field === "name" ? "person-name-error" : undefined}
        onChange={(event) => { setName(event.target.value); setError(undefined); }} data-testid="person-name" />
      {error?.field === "name" && <FieldError id="person-name-error">{error.text}</FieldError>}
    </Field>
  </ConfirmForm>;
}

function LinkForm({ person, onLink, keepRef, ...rest }: FormProps & { person: CustomerPerson; onLink: (link: Link) => void; keepRef: RefObject<HTMLButtonElement | null> }) {
  const u = person.username;
  const reset = person.setup === "done";
  const confirm = confirmFor(rest, reset ? "reset" : "setup-link", u, async (confirmation) => onLink(await newPersonLink(rest.who, u, confirmation)));
  if (!reset) return <ConfirmForm confirm={confirm} onCancel={rest.onCancel} title={<>New setup link for <Name>{u}</Name></>} label="Make the link" busyLabel="Making…" icon={<Link2 {...icon} />}
    description={person.setup === "expired" ? "The link sent before has run out. The new one works once, for 24 hours." : "The link sent before stops working. The new one works once, for 24 hours."} />;
  return <ConfirmForm confirm={confirm} onCancel={rest.onCancel} title={<>Reset the sign-in of <Name>{u}</Name>?</>} label="Reset sign-in" busyLabel="Resetting…" danger keepRef={keepRef} icon={<RotateCcw {...icon} />}
    description="For someone who lost their password or authenticator app.">
    <ul className="m-0 flex list-disc flex-col gap-1 ps-5 text-sm text-muted-foreground">
      <li>They are signed out everywhere now.</li>
      <li>Their password, authenticator app and passkeys stop working.</li>
      <li>You get a setup link to send them. They cannot sign in until they have used it.</li>
    </ul>
  </ConfirmForm>;
}

function EndForm({ person, kind, onDone, keepRef, ...rest }: FormProps & { person: CustomerPerson; kind: "remove" | "off"; onDone: () => void; keepRef: RefObject<HTMLButtonElement | null> }) {
  const u = person.username;
  const remove = kind === "remove";
  const confirm = confirmFor(rest, kind, u, async (confirmation) => { await (remove ? removePerson(rest.who, u, confirmation) : setPersonDisabled(rest.who, u, true)); onDone(); });
  return <ConfirmForm confirm={confirm} onCancel={rest.onCancel} danger keepRef={keepRef} title={<>{remove ? "Remove" : "Turn off sign-in for"} <Name>{u}</Name>?</>}
    label={remove ? "Remove person" : "Turn off sign-in"} busyLabel={remove ? "Removing…" : "Turning off…"} keep={remove ? "Keep them" : "Keep sign-in on"} icon={remove ? <Trash2 {...icon} /> : <Power {...icon} />}
    description={remove
      ? person.setup === "done" ? "They are signed out everywhere now and cannot sign in again. The websites, and what they made there, stay as they are." : "Their setup link stops working, so they cannot sign in."
      : "They are signed out now and cannot sign in until you turn it on again. The customer cannot turn it on."}>
    {remove && person.setup === "done" && <div className="text-sm text-muted-foreground" data-testid="person-remove-stays">If they know an SFTP key, a database password or a mailbox password, change those too: they work without signing in here.</div>}
  </ConfirmForm>;
}

// ---- The list ---------------------------------------------------------------

type View = { view: "add" } | { view: "link" | "remove" | "off"; person: CustomerPerson };
const tones = { ready: "success", waiting: "secondary", attention: "warning", off: "outline" } as const;

function PeopleList({ people, admin, busy, onOpen, onTurnOn }: { people: readonly CustomerPerson[]; admin: boolean; busy: string; onOpen: (view: View) => void; onTurnOn: (person: CustomerPerson) => void }) {
  return <ul role="list" className="flex flex-col gap-2" data-testid="people-list">
    {people.map((person) => {
      const state = loginState(person);
      const u = person.username;
      return <li key={u} className="flex flex-wrap items-center justify-between gap-3 rounded-lg border border-border px-3 py-2" data-testid="person-row" data-username={u} data-setup={person.setup}>
        <div className="flex min-w-0 items-start gap-2">
          <UserRound className="mt-0.5 size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
          <div className="flex min-w-0 flex-col gap-1">
            <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-sm">
              <span className="font-medium"><Name>{u}</Name></span>
              {person.name && <bdi className="wrap-anywhere" data-testid="person-display-name">{person.name}</bdi>}
              <Badge variant={tones[state.tone]} data-testid="person-state">{state.label}</Badge>
            </div>
            {person.disabled ? !admin && <div className="text-xs text-muted-foreground">Your host turned this off. Ask them to turn it on again.</div>
              : person.setup === "pending" && person.setup_expires_at && <div className="text-xs text-muted-foreground tabular-nums">Their link works until <time dateTime={person.setup_expires_at}>{formatDateTime(person.setup_expires_at)}</time></div>}
          </div>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => onOpen({ view: "link", person })} data-testid="person-new-link">{person.setup === "done" ? <><RotateCcw {...icon} />Reset sign-in<span className="sr-only"> of {u}</span></> : <><Link2 {...icon} />New setup link<span className="sr-only"> for {u}</span></>}</Button>
          {admin && (person.disabled
            ? <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => onTurnOn(person)} data-testid="person-turn-on">{busy === u ? <LoaderCircle className="motion-safe:animate-spin" {...icon} /> : <Power {...icon} />}Turn on sign-in<span className="sr-only"> for {u}</span></Button>
            : <Button variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => onOpen({ view: "off", person })} data-testid="person-turn-off"><Power {...icon} />Turn off sign-in<span className="sr-only"> for {u}</span></Button>)}
          <Button variant="destructive" size="sm" disabled={Boolean(busy)} onClick={() => onOpen({ view: "remove", person })} data-testid="person-remove"><Trash2 {...icon} />Remove<span className="sr-only"> {u}</span></Button>
        </div>
      </li>;
    })}
  </ul>;
}

const doneWords = {
  add: (u: string) => `${u} was added. They can sign in once they have used the setup link.`,
  link: (u: string, reset: boolean) => reset ? `The sign-in of ${u} was reset. They can sign in once they have used the setup link.` : `${u} has a new setup link. The one before does not work any more.`,
  remove: (u: string) => `${u} was removed and signed out.`,
  off: (u: string) => `${u} is signed out and cannot sign in until you turn it on again.`,
};

// One view of the change under way: its form, or the link it made. Shared by
// the Account section's dialog and the admin's.
function ChangeView({ view, people, form, keep, onLink, onDone }: { view: View; people: readonly CustomerPerson[]; form: FormProps; keep: RefObject<HTMLButtonElement | null>; onLink: (link: Link, notice: string) => void; onDone: (notice: string) => void }) {
  switch (view.view) {
    case "add": return <AddForm {...form} people={people} onLink={(link) => onLink(link, doneWords.add(link.username))} />;
    case "link": return <LinkForm {...form} person={view.person} keepRef={keep} onLink={(link) => onLink(link, doneWords.link(link.username, view.person.setup === "done"))} />;
    case "remove": case "off": {
      const { view: kind, person } = view;
      return <EndForm {...form} person={person} kind={kind} keepRef={keep} onDone={() => onDone(doneWords[kind](person.username))} />;
    }
  }
}

const guard = "Leave this page? The setup link is shown only once.";
const safe = (view: View | undefined) => view?.view === "remove" || view?.view === "off" || (view?.view === "link" && view.person.setup === "done");

// ---- Account: the customer's own list -----------------------------------------

export function PeopleSection({ session, className }: { session: AuthSession; className: string }) {
  const me = session.username ?? "";
  const [list, setList] = useState<CustomerPeople>();
  const [problem, setProblem] = useState<Problem>();
  const { attempt, retry: reload, settle } = useRetry();
  const [view, setView] = useState<View>();
  const [link, setLink] = useState<Link>();
  const [open, setOpen] = useState(false);
  const [round, setRound] = useState(0);
  const passkey = useOwnPasskey(me, round);
  const [notice, setNotice] = useState("");
  const heading = useRef<HTMLHeadingElement>(null);
  const keep = useRef<HTMLButtonElement>(null);
  const waiting = useRef(false);
  const afterClose = useRef<HTMLElement | null>(null);
  useEffect(() => {
    let live = true;
    listPeople().then((next) => { if (live) { setList(next); setProblem(undefined); settle(); } }, (error: unknown) => { if (live) { setProblem(peopleListProblem(error)); settle(); } });
    return () => { live = false; };
  }, [me, attempt, settle]);
  useLeaveGuard(open && Boolean(link), guard);
  const show = (next: View) => { afterClose.current = null; setNotice(""); setLink(undefined); setView(next); setRound((value) => value + 1); setOpen(true); };
  // Read again after every dialog: a change whose answer was lost shows then.
  const close = () => { setOpen(false); void reload(); };
  const said = (text: string) => { afterClose.current = heading.current; setNotice(text); void reload(); };
  const full = list ? list.items.length >= list.capacity : false;
  const form: FormProps = { who: { csrf: session.csrf_token, customer: me, admin: false }, proof: { me, passkey }, waiting: (value) => { waiting.current = value; }, onCancel: close };
  return <section className={className} aria-labelledby="account-people" data-testid="account-people">
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex min-w-0 flex-wrap items-baseline gap-x-3">
        <h2 id="account-people" ref={heading} tabIndex={-1} className="outline-none">People who can sign in</h2>
        {list && <span className="text-sm text-muted-foreground tabular-nums" data-testid="people-count">{list.items.length} of {list.capacity}</span>}
      </div>
      <Button onClick={() => show({ view: "add" })} disabled={!list || full} data-testid="person-add"><Plus {...icon} />Add a person</Button>
    </div>
    <div className="text-sm text-muted-foreground" data-testid="people-about">For someone who works on your websites with you, such as a web designer. Each signs in with their own name, password and authenticator app, so you never share yours, and you can remove them again.{full && ` You have ${list?.capacity}, the most there can be: remove one to add another.`}</div>
    {notice && <Alert variant="success" role="status" data-testid="people-notice"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
    {problem && <ProblemAlert problem={list ? { ...problem, next: `${problem.next} The list below is from the last successful read.` } : problem} onRetry={reload} testId="people-problem" />}
    {!list && !problem && <div aria-busy="true"><span className="sr-only">Loading the people…</span><Skeleton className="h-10 w-full" /></div>}
    {list && (list.items.length > 0 ? <PeopleList people={list.items} admin={false} busy="" onOpen={show} onTurnOn={() => {}} /> : <div className="text-sm text-muted-foreground" data-testid="people-none">Only you sign in now.</div>)}
    <Dialog open={open} disablePointerDismissal onOpenChange={(next) => { if (!next && !waiting.current && !link) close(); }} onOpenChangeComplete={(next) => { if (!next) { setView(undefined); setLink(undefined); } }}>
      <DialogContent showCloseButton={false} className="sm:max-w-lg" data-testid="person-dialog" initialFocus={safe(view) ? keep : true} finalFocus={() => afterClose.current ?? true}>
        {link ? <SetupLinkOnce key={`link-${round}`} id="person" admin={false} link={link} onDone={close} />
          : view && <ChangeView key={round} view={view} people={list?.items ?? []} form={form} keep={keep} onLink={(made, text) => { said(text); setLink(made); }} onDone={(text) => { said(text); setOpen(false); }} />}
      </DialogContent>
    </Dialog>
  </section>;
}

// ---- Customers: one customer's people, for an admin ------------------------------

// The list, a change's form and the link it made take turns in one dialog, so
// closing a form goes back to the list.
export function CustomerPeopleDialog({ customer, csrf, open, onOpenChange, onChanged, returnFocus }: { customer?: CustomerLogin; csrf: string; open: boolean; onOpenChange: (open: boolean) => void; onChanged: () => void; returnFocus: () => HTMLElement | null }) {
  const [view, setView] = useState<View>();
  const [link, setLink] = useState<Link>();
  const [round, setRound] = useState(0);
  const [notice, setNotice] = useState("");
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState("");
  const [emailing, setEmailing] = useState(false);
  const keep = useRef<HTMLButtonElement>(null);
  const heading = useRef<HTMLHeadingElement>(null);
  const waiting = useRef(false);
  useLeaveGuard(open && Boolean(link), guard);
  const back = () => { setView(undefined); setLink(undefined); onChanged(); window.requestAnimationFrame(() => heading.current?.focus()); };
  const show = (next: View) => { setNotice(""); setProblem(undefined); setView(next); setRound((value) => value + 1); };
  const people = customer?.people ?? [];
  const who: Acting = { csrf, customer: customer?.username ?? "", admin: true };
  const turnOn = async (person: CustomerPerson) => {
    setBusy(person.username); setNotice(""); setProblem(undefined);
    try { await setPersonDisabled(who, person.username, false); setNotice(`${person.username} can sign in again.`); }
    catch (error) { setProblem(personProblem(error, "on", person.username, true)); }
    finally { setBusy(""); onChanged(); }
  };
  const full = people.length >= maxPeople;
  const reset = () => { setView(undefined); setLink(undefined); setNotice(""); setProblem(undefined); };
  const list: ReactNode = <div className="grid gap-4" data-testid="customer-people">
    <DialogHeader>
      <DialogTitle ref={heading} tabIndex={-1} className="leading-snug wrap-anywhere outline-none">People who sign in for <Name>{who.customer}</Name></DialogTitle>
      <DialogDescription className="text-start">Each has a login of their own and reaches the customer's websites. The customer adds and removes them too, on their Account page.</DialogDescription>
    </DialogHeader>
    {notice && <Alert variant="success" role="status" data-testid="people-notice"><CircleCheck aria-hidden="true" /><AlertTitle className="wrap-anywhere">{notice}</AlertTitle></Alert>}
    {problem && <ProblemAlert problem={problem} testId="people-problem" />}
    {people.length > 0 ? <PeopleList people={people} admin busy={busy} onOpen={show} onTurnOn={(person) => void turnOn(person)} />
      : <div className="flex items-center gap-2 text-sm text-muted-foreground" data-testid="people-none"><Users className="size-4" aria-hidden="true" />Only the customer signs in now.</div>}
    {customer?.disabled && people.length > 0 && <div className="text-sm text-muted-foreground" data-testid="people-owner-off">Sign-in is turned off for this customer, so none of them can sign in either.</div>}
    {full && <div className="text-sm text-muted-foreground">There are {maxPeople}, the most one customer has. Remove one to add another.</div>}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={() => show({ view: "add" })} disabled={full || Boolean(busy)} data-testid="person-add"><Plus {...icon} />Add a person</Button>
      <Button type="button" onClick={() => onOpenChange(false)} data-testid="people-close">Close</Button>
    </DialogFooter>
  </div>;
  return <Dialog open={open} disablePointerDismissal={Boolean(view)} onOpenChange={(next) => { if (next || waiting.current || link) return; if (view) back(); else onOpenChange(false); }} onOpenChangeComplete={(next) => { if (!next) reset(); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-xl" data-testid="person-dialog" initialFocus={safe(view) ? keep : true} finalFocus={() => returnFocus() ?? true}>
      {link ? <SetupLinkOnce key={`link-${round}`} id="person" admin link={link} onDone={back} busy={emailing}
        send={<EmailSetupLink username={link.username} link={link.setup_link} off={customer?.disabled || people.some((person) => person.username === link.username && person.disabled)} onBusy={setEmailing} />} />
        : view ? <ChangeView key={round} view={view} people={people} form={{ who, waiting: (value) => { waiting.current = value; }, onCancel: back }} keep={keep} onLink={(made, text) => { setNotice(text); setLink(made); }} onDone={(text) => { setNotice(text); back(); }} />
          : list}
    </DialogContent>
  </Dialog>;
}
