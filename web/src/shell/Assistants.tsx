import { useCallback, useId, useState } from "react";
import { Link } from "@tanstack/react-router";
import { RefreshCw } from "lucide-react";
import { CopyButton } from "@/BackupParts";
import { Disclosure } from "@/components/disclosure";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Field, FieldContent, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Skeleton } from "@/components/ui/skeleton";
import { Switch } from "@/components/ui/switch";
import { accessChoices, AssistantsError, connection, getSetting, readRoute, saveRoute, saveSetting, tokenPlaceholder, whatFailed } from "@/lib/assistants-api";
import type { AssistantsSetting } from "@/lib/assistants-api";
import { useShell } from "@/shell/context";
import { useChange, useRead } from "@/websites/state";

// Settings, AI assistants: one switch, off on a new server, and while it is on,
// what a person needs to connect one. The section around it is in views.tsx, so
// the page can go to it before this has loaded. The requests and the words that
// follow the server's tools are lib/assistants-api.ts.
export function Assistants() {
  const ids = useId();
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getSetting({ signal }), []);
  const { data, problem, loading, retry, replace } = useRead<AssistantsSetting>(undefined, load, whatFailed.read, viewer.can(readRoute));
  const change = useChange<"save">();
  const [stale, setStale] = useState(false);

  const save = (on: boolean) => {
    if (!data) return;
    setStale(false);
    void change.run("save", whatFailed.save, async () => {
      try {
        return await saveSetting(on, data.revision, viewer.session?.csrf_token ?? "");
      } catch (error) {
        setStale(error instanceof AssistantsError && error.stale);
        throw error;
      }
    }, (saved) => {
      replace(saved);
      return saved.on ? "AI assistants can connect now. They still need an API token." : "AI assistants cannot connect any more. Their API tokens still work elsewhere until you revoke them.";
    });
  };
  const failure = change.failed("save");
  return <>
    <div className="flex flex-col gap-3 py-4">
      {problem && <ProblemAlert problem={problem} onRetry={retry} retrying={loading} testId="assistants-problem" />}
      {!data && !problem && <div role="status" aria-label="Loading the AI assistants setting…"><Skeleton className="h-9 w-full max-w-md" /></div>}
      {data && <Field orientation="horizontal" className="max-w-xl">
        <Switch id={`${ids}-on`} checked={data.on} disabled={!viewer.can(saveRoute) || Boolean(change.busy)} aria-describedby={`${ids}-hint`} onCheckedChange={save} data-testid="assistants-on" />
        <FieldContent>
          <FieldLabel htmlFor={`${ids}-on`}>Let AI assistants connect to this panel</FieldLabel>
          <FieldDescription id={`${ids}-hint`}>They can only read. Nothing they ask here changes a website or the server.</FieldDescription>
        </FieldContent>
      </Field>}
      {failure && <ProblemAlert problem={failure} testId="assistants-save-problem">
        {stale && <Button type="button" variant="outline" size="sm" onClick={() => { change.reset(); setStale(false); retry(); }} data-testid="assistants-load-saved"><RefreshCw aria-hidden="true" />Load what is saved now</Button>}
      </ProblemAlert>}
      <p role="status" className="text-sm text-muted-foreground empty:hidden" data-testid="assistants-status">{change.said("save")}</p>
      <Disclosure label="What an assistant can and cannot see" testId="assistants-sees">
        <p>It sees what its API token may read, and only when it asks: websites, backups, error logs and the server&apos;s health. What it reads goes to the company that runs the assistant&apos;s model.</p>
        <p>It never sees passwords, keys, files, databases, emails, customers or the activity record. Passwords, visitors&apos; addresses and the website&apos;s own name are taken out of error log lines first, as far as Sifruno can recognise them.</p>
        <p>Log lines are written by websites and their visitors, so they can hold text that tries to give the assistant orders. Sifruno marks them as not to be trusted. Be careful when the same assistant can also change things elsewhere.</p>
      </Disclosure>
    </div>
    {data?.on && <Connect />}
  </>;
}

// Code to copy: left to right in any language, never translated.
function Code({ text, label, testId }: { text: string; label: string; testId: string }) {
  return <div className="flex min-w-0 flex-col items-start gap-2">
    <pre dir="ltr" translate="no" className="m-0 w-full max-w-full rounded-lg border border-border bg-muted p-3 text-start font-mono text-xs whitespace-pre-wrap wrap-anywhere text-foreground" data-testid={testId}><code>{text}</code></pre>
    <CopyButton text={text} label={label} testId={`${testId}-copy`} />
  </div>;
}

function Connect() {
  const { address, example, localOnly } = connection(window.location.origin);
  return <>
    <div className="flex flex-col gap-3 py-4" data-testid="assistants-token">
      <h3>1. Make an API token for it</h3>
      <p className="max-w-prose text-sm text-muted-foreground">Give each assistant a token of its own under <Link to="/security/api-tokens" className="font-medium text-primary underline underline-offset-4">API tokens</Link>, so you can revoke one without the others. Its access decides what the assistant can read:</p>
      <dl className="flex flex-col gap-3 text-sm">
        {accessChoices.map((choice) => <div key={choice.scope} className="flex flex-col gap-0.5 sm:flex-row sm:gap-4">
          <dt className="shrink-0 font-medium sm:w-36">{choice.label}</dt>
          <dd className="max-w-prose text-muted-foreground">{choice.reads} <span className="text-foreground">{choice.also}</span></dd>
        </div>)}
      </dl>
    </div>
    <div className="flex flex-col gap-3 py-4">
      <h3>2. Give the assistant this address</h3>
      <Code text={address} label="Copy address" testId="assistants-address" />
      <p className="max-w-prose text-sm text-muted-foreground" data-testid="assistants-reach">{localOnly
        ? <>You opened the panel over plain http, so this address works only on the server itself or through your SSH tunnel. For an assistant elsewhere, open the panel at its https address. <a href="#panel-address" className="font-medium text-primary underline underline-offset-4">Panel address</a> shows it.</>
        : <>Assistants refuse a certificate that browsers warn about. <a href="#panel-address" className="font-medium text-primary underline underline-offset-4">Panel address</a> shows which one this panel has.</>}</p>
    </div>
    <div className="flex flex-col gap-3 py-4">
      <h3>3. Or paste this into its settings file</h3>
      <p className="max-w-prose text-sm text-muted-foreground">Claude Code reads it from <code translate="no">.mcp.json</code> and Cursor from <code translate="no">.cursor/mcp.json</code>. Put your token in place of <code translate="no" className="wrap-anywhere">{tokenPlaceholder}</code>, and keep the file out of Git: the token works like a password.</p>
      <Code text={example} label="Copy example" testId="assistants-example" />
      <p className="max-w-prose text-sm text-muted-foreground">An assistant that only offers to sign in through a browser cannot connect yet: it must let you send an API token.</p>
    </div>
  </>;
}
