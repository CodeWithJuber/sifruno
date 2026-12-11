import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent, KeyboardEvent, ReactNode, Ref } from "react";
import { Link, useLocation, useNavigate } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowLeft, ArrowUp, Check, CircleAlert, Copy, Download, File, FileText, Folder, FolderInput, FolderOpen, FolderPlus, KeyRound, Link2, LockKeyhole, Pencil, Plus, RefreshCw, Save, Search, Trash2, Undo2, Upload, X } from "lucide-react";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { actionsFor, checkMove, checkName, checkText, deleteEntry, downloadURL, FilesApiError, folderLabel, joinPath, listFolder, makeFolder, maxTextBytes, modeLabel, modeOf, modeWords, modifiedLabel, moveEffects, moveEntry, moveSummary, parentPath, pathTrail, permissionsOf, readText, renameEntry, saveText, setPermissions, siteFolder, sizeLabel, sortEntries, specialBits, typedFolder, typeLabel, uploadFile } from "@/lib/files-api";
import { filterEntries, findActive, findAnnouncement, findCountText, findHint } from "@/lib/files-find";
import type { FileEntry, Folder as FolderList, Permissions, Triple } from "@/lib/files-api";
import { getWebsite, listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { formatNumber } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { checkPastedKey, limitReached, looksPrivate, rsaKeyBits, typeName } from "@/lib/ssh-keys";
import type { PublicKey } from "@/lib/ssh-keys";
import { nextStepFor, onlyYourHostCan, yourHost } from "@/lib/your-host";
import { useShell } from "@/shell/context";
import { useProblemFrom } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { keyName, useSiteSftp } from "@/websites/use-site-sftp";
import { ActionMenu, BusyButton, Outcome, ProblemAlert } from "./WebsitesPage";

// One website's Files page: the hosting account's real home folder. Every
// change runs on the server as the website's own user, so the account's
// permissions and disk quota apply, and a link is shown as a link and never
// followed. A suspended website's files can be looked at and downloaded,
// not changed. Controls are the design system's and size themselves, also
// on touch screens.

const panel = "rounded-lg border border-border bg-card";
const linkButton = (variant: "default" | "outline" | "ghost", size: "sm" | "default" = "default") =>
  cn(buttonVariants({ variant, size }));

// A file name keeps its extension in view when it is cut short: only the
// part before it truncates. The whole name stays in the text.
function FileName({ name }: { name: string }) {
  const dot = name.lastIndexOf(".");
  const split = dot > 0 && name.length - dot <= 8;
  return <span className="flex min-w-0 whitespace-nowrap" title={name}>
    <span className="min-w-0 overflow-hidden text-ellipsis">{split ? name.slice(0, dot) : name}</span>{split ? name.slice(dot) : ""}
  </span>;
}

function EntryIcon({ entry }: { entry: FileEntry }) {
  const Icon = entry.type === "folder" ? Folder : entry.type === "link" ? Link2 : entry.size <= maxTextBytes && entry.type === "file" ? FileText : File;
  return <Icon className={cn("size-4 shrink-0", entry.type === "folder" ? "text-primary" : "text-muted-foreground")} aria-hidden="true" />;
}

// One member per kind, so a check of kind narrows to exactly one.
type Dialogs =
  | { kind: "new-folder" }
  | { kind: "new-file" }
  | { kind: "rename"; entry: FileEntry }
  | { kind: "move"; entry: FileEntry }
  | { kind: "delete"; entry: FileEntry }
  | { kind: "mode"; entry: FileEntry };

interface Upload { id: number; file: File; sent: number; state: "waiting" | "sending" | "done" | "exists" | "failed"; problem?: Problem }

interface Editing { path: string; version: string; saved: string; draft: string; isNew: boolean }

export function SiteFiles({ accountId, path }: { accountId: string; path: string }) {
  const navigate = useNavigate();
  const { viewer } = useShell();
  const problemFrom = useProblemFrom();
  const [site, setSite] = useState<Website>();
  const [folder, setFolder] = useState<FolderList>();
  const [problem, setProblem] = useState<Problem>();
  const [actionProblem, setActionProblem] = useState<Problem>();
  const [loading, setLoading] = useState(true);
  const [round, setRound] = useState(0);
  const [notice, setNotice] = useState("");
  const [spoken, setSpoken] = useState("");
  const [dialog, setDialog] = useState<Dialogs>();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<Editing>();
  const [uploads, setUploads] = useState<Upload[]>([]);
  const uploadInput = useRef<HTMLInputElement>(null);
  const uploadSeq = useRef(0);
  const headingRef = useRef<HTMLHeadingElement>(null);
  // Find in this folder: kept on the page, not in the address, and emptied
  // when another folder opens.
  const [query, setQuery] = useState("");
  const [findSpoken, setFindSpoken] = useState("");
  const findRef = useRef<HTMLInputElement>(null);
  const typedOnce = useRef(false);
  // The last move, for the status line's link to where it went. After a
  // move the row is gone, so focus goes to that link.
  const [moved, setMoved] = useState<{ message: string; folder: string }>();
  const movedLink = useRef<HTMLAnchorElement>(null);
  const focusMoved = useRef(false);
  // Rename and Move are one route; a viewer who may not call it is offered neither.
  const mayRename = viewer.can("POST /api/v1/websites/sites/{account_id}/files/rename");

  const say = useCallback((message: string) => { setNotice(message); setSpoken(""); window.setTimeout(() => setSpoken(message), 150); }, []);
  const reload = useCallback(() => setRound((value) => value + 1), []);
  useEffect(() => { typedOnce.current = false; setQuery(""); setFindSpoken(""); setMoved(undefined); }, [path]);
  const goTo = useCallback((next: string) => {
    setNotice("");
    setActionProblem(undefined);
    void navigate({ to: "/websites/sites/$accountId/files", params: { accountId }, search: next ? { path: next } : {} });
  }, [accountId, navigate]);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    setProblem(undefined);
    (async () => {
      try {
        const [nextSite, nextFolder] = await Promise.all([site?.account_id === accountId ? Promise.resolve(site) : getWebsite(accountId, { signal: controller.signal }), listFolder(accountId, path, { signal: controller.signal })]);
        setSite(nextSite);
        setFolder(nextFolder);
      } catch (error) {
        if (!controller.signal.aborted) setProblem(problemFrom(error, "The folder could not be opened."));
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    })();
    return () => controller.abort();
    // The site is read once per page; the folder on every visit and reload.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accountId, path, round]);

  // Arriving from the website's tab bar: start at the heading, as Domains,
  // Databases and Backups do, so focus is not left on the page's body. A
  // link to SFTP access starts there instead.
  const domain = site?.domain;
  const hash = useLocation({ select: (location) => location.hash });
  // Read on arrival only; following the link later is the section's concern.
  const arrivedAtSftp = useRef(hash === sftpAnchor);
  useEffect(() => {
    if (!domain) return;
    if (!arrivedAtSftp.current) headingRef.current?.focus();
    document.title = `Files · ${domain} · Sifruno`;
  }, [domain]);

  // A folder the platform keeps (OpenLiteSpeed's .lsns) is read-only here.
  const locked = folder && folder.path === path ? folder.locked : undefined;
  const writable = site?.state === "active" && !locked;
  const current = folder && folder.path === path ? folder : undefined;
  const entries = useMemo(() => current ? sortEntries(current.entries) : [], [current]);
  const names = new Set(entries.map((entry) => entry.name));
  const shown = useMemo(() => filterEntries(entries, query), [entries, query]);
  const finding = findActive(query);
  const partial = Boolean(current && (current.truncated || current.skipped > 0));

  // The count is spoken once typing has paused, not on every key.
  const shownCount = shown.length;
  const totalCount = entries.length;
  useEffect(() => {
    if (!typedOnce.current) return;
    const timer = window.setTimeout(() => setFindSpoken(findAnnouncement(query, shownCount, totalCount, formatNumber)), 700);
    return () => window.clearTimeout(timer);
  }, [query, shownCount, totalCount]);
  const find = (next: string) => { typedOnce.current = true; setQuery(next); };
  const clearFind = () => { find(""); findRef.current?.focus(); };

  const open = (next: Dialogs) => { setActionProblem(undefined); setDialog(next); setDialogOpen(true); };
  const finished = (message: string) => { setDialogOpen(false); setMoved(undefined); say(message); reload(); };
  const movedTo = (name: string, to: string) => {
    const message = `Moved ${name} to ${folderLabel(to)}.`;
    focusMoved.current = true;
    setDialogOpen(false);
    say(message);
    setMoved({ message, folder: to });
    reload();
  };

  const openEditor = async (entry: FileEntry) => {
    const target = joinPath(path, entry.name);
    setActionProblem(undefined);
    try {
      const text = await readText(accountId, target);
      setEditing({ path: target, version: text.file.version ?? "", saved: text.content, draft: text.content, isNew: false });
      setNotice("");
    } catch (error) {
      setActionProblem(problemFrom(error, "The file could not be opened."));
    }
  };

  const startUploads = async (files: File[]) => {
    const added = files.map((file) => ({ id: ++uploadSeq.current, file, sent: 0, state: "waiting" as const }));
    setUploads((current) => [...current.filter((u) => u.state === "sending" || u.state === "waiting"), ...added]);
    for (const item of added) await sendUpload(item, false);
    reload();
  };
  const sendUpload = async (item: Upload, overwrite: boolean) => {
    const update = (change: Partial<Upload>) => setUploads((current) => current.map((u) => u.id === item.id ? { ...u, ...change } : u));
    update({ state: "sending", sent: 0, problem: undefined });
    try {
      await uploadFile(accountId, path, item.file, overwrite, (sent) => update({ sent }));
      update({ state: "done", sent: item.file.size });
      say(`Uploaded ${item.file.name}.`);
    } catch (error) {
      const failed = problemFrom(error, "The file was not uploaded.");
      update({ state: error instanceof FilesApiError && error.status === 409 && /already there/.test(error.why) ? "exists" : "failed", problem: failed });
    }
  };

  if (!site) return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="site-files">
    {problem
      ? <ProblemAlert problem={problem} testId="files-problem">{problem.status !== 404 && <Button variant="outline" size="sm" onClick={reload}><RefreshCw aria-hidden="true" />Try again</Button>}</ProblemAlert>
      : <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true" data-testid="files-loading"><span className="sr-only">Loading the files</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-64 w-full" /></div>}
  </div>;

  if (editing) return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="site-files" data-account-id={site.account_id}>
    <Editor accountId={accountId} editing={editing} onChange={setEditing}
      onClose={() => { const where = parentPath(editing.path); setEditing(undefined); if (where !== path) goTo(where); else reload(); }} />
    <div aria-live="polite" className="sr-only" data-testid="files-announcer">{spoken}</div>
  </div>;

  const trail = pathTrail(path);
  return <div className="flex w-full max-w-5xl flex-col gap-4" data-testid="site-files" data-account-id={site.account_id}>
    <h2 ref={headingRef} tabIndex={-1} className="sr-only outline-none" data-testid="files-heading">Files</h2>
    {site.state !== "active" && <Alert variant="info" data-testid="files-read-only">
      <LockKeyhole aria-hidden="true" />
      <AlertTitle>{site.state === "suspended" ? "Suspended: files are read-only" : "Files are read-only for now"}</AlertTitle>
      {/* An admin resumes or checks it; a customer is told who can. */}
      <AlertDescription>{site.state === "suspended"
        ? nextStepFor(viewer.restricted, "Resume the website in its Settings tab to change them.", `This website was suspended by ${yourHost}. ${onlyYourHostCan("resume it")}`)
        : nextStepFor(viewer.restricted, "The hosting account needs a check first. Its Settings tab says what to do.", `The hosting account needs a check first. ${onlyYourHostCan("run that check")}`)}</AlertDescription>
    </Alert>}

    {actionProblem && <ProblemAlert problem={actionProblem} testId="files-action-problem">
      <Button variant="outline" size="sm" onClick={() => setActionProblem(undefined)}>Dismiss</Button>
    </ProblemAlert>}

    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="files-folder-heading">
      <div className="flex flex-col gap-3">
        <Breadcrumb aria-label="Folder">
          <BreadcrumbList>
            {trail.map((step, index) => <span key={step.path} className="contents">
              {index > 0 && <BreadcrumbSeparator />}
              <BreadcrumbItem>
                {index === trail.length - 1
                  ? <BreadcrumbPage className="font-medium wrap-anywhere" data-testid="files-current">{step.name}</BreadcrumbPage>
                  : <BreadcrumbLink render={<Link to="/websites/sites/$accountId/files" params={{ accountId }} search={step.path ? { path: step.path } : {}} onClick={() => { setNotice(""); setActionProblem(undefined); }} />} className="wrap-anywhere text-primary" translate="no" data-testid="files-crumb">{step.name}</BreadcrumbLink>}
              </BreadcrumbItem>
            </span>)}
          </BreadcrumbList>
        </Breadcrumb>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h3 id="files-folder-heading" className="sr-only" translate="no">{path ? `/${path}` : "Home folder"}</h3>
          <div className="flex flex-wrap items-center gap-2">
            {writable && <>
              <Button size="sm" onClick={() => uploadInput.current?.click()} data-testid="files-upload"><Upload aria-hidden="true" />Upload files<span className="sr-only">, up to 64&nbsp;MB each</span></Button>
              <input ref={uploadInput} type="file" multiple className="sr-only" tabIndex={-1} aria-hidden="true" data-testid="files-upload-input"
                onChange={(event) => { const picked = Array.from(event.currentTarget.files ?? []); event.currentTarget.value = ""; if (picked.length) void startUploads(picked); }} />
              <Button variant="outline" size="sm" onClick={() => open({ kind: "new-folder" })} data-testid="files-new-folder"><FolderPlus aria-hidden="true" />New folder</Button>
              <Button variant="outline" size="sm" onClick={() => open({ kind: "new-file" })} data-testid="files-new-file"><FileText aria-hidden="true" />New file</Button>
            </>}
            {path && <Link to="/websites/sites/$accountId/files" params={{ accountId }} search={parentPath(path) ? { path: parentPath(path) } : {}} className={cn(buttonVariants({ variant: "ghost", size: "sm" }))} data-testid="files-up"><ArrowLeft className="rtl:rotate-180" aria-hidden="true" />Up</Link>}
            <Button variant="ghost" size="icon-sm" onClick={reload} disabled={loading} data-testid="files-refresh"><RefreshCw aria-hidden="true" /><span className="sr-only">Refresh</span></Button>
          </div>
        </div>
        {moved && moved.message === notice
          ? <div className="flex flex-wrap items-center gap-x-3 gap-y-1" data-testid="files-moved">
            <Outcome text={notice} testId="files-notice" />
            <Link ref={movedLink} to="/websites/sites/$accountId/files" params={{ accountId }} search={moved.folder ? { path: moved.folder } : {}}
              className="text-sm text-primary underline underline-offset-4 wrap-anywhere hover:decoration-2" translate="no" data-testid="files-moved-open">
              <span translate="yes">Open </span>{folderLabel(moved.folder)}
            </Link>
          </div>
          : <Outcome text={notice} testId="files-notice" />}
        {locked && <div className="flex items-start gap-2 text-sm text-foreground" data-testid="files-folder-locked">
          <LockKeyhole className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" aria-hidden="true" />
          <span>Locked: {locked} You can look inside, but not add, change or remove anything here.</span>
        </div>}
      </div>

      {uploads.length > 0 && <UploadList uploads={uploads} onReplace={(item) => void sendUpload(item, true).then(reload)} onClear={() => setUploads((current) => current.filter((u) => u.state === "sending" || u.state === "waiting"))} />}

      {problem
        ? <ProblemAlert problem={problem} testId="files-problem">
          <Button variant="outline" size="sm" onClick={reload}><RefreshCw aria-hidden="true" />Try again</Button>
          {path && <Button variant="outline" size="sm" onClick={() => goTo("")}><FolderOpen aria-hidden="true" />Go to the home folder</Button>}
        </ProblemAlert>
        : loading && !folder ? <div aria-busy="true" className="flex flex-col gap-2"><span className="sr-only">Loading the folder</span><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
        : entries.length === 0 && current
          ? <Empty className="border border-dashed border-border py-8" data-testid="files-empty">
            <EmptyHeader>
              <EmptyMedia variant="icon"><FolderOpen aria-hidden="true" /></EmptyMedia>
              <EmptyTitle>This folder is empty</EmptyTitle>
              <EmptyDescription>{writable ? "Upload files, or make a new folder or file here." : "There is nothing in this folder."}</EmptyDescription>
            </EmptyHeader>
          </Empty>
          : <>
            <FindField inputRef={findRef} query={query} onChange={find} onClear={clearFind} hint={findHint(folderLabel(path), partial)}
              count={finding ? findCountText(shown.length, entries.length, formatNumber) : `${formatNumber(entries.length)} ${entries.length === 1 ? "entry" : "entries"}`} />
            {finding && shown.length === 0
              ? <Empty className="border border-dashed border-border py-8" data-testid="files-find-empty">
                <EmptyHeader>
                  <EmptyMedia variant="icon"><Search aria-hidden="true" /></EmptyMedia>
                  <EmptyTitle className="wrap-anywhere">Nothing in this folder matches <span translate="no">{query.trim()}</span></EmptyTitle>
                  <EmptyDescription>Only the names in {folderLabel(path)} are searched, not what is inside its folders. Check the spelling, or clear the search to see everything here.</EmptyDescription>
                </EmptyHeader>
                <EmptyContent><Button variant="outline" size="sm" onClick={clearFind} data-testid="files-find-clear-empty"><X aria-hidden="true" />Clear the search</Button></EmptyContent>
              </Empty>
              : <FileTable key={path} entries={shown} path={path} writable={writable} mayRename={mayRename} accountId={accountId} busy={loading}
                onEdit={(entry) => void openEditor(entry)} onDialog={open} />}
          </>}
      {current && (current.skipped > 0 || current.truncated) && <div className="text-sm text-muted-foreground" data-testid="files-hidden-note">
        {current.truncated && <div>This folder holds more than 5000 names; the first 5000 are shown. Use SFTP to work with the rest.</div>}
        {current.skipped > 0 && <div>{current.skipped === 1 ? "1 name is" : `${current.skipped} names are`} not shown because the file manager cannot use {current.skipped === 1 ? "it" : "them"} (not text, a control character, or longer than 255 bytes). Use SFTP for {current.skipped === 1 ? "it" : "them"}.</div>}
        {finding && <div data-testid="files-find-partial">Find searches only the names shown here, not the ones left out.</div>}
      </div>}
    </section>

    <SftpAccess site={site} />

    <Dialog open={dialogOpen} onOpenChange={(next) => { if (!next) setDialogOpen(false); }}>
      <DialogContent className="sm:max-w-md" data-testid="files-dialog"
        finalFocus={() => { if (!focusMoved.current) return true; focusMoved.current = false; return movedLink.current ?? findRef.current ?? headingRef.current ?? true; }}>
        {dialog && (dialog.kind === "new-folder" || dialog.kind === "new-file"
          ? <NameForm key={`${dialog.kind}-${round}`} title={dialog.kind === "new-folder" ? "New folder" : "New file"} label={dialog.kind === "new-folder" ? "Folder name" : "File name"}
            description={`It is made in ${path ? `/${path}` : "the home folder"}.`} initial="" taken={names} submit={dialog.kind === "new-folder" ? "Make folder" : "Open in the editor"}
            onCancel={() => setDialogOpen(false)}
            onSubmit={async (name) => {
              if (dialog.kind === "new-file") { setDialogOpen(false); setEditing({ path: joinPath(path, name), version: "", saved: "", draft: "", isNew: true }); return; }
              await makeFolder(accountId, joinPath(path, name));
              finished(`Made the folder ${name}.`);
            }} />
          : dialog.kind === "rename"
            ? <NameForm key={`rename-${dialog.entry.name}`} title={`Rename ${dialog.entry.name}`} label="New name" description={dialog.entry.type === "link" ? "The link itself is renamed; what it points to is not." : "Links to it by its old name, in pages or code, stop working."}
              initial={dialog.entry.name} taken={names} submit="Rename" onCancel={() => setDialogOpen(false)}
              onSubmit={async (name) => { await renameEntry(accountId, joinPath(path, dialog.entry.name), joinPath(path, name)); finished(`Renamed ${dialog.entry.name} to ${name}.`); }} />
            : dialog.kind === "move"
              ? <MoveForm key={`move-${dialog.entry.name}`} accountId={accountId} entry={dialog.entry} from={joinPath(path, dialog.entry.name)}
                onCancel={() => setDialogOpen(false)} onMoved={(to) => movedTo(dialog.entry.name, to)} />
            : dialog.kind === "delete"
              ? <DeleteForm entry={dialog.entry} onCancel={() => setDialogOpen(false)}
                onDelete={async () => { await deleteEntry(accountId, joinPath(path, dialog.entry.name)); finished(`Deleted ${dialog.entry.name}.`); }} />
              : <ModeForm key={`mode-${dialog.entry.name}`} entry={dialog.entry} onCancel={() => setDialogOpen(false)}
                onSave={async (mode) => { await setPermissions(accountId, joinPath(path, dialog.entry.name), mode); finished(`Changed the permissions of ${dialog.entry.name} to ${mode} (${modeLabel(mode)}).`); }} />)}
      </DialogContent>
    </Dialog>
    <div aria-live="polite" className="sr-only" data-testid="files-announcer">{spoken}</div>
    <div aria-live="polite" className="sr-only" data-testid="files-find-announcer">{findSpoken}</div>
  </div>;
}

// ---- Find in this folder --------------------------------------------------------------

// Filters the names listed, as typed. Escape clears it.
function FindField({ inputRef, query, onChange, onClear, hint, count }: { inputRef: Ref<HTMLInputElement>; query: string; onChange: (next: string) => void; onClear: () => void; hint: string; count: string }) {
  const id = useId();
  return <div role="search" className="flex flex-col gap-1.5" data-testid="files-find">
    <label htmlFor={`${id}-find`} className="text-sm font-medium text-foreground">Find in this folder</label>
    <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
      <div className="relative min-w-0 grow basis-56">
        <Search className="pointer-events-none absolute start-2.5 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
        <Input ref={inputRef} id={`${id}-find`} type="search" value={query} placeholder="Name, or a pattern such as *.php" autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false}
          className="ps-8 [&::-webkit-search-cancel-button]:hidden" aria-describedby={`${id}-hint ${id}-count`} enterKeyHint="search"
          onChange={(event) => onChange(event.target.value)} onKeyDown={(event) => { if (event.key === "Escape" && query) { event.preventDefault(); onClear(); } }} data-testid="files-find-input" />
      </div>
      <span id={`${id}-count`} className="text-sm text-muted-foreground tabular-nums" data-testid="files-find-count">{count}</span>
      {query && <Button variant="ghost" size="sm" onClick={onClear} data-testid="files-find-clear"><X aria-hidden="true" />Clear<span className="sr-only"> the search</span></Button>}
    </div>
    <span id={`${id}-hint`} className="text-xs text-muted-foreground" data-testid="files-find-hint">{hint}</span>
  </div>;
}

// ---- The folder's table ---------------------------------------------------------------

// A folder can hold 5000 names: the first rowsAtOnce draw at once, so the
// page answers at once, and the rest come with Show all.
const rowsAtOnce = 500;

function FileTable({ entries: all, path, writable, mayRename, accountId, busy, onEdit, onDialog }: { entries: FileEntry[]; path: string; writable: boolean; mayRename: boolean; accountId: string; busy: boolean; onEdit: (entry: FileEntry) => void; onDialog: (dialog: Dialogs) => void }) {
  const caption = useId();
  const [showAll, setShowAll] = useState(false);
  const entries = showAll ? all : all.slice(0, rowsAtOnce);
  // The wrapper scrolls on its own and is a container, so the table adapts
  // to its own width. Keyboard users reach it with Tab to scroll it.
  return <div role="region" aria-labelledby={caption} tabIndex={0} aria-busy={busy} className="@container rounded-lg border border-border" data-testid="files-table">
    {/* Narrower than @xl, each row stacks: the name with its details, then
        its actions. The header row is then hidden, as its columns are. */}
    <Table className="table-fixed @max-xl:block">
      <TableCaption id={caption} className="sr-only">Files and folders in {path ? `/${path}` : "the home folder"}</TableCaption>
      <TableHeader className="@max-xl:hidden">
        <TableRow>
          <TableHead scope="col" className="ps-3 text-start">Name</TableHead>
          <TableHead scope="col" className="hidden w-24 text-end @xl:table-cell">Size</TableHead>
          <TableHead scope="col" className="hidden w-52 text-start @4xl:table-cell">Permissions</TableHead>
          <TableHead scope="col" className="hidden w-44 text-start @2xl:table-cell">Modified</TableHead>
          <TableHead scope="col" className="w-32 pe-3 text-end"><span className="sr-only">Actions</span></TableHead>
        </TableRow>
      </TableHeader>
      <TableBody className="@max-xl:block">
        {entries.map((entry) => {
          const can = actionsFor(entry, joinPath(path, entry.name), writable);
          return <TableRow key={entry.name} className="[contain-intrinsic-size:auto_3rem] [content-visibility:auto] @max-xl:flex @max-xl:flex-col" data-testid="file-row" data-name={entry.name} data-type={entry.type}>
            <TableCell className="ps-3 @max-xl:block @max-xl:pe-3">
              <div className="flex min-w-0 items-center gap-2">
                <EntryIcon entry={entry} />
                {can.open
                  ? <Link to="/websites/sites/$accountId/files" params={{ accountId }} search={{ path: joinPath(path, entry.name) }} className="flex min-w-0 text-start text-primary underline-offset-4 hover:underline" translate="no" data-testid="open-folder"><FileName name={entry.name} /><span className="sr-only"> (folder)</span></Link>
                  : <span className="flex min-w-0 text-foreground" translate="no"><FileName name={entry.name} /></span>}
                {entry.type === "link" && <Badge variant="secondary" className="shrink-0">Link</Badge>}
                {entry.type === "other" && <Badge variant="secondary" className="shrink-0">Special</Badge>}
                {joinPath(path, entry.name) === siteFolder
                  ? <Badge variant="outline" className="shrink-0">Website folder</Badge>
                  : entry.locked && <Badge variant="outline" className="shrink-0" data-testid="file-locked"><LockKeyhole aria-hidden="true" />Locked</Badge>}
              </div>
              {entry.locked && <div className="mt-1 ps-6 text-xs whitespace-normal text-muted-foreground" data-testid="file-locked-note">{entry.locked}</div>}
              {/* On a narrow table the hidden columns' values move under the name. */}
              <div className="mt-1 ps-6 text-xs whitespace-normal text-muted-foreground @2xl:hidden">
                {typeLabel(entry)}{entry.type === "file" ? `, ${sizeLabel(entry.size)}` : ""} · {modifiedLabel(entry.modified)}
              </div>
              <div className="mt-1 ps-6 text-xs whitespace-normal text-muted-foreground @4xl:hidden" data-testid="file-mode-words-narrow">
                {modeWords(entry.mode, entry.type)} (<code>{modeLabel(entry.mode)}</code>)
              </div>
            </TableCell>
            <TableCell className="hidden text-end text-muted-foreground tabular-nums @xl:table-cell">{entry.type === "file" ? sizeLabel(entry.size) : "—"}</TableCell>
            <TableCell className="hidden whitespace-normal @4xl:table-cell">
              <span className="block text-xs text-foreground" data-testid="file-mode-words">{modeWords(entry.mode, entry.type)}</span>
              <code className="text-xs text-muted-foreground" title={`${entry.mode}`}>{modeLabel(entry.mode)}</code>
            </TableCell>
            <TableCell className="hidden text-muted-foreground @2xl:table-cell">{modifiedLabel(entry.modified)}</TableCell>
            <TableCell className="pe-3 @max-xl:block @max-xl:ps-6 @max-xl:pt-0">
              <div className="flex flex-wrap justify-end gap-1 @max-xl:justify-start">
                {can.edit && <Button variant="ghost" size="icon-sm" onClick={() => onEdit(entry)} data-testid="edit-file"><Pencil aria-hidden="true" /><span className="sr-only">{writable ? "Edit" : "Read"} {entry.name}</span></Button>}
                {can.download && <a href={downloadURL(accountId, joinPath(path, entry.name))} download={entry.name} className={buttonVariants({ variant: "ghost", size: "icon-sm" })} data-testid="download-file"><Download aria-hidden="true" /><span className="sr-only">Download {entry.name}</span></a>}
                {((can.rename && mayRename) || can.permissions || can.remove) && <ActionMenu label={`More actions for ${entry.name}`} testId="entry-actions" actions={[
                  ...(can.rename && mayRename ? [{ label: "Rename", onClick: () => onDialog({ kind: "rename", entry }), testId: "rename-entry" }] : []),
                  ...(can.move && mayRename ? [{ label: "Move…", onClick: () => onDialog({ kind: "move", entry }), testId: "move-entry" }] : []),
                  ...(can.permissions ? [{ label: "Permissions", onClick: () => onDialog({ kind: "mode", entry }), testId: "mode-entry" }] : []),
                  ...(can.remove ? [{ label: "Delete", danger: true, onClick: () => onDialog({ kind: "delete", entry }), testId: "delete-entry" }] : []),
                ]} />}
              </div>
            </TableCell>
          </TableRow>;
        })}
      </TableBody>
    </Table>
    {all.length > entries.length && <div className="flex flex-wrap items-center gap-3 border-t border-border p-3 text-sm text-muted-foreground" data-testid="files-show-all">
      <span className="tabular-nums">Showing {formatNumber(entries.length)} of {formatNumber(all.length)}</span>
      <Button variant="outline" size="sm" onClick={() => setShowAll(true)}>Show all</Button>
    </div>}
  </div>;
}

// ---- Uploads ------------------------------------------------------------------------------

function UploadList({ uploads, onReplace, onClear }: { uploads: Upload[]; onReplace: (item: Upload) => void; onClear: () => void }) {
  const finished = uploads.every((u) => u.state !== "sending" && u.state !== "waiting");
  return <section aria-label="Uploads" className="flex flex-col gap-2 rounded-lg border border-border p-3" data-testid="files-uploads">
    <ul role="list" className="flex flex-col gap-2">
      {uploads.map((item) => <li key={item.id} className="flex flex-col gap-2" data-testid="upload-row" data-state={item.state}>
        <div className="flex flex-wrap items-center justify-between gap-2 text-sm">
          <span className="flex min-w-0 items-center gap-2"><Upload className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" /><FileName name={item.file.name} /></span>
          <span className="text-muted-foreground">
            <span className="tabular-nums">{item.state === "waiting" ? "Waiting" : item.state === "sending" ? `${sizeLabel(item.sent)} of ${sizeLabel(item.file.size)}` : item.state === "done" ? "Uploaded" : item.state === "exists" ? "Not replaced" : "Failed"}</span>
          </span>
        </div>
        {(item.state === "sending" || item.state === "waiting") && <Progress max={item.file.size || 1} value={item.sent} aria-label={`Uploading ${item.file.name}`} />}
        {item.state === "exists" && <div className="flex flex-wrap items-center gap-2 text-sm">
          <span>A file named {item.file.name} is already here, so it was not replaced.</span>
          <Button variant="outline" size="sm" onClick={() => onReplace(item)} data-testid="upload-replace">Replace it</Button>
        </div>}
        {item.state === "failed" && item.problem && <ProblemAlert problem={item.problem} testId="upload-problem" />}
      </li>)}
    </ul>
    {finished && <Button variant="ghost" size="sm" className="w-fit" onClick={onClear} data-testid="uploads-clear"><X aria-hidden="true" />Clear this list</Button>}
  </section>;
}

// ---- Dialogs ------------------------------------------------------------------------------

// A name for a new folder or file, or a rename. The rules are the server's;
// a taken name is caught here and by the server, which never replaces one.
function NameForm({ title, label, description, initial, taken, submit, onSubmit, onCancel }: { title: string; label: string; description: string; initial: string; taken: Set<string>; submit: string; onSubmit: (name: string) => Promise<void>; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const [name, setName] = useState(initial);
  const [error, setError] = useState<string>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const check = (value: string) => checkName(value) ?? (value !== initial && taken.has(value) ? "A file or folder with that name is already here. Choose another name." : value === initial && initial ? "Enter a different name." : undefined);
  const send = async (event: FormEvent) => {
    event.preventDefault();
    const wrong = check(name);
    setError(wrong);
    if (wrong) { input.current?.focus(); return; }
    setBusy(true);
    setProblem(undefined);
    try { await onSubmit(name); } catch (failure) { setProblem(problemFrom(failure, "Nothing was changed.")); } finally { setBusy(false); }
  };
  return <form onSubmit={send} noValidate className="flex flex-col gap-4" aria-labelledby={`${id}-title`}>
    <DialogHeader>
      <DialogTitle id={`${id}-title`} className="wrap-anywhere">{title}</DialogTitle>
      <DialogDescription>{description}</DialogDescription>
    </DialogHeader>
    <Field data-invalid={error ? true : undefined}>
      <FieldLabel htmlFor={`${id}-name`}>{label}</FieldLabel>
      <Input ref={input} id={`${id}-name`} name="name" value={name} autoFocus autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false}
        aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : `${id}-hint`}
        onChange={(event) => { setName(event.target.value); if (error && !check(event.target.value)) setError(undefined); }}
        onBlur={() => { if (name !== initial) setError(check(name)); }} data-testid="name-input" />
      {error ? <FieldError id={`${id}-error`}>{error}</FieldError> : <FieldDescription id={`${id}-hint`}>Up to 255 bytes; no slash (/) and no line breaks.</FieldDescription>}
    </Field>
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy}>Cancel</Button>
      <BusyButton type="submit" busy={busy} busyLabel="Saving…" data-testid="name-submit">{submit}</BusyButton>
    </DialogFooter>
  </form>;
}

