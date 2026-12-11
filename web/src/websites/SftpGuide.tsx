import { useEffect, useId, useState } from "react";
import type { ReactNode } from "react";
import { Check, Copy } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { addKeyStep, defaultApp, guideApps, hostIsDomain, hostKeyLine, sftpCommand, shownValue, signInNote, standardPort, troubles, unreadNote } from "@/lib/sftp-guide";
import type { AppId, ConnectionValues, GuideApp, Part, ValueName } from "@/lib/sftp-guide";
import type { WebsiteSftp } from "@/lib/ssh-keys";
import { hostLabel } from "@/lib/your-host";

// The SFTP guide under a website's SFTP access: the steps to find or make a
// key, add its public half here and connect, for the app the person picks,
// with the website's own values in each step. The choice of app lives in
// this page only; nothing is stored. The words and steps are in
// lib/sftp-guide.ts.

const valueLabels: Record<ValueName, string> = { host: "server", username: "username", port: "port", folder: "website folder" };

export interface SftpGuideProps {
  // The API's answer, or undefined while it loads or when it failed.
  sftp?: WebsiteSftp;
  // The website's domain, to say when the server address is that domain.
  domain: string;
  // The HTTP status of the section's failed read (0 when the server did not
  // answer); undefined when it did not fail.
  failedStatus?: number;
  // This login may add keys here (Add SSH key is offered when there is room).
  changeable: boolean;
  // A customer's session, or an admin viewing as one.
  restricted: boolean;
  // The host's name from Settings, Your business, when set.
  hostName?: string;
}

export function SftpGuide({ sftp, domain, failedStatus, changeable, restricted, hostName }: SftpGuideProps) {
  const ids = useId();
  const [app, setApp] = useState<AppId>(defaultApp);
  const values: ConnectionValues | undefined = sftp && { host: sftp.host, port: sftp.port, username: sftp.username, folder: sftp.folder };
  const host = hostLabel(hostName);
  const addStep = addKeyStep({ keys: sftp?.keys.length, maxKeys: sftp?.max_keys, state: sftp?.state, changeable, restricted, host });
  const note = signInNote({ state: sftp?.state });
  const port = sftp?.port ?? standardPort;
  const list = troubles({ restricted, host, hostIsDomain: hostIsDomain(sftp?.host, domain) });
  const render = (step: Part[]) => <Step step={step} values={values} />;

  return <div className="flex min-w-0 flex-col gap-4 border-t border-border pt-4" data-testid="sftp-guide" aria-labelledby={`${ids}-heading`} role="group">
    <div className="flex flex-col gap-1">
      <h3 id={`${ids}-heading`}>Connect with an SFTP app</h3>
      <p className="text-sm text-muted-foreground">SFTP signs in with an SSH key, never with a password. You use a key on your own computer (or make one), add its public half to this website, and tell your app where the private half is.</p>
    </div>
    {!sftp && <p className="text-sm text-foreground" data-testid="sftp-guide-unread">
      {failedStatus !== undefined ? unreadNote(failedStatus) : "The steps fill in this website's own values once SFTP access has loaded."}
    </p>}
    {note && <p className="text-sm text-foreground" data-testid="sftp-guide-signin">{note}</p>}
    <p className="text-sm text-muted-foreground" data-testid="sftp-port">
      Port: SFTP uses the server's SSH port, usually <span className="tabular-nums" translate="no">{port}</span>. The panel cannot see whether this server moved it. {restricted
        ? <>If the connection is refused or times out, ask <bdi>{host}</bdi> which port to use.</>
        : "If SSH was moved to another port on this server, give that one instead."}
    </p>

    <Tabs value={app} onValueChange={(next) => setApp(next as AppId)} className="min-w-0 gap-3">
      <TabsList aria-label="Your SFTP app" className="grid w-full grid-cols-2 gap-1 group-data-horizontal/tabs:h-auto @md:grid-cols-4" data-testid="sftp-guide-apps">
        {guideApps.map((item) => <TabsTrigger key={item.id} value={item.id} className="h-8 pointer-coarse:min-h-11" data-testid={`sftp-guide-tab-${item.id}`}>{item.name}</TabsTrigger>)}
      </TabsList>
      {guideApps.map((item) => <TabsContent key={item.id} value={item.id} className="min-w-0" data-testid={`sftp-guide-panel-${item.id}`}>
        <AppSteps app={item} render={render} addStep={addStep} />
      </TabsContent>)}
    </Tabs>

    <details className="text-sm" data-testid="sftp-guide-troubles">
      <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">If it does not connect</summary>
      <div className="mt-3 flex flex-col gap-4">
        {list.map((trouble) => <div key={trouble.id} className="flex flex-col gap-1" data-testid={`sftp-trouble-${trouble.id}`}>
          <h4 className="text-sm font-semibold text-foreground">{trouble.title}</h4>
          {trouble.steps.map((step, index) => <p key={index} className="text-muted-foreground">{render(step)}</p>)}
        </div>)}
        {restricted && <p className="text-muted-foreground" data-testid="sftp-guide-still">Still stuck? Send <bdi>{host}</bdi> the exact message your app shows, and the time you tried.</p>}
      </div>
    </details>
  </div>;
}

