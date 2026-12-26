import { useEffect, useRef, useState } from "react";
import type { FormEvent } from "react";
import { CopyValue } from "@/components/dns-help";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { StatusLight } from "@/components/ui/status-light";
import { beforeMoving, dsRule, keyWords, moreKeys, signedIntro, signedNoKeys, signEffects, signIntro, stopEffects } from "@/lib/dnssec";
import type { DsResult } from "@/lib/dnssec";
import { checkConfirmDomain } from "@/lib/site-backups-api";
import type { DnsKey, WebsiteDns } from "@/lib/website-dns-api";
import { BusyButton } from "./busy-button";

// DNSSEC on a website's DNS zone: whether the zone is signed, and the DS
// record its registrar needs, for an admin and a customer. An admin signs
// the zone and stops signing it, each behind a dialog. What the registrar
// has comes from "Check the name servers" above (ds). Beside the DS record
// stands when it may go to the registrar, until a check found it there.
// signedOn is when the panel signed the zone, in words.

export function DnssecBox({ zone, ds, signedOn, admin, canCheck, busy, onSign, onStop }: {
  zone: WebsiteDns; ds?: DsResult; signedOn?: string; admin: boolean; canCheck: boolean; busy: boolean; onSign?: () => void; onStop?: () => void;
}) {
  return <div className="flex flex-col gap-3 rounded-lg border border-border p-3 text-sm" data-testid="dnssec" data-signed={String(zone.signed)}>
    <div className="flex flex-wrap items-center gap-3">
      <h4 className="text-foreground">DNSSEC</h4>
      {zone.signed && <Badge variant="outline" data-testid="dnssec-signed">Signed</Badge>}
    </div>
    {!zone.signed && <p className="text-muted-foreground" data-testid="dnssec-intro">{signIntro(admin)}</p>}
    {zone.signed && <>
      <p className="text-foreground" data-testid="dnssec-intro">{zone.keys.length > 0 ? signedIntro : signedNoKeys}</p>
      {zone.keys.length > 0 && <>
        {ds
          ? <StatusLight tone={ds.tone} label={ds.label} />
          : canCheck && <p className="text-muted-foreground" data-testid="dnssec-unchecked">“Check the name servers” above says whether the registrar has it.</p>}
        {(!ds || ds.enter) && <p className="text-foreground" data-testid="dnssec-when">{ds?.enter ?? dsRule(signedOn)}</p>}
        {zone.keys.length > 1 && <p className="text-foreground" data-testid="dnssec-more-keys">{moreKeys}</p>}
        <ul role="list" className="flex flex-col gap-3">{zone.keys.map((key) => <SignedKey key={key.digest} zoneKey={key} />)}</ul>
      </>}
      <p className="text-muted-foreground" data-testid="dnssec-before-moving">{beforeMoving}</p>
    </>}
    {!zone.signed && onSign && <div><Button variant="outline" disabled={busy} onClick={onSign} data-testid="open-sign-dns">Sign this zone (DNSSEC)</Button></div>}
    {zone.signed && onStop && <div><Button variant="ghost" className="text-destructive" disabled={busy} onClick={onStop} data-testid="open-unsign-dns">Stop signing</Button></div>}
  </div>;
}

function SignedKey({ zoneKey }: { zoneKey: DnsKey }) {
  const words = keyWords(zoneKey);
  return <li className="flex min-w-0 flex-col gap-2 rounded-lg bg-muted/50 p-3" data-testid="dnssec-key" data-key-tag={zoneKey.key_tag}>
    <span className="text-foreground">DS record</span>
    <Parts parts={words.ds} prefix="ds" />
    <div className="flex min-w-0 flex-col gap-1">
      <span className="text-muted-foreground">In one line</span>
      <CopyValue value={words.whole} label="DS record" testId="ds-whole" />
    </div>
    <details data-testid="dnskey">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline pointer-coarse:py-3">The registrar asks for a DNSKEY instead</summary>
      <div className="mt-2 flex min-w-0 flex-col gap-2">
        <Parts parts={words.dnskey} prefix="dnskey" />
        <div className="flex min-w-0 flex-col gap-1">
          <span className="text-muted-foreground">In one line</span>
          <CopyValue value={words.wholeKey} label="DNSKEY" testId="dnskey-whole" />
        </div>
      </div>
    </details>
  </li>;
}

function Parts({ parts, prefix }: { parts: { id: string; label: string; value: string; name?: string }[]; prefix: string }) {
  return <dl className="grid min-w-0 gap-x-4 gap-y-1 sm:grid-cols-[max-content_minmax(0,1fr)]">
    {parts.map((part) => <div key={part.id} className="contents">
      <dt className="text-muted-foreground sm:py-0.5">{part.label[0].toUpperCase() + part.label.slice(1)}</dt>
      <dd className="flex min-w-0 flex-wrap items-center gap-x-2">
        <CopyValue value={part.value} label={part.label} testId={`${prefix}-${part.id}`} />
        {part.name && <span className="text-muted-foreground" translate="no">{part.name}</span>}
      </dd>
    </div>)}
  </dl>;
}

