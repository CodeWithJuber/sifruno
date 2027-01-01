import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import { Copy, RefreshCw, Search } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { NativeSelect, NativeSelectOption } from "@/components/ui/native-select";
import { Skeleton } from "@/components/ui/skeleton";
import { panel, Segments } from "@/Dashboard";
import { chosenLog, findLines, getHostingServices, getServiceLog, logText, logWords, servicesRoute, serviceTitle, whatFailed, wholeServer } from "@/lib/hosting-services";
import type { HostingServices, ServiceLog, ServiceLogLine } from "@/lib/hosting-services";
import { useShell } from "@/shell/context";
import { useRead } from "@/websites/state";

// Server health, Logs: the end of one service's log, or the warnings and
// errors of every program on the server. A website's own logs are in its
// panel (SiteTools.tsx). Lines hold what visitors and other servers sent, so
// they are shown as text only.

const levelWords = { "": "", warning: "Warning", error: "Error" } as const;

interface Props { service: string; setService: (id: string) => void; problems: boolean; setProblems: (only: boolean) => void }

export function ServerLogs(props: Props) {
  const { viewer } = useShell();
  const load = useCallback((signal: AbortSignal) => getHostingServices({ signal }), []);
  const { data, problem, retry } = useRead<HostingServices>(undefined, load, whatFailed.read, viewer.can(servicesRoute));
  if (problem && !data) return <ProblemAlert problem={problem} onRetry={retry} testId="server-logs-problem" />;
  if (!data) return <div aria-busy="true"><span className="sr-only">Loading the logs</span><Skeleton className="h-64 w-full" /></div>;
  return <OneLog {...props} services={data} />;
}

function OneLog({ service, setService, problems, setProblems, services }: Props & { services: HostingServices }) {
  const ids = useId();
  const id = chosenLog(service, services.items);
  const whole = id === wholeServer;
  const only = problems || whole;
  const load = useCallback((signal: AbortSignal) => getServiceLog(id, only, { signal }), [id, only]);
  return <section className={`${panel} min-w-0 overflow-hidden`} aria-labelledby={`${ids}-heading`} data-testid="server-logs">
    <h2 id={`${ids}-heading`} className="sr-only">Logs</h2>
    <div className="flex flex-wrap items-end gap-3 p-4 md:px-6">
      <div className="flex min-w-0 flex-col gap-1.5">
        <Label htmlFor={`${ids}-service`}>Log of</Label>
        <NativeSelect id={`${ids}-service`} value={id} onChange={(event) => setService(event.target.value)} data-testid="server-logs-service">
          {services.items.map((item) => <NativeSelectOption key={item.id} value={item.id}>{serviceTitle(item.id)}</NativeSelectOption>)}
          <NativeSelectOption value={wholeServer}>{serviceTitle(wholeServer)}</NativeSelectOption>
        </NativeSelect>
      </div>
      {whole ? <div className="flex min-h-9 items-center text-sm text-muted-foreground">Warnings and errors of every program</div>
        : <Segments label="Lines to show" value={only ? "problems" : "all"} onChange={(value) => setProblems(value === "problems")} options={[{ value: "all", label: "All lines" }, { value: "problems", label: "Warnings and errors" }]} testId="server-logs-show" />}
    </div>
    <LogLines key={`${id} ${only}`} load={load} name={serviceTitle(id)} programs={whole} />
  </section>;
}

