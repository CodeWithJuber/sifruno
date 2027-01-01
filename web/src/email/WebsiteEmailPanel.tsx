import { Fragment, useCallback, useRef, useState } from "react";
import type { ReactNode } from "react";
import { ExternalLink, Plus } from "lucide-react";
import { CopyValue } from "@/components/dns-help";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Disclosure } from "@/components/disclosure";
import { PageActions } from "@/components/page-actions";
import { RowItem, RowMenu } from "@/components/row-menu";
import { SectionHeader } from "@/components/section-header";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { StatusLight } from "@/components/ui/status-light";
import { websiteEmail } from "@/lib/email-page";
import type { EmailView } from "@/lib/email-page";
import { dayLabel } from "@/lib/websites-api";
import { actorWords, address, changeForwarder, createForwarder, createMailbox, deleteForwarder, deleteMailbox, disableEmail, dnsSummary, enableEmail, givenMb, imapPort, maxMailboxes, recentChanges, setAllowance, setCatchAll, setMailboxPassword, setMailboxQuota, smtpPort, webmailSignIn, writeEmailDns } from "@/lib/website-email-api";
import type { Forwarder, Mailbox, WebsiteEmail } from "@/lib/website-email-api";
import { replyLine, replyOutcome, setReply, setSpam } from "@/lib/mailbox-settings";
import type { MailboxSettings } from "@/lib/mailbox-settings";
import { useShell } from "@/shell/context";
import { Outcome } from "@/WebsitesPage";
import { usePlanRoom } from "@/websites/plan-tools";
import { useAnnouncer, useChange, useHostName } from "@/websites/state";
import { AllowanceDialog, CatchAllDialog, DeleteForwarderDialog, DeleteMailboxDialog, DisableDialog, ForwarderDialog, NewMailboxDialog, PasswordDialog, SizeDialog } from "./dialogs";
import { CatchAll, Forwarders, MissingAddresses } from "./forwarders";
import { MailHealth } from "./MailHealth";
import { MailMoveCard } from "./MailMoveCard";
import { linkedTo, panel, sizeOf } from "./parts";
import { SeveralMailboxesDialog } from "./SeveralMailboxes";
import { MailRecords } from "./records";
import { ReplyDialog, SettingsOff, SpamDialog } from "./settings";

// One website's email on a server that hosts it: how it stands in one line,
// then its mailboxes, forwarders and catch-all, how to set up a mail program,
// the DNS records, and for an admin the allowance and turning it off. Every
// change answers with the email as it is now, which replaces the page's read.

type Change = "enable" | "allowance" | "disable" | "create" | "password" | "quota" | "delete" | "reply" | "spam" | "forward" | "forward-change" | "forward-delete" | "catch-all" | "dns";
type Open = { kind: "allowance" | "disable" | "create" | "several" | "forward" | "catch-all" } | { kind: "forward-change" | "forward-delete"; forwarder: Forwarder } | { kind: "password" | "quota" | "delete" | "reply" | "spam"; mailbox: Mailbox } | undefined;

const route = (action: string) => `POST /api/v1/websites/sites/{account_id}/email/${action}`;

// What the website itself sends, folded until asked for or linked to.
function WebsiteSends({ view, testId, children }: { view: EmailView; testId: string; children: ReactNode }) {
  const id = websiteEmail[view].section;
  return <SettingRow title="Email sent by your website" level={2} id={id} className="scroll-mt-20" testId={testId} state="A contact form or password reset may not arrive unless the website sends through a mailbox."
    below={<Disclosure label="How to set that up" open={linkedTo(id)}><p className="wrap-anywhere" data-testid="email-website-sends">{children}</p></Disclosure>} />;
}

