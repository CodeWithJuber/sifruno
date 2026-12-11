import { useEffect, useState } from "react";
import { Link } from "@tanstack/react-router";
import { ExternalLink, TriangleAlert } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { buttonVariants } from "@/components/ui/button";
import { passkeyLoginStatus } from "@/lib/auth-api";
import type { PasskeyStatus } from "@/lib/auth-api";
import { panelTrustNote } from "@/lib/get-started";
import type { TrustNote, TrustPlace } from "@/lib/get-started";
import { hostNameOf } from "@/lib/your-host";
import { useShell } from "@/shell/context";

// A short warning beside a link that opens at the panel's name (a
// customer's setup link, "Open phpMyAdmin") while browsers do not trust
// the panel's certificate there: what the person will see, why, and the
// next step. It reads what Get started's first step reads; if that cannot
// be read, it says nothing rather than guess. It is a warning, not an
// error: nothing failed, the next click needs care.
export function PanelTrustNote({ place, admin, testId }: { place: TrustPlace; admin: boolean; testId: string }) {
  const [status, setStatus] = useState<PasskeyStatus>();
  // A customer's step names its host when the admin set a name (Settings,
  // Your business). The name can arrive after the status, so the note is
  // written from both each time, with one read of the status.
  const { hostContact } = useShell();
  const hostName = hostNameOf(hostContact);
  useEffect(() => {
    let live = true;
    passkeyLoginStatus()
      .then((read) => { if (live) setStatus(read); })
      .catch(() => { if (live) setStatus(undefined); });
    return () => { live = false; };
  }, []);
  const note: TrustNote | undefined = status ? panelTrustNote(status, window.location.origin, place, admin, hostName) : undefined;
  if (!note) return null;
  const control = buttonVariants({ variant: "outline", size: "sm" });
  return <Alert variant="warning" data-testid={testId} data-state={note.state}>
    <TriangleAlert aria-hidden="true" />
    <AlertTitle>{note.title}</AlertTitle>
    <AlertDescription className="flex flex-col gap-2">
      <div>{note.next}</div>
      <details className="text-sm"><summary className="w-fit cursor-pointer underline-offset-4 hover:underline">Why</summary><div className="mt-1">{note.what}</div></details>
      {admin && <div className="flex flex-wrap gap-2">
        {note.href && <a href={note.href} target="_blank" rel="noopener noreferrer" className={control}>
          Open <span translate="no">{new URL(note.href).host}</span><ExternalLink className="rtl:-scale-x-100" aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
        </a>}
        <Link to="/" className={control} data-testid={`${testId}-get-started`}>Open Get started</Link>
      </div>}
    </AlertDescription>
  </Alert>;
}
