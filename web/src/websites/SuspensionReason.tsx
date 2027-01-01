import { reasonPrefix } from "@/lib/suspend-reason";
import { cn } from "cn";
import { t } from "@/lib/i18n";

// The admin's reason for a suspension, as its customer reads it: "Reason:"
// then the admin's own words in quotes. They are user text: isolated with
// dir="auto" so Arabic or Urdu reads in its own direction, wrapped
// anywhere so a long word never widens a row or a dialog, drawn as text.
// Its own file, so the customer's Home draws it without loading the
// Websites page.
export function SuspensionReason({ reason, className = "", testId = "suspension-reason" }: { reason: string; className?: string; testId?: string }) {
  return <span className={cn("block min-w-0 wrap-anywhere", className)} data-testid={testId}>
    {t(reasonPrefix)} “<bdi dir="auto" data-testid={`${testId}-text`}>{reason}</bdi>”
  </span>;
}