export function SignDialog({ open, domain, busy, problem, onClose, onSign }: { open: boolean; domain: string; busy: boolean; problem?: Problem; onClose: () => void; onSign: () => void }) {
  return <Dialog open={open} onOpenChange={(next) => { if (!next && !busy) onClose(); }}>
    <DialogContent className="sm:max-w-lg" showCloseButton={false} data-testid="sign-dns-dialog">
      <DialogHeader>
        <DialogTitle className="wrap-anywhere leading-snug">Sign the DNS zone of <bdi translate="no">{domain}</bdi>?</DialogTitle>
        <DialogDescription>This server makes a key and signs every answer of the zone with it (DNSSEC).</DialogDescription>
      </DialogHeader>
      <Effects items={signEffects} />
      {problem && <ProblemAlert problem={problem} testId="sign-dns-problem" />}
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid="cancel-sign-dns">Not now</DialogClose>
        <BusyButton type="button" busy={busy} busyLabel="Signing…" onClick={onSign} data-testid="confirm-sign-dns">Sign this zone</BusyButton>
      </DialogFooter>
    </DialogContent>
  </Dialog>;
}

export function StopSigningDialog({ open, domain, busy, problem, typeDomain, onClose, onStop }: { open: boolean; domain: string; busy: boolean; problem?: Problem; typeDomain: boolean; onClose: () => void; onStop: (typed: string) => void }) {
  return <Dialog open={open} onOpenChange={(next) => { if (!next && !busy) onClose(); }}>
    <DialogContent className="sm:max-w-lg" showCloseButton={false} data-testid="unsign-dns-dialog">
      <DialogHeader>
        <DialogTitle className="wrap-anywhere leading-snug">Stop signing the DNS zone of <bdi translate="no">{domain}</bdi>?</DialogTitle>
        <DialogDescription>This server answers for the domain without DNSSEC signatures again.</DialogDescription>
      </DialogHeader>
      {!typeDomain && <Effects items={stopEffects} />}
      {problem && <ProblemAlert problem={problem} testId="unsign-dns-problem" />}
      <StopForm id="unsign-confirm" domain={domain} busy={busy} typeDomain={typeDomain} keep="Keep it signed" go="Stop signing" going="Stopping…" testId="unsign-dns" onGo={onStop} />
    </DialogContent>
  </Dialog>;
}

export const Effects = ({ items }: { items: readonly string[] }) => <ul className="flex list-disc flex-col gap-2 ps-5 text-sm text-foreground">{items.map((text) => <li key={text}>{text}</li>)}</ul>;

// The end of a dialog that stops a signed zone. Once the server refused for
// the DS record, the domain has to be typed to go on.
export function StopForm({ id, domain, busy, typeDomain, keep, go, going, testId, onGo }: { id: string; domain: string; busy: boolean; typeDomain: boolean; keep: string; go: string; going: string; testId: string; onGo: (typed: string) => void }) {
  const [typed, setTyped] = useState("");
  const [error, setError] = useState<string>();
  const input = useRef<HTMLInputElement>(null);
  useEffect(() => { if (!typeDomain) { setTyped(""); setError(undefined); } }, [typeDomain]);
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const wrong = typeDomain ? checkConfirmDomain(domain, typed) : undefined;
    setError(wrong);
    if (wrong) input.current?.focus();
    else onGo(typeDomain ? typed : "");
  };
  return <form method="post" className="contents" onSubmit={submit} noValidate>
    {typeDomain && <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor={id}><span>To do it anyway and accept that the domain may stop working, type <span className="font-mono wrap-anywhere" translate="no">{domain}</span></span></FieldLabel>
      <Input ref={input} id={id} name="confirm_domain" className="font-mono" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no" required
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : undefined} value={typed} onChange={(e) => { setTyped(e.target.value); if (error) setError(checkConfirmDomain(domain, e.target.value)); }} data-testid={`${testId}-domain`} />
      {error && <FieldError id={`${id}-error`} data-testid={`${testId}-domain-error`}>{error}</FieldError>}
    </Field>}
    <DialogFooter>
      <DialogClose render={<Button type="button" variant="outline" />} disabled={busy} data-testid={`cancel-${testId}`}>{keep}</DialogClose>
      <BusyButton type="submit" variant="destructive" busy={busy} busyLabel={going} data-testid={`confirm-${testId}`}>{typeDomain ? `${go} anyway` : go}</BusyButton>
    </DialogFooter>
  </form>;
}