function DeleteForm({ entry, onDelete, onCancel }: { entry: FileEntry; onDelete: () => Promise<void>; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const what = entry.type === "folder" ? `the folder ${entry.name} and everything in it` : entry.type === "link" ? `the link ${entry.name}` : `${entry.name}`;
  const send = async () => {
    setBusy(true);
    setProblem(undefined);
    try { await onDelete(); } catch (failure) { setProblem(problemFrom(failure, "Nothing was deleted.")); } finally { setBusy(false); }
  };
  return <div className="flex flex-col gap-4">
    <DialogHeader>
      <DialogTitle className="wrap-anywhere">Delete {what}?</DialogTitle>
      <DialogDescription>
        {entry.type === "folder" ? "Every file and folder inside it is deleted too. A link inside is removed as a link; what it points to is kept. " : entry.type === "link" ? "Only the link is removed; what it points to is kept. " : ""}
        This cannot be undone here; a backup can bring it back.
      </DialogDescription>
    </DialogHeader>
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy} autoFocus>Cancel</Button>
      <Button type="button" variant="destructive" onClick={() => void send()} disabled={busy} data-testid="delete-confirm"><Trash2 aria-hidden="true" />{busy ? "Deleting…" : "Delete"}</Button>
    </DialogFooter>
  </div>;
}

