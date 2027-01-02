import { useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent } from "react";
import { ArchiveRestore, ArrowLeft, Copy, File, Folder, FolderOpen, Link2, Search } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Breadcrumb, BreadcrumbItem, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button } from "@/components/ui/button";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { backupDay, copyEffect, copyNameFor, hereEffect, partialListNote, whyNotAlone, whyNotHere } from "@/lib/backup-file";
import type { Now } from "@/lib/backup-file";
import { checkName, FilesApiError, folderLabel, joinPath, listFolderAgain, parentPath, pathTrail, siteFolder, sortEntries } from "@/lib/files-api";
import { filterEntries } from "@/lib/files-find";
import { formatBytes, formatNumber } from "@/lib/format";
import { formatWhen, getBackupFiles } from "@/lib/site-backups-api";
import type { BackupFile, BackupFiles, SiteBackups, Snapshot } from "@/lib/site-backups-api";
import { BusyButton } from "@/websites/busy-button";
import { useProblemFrom } from "@/websites/state";
import { useRetry } from "@/hooks/use-retry";

// "Browse files" on one backup: its folders as they were that night, then,
// for one file or folder, what the backup has beside what the website has
// now, and the two ways to bring it back: Restore here, or Restore as a
// copy. The server lists a folder from the backup storage each time, so an
// opened folder is kept while the dialog is open.

const rowsAtOnce = 200;
const icons = { file: File, folder: Folder, link: Link2, other: File } as const;
const name = (path: string) => path.slice(path.lastIndexOf("/") + 1);

interface Picked { path: string; item: BackupFile }

interface DialogProps { accountId: string; data: SiteBackups; busy: boolean; problem?: Problem; onRestore: (snapshot: Snapshot, path: string, copyAs: string) => void }

export function BackupFilesDialog({ snapshot, onClose, ...props }: DialogProps & { snapshot?: Snapshot; onClose: () => void }) {
  return <Dialog open={snapshot !== undefined} onOpenChange={(open) => { if (!open && !props.busy) onClose(); }}>
    <DialogContent className="sm:max-w-2xl" data-testid="backup-files-dialog">
      {snapshot && <OneBackup key={snapshot.id} snapshot={snapshot} {...props} />}
    </DialogContent>
  </Dialog>;
}

function OneBackup({ accountId, data, snapshot, busy, problem, onRestore }: DialogProps & { snapshot: Snapshot }) {
  const [picked, setPicked] = useState<Picked>();
  const [path, setPath] = useState(siteFolder);
  const [opened] = useState(() => new Map<string, BackupFiles>());
  return picked
    ? <RestoreItem key={picked.path} accountId={accountId} data={data} snapshot={snapshot} picked={picked} busy={busy} problem={problem} onBack={() => setPicked(undefined)} onPick={setPicked}
      onRestore={(copyAs) => onRestore(snapshot, picked.path, copyAs)} />
    : <Browse accountId={accountId} data={data} snapshot={snapshot} path={path} opened={opened} onPath={setPath} onPick={setPicked} />;
}

