package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/adminnote"
)

// The admin's note of a website (internal/adminnote): what the host wants to
// remember about it. Only an admin signed in to the panel reads or writes
// one. A customer's session, an admin viewing as a customer and an API token
// neither get it in a website's entry nor reach its route: a token is a
// billing system's, whose pages its customers read.

// WebsiteNote is the admin's note of one website.
type WebsiteNote struct {
	Text      string `json:"text" doc:"The note: text, never markup, with its line breaks. At most 1000 letters, and never empty."`
	ChangedAt string `json:"changed_at" doc:"When it was last changed, RFC 3339."`
	ChangedBy string `json:"changed_by,omitempty" doc:"The admin who last changed it. Left out when that was done with the server's access key, which names nobody."`
	Revision  uint64 `json:"revision" doc:"A change names it as expected_note_revision."`
}

// WebsiteNoteBody writes the note, or removes it.
type WebsiteNoteBody struct {
	Note                 *string `json:"note" doc:"The whole note. Empty removes it."`
	ExpectedNoteRevision *uint64 `json:"expected_note_revision" doc:"The revision of the note the person saw, or 0 when the website had none. When another admin changed it since, nothing changes."`
}

// WebsiteNoteSaved is the website's note after a change.
type WebsiteNoteSaved struct {
	AccountID string       `json:"account_id"`
	Note      *WebsiteNote `json:"note,omitempty" doc:"Left out when the website has no note now."`
}

type websiteNoteInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteNoteBody
}
type websiteNoteOutput struct{ Body WebsiteNoteSaved }

// maxNoteBody holds the longest note with every letter written as a JSON
// escape.
const maxNoteBody = 16 << 10

const (
	noteNoStore    = "This panel cannot keep notes, so nothing changed. Restart Sifruno so it opens its state folder (admin-notes) again; if that does not help, check the Sifruno service log (journalctl -u sifruno)."
	noteIncomplete = "The save did not say what the note is and which note it changes, so nothing changed. Reload the page, then save again."
	noteStale      = "Another admin changed this note after the page loaded it, so yours was not saved. Read the note as it is now, then save yours again if it still holds."
	noteFull       = "The notes of all websites together have no room for more, so nothing changed. Remove a note you no longer need, then save again."
	noteUnreadable = "The notes could not be read: the file that keeps them is damaged. Nothing was changed, and no website is affected. Move the file named under Technical details out of the way, then write the notes again."
	noteUnwritable = "The note could not be saved: the panel could not write the file that keeps the notes. Nothing changed. Check that this server has free disk space, then try again."
)

// readsNotes reports whether the request's principal may read the admin's
// notes: an admin's own signed-in session, and nobody else.
func readsNotes(ctx context.Context) bool {
	p, ok := requestPrincipal(ctx)
	return ok && !p.Restricted() && p.TokenID == ""
}

// tokenRefusedNote is true on a website's note, whatever the method.
func tokenRefusedNote(p string) bool {
	rest, ok := strings.CutPrefix(p, "/api/v1/websites/sites/")
	parts := strings.Split(rest, "/")
	return ok && len(parts) >= 2 && parts[1] == "note"
}

// addNotes puts the admin's note in each website's entry, for a reader who
// may read it. Notes that cannot be read are never shown as none: the entry
// says that they are not known.
func addNotes(ctx context.Context, o Options, sites []Website) {
	if o.Notes == nil || !readsNotes(ctx) {
		return
	}
	notes, err := o.Notes.All()
	if err != nil {
		log.Printf("admin notes: %v", err)
	}
	for i := range sites {
		if n, ok := notes[sites[i].AccountID]; ok {
			sites[i].Note = websiteNote(n)
		}
		sites[i].NoteUnknown = err != nil
	}
}

func websiteNote(n adminnote.Note) *WebsiteNote {
	return &WebsiteNote{Text: n.Text, ChangedAt: n.ChangedAt.UTC().Format(time.RFC3339), ChangedBy: n.By, Revision: n.Revision}
}

func noteError(o Options, err error) error {
	var text *adminnote.TextError
	switch {
	case errors.As(err, &text):
		return huma.Error422UnprocessableEntity(text.Error())
	case errors.Is(err, adminnote.ErrStale):
		return huma.Error409Conflict(noteStale)
	case errors.Is(err, adminnote.ErrFull):
		return huma.Error422UnprocessableEntity(noteFull)
	case errors.Is(err, adminnote.ErrUnreadable):
		return huma.Error503ServiceUnavailable(noteUnreadable, errors.New(o.Notes.Path()+": "+err.Error()))
	}
	return huma.Error503ServiceUnavailable(noteUnwritable, errors.New("admin notes: "+err.Error()))
}

func registerWebsiteNote(a huma.API, o Options) {
	huma.Register(a, huma.Operation{OperationID: "set-website-note", Method: http.MethodPost, Path: "/api/v1/websites/sites/{account_id}/note", MaxBodyBytes: maxNoteBody, BodyReadTimeout: 5 * time.Second, SkipValidateBody: true, SkipValidateParams: true,
		Summary:     "Write the admin's note of a website",
		Description: "Replaces the note, or removes it when the text is empty. Only a signed-in admin reads notes; the website's customer never sees one."},
		func(ctx context.Context, in *websiteNoteInput) (*websiteNoteOutput, error) {
			site, _, err := findWebsite(ctx, o, in.AccountID)
			if err != nil {
				return nil, err
			}
			switch {
			case o.Notes == nil:
				return nil, huma.Error503ServiceUnavailable(noteNoStore)
			case in.Body.Note == nil || in.Body.ExpectedNoteRevision == nil:
				return nil, huma.Error422UnprocessableEntity(noteIncomplete)
			}
			text, err := adminnote.Clean(*in.Body.Note)
			if err != nil {
				return nil, noteError(o, err)
			}
			p, _ := requestPrincipal(ctx)
			note, there, err := o.Notes.Set(site.AccountID, text, p.Admin, *in.Body.ExpectedNoteRevision, time.Now())
			if err != nil {
				return nil, noteError(o, err)
			}
			out := &websiteNoteOutput{Body: WebsiteNoteSaved{AccountID: site.AccountID}}
			if there {
				out.Body.Note = websiteNote(note)
			}
			return out, nil
		})
}

// forgetNote removes a deleted website's note. The delete already happened;
// a note left behind is never shown, since no website has its id.
func forgetNote(o Options, accountID string) {
	if o.Notes == nil {
		return
	}
	if err := o.Notes.Forget(accountID); err != nil {
		log.Printf("admin notes: website %s was deleted but its note could not be removed: %v", accountID, err)
	}
}