// Moves one entry to another folder of the website, with the rename route
// and the same name. The destination is chosen by opening folders, starting
// at the entry's own; a person who knows the path may type it. What the
// panel can know is checked before sending (the destination's listing shows
// a name already there); the server checks it all again and never replaces
// a name.
function MoveForm({ accountId, entry, from, onMoved, onCancel }: { accountId: string; entry: FileEntry; from: string; onMoved: (folder: string) => void; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const [at, setAt] = useState(parentPath(from));
  const [round, setRound] = useState(0);
  const [listing, setListing] = useState<FolderList>();
  const [listProblem, setListProblem] = useState<Problem>();
  const [typed, setTyped] = useState("");
  const [typedError, setTypedError] = useState<string>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const listRef = useRef<HTMLUListElement>(null);
  const moveFocus = useRef(false);

  useEffect(() => {
    const controller = new AbortController();
    setListProblem(undefined);
    listFolder(accountId, at, { signal: controller.signal }).then(
      (next) => setListing(next),
      (error: unknown) => { if (!controller.signal.aborted) { setListing(undefined); setListProblem(problemFrom(error, "This folder could not be opened.")); } });
    return () => controller.abort();
  }, [accountId, at, round, problemFrom]);

  const ready = listing && listing.path === at ? listing : undefined;
  // After opening a folder the button pressed is gone: focus goes to the
  // first folder inside, or to Move here when there is none.
  useEffect(() => {
    if (!ready || !moveFocus.current) return;
    moveFocus.current = false;
    (listRef.current?.querySelector<HTMLButtonElement>("button:not([disabled])") ?? document.getElementById(`${id}-submit`))?.focus();
  }, [ready, id]);
  const taken = useMemo(() => new Set(ready?.entries.map((item) => item.name) ?? []), [ready]);
  const folders = useMemo(() => ready ? sortEntries(ready.entries).filter((item) => item.type === "folder") : [], [ready]);
  const check = ready ? checkMove(from, at, taken, ready.locked) : undefined;
  const go = (next: string) => { moveFocus.current = true; setProblem(undefined); setListing(undefined); setAt(next); };
  const openTyped = (event: FormEvent) => {
    event.preventDefault();
    const next = typedFolder(typed);
    if (next === undefined) { setTypedError("That is not a folder path the server accepts: names joined by /, none of them empty, . or .."); return; }
    setTypedError(undefined);
    go(next);
  };
  const send = async () => {
    if (!ready || check) return;
    setBusy(true);
    setProblem(undefined);
    try {
      await moveEntry(accountId, from, at, { taken, lockedFolder: ready.locked });
      onMoved(at);
    } catch (failure) {
      setProblem(problemFrom(failure, "Nothing was moved."));
      // What the server knew may differ from the listing: read it again.
      setRound((value) => value + 1);
    } finally {
      setBusy(false);
    }
  };
  const trail = pathTrail(at);
  return <div className="flex min-w-0 flex-col gap-4" data-testid="move-form">
    <DialogHeader>
      <DialogTitle className="wrap-anywhere">Move {entry.name}</DialogTitle>
      <DialogDescription>Choose the folder to move it to. Open a folder to go inside it.</DialogDescription>
    </DialogHeader>
    <div className="flex min-w-0 flex-col gap-2">
      <span className="text-sm font-medium text-foreground" id={`${id}-where`}>Destination</span>
      <nav aria-labelledby={`${id}-where`} className="min-w-0">
        <ol className="flex min-w-0 flex-wrap items-center gap-1 text-sm" data-testid="move-trail">
          {trail.map((step, index) => <li key={step.path} className="flex min-w-0 items-center gap-1">
            {index > 0 && <span className="text-muted-foreground" aria-hidden="true">/</span>}
            {index === trail.length - 1
              ? <span className="font-medium wrap-anywhere text-foreground" aria-current="location" translate={index ? "no" : undefined} data-testid="move-current">{step.name}</span>
              : <button type="button" className="rounded-sm text-primary underline-offset-4 wrap-anywhere hover:underline focus-visible:outline-2 focus-visible:outline-ring" translate={index ? "no" : undefined} onClick={() => go(step.path)} data-testid="move-crumb">{step.name}</button>}
          </li>)}
        </ol>
      </nav>
      {listProblem
        ? <ProblemAlert problem={listProblem} testId="move-list-problem">
          {at && <Button variant="outline" size="sm" onClick={() => go("")}><FolderOpen aria-hidden="true" />Go to the home folder</Button>}
        </ProblemAlert>
        : !ready
          ? <div aria-busy="true" className="flex flex-col gap-1.5"><span className="sr-only">Loading the folder</span><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
          : <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-border p-1">
            {at && <Button type="button" variant="ghost" size="sm" className="w-full justify-start" onClick={() => go(parentPath(at))} data-testid="move-up"><ArrowUp aria-hidden="true" />Up one folder</Button>}
            {folders.length === 0
              ? <span className="px-3 py-2 text-sm text-muted-foreground" data-testid="move-no-folders">No folders inside {folderLabel(at)}.</span>
              : <ul ref={listRef} role="list" aria-label={`Folders in ${folderLabel(at)}`} className="flex max-h-56 min-w-0 flex-col overflow-y-auto" data-testid="move-folders">
                {folders.map((item) => {
                  const self = joinPath(at, item.name) === from;
                  return <li key={item.name} className="min-w-0">
                    <Button type="button" variant="ghost" size="sm" className="w-full min-w-0 justify-start" disabled={self} focusableWhenDisabled={false}
                      onClick={() => go(joinPath(at, item.name))} data-testid="move-folder" data-name={item.name}>
                      <Folder className="text-primary" aria-hidden="true" />
                      <span className="min-w-0 truncate" translate="no">{item.name}</span>
                      {self && <span className="shrink-0 text-xs text-muted-foreground">(the one you are moving)</span>}
                      {item.locked && <LockKeyhole className="ms-auto text-muted-foreground" aria-label="Locked" />}
                    </Button>
                  </li>;
                })}
              </ul>}
            {ready.truncated && <span className="px-3 py-1 text-xs text-muted-foreground">This folder holds more than 5000 names; only folders among the first 5000 are listed. Type a path below to reach another.</span>}
          </div>}
    </div>
    <form onSubmit={openTyped} noValidate className="flex min-w-0 flex-col gap-1.5" data-testid="move-typed">
      <Label htmlFor={`${id}-typed`}>Or type a folder path</Label>
      <div className="flex min-w-0 gap-2">
        <Input id={`${id}-typed`} value={typed} placeholder="/public_html/images" dir="ltr" translate="no" autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false}
          className="min-w-0" aria-invalid={typedError ? true : undefined} aria-describedby={typedError ? `${id}-typed-error` : undefined}
          onChange={(event) => { setTyped(event.target.value); setTypedError(undefined); }} data-testid="move-typed-input" />
        <Button type="submit" variant="outline" className="shrink-0" data-testid="move-typed-open">Open</Button>
      </div>
      {typedError && <FieldError id={`${id}-typed-error`}>{typedError}</FieldError>}
    </form>
    <div className="flex min-w-0 flex-col gap-1 rounded-lg bg-muted p-3 text-sm" aria-live="polite" data-testid="move-summary">
      <span className="font-medium wrap-anywhere text-foreground">{moveSummary(entry.name, at)}</span>
      {check
        ? <span className="flex items-start gap-2 wrap-anywhere text-destructive" data-testid="move-check"><CircleAlert className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" /><span>{check.why} {check.next}</span></span>
        : moveEffects(entry, from, at).map((line) => <span key={line} className="wrap-anywhere text-muted-foreground" data-testid="move-effect">{line}</span>)}
    </div>
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy}>Cancel</Button>
      <Button type="button" id={`${id}-submit`} onClick={() => void send()} disabled={busy || !ready || Boolean(check)} focusableWhenDisabled data-testid="move-submit">
        <FolderInput aria-hidden="true" />{busy ? "Moving…" : "Move here"}
      </Button>
    </DialogFooter>
  </div>;
}