function LogLines({ load, name, programs }: { load: (signal: AbortSignal) => Promise<ServiceLog>; name: string; programs: boolean }) {
  const { data, problem, loading, retry } = useRead<ServiceLog>(undefined, load, whatFailed.log);
  const [query, setQuery] = useState("");
  const [copied, setCopied] = useState("");
  const lines = useMemo(() => findLines(data?.lines ?? [], query), [data, query]);
  // A log line runs from left to right in every language, and so does its time.
  const clock = useMemo(() => new Intl.DateTimeFormat(globalThis.panelDate ? "en-CA-u-hc-h23" : globalThis.panelLocale, { dateStyle: "short", timeStyle: "medium" }), []);
  const scroller = useRef<HTMLDivElement>(null);
  const timer = useRef<number | undefined>(undefined);
  useEffect(() => () => window.clearTimeout(timer.current), []);
  // The newest line is the last: the log opens at its end.
  useEffect(() => { const box = scroller.current; if (box) box.scrollTop = box.scrollHeight; }, [lines]);
  const copy = async () => {
    window.clearTimeout(timer.current);
    setCopied("");
    let ok = true;
    try { await navigator.clipboard.writeText(logText(lines)); } catch { ok = false; }
    requestAnimationFrame(() => setCopied(ok ? "Copied. Lines can name mail addresses and visitors' IP addresses." : "Copying did not work here. Select the lines and copy them."));
    timer.current = window.setTimeout(() => setCopied(""), 6000);
  };
  return <>
    <div className="flex flex-wrap items-center gap-3 border-t border-border px-4 py-3 md:px-6">
      <div className="relative min-w-0 flex-1 basis-56">
        <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
        <Input type="search" name="log-search" autoComplete="off" spellCheck={false} aria-label="Find in this log" placeholder="Find in this log…" className="ps-9" value={query} onChange={(event) => setQuery(event.target.value)} data-testid="server-logs-find" />
      </div>
      <div className="flex flex-wrap items-center gap-2">
        <Button variant="outline" size="sm" onClick={() => void copy()} disabled={!lines.length} data-testid="server-logs-copy"><Copy data-icon="inline-start" aria-hidden="true" />Copy</Button>
        <Button variant="outline" size="sm" onClick={() => void retry()} disabled={loading} focusableWhenDisabled data-testid="server-logs-refresh"><RefreshCw data-icon="inline-start" aria-hidden="true" />Refresh</Button>
      </div>
      <div className="basis-full text-sm text-muted-foreground tabular-nums" data-testid="server-logs-summary"><span role="status">{data ? logWords(data, lines.length, query) : ""}</span>{copied && <span role="status" className="mx-2 text-foreground">{copied}</span>}</div>
    </div>
    {problem && <div className="px-4 pb-4 md:px-6"><ProblemAlert problem={problem} onRetry={retry} testId="server-log-problem" /></div>}
    {!data && loading && <div className="px-4 pb-4 md:px-6" aria-busy="true"><span className="sr-only">Loading the log</span><Skeleton className="h-64 w-full" /></div>}
    {lines.length > 0 && <div ref={scroller} className="max-h-[max(20rem,65dvh)] overflow-auto border-t border-border bg-muted" role="region" aria-label={`${name}, ${lines.length} log lines`} tabIndex={0} data-testid="server-log-lines">
      <ol dir="ltr" translate="no" className="m-0 flex list-none flex-col px-4 py-3 text-start font-mono text-xs leading-relaxed text-foreground md:px-6">
        {lines.map((line, index) => <LogLine key={index} line={line} clock={clock} program={programs} />)}
      </ol>
    </div>}
  </>;
}

// A long line wraps under itself, set in, so the next one stands out. The
// level is a word, not a colour alone.
function LogLine({ line, clock, program }: { line: ServiceLogLine; clock: Intl.DateTimeFormat; program: boolean }) {
  return <li className="ps-6 -indent-6 wrap-anywhere whitespace-pre-wrap" data-level={line.level || undefined}>
    {line.at && <time dateTime={line.at} className="text-muted-foreground">{clock.format(new Date(line.at))} </time>}
    {line.level && <span className={line.level === "error" ? "font-semibold text-destructive" : "font-semibold text-warning"}>{levelWords[line.level]} </span>}
    {program && line.program && <span className="text-muted-foreground">{line.program}: </span>}
    {line.text}
  </li>;
}
