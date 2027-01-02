import { createContext, memo, useCallback, useContext, useDeferredValue, useEffect, useId, useMemo, useRef, useState } from "react";
import type { FormEvent, KeyboardEvent, Ref } from "react";
import { Link, useLocation, useNavigate, useRouter } from "@tanstack/react-router";
import { cn } from "cn";
import { ArrowUp, ChevronRight, CircleAlert, Copy, Download, File, FileArchive, FileText, Folder, FolderInput, FolderOpen, FolderPlus, Link2, LockKeyhole, PackageOpen, Pencil, Plus, RefreshCw, Save, Search, Trash2, Undo2, Upload, X } from "lucide-react";
import { ProblemAlert } from "@/components/problem-alert";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Disclosure } from "@/components/disclosure";
import { Breadcrumb, BreadcrumbItem, BreadcrumbLink, BreadcrumbList, BreadcrumbPage, BreadcrumbSeparator } from "@/components/ui/breadcrumb";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Dialog, DialogClose, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldContent, FieldDescription, FieldError, FieldLabel, FieldLegend, FieldSet, FieldTitle } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Skeleton } from "@/components/ui/skeleton";
import { StatusLight } from "@/components/ui/status-light";
import type { StatusTone } from "@/components/ui/status-light";
import { Table, TableBody, TableCaption, TableCell, TableHead, TableHeader, TableRow } from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { actionsFor, checkMove, checkName, checkText, compressFiles, copyFiles, deleteEntry, downloadURL, extractArchive, FilesApiError, folderLabel, joinPath, listFolder, makeFolder, maxTextBytes, modeLabel, modeOf, modeWords, modifiedLabel, inTrash, moveEffects, moveEntry, moveSummary, parentPath, pathTrail, permissionsOf, readText, renameEntry, saveText, setPermissions, siteFolder, sizeLabel, sortEntries, specialBits, typedFolder, typeLabel, uploadFile } from "@/lib/files-api";
import { canExtract, extractButton, extractReplaceLabel, extractRoute, extractRules, extractSummary, extractTo, newFolderName, newFolderTaken } from "@/lib/files-extract";
import type { ExtractChoice } from "@/lib/files-extract";
import { canCopy, checkCopy, copyButton, copyEffects, copyNeedsAttention, copyResultSummary, copySummary, copyTitle } from "@/lib/files-copy";
import { canCompress, compressButton, compressNeedsAttention, compressRules, compressSummary, compressWhat, extractWarning, tickedList, tickedProblem, zipName, zipNameProblem, zipStem, zipTo } from "@/lib/files-compress";
import type { CompressWhat } from "@/lib/files-compress";
import { filterEntries, findActive, findAnnouncement, findCountText, findHint } from "@/lib/files-find";
import { allShownState, checkMoveMany, countWords, moveManyEffects, deleteOutcome, deleteQuestion, fileRights, filesSearch, findFromAddress, haltReason, moreText, moveManySummary, progressLine, pruneSelection, rightsNote, runSummary, runWords, selectable, selectAgain, selectAllLabel, selectedText, selectionAnnouncement, stopsTheRun, toggleAllShown } from "@/lib/files-select";
import type { FileRights, RunKind } from "@/lib/files-select";
import type { CopyResult, FileEntry, Folder as FolderList, Permissions, Triple } from "@/lib/files-api";
import { getWebsite, listWebsites } from "@/lib/websites-api";
import type { Website } from "@/lib/websites-api";
import { formatNumber } from "@/lib/format";
import { useLeaveGuard } from "@/lib/leave-guard";
import { checkPastedKey, limitReached, looksPrivate, rsaKeyBits, typeName } from "@/lib/ssh-keys";
import type { PublicKey } from "@/lib/ssh-keys";
import { hostLabel, nextStepFor, onlyYourHostCan } from "@/lib/your-host";
import { toolsOffFor } from "@/lib/site-page";
import { useShell } from "@/shell/context";
import { useHostName, useProblemFrom } from "@/websites/state";
import type { Problem } from "@/websites/state";
import { keyName, useSiteSftp } from "@/websites/use-site-sftp";
import { CopyFact } from "@/websites/CopyFact";
import { SftpGuide } from "@/websites/SftpGuide";
import { gitAnchor, SiteGit } from "@/websites/SiteGit";
import { usePlanToolsOff } from "@/websites/plan-tools";
import { SettingRow, SettingRows } from "@/components/setting-row";
import { useIsMobile } from "@/hooks/use-mobile";
import { ActionMenu, BusyButton, Outcome } from "./WebsitesPage";
import type { MenuAction } from "./WebsitesPage";
import { SiteTrash } from "@/SiteTrash";
import { RetryButton } from "@/components/retry-button";
import { useRetry } from "@/hooks/use-retry";
import { usePageTitle } from "@/hooks/use-product-name";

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
// part before it truncates. The whole name stays in the text, and reads the
// same way round in a right-to-left panel.
function FileName({ name }: { name: string }) {
  const dot = name.lastIndexOf(".");
  const split = dot > 0 && name.length - dot <= 8;
  return <span dir="ltr" className="flex min-w-0 whitespace-nowrap" title={name}>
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
  | { kind: "mode"; entry: FileEntry }
  | { kind: "extract"; entry: FileEntry }
  // A folder from its menu, or the ticked entries, into a new .zip.
  | { kind: "compress"; entry: FileEntry }
  | { kind: "compress-many"; entries: FileEntry[] }
  // One entry from its menu, or the ticked entries, into another folder.
  | { kind: "copy"; entries: FileEntry[]; ticked: boolean }
  // Several ticked entries: the destination once, the question once, then
  // the run with its progress and report.
  | { kind: "move-many"; entries: FileEntry[] }
  | { kind: "delete-many"; entries: FileEntry[] }
  | { kind: "run" };

// Why nothing here can be changed, when the website is not active.
function ReadOnlyNote({ site }: { site: Website }) {
  const { viewer } = useShell();
  const hostName = useHostName();
  return site.state !== "active" && <Alert variant="info" data-testid="files-read-only">
      <LockKeyhole aria-hidden="true" />
      <AlertTitle>{site.state === "suspended" ? "Suspended: files are read-only" : "Files are read-only for now"}</AlertTitle>
      {/* An admin resumes or checks it; a customer is told who can. */}
      <AlertDescription>{site.state === "suspended"
        ? nextStepFor(viewer.restricted, "Resume the website on its Settings page to change them.", `This website was suspended by ${hostLabel(hostName)}. ${onlyYourHostCan("resume it", hostName)}`)
        : nextStepFor(viewer.restricted, "The hosting account needs a check first. Its Settings page says what to do.", `The hosting account needs a check first. ${onlyYourHostCan("run that check", hostName)}`)}</AlertDescription>
  </Alert>;
}

// One run over several entries: one request each, one after another.
interface RunResult { name: string; ok: boolean; problem?: Problem }
interface Run {
  kind: RunKind;
  // The folder the entries are in, and a move's destination.
  folder: string;
  to?: string;
  names: string[];
  // The entry being sent, from 0.
  index: number;
  results: RunResult[];
  stopping: boolean;
  finished: boolean;
  untried: string[];
  halted?: string;
}

interface Upload { id: number; file: File; sent: number; state: "waiting" | "sending" | "done" | "exists" | "failed"; problem?: Problem }

interface Editing { path: string; version: string; saved: string; draft: string; isNew: boolean }

export function SiteFiles({ accountId, path, trash = false }: { accountId: string; path: string; trash?: boolean }) {
  const navigate = useNavigate();
  const { viewer } = useShell();
  const hostName = useHostName();
  const problemFrom = useProblemFrom();
  const [site, setSite] = useState<Website>();
  const [folder, setFolder] = useState<FolderList>();
  // What could not be opened, and why: another folder starts without it.
  const [failed, setFailed] = useState<{ accountId: string; path: string; problem: Problem }>();
  const problem = failed?.accountId === accountId && failed.path === path ? failed.problem : undefined;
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
  // Find in this folder: kept in the address beside the folder (?find=), so
  // a reload or a shared link shows the same filtered folder. Opening
  // another folder empties it, as its address has none.
  const router = useRouter();
  const addressFind = findFromAddress(useLocation({ select: (location) => location.search as Record<string, unknown> }));
  const addressFindRef = useRef(addressFind);
  addressFindRef.current = addressFind;
  const [query, setQuery] = useState(addressFind);
  // The folder what is typed belongs to: written to the address only there.
  const queryFor = useRef<string>(undefined);
  const [findSpoken, setFindSpoken] = useState("");
  const findRef = useRef<HTMLInputElement>(null);
  const typedOnce = useRef(false);
  // The ticked entries, by name. Only what the list shows is kept.
  const [selected, setSelected] = useState<ReadonlySet<string>>(() => new Set());
  const [selectSpoken, setSelectSpoken] = useState("");
  const selectAllRef = useRef<HTMLElement>(null);
  // On a phone a row's Edit and Download, and New file and Refresh, are in
  // "…" menus.
  const phone = useIsMobile();
  const [run, setRun] = useState<Run>();
  // The last run's summary when it left entries behind: the status line
  // then shows it with a warning mark, not the mark for done.
  const [leftBehind, setLeftBehind] = useState("");
  const stopRun = useRef(false);
  const focusAfterRun = useRef(false);
  // The last move, for the status line's link to where it went. After a
  // move the row is gone, so focus goes to that link.
  const [moved, setMoved] = useState<{ message: string; folder: string }>();
  const movedLink = useRef<HTMLAnchorElement>(null);
  const focusMoved = useRef(false);
  // Each action is offered only when the viewer may call its route. Rename
  // and Move are one route; a viewer who may not call it is offered neither.
  const rights = useMemo(() => fileRights(viewer.can), [viewer.can]);
  const mayGit = !usePlanToolsOff().includes("git");
  const mayExtract = viewer.can(extractRoute);
  const limits = rightsNote(rights, hostName);
  // An extract can take minutes; its dialog stays open until it answers.
  const [extracting, setExtracting] = useState(false);
  // So can a compress.
  const mayCompress = rights.compress;
  const [compressing, setCompressing] = useState(false);
  // And a copy.
  const mayCopy = rights.copy;
  const [copying, setCopying] = useState(false);

  const say = useCallback((message: string) => { setNotice(message); setSpoken(""); window.setTimeout(() => setSpoken(message), 150); }, []);
  const reload = useCallback(() => setRound((value) => value + 1), []);
  useEffect(() => { typedOnce.current = false; queryFor.current = undefined; setQuery(addressFindRef.current); setFindSpoken(""); setMoved(undefined); setSelected(new Set()); }, [path]);
  // What is typed goes into the address once typing pauses, replacing the
  // entry in the history, so Back still goes to the folder before.
  useEffect(() => {
    if (queryFor.current !== path) return;
    const wanted = filesSearch(path, query).find ?? "";
    if (wanted === addressFindRef.current) return;
    const timer = window.setTimeout(() => {
      // Not when another folder or page opened meanwhile.
      const now = router.state.location;
      const filesPage = `/websites/sites/${accountId}/files`;
      if (now.pathname.replace(/\/+$/, "") !== filesPage || String((now.search as { path?: unknown }).path ?? "") !== path) return;
      void navigate({ to: "/websites/sites/$accountId/files", params: { accountId }, search: filesSearch(path, query) as { path?: string }, hash: true, replace: true });
    }, wanted ? 300 : 0);
    return () => window.clearTimeout(timer);
  }, [query, path, accountId, navigate, router]);
  const goTo = useCallback((next: string) => {
    setNotice("");
    setActionProblem(undefined);
    void navigate({ to: "/websites/sites/$accountId/files", params: { accountId }, search: next ? { path: next } : {} });
  }, [accountId, navigate]);

  useEffect(() => {
    const controller = new AbortController();
    setLoading(true);
    (async () => {
      try {
        const [nextSite, nextFolder] = await Promise.all([site?.account_id === accountId ? Promise.resolve(site) : getWebsite(accountId, { signal: controller.signal }), listFolder(accountId, path, { signal: controller.signal })]);
        setSite(nextSite);
        setFolder(nextFolder);
        setFailed(undefined);
      } catch (error) {
        if (!controller.signal.aborted) setFailed({ accountId, path, problem: problemFrom(error, "The folder could not be opened.") });
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    })();
    return () => controller.abort();
    // The site is read once per page; the folder on every visit and reload.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [accountId, path, round]);

  // Arriving from the website's menu: start at the heading, as Domains,
  // Databases and Backups do, so focus is not left on the page's body. A
  // link to SFTP access or to Git starts there instead.
  const domain = site?.domain;
  const hash = useLocation({ select: (location) => location.hash });
  // Read on arrival only; following the link later is the section's concern.
  const arrivedAtSection = useRef(hash === sftpAnchor || hash === gitAnchor);
  usePageTitle("Files", domain);

  // A folder the platform keeps (OpenLiteSpeed's .lsns) is read-only here.
  const locked = folder && folder.path === path ? folder.locked : undefined;
  const writable = site?.state === "active" && !locked;
  const current = folder && folder.path === path ? folder : undefined;
  // In the home folder the website's own folder comes first: it is the one
  // most people came for.
  const entries = useMemo(() => {
    const sorted = current ? sortEntries(current.entries) : [];
    return path ? sorted : [...sorted].sort((a, b) => Number(b.name === siteFolder) - Number(a.name === siteFolder));
  }, [current, path]);
  const names = new Set(entries.map((entry) => entry.name));
  const shown = useMemo(() => filterEntries(entries, query), [entries, query]);
  const finding = findActive(query);
  const partial = Boolean(current && (current.truncated || current.skipped > 0));

  // Several at once. The entries that can be ticked among those shown; the
  // selection holds only names the list shows now, so an entry moved,
  // deleted or hidden by the search is never acted on.
  const selectableShown = useMemo(() => shown.filter((entry) => {
    const actions = actionsFor(entry, joinPath(path, entry.name), writable);
    return selectable(actions, rights, entry.type);
  }).map((entry) => entry.name), [shown, path, writable, rights]);
  const selectableSet = useMemo(() => new Set(selectableShown), [selectableShown]);
  useEffect(() => { setSelected((now) => pruneSelection(now, selectableShown)); }, [selectableShown]);
  const chosen = useMemo(() => selected.size ? shown.filter((entry) => selected.has(entry.name)) : [], [shown, selected]);
  // The rows follow the selection without holding up the bar: ticking or
  // clearing thousands updates the count at once, and the rows' boxes as
  // React gets to them, interruptibly.
  const rowsSelected = useDeferredValue(selected);
  const sayCount = useCallback((n: number) => { setSelectSpoken(""); window.setTimeout(() => setSelectSpoken(selectionAnnouncement(n, formatNumber)), 100); }, []);
  // The selection as last set. A tick works out the next one from it, so
  // the count is said once for each change.
  const selectedNow = useRef(selected);
  selectedNow.current = selected;
  const toggle = useCallback((name: string, on: boolean) => {
    const next = new Set(selectedNow.current);
    if (on) next.add(name); else next.delete(name);
    selectedNow.current = next;
    setSelected(next);
    sayCount(next.size);
  }, [sayCount]);
  const toggleAll = () => { const next = toggleAllShown(selectableShown, selected); setSelected(next); sayCount(next.size); };
  const clearSelection = () => { setSelected(new Set()); sayCount(0); selectAllRef.current?.focus(); };

  // The count is spoken once typing has paused, not on every key.
  const shownCount = shown.length;
  const totalCount = entries.length;
  useEffect(() => {
    if (!typedOnce.current) return;
    const timer = window.setTimeout(() => setFindSpoken(findAnnouncement(query, shownCount, totalCount, formatNumber)), 700);
    return () => window.clearTimeout(timer);
  }, [query, shownCount, totalCount]);
  const find = (next: string) => { typedOnce.current = true; queryFor.current = path; setQuery(next); };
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
  // After a copy the page stays where it is; the line links to where the
  // copies went, unless something was left out and the line warns.
  const copiedTo = (message: string, to: string, attention: boolean, ticked: boolean) => {
    if (ticked) { focusAfterRun.current = true; setSelected(new Set()); }
    if (attention) { setLeftBehind(message); finished(message); return; }
    focusMoved.current = !ticked;
    setDialogOpen(false);
    say(message);
    setMoved({ message, folder: to });
    reload();
  };

  // One request per entry, one after another, with the routes that exist
  // (a move is the rename route; the server never replaces a name). Stop
  // takes effect between entries. A refusal of one entry is reported and the
  // rest are tried; a lost connection or an ended sign-in stops the rest.
  const startRun = async (kind: RunKind, items: FileEntry[], to?: string) => {
    const folderNow = path;
    const names = items.map((item) => item.name);
    stopRun.current = false;
    setSelected(new Set());
    setNotice("");
    setMoved(undefined);
    setRun({ kind, folder: folderNow, to, names, index: 0, results: [], stopping: false, finished: false, untried: [] });
    setDialog({ kind: "run" });
    setDialogOpen(true);
    const results: RunResult[] = [];
    let halted: string | undefined;
    let untried: string[] = [];
    for (let index = 0; index < names.length; index += 1) {
      if (stopRun.current || halted) { untried = names.slice(index); break; }
      setRun((now) => now && { ...now, index });
      const name = names[index];
      try {
        if (kind === "move") await moveEntry(accountId, joinPath(folderNow, name), to ?? "");
        else await deleteEntry(accountId, joinPath(folderNow, name), { trash: kind === "trash" });
        results.push({ name, ok: true });
      } catch (error) {
        const failed = problemFrom(error, kind === "delete" ? "Nothing was deleted." : kind === "trash" ? "Nothing was moved to the trash." : "Nothing was moved.");
        results.push({ name, ok: false, problem: failed });
        if (stopsTheRun(failed)) halted = haltReason(failed);
      }
      setRun((now) => now && { ...now, results: [...results] });
    }
    const done = results.filter((r) => r.ok).length;
    const summary = runSummary({ kind, total: names.length, done, failed: results.length - done, notTried: untried.length, stopped: stopRun.current && !halted, halted, to }, formatNumber);
    setRun((now) => now && { ...now, results: [...results], untried, halted, finished: true, stopping: false });
    setLeftBehind(done === names.length ? "" : summary);
    say(summary);
    reload();
  };
  // Leaving the page stops a run after the entry being sent.
  useEffect(() => () => { stopRun.current = true; }, []);
  const running = Boolean(run && !run.finished);
  const closeRun = (again?: string[]) => {
    focusAfterRun.current = true;
    if (again?.length) { setSelected(new Set(again)); sayCount(again.length); }
    setDialogOpen(false);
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

  // Stable for the table's rows, which draw again only when their own entry
  // or tick changes.
  const latest = useRef({ openEditor, open });
  latest.current = { openEditor, open };
  const onEdit = useCallback((entry: FileEntry) => void latest.current.openEditor(entry), []);
  const onDialog = useCallback((next: Dialogs) => latest.current.open(next), []);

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

  if (!site) return <div className="flex w-full flex-col gap-4" data-testid="site-files">
    {problem
      ? <ProblemAlert problem={problem} testId="files-problem">{problem.status !== 404 && <RetryButton onRetry={reload} retrying={loading} />}</ProblemAlert>
      : <div className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-busy="true" data-testid="files-loading"><span className="sr-only">Loading the files</span><Skeleton className="h-8 w-1/2" /><Skeleton className="h-64 w-full" /></div>}
  </div>;

  if (editing) return <div className="flex w-full flex-col gap-4" data-testid="site-files" data-account-id={site.account_id}>
    <Editor accountId={accountId} editing={editing} onChange={setEditing} readOnly={!editing.isNew && (!writable || !rights.save)}
      onClose={() => { const where = parentPath(editing.path); setEditing(undefined); if (where !== path) goTo(where); else reload(); }} />
    <div aria-live="polite" className="sr-only" data-testid="files-announcer">{spoken}</div>
  </div>;

  const toggleTrash = (on: boolean) => { setNotice(""); setActionProblem(undefined); void navigate({ to: "/websites/sites/$accountId/files", params: { accountId }, search: { ...(path ? { path } : {}), ...(on ? { view: "trash" as const } : {}) } }); };
  const trail = pathTrail(path);
  if (trash) return <div className="flex w-full flex-col gap-4" data-testid="site-files" data-account-id={site.account_id}>
    <ReadOnlyNote site={site} />
    <SiteTrash accountId={accountId} writable={site.state === "active"} rights={rights} onBack={() => toggleTrash(false)} />
  </div>;
  return <div className="flex w-full flex-col gap-4" data-testid="site-files" data-account-id={site.account_id}>
    <ReadOnlyNote site={site} />

    {actionProblem && <ProblemAlert problem={actionProblem} testId="files-action-problem">
      <Button variant="outline" size="sm" onClick={() => setActionProblem(undefined)}>Dismiss</Button>
    </ProblemAlert>}

    <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby="files-folder-heading">
      <div className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-3">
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
          <h2 id="files-folder-heading" ref={headingRef} tabIndex={-1} className="sr-only" translate="no">{path ? `/${path}` : "Home folder"}</h2>
          <div className="flex flex-wrap items-center gap-2">
            {writable && <>
              {rights.upload && <>
                <Button size="sm" onClick={() => uploadInput.current?.click()} data-testid="files-upload"><Upload aria-hidden="true" />Upload files<span className="sr-only">, up to 64&nbsp;MB each</span></Button>
                <input ref={uploadInput} type="file" multiple className="sr-only" tabIndex={-1} aria-hidden="true" data-testid="files-upload-input"
                  onChange={(event) => { const picked = Array.from(event.currentTarget.files ?? []); event.currentTarget.value = ""; if (picked.length) void startUploads(picked); }} />
              </>}
              {rights.newFolder && <Button variant="outline" size="sm" onClick={() => open({ kind: "new-folder" })} data-testid="files-new-folder"><FolderPlus aria-hidden="true" />New folder</Button>}
              {!phone && rights.save && <Button variant="outline" size="sm" onClick={() => open({ kind: "new-file" })} data-testid="files-new-file"><FileText aria-hidden="true" />New file</Button>}
            </>}
            {!phone && rights.trash && <Button variant="outline" size="sm" onClick={() => toggleTrash(true)} data-testid="files-trash-open"><Trash2 aria-hidden="true" />Trash</Button>}
            {phone
              ? <ActionMenu label="More for this folder" testId="files-more" actions={[
                ...(writable && rights.save ? [{ label: "New file", onClick: () => open({ kind: "new-file" }), testId: "files-new-file" }] : []),
                ...(rights.trash ? [{ label: "Trash", onClick: () => toggleTrash(true), testId: "files-trash-open" }] : []),
                { label: "Refresh", onClick: reload, disabled: loading, testId: "files-refresh" },
              ]} />
              : <Button variant="ghost" size="icon-sm" onClick={reload} disabled={loading} data-testid="files-refresh"><RefreshCw aria-hidden="true" /><span className="sr-only">Refresh</span></Button>}
          </div>
        </div>
        {(entries.length > 0 || !current) && folder && !problem && <FindField inputRef={findRef} query={query} onChange={find} onClear={clearFind} hint={findHint(folderLabel(path), partial)} finding={finding} none={finding && shown.length === 0}
          count={finding ? findCountText(shown.length, entries.length, formatNumber) : `${formatNumber(entries.length)} ${entries.length === 1 ? "entry" : "entries"}`} />}
        {moved && moved.message === notice
          ? <div className="flex flex-wrap items-center gap-x-3 gap-y-1" data-testid="files-moved">
            <Outcome text={notice} testId="files-notice" />
            <Link ref={movedLink} to="/websites/sites/$accountId/files" params={{ accountId }} search={moved.folder ? { path: moved.folder } : {}}
              className="text-sm text-primary underline underline-offset-4 wrap-anywhere hover:decoration-2" translate="no" data-testid="files-moved-open">
              <span translate="yes">Open </span>{folderLabel(moved.folder)}
            </Link>
          </div>
          : notice && notice === leftBehind
            ? <div className="flex items-start gap-2 text-sm text-foreground" data-testid="files-notice" data-tone="attention"><CircleAlert className="size-4 shrink-0 translate-y-0.5 text-warning" aria-hidden="true" />{notice}</div>
            : <Outcome text={notice} testId="files-notice" />}
        {limits && <div className="flex items-start gap-2 text-sm text-foreground" data-testid="files-login-limits">
          <LockKeyhole className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" aria-hidden="true" />
          <span>{limits}</span>
        </div>}
        {locked && <div className="flex items-start gap-2 text-sm text-foreground" data-testid="files-folder-locked">
          <LockKeyhole className="size-4 shrink-0 translate-y-0.5 text-muted-foreground" aria-hidden="true" />
          <span>Locked: {locked} You can look inside, but not add, change or remove anything here.</span>
        </div>}
      </div>

      {uploads.length > 0 && <UploadList uploads={uploads} onReplace={(item) => void sendUpload(item, true).then(reload)} onClear={() => setUploads((current) => current.filter((u) => u.state === "sending" || u.state === "waiting"))} />}

      {problem
        ? <ProblemAlert problem={problem} testId="files-problem">
          <RetryButton onRetry={reload} retrying={loading} />
          {path && <Button variant="outline" size="sm" onClick={() => goTo("")}><FolderOpen aria-hidden="true" />Go to the home folder</Button>}
        </ProblemAlert>
        : loading && !folder ? <div aria-busy="true" className="flex flex-col gap-2"><span className="sr-only">Loading the folder</span><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
        : entries.length === 0 && current
          ? <Empty data-testid="files-empty">
            <EmptyHeader><EmptyTitle>This folder is empty</EmptyTitle></EmptyHeader>
          </Empty>
          : finding && shown.length === 0
            ? <Empty data-testid="files-find-empty">
              <EmptyHeader>
                <EmptyTitle className="wrap-anywhere">Nothing in this folder matches <span translate="no">{query.trim()}</span></EmptyTitle>
                <EmptyDescription>Only the names here are searched, not what is inside the folders.</EmptyDescription>
              </EmptyHeader>
              <EmptyContent><Button variant="outline" size="sm" onClick={clearFind} data-testid="files-find-clear-empty"><X aria-hidden="true" />Clear the search</Button></EmptyContent>
            </Empty>
            : <>
              {chosen.length > 0 && <SelectionBar count={chosen.length}
                mayMove={rights.rename} mayCopy={writable && mayCopy} mayDelete={rights.remove} mayCompress={writable && mayCompress} onClear={clearSelection}
                onMove={() => open({ kind: "move-many", entries: chosen })} onCopy={() => open({ kind: "copy", entries: chosen, ticked: true })} onDelete={() => open({ kind: "delete-many", entries: chosen })} onCompress={() => open({ kind: "compress-many", entries: chosen })} />}
              <FileTable key={path} entries={shown} path={path} writable={writable} rights={rights} mayExtract={mayExtract} mayCompress={mayCompress} mayCopy={mayCopy} accountId={accountId} busy={loading} phone={phone}
                selected={rowsSelected} selectable={selectableSet} onToggle={toggle} onEdit={onEdit} onDialog={onDialog}
                all={{ boxRef: selectAllRef, state: allShownState(selectableShown.length, chosen.length), label: selectAllLabel(selectableShown.length, finding, formatNumber), onToggle: toggleAll }} />
            </>}
      {current && (current.skipped > 0 || current.truncated) && <div className="text-sm text-muted-foreground" data-testid="files-hidden-note">
        {current.truncated && <div>This folder holds more than 5000 names; the first 5000 are shown. Use SFTP to work with the rest.</div>}
        {current.skipped > 0 && <div>{current.skipped === 1 ? "1 name is" : `${current.skipped} names are`} not shown because the file manager cannot use {current.skipped === 1 ? "it" : "them"} (not text, a control character, or longer than 255 bytes). Use SFTP for {current.skipped === 1 ? "it" : "them"}.</div>}
        {finding && <div data-testid="files-find-partial">Find searches only the names shown here, not the ones left out.</div>}
      </div>}
    </section>

    {/* The other ways to get files in: a row each until asked for. */}
    <SettingRows label="Other ways to add files">
      <SftpAccess site={site} />
      {mayGit && <SiteGit site={site} onDeployed={reload} />}
    </SettingRows>

    <Dialog open={dialogOpen} onOpenChange={(next) => { if (!next && !running && !extracting && !compressing && !copying) { if (dialog?.kind === "run") focusAfterRun.current = true; setDialogOpen(false); } }}>
      <DialogContent className="sm:max-w-md" data-testid="files-dialog"
        finalFocus={() => {
          // After a run the bar's buttons may be gone: its first box, else the search.
          if (focusAfterRun.current) { focusAfterRun.current = false; return selectAllRef.current ?? findRef.current ?? headingRef.current ?? true; }
          if (!focusMoved.current) return true; focusMoved.current = false; return movedLink.current ?? findRef.current ?? headingRef.current ?? true;
        }}>
        {dialog && (dialog.kind === "new-folder" || dialog.kind === "new-file"
          ? <NameForm key={`${dialog.kind}-${round}`} title={dialog.kind === "new-folder" ? "New folder" : "New file"} label={dialog.kind === "new-folder" ? "Folder name" : "File name"}
            description={`It is made in ${path ? `/${path}` : "the home folder"}.`} initial="" taken={names} submit={dialog.kind === "new-folder" ? "Make folder" : "Open in the editor"}
            onCancel={() => setDialogOpen(false)}
            onSubmit={async (name) => {
              if (dialog.kind === "new-file") { setDialogOpen(false); setEditing({ path: joinPath(path, name), version: "", saved: "", draft: "", isNew: true }); return; }
              await makeFolder(accountId, joinPath(path, name));
              finished(`Made the folder ${name}.`);
            }} />
          : dialog.kind === "run"
            ? run && <RunView run={run} onStop={() => { stopRun.current = true; setRun((now) => now && { ...now, stopping: true }); }} onClose={closeRun} />
          : dialog.kind === "move-many"
            ? <MoveForm key="move-many" accountId={accountId} entries={dialog.entries} folder={path} onCancel={() => setDialogOpen(false)}
              onMoved={() => undefined} onStart={(to) => void startRun("move", dialog.entries, to)}
              onLeaveOut={(names) => {
                const left = dialog.entries.filter((entry) => !names.includes(entry.name));
                setSelected((now) => { const next = new Set(now); for (const name of names) next.delete(name); return next; });
                sayCount(left.length);
                if (left.length) setDialog({ kind: "move-many", entries: left }); else setDialogOpen(false);
              }} />
          : dialog.kind === "copy"
            ? <MoveForm key={dialog.ticked ? "copy-many" : `copy-${dialog.entries[0]?.name}`} job="copy" accountId={accountId} entries={dialog.entries} folder={path} onCancel={() => setDialogOpen(false)}
              onBusy={setCopying} onMoved={() => undefined}
              onCopied={(result) => copiedTo(copyResultSummary(result, formatNumber), result.to, copyNeedsAttention(result), dialog.ticked)}
              onLeaveOut={(names) => {
                const left = dialog.entries.filter((entry) => !names.includes(entry.name));
                if (dialog.ticked) { setSelected((now) => { const next = new Set(now); for (const name of names) next.delete(name); return next; }); sayCount(left.length); }
                if (left.length) setDialog({ ...dialog, entries: left }); else setDialogOpen(false);
              }} />
          : dialog.kind === "delete-many"
            ? <DeleteManyForm entries={dialog.entries} trashable={!inTrash(path)} onCancel={() => setDialogOpen(false)} onDelete={(toTrash) => void startRun(toTrash ? "trash" : "delete", dialog.entries)} />
          : dialog.kind === "extract"
            ? <ExtractForm key={`extract-${dialog.entry.name}`} accountId={accountId} entry={dialog.entry} folder={path} taken={names} onBusy={setExtracting}
              onCancel={() => setDialogOpen(false)} onDone={(message, partial) => { setLeftBehind(partial ? message : ""); finished(message); }} />
          : dialog.kind === "compress" || dialog.kind === "compress-many"
            ? <CompressForm key={dialog.kind === "compress" ? `compress-${dialog.entry.name}` : "compress-many"} accountId={accountId}
              what={dialog.kind === "compress" ? { folder: path, entry: dialog.entry } : { folder: path, entries: dialog.entries }} taken={names} onBusy={setCompressing}
              onCancel={() => setDialogOpen(false)} onDone={(message, attention) => {
                setLeftBehind(attention ? message : "");
                if (dialog.kind === "compress-many") {
                  focusAfterRun.current = true;
                  setSelected(new Set());
                }
                finished(message);
              }} />
          : dialog.kind === "rename"
            ? <NameForm key={`rename-${dialog.entry.name}`} title={`Rename ${dialog.entry.name}`} label="New name" description={dialog.entry.type === "link" ? "The link itself is renamed; what it points to is not." : "Links to it by its old name, in pages or code, stop working."}
              initial={dialog.entry.name} taken={names} submit="Rename" onCancel={() => setDialogOpen(false)}
              onSubmit={async (name) => { await renameEntry(accountId, joinPath(path, dialog.entry.name), joinPath(path, name)); finished(`Renamed ${dialog.entry.name} to ${name}.`); }} />
            : dialog.kind === "move"
              ? <MoveForm key={`move-${dialog.entry.name}`} accountId={accountId} entries={[dialog.entry]} folder={path}
                onCancel={() => setDialogOpen(false)} onMoved={(to) => movedTo(dialog.entry.name, to)} />
            : dialog.kind === "delete"
              ? <DeleteForm entry={dialog.entry} trashable={!inTrash(path)} onCancel={() => setDialogOpen(false)}
                onDelete={async (toTrash) => { await deleteEntry(accountId, joinPath(path, dialog.entry.name), { trash: toTrash }); finished(toTrash ? `Moved ${dialog.entry.name} to the trash.` : `Deleted ${dialog.entry.name} for good.`); }} />
              : <ModeForm key={`mode-${dialog.entry.name}`} entry={dialog.entry} onCancel={() => setDialogOpen(false)}
                onSave={async (mode) => { await setPermissions(accountId, joinPath(path, dialog.entry.name), mode); finished(`Changed the permissions of ${dialog.entry.name} to ${mode} (${modeLabel(mode)}).`); }} />)}
      </DialogContent>
    </Dialog>
    <div aria-live="polite" className="sr-only" data-testid="files-announcer">{spoken}</div>
    <div aria-live="polite" className="sr-only" data-testid="files-find-announcer">{findSpoken}</div>
    <div aria-live="polite" className="sr-only" data-testid="files-select-announcer">{selectSpoken}</div>
  </div>;
}

// ---- Find in this folder --------------------------------------------------------------

// Filters the names listed, as typed. Escape clears it. The label and the
// longer words are for screen readers; the placeholder says the same.
function FindField({ inputRef, query, onChange, onClear, hint, count, finding, none }: { inputRef: Ref<HTMLInputElement>; query: string; onChange: (next: string) => void; onClear: () => void; hint: string; count: string; finding: boolean; none: boolean }) {
  const id = useId();
  return <div role="search" className="flex flex-wrap items-center gap-x-3 gap-y-2" data-testid="files-find">
    <label htmlFor={`${id}-find`} className="sr-only">Find in this folder</label>
    <div className="relative min-w-0 grow basis-56">
      <Search className="pointer-events-none absolute start-3 top-1/2 size-4 -translate-y-1/2 text-muted-foreground" aria-hidden="true" />
      <Input ref={inputRef} id={`${id}-find`} type="search" value={query} placeholder="Find a name, or *.php" title={hint} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false}
        className="ps-8 [&::-webkit-search-cancel-button]:hidden" aria-describedby={`${id}-hint ${id}-count`} enterKeyHint="search"
        onChange={(event) => onChange(event.target.value)} onKeyDown={(event) => { if (event.key === "Escape" && query) { event.preventDefault(); onClear(); } }} data-testid="files-find-input" />
    </div>
    <span id={`${id}-count`} className={finding ? "text-sm text-muted-foreground tabular-nums" : "sr-only"} data-testid="files-find-count">{count}</span>
    {/* With no match the list's own place offers the way back. */}
    {query && !none && <Button variant="ghost" size="sm" onClick={onClear} data-testid="files-find-clear"><X aria-hidden="true" />Clear<span className="sr-only"> the search</span></Button>}
    <span id={`${id}-hint`} className="sr-only" data-testid="files-find-hint">{hint}</span>
  </div>;
}

// ---- The folder's table ---------------------------------------------------------------

// A folder can hold 5000 names: the first rowsAtOnce draw at once, so the
// page answers at once, and the rest come with Show all.
const rowsAtOnce = 500;

interface SelectAll { boxRef: Ref<HTMLElement>; state: boolean | "some"; label: string; onToggle: () => void }

function FileTable({ entries: all, all: every, phone, path, writable, rights, mayExtract, mayCompress, mayCopy, accountId, busy, selected, selectable: canTick, onToggle, onEdit, onDialog }: { all: SelectAll; phone: boolean; entries: FileEntry[]; path: string; writable: boolean; rights: FileRights; mayExtract: boolean; mayCompress: boolean; mayCopy: boolean; accountId: string; busy: boolean; selected: ReadonlySet<string>; selectable: ReadonlySet<string>; onToggle: (name: string, on: boolean) => void; onEdit: (entry: FileEntry) => void; onDialog: (dialog: Dialogs) => void }) {
  const caption = useId();
  const [showAll, setShowAll] = useState(false);
  const entries = showAll ? all : all.slice(0, rowsAtOnce);
  // A tick box column when any entry here can be ticked.
  const ticking = canTick.size > 0;
  // The wrapper scrolls on its own and is a container, so the table adapts
  // to its own width. Keyboard users reach it with Tab to scroll it.
  return <div role="region" aria-labelledby={caption} tabIndex={0} aria-busy={busy} className="@container rounded-lg border border-border" data-testid="files-table">
    {/* Narrower than @xl, each row stacks: the name with its details, then
        its actions. The header row is then hidden, as its columns are. */}
    <Table className="table-fixed @max-xl:block">
      <TableCaption id={caption} className="sr-only">Files and folders in {path ? `/${path}` : "the home folder"}</TableCaption>
      {/* Stacked, the header keeps only the box that ticks them all. */}
      <TableHeader className={cn("@max-xl:block", !ticking && "@max-xl:hidden")}>
        <TableRow className="@max-xl:block">
          <TableHead scope="col" className="ps-3 text-start @max-xl:flex @max-xl:items-center">
            {ticking
              ? <label className="flex min-w-0 items-center gap-2 pointer-coarse:min-h-11" data-testid="files-select-all-row">
                <Checkbox ref={every.boxRef} checked={every.state === true} indeterminate={every.state === "some"} onCheckedChange={every.onToggle} aria-label={every.label} data-testid="files-select-all" />
                <span className="@xl:sr-only" aria-hidden="true">{every.label}</span>
                <span className="@max-xl:hidden">Name</span>
              </label>
              : "Name"}
          </TableHead>
          <TableHead scope="col" className="hidden w-24 text-end @xl:table-cell">Size</TableHead>
          <TableHead scope="col" className="hidden w-32 text-start @3xl:table-cell">Permissions</TableHead>
          <TableHead scope="col" className="hidden w-48 text-start @2xl:table-cell">Modified</TableHead>
          <TableHead scope="col" className="w-32 pe-3 text-end @max-xl:hidden"><span className="sr-only">Actions</span></TableHead>
        </TableRow>
      </TableHeader>
      <TableBody className="@max-xl:block">
        <TickedContext.Provider value={selected}>
          {entries.map((entry) => <FileRow key={entry.name} entry={entry} path={path} writable={writable} rights={rights} mayExtract={mayExtract} mayCompress={mayCompress} mayCopy={mayCopy} accountId={accountId}
            phone={phone} ticking={ticking} tickable={canTick.has(entry.name)} onToggle={onToggle} onEdit={onEdit} onDialog={onDialog} />)}
        </TickedContext.Provider>
      </TableBody>
    </Table>
    {all.length > entries.length && <div className="flex flex-wrap items-center gap-3 border-t border-border p-3 text-sm text-muted-foreground" data-testid="files-show-all">
      <span className="tabular-nums">Showing {formatNumber(entries.length)} of {formatNumber(all.length)}</span>
      <Button variant="outline" size="sm" onClick={() => setShowAll(true)}>Show all</Button>
    </div>}
  </div>;
}

// The ticked names, for the rows' tick boxes only: a change of selection
// draws the boxes again, not the rows around them.
const TickedContext = createContext<ReadonlySet<string>>(new Set());

function RowTick({ name, onToggle }: { name: string; onToggle: (name: string, on: boolean) => void }) {
  const checked = useContext(TickedContext).has(name);
  return <Checkbox checked={checked} onCheckedChange={(on) => onToggle(name, on)} aria-label={`Select ${name}`} data-testid="file-select" />;
}

// One entry's row. Drawn again only when its own entry changes; its tick
// box follows the selection by itself, so ticking one of thousands, or all
// of them, stays quick. A ticked row is shaded from its box's state.
const FileRow = memo(function FileRow({ entry, path, writable, rights, mayExtract, mayCompress, mayCopy, accountId, phone, ticking, tickable, onToggle, onEdit, onDialog }: { phone: boolean; entry: FileEntry; path: string; writable: boolean; rights: FileRights; mayExtract: boolean; mayCompress: boolean; mayCopy: boolean; accountId: string; ticking: boolean; tickable: boolean; onToggle: (name: string, on: boolean) => void; onEdit: (entry: FileEntry) => void; onDialog: (dialog: Dialogs) => void }) {
  const can = actionsFor(entry, joinPath(path, entry.name), writable);
  const rename = can.rename && rights.rename;
  const move = can.move && rights.rename;
  const permissions = can.permissions && rights.permissions;
  const remove = can.remove && rights.remove;
  // An archive the server reads (.zip, .tar, .tar.gz, .tgz) offers Extract
  // where the folder can be changed.
  const extract = writable && mayExtract && canExtract(entry);
  // A folder offers Compress where its .zip can be made beside it.
  const compress = writable && mayCompress && canCompress(entry, joinPath(path, entry.name));
  // A file or folder offers Copy into another folder of the website.
  const copy = writable && mayCopy && canCopy(entry, joinPath(path, entry.name));
  // The lines under the name start where the name does.
  const indent = ticking ? "ps-12" : "ps-6";
  const edit = can.edit && rights.read;
  const download = can.download && rights.download;
  const editWord = writable && rights.save ? "Edit" : "Read";
  const main = joinPath(path, entry.name) === siteFolder;
  const actions: MenuAction[] = [
    ...(phone && edit ? [{ label: editWord, onClick: () => onEdit(entry), testId: "edit-file" }] : []),
    ...(phone && download ? [{ label: "Download", onClick: () => saveFile(downloadURL(accountId, joinPath(path, entry.name)), entry.name), testId: "download-file" }] : []),
    ...(extract ? [{ label: "Extract…", onClick: () => onDialog({ kind: "extract", entry }), testId: "extract-entry" }] : []),
    ...(compress ? [{ label: "Compress…", onClick: () => onDialog({ kind: "compress", entry }), testId: "compress-entry" }] : []),
    ...(rename ? [{ label: "Rename", onClick: () => onDialog({ kind: "rename", entry }), testId: "rename-entry" }] : []),
    ...(move ? [{ label: "Move…", onClick: () => onDialog({ kind: "move", entry }), testId: "move-entry" }] : []),
    ...(copy ? [{ label: "Copy to…", onClick: () => onDialog({ kind: "copy", entries: [entry], ticked: false }), testId: "copy-entry" }] : []),
    ...(permissions ? [{ label: "Permissions", onClick: () => onDialog({ kind: "mode", entry }), testId: "mode-entry" }] : []),
    ...(remove ? [{ label: "Delete", danger: true, onClick: () => onDialog({ kind: "delete", entry }), testId: "delete-entry" }] : []),
  ];
  // What the short form means, for the pointer and for a screen reader. Where
  // the Permissions dialog, which says it too, cannot be opened, it is written
  // out under the name.
  const words = modeWords(entry.mode, entry.type);
  return <TableRow className="[contain-intrinsic-size:auto_3rem] [content-visibility:auto] has-[[data-slot=checkbox][data-checked]]:bg-muted/60 @max-xl:flex @max-xl:items-center" data-testid="file-row" data-name={entry.name} data-type={entry.type}>
    <TableCell className="ps-3 @max-xl:block @max-xl:min-w-0 @max-xl:flex-1">
      <div className="flex min-w-0 items-center gap-2">
        {ticking && (tickable
          ? <RowTick name={entry.name} onToggle={onToggle} />
          : <span className="size-4 shrink-0" aria-hidden="true" />)}
        <EntryIcon entry={entry} />
        {can.open
          ? <Link to="/websites/sites/$accountId/files" params={{ accountId }} search={{ path: joinPath(path, entry.name) }} className={cn("flex min-w-0 text-start text-primary underline-offset-4 hover:underline", main && "font-semibold")} translate="no" data-testid="open-folder"><FileName name={entry.name} /><span className="sr-only"> (folder)</span></Link>
          : <span className="flex min-w-0 text-foreground" translate="no"><FileName name={entry.name} /></span>}
        {entry.type === "link" && <Badge variant="secondary" className="shrink-0">Link</Badge>}
        {entry.type === "other" && <Badge variant="secondary" className="shrink-0">Special</Badge>}
        {main
          ? <Badge variant="secondary" className="shrink-0">Website folder</Badge>
          : entry.locked && <Badge variant="outline" className="shrink-0" data-testid="file-locked"><LockKeyhole aria-hidden="true" />Locked</Badge>}
      </div>
      {entry.locked && <div className={cn("mt-1 text-xs whitespace-normal text-muted-foreground", indent)} data-testid="file-locked-note">{entry.locked}</div>}
      {/* On a narrow table the hidden columns' values move under the name. */}
      <div className={cn("mt-1 text-xs whitespace-normal text-muted-foreground @2xl:hidden", indent)}>
        {entry.type === "file" ? sizeLabel(entry.size) : typeLabel(entry)} · {modifiedLabel(entry.modified)}
      </div>
      {!permissions && !main && entry.type !== "link"
        ? <div className={cn("mt-1 text-xs whitespace-normal text-muted-foreground", indent)} data-testid="file-mode-words-narrow">{words}</div>
        : <span className="sr-only @3xl:hidden" data-testid="file-mode-words-narrow">{words} ({modeLabel(entry.mode)})</span>}
    </TableCell>
    <TableCell className="hidden text-end whitespace-nowrap text-muted-foreground tabular-nums @xl:table-cell">{entry.type === "file" ? sizeLabel(entry.size) : "—"}</TableCell>
    <TableCell className="hidden @3xl:table-cell">
      <span title={words} data-testid="file-mode-words">
        <code className="font-mono text-xs text-muted-foreground" aria-hidden="true">{entry.type === "link" ? "—" : modeLabel(entry.mode)}</code>
        <span className="sr-only">{words}</span>
      </span>
    </TableCell>
    <TableCell className="hidden text-muted-foreground @2xl:table-cell">{modifiedLabel(entry.modified)}</TableCell>
    <TableCell className="pe-3 @max-xl:block @max-xl:shrink-0 @max-xl:ps-0">
      <div className="flex justify-end gap-1">
        {!phone && edit && <Button variant="ghost" size="icon-sm" onClick={() => onEdit(entry)} data-testid="edit-file"><Pencil aria-hidden="true" /><span className="sr-only">{editWord} {entry.name}</span></Button>}
        {!phone && download && <a href={downloadURL(accountId, joinPath(path, entry.name))} download={entry.name} className={buttonVariants({ variant: "ghost", size: "icon-sm" })} data-testid="download-file"><Download aria-hidden="true" /><span className="sr-only">Download {entry.name}</span></a>}
        {actions.length > 0 && <ActionMenu label={`More actions for ${entry.name}`} testId="entry-actions" actions={actions} />}
      </div>
    </TableCell>
  </TableRow>;
});

// The same download as the row's link, from a menu item.
function saveFile(url: string, name: string) {
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  link.click();
}

// ---- Several at once ----------------------------------------------------------------------

// Above the table once something is ticked: how many, and what can be done
// with them. The box that ticks every entry shown is in the table's header.
function SelectionBar({ count, mayMove, mayCopy, mayDelete, mayCompress, onClear, onMove, onCopy, onDelete, onCompress }: { count: number; mayMove: boolean; mayCopy: boolean; mayDelete: boolean; mayCompress: boolean; onClear: () => void; onMove: () => void; onCopy: () => void; onDelete: () => void; onCompress: () => void }) {
  return <div role="group" aria-label="Selected files and folders" className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-2" data-testid="files-select-bar" data-count={count}>
    <span className="text-sm font-medium text-foreground tabular-nums" aria-hidden="true" data-testid="files-select-count">{selectedText(count, formatNumber)}</span>
    <div className="flex flex-wrap items-center gap-2">
      {mayMove && <Button variant="outline" size="sm" onClick={onMove} data-testid="files-selected-move"><FolderInput aria-hidden="true" />Move…</Button>}
      {mayCopy && <Button variant="outline" size="sm" onClick={onCopy} data-testid="files-selected-copy"><Copy aria-hidden="true" />Copy…</Button>}
      {mayCompress && <Button variant="outline" size="sm" onClick={onCompress} data-testid="files-selected-compress"><FileArchive aria-hidden="true" />Compress…</Button>}
      {mayDelete && <Button variant="outline" size="sm" className="text-destructive" onClick={onDelete} data-testid="files-selected-delete"><Trash2 aria-hidden="true" />Delete…</Button>}
      <Button variant="ghost" size="sm" onClick={onClear} data-testid="files-selected-clear"><X aria-hidden="true" />Clear<span className="sr-only"> the selection</span></Button>
    </div>
  </div>;
}

// The question before deleting several: how many files and folders, the
// first few names, and what it does. Cancel has focus.
function DeleteManyForm({ entries, trashable, onDelete, onCancel }: { entries: FileEntry[]; trashable: boolean; onDelete: (toTrash: boolean) => void; onCancel: () => void }) {
  const question = deleteQuestion(entries, 5, formatNumber, trashable);
  return <div className="flex min-w-0 flex-col gap-4" data-testid="delete-many-form">
    <DialogHeader>
      <DialogTitle className="wrap-anywhere" data-testid="delete-many-title">{question.title}</DialogTitle>
      <DialogDescription data-testid="delete-many-body">{question.body}</DialogDescription>
    </DialogHeader>
    <ul role="list" aria-label="To be deleted" className="flex min-w-0 flex-col gap-1 rounded-lg bg-muted p-3 text-sm" data-testid="delete-many-names">
      {question.names.map((name) => <li key={name} className="min-w-0 wrap-anywhere text-foreground" translate="no">{name}</li>)}
      {question.more > 0 && <li className="text-muted-foreground" data-testid="delete-many-more">{moreText(question.more, formatNumber)}</li>}
    </ul>
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} autoFocus>Cancel</Button>
      {trashable && <Button type="button" variant="outline" className="text-destructive" onClick={() => onDelete(false)} data-testid="delete-many-forever">Delete for good</Button>}
      <Button type="button" variant={trashable ? "default" : "destructive"} onClick={() => onDelete(trashable)} data-testid="delete-many-confirm"><Trash2 aria-hidden="true" />{trashable ? `Move ${formatNumber(entries.length)} to trash` : `Delete ${formatNumber(entries.length)} for good`}</Button>
    </DialogFooter>
  </div>;
}

// The run: progress with Stop, then the report. Each entry that was not
// done is named with why and what to do, and can be ticked again.
function RunView({ run, onStop, onClose }: { run: Run; onStop: () => void; onClose: (again?: string[]) => void }) {
  const total = run.names.length;
  const done = run.results.filter((r) => r.ok).length;
  const failed = run.results.filter((r) => !r.ok);
  const again = selectAgain(run.results, run.untried);
  const where = run.kind === "move" ? ` to ${folderLabel(run.to ?? "")}` : "";
  const actionRef = useRef<HTMLButtonElement>(null);
  // Stop becomes Close in the same place, the same button, so focus stays
  // on it when the run ends. Focus that was elsewhere (the dialog itself)
  // is brought there too.
  useEffect(() => {
    if (!run.finished) return;
    const timer = window.setTimeout(() => { if (document.activeElement !== actionRef.current) actionRef.current?.focus(); }, 50);
    return () => window.clearTimeout(timer);
  }, [run.finished]);
  const words = runWords[run.kind];
  const line = progressLine(run.kind, run.index, total, formatNumber);
  const summary = runSummary({ kind: run.kind, total, done, failed: failed.length, notTried: run.untried.length, stopped: !run.halted && run.untried.length > 0, halted: run.halted, to: run.to }, formatNumber);
  const past = words.past;
  return <div className="flex min-w-0 flex-col gap-4" data-testid="files-run" data-state={run.finished ? "finished" : "running"}>
    {!run.finished
      ? <>
        <DialogHeader>
          <DialogTitle className="wrap-anywhere">{run.kind === "delete" ? "Deleting" : "Moving"} {formatNumber(total)} {total === 1 ? "entry" : "entries"}{where || words.tail}</DialogTitle>
          <DialogDescription>One at a time. Stop finishes the one being {past} and leaves the rest as they are.</DialogDescription>
        </DialogHeader>
        <Progress value={run.results.length} max={total} aria-label={line} />
        <div role="status" className="flex min-w-0 flex-col gap-1 text-sm" data-testid="files-run-progress">
          <span className="font-medium tabular-nums text-foreground">{line}</span>
          <span className="min-w-0 wrap-anywhere text-muted-foreground" translate="no">{run.names[run.index]}</span>
        </div>
      </>
      : <>
        <DialogHeader>
          <DialogTitle className="wrap-anywhere">{failed.length || run.untried.length ? `${words.done} ${formatNumber(done)} of ${formatNumber(total)}` : words.done}</DialogTitle>
          <DialogDescription className="wrap-anywhere" data-testid="files-run-summary">{summary}</DialogDescription>
        </DialogHeader>
        {failed.length > 0 && <ul role="list" aria-label={`Not ${past}`} className="flex max-h-72 min-w-0 flex-col gap-2 overflow-y-auto" data-testid="files-run-failed">
          {failed.map((result) => result.problem && <li key={result.name} className="flex min-w-0 flex-col gap-1 rounded-lg border border-destructive/40 p-3 text-sm" data-testid="files-run-failure" data-name={result.name}>
            <span className="flex min-w-0 items-start gap-2 font-medium text-foreground">
              <CircleAlert className="size-4 shrink-0 translate-y-0.5 text-destructive" aria-hidden="true" />
              <span className="min-w-0 wrap-anywhere"><span translate="no">{result.name}</span>: {result.problem.what}</span>
            </span>
            <span className="wrap-anywhere text-foreground">{result.problem.why}</span>
            {result.problem.next && <span className="wrap-anywhere"><span className="font-medium">Next step:</span> {result.problem.next}</span>}
            {result.problem.technical && <Disclosure label="Technical details" technical>{result.problem.technical}</Disclosure>}
          </li>)}
        </ul>}
        {run.untried.length > 0 && <div className="flex min-w-0 flex-col gap-1 text-sm" data-testid="files-run-untried">
          <span className="font-medium text-foreground">Not tried</span>
          <span className="wrap-anywhere text-muted-foreground" translate="no">{run.untried.slice(0, 5).join(", ")}{run.untried.length > 5 ? `, ${moreText(run.untried.length - 5, formatNumber)}` : ""}</span>
        </div>}
      </>}
    <DialogFooter>
      {run.finished && again.length > 0 && <Button type="button" variant="outline" onClick={() => onClose(again)} data-testid="files-run-select-failed">Select the {formatNumber(again.length)} not {past}</Button>}
      <Button ref={actionRef} key="run-action" type="button" variant={run.finished ? "default" : "outline"} autoFocus
        onClick={() => run.finished ? onClose() : onStop()} disabled={!run.finished && run.stopping} focusableWhenDisabled data-testid={run.finished ? "files-run-close" : "files-run-stop"}>
        {run.finished ? "Close" : run.stopping ? "Stopping after this one…" : "Stop"}
      </Button>
    </DialogFooter>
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

function DeleteForm({ entry, trashable, onDelete, onCancel }: { entry: FileEntry; trashable: boolean; onDelete: (toTrash: boolean) => Promise<void>; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const what = entry.type === "folder" ? `the folder ${entry.name} and everything in it` : entry.type === "link" ? `the link ${entry.name}` : `${entry.name}`;
  const send = async (toTrash: boolean) => {
    setBusy(true);
    setProblem(undefined);
    try { await onDelete(toTrash); } catch (failure) { setProblem(problemFrom(failure, toTrash ? "Nothing was moved to the trash." : "Nothing was deleted.")); } finally { setBusy(false); }
  };
  return <div className="flex flex-col gap-4">
    <DialogHeader>
      <DialogTitle className="wrap-anywhere">Delete {what}?</DialogTitle>
      <DialogDescription>
        {entry.type === "folder" ? `Every file and folder inside it ${trashable ? "goes too" : "is deleted too"}. A link inside stays a link; what it points to is kept. ` : entry.type === "link" ? "Only the link itself; what it points to is kept. " : ""}
        {deleteOutcome(1, trashable)}
      </DialogDescription>
    </DialogHeader>
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy} autoFocus>Cancel</Button>
      {trashable && <Button type="button" variant="outline" className="text-destructive" onClick={() => void send(false)} disabled={busy} data-testid="delete-forever">Delete for good</Button>}
      <Button type="button" variant={trashable ? "default" : "destructive"} onClick={() => void send(trashable)} disabled={busy} data-testid="delete-confirm"><Trash2 aria-hidden="true" />{busy ? "Working…" : trashable ? "Move to trash" : "Delete for good"}</Button>
    </DialogFooter>
  </div>;
}

// Extracts an archive into a new folder next to it (the default) or into
// the folder it is in. The new folder's name is checked against the
// listing before anything is sent; the server checks everything again and
// unpacks into a hidden folder first, so a refusal or failure leaves
// nothing behind. Replacing files is asked for only when extracting here:
// a new folder has nothing to replace.
function ExtractForm({ accountId, entry, folder, taken, onBusy, onDone, onCancel }: { accountId: string; entry: FileEntry; folder: string; taken: ReadonlySet<string>; onBusy: (busy: boolean) => void; onDone: (message: string, partial: boolean) => void; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const [choice, setChoice] = useState<ExtractChoice>("new");
  const [name, setName] = useState(() => newFolderName(entry.name, taken));
  const [overwrite, setOverwrite] = useState(false);
  const [error, setError] = useState<string>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const check = (value: string) => checkName(value) ?? newFolderTaken(value, taken);
  const to = extractTo(folder, choice, name);
  const send = async (event: FormEvent) => {
    event.preventDefault();
    if (choice === "new") {
      const wrong = check(name);
      setError(wrong);
      if (wrong) { input.current?.focus(); return; }
    }
    setBusy(true);
    onBusy(true);
    setProblem(undefined);
    try {
      const result = await extractArchive(accountId, joinPath(folder, entry.name), to, choice === "here" && overwrite);
      onBusy(false);
      onDone(extractSummary(result, formatNumber), result.not_placed > 0 || result.denied > 0);
    } catch (failure) {
      onBusy(false);
      setProblem(problemFrom(failure, "Nothing was extracted."));
    } finally {
      setBusy(false);
    }
  };
  return <form onSubmit={send} noValidate className="flex min-w-0 flex-col gap-4" aria-labelledby={`${id}-title`} data-testid="extract-form" data-state={busy ? "extracting" : "ready"}>
    <DialogHeader>
      <DialogTitle id={`${id}-title`} className="wrap-anywhere">Extract <span translate="no">{entry.name}</span></DialogTitle>
      <DialogDescription data-testid="extract-rules">{extractRules}</DialogDescription>
    </DialogHeader>
    <FieldSet className="min-w-0 gap-3" disabled={busy}>
      <FieldLegend id={`${id}-where`} variant="label" className="mb-0">Extract into</FieldLegend>
      <RadioGroup value={choice} disabled={busy} aria-labelledby={`${id}-where`}
        onValueChange={(value) => { setChoice(value === "here" ? "here" : "new"); setError(undefined); setProblem(undefined); }}>
        <FieldLabel htmlFor={`${id}-new`}>
          <Field orientation="horizontal">
            <RadioGroupItem value="new" id={`${id}-new`} data-testid="extract-new" />
            <FieldContent className="min-w-0">
              <FieldTitle>A new folder</FieldTitle>
              <FieldDescription className="text-start wrap-anywhere">Made next to the archive, in <span translate="no">{folderLabel(folder)}</span>.</FieldDescription>
            </FieldContent>
          </Field>
        </FieldLabel>
        <FieldLabel htmlFor={`${id}-here`}>
          <Field orientation="horizontal">
            <RadioGroupItem value="here" id={`${id}-here`} data-testid="extract-here" />
            <FieldContent className="min-w-0">
              <FieldTitle>This folder</FieldTitle>
              <FieldDescription className="text-start wrap-anywhere">The files go in beside the archive, in <span translate="no">{folderLabel(folder)}</span>.</FieldDescription>
            </FieldContent>
          </Field>
        </FieldLabel>
      </RadioGroup>
    </FieldSet>
    {choice === "new"
      ? <Field data-invalid={error ? true : undefined}>
        <FieldLabel htmlFor={`${id}-name`}>Name of the new folder</FieldLabel>
        <Input ref={input} id={`${id}-name`} name="name" value={name} disabled={busy} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} translate="no"
          aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : `${id}-hint`}
          onChange={(event) => { setName(event.target.value); if (error && !check(event.target.value)) setError(undefined); }}
          onBlur={() => setError(check(name))} data-testid="extract-name" />
        {error ? <FieldError id={`${id}-error`}>{error}</FieldError> : <FieldDescription id={`${id}-hint`} className="wrap-anywhere">The files go into <span translate="no">{folderLabel(to)}</span>.</FieldDescription>}
      </Field>
      : <Field orientation="horizontal">
        <Checkbox id={`${id}-overwrite`} checked={overwrite} disabled={busy} onCheckedChange={(checked) => setOverwrite(checked)} data-testid="extract-overwrite" />
        <FieldContent>
          <FieldLabel htmlFor={`${id}-overwrite`}>{extractReplaceLabel}</FieldLabel>
          <FieldDescription className="text-start">Without it, a file of the same name stops the extract before anything is written. A replaced file keeps its permissions.</FieldDescription>
        </FieldContent>
      </Field>}
    {/* The server answers once, when it is done: there is no count to show
        on the way, so the line says it is working and how long it can take. */}
    {busy && <div className="flex items-start gap-2 rounded-lg bg-muted p-3 text-sm text-foreground" role="status" data-testid="extract-progress">
      <progress className="wizard-spinner shrink-0 translate-y-0.5" aria-hidden="true" />
      <span className="min-w-0 wrap-anywhere">Extracting <span translate="no">{entry.name}</span>. A large archive can take a few minutes; this window stays open until it is done.</span>
    </div>}
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy}>Cancel</Button>
      <BusyButton type="submit" busy={busy} busyLabel="Extracting…" data-testid="extract-submit"><PackageOpen aria-hidden="true" />{extractButton(choice)}</BusyButton>
    </DialogFooter>
  </form>;
}

// Packs a folder (from its menu) or the ticked entries into a new .zip in
// the folder shown. The .zip's name is proposed free and checked against
// the listing before anything is sent; the server checks everything again,
// never replaces a name, and writes the .zip out of sight first, so a
// refusal or failure leaves nothing behind. Too many ticked names are said
// before sending, with what to do instead.
function CompressForm({ accountId, what, taken, onBusy, onDone, onCancel }: { accountId: string; what: CompressWhat; taken: ReadonlySet<string>; onBusy: (busy: boolean) => void; onDone: (message: string, attention: boolean) => void; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const ticked = what.entries?.map((entry) => entry.name);
  const [name, setName] = useState(() => zipName(what.entry ? what.entry.name : zipStem(ticked ?? [], what.folder), taken));
  const [error, setError] = useState<string>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const input = useRef<HTMLInputElement>(null);
  const check = (value: string) => zipNameProblem(value, taken);
  const tooMany = what.entries ? tickedProblem(what.entries, formatNumber) : undefined;
  const list = what.entries && what.entries.length > 1 ? tickedList(what.entries, 5, formatNumber) : undefined;
  const to = zipTo(what.folder, name);
  const title = what.entry ? what.entry.name : what.entries.length === 1 ? what.entries[0].name : `${formatNumber(what.entries.length)} files and folders`;
  const send = async (event: FormEvent) => {
    event.preventDefault();
    if (busy || tooMany) return;
    const wrong = check(name);
    setError(wrong);
    if (wrong) { input.current?.focus(); return; }
    setBusy(true);
    onBusy(true);
    setProblem(undefined);
    try {
      const result = what.entry
        ? await compressFiles(accountId, joinPath(what.folder, what.entry.name), undefined, to)
        : await compressFiles(accountId, what.folder, ticked, to);
      onDone(compressSummary(result, formatNumber), compressNeedsAttention(result));
    } catch (failure) {
      setProblem(problemFrom(failure, "Nothing was compressed."));
    } finally {
      onBusy(false);
      setBusy(false);
    }
  };
  return <form onSubmit={send} noValidate className="flex min-w-0 flex-col gap-4" aria-labelledby={`${id}-title`} data-testid="compress-form" data-state={busy ? "compressing" : "ready"}>
    <DialogHeader>
      <DialogTitle id={`${id}-title`} className="wrap-anywhere">Compress {what.entry || what.entries.length === 1 ? <span translate="no">{title}</span> : title}</DialogTitle>
      <DialogDescription className="wrap-anywhere" data-testid="compress-what">{compressWhat(what, formatNumber)}</DialogDescription>
    </DialogHeader>
    {list && <div className="min-w-0 text-sm" data-testid="compress-names">
      <ul className="list-disc ps-5 text-foreground">
        {list.shown.map((shown) => <li key={shown} className="wrap-anywhere" translate="no">{shown}</li>)}
      </ul>
      {list.more && <p className="ps-5 text-muted-foreground">{list.more}</p>}
    </div>}
    {tooMany
      ? <Alert data-testid="compress-too-many"><CircleAlert aria-hidden="true" /><AlertTitle>Too many are ticked</AlertTitle><AlertDescription>{tooMany}</AlertDescription></Alert>
      : <Field data-invalid={error ? true : undefined}>
        <FieldLabel htmlFor={`${id}-name`}>Name of the .zip</FieldLabel>
        <Input ref={input} id={`${id}-name`} name="name" value={name} disabled={busy} autoComplete="off" autoCorrect="off" autoCapitalize="none" spellCheck={false} translate="no"
          aria-invalid={error ? true : undefined} aria-describedby={error ? `${id}-error` : `${id}-hint`}
          onChange={(event) => { setName(event.target.value); if (error && !check(event.target.value)) setError(undefined); }}
          onBlur={() => setError(check(name))} data-testid="compress-name" />
        {error ? <FieldError id={`${id}-error`}>{error}</FieldError> : <FieldDescription id={`${id}-hint`} className="wrap-anywhere">It is made at <span translate="no">{folderLabel(to)}</span>.</FieldDescription>}
      </Field>}
    <p className="text-sm text-muted-foreground" data-testid="compress-rules">{compressRules}</p>
    <p className="text-sm text-muted-foreground" data-testid="compress-extract-warning">{extractWarning}</p>
    {/* The server answers once, when it is done: there is no count to show
        on the way, so the line says it is working and how long it can take. */}
    {busy && <div className="flex items-start gap-2 rounded-lg bg-muted p-3 text-sm text-foreground" role="status" data-testid="compress-progress">
      <progress className="wizard-spinner shrink-0 translate-y-0.5" aria-hidden="true" />
      <span className="min-w-0 wrap-anywhere">Compressing into <span translate="no">{name}</span>. A large folder can take a few minutes; this window stays open until it is done.</span>
    </div>}
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy}>Cancel</Button>
      <BusyButton type="submit" busy={busy} busyLabel="Compressing…" disabled={Boolean(tooMany)} data-testid="compress-submit"><FileArchive aria-hidden="true" />{compressButton}</BusyButton>
    </DialogFooter>
  </form>;
}

// Moves one entry to another folder of the website, with the rename route
// and the same name. The destination is chosen by opening folders, starting
// at the entry's own; a person who knows the path may type it. What the
// panel can know is checked before sending (the destination's listing shows
// a name already there); the server checks it all again and never replaces
// a name. With onStart it chooses the destination for several ticked
// entries of folder: what cannot go there is named before anything is
// sent, and the run itself is the page's. With job "copy" it copies the
// entries (one, or the ticked ones) into the folder chosen, in one request
// (copyFiles), checked as several are.
function MoveForm({ accountId, entries, folder, job = "move", onMoved, onStart, onCopied, onBusy, onLeaveOut, onCancel }: { accountId: string; entries: FileEntry[]; folder: string; job?: "move" | "copy"; onMoved: (folder: string) => void; onStart?: (to: string) => void; onCopied?: (result: CopyResult) => void; onBusy?: (busy: boolean) => void; onLeaveOut?: (names: string[]) => void; onCancel: () => void }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const copying = job === "copy";
  // Several are checked name by name; so is every copy.
  const many = Boolean(onStart) || copying;
  const entry = entries[0];
  const from = joinPath(folder, entry.name);
  const names = useMemo(() => entries.map((item) => item.name), [entries]);
  // The folders being moved: none of them is a destination.
  const moving = useMemo(() => new Set(entries.filter((item) => item.type === "folder").map((item) => joinPath(folder, item.name))), [entries, folder]);
  const [at, setAt] = useState(folder);
  const [round, setRound] = useState(0);
  const [listing, setListing] = useState<FolderList>();
  const [listProblem, setListProblem] = useState<Problem>();
  const [typed, setTyped] = useState("");
  const [typedError, setTypedError] = useState<string>();
  const [problem, setProblem] = useState<Problem>();
  const [busy, setBusy] = useState(false);
  const listRef = useRef<HTMLUListElement>(null);
  const formRef = useRef<HTMLDivElement>(null);
  const whereRef = useRef<HTMLSpanElement>(null);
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
  // After opening a folder the button pressed is gone: focus waits on the
  // "Destination" label (go), then goes to the first folder inside, or to
  // Move here when there is none. Focus the person has moved to another
  // control while the folder was being read (Move here, Cancel, the path
  // field) stays where they put it.
  useEffect(() => {
    if (!ready || !moveFocus.current) return;
    moveFocus.current = false;
    const active = document.activeElement;
    if (active instanceof HTMLElement && formRef.current?.contains(active) && active.matches("button, a[href], input")) return;
    (listRef.current?.querySelector<HTMLButtonElement>("button:not([disabled])") ?? document.getElementById(`${id}-submit`))?.focus();
  }, [ready, id]);
  const taken = useMemo(() => new Set(ready?.entries.map((item) => item.name) ?? []), [ready]);
  const folders = useMemo(() => ready ? sortEntries(ready.entries).filter((item) => item.type === "folder") : [], [ready]);
  const check = ready && !many ? checkMove(from, at, taken, ready.locked) : undefined;
  const manyCheck = ready && many ? (copying ? checkCopy : checkMoveMany)(folder, names, at, taken, ready.locked) : undefined;
  const manyRefused = Boolean(manyCheck && (manyCheck.blocked || manyCheck.refusals.length > 0));
  // The control pressed (a folder, Up, a step of the path) leaves the page
  // with the old list. Focus is put on the label first: when a focused
  // control is removed, the dialog takes focus for itself twice, the second
  // time some 40 ms later, from wherever focus is by then (the first folder
  // of a list that arrived quickly, or Move here after a quick Tab).
  const go = (next: string, pressedStays = false) => {
    if (!pressedStays) whereRef.current?.focus();
    moveFocus.current = true; setProblem(undefined); setListing(undefined); setAt(next);
  };
  const openTyped = (event: FormEvent) => {
    event.preventDefault();
    const next = typedFolder(typed);
    if (next === undefined) { setTypedError("That is not a folder path the server accepts: names joined by /, none of them empty, . or .."); return; }
    setTypedError(undefined);
    go(next, true);
  };
  const send = async () => {
    if (!ready || check || manyRefused) return;
    if (onStart) { onStart(at); return; }
    setBusy(true);
    onBusy?.(true);
    setProblem(undefined);
    try {
      if (copying) onCopied?.(await copyFiles(accountId, folder, names, at));
      else { await moveEntry(accountId, from, at, { taken, lockedFolder: ready.locked }); onMoved(at); }
    } catch (failure) {
      setProblem(problemFrom(failure, copying ? "Nothing was copied." : "Nothing was moved."));
      // What the server knew may differ from the listing: read it again.
      setRound((value) => value + 1);
    } finally {
      setBusy(false);
      onBusy?.(false);
    }
  };
  const trail = pathTrail(at);
  const them = entries.length > 1 ? "them" : "it";
  return <div ref={formRef} className="flex min-w-0 flex-col gap-4" data-testid="move-form" data-job={job}>
    <DialogHeader>
      <DialogTitle className="wrap-anywhere">{copying ? copyTitle(entries, countWords(entries, formatNumber)) : many ? `Move ${countWords(entries, formatNumber)}` : `Move ${entry.name}`}</DialogTitle>
      <DialogDescription>{copying ? `Choose the folder to copy ${them} into. Open a folder to go inside it.` : `Choose the folder to move ${many ? them : "it"} to. Open a folder to go inside it.`}</DialogDescription>
    </DialogHeader>
    <div className="flex min-w-0 flex-col gap-2">
      <span ref={whereRef} tabIndex={-1} className="text-sm font-medium text-foreground outline-none" id={`${id}-where`}>Destination</span>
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
          ? <div aria-busy="true" className="flex flex-col gap-2"><span className="sr-only">Loading the folder</span><Skeleton className="h-9 w-full" /><Skeleton className="h-9 w-full" /></div>
          : <div className="flex min-w-0 flex-col gap-1 rounded-lg border border-border p-1">
            {at && <Button type="button" variant="ghost" size="sm" className="w-full justify-start" onClick={() => go(parentPath(at))} data-testid="move-up"><ArrowUp aria-hidden="true" />Up one folder</Button>}
            {folders.length === 0
              ? <span className="px-3 py-2 text-sm text-muted-foreground" data-testid="move-no-folders">No folders inside {folderLabel(at)}.</span>
              : <ul ref={listRef} role="list" aria-label={`Folders in ${folderLabel(at)}`} className="flex max-h-56 min-w-0 flex-col overflow-y-auto" data-testid="move-folders">
                {folders.map((item) => {
                  const self = moving.has(joinPath(at, item.name)) || (!many && joinPath(at, item.name) === from);
                  return <li key={item.name} className="min-w-0">
                    <Button type="button" variant="ghost" size="sm" className="w-full min-w-0 justify-start" disabled={self} focusableWhenDisabled={false}
                      onClick={() => go(joinPath(at, item.name))} data-testid="move-folder" data-name={item.name}>
                      <Folder className="text-primary" aria-hidden="true" />
                      <span className="min-w-0 truncate" translate="no">{item.name}</span>
                      {self && <span className="shrink-0 text-xs text-muted-foreground">{`(${entries.length > 1 ? "one" : "the one"} you are ${copying ? "copying" : "moving"})`}</span>}
                      {item.locked && <LockKeyhole className="ms-auto text-muted-foreground" aria-label="Locked" />}
                    </Button>
                  </li>;
                })}
              </ul>}
            {ready.truncated && <span className="px-3 py-1 text-xs text-muted-foreground">This folder holds more than 5000 names; only folders among the first 5000 are listed. Type a path below to reach another.</span>}
          </div>}
    </div>
    <form onSubmit={openTyped} noValidate className="flex min-w-0 flex-col gap-2" data-testid="move-typed">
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
      <span className="font-medium wrap-anywhere text-foreground">{copying ? copySummary(entries.length, at, formatNumber) : many ? moveManySummary(entries.length, at, formatNumber) : moveSummary(entry.name, at)}</span>
      {many
        ? manyCheck?.blocked
          ? <span className="flex items-start gap-2 wrap-anywhere text-destructive" data-testid="move-check"><CircleAlert className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" /><span>{manyCheck.blocked.why} {manyCheck.blocked.next}</span></span>
          : manyCheck && manyCheck.refusals.length > 0
            ? <div className="flex min-w-0 flex-col gap-2" data-testid="move-check">
              <span className="flex items-start gap-2 wrap-anywhere text-destructive"><CircleAlert className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" />
                <span>{entries.length === 1 ? "It cannot go there" : manyCheck.refusals.length === 1 ? "1 of them cannot go there" : `${formatNumber(manyCheck.refusals.length)} of them cannot go there`}, so nothing is sent yet. Leave {manyCheck.refusals.length === 1 ? "it" : "them"} out, or choose another folder.</span></span>
              <ul role="list" className="flex max-h-32 min-w-0 flex-col gap-1 overflow-y-auto ps-6" data-testid="move-refusals">
                {manyCheck.refusals.map((refusal) => <li key={refusal.name} className="min-w-0 wrap-anywhere text-foreground" data-testid="move-refusal" data-name={refusal.name}>{refusal.why}</li>)}
              </ul>
              {onLeaveOut && <Button type="button" variant="outline" size="sm" className="w-fit" onClick={() => onLeaveOut(manyCheck.refusals.map((refusal) => refusal.name))} data-testid="move-leave-out">
                Leave {manyCheck.refusals.length === 1 ? "it" : `these ${formatNumber(manyCheck.refusals.length)}`} out</Button>}
            </div>
            : manyCheck && (copying ? copyEffects : moveManyEffects)(folder, at, entries.length).map((line) => <span key={line} className="wrap-anywhere text-muted-foreground" data-testid="move-effect">{line}</span>)
        : check
          ? <span className="flex items-start gap-2 wrap-anywhere text-destructive" data-testid="move-check"><CircleAlert className="size-4 shrink-0 translate-y-0.5" aria-hidden="true" /><span>{check.why} {check.next}</span></span>
          : moveEffects(entry, from, at).map((line) => <span key={line} className="wrap-anywhere text-muted-foreground" data-testid="move-effect">{line}</span>)}
    </div>
    {busy && copying && <div className="flex items-start gap-2 rounded-lg bg-muted p-3 text-sm text-foreground" role="status" data-testid="copy-progress">
      <progress className="wizard-spinner shrink-0 translate-y-0.5" aria-hidden="true" />
      <span className="min-w-0 wrap-anywhere">Copying into {folderLabel(at)}. A large folder can take a few minutes; this window stays open until it is done.</span>
    </div>}
    {problem && <ProblemAlert problem={problem} testId="dialog-problem" />}
    <DialogFooter>
      <Button type="button" variant="outline" onClick={onCancel} disabled={busy}>Cancel</Button>
      <Button type="button" id={`${id}-submit`} onClick={() => void send()} disabled={busy || !ready || Boolean(check) || manyRefused} focusableWhenDisabled data-testid="move-submit">
        {copying
          ? <><Copy aria-hidden="true" />{busy ? "Copying…" : copyButton}</>
          : <><FolderInput aria-hidden="true" />{busy ? "Moving…" : "Move here"}</>}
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
      <DialogDescription>Now {entry.mode} ({modeLabel(entry.mode)}): {modeWords(entry.mode, entry.type)}. Files usually have 0644 and folders 0755. {entry.type === "folder" ? "A folder needs Open for the web server to serve what is inside it." : ""}</DialogDescription>
    </DialogHeader>
    <div className="flex flex-col gap-3">
      {who.map((w) => <FieldSet key={w.key} className="gap-2">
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
      </FieldSet>)}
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
  const hostName = useHostName();
  const sftp = useSiteSftp(site);
  const [adding, setAdding] = useState(false);
  const headingRef = useRef<HTMLHeadingElement>(null);
  const addRef = useRef<HTMLButtonElement>(null);
  const undoRef = useRef<HTMLButtonElement>(null);
  const removeRefs = useRef(new Map<string, HTMLButtonElement>());
  const focusLine = useRef<string>(undefined);
  const hash = useLocation({ select: (location) => location.hash });
  // A link to this section opens it; otherwise it is one row until asked for.
  const [shown, setShown] = useState(hash === sftpAnchor);
  useEffect(() => { if (hash === sftpAnchor) setShown(true); }, [hash]);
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
  // A login that may not change the keys sees them, and no Add or Remove.
  const changeable = (data?.state === "active" || data?.state === "suspended") && viewer.can("PUT /api/v1/websites/sites/{account_id}/sftp-keys");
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

  return <section id={sftpAnchor} className="scroll-mt-20" aria-labelledby={`${ids}-heading`} data-testid="sftp-access" data-busy={sftp.busy ?? ""}>
    <SettingRow level={2}
      title={<span ref={headingRef} id={`${ids}-heading`} tabIndex={-1} className="scroll-mt-24 outline-none">SFTP access</span>}
      state={status
        ? <span data-testid="sftp-status" data-tone={status.tone}><StatusLight tone={status.tone} label={status.label} /></span>
        : sftp.loading ? <span aria-busy="true"><span className="sr-only">Loading SFTP access</span><Skeleton className="h-4 w-40" /></span> : undefined}
      below={<>
        {sftp.problem && <ProblemAlert problem={sftp.problem} onRetry={sftp.retry} testId="sftp-problem" />}
        {data && (shown || data.keys.length > 0) && <dl className="flex flex-col gap-1">
          <CopyFact label="Server" value={data.host} testId="sftp-host" />
          <CopyFact label="Username" value={data.username} testId="sftp-username" />
          <CopyFact label="Website folder" value={data.folder} testId="sftp-folder" />
        </dl>}
        {shown && <div id={`${ids}-more`} className="flex min-w-0 flex-col gap-3">
          {data && <>
            {data.keys.length === 0
              ? <p className="text-sm text-foreground" data-testid="sftp-empty">SFTP signs in with an SSH key, never with a password. Add your public key to turn it on.</p>
              : <ul role="list" aria-label="SSH keys" className="flex flex-col divide-y divide-border border-y border-border" data-testid="sftp-keys">
                {data.keys.map((key, index) => {
                  const bits = key.type === "ssh-rsa" ? rsaKeyBits(key.line) : undefined;
                  return <li key={key.fingerprint} className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 py-3" data-testid="sftp-key" data-fingerprint={key.fingerprint}>
                    <div className="flex min-w-0 grow basis-64 flex-col gap-1">
                      <span className="flex min-w-0 flex-wrap items-center gap-2 text-sm">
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
            {changeable && !sftp.full && <Button ref={addRef} variant="outline" size="sm" className="w-fit" onClick={() => { sftp.reset(); setAdding(true); }} data-testid="sftp-open-add"><Plus data-icon="inline-start" aria-hidden="true" />Add SSH key</Button>}
          </>}
          {/* The guide reads sensibly without the API's answer, so it shows while loading and after a failure too. */}
          <SftpGuide sftp={data} domain={site.domain} failedStatus={sftp.problem?.status} changeable={changeable} restricted={viewer.restricted} hostName={hostName} />
        </div>}
      </>}>
      <Button variant="outline" size="sm" aria-expanded={shown} aria-controls={shown ? `${ids}-more` : undefined} onClick={() => setShown(!shown)} data-testid="sftp-toggle">
        {shown ? "Close" : data && data.keys.length > 0 ? "Manage SFTP" : "Set up SFTP"}<span className="sr-only">{shown ? " SFTP access" : ""}</span>
      </Button>
    </SettingRow>

    {data && <AddKeyDialog open={adding} onOpenChange={setAdding} kept={sftp.lines} busy={sftp.busy === "add"} problem={sftp.failed("add")}
      finalFocus={() => addRef.current ?? headingRef.current ?? true}
      onAdd={async (key) => { if (await sftp.add(key)) setAdding(false); }} />}
    <div aria-live="polite" className="sr-only" data-testid="sftp-announcer">{sftp.announcement}</div>
  </section>;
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
// readOnly: the file is shown, not changed (a read-only page, or a login
// that may not save files); there is no Save.
function Editor({ accountId, editing, onChange, onClose, readOnly = false }: { accountId: string; editing: Editing; onChange: (next: Editing) => void; onClose: () => void; readOnly?: boolean }) {
  const problemFrom = useProblemFrom();
  const id = useId();
  const [busy, setBusy] = useState(false);
  const [problem, setProblem] = useState<Problem>();
  const [savedAt, setSavedAt] = useState("");
  const [confirmClose, setConfirmClose] = useState(false);
  const area = useRef<HTMLTextAreaElement>(null);
  const dirty = !readOnly && (editing.isNew || editing.draft !== editing.saved);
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
      setSavedAt(`Saved ${name} at ${new Date().toLocaleTimeString(globalThis.panelLocale)}.`);
    } catch (failure) {
      setProblem(problemFrom(failure, "The file was not saved."));
    } finally {
      setBusy(false);
    }
  };
  const keys = (event: KeyboardEvent<HTMLTextAreaElement>) => {
    if (event.nativeEvent.isComposing) return;
    if ((event.ctrlKey || event.metaKey) && event.key.toLowerCase() === "s") { event.preventDefault(); if (!busy && !readOnly) void save(); }
  };

  return <section className={`${panel} flex flex-col gap-4 p-4 md:p-6`} aria-labelledby={`${id}-title`} data-testid="files-editor">
    <div className="flex flex-wrap items-start justify-between gap-3">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 id={`${id}-title`} className="wrap-anywhere">{editing.isNew ? `New file ${name}` : readOnly ? `Read ${name}` : `Edit ${name}`}</h2>
        <div className="text-sm text-muted-foreground wrap-anywhere"><code>/{editing.path}</code>{editing.isNew ? " is made when you save." : ""}</div>
      </div>
      <div className="flex flex-wrap gap-2">
        <Button variant="outline" onClick={() => dirty ? setConfirmClose(true) : onClose()} data-testid="editor-close"><X aria-hidden="true" />Close</Button>
        {!readOnly && <Button onClick={() => void save()} disabled={busy || !dirty} data-testid="editor-save"><Save aria-hidden="true" />{busy ? "Saving…" : "Save"}</Button>}
      </div>
    </div>
    {problem && <ProblemAlert problem={problem} testId="editor-problem" />}
    <label htmlFor={`${id}-text`} className="sr-only">Contents of {name}</label>
    <Textarea ref={area} id={`${id}-text`} dir="ltr" translate="no" value={editing.draft} readOnly={readOnly} onChange={(event) => onChange({ ...editing, draft: event.target.value })} onKeyDown={keys}
      spellCheck={false} autoCapitalize="none" autoCorrect="off" autoComplete="off" wrap="off" rows={24}
      className="field-sizing-fixed min-h-80 resize-y p-3 font-mono leading-relaxed"
      aria-describedby={`${id}-help`} data-testid="editor-text" />
    <div id={`${id}-help`} className="flex flex-wrap justify-between gap-2 text-sm text-muted-foreground">
      <span>{readOnly ? "Read only: this file can be looked at here, not changed." : <>Plain text, up to 1&nbsp;MB. Ctrl+S (or ⌘S) saves.</>}</span>
      <span role="status" data-testid="editor-status">{readOnly ? "" : dirty ? "Unsaved changes" : savedAt || "No changes"}</span>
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

// Websites → Files: every website, each opening its own Files page. With
// only one website there is nothing to choose, so its Files page opens.
export function FilesSitePicker() {
  // A customer's login neither makes websites nor reaches the old static sites.
  const { viewer } = useShell();
  const hostName = useHostName();
  const problemFrom = useProblemFrom();
  const canCreate = viewer.can("POST /api/v1/websites/wordpress");
  const canStatic = viewer.can("GET /api/v1/sites");
  const [sites, setSites] = useState<Website[]>();
  const [problem, setProblem] = useState<Problem>();
  const { attempt, retry, settle } = useRetry();
  useEffect(() => {
    const controller = new AbortController();
    listWebsites({ signal: controller.signal }).then(
      (next) => { if (!controller.signal.aborted) { setSites(next); setProblem(undefined); settle(); } },
      (error: unknown) => { if (!controller.signal.aborted) { setProblem(problemFrom(error, "Your websites could not be loaded.")); settle(); } });
    return () => controller.abort();
  }, [attempt, problemFrom, settle]);
  const live = (sites ?? []).filter((site) => site.state !== "partly_deleted");
  // Those whose plan has files; with none, each page says so itself.
  const withFiles = live.filter((site) => !toolsOffFor(site, viewer.restricted).includes("files"));
  const usable = withFiles.length > 0 ? withFiles : live;
  const only = usable.length === 1 ? usable[0].account_id : "";
  const navigate = useNavigate();
  // Replaced, not added, so Back does not land here and jump forward again.
  useEffect(() => { if (only) void navigate({ to: "/websites/sites/$accountId/files", params: { accountId: only }, search: { path: "public_html" }, replace: true }); }, [only, navigate]);
  return <div className="flex w-full max-w-3xl flex-col gap-4" data-testid="files-sites">
    {problem && <ProblemAlert problem={problem} onRetry={retry} testId="files-sites-problem" />}
    {(only || (!sites && !problem)) && <div aria-busy="true" className="flex flex-col gap-2"><span className="sr-only">Loading your websites</span><Skeleton className="h-14 w-full" /><Skeleton className="h-14 w-full" /></div>}
    {sites && !only && <section className="flex flex-col gap-3" aria-labelledby="files-sites-heading">
      <h2 id="files-sites-heading">Choose a website</h2>
      {usable.length === 0
        ? <Empty className="px-0 md:px-0"><EmptyHeader><EmptyTitle>No websites yet</EmptyTitle>{!canCreate && <EmptyDescription>{`Your login has no websites at the moment. ${onlyYourHostCan("add a website to it", hostName)}`}</EmptyDescription>}</EmptyHeader>{canCreate && <EmptyContent><Link to="/websites/new" className={linkButton("default")} data-testid="files-sites-new">New website</Link></EmptyContent>}</Empty>
        : <ul role="list" className={`${panel} flex flex-col divide-y divide-border`}>
          {usable.map((site) => <li key={site.account_id} data-testid="files-site">
            <Link to="/websites/sites/$accountId/files" params={{ accountId: site.account_id }} search={{ path: "public_html" }} className="flex min-h-11 items-center justify-between gap-3 rounded-lg px-4 py-3 text-sm text-foreground transition-colors hover:bg-muted md:px-6" data-testid="files-site-open">
              <span className="flex min-w-0 flex-col">
                <span className="font-medium wrap-anywhere"><span className="sr-only">Open files of </span><bdi translate="no">{site.domain}</bdi></span>
                {site.state === "suspended" && <span className="text-muted-foreground">Suspended: files are read-only</span>}
              </span>
              <ChevronRight className="size-4 shrink-0 text-muted-foreground rtl:rotate-180" aria-hidden="true" />
            </Link>
          </li>)}
        </ul>}
      {canStatic && <div className="text-sm text-muted-foreground">Files of the older static sites open from <Link to="/websites/static" className="text-primary underline underline-offset-4 hover:decoration-2">Static sites (old)</Link>.</div>}
    </section>}
  </div>;
}
