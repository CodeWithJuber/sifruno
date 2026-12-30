import { Eye, EyeOff } from "lucide-react";
import { Button } from "@/components/ui/button";

// The button beside every password field in the panel: Show, then Hide. what
// names the field for a screen reader where it is not a password.
export function ShowSecret({ shown, onToggle, controls, what = "password", disabled, testId }: { shown: boolean; onToggle: (shown: boolean) => void; controls: string; what?: string; disabled?: boolean; testId?: string }) {
  return <Button type="button" variant="outline" className="shrink-0" disabled={disabled} aria-controls={controls} onClick={() => onToggle(!shown)} data-testid={testId}>
    {shown ? <EyeOff aria-hidden="true" data-icon="inline-start" /> : <Eye aria-hidden="true" data-icon="inline-start" />}{shown ? "Hide" : "Show"}<span className="sr-only"> {what}</span>
  </Button>;
}