function AppSteps({ app, render, addStep }: { app: GuideApp; render: (step: Part[]) => ReactNode; addStep: Part[] }) {
  return <div className="flex min-w-0 flex-col gap-4">
    <p className="text-muted-foreground">{app.name} runs on {app.systems}.</p>
    <ol className="flex min-w-0 flex-col gap-4">
      <Section number={1} title="Use the key you have, or make one" testId="sftp-guide-key">
        <ol className="flex list-decimal flex-col gap-2 ps-5 marker:text-muted-foreground">{app.key.map((step, index) => <li key={index}>{render(step)}</li>)}</ol>
        <p className="text-muted-foreground">The server takes ed25519, ECDSA and RSA keys of 2,048 to 4,096 bits.</p>
      </Section>
      <Section number={2} title="Add its public half to this website" testId="sftp-guide-add">
        {app.publicHalf.map((step, index) => <p key={index}>{render(step)}</p>)}
        <p data-testid="sftp-guide-add-step">{render(addStep)}</p>
      </Section>
      <Section number={3} title={`Connect with ${app.name}`} testId="sftp-guide-connect">
        <ol className="flex list-decimal flex-col gap-2 ps-5 marker:text-muted-foreground">{app.connect.map((step, index) => <li key={index}>{render(step)}</li>)}</ol>
        <p data-testid="sftp-guide-hostkey">{hostKeyLine}</p>
      </Section>
    </ol>
  </div>;
}

function Section({ number, title, testId, children }: { number: number; title: string; testId: string; children: ReactNode }) {
  return <li className="flex min-w-0 flex-col gap-2" data-testid={testId}>
    <h4 className="text-sm font-semibold text-foreground"><span className="tabular-nums text-muted-foreground">{number}.</span> {title}</h4>
    {children}
  </li>;
}

// One step: words, the website's values with a Copy button each, commands
// and file names as code, the app's own field names in its words, and
// names the panel did not write in <bdi>.
function Step({ step, values }: { step: Part[]; values: ConnectionValues | undefined }) {
  return <span className="min-w-0 wrap-anywhere">
    {step.map((part, index) => {
      if (typeof part === "string") return <span key={index}>{part}</span>;
      if ("ui" in part) return <span key={index} className="font-medium text-foreground">{part.ui}</span>;
      if ("code" in part) return <code key={index} className="font-mono text-xs wrap-anywhere text-foreground" dir="ltr" translate="no">{part.code}</code>;
      if ("bdi" in part) return <bdi key={index}>{part.bdi}</bdi>;
      if ("command" in part) {
        const command = sftpCommand(values);
        return <CopyValue key={index} text={command.text} label="command" copyable={command.real} testId="sftp-guide-command" />;
      }
      const shown = shownValue(part.value, values);
      return shown.known
        ? <CopyValue key={index} text={shown.text} label={valueLabels[part.value]} copyable testId={`sftp-guide-value-${part.value}`} />
        : <em key={index} className="text-foreground" data-testid={`sftp-guide-missing-${part.value}`}>{shown.text}</em>;
    })}
  </span>;
}

// A value in a step, with a button that copies it. Like CopyFact in
// SiteFiles.tsx: each has its own status, read out on a copy, and a refused
// clipboard says so in visible text.
function CopyValue({ text, label, copyable, testId }: { text: string; label: string; copyable: boolean; testId: string }) {
  const [state, setState] = useState<"" | "copied" | "failed">("");
  useEffect(() => {
    if (state !== "copied") return;
    const timer = window.setTimeout(() => setState(""), 2000);
    return () => window.clearTimeout(timer);
  }, [state]);
  const copy = async () => {
    setState("");
    try { await navigator.clipboard.writeText(text); setState("copied"); } catch { setState("failed"); }
  };
  const name = `${label[0].toUpperCase()}${label.slice(1)}`;
  return <span className="inline-flex max-w-full flex-wrap items-center gap-1 align-middle">
    <code className="min-w-0 rounded-lg bg-muted px-1 font-mono text-xs wrap-anywhere text-foreground" dir="ltr" translate="no" data-testid={testId}><bdi>{text}</bdi></code>
    {copyable && <Button variant="outline" size="icon-xs" className="pointer-coarse:min-h-11 pointer-coarse:min-w-11" onClick={() => void copy()} data-testid={`${testId}-copy`}>
      {state === "copied" ? <Check aria-hidden="true" /> : <Copy aria-hidden="true" />}<span className="sr-only">Copy {label}</span>
    </Button>}
    {copyable && <span role="status" className={state === "failed" ? "text-xs text-foreground" : "sr-only"} data-testid={`${testId}-status`}>{state === "copied" ? `${name} copied` : state === "failed" ? "Copy failed. Select the text and copy it with the keyboard." : ""}</span>}
  </span>;
}