function Browse({ accountId, data, snapshot, path, opened, onPath, onPick }: { accountId: string; data: SiteBackups; snapshot: Snapshot; path: string; opened: Map<string, BackupFiles>; onPath: (path: string) => void; onPick: (picked: Picked) => void }) {
  const ids = useId();
  const problemFrom = useProblemFrom();
  const [folder, setFolder] = useState<BackupFiles | undefined>(() => opened.get(path));
  // Which folder could not be read, and why: another one starts without it.
  const [failed, setFailed] = useState<{ path: string; problem: Problem }>();
  const problem = failed?.path === path ? failed.problem : undefined;
  const { attempt, retry, settle } = useRetry();
  const [query, setQuery] = useState("");
  const [showAll, setShowAll] = useState(false);
  const current = useRef<HTMLSpanElement>(null);
  // Coming back from an item, whose own form is gone, counts as a move too.
  const moved = useRef(opened.size > 0);
  useEffect(() => {
    setQuery(""); setShowAll(false);
    // The row that was pressed is gone with its folder: the new one's name
    // takes focus, so a keyboard goes on from there.
    if (moved.current) current.current?.focus();
    moved.current = false;
    const known = opened.get(path);
    setFolder(known);
    if (known) { setFailed(undefined); settle(); return; }
    const controller = new AbortController();
    getBackupFiles(accountId, snapshot.id, path, { signal: controller.signal }).then(
      (got) => { if (controller.signal.aborted) return; opened.set(path, got); setFolder(got); setFailed(undefined); settle(); },
      (error: unknown) => { if (!controller.signal.aborted) { setFailed({ path, problem: problemFrom(error, "The backup's files could not be listed.") }); settle(); } },
    );
    return () => controller.abort();
  }, [accountId, snapshot.id, path, attempt, opened, problemFrom, settle]);
  const go = (next: string) => { moved.current = true; onPath(next); };
  const entries = useMemo(() => folder ? sortEntries(folder.entries) : [], [folder]);
  const found = useMemo(() => filterEntries(entries, query), [entries, query]);
  const shown = showAll ? found : found.slice(0, rowsAtOnce);
  const trail = pathTrail(path);
  const note = folder ? partialListNote(path, folder, formatNumber) : "";

  return <div className="grid min-w-0 gap-4">
    <DialogHeader>
      <DialogTitle className="pe-8 leading-snug">Restore one file or folder</DialogTitle>
      <DialogDescription>From the backup of <span className="tabular-nums">{formatWhen(snapshot.time, data.timezone)}</span>.</DialogDescription>
    </DialogHeader>
    <div className="flex min-w-0 items-center gap-2">
    {path && <Button type="button" variant="outline" size="icon-sm" onClick={() => go(parentPath(path))} data-testid="backup-files-up"><ArrowLeft className="rtl:rotate-180" aria-hidden="true" /><span className="sr-only">Back one folder</span></Button>}
    <Breadcrumb aria-label="Folder in the backup" className="min-w-0">
      <BreadcrumbList>
        {trail.map((step, index) => <span key={step.path} className="contents">
          {index > 0 && <BreadcrumbSeparator />}
          <BreadcrumbItem>
            {index === trail.length - 1
              ? <BreadcrumbPage ref={current} tabIndex={-1} className="font-medium wrap-anywhere outline-none" translate={step.path ? "no" : undefined} data-testid="backup-files-current">{step.name}</BreadcrumbPage>
              : <Button type="button" variant="link" className="h-auto p-0 whitespace-normal wrap-anywhere" translate={step.path ? "no" : undefined} onClick={() => go(step.path)} data-testid="backup-files-crumb">{step.name}</Button>}
          </BreadcrumbItem>
        </span>)}
      </BreadcrumbList>
    </Breadcrumb>
    </div>
    {problem
      ? <ProblemAlert problem={problem} onRetry={retry} testId="backup-files-problem">
        {path && <Button variant="outline" size="sm" onClick={() => go("")}><FolderOpen aria-hidden="true" />Go to the home folder</Button>}
      </ProblemAlert>
      : !folder
        ? <div aria-busy="true" className="flex flex-col gap-2" data-testid="backup-files-loading">
          <p role="status" className="text-sm text-muted-foreground">Reading the folder from the backup storage. This can take a few seconds.</p>
          <Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" />
        </div>
        : <>
          <p role="status" className="sr-only">{folderLabel(path)}: {formatNumber(entries.length)} {entries.length === 1 ? "name" : "names"}</p>
          {entries.length > 10 && <div role="search" className="flex flex-wrap items-center gap-x-3 gap-y-2">
            <div className="relative min-w-0 grow basis-56">
              <Search className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
              <Input type="search" value={query} aria-label="Find in this folder" placeholder="Find in this folder" autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} className="ps-8"
                aria-describedby={`${ids}-count`} onChange={(event) => setQuery(event.target.value)} data-testid="backup-files-find" />
            </div>
            <span id={`${ids}-count`} className="text-sm text-muted-foreground tabular-nums">{query.trim() ? `${formatNumber(found.length)} of ${formatNumber(entries.length)}` : `${formatNumber(entries.length)} names`}</span>
          </div>}
          {entries.length === 0
            ? <div className="rounded-lg border border-border p-4 text-sm text-muted-foreground" data-testid="backup-files-empty">This folder was empty in the backup.</div>
            : <ul role="list" tabIndex={0} aria-label={`In ${folderLabel(path)}`} className="max-h-[50vh] divide-y divide-border overflow-y-auto rounded-lg border border-border" data-testid="backup-files-list">
              {shown.length === 0 && <li className="p-4 text-sm text-muted-foreground">No name in this folder matches.</li>}
              {shown.map((entry) => <Row key={entry.name} entry={entry} path={joinPath(path, entry.name)} timezone={data.timezone} onOpen={go} onPick={onPick} />)}
              {found.length > shown.length && <li className="flex flex-wrap items-center gap-3 p-3 text-sm text-muted-foreground">
                <span className="tabular-nums">Showing {formatNumber(shown.length)} of {formatNumber(found.length)}</span>
                <Button variant="outline" size="sm" onClick={() => setShowAll(true)}>Show all</Button>
              </li>}
            </ul>}
          {note && <p className="text-sm text-muted-foreground" data-testid="backup-files-note">{note}</p>}
        </>}
    <DialogFooter>
      <DialogClose render={<Button type="button" variant="outline" />} data-testid="backup-files-close">Close</DialogClose>
    </DialogFooter>
  </div>;
}

