import { useId, useRef, useState } from "react";
import type { FormEvent, RefObject } from "react";
import { Button } from "@/components/ui/button";
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Textarea } from "@/components/ui/textarea";
import { ProblemAlert } from "@/components/problem-alert";
import type { Problem } from "@/components/problem-alert";
import { dateLabel } from "@/lib/api";
import { cleanNote, noteChanged, noteCount, noteHint, noteLabel, noteProblem, noteWho } from "@/lib/website-note";
import { getWebsite, setWebsiteNote } from "@/lib/websites-api";
import type { Website, WebsiteNote } from "@/lib/websites-api";
import { BusyButton } from "@/websites/busy-button";
import { problemFrom } from "@/websites/state";
import { cn } from "cn";

// The admin's own note of a website: what it says, and the one dialog that
// writes, changes and removes it. The Websites list's row menu, the
// website's Overview and its Settings open the same dialog. Only an admin's
// own session has a note to show (website-note.ts).

export const noteRoute = "POST /api/v1/websites/sites/{account_id}/note";

type Noted = Pick<Website, "account_id" | "domain" | "note">;

// The note's words with their line breaks, in their own direction.
export function NoteText({ note, className, testId = "website-note-text" }: { note: WebsiteNote; className?: string; testId?: string }) {
  return <span dir="auto" className={cn("block max-w-prose min-w-0 text-start whitespace-pre-line text-foreground wrap-anywhere", className)} data-testid={testId}>{note.text}</span>;
}

// onSaved gets the note the website has now, undefined when it has none. It
// is also called when another admin's note was read while this one was open.
export function NoteDialog({ open, onOpenChange, site, onSaved }: { open: boolean; onOpenChange: (open: boolean) => void; site: Noted; onSaved: (note: WebsiteNote | undefined, saved: boolean) => void }) {
  const [saving, setSaving] = useState(false);
  const field = useRef<HTMLTextAreaElement>(null);
  // A press beside the dialog would throw away what was written.
  return <Dialog open={open} disablePointerDismissal onOpenChange={(next) => { if (next || !saving) onOpenChange(next); }}>
    <DialogContent showCloseButton={false} className="sm:max-w-lg" initialFocus={field} data-testid="note-dialog">
      <NoteForm site={site} field={field} saving={saving} setSaving={setSaving} onSaved={onSaved} onClose={() => onOpenChange(false)} />
    </DialogContent>
  </Dialog>;
}

function NoteForm({ site, field, saving, setSaving, onSaved, onClose }: {
  site: Noted; field: RefObject<HTMLTextAreaElement | null>; saving: boolean; setSaving: (saving: boolean) => void;
  onSaved: (note: WebsiteNote | undefined, saved: boolean) => void; onClose: () => void;
}) {
  const ids = useId();
  // The note this form changes. It is another one once another admin's
  // change was read below; what was written here stays.
  const [seen, setSeen] = useState(site.note);
  const [words, setWords] = useState(site.note?.text ?? "");
  const [failure, setFailure] = useState<Problem>();
  // Another admin changed the note meanwhile: what it says now.
  const [theirs, setTheirs] = useState<{ note?: WebsiteNote }>();
  const wrong = noteProblem(words);
  const removes = Boolean(seen) && cleanNote(words) === "";
  const unchanged = cleanNote(words) === (seen?.text ?? "");

  const submit = async (event: FormEvent) => {
    event.preventDefault();
    if (saving) return;
    if (wrong) { field.current?.focus(); return; }
    if (unchanged) { onClose(); return; }
    setSaving(true); setFailure(undefined); setTheirs(undefined);
    try {
      const note = await setWebsiteNote({ account_id: site.account_id, note: seen }, cleanNote(words));
      onSaved(note, true);
      onClose();
    } catch (error) {
      const problem = problemFrom(error, "The note was not saved.");
      const now = problem.status === 409 ? await getWebsite(site.account_id).catch(() => undefined) : undefined;
      if (!now || now.note_unknown || now.note?.revision === seen?.revision) { setFailure(problem); return; }
      // The same words are there: an earlier save whose answer was lost.
      if ((now.note?.text ?? "") === cleanNote(words)) { onSaved(now.note, true); onClose(); return; }
      // Show what the other admin wrote, and let a second save replace it.
      setSeen(now.note); setTheirs({ note: now.note }); onSaved(now.note, false);
      setFailure({ ...problem, why: "Another admin changed it after the page loaded it.", next: "Read the note as it is now, below. Save again to replace it with yours." });
    } finally {
      setSaving(false);
    }
  };

  return <form className="contents" onSubmit={(event) => void submit(event)} noValidate>
    <DialogHeader>
      <DialogTitle className="leading-snug wrap-anywhere">Note of <bdi translate="no">{site.domain}</bdi></DialogTitle>
      <DialogDescription className="text-start">{noteWho}</DialogDescription>
    </DialogHeader>
    <Field data-invalid={wrong ? true : undefined} className="min-w-0">
      <FieldLabel htmlFor={`${ids}-note`}>{noteLabel}</FieldLabel>
      <Textarea id={`${ids}-note`} ref={field} dir="auto" rows={5} className="max-h-[40dvh] min-h-28" value={words} readOnly={saving} onChange={(event) => setWords(event.target.value)}
        aria-invalid={wrong ? true : undefined} aria-describedby={`${ids}-hint ${ids}-count${wrong ? ` ${ids}-error` : ""}`} data-testid="note-field" />
      <FieldDescription id={`${ids}-hint`} className="wrap-anywhere">{seen ? "Empty the field to remove the note." : noteHint}</FieldDescription>
      <div id={`${ids}-count`} className="text-xs text-muted-foreground tabular-nums" data-testid="note-count">{noteCount(words)}</div>
      {wrong && <FieldError id={`${ids}-error`} className="wrap-anywhere" data-testid="note-error">{wrong}</FieldError>}
    </Field>
    {failure && <ProblemAlert problem={failure} testId="note-problem" />}
    {theirs && <div className="flex min-w-0 flex-col gap-1 rounded-lg bg-muted p-3 text-sm" role="status" data-testid="note-theirs">
      <span className="font-medium text-foreground">{theirs.note ? "The note as it is now" : "The website has no note now"}</span>
      {theirs.note && <NoteText note={theirs.note} className="max-h-40 overflow-y-auto" testId="note-theirs-text" />}
      {theirs.note && <span className="text-xs text-muted-foreground">{noteChanged(theirs.note, dateLabel(theirs.note.changed_at))}</span>}
    </div>}
    <DialogFooter>
      <Button type="button" variant="outline" disabled={saving} onClick={onClose} data-testid="note-cancel">Cancel</Button>
      <BusyButton type="submit" variant={removes ? "destructive" : "default"} busy={saving} busyLabel={removes ? "Removing…" : "Saving…"} aria-disabled={wrong ? true : undefined} data-testid="note-save">{removes ? "Remove the note" : "Save note"}</BusyButton>
    </DialogFooter>
  </form>;
}
