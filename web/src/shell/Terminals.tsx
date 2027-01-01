import { useCallback, useId, useState } from "react";
import { RefreshCw } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { getSetting, readRoute, saveRoute, saveSetting, TerminalError, whatFailed } from "@/lib/terminal-api";
import type { TerminalSetting } from "@/lib/terminal-api";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";

// Settings, Terminals on websites: one switch, off on a new server. Turning it
// off ends the terminals that are open. The section around it is in views.tsx,
// so the page can go to it before this has loaded. The requests and the words
// are lib/terminal-api.ts; the terminal itself is websites/SiteTerminal.tsx.
export function TerminalsSwitch() {
  const ids = useId();
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getSetting({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<TerminalSetting>(undefined, load, whatFailed.read, viewer.can(readRoute));
  const change = useChange<"save">();
  const [stale, setStale] = useState(false);

  const save = (on: boolean) => {
    if (!data) return;
    setStale(false);
    void change.run("save", whatFailed.save, async () => {
      try {
        return await saveSetting(on, data.revision, viewer.session?.csrf_token ?? "");
      } catch (error) {
        setStale(error instanceof TerminalError && error.stale);
        throw error;
      }
    }, (saved) => {
      replace(saved);
      return saved.on ? "Terminals are on. Each website's page has a Terminal page." : "Terminals are off, and none is open.";
    });
  };
  const failure = change.failed("save");
  return <>
    {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="terminals-problem" />}
    {!data && !problem && <div role="status" aria-label="Loading the terminals setting…"><Skeleton className="h-9 w-full max-w-md" /></div>}
    {data && <Field orientation="horizontal" className="max-w-xl">
      <Switch id={`${ids}-on`} checked={data.on} disabled={!viewer.can(saveRoute) || Boolean(change.busy)} aria-describedby={`${ids}-hint`} onCheckedChange={save} data-testid="terminals-on" />
      <FieldContent>
        <FieldLabel htmlFor={`${ids}-on`}>Let admins open a terminal on a website</FieldLabel>
        <FieldDescription id={`${ids}-hint`}>{!data.on ? "Each website's page then has a button for it on its Terminal page." : data.open > 0 ? `Turning this off ends the ${data.open === 1 ? "terminal that is" : `${data.open} terminals that are`} open now.` : "Turning this off ends every terminal that is open."}</FieldDescription>
      </FieldContent>
    </Field>}
    {failure && <ProblemAlert problem={failure} testId="terminals-save-problem">
      {stale && <Button type="button" variant="outline" size="sm" onClick={() => { change.reset(); setStale(false); retry(); }} data-testid="terminals-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
    </ProblemAlert>}
    <p role="status" className="text-sm text-muted-foreground empty:hidden" data-testid="terminals-status">{change.said("save")}</p>
  </>;
}