// Read, write and run for the owner (the website's user), its group and
// everyone else. Special bits are never set here.
function ModeForm({ entry, onSave, onCancel }: { entry: FileEntry; onSave: (mode: string) => Promise<void>; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const [perms, setPerms] = useState<Permissions>(() => permissionsOf(entry.mode));
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const mode = modeOf(perms);
  const who: { key: keyof Permissions; label: string }[] = [{ key: "owner", label: "The website's user" }, { key: "group", label: "Its group" }, { key: "others", label: "Everyone else (including the web server)" }];
  const bits: { key: keyof Triple; label: string }[] = [{ key: "read", label: "Read" }, { key: "write", label: "Write" }, { key: "execute", label: entry.type === "folder" ? "Open" : "Run" }];
  const send = async (event: FormEvent) => {
    event.preventDefault();
    setBusy(true);
    setProblem(undefined);
    try { await onSave(mode); } catch (failure) { setProblem(problemFrom(failure, "The permissions were not changed.")); } finally { setBusy(false); }
  };
  return <form onSubmit={send} className="flex flex-col gap-4">
    <DialogHeader>
      <DialogTitle className="wrap-anywhere">Permissions of {entry.name}</DialogTitle>
      <DialogDescription>Now {entry.mode} ({modeLabel(entry.mode)}). Files usually have 0644 and folders 0755. {entry.type === "folder" ? "A folder needs Open for the web server to serve what is inside it." : ""}</DialogDescription>
    </DialogHeader>
    <div className="flex flex-col gap-3">
      {who.map((w) => <fieldset key={w.key} className="flex flex-col gap-2">
        <legend className="mb-1 text-sm font-medium">{w.label}</legend>
        <div className="flex flex-wrap gap-4">
          {bits.map((b) => {
            const box = `${id}-${w.key}-${b.key}`;
            return <label key={b.key} htmlFor={box} className="flex min-h-9 items-center gap-2 text-sm text-foreground pointer-coarse:min-h-11">
              <Checkbox id={box} checked={perms[w.key][b.key]} data-testid={`mode-${w.key}-${b.key}`}
                onCheckedChange={(checked) => setPerms((current) => ({ ...current, [w.key]: { ...current[w.key], [b.key]: checked } }))} />
              {b.label}
            </label>;
          })}
        </div>
      </fieldset>)}
    </div>
    <div className="text-sm" data-testid="mode-result">New permissions: <code>{mode}</code> (<code>{modeLabel(mode)}</code>)</div>
    {specialBits(entry.mode) && <div className="text-sm text-muted-foreground">This {entry.type} also has a special bit (setuid, setgid or sticky). Saving here clears it.</div>}
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy}>Cancel</Button>
      <Button type="submit" disabled={busy || mode === `0${entry.mode.slice(1)}` && !specialBits(entry.mode)} data-testid="mode-save">{busy ? "Saving…" : "Save permissions"}</Button>
    </DialogFooter>
  </form>;
}