function Row({ entry, path, timezone, onOpen, onPick }: { entry: BackupFile; path: string; timezone: string; onOpen: (path: string) => void; onPick: (picked: Picked) => void }) {
  const why = whyNotAlone(path, entry.type);
  const Icon = icons[entry.type];
  return <li className="flex flex-wrap items-center gap-x-3 gap-y-2 p-3" data-testid="backup-file" data-name={entry.name} data-type={entry.type}>
    <Icon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    <div className="min-w-0 flex-1 basis-32">
      {entry.type === "folder"
        ? <Button type="button" variant="link" className="h-auto max-w-full justify-start p-0 text-start whitespace-normal wrap-anywhere" translate="no" onClick={() => onOpen(path)} data-testid="backup-folder-open">{entry.name}</Button>
        : <span className="text-sm wrap-anywhere" translate="no">{entry.name}</span>}
      <div className="text-xs text-muted-foreground tabular-nums">
        {entry.type === "file" && `${formatBytes(entry.size)} · `}{entry.type === "link" && "Link · "}Changed {formatWhen(entry.modified, timezone)}
      </div>
      {why && <div className="text-xs text-muted-foreground">{why}</div>}
    </div>
    {!why && <Button type="button" variant="ghost" size="sm" className="text-primary" onClick={() => onPick({ path, item: entry })} data-testid="backup-file-choose">
      Restore…<span className="sr-only"> {entry.name}</span>
    </Button>}
  </li>;
}

