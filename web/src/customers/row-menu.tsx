import type { ReactNode, Ref } from "react";
import { Menu } from "@base-ui/react/menu";
import { cn } from "cn";
import { Ellipsis } from "lucide-react";
import { Button } from "@/components/ui/button";

// A row's rarer actions, in a Base UI menu. The design system has no menu
// component yet, so this one lives here, built from the same tokens as a
// dialog (overlay surface, border, 8px corners). Customers, their people and
// Plans share it.
const item = "flex min-h-9 cursor-default items-center rounded-lg px-3 text-sm outline-none select-none data-highlighted:bg-muted data-disabled:opacity-50 pointer-coarse:min-h-11";

export function RowMenu({ label, disabled, testId, triggerRef, children }: { label: string; disabled?: boolean; testId: string; triggerRef?: Ref<HTMLButtonElement>; children: ReactNode }) {
  return <Menu.Root>
    <Menu.Trigger ref={triggerRef} render={<Button variant="ghost" size="icon-sm" disabled={disabled} data-testid={testId} />}>
      <Ellipsis aria-hidden="true" /><span className="sr-only">{label}</span>
    </Menu.Trigger>
    <Menu.Portal>
      <Menu.Positioner align="end" sideOffset={4} className="z-50 outline-none">
        <Menu.Popup className="min-w-48 rounded-lg border border-border bg-popover p-1 text-popover-foreground shadow-lg outline-none">{children}</Menu.Popup>
      </Menu.Positioner>
    </Menu.Portal>
  </Menu.Root>;
}

export function RowItem({ children, onClick, danger, testId }: { children: ReactNode; onClick: () => void; danger?: boolean; testId: string }) {
  return <Menu.Item className={cn(item, danger ? "text-destructive" : "text-foreground")} onClick={onClick} data-testid={testId}>{children}</Menu.Item>;
}

export const RowSeparator = () => <Menu.Separator className="my-1 h-px bg-border" />;
