import { useEffect, useId, useRef, useState } from "react";
import type { FormEvent } from "react";
import { LoaderCircle, Send } from "lucide-react";
import { EmailOutcome } from "@/components/email-outcome";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { emailSetupLink, getAccount, linkOutcome, linkToken, plainAddress, readAccountRoute, setupLinkEmailURL, whatFailed } from "@/lib/outmail-api";
import type { TestResult } from "@/lib/outmail-api";
import { useShell } from "@/shell/context";
import { useChange } from "@/websites/state";

const sendRoute = `POST ${setupLinkEmailURL}`;

// Beside a new setup link of a login that is turned off, or whose customer is.
export const LinkOpensNothing = () => <div className="text-sm text-muted-foreground" data-testid="setup-link-email-off">Sign-in is turned off for them, so this link opens nothing until you turn it on.</div>;

// Beside a customer's setup link that was just made: the panel emails it,
// through the account on Settings. For an admin only. The server writes the
// message, with the words "Copy message" copies. Nothing is offered while
// the account cannot be read, or for a link without the panel's own address,
// which the note about that address explains. off: sign-in is turned off for
// the login, or for the customer it belongs to. onBusy: an email is on its way,
// and the dialog must stay until its result is shown.
export function EmailSetupLink({ username, link, email, off = false, onBusy }: { username: string; link: string; email?: string; off?: boolean; onBusy: (busy: boolean) => void }) {
  const { viewer } = useShell();
  const token = linkToken(link);
  const allowed = Boolean(token) && viewer.can(readAccountRoute) && viewer.can(sendRoute);
  const [account, setAccount] = useState<"set" | "none">();
  const [to, setTo] = useState(email ?? "");
  const [wrong, setWrong] = useState("");
  const [sent, setSent] = useState<{ result: TestResult; to: string }>();
  const change = useChange<"link">();
  const field = useRef<HTMLInputElement>(null);
  const id = useId();
  useEffect(() => {
    if (!allowed) return;
    const controller = new AbortController();
    getAccount({ signal: controller.signal }).then((a) => { if (!controller.signal.aborted) setAccount(a.set ? "set" : "none"); }, () => { /* The link can still be copied. */ });
    return () => controller.abort();
  }, [allowed]);
  const busy = change.busy === "link";
  useEffect(() => { onBusy(busy); }, [busy, onBusy]);
  if (off) return <LinkOpensNothing />;
  if (!allowed || !token || !account) return null;
  if (account === "none") return <div className="text-sm text-muted-foreground" data-testid="setup-link-email-none">The panel can also email a link itself, once you save an email account on Settings, under Alerts.</div>;
  const send = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const typed = to.trim();
    if (!/^[^\s@<>]+@[^\s@<>]+$/.test(typed)) { setWrong("Enter one email address, such as customer@example.com."); field.current?.focus(); return; }
    const address = plainAddress(typed);
    if (!address) { setWrong("The panel can only send to an address in plain letters (a to z), without accents. Copy the link and send it yourself."); field.current?.focus(); return; }
    setWrong(""); setSent(undefined);
    void change.run("link", whatFailed.link, () => emailSetupLink(username, token, address, viewer.session?.csrf_token ?? ""), (result) => { setSent({ result, to: address }); return ""; });
  };
  const outcome = sent && linkOutcome(sent.result, sent.to);
  const failed = change.failed("link");
  return <form className="flex flex-col gap-2" onSubmit={send} noValidate data-testid="setup-link-email">
    <Field data-invalid={wrong ? true : undefined}>
      <FieldLabel htmlFor={`${id}-to`}>Or email it to them</FieldLabel>
      <div className="flex flex-col gap-2 sm:flex-row">
        <Input ref={field} id={`${id}-to`} type="email" autoComplete="off" spellCheck={false} dir="ltr" className="min-w-0 flex-1" value={to} disabled={busy} aria-invalid={wrong ? true : undefined}
          aria-describedby={[`${id}-hint`, wrong ? `${id}-wrong` : ""].filter(Boolean).join(" ")} onChange={(event) => { setTo(event.target.value); setWrong(""); }} data-testid="setup-link-email-to" />
        <Button type="submit" variant="outline" className="min-w-24" disabled={busy} focusableWhenDisabled data-testid="setup-link-email-send">
          {busy ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Send className="rtl:-scale-x-100" aria-hidden="true" data-icon="inline-start" />}{busy ? "Sending…" : "Send email"}
        </Button>
      </div>
      <FieldDescription id={`${id}-hint`} className="text-start">The panel sends the link with what they need and where they sign in afterwards. Whoever reads that mailbox first can take the login, so check the address.</FieldDescription>
      {wrong && <FieldError id={`${id}-wrong`} data-testid="setup-link-email-wrong"><span className="sr-only">Error: </span>{wrong}</FieldError>}
    </Field>
    {failed && <ProblemAlert problem={failed} testId="setup-link-email-problem" />}
    {sent && outcome && <EmailOutcome result={{ ...sent.result, next: outcome.next }} headline={outcome.headline} testId="setup-link-email-result" />}
  </form>;
}
