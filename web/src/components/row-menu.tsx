import type { MouseEvent, ReactNode, Ref } from "react";
import { Menu } from "@base-ui/react/menu";
import { cn } from "cn";
import { Ellipsis, ExternalLink } from "lucide-react";
import { Button } from "@/components/ui/button";
import { t } from "@/lib/i18n";

// A row's rarer actions behind one "…" button, so a list shows one control a
// row. The button's name says whose actions they are.
const item = "flex min-h-9 cursor-default items-center gap-2 rounded-lg px-3 text-sm outline-none select-none data-highlighted:bg-muted data-disabled:opacity-60 pointer-coarse:min-h-11";

export function RowMenu({ label, disabled, testId, triggerRef, children }: { label: string; disabled?: boolean; testId?: string; triggerRef?: Ref<HTMLButtonElement>; children: ReactNode }) {
  return <Menu.Root>
    <Menu.Trigger ref={triggerRef} render={<Button variant="ghost" size="icon-sm" className="pointer-coarse:size-11" disabled={disabled} />} data-testid={testId}>
      <Ellipsis aria-hidden="true" /><span className="sr-only">{label}</span>
    </Menu.Trigger>
    <Menu.Portal>
      <Menu.Positioner align="end" sideOffset={4} className="isolate z-50 outline-none">
        <Menu.Popup className="min-w-48 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none">{children}</Menu.Popup>
      </Menu.Positioner>
    </Menu.Portal>
  </Menu.Root>;
}

export function RowItem({ children, onClick, danger, disabled, testId }: { children: ReactNode; onClick: () => void; danger?: boolean; disabled?: boolean; testId?: string }) {
  return <Menu.Item className={cn(item, danger ? "text-destructive" : "text-foreground")} disabled={disabled} onClick={onClick} data-testid={testId}>{children}</Menu.Item>;
}

// An address outside the panel, in a new tab. onClick: what a press does
// instead, when it prevents the link (WordPress admin, signed in); the menu then
// closes, since the answer may be a dialog.
export function RowLink({ children, href, onClick, testId }: { children: ReactNode; href: string; onClick?: (event: MouseEvent) => void; testId?: string }) {
  return <Menu.LinkItem href={href} target="_blank" rel="noopener noreferrer" className={cn(item, "text-foreground")} onClick={onClick} closeOnClick={Boolean(onClick)} data-testid={testId}>
    {children}<span className="sr-only"> {t("(opens in a new tab)")}</span><ExternalLink className="ms-auto size-4 text-muted-foreground rtl:-scale-x-100" aria-hidden="true" />
  </Menu.LinkItem>;
}

// Items that belong together, under a heading when there is more than one such
// group.
export function RowGroup({ label, children }: { label?: string; children: ReactNode }) {
  return <Menu.Group>
    {label && <Menu.GroupLabel className="px-3 pt-1 pb-0.5 text-xs font-medium text-muted-foreground">{label}</Menu.GroupLabel>}
    {children}
  </Menu.Group>;
}

export const RowSeparator = () => <Menu.Separator className="-mx-1 my-1 h-px bg-border" />;
