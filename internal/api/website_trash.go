package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"sifruno/internal/hostaccounts"
	"sifruno/internal/sitefiles"
)

// A website's trash (sitefiles/trash.go): a delete with "trash" moves what
// it names there instead of deleting it; these routes list it, put an item
// back and remove items for good. They are the Files page's, so the same
// admission applies as for the other file routes, and an API token may list
// but not change. A delete without "trash" deletes for good, as it did
// before there was a trash, so a program that calls it keeps what it had.

// WebsiteFileDelete deletes, or moves to the trash, one file or folder.
type WebsiteFileDelete struct {
	Path  string `json:"path" maxLength:"1024"`
	Trash bool   `json:"trash,omitempty" doc:"Move it to the website's trash, where it counts against the disk quota and can be put back for 30 days. Without it, or false, it is deleted for good."`
}

// WebsiteTrashItem is one thing in the trash.
type WebsiteTrashItem struct {
	ID           string `json:"id" doc:"Names the item in put-back and purge."`
	Path         string `json:"path" doc:"Where it was, relative to the home."`
	Type         string `json:"type" enum:"file,folder,link,other"`
	Size         int64  `json:"size" doc:"The bytes of the file, or of the files in the folder."`
	SizePartial  bool   `json:"size_partial" doc:"The folder was too large to add up: it holds at least size bytes."`
	Deleted      string `json:"deleted" doc:"When it was moved to the trash, RFC 3339 in UTC."`
	RemovedAfter string `json:"removed_after" doc:"From this time on it is removed for good the next time the file manager works on this website."`
}

// WebsiteTrash is what is in a website's trash.
type WebsiteTrash struct {
	Items     []WebsiteTrashItem `json:"items" doc:"Newest first."`
	Skipped   int                `json:"skipped" doc:"Things in the trash folder that the panel cannot read as items. Empty trash removes them."`
	Truncated bool               `json:"truncated" doc:"The trash holds more than is listed."`
	KeepDays  int                `json:"keep_days"`
}

// WebsiteTrashRef names one item of the trash.
type WebsiteTrashRef struct {
	ID string `json:"id" maxLength:"64"`
}

// WebsiteTrashLeft says what a purge or an empty did not remove.
type WebsiteTrashLeft struct {
	Left int `json:"left" doc:"Items still in the trash: there was no time to remove them all in one request, or the website's permissions keep them."`
}

type websiteFileDeleteInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteFileDelete
}
type websiteTrashInput struct {
	AccountID string `path:"account_id"`
}
type websiteTrashOutput struct{ Body WebsiteTrash }
type websiteTrashRefInput struct {
	AccountID string `path:"account_id"`
	Body      WebsiteTrashRef
}
type websiteTrashItemOutput struct{ Body WebsiteTrashItem }
type websiteTrashEmptyInput struct {
	AccountID string `path:"account_id"`
	Body      struct{}
}
type websiteTrashLeftOutput struct{ Body WebsiteTrashLeft }

// What the trash's routes say. Each says what happened, why, and what to do.
const (
	filesOlderHelper = "The Panel helper on this server is older than this panel and has no trash, so nothing was changed. To delete anyway, choose Delete for good; or have Sifruno updated on the server and the Panel helper restarted."
	filesInTrash     = "That is already in the trash, so nothing was moved. Open Trash to put it back or delete it for good."
	filesBadItem     = "That is not an item of the trash, so nothing was changed. Reload the trash and choose it again."
)

// What a move to the trash says. Every refusal left the file where it was.
var trashErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrQuota:        {507, "The website's disk quota is full, so it could not be moved to the trash and stays where it is. Choose Delete for good, which frees the space now."},
	sitefiles.ErrNoSpace:      {507, "The server's disk is full, so it could not be moved to the trash and stays where it is. Choose Delete for good, or ask whoever runs this server to free space."},
	sitefiles.ErrUnsupported:  {422, "The server's filesystem cannot move it into the trash (it is on another disk, or a rename there could replace a file), so it stays where it is. Choose Delete for good."},
	sitefiles.ErrPermission:   {403, "The website's own permissions do not allow moving it to the trash (it, or the folder it is in, is not writable by the website's user), so it stays where it is. Change the permissions in the file manager, or choose Delete for good."},
	sitefiles.ErrTrashFull:    {409, "The trash holds 1,000 items, the most it keeps, so nothing was moved. Empty the trash, or choose Delete for good."},
	sitefiles.ErrTrashBlocked: {409, "The name .sifruno-trash in the home folder is taken by something that is not the trash folder, so nothing was moved. Rename or delete it, or choose Delete for good."},
}

var restoreErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrExists:       {409, "Something with that name is there now, so it was not put back and nothing was replaced. Rename, move or delete what is there, then put it back."},
	sitefiles.ErrNotFound:     {404, "That item is not in the trash any more, or the panel cannot read it. Reload the trash."},
	sitefiles.ErrNotAFolder:   {409, "A file now has the name of a folder it was in, so it was not put back. Rename or delete that file, then put it back."},
	sitefiles.ErrIsLink:       {409, "A link now has the name of a folder it was in, and the file manager never follows links, so it was not put back. Rename or delete that link, then put it back."},
	sitefiles.ErrPermission:   {403, "The website's own permissions do not allow writing where it was, so it was not put back. Change the permissions of that folder in the file manager, then put it back."},
	sitefiles.ErrQuota:        {507, "The website's disk quota is full, so it could not be put back. Delete files the website does not need, then put it back."},
	sitefiles.ErrNoSpace:      {507, "The server's disk is full, so it could not be put back. Ask whoever runs this server to free space."},
	sitefiles.ErrTrashBlocked: {409, "The name .sifruno-trash in the home folder is taken by something that is not the trash folder. Rename or delete it in Files."},
}

var purgeErrorText = map[string]struct {
	status int
	detail string
}{
	sitefiles.ErrNotFound:     {404, "That item is not in the trash any more. Reload the trash."},
	sitefiles.ErrPermission:   {403, "The website's own permissions keep part of it from being deleted, so it is still in the trash. Use SFTP to change the permissions inside it, then delete it for good."},
	sitefiles.ErrTooDeep:      {422, "It is nested too deeply to delete from the panel. Use SFTP to delete the deepest folders in .sifruno-trash first."},
	sitefiles.ErrTrashBlocked: {409, "The name .sifruno-trash in the home folder is taken by something that is not the trash folder. Rename or delete it in Files."},
}

// websiteTrashError explains a refusal of a trash operation, in the words
// text has for the helper's code. A NotFound that is not the helper's is
// the Panel helper not knowing the route: the website was found before it
// was asked.
func websiteTrashError(err error, write bool, text map[string]struct {
	status int
	detail string
}) error {
	technical := errors.New("account service: " + err.Error())
	var failed *hostaccounts.FileError
	if errors.As(err, &failed) {
		if known, ok := text[failed.Code]; ok {
			return huma.NewError(known.status, known.detail, technical)
		}
		return websiteFileError(err, write)
	}
	if errors.Is(err, hostaccounts.ErrNotFound) {
		return huma.Error503ServiceUnavailable(filesOlderHelper, technical)
	}
	return accountFileError(err, write, technical)
}

// trashFor is filesFor for the trash's operations.
func trashFor(ctx context.Context, o Options, id string, write bool) (hostaccounts.TrashService, hostaccounts.Account, error) {
	files, account, err := filesFor(ctx, o, id, write)
	if err != nil {
		return nil, hostaccounts.Account{}, err
	}
	trash, ok := files.(hostaccounts.TrashService)
	if !ok {
		return nil, hostaccounts.Account{}, huma.Error503ServiceUnavailable(filesNotSetUp, errors.New("the panel runs without the Panel helper's trash"))
	}
	return trash, account, nil
}

func webTrashItem(i hostaccounts.TrashItem) WebsiteTrashItem {
	out := WebsiteTrashItem{ID: i.ID, Path: i.Path, Type: i.Type, Size: i.Size, SizePartial: i.Partial, Deleted: i.Deleted}
	if at, err := time.Parse(time.RFC3339, i.Deleted); err == nil {
		out.RemovedAfter = at.Add(sitefiles.TrashKeepDays * 24 * time.Hour).UTC().Format(time.RFC3339)
	}
	return out
}

