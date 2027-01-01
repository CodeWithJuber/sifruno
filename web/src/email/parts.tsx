import { useState } from "react";
import { KeyRound } from "lucide-react";
import { CopyValue } from "@/components/dns-help";
import { ShowSecret } from "@/components/show-secret";
import { Button } from "@/components/ui/button";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { formatBytes } from "@/lib/format";
import { generatePassword } from "@/lib/website-email-api";
import type { SizeUnit } from "@/lib/website-email-api";

// The pieces the Email page's sections and dialogs share.

export const panel = "flex scroll-mt-20 flex-col gap-3 rounded-lg border border-border bg-card p-4 md:p-6";
export const sizeOf = (mb: number) => formatBytes(mb * 1024 * 1024);

// A password typed or generated, shown on request, with a Copy button: the
// panel cannot show it again once it is set. A mailbox's, and with an id of
// its own a protected folder's (SiteProtection.tsx).
export function PasswordField({ id = "mailbox-password", value, onChange, error }: { id?: string; value: string; onChange: (value: string) => void; error?: string }) {
  const [shown, setShown] = useState(false);
  return <Field data-invalid={error ? true : undefined}>
    <FieldLabel htmlFor={id}>Password</FieldLabel>
    <div className="flex gap-2">
      <Input id={id} type={shown ? "text" : "password"} dir="ltr" value={value} autoComplete="new-password" spellCheck={false} autoCapitalize="none" className="font-mono"
        aria-describedby={error ? `${id}-hint ${id}-error` : `${id}-hint`} aria-invalid={error ? true : undefined} onChange={(e) => onChange(e.target.value)} data-testid={id} />
      <ShowSecret shown={shown} onToggle={setShown} controls={id} testId="show-password" />
    </div>
    <div className="flex flex-wrap items-center gap-2">
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={() => { onChange(generatePassword()); setShown(true); }} data-testid="generate-password">
        <KeyRound aria-hidden="true" />Generate a password
      </Button>
    </div>
    {shown && value && <CopyValue value={value} label="password" testId="password-value" />}
    <FieldDescription id={`${id}-hint`}>At least 8 characters. Keep it somewhere safe: the panel does not show it again.</FieldDescription>
    {error && <FieldError id={`${id}-error`} data-testid={`${id}-error`}>{error}</FieldError>}
  </Field>;
}

// A size as a number and its unit.
export function SizeField({ id, label, value, unit, onChange, hint, error }: {
  id: string; label: string; value: string; unit: SizeUnit; onChange: (value: string, unit: SizeUnit) => void; hint?: string; error?: string;
}) {
  return <Field data-invalid={error ? true : undefined}>
    <FieldLabel htmlFor={id}>{label}</FieldLabel>
    <div className="flex gap-2">
      <Input id={id} value={value} inputMode="decimal" autoComplete="off" className="w-28" aria-describedby={hint ? `${id}-hint` : undefined} aria-invalid={error ? true : undefined}
        onChange={(e) => onChange(e.target.value, unit)} data-testid={id} />
      <NativeSelect aria-label={`Unit of the ${label.toLowerCase()}`} value={unit} onChange={(e) => onChange(value, e.target.value as SizeUnit)} data-testid={`${id}-unit`}>
        <NativeSelectOption value="MB">MB</NativeSelectOption>
        <NativeSelectOption value="GB">GB</NativeSelectOption>
      </NativeSelect>
    </div>
    {hint && <FieldDescription id={`${id}-hint`}>{hint}</FieldDescription>}
    {error && <FieldError data-testid={`${id}-error`}>{error}</FieldError>}
  </Field>;
}

// A link to a part of the page (/email#email-website) opens that part.
export const linkedTo = (id: string) => window.location.hash === `#${id}`;
