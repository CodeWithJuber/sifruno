import { useState } from "react";
import { Menu } from "@base-ui/react/menu";
import { Ellipsis, Eye, EyeOff, KeyRound } from "lucide-react";
import { CopyValue } from "@/components/dns-help";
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
// panel cannot show it again once it is set.
export function PasswordField({ value, onChange, error }: { value: string; onChange: (value: string) => void; error?: string }) {
  const [shown, setShown] = useState(false);
  return <Field data-invalid={error ? true : undefined}>
    <FieldLabel htmlFor="mailbox-password">Password</FieldLabel>
    <div className="flex gap-2">
      <Input id="mailbox-password" type={shown ? "text" : "password"} dir="ltr" value={value} autoComplete="new-password" spellCheck={false} autoCapitalize="none" className="font-mono"
        aria-describedby="mailbox-password-hint" aria-invalid={error ? true : undefined} onChange={(e) => onChange(e.target.value)} data-testid="mailbox-password" />
      <Button type="button" variant="outline" size="icon" className="shrink-0 pointer-coarse:size-11" aria-pressed={shown} onClick={() => setShown(!shown)} data-testid="show-password">
        {shown ? <EyeOff aria-hidden="true" /> : <Eye aria-hidden="true" />}<span className="sr-only">Show the password</span>
      </Button>
    </div>
    <div className="flex flex-wrap items-center gap-2">
      <Button type="button" variant="outline" size="sm" className="pointer-coarse:min-h-11" onClick={() => { onChange(generatePassword()); setShown(true); }} data-testid="generate-password">
        <KeyRound aria-hidden="true" />Generate a password
      </Button>
    </div>
    {shown && value && <CopyValue value={value} label="password" testId="password-value" />}
    <FieldDescription id="mailbox-password-hint">At least 8 characters. Keep it somewhere safe: the panel does not show it again.</FieldDescription>
    {error && <FieldError data-testid="mailbox-password-error">{error}</FieldError>}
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

export interface RowAction { label: string; onPick: () => void; testId: string; danger?: boolean }

// A row's actions in a Base UI menu: the design system has no menu component
// yet, so it is built from the tokens of an overlay.
export function RowMenu({ label, actions, disabled, testId }: { label: string; actions: RowAction[]; disabled: boolean; testId: string }) {
  return <Menu.Root>
    <Menu.Trigger render={<Button variant="ghost" size="icon-sm" className="pointer-coarse:size-11" disabled={disabled} data-testid={testId} />}>
      <Ellipsis aria-hidden="true" /><span className="sr-only">{label}</span>
    </Menu.Trigger>
    <Menu.Portal>
      <Menu.Positioner align="end" sideOffset={4} className="z-50 outline-none">
        <Menu.Popup className="min-w-48 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none">
          {actions.map((action) => <Menu.Item key={action.testId} onClick={action.onPick} data-testid={action.testId}
            className={`flex min-h-9 cursor-default items-center rounded-lg px-3 text-sm outline-none select-none data-highlighted:bg-muted pointer-coarse:min-h-11 ${action.danger ? "text-destructive" : "text-foreground"}`}>
            {action.label}
          </Menu.Item>)}
        </Menu.Popup>
      </Menu.Positioner>
    </Menu.Portal>
  </Menu.Root>;
}

// A link to a part of the page (/email#email-website) opens that part.
export const linkedTo = (id: string) => window.location.hash === `#${id}`;