function RestoreItem({ accountId, data, snapshot, picked, busy, problem, onBack, onPick, onRestore }: { accountId: string; data: SiteBackups; snapshot: Snapshot; picked: Picked; busy: boolean; problem?: Problem; onBack: () => void; onPick: (picked: Picked) => void; onRestore: (copyAs: string) => void }) {
  const ids = useId();
  const { path, item } = picked;
  const folder = parentPath(path);
  const day = backupDay(snapshot.time, data.timezone);
  const problemFrom = useProblemFrom();
  const [now, setNow] = useState<Now>();
  // Why the website's folder could not be read, while now is unknown.
  const [unread, setUnread] = useState<Problem>();
  const { attempt, retry, settle } = useRetry();
  const [taken, setTaken] = useState<ReadonlySet<string>>(new Set());
  const [way, setWay] = useState<"here" | "copy">("here");
  const [copyName, setCopyName] = useState(() => copyNameFor(item.name, item.type, day, new Set()));
  const [error, setError] = useState<string>();
  const [asked, setAsked] = useState(false);
  const nameRef = useRef<HTMLInputElement>(null);
  const titleRef = useRef<HTMLHeadingElement>(null);
  const edited = useRef(false);
  useEffect(() => { titleRef.current?.focus(); }, []);
  // What the website has there now, from the Files page's own list.
  useEffect(() => {
    const controller = new AbortController();
    listFolderAgain(accountId, folder, { signal: controller.signal }).then(
      (list) => {
        if (controller.signal.aborted) return;
        const entry = list.entries.find((e) => e.name === item.name);
        const names = new Set(list.entries.map((e) => e.name));
        const found: Now = entry ? { state: "there", entry } : list.truncated ? { state: "unknown" } : { state: "free" };
        setNow(found); setTaken(names); setUnread(undefined); settle();
        if (!edited.current) setCopyName(copyNameFor(item.name, item.type, day, names));
        if (whyNotHere(item, found)) setWay("copy");
      },
      (failure: unknown) => {
        if (controller.signal.aborted) return;
        const noFolder = failure instanceof FilesApiError && failure.status === 404;
        setNow({ state: noFolder ? "no-folder" : "unknown" });
        setUnread(noFolder ? undefined : { ...problemFrom(failure, ""), what: "The panel could not look at the website" });
        settle();
      },
    );
    return () => controller.abort();
  }, [accountId, folder, item, day, attempt, settle, problemFrom]);

  const blocked = now ? whyNotHere(item, now) : "";
  const gone = now?.state === "no-folder";
  const running = Boolean(data.running);
  const check = (value: string) => {
    const wrong = checkName(value);
    if (wrong) return wrong;
    if (value === item.name) return "The copy needs another name than the original.";
    if (taken.has(value)) return "The website already has a file or folder with this name. Choose another.";
    return undefined;
  };
  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (busy || running || gone || !now) return;
    if (way === "copy") {
      const wrong = check(copyName);
      if (wrong) { setError(wrong); nameRef.current?.focus(); return; }
    }
    setAsked(true);
    onRestore(way === "copy" ? copyName : "");
  };
  const has = (size: number, modified: string, type: BackupFile["type"]) => `${{ file: formatBytes(size), folder: "A folder", link: "A link", other: "A special file" }[type]}, changed ${formatWhen(modified, data.timezone)}`;

  return <form method="post" onSubmit={submit} className="grid min-w-0 gap-4" data-testid="restore-item-form">
    <DialogHeader>
      <DialogTitle ref={titleRef} tabIndex={-1} className="pe-8 leading-snug wrap-anywhere outline-none">Restore <bdi translate="no">{item.name}</bdi></DialogTitle>
      <DialogDescription className="wrap-anywhere">A {item.type} in <span translate={folder ? "no" : undefined}>{folderLabel(folder)}</span>, from the backup of <span className="tabular-nums">{formatWhen(snapshot.time, data.timezone)}</span>.</DialogDescription>
    </DialogHeader>
    <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-1 rounded-lg border border-border bg-muted p-3 text-sm" data-testid="restore-item-compare">
      <dt className="text-muted-foreground">In the backup</dt>
      <dd className="min-w-0 tabular-nums" data-testid="restore-item-then">{item.modified ? has(item.size, item.modified, item.type) : "The folder as it was"}</dd>
      <dt className="text-muted-foreground">On the website now</dt>
      <dd className="min-w-0 tabular-nums" aria-live="polite" data-testid="restore-item-now" data-state={now?.state ?? "loading"}>
        {!now ? "Looking…" : now.state === "there" ? has(now.entry.size, now.entry.modified, now.entry.type) : now.state === "free" ? "Not there" : now.state === "no-folder" ? "Its folder is not there any more" : "The panel could not look. The server checks again before it changes anything."}
      </dd>
    </dl>
    {unread && <ProblemAlert problem={unread} retryLabel="Look again" onRetry={retry} testId="restore-item-unread" />}
    {gone
      ? <Alert variant="info" data-testid="restore-item-gone">
        <Folder aria-hidden="true" />
        <AlertTitle>The folder it was in is gone</AlertTitle>
        <AlertDescription className="flex flex-col gap-2">
          {folder === siteFolder || folder === ""
            ? <span>Close this and use Restore… beside the backup to bring all the files back.</span>
            : <><span>Bring that folder back instead: it has this {item.type} in it.</span>
              <Button type="button" variant="outline" size="sm" className="h-auto min-h-8 self-start whitespace-normal wrap-anywhere" onClick={() => onPick({ path: folder, item: { name: name(folder), type: "folder", size: 0, modified: "" } })} data-testid="restore-item-parent">
                <Folder aria-hidden="true" />Restore the folder {name(folder)}</Button></>}
        </AlertDescription>
      </Alert>
      : <FieldSet className="gap-3">
        <FieldLegend id={`${ids}-way`} variant="label">How to bring it back</FieldLegend>
        <RadioGroup name="restore-way" aria-labelledby={`${ids}-way`} value={way} disabled={busy} onValueChange={(value: unknown) => { if (value === "here" || value === "copy") setWay(value); }} className="gap-4">
          <div className="flex flex-col gap-1">
            <Label htmlFor={`${ids}-here`} className={blocked ? "text-muted-foreground" : ""}>
              <RadioGroupItem value="here" id={`${ids}-here`} disabled={Boolean(blocked)} aria-describedby={`${ids}-here-effect`} data-testid="restore-here" />Restore here
            </Label>
            <p id={`${ids}-here-effect`} className="ps-6 text-sm text-muted-foreground" data-testid="restore-here-effect">{blocked || (now ? hereEffect(item, now) : "")}</p>
          </div>
          <div className="flex flex-col gap-1">
            <Label htmlFor={`${ids}-copy`}><RadioGroupItem value="copy" id={`${ids}-copy`} aria-describedby={`${ids}-copy-effect`} data-testid="restore-copy" />Restore as a copy</Label>
            <p id={`${ids}-copy-effect`} className="ps-6 text-sm text-muted-foreground">{copyEffect}</p>
          </div>
        </RadioGroup>
        {way === "copy" && <Field data-invalid={error ? true : undefined}>
          <FieldLabel htmlFor={`${ids}-name`}>Name of the copy</FieldLabel>
          <Input ref={nameRef} id={`${ids}-name`} value={copyName} disabled={busy} className="font-mono" type="text" autoComplete="off" autoCapitalize="none" autoCorrect="off" spellCheck={false} translate="no"
            aria-invalid={error ? true : undefined} aria-describedby={error ? `${ids}-name-error` : `${ids}-name-hint`}
            onChange={(event) => { edited.current = true; setCopyName(event.target.value); if (error) setError(check(event.target.value)); }} onBlur={() => setError(check(copyName))} data-testid="restore-copy-name" />
          {error ? <FieldError id={`${ids}-name-error`}><span className="sr-only">Error: </span>{error}</FieldError> : <FieldDescription id={`${ids}-name-hint`} className="wrap-anywhere">It goes in {folderLabel(folder)}.</FieldDescription>}
        </Field>}
      </FieldSet>}
    {running && !busy && <p role="status" className="text-sm text-foreground" data-testid="restore-item-waits">A backup or restore of this website is running. You can start this one when it has finished.</p>}
    {asked && problem && <ProblemAlert problem={problem} testId="restore-item-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={busy} onClick={onBack} data-testid="restore-item-back"><ArrowLeft className="rtl:rotate-180" aria-hidden="true" />Back to the files</Button>
      {!gone && <BusyButton type="submit" busy={busy} busyLabel="Starting the restore…" disabled={running || !now} data-testid="restore-item-confirm">
        {way === "copy" ? <Copy aria-hidden="true" /> : <ArchiveRestore aria-hidden="true" />}{way === "copy" ? "Restore as a copy" : "Restore here"}
      </BusyButton>}
    </DialogFooter>
  </form>;
}
