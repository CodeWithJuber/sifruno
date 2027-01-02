import { loginState } from "@/lib/customers-api";
import type { CustomerLogin } from "@/lib/customers-api";
import { resellerMenuLabel } from "@/lib/resellers";
import { menuLabel } from "@/lib/customer-websites";
import type { Job } from "@/lib/customer-websites";
import { closeMenuLabel } from "@/customers/CloseCustomer";
import { RowItem, RowMenu, RowSeparator } from "@/components/row-menu";

import type { Change } from "@/customers/common";

// A customer login's actions, the same in its row and on its page.

export function LoginMenu({ login, disabled, onChange, onProfile, onPeople, onReseller, onTurnOn, jobs, onJob, onClose }: { login: CustomerLogin; disabled: boolean; onChange: (change: Change) => void; onProfile?: () => void; onPeople?: () => void; onReseller?: () => void; onTurnOn: () => void; jobs?: { suspend: number; resume: number }; onJob: (job: Job) => void; onClose?: () => void }) {
  return <RowMenu label={`More actions for ${login.username}`} disabled={disabled} testId="login-actions">
    <RowItem onClick={() => onChange({ kind: "websites", login })} testId="change-websites">Change websites</RowItem>
    {onProfile && <RowItem onClick={onProfile} testId="edit-profile">Edit name and email</RowItem>}
    {onPeople && <RowItem onClick={onPeople} testId="open-people">People who sign in</RowItem>}
    {onReseller && <RowItem onClick={onReseller} testId="open-reseller">{resellerMenuLabel(login)}</RowItem>}
    <RowSeparator />
    <RowItem onClick={() => onChange({ kind: "link", login })} testId="new-link">{login.setup === "done" ? "Reset sign-in" : "New setup link"}</RowItem>
    {login.disabled
      ? <RowItem onClick={onTurnOn} testId="turn-on">Turn on sign-in</RowItem>
      : <RowItem onClick={() => onChange({ kind: "off", login })} testId="turn-off">Turn off sign-in</RowItem>}
    {jobs && jobs.suspend > 0 && <RowItem onClick={() => onJob("suspend")} testId="suspend-websites">{menuLabel("suspend", jobs.suspend)}</RowItem>}
    {jobs && jobs.resume > 0 && <RowItem onClick={() => onJob("resume")} testId="resume-websites">{menuLabel("resume", jobs.resume)}</RowItem>}
    <RowSeparator />
    {onClose && <RowItem danger onClick={onClose} testId="close-customer">{closeMenuLabel}</RowItem>}
    <RowItem danger onClick={() => onChange({ kind: "remove", login })} testId="remove-login">Remove login</RowItem>
  </RowMenu>;
}

export const tones: Record<ReturnType<typeof loginState>["tone"], "success" | "warning" | "outline"> = { ready: "success", waiting: "outline", attention: "warning", off: "outline" };
