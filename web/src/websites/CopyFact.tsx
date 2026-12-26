import { useEffect, useState } from "react";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/ui/button";

// One value to paste somewhere else (an SFTP app, a Git host), with a button
// that copies it.
export function CopyFact({ label, value, testId }: { label: string; value: string; testId: string }) {
  const [copied, setCopied] = useState<"" | "copied" | "failed">("");
  useEffect(() => {
    if (copied !== "copied") return;
    const timer = window.setTimeout(() => setCopied(""), 2000);
    return () => window.clearTimeout(timer);
  }, [copied]);
  const copy = async () => {
    try { await navigator.clipboard.writeText(value); setCopied("copied"); } catch { setCopied("failed"); }
  };
  return <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-border p-3">
    <dt className="text-xs text-muted-foreground">{label}</dt>
    <dd className="flex min-w-0 flex-col gap-1">
      <span className="flex min-w-0 items-center justify-between gap-2">
        <code className="min-w-0 font-mono text-sm wrap-anywhere text-foreground" translate="no" dir="ltr" data-testid={testId}>{value}</code>
        <Button variant="ghost" size="icon-sm" onClick={() => void copy()} data-testid={`${testId}-copy`}>
          {copied === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}<span className="sr-only">Copy {label.toLowerCase()}</span>
        </Button>
      </span>
      <span role="status" className={copied === "failed" ? "text-xs text-muted-foreground" : "sr-only"}>{copied === "copied" ? `${label} copied` : copied === "failed" ? "Copy failed. Select the text and copy it with the keyboard." : ""}</span>
    </dd>
  </div>;
}