// ---- SFTP access ----------------------------------------------------------------------------

// The section's address on the page (#sftp-access), which the new website's
// page links to.
const sftpAnchor = "sftp-access";

// Where to connect and the keys that open the website's files over SFTP.
// The account service writes each key behind its own SFTP-only options, so
// a key never gives a shell. A removed key can be put back with Undo.
function SftpAccess({ site }: { site: Website }) {
  const ids = useId();
  const { viewer } = useShell();
  const sftp = useSiteSftp(site);
  const [adding, setAdding] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const addRef = useRef<HTMLButtonElement>(null);
  const undoRef = useRef<HTMLButtonElement>(null);
  const removeRefs = useRef(new Map<string, HTMLButtonElement>());
  const focusLine = useRef<string>(undefined);
  const hash = useLocation({ select: (location) => location.hash });
  const data = sftp.sftp;
  const loaded = Boolean(data);
  // Arriving from a link to this section: bring it into view once drawn.
  useEffect(() => { if (loaded && hash === sftpAnchor) headingRef.current?.focus(); }, [loaded, hash]);
  // After Undo, focus goes to the key that came back, since Undo is gone.
  useEffect(() => {
    if (!focusLine.current) return;
    removeRefs.current.get(focusLine.current)?.focus();
    focusLine.current = undefined;
  }, [data]);

  // The account service refuses changes while the hosting account needs a check.
  const changeable = data?.state === "active" || data?.state === "suspended";
  const status: { tone: StatusTone; label: string } | undefined = !data ? undefined
    : data.state === "suspended" ? { tone: "warning", label: "Off while the website is suspended" }
    : data.state !== "active" ? { tone: "warning", label: "Paused: the hosting account needs a check" }
    : data.keys.length === 0 ? { tone: "neutral", label: "Off: no SSH keys yet" }
    : { tone: "success", label: `On: ${formatNumber(data.keys.length)} SSH ${data.keys.length === 1 ? "key" : "keys"}` };
  // Undo stays offered after the removal, also while it runs and when it
  // failed, so focus stays on it.
  const showUndo = sftp.last === "remove" && sftp.removed !== undefined && (!sftp.busy || sftp.busy === "undo");
  // After a removal the row's button is gone, so focus goes to Undo once it
  // is drawn.
  const focusUndo = useRef(false);
  useEffect(() => {
    if (!showUndo || !focusUndo.current) return;
    undoRef.current?.focus();
    focusUndo.current = false;
  }, [showUndo]);

  const remove = async (index: number) => {
    focusUndo.current = true;
    if (!await sftp.remove(index)) focusUndo.current = false;
  };
  const undo = async () => {
    focusLine.current = sftp.removed?.line;
    if (!await sftp.undo()) focusLine.current = undefined;
  };

  return <section id={sftpAnchor} className={`${panel} @container flex scroll-mt-20 flex-col gap-4 p-4 md:p-6`} aria-labelledby={`${ids}-heading`} data-testid="sftp-access" data-busy={sftp.busy ?? ""}>
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 ref={headingRef} id={`${ids}-heading`} tabIndex={-1} className="scroll-mt-24 outline-none">SFTP access</h2>
        {status && <span data-testid="sftp-status" data-tone={status.tone}><StatusLight tone={status.tone} label={status.label} /></span>}
      </div>
      {changeable && !sftp.full && <Button ref={addRef} variant="outline" onClick={() => { sftp.reset(); setAdding(true); }} data-testid="sftp-open-add"><Plus data-icon="inline-start" aria-hidden="true" />Add SSH key</Button>}
    </div>
    {sftp.problem && <ProblemAlert problem={sftp.problem} onRetry={sftp.retry} testId="sftp-problem" />}
    {!data && sftp.loading && <div aria-busy="true" className="flex flex-col gap-2"><span className="sr-only">Loading SFTP access</span><Skeleton className="h-12 w-full" /><Skeleton className="h-12 w-full" /></div>}
    {data && <>
      <dl className="grid gap-3 @xl:grid-cols-3">
        <CopyFact label="Server" value={data.host} testId="sftp-host" />
        <CopyFact label="Username" value={data.username} testId="sftp-username" />
        <CopyFact label="Website folder" value={data.folder} testId="sftp-folder" />
      </dl>
      {data.keys.length === 0
        ? <Empty className="border border-dashed border-border py-6" data-testid="sftp-empty">
          <EmptyHeader>
            <EmptyMedia variant="icon"><KeyRound aria-hidden="true" /></EmptyMedia>
            <EmptyTitle>No SSH keys yet</EmptyTitle>
            <EmptyDescription>Add your public key to sign in with SFTP.</EmptyDescription>
          </EmptyHeader>
        </Empty>
        : <ul role="list" aria-label="SSH keys" className="flex flex-col divide-y divide-border rounded-lg border border-border" data-testid="sftp-keys">
          {data.keys.map((key, index) => {
            const bits = key.type === "ssh-rsa" ? rsaKeyBits(key.line) : undefined;
            return <li key={key.fingerprint} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 p-3" data-testid="sftp-key" data-fingerprint={key.fingerprint}>
              <div className="flex min-w-0 grow basis-64 flex-col gap-1">
                <span className="flex min-w-0 flex-wrap items-center gap-2">
                  <span className="font-medium wrap-anywhere text-foreground" translate="no" data-testid="sftp-key-comment">{key.comment || <span className="font-normal text-muted-foreground" translate="yes">No comment</span>}</span>
                  <Badge variant="secondary" data-testid="sftp-key-type">{typeName(key.type)}{bits ? <>&nbsp;{formatNumber(bits)}</> : ""}</Badge>
                </span>
                <code className="text-xs wrap-anywhere text-muted-foreground" translate="no" dir="ltr" data-testid="sftp-key-fingerprint">{key.fingerprint}</code>
              </div>
              {changeable && <Button ref={(el) => { if (el) removeRefs.current.set(key.line, el); else removeRefs.current.delete(key.line); }} variant="ghost" size="sm"
                disabled={Boolean(sftp.busy)} focusableWhenDisabled onClick={() => void remove(index)} data-testid="sftp-remove">
                <Trash2 data-icon="inline-start" aria-hidden="true" />Remove<span className="sr-only"> {keyName(key)}</span>
              </Button>}
            </li>;
          })}
        </ul>}
      {sftp.full && <div className="text-sm text-muted-foreground" data-testid="sftp-full">{limitReached}</div>}
      {/* The outcome sits where the change was made, with Undo after a removal. */}
      {!adding && (sftp.notice || showUndo) && <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <Outcome text={sftp.notice} testId="sftp-outcome" />
        {showUndo && <BusyButton ref={undoRef} variant="outline" size="sm" busy={sftp.busy === "undo"} busyLabel="Putting it back…" onClick={() => void undo()} data-testid="sftp-undo"><Undo2 data-icon="inline-start" className="rtl:-scale-x-100" aria-hidden="true" />Undo</BusyButton>}
      </div>}
      <div role="status" className="text-sm text-muted-foreground empty:hidden" data-testid="sftp-busy">{sftp.busy === "remove" ? "Removing the key…" : sftp.busy === "undo" ? "Putting the key back…" : ""}</div>
      {!adding && sftp.failure && <ProblemAlert problem={sftp.failure.problem} testId="sftp-save-problem">
        <Button variant="outline" size="sm" onClick={sftp.reset}>Dismiss</Button>
      </ProblemAlert>}
      <details className="text-sm">
        <summary className="w-fit cursor-pointer text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">How SFTP works</summary>
        <div className="mt-2 flex flex-col gap-1 text-muted-foreground">
          <span>Connect with an SFTP app such as FileZilla, or with <code dir="ltr" translate="no" className="wrap-anywhere">sftp {data.username}@{data.host}</code>, using the private key that matches. It stays on your computer.</span>
          {/* The API reports SSH's standard port; the panel cannot see a port moved on the server. */}
          <span data-testid="sftp-port">SFTP uses the server's SSH port, normally <span className="tabular-nums">{data.port}</span>. {nextStepFor(viewer.restricted, "If SSH was moved to another port on this server, use that one.", `If that port does not answer, ask ${yourHost} which one to use.`)} A key opens the files only, never a shell.</span>
          <span>No key yet? Make one with <code dir="ltr" translate="no">ssh-keygen -t ed25519</code> and add the line from its .pub file.</span>
        </div>
      </details>
    </>}

    {data && <AddKeyDialog open={adding} onOpenChange={setAdding} kept={sftp.lines} busy={sftp.busy === "add"} problem={sftp.failed("add")}
      finalFocus={() => addRef.current ?? headingRef.current ?? true}
      onAdd={async (key) => { if (await sftp.add(key)) setAdding(false); }} />}
    <div aria-live="polite" className="sr-only" data-testid="sftp-announcer">{sftp.announcement}</div>
  </section>;
}