export function WebsiteEmailPanel({ email, replace, reload }: { email: WebsiteEmail; replace: (next: WebsiteEmail) => void; reload: () => void }) {
  const { viewer } = useShell();
  const view: EmailView = viewer.restricted ? "customer" : "admin";
  const hostName = useHostName();
  const { text: announcement, announcer } = useAnnouncer();
  const change = useChange<Change>(announcer);
  const [open, setOpen] = useState<Open>();
  // What the person saw when the dialog opened. After a refusal the page is
  // read again behind it, and a second press must not pass for a look at that.
  const [seen, setSeen] = useState("");
  const offHeading = useRef<HTMLHeadingElement>(null);
  const [moving, setMoving] = useState(false);
  // The dialog that writes the DNS records, and how many writes went
  // through: Mail health checks again after each.
  const [asking, setAsking] = useState(false);
  const [written, setWritten] = useState(0);
  const underWay = useCallback(() => setMoving(true), []);
  const busy = Boolean(change.busy);
  const room = usePlanRoom("max_mailboxes", email.mailboxes.length);
  const noMore = busy || room?.full || email.mailboxes.length >= maxMailboxes;
  const allows = (action: string) => viewer.can(route(action));
  const show = (next: Open) => {
    change.reset(); setSeen(email.version); setOpen(next);
    // Another website's forwarder may lead to the mailbox since the page was
    // read, which the version does not tell.
    if (next?.kind === "delete") reload();
  };
  const close = () => setOpen(undefined);
  const shut = () => { setOpen(undefined); window.requestAnimationFrame(() => (document.getElementById("email-mailboxes-heading") ?? offHeading.current)?.focus()); };
  const apply = (name: Change, failed: string, work: () => Promise<WebsiteEmail>, done: string) =>
    change.run(name, failed, work, (next) => { replace(next); return done; }).then((ok) => {
      if (ok) shut();
      // A refusal often means the page is behind, and a DNS write that
      // stopped midway has changed some records: read it again.
      else reload();
      return ok;
    });
  // A change of one mailbox's own settings answers with those: the list, which
  // says who replies, is read again.
  const applySettings = (name: "reply" | "spam", failed: string, work: () => Promise<MailboxSettings>, done: (next: MailboxSettings) => string) =>
    void change.run(name, failed, work, done).then((ok) => { if (ok) shut(); reload(); });
  const admin = allows("enable") || allows("disable");
  const off = !email.hosted;
  // A suspended website's forwarders and catch-all go on, and the host may
  // stop them without resuming it.
  const removes = email.live || view === "admin";
  const given = givenMb(email.mailboxes);

  const webmail = !off && email.live ? email.webmail_url : undefined;
  const dns = dnsSummary(email);
  const toRecords = () => {
    const target = document.getElementById("email-records-heading");
    target?.scrollIntoView({ block: "start" });
    target?.focus({ preventScroll: true });
  };

  // Mailboxes, then where other mail goes. While a move is under way the card
  // for it comes before them.
  const main = <Fragment key="main">
    {!off && <section id="email-mailboxes" aria-labelledby="email-mailboxes-heading" className={panel}>
      <SectionHeader id="email-mailboxes-heading" title="Mailboxes" tabIndex={-1}
        actions={email.live && allows("mailboxes") && <Button variant="outline" size="sm" disabled={noMore} onClick={() => show({ kind: "several" })} data-testid="open-several-mailboxes">Make several</Button>}>
        <p data-testid="email-allowance">{sizeOf(given)} of the {sizeOf(email.allowance_mb)} allowance is given to mailboxes.</p>
        {room && <p data-testid="plan-room">{room.words}</p>}
      </SectionHeader>
      {email.mailboxes.length === 0
        ? <p className="text-sm" data-testid="no-mailboxes">No mailboxes yet. Make one before you point the MX record here: mail to an address without a mailbox or forwarder is refused.</p>
        : <ul role="list" className="flex flex-col divide-y divide-border border-t border-border" data-testid="mailboxes">
          {email.mailboxes.map((m) => {
            const full = address(m.name, email.domain), usedMb = m.used_bytes / (1024 * 1024);
            // A suspended website's mailboxes cannot sign in.
            const signIn = email.live ? webmailSignIn(email.webmail_url, full) : undefined;
            const settings = !email.settings_off;
            const canChange = email.live && (allows("mailboxes/password") || allows("mailboxes/quota") || settings && allows("mailboxes/reply") || allows("mailboxes/delete"));
            return <li key={m.name} className="flex items-center gap-3 py-3 text-sm" data-testid="mailbox" data-name={m.name}>
              <div className="flex min-w-0 grow flex-col gap-1">
                <bdi translate="no" className="self-start font-medium wrap-anywhere">{full}</bdi>
                <span className="flex flex-wrap items-center gap-x-3 text-muted-foreground tabular-nums">
                  {sizeOf(usedMb)} of {sizeOf(m.quota_mb)} used
                  {usedMb >= m.quota_mb * 0.9 && <StatusLight tone="warning" label={usedMb >= m.quota_mb ? "Full" : "Almost full"} />}
                </span>
                {/* A suspended website's mailboxes reply to nobody. */}
                {m.reply && email.live && <StatusLight tone="info" label={<span data-testid="mailbox-replies">{replyLine(m.reply)}</span>} />}
              </div>
              <div className="flex shrink-0 items-center gap-1">
                {signIn && <a href={signIn} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "ghost", size: "sm" })} data-testid="open-webmail-mailbox">Webmail<span className="sr-only"> for {full} (opens in a new tab)</span></a>}
                {canChange && <RowMenu label={`Actions for ${full}`} disabled={busy} testId="mailbox-actions">
                  {allows("mailboxes/password") && <RowItem testId="open-password" onClick={() => show({ kind: "password", mailbox: m })}>New password</RowItem>}
                  {settings && allows("mailboxes/reply") && <RowItem testId="open-reply" onClick={() => show({ kind: "reply", mailbox: m })}>Automatic reply</RowItem>}
                  {settings && allows("mailboxes/spam") && <RowItem testId="open-spam" onClick={() => show({ kind: "spam", mailbox: m })}>Spam settings</RowItem>}
                  {allows("mailboxes/quota") && <RowItem testId="open-size" onClick={() => show({ kind: "quota", mailbox: m })}>Change size</RowItem>}
                  {allows("mailboxes/delete") && <RowItem danger testId="open-delete-mailbox" onClick={() => show({ kind: "delete", mailbox: m })}>Delete mailbox</RowItem>}
                </RowMenu>}
              </div>
            </li>;
          })}
        </ul>}
      {email.mailboxes.length > 0 && email.settings_off && allows("mailboxes/reply") && <SettingsOff host={view === "customer" ? hostName ?? "your host" : undefined} />}
      {email.mailboxes.length > 0 && email.live && email.replies_unread && <p className="text-sm text-muted-foreground" data-testid="replies-unread">Which mailboxes reply automatically could not be read just now. Reload the page to try again, or open a mailbox's automatic reply to see why.</p>}
    </section>}

    {!off && <section id="email-forwarders" aria-labelledby="email-forwarders-heading" className={panel} data-testid="email-forwarders">
      <Forwarders email={email} busy={busy} host={view === "customer" ? hostName ?? "your host" : undefined} removes={removes} allows={allows}
        onNew={() => show({ kind: "forward" })} onChange={(forwarder) => show({ kind: "forward-change", forwarder })} onDelete={(forwarder) => show({ kind: "forward-delete", forwarder })} />
      <CatchAll email={email} busy={busy} removes={removes} allows={allows} onOpen={() => show({ kind: "catch-all" })} />
    </section>}
  </Fragment>;

  return <div className="flex min-w-0 flex-col gap-4" data-testid="website-email" data-hosted={String(email.hosted)} data-live={String(email.live)}>
    <div aria-live="polite" className="sr-only">{announcement}</div>
    {!off && <PageActions>
      {webmail && <a href={webmail} target="_blank" rel="noopener noreferrer" className={buttonVariants({ variant: "outline" })} data-testid="open-webmail"><ExternalLink aria-hidden="true" />Open webmail<span className="sr-only"> (opens in a new tab)</span></a>}
      {email.live && allows("mailboxes") && <Button disabled={noMore} onClick={() => show({ kind: "create" })} data-testid="open-new-mailbox"><Plus aria-hidden="true" />New mailbox</Button>}
    </PageActions>}
    {!email.live && <Alert variant="warning" data-testid="email-not-live">
      <AlertTitle>This website is suspended or not set up yet</AlertTitle>
      <AlertDescription>Its mailboxes cannot sign in or send. Mail for them is still kept, and forwarders and the catch-all go on.{view === "customer"
        ? ` Nothing here can be changed. Ask ${hostName ?? "your host"} to resume it.`
        : ` ${off ? "" : "You can delete a forwarder or turn the catch-all off. "}Resume the website to change anything else.`}</AlertDescription>
    </Alert>}
    <MissingAddresses email={email} />
    {change.notice && !busy && <Outcome text={change.notice} testId="email-notice" />}

    {!off ? <div className="flex flex-wrap items-center gap-x-4 gap-y-1">
      <span data-testid="email-state"><StatusLight tone="success" label="Email is on" /></span>
      <span className="flex flex-wrap items-center gap-x-2 text-sm" data-testid="email-dns-state">
        {dns.tone === "warning" ? <StatusLight tone="warning" label={dns.words} /> : <span className="text-muted-foreground">{dns.words}</span>}
        {dns.action && <Button type="button" variant="link" className="h-auto px-0 pointer-coarse:min-h-11" onClick={toRecords} data-testid="email-to-records">{dns.action}</Button>}
      </span>
    </div> : <section aria-labelledby="email-off-heading" className={panel} data-testid="email-off">
      <h2 id="email-off-heading" ref={offHeading} tabIndex={-1} className="outline-none" data-testid="email-state">Email is off</h2>
      <p className="text-sm wrap-anywhere"><bdi translate="no">{email.domain}</bdi> has no mailboxes on this server. Leave its MX record where it is until email is on.</p>
      {!allows("enable") && <p className="text-sm" data-testid="email-ask-to-enable">To have mailboxes here, ask {hostName ?? "your host"} to turn email on for this website.</p>}
      {allows("enable") && allows("move/mailboxes") && <p className="text-sm text-muted-foreground" data-testid="email-off-move">Mailboxes on a cPanel server can then be made here with their old passwords.</p>}
      {allows("enable") && email.live && <div><Button disabled={busy} onClick={() => show({ kind: "allowance" })} data-testid="open-enable-email">Turn on email</Button></div>}
    </section>}

    {!moving && main}
    {allows("move/mailboxes") && <MailMoveCard email={email} replace={replace} reload={reload} announcer={announcer} onBring={change.reset} onUnderWay={underWay} onAllowance={allows("allowance") ? () => show({ kind: "allowance" }) : undefined} />}
    {moving && main}

    {!off && <SettingRows label="Mail programs and your website">
      <SettingRow title="Set up a phone or mail program" level={2} testId="email-setup" id="email-setup" state={<>Server <bdi translate="no">{email.mail_host}</bdi>, with the full address and the mailbox's password.</>}
        below={<Disclosure label="Show the settings" open={linkedTo("email-setup")}>
          <dl className="grid min-w-0 gap-x-6 gap-y-2 text-foreground sm:grid-cols-[max-content_minmax(0,1fr)]">
            <dt className="text-muted-foreground">Server name</dt>
            <dd className="min-w-0"><CopyValue value={email.mail_host} label="server name" testId="mail-host" /></dd>
            <dt className="text-muted-foreground">Incoming (IMAP) port</dt>
            <dd className="min-w-0"><CopyValue value={String(imapPort)} label="IMAP port" testId="imap-port" /></dd>
            <dt className="text-muted-foreground">Outgoing (SMTP) port</dt>
            <dd className="min-w-0"><CopyValue value={String(smtpPort)} label="SMTP port" testId="smtp-port" /></dd>
            <dt className="text-muted-foreground">Security</dt>
            <dd className="min-w-0">SSL/TLS, for both</dd>
            <dt className="text-muted-foreground">User name</dt>
            <dd className="flex min-w-0 flex-col gap-1">The full address
              {email.mailboxes[0] && <CopyValue value={address(email.mailboxes[0].name, email.domain)} label="user name" testId="user-name" />}
            </dd>
          </dl>
          <p>If the program warns about the server's certificate, do not accept it; {view === "customer" ? `tell ${hostName ?? "your host"}.` : "the server may not have a certificate for this name yet."}</p>
          {webmail && <p className="wrap-anywhere" data-testid="email-webmail">In a browser: <a href={webmail} target="_blank" rel="noopener noreferrer" className="text-primary underline-offset-4 hover:underline">{webmail}<span className="sr-only"> (opens in a new tab)</span></a></p>}
        </Disclosure>} />
      <WebsiteSends view={view} testId="email-website">
        In an SMTP plugin, give the server <bdi translate="no">{email.mail_host}</bdi>, port {smtpPort} with SSL/TLS, and a mailbox's full address and password.
      </WebsiteSends>
    </SettingRows>}

    {off && <SettingRows label="Your website"><WebsiteSends view={view} testId="email-website">
      {websiteEmail[view].step} In an SMTP plugin, enter the server's name, port and login that the mailbox's provider gives.
    </WebsiteSends></SettingRows>}

    {/* Reads DNS again before the dialog opens: Mail health may have found
        a record gone since the page was read. */}
    {!off && viewer.can("GET /api/v1/websites/sites/{account_id}/email/health") && <MailHealth accountId={email.account_id} written={written} busy={busy}
      reader={{ customer: view === "customer", hostName, canWrite: email.live && allows("dns") }}
      onWrite={() => { change.reset(); reload(); setAsking(true); }} />}

    {!off && <MailRecords email={email} canWrite={email.live && allows("dns")} busy={change.busy === "dns"} disabled={busy} problem={change.failed("dns")} onOpen={change.reset} asking={asking} setAsking={setAsking}
      onWrite={() => apply("dns", "The DNS records were not all written.", () => writeEmailDns(email), "Wrote the email records into the DNS zone.").then((ok) => { if (ok) setWritten((n) => n + 1); return ok; })} />}

    {!off && admin && <SettingRows label="For you as the host" testId="email-admin">
      <SettingRow title="Allowance" level={2} state={`${sizeOf(email.allowance_mb)} for all this website's mailboxes.`}>
        {email.live && allows("allowance") && <Button variant="outline" disabled={busy} onClick={() => show({ kind: "allowance" })} data-testid="open-allowance">Change allowance</Button>}
      </SettingRow>
      {allows("disable") && <SettingRow title="Email for this website" level={2} state="On. The website cannot be deleted until email is off.">
        <Button variant="ghost" className="text-destructive" disabled={busy} onClick={() => show({ kind: "disable" })} data-testid="open-disable-email">Turn off email</Button>
      </SettingRow>}
    </SettingRows>}

    {email.recent.length > 0 && <Disclosure label="Recent changes" testId="email-recent">
      <ul role="list" className="flex flex-col gap-1 text-foreground">
        {recentChanges(email.recent, email.domain, sizeOf).map((c) => <li key={c.sequence} className="flex flex-wrap gap-x-2 wrap-anywhere">
          <span>{c.words}</span>
          <span className="text-muted-foreground">{dayLabel(c.recorded_at)} · {actorWords(c.actor, view === "customer", hostName)}</span>
        </li>)}
      </ul>
    </Disclosure>}

    {open?.kind === "create" && <NewMailboxDialog email={email} busy={change.busy === "create"} problem={change.failed("create")} onClose={close}
      onSave={(name, password, quotaMb) => void apply("create", "The mailbox was not made.", () => createMailbox(email, name, password, quotaMb), "Made the mailbox.")} />}
    {open?.kind === "several" && <SeveralMailboxesDialog email={email} onMade={replace} onFailed={reload} onClose={close} />}
    {open?.kind === "password" && <PasswordDialog email={email} mailbox={open.mailbox} busy={change.busy === "password"} problem={change.failed("password")} onClose={close}
      onSave={(password) => void apply("password", "The password was not changed.", () => setMailboxPassword(email, open.mailbox.name, password), `Set a new password for ${address(open.mailbox.name, email.domain)}.`)} />}
    {open?.kind === "quota" && <SizeDialog email={email} mailbox={open.mailbox} busy={change.busy === "quota"} problem={change.failed("quota")} onClose={close}
      onSave={(quotaMb) => void apply("quota", "The size was not changed.", () => setMailboxQuota(email, open.mailbox.name, quotaMb), `Changed the size of ${address(open.mailbox.name, email.domain)}.`)} />}
    {open?.kind === "delete" && <DeleteMailboxDialog email={email} mailbox={email.mailboxes.find((m) => m.name === open.mailbox.name) ?? open.mailbox} busy={change.busy === "delete"} problem={change.failed("delete")} onClose={close}
      onDelete={() => void apply("delete", "The mailbox was not deleted.", () => deleteMailbox({ ...email, version: seen }, open.mailbox.name), `Deleted ${address(open.mailbox.name, email.domain)}.`)} />}
    {open?.kind === "reply" && <ReplyDialog email={email} mailbox={open.mailbox} busy={change.busy === "reply"} problem={change.failed("reply")} onClose={close}
      onSave={(shown, draft) => applySettings("reply", "The automatic reply was not changed.", () => setReply(shown, draft), replyOutcome)} />}
    {open?.kind === "spam" && <SpamDialog email={email} mailbox={open.mailbox} busy={change.busy === "spam"} problem={change.failed("spam")} onClose={close}
      onSave={(shown, spam) => applySettings("spam", "The spam settings were not changed.", () => setSpam(shown, spam), (next) => `Saved the spam settings of ${address(next.name, next.domain)}.`)} />}
    {open?.kind === "forward" && <ForwarderDialog email={email} busy={change.busy === "forward"} problem={change.failed("forward")} onClose={close}
      onSave={(name, to) => void apply("forward", "The forwarder was not made.", () => createForwarder(email, name, to), `Made the forwarder ${address(name, email.domain)}.`)} />}
    {open?.kind === "forward-change" && <ForwarderDialog email={email} forwarder={open.forwarder} busy={change.busy === "forward-change"} problem={change.failed("forward-change")} onClose={close}
      onSave={(name, to) => void apply("forward-change", "The forwarder was not changed.", () => changeForwarder({ ...email, version: seen }, name, to), `Changed where ${address(name, email.domain)} passes mail on to.`)} />}
    {open?.kind === "forward-delete" && <DeleteForwarderDialog email={email} forwarder={open.forwarder} busy={change.busy === "forward-delete"} problem={change.failed("forward-delete")} onClose={close}
      onDelete={() => void apply("forward-delete", "The forwarder was not deleted.", () => deleteForwarder({ ...email, version: seen }, open.forwarder.name), `Deleted the forwarder ${address(open.forwarder.name, email.domain)}.`)} />}
    {open?.kind === "catch-all" && <CatchAllDialog email={email} busy={change.busy === "catch-all"} problem={change.failed("catch-all")} onClose={close}
      onSave={(name) => void apply("catch-all", "The catch-all was not changed.", () => setCatchAll({ ...email, version: seen }, name), name ? `Mail for addresses that do not exist now goes to ${address(name, email.domain)}.` : "Mail for addresses that do not exist is now refused.")} />}
    {open?.kind === "allowance" && <AllowanceDialog email={email} busy={change.busy === "allowance" || change.busy === "enable"} problem={change.failed("allowance") ?? change.failed("enable")} onClose={close}
      onSave={(mb) => void (email.hosted
        ? apply("allowance", "The allowance was not changed.", () => setAllowance(email, mb), "Changed the allowance.")
        : apply("enable", "Email was not turned on.", () => enableEmail(email, mb), "Email is on. Make a mailbox next."))} />}
    {open?.kind === "disable" && <DisableDialog email={email} busy={change.busy === "disable"} problem={change.failed("disable")} onClose={close}
      onDisable={(domain) => void apply("disable", "Email was not turned off.", () => disableEmail(email, domain), "Email is off. Its mailboxes and mail were deleted.")} />}
  </div>;
}
