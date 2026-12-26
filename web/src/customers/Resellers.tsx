import { useRef, useState } from "react";
import type { FormEvent } from "react";
import { Check, Info, LoaderCircle, Undo2 } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { maxResellerCustomers } from "@/lib/customers-api";
import type { CustomerLogin } from "@/lib/customers-api";
import { aboutResellers, checkCustomers, endWords, limitHint, resellerStays } from "@/lib/resellers";

// An admin's dialogs about resellers, inside the Customers page's own
// (Customers.tsx). Their words are in lib/resellers.ts.

// Make a customer a reseller, change how many customers it may have, or end
// it. under: the customers it has now. capacity: the logins this server keeps.
export function ResellerForm({ login, under, capacity, save, onDone, onCancel }: {
  login: CustomerLogin; under: readonly string[]; capacity: number; save: (login: CustomerLogin, customers: number) => Promise<Problem | undefined>;
  onDone: () => void; onCancel: () => void;
}) {
  const limit = login.reseller?.customers;
  const [value, setValue] = useState(String(limit ?? 10));
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState<"save" | "end">();
  const [problem, setProblem] = useState<Problem>();
  const field = useRef<HTMLInputElement>(null);
  const check = (text: string) => checkCustomers(text, under.length, maxResellerCustomers);
  const send = async (kind: "save" | "end", customers: number) => {
    setBusy(kind); setProblem(undefined);
    const refused = await save(login, customers);
    if (!refused) { onDone(); return; }
    setProblem(refused); setBusy(undefined);
  };
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy) return;
    const wrong = check(value);
    setError(wrong);
    if (wrong) { field.current?.focus(); return; }
    void send("save", Number(value.trim()));
  };
  return <form method="post" noValidate onSubmit={submit} className="grid gap-4" data-testid="reseller-form">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{limit === undefined ? <>Make <bdi translate="no">{login.username}</bdi> a reseller</> : <>Reseller limit of <bdi translate="no">{login.username}</bdi></>}</DialogTitle>
      <DialogDescription className="text-start" data-testid="reseller-about">{aboutResellers}</DialogDescription>
    </DialogHeader>
    <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor="reseller-customers">How many customers it may have</FieldLabel>
      <FieldDescription id="reseller-customers-hint" className="text-start">{limitHint(limit === undefined ? undefined : under.length, maxResellerCustomers, capacity)}</FieldDescription>
      <Input id="reseller-customers" ref={field} type="text" inputMode="numeric" autoComplete="off" maxLength={9} className="max-w-32 tabular-nums" value={value}
        aria-invalid={error ? true : undefined} aria-describedby={error ? "reseller-customers-hint reseller-customers-error" : "reseller-customers-hint"}
        onChange={(event) => { setValue(event.target.value); if (error) setError(check(event.target.value)); }} data-testid="reseller-customers" />
      {error && <FieldError id="reseller-customers-error" data-testid="reseller-customers-error">{error}</FieldError>}
    </Field>
    {limit !== undefined && <div className="flex flex-col items-start gap-2 text-sm text-muted-foreground wrap-anywhere">
      <span data-testid="reseller-end-words">{endWords(login.username, under.length)}</span>
      {under.length === 0 && <Button type="button" variant="outline" size="sm" disabled={Boolean(busy)} onClick={() => void send("end", 0)} data-testid="end-reseller">
        {busy === "end" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Undo2 aria-hidden="true" data-icon="inline-start" />}Make it an ordinary customer
      </Button>}
    </div>}
    {problem && <ProblemAlert problem={problem} testId="reseller-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={Boolean(busy)} onClick={onCancel}>Cancel</Button>
      <Button type="submit" disabled={Boolean(busy)} data-testid="confirm-reseller">
        {busy === "save" ? <LoaderCircle className="motion-safe:animate-spin" aria-hidden="true" data-icon="inline-start" /> : <Check aria-hidden="true" data-icon="inline-start" />}
        {busy === "save" ? "Saving…" : limit === undefined ? "Make a reseller" : "Save limit"}
      </Button>
    </DialogFooter>
  </form>;
}

// Remove login or Close customer, asked for a reseller that still has
// customers: the server refuses it, so the dialog says what comes first.
export function ResellerStays({ username, under, onShow, onClose }: { username: string; under: readonly string[]; onShow: () => void; onClose: () => void }) {
  const words = resellerStays(username, under);
  return <div className="grid gap-4" data-testid="reseller-stays">
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">{words.title}</DialogTitle>
      <DialogDescription className="text-start wrap-anywhere">{words.text}</DialogDescription>
    </DialogHeader>
    <Alert variant="info">
      <Info aria-hidden="true" />
      <AlertTitle>What to do first</AlertTitle>
      <AlertDescription className="wrap-anywhere">{words.next}</AlertDescription>
    </Alert>
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onClose}>Close</Button>
      <Button type="button" autoFocus onClick={onShow} data-testid="show-resellers-customers">{under.length === 1 ? "Show its customer" : "Show its customers"}</Button>
    </DialogFooter>
  </div>;
}