// moveToTrash is a delete with trash set.
func moveToTrash(ctx context.Context, o Options, accountID, path string) (*websiteFileOutput, error) {
	if err := checkFilePath(path, true); err != nil {
		return nil, err
	}
	if why := lockedFile(path, true); why != "" {
		return nil, huma.Error409Conflict(why)
	}
	if sitefiles.InTrash(path) {
		return nil, huma.Error409Conflict(filesInTrash)
	}
	trash, account, err := trashFor(ctx, o, accountID, true)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, filesWait)
	defer cancel()
	e, err := trash.TrashFile(ctx, account.ID, path, siteActor(ctx))
	if err != nil {
		return nil, websiteTrashError(err, true, trashErrorText)
	}
	return &websiteFileOutput{Body: webFile(e)}, nil
}

func registerWebsiteTrash(a huma.API, o Options, change func(id, action string, maxBody int64) huma.Operation) {
	huma.Register(a, huma.Operation{OperationID: "list-website-trash", Method: http.MethodGet, Path: filesBase + "/trash", SkipValidateParams: true}, func(ctx context.Context, in *websiteTrashInput) (*websiteTrashOutput, error) {
		trash, account, err := trashFor(ctx, o, in.AccountID, false)
		if err != nil {
			return nil, err
		}
		list, err := trash.ListTrash(ctx, account.ID, siteActor(ctx))
		if err != nil {
			return nil, websiteTrashError(err, false, restoreErrorText)
		}
		out := WebsiteTrash{Items: make([]WebsiteTrashItem, 0, len(list.Items)), Skipped: list.Skipped, Truncated: list.Truncated, KeepDays: sitefiles.TrashKeepDays}
		for _, i := range list.Items {
			out.Items = append(out.Items, webTrashItem(i))
		}
		return &websiteTrashOutput{Body: out}, nil
	})
	// ref runs a change of one item, once its ID has the form of one.
	ref := func(ctx context.Context, accountID, id string) (hostaccounts.TrashService, hostaccounts.Account, error) {
		if !sitefiles.TrashID(id) {
			return nil, hostaccounts.Account{}, huma.Error422UnprocessableEntity(filesBadItem)
		}
		return trashFor(ctx, o, accountID, true)
	}
	huma.Register(a, change("put-back-website-trash", "put-back", 4096), func(ctx context.Context, in *websiteTrashRefInput) (*websiteTrashItemOutput, error) {
		trash, account, err := ref(ctx, in.AccountID, in.Body.ID)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, filesWait)
		defer cancel()
		item, err := trash.RestoreTrash(ctx, account.ID, in.Body.ID, siteActor(ctx))
		if err != nil {
			return nil, websiteTrashError(err, true, restoreErrorText)
		}
		return &websiteTrashItemOutput{Body: webTrashItem(item)}, nil
	})
	huma.Register(a, change("purge-website-trash", "purge", 4096), func(ctx context.Context, in *websiteTrashRefInput) (*websiteTrashLeftOutput, error) {
		trash, account, err := ref(ctx, in.AccountID, in.Body.ID)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, filesWait)
		defer cancel()
		left, err := trash.PurgeTrash(ctx, account.ID, in.Body.ID, siteActor(ctx))
		if err != nil {
			return nil, websiteTrashError(err, true, purgeErrorText)
		}
		return &websiteTrashLeftOutput{Body: WebsiteTrashLeft{Left: left}}, nil
	})
	huma.Register(a, change("empty-website-trash", "empty-trash", 4096), func(ctx context.Context, in *websiteTrashEmptyInput) (*websiteTrashLeftOutput, error) {
		trash, account, err := trashFor(ctx, o, in.AccountID, true)
		if err != nil {
			return nil, err
		}
		ctx, cancel := context.WithTimeout(ctx, filesWait)
		defer cancel()
		left, err := trash.EmptyTrash(ctx, account.ID, siteActor(ctx))
		if err != nil {
			return nil, websiteTrashError(err, true, purgeErrorText)
		}
		return &websiteTrashLeftOutput{Body: WebsiteTrashLeft{Left: left}}, nil
	})
}