// One value to type into an SFTP app, with a button that copies it.
function CopyFact({ label, value, testId }: { label: string; value: string; testId: string }) {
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

// Paste a public key. A private key pasted by mistake is cleared from the
// field at once and never sent or shown; any other refusal says what is
// wrong in the server's own words, which never quote the key.
const privateCleared = "That was a private key, so the panel cleared it and sent nothing. Keep it secret, and paste its public key instead: the .pub file next to it.";

function AddKeyDialog({ open, onOpenChange, kept, busy, problem, finalFocus, onAdd }: { open: boolean; onOpenChange: (open: boolean) => void; kept: string[]; busy: boolean; problem?: Problem; finalFocus: () => HTMLElement | boolean; onAdd: (key: PublicKey) => void }) {
  const ids = useId();
  const [value, setValue] = useState("");
  const [error, setError] = useState<string>();
  const field = useRef<HTMLTextAreaElement>(null);
  // Each opening starts from an empty field.
  useEffect(() => { if (open) { setValue(""); setError(undefined); } }, [open]);
  const wrong = (text: string) => { const checked = checkPastedKey(text, kept); return checked.private ? privateCleared : checked.problem; };
  const change = (text: string) => {
    if (looksPrivate(text)) { setValue(""); setError(privateCleared); return; }
    setValue(text);
    if (error && !wrong(text)) setError(undefined);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (busy) return;
    const checked = checkPastedKey(value, kept);
    if (checked.private) setValue("");
    if (!checked.key) { setError(checked.private ? privateCleared : checked.problem); field.current?.focus(); return; }
    onAdd(checked.key);
  };
  const described = [`${ids}-hint`, error ? `${ids}-error` : ""].filter(Boolean).join(" ");
  return <Dialog open={open} onOpenChange={(next) => { if (!busy) onOpenChange(next); }}>
    <DialogContent className="sm:max-w-lg" initialFocus={field} finalFocus={finalFocus} data-testid="sftp-add-dialog">
      <form className="contents" onSubmit={submit} noValidate data-testid="sftp-add-form">
        <DialogHeader>
          <DialogTitle>Add SSH key</DialogTitle>
          <DialogDescription>It can sign in with SFTP as soon as it is added.</DialogDescription>
        </DialogHeader>
        <Field data-invalid={error ? true : undefined}>
          <FieldLabel htmlFor={`${ids}-key`}>Public key</FieldLabel>
          <Textarea ref={field} id={`${ids}-key`} name="public-key" rows={4} value={value} disabled={busy} dir="ltr" translate="no"
            autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} placeholder="ssh-ed25519 AAAA… you@laptop"
            className="font-mono text-xs break-all" aria-invalid={error ? true : undefined} aria-describedby={described} data-testid="sftp-key-input"
            onChange={(event) => change(event.target.value)} onBlur={() => { if (value.trim()) setError(wrong(value)); }} />
          <FieldDescription id={`${ids}-hint`}>The one line in your .pub file, such as id_ed25519.pub. Never the private key.</FieldDescription>
          {error && <FieldError id={`${ids}-error`} data-testid="sftp-key-error"><span className="sr-only">Error: </span>{error}</FieldError>}
        </Field>
        {problem && <ProblemAlert problem={problem} testId="sftp-add-problem" />}
        <DialogFooter>
          <DialogClose render={<Button type="button" variant="outline" />} disabled={busy}>Cancel</DialogClose>
          <BusyButton type="submit" busy={busy} busyLabel="Adding…" data-testid="sftp-add-submit"><Plus data-icon="inline-start" aria-hidden="true" />Add key</BusyButton>
        </DialogFooter>
      </form>
    </DialogContent>
  </Dialog>;
}

