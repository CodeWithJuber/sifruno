import { useRef, useState } from "react";
import type { ChangeEvent, FormEvent } from "react";
import { KeyRound, ShieldCheck, TriangleAlert } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { Textarea } from "@/components/ui/textarea";
import { useLanguage } from "@/hooks/use-language";
import { t, tx } from "@/lib/i18n";
import { checkPem, fileTooLarge, ownEndWords, ownEnds } from "@/lib/own-certificate";
import type { PemBox } from "@/lib/own-certificate";
import { certificatesNotSetUp } from "@/lib/site-domains-api";
import type { SiteDomains } from "@/lib/site-domains-api";
import { BusyButton } from "@/websites/busy-button";
import type { Problem } from "@/websites/state";

// "Use your own certificate" on a website's Domains and SSL page: paste or
// choose a certificate and its private key, then see what it names, who
// issued it and when it ends, and go back to a free certificate. The key
// goes to this server once and is kept nowhere in the page: its box is
// emptied as soon as the server has answered, whatever the answer.

const maxRows = 8;

export function OwnCertificate({ site, admin, locked, busy, status, failure, onInstall, onFree }: {
  site: SiteDomains; admin: boolean; locked: boolean; busy?: "own-certificate" | "free-certificate"; status: string; failure?: Problem;
  onInstall: (certificate: string, privateKey: string) => Promise<boolean>; onFree: () => Promise<boolean>;
}) {
  const language = useLanguage();
  const own = site.https.source === "own" ? site.https.own : undefined;
  const live = site.state === "active";
  const [open, setOpen] = useState(false);
  const [asking, setAsking] = useState(false);
  const [chain, setChain] = useState("");
  const [key, setKey] = useState("");
  const [errors, setErrors] = useState<Partial<Record<PemBox, string>>>({});
  const chainRef = useRef<HTMLTextAreaElement>(null);
  const keyRef = useRef<HTMLTextAreaElement>(null);
  const ends = ownEnds(site.https.not_after, new Date(), globalThis.panelLocale ?? language);
  const freeOff = certificatesNotSetUp(site);

  const forget = () => { setKey(""); if (keyRef.current) keyRef.current.value = ""; };
  const close = () => { forget(); setChain(""); setErrors({}); setOpen(false); };

  const choose = (box: PemBox) => async (event: ChangeEvent<HTMLInputElement>) => {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) return;
    if (fileTooLarge(file.size)) { setErrors((was) => ({ ...was, [box]: t("This is larger than 64 KB, so it is not a certificate or a key. Choose the file your certificate provider gave you.") })); return; }
    const text = await file.text();
    if (box === "certificate") setChain(text); else setKey(text);
    setErrors((was) => ({ ...was, [box]: undefined }));
  };

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (locked) return;
    const found = { certificate: checkPem("certificate", chain, t), key: checkPem("key", key, t) };
    setErrors(found);
    if (found.certificate) { chainRef.current?.focus(); return; }
    if (found.key) { keyRef.current?.focus(); return; }
    const sent = key;
    // The box is emptied before the answer comes, so a slow answer leaves
    // no key on the screen.
    forget();
    const ok = await onInstall(chain, sent);
    if (ok) close();
  };

  const form = open && live && <form method="post" className="flex max-w-2xl flex-col gap-4" onSubmit={(event) => void submit(event)} noValidate data-testid="own-certificate-form">
    <Field data-invalid={errors.certificate ? true : undefined}>
      <FieldLabel htmlFor="own-certificate-chain">{t("Certificate")}</FieldLabel>
      <Textarea id="own-certificate-chain" ref={chainRef} name="certificate" rows={maxRows} spellCheck={false} autoComplete="off" translate="no" dir="ltr"
        className="max-h-64 font-mono text-xs" value={chain} aria-invalid={errors.certificate ? true : undefined} aria-describedby="own-certificate-chain-hint"
        onChange={(event) => { setChain(event.target.value); setErrors((was) => ({ ...was, certificate: undefined })); }} data-testid="own-certificate-chain" />
      <FieldDescription id="own-certificate-chain-hint">{t("Your certificate, then the intermediate certificates your provider gave you (the CA bundle). Paste them, or choose the file.")}</FieldDescription>
      <input type="file" accept=".pem,.crt,.cer,.ca-bundle,.txt" className="w-fit max-w-full text-sm file:me-3 file:rounded-md file:border file:border-border file:bg-card file:px-3 file:py-1"
        aria-label={t("Choose the certificate file")} onChange={(event) => void choose("certificate")(event)} data-testid="own-certificate-chain-file" />
      {errors.certificate && <FieldError data-testid="own-certificate-chain-error">{errors.certificate}</FieldError>}
    </Field>
    <Field data-invalid={errors.key ? true : undefined}>
      <FieldLabel htmlFor="own-certificate-key">{t("Private key")}</FieldLabel>
      <Textarea id="own-certificate-key" ref={keyRef} name="private-key" rows={maxRows} spellCheck={false} autoComplete="off" autoCorrect="off" autoCapitalize="off" translate="no" dir="ltr"
        className="max-h-64 font-mono text-xs" value={key} aria-invalid={errors.key ? true : undefined} aria-describedby="own-certificate-key-hint"
        onChange={(event) => { setKey(event.target.value); setErrors((was) => ({ ...was, key: undefined })); }} data-testid="own-certificate-key" />
      <FieldDescription id="own-certificate-key-hint" className="flex items-start gap-2">
        <KeyRound className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" />
        <span>{t("The key stays on this server. It goes to the web server only: the panel does not keep it and never shows it again.")}</span>
      </FieldDescription>
      <input type="file" accept=".pem,.key,.txt" className="w-fit max-w-full text-sm file:me-3 file:rounded-md file:border file:border-border file:bg-card file:px-3 file:py-1"
        aria-label={t("Choose the private key file")} onChange={(event) => void choose("key")(event)} data-testid="own-certificate-key-file" />
      {errors.key && <FieldError data-testid="own-certificate-key-error">{errors.key}</FieldError>}
    </Field>
    {failure && busy === undefined && <ProblemAlert problem={failure} testId="own-certificate-problem" />}
    <div className="flex flex-wrap gap-2">
      <BusyButton type="submit" busy={busy === "own-certificate"} busyLabel={t("Installing the certificate…")} disabled={locked} data-testid="own-certificate-install">{t("Install certificate")}</BusyButton>
      <Button type="button" variant="outline" disabled={busy === "own-certificate"} onClick={close} data-testid="own-certificate-cancel">{t("Cancel")}</Button>
    </div>
  </form>;

  const freeDialog = <Dialog open={asking} onOpenChange={(next) => { if (!busy) setAsking(next); }}>
    <DialogContent className="sm:max-w-md" data-testid="free-certificate-dialog">
      <DialogHeader>
        <DialogTitle>{t("Go back to a free certificate?")}</DialogTitle>
        <DialogDescription className="wrap-anywhere">{tx("The panel asks Let's Encrypt for a certificate for {domain} and its other domains, and renews it by itself from then on. Your own certificate stays in force until the free one is installed.", { domain: <bdi key="domain" translate="no">{site.domain}</bdi> })}</DialogDescription>
      </DialogHeader>
      {failure && busy === undefined && <ProblemAlert problem={failure} testId="free-certificate-problem" />}
      <DialogFooter>
        <DialogClose render={<Button type="button" variant="outline" />} disabled={Boolean(busy)}>{t("Cancel")}</DialogClose>
        <BusyButton busy={busy === "free-certificate"} busyLabel={t("Asking for a free certificate…")} disabled={locked}
          onClick={() => void onFree().then((ok) => { if (ok) setAsking(false); })} data-testid="free-certificate-confirm">{t("Go back to a free certificate")}</BusyButton>
      </DialogFooter>
    </DialogContent>
  </Dialog>;

  if (!own) {
    if (!live) return null;
    return <SettingRows id="own-certificate" className="scroll-mt-20" label={t("Use your own certificate")} testId="own-certificate-section" data-own="false">
      <SettingRow level={2} title={t("Use your own certificate")} state={t("For a certificate you bought elsewhere, or one from your own authority. While it is in use, the panel does not get or renew free certificates for this website.")}
        below={<>{form}{status && !open && <p className="text-sm" data-testid="own-certificate-status">{status}</p>}</>}>
        {!open && <Button variant="outline" onClick={() => setOpen(true)} disabled={locked} data-testid="own-certificate-open">{t("Use your own certificate")}</Button>}
      </SettingRow>
    </SettingRows>;
  }

  const trustNote = !own.trusted && <Alert variant="warning" data-testid="own-certificate-untrusted">
    <TriangleAlert aria-hidden="true" />
    <AlertDescription>{t("Browsers do not know the authority that issued it. Visitors see a security warning unless their devices trust that authority.")}</AlertDescription>
  </Alert>;
  const notNamed = own.not_named.length > 0 && !own.free_asked && <Alert variant="warning" data-testid="own-certificate-not-named">
    <TriangleAlert aria-hidden="true" />
    <AlertDescription className="wrap-anywhere">{tx("It does not name {names}, so those domains are served over http. Install a certificate that names them too, or go back to a free certificate.", {
      names: <bdi key="names" translate="no">{own.not_named.join(", ")}</bdi>,
    })}</AlertDescription>
  </Alert>;

  return <SettingRows id="own-certificate" className="scroll-mt-20" label={t("Your own certificate")} testId="own-certificate-section" data-own="true" data-free-asked={String(own.free_asked)}>
    <SettingRow level={2} title={<span className="inline-flex items-center gap-2"><ShieldCheck className="size-4 text-success" aria-hidden="true" />{t("Your own certificate")}</span>}
      state={<dl className="grid grid-cols-[auto_1fr] gap-x-3 gap-y-1" data-testid="own-certificate-details">
        <dt>{t("Names")}</dt><dd className="text-foreground wrap-anywhere" data-testid="own-certificate-names"><bdi translate="no">{own.names.join(", ")}</bdi></dd>
        <dt>{t("Issued by")}</dt><dd className="text-foreground wrap-anywhere" data-testid="own-certificate-issuer"><bdi dir="auto">{own.issuer}</bdi></dd>
        <dt>{t("Ends")}</dt><dd className="text-foreground" data-testid="own-certificate-ends">{ends ? <bdi className="tabular-nums">{ends.day}</bdi> : t("Not known")}</dd>
      </dl>}
      below={<>
        <p className="max-w-prose text-sm text-muted-foreground" data-testid="own-certificate-end-words">{ownEndWords(own, ends, t)}</p>
        {trustNote}
        {notNamed}
        {freeOff && <p className="max-w-prose text-sm text-muted-foreground" data-testid="own-certificate-free-off">{admin
          ? t("Certificates are not set up on this server, so there is no free certificate to go back to.")
          : t("Free certificates are not set up for this website, so the only way to renew it is to install a new one.")}</p>}
        {status && !open && <p className="text-sm" data-testid="own-certificate-status">{status}</p>}
        {failure && busy === undefined && !open && !asking && <ProblemAlert problem={failure} testId="own-certificate-problem" />}
        {form}
      </>}>
      {live && !open && <Button variant="outline" onClick={() => setOpen(true)} disabled={locked} data-testid="own-certificate-open">{t("Install a new certificate")}</Button>}
      {live && !own.free_asked && !freeOff && <Button variant="outline" onClick={() => setAsking(true)} disabled={locked} data-testid="free-certificate-open">{t("Go back to a free certificate")}</Button>}
    </SettingRow>
    {freeDialog}
  </SettingRows>;
}