// ---- The editor ----------------------------------------------------------------------------

// A plain text editor for one file up to 1 MB. A save sends the version it
// opened, so a file changed meanwhile (by the site or another person) is
// never overwritten.
function Editor({ accountId, editing, onChange, onClose }: { accountId: string; editing: Editing; onChange: (next: Editing) => void; onClose: () => void }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [savedAt, setSavedAt] = useState("");
  const [confirmClose, setConfirmClose] = useState(false);
  const area = useRef<HTMLTextAreaElement>(null);
  const dirty = editing.isNew || editing.draft !== editing.saved;
  const name = editing.path.slice(editing.path.lastIndexOf("/") + 1);

  useEffect(() => { area.current?.focus(); }, []);
  // Leaving with unsaved changes asks first: links in the panel, Back and
  // closing the tab.
  useLeaveGuard(dirty, `Leave without saving ${name}? Your changes are lost.`);

  const save = async () => {
    const wrong = checkText(editing.draft);
    if (wrong) { setProblem({ what: "The file was not saved.", why: wrong, next: "", technical: "text outside the files contract; nothing was sent", status: 0 }); return; }
    setBusy(true);
    setProblem(undefined);
    try {
      const saved = await saveText(accountId, editing.path, editing.draft, editing.version);
      onChange({ ...editing, version: saved.version ?? "", saved: editing.draft, isNew: false });
      setSavedAt(`Saved ${name} at ${new Date().toLocaleTimeString()}.`);
    } catch (failure) {
      setProblem(problemFrom(failure, "The file was not saved."));
    } finally {
      setBusy(false);
    }
  };
  const keys = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing) return;
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") { event.preventDefault(); if (!busy) void save(); }
  };

  return <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby={`${id}-title`} data-testid="files-editor">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 id={`${id}-title`} className="wrap-anywhere">{editing.isNew ? `New file ${name}` : `Edit ${name}`}</h2>
        <div className="text-sm text-muted-foreground wrap-anywhere"><code>/{editing.path}</code>{editing.isNew ? " is made when you save." : ""}</div>
      </div>
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={() => dirty ? setConfirmClose(true) : onClose()} data-testid="editor-close"><X aria-hidden="true" />Close</Button>
        <Button onClick={() => void save()} disabled={busy || !dirty} data-testid="editor-save"><Save aria-hidden="true" />{busy ? "Saving…" : "Save"}</Button>
      </div>
    </div>
    {problem && <ProblemAlert problem={problem} testId="editor-problem" />}
    <label htmlFor={`${id}-text`} className="sr-only">Contents of {name}</label>
    <Textarea ref={area} id={`${id}-text`} value={editing.draft} onChange={(event) => onChange({ ...editing, draft: event.target.value })} onKeyDown={keys}
      spellCheck={false} autoCapitalize="none" autoCorrect="off" autoComplete="off" wrap="off" rows={24}
      className="field-sizing-fixed min-h-80 resize-y p-3 font-mono leading-relaxed"
      aria-describedby={`${id}-help`} data-testid="editor-text" />
    <div id={`${id}-help`} className="flex flex-wrap justify-between gap-2 text-sm text-muted-foreground">
      <span>Plain text, up to 1&nbsp;MB. Ctrl+S (or ⌘S) saves.</span>
      <span role="status" data-testid="editor-status">{dirty ? "Unsaved changes" : savedAt || "No changes"}</span>
    </div>
    <Dialog open={confirmClose} onOpenChange={setConfirmClose}>
      <DialogContent className="sm:max-w-md" data-testid="editor-discard-dialog">
        <DialogHeader>
          <DialogTitle>Close without saving?</DialogTitle>
          <DialogDescription>Your changes to {name} are not saved and will be lost.</DialogDescription>
        </DialogHeader>
        <DialogFooter>
          <Button variant="outline" onClick={() => setConfirmClose(false)} autoFocus>Keep editing</Button>
          <Button variant="destructive" onClick={() => { setConfirmClose(false); onClose(); }} data-testid="editor-discard">Discard changes</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  </section>;
}

// ---- The Files menu entry -------------------------------------------------------------------

// Websites → Files: every website, each opening its own Files page.
export function FilesSitePicker() {
  // A customer's login neither makes websites nor reaches the old static sites.
  const { viewer } = useShell();
  const problemFrom = useProblemFrom();
  const canCreate = viewer.can("POST /api/v1/websites/wordpress");
  const canStatic = viewer.can("GET /api/v1/sites");
  const [sites, setSites] = useState<Website[]>();
  const [problem, setProblem] = useState<Problem>();
  const [round, setRound] = useState(0);
  useEffect(() => {
    const controller = new AbortController();
    setProblem(undefined);
    listWebsites({ signal: controller.signal }).then(setSites, (error: unknown) => { if (!controller.signal.aborted) setProblem(problemFrom(error, "Your websites could not be loaded.")); });
    return () => controller.abort();
  }, [round, problemFrom]);
  const usable = (sites ?? []).filter((site) => site.state !== "partly_deleted");
  return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="files-sites">
    {problem && <ProblemAlert problem={problem} testId="files-sites-problem"><Button variant="outline" size="sm" onClick={() => setRound((v) => v + 1)}><RefreshCw aria-hidden="true" />Try again</Button></ProblemAlert>}
    {!sites && !problem && <div aria-busy="true" className="flex flex-col gap-2"><span className="sr-only">Loading your websites</span><Skeleton className="h-14 w-full" /><Skeleton className="h-14 w-full" /></div>}
    {sites && <section className={`${panel} flex flex-col gap-3 p-4 md:p-6`} aria-labelledby="files-sites-heading">
      <h2 id="files-sites-heading">Choose a website</h2>
      {usable.length === 0
        ? <Empty className="border border-border py-8"><EmptyHeader><EmptyMedia variant="icon"><Folder aria-hidden="true" /></EmptyMedia><EmptyTitle>No websites yet</EmptyTitle><EmptyDescription>{canCreate ? "Create a website first; its files then appear here." : `Your login has no websites at the moment. ${onlyYourHostCan("add a website to it")}`}</EmptyDescription></EmptyHeader>{canCreate && <EmptyContent><Link to="/websites/new" className={linkButton("default")} data-testid="files-sites-new">New website</Link></EmptyContent>}</Empty>
        : <ul role="list" className="flex flex-col gap-2">
          {usable.map((site) => <li key={site.account_id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-border p-3" data-testid="files-site">
            <div className="flex min-w-0 flex-col">
              <span className="font-medium wrap-anywhere text-foreground" translate="no">{site.domain}</span>
              <span className="text-sm text-muted-foreground">{site.state === "suspended" ? "Suspended: files are read-only" : site.kind === "php" ? "PHP website" : "WordPress"}</span>
            </div>
            <Link to="/websites/sites/$accountId/files" params={{ accountId: site.account_id }} search={{ path: "public_html" }} className={linkButton("outline", "sm")} data-testid="files-site-open"><FolderOpen aria-hidden="true" />Open files<span className="sr-only"> of {site.domain}</span></Link>
          </li>)}
        </ul>}
      {canStatic && <div className="text-sm text-muted-foreground">Files of the older static sites open from <Link to="/websites/static" className="text-primary underline underline-offset-4 hover:decoration-2">Static sites (old)</Link>.</div>}
    </section>}
  </div>;
}
