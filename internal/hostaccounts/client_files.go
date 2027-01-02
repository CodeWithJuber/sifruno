package hostaccounts

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"mime"
	"net/http"

	"sifruno/internal/sitefiles"
)

// The file manager's client side; files_http.go has the routes. The client
// refuses what the broker would before it connects, and checks the
// broker's answers again: names, types, sizes, and for a read or download
// that exactly the promised bytes arrive.

var (
	_ FilesService = (*client)(nil)
	_ TrashService = (*client)(nil)
)

func (c *client) ListFiles(ctx context.Context, id, path, actor string) (FileList, error) {
	var out FileList
	req := sitefiles.Request{Op: sitefiles.OpList, Path: path}
	if err := c.fileCall(ctx, id, actor, req, &out, sitefiles.MaxAnswerLine); err != nil {
		return FileList{}, err
	}
	seen := map[string]bool{}
	for _, e := range out.Entries {
		if !sitefiles.ValidEntry(e) || seen[e.Name] {
			return FileList{}, ErrUnavailable
		}
		seen[e.Name] = true
	}
	if out.Path != path || len(out.Entries) > sitefiles.MaxEntries || out.Skipped < 0 {
		return FileList{}, ErrUnavailable
	}
	if out.Entries == nil {
		out.Entries = []FileEntry{}
	}
	return out, nil
}

func (c *client) MakeFolder(ctx context.Context, id, path, actor string) (FileEntry, error) {
	return c.fileEntryCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpMkdir, Path: path})
}

func (c *client) RenameFile(ctx context.Context, id, from, to, actor string) (FileEntry, error) {
	return c.fileEntryCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpRename, Path: from, To: to})
}

func (c *client) DeleteFile(ctx context.Context, id, path, actor string) (FileEntry, error) {
	return c.fileEntryCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpDelete, Path: path})
}

func (c *client) TrashFile(ctx context.Context, id, path, actor string) (FileEntry, error) {
	return c.fileEntryCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpTrash, Path: path})
}

func (c *client) ListTrash(ctx context.Context, id, actor string) (TrashList, error) {
	return c.trashCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpTrashList})
}

func (c *client) RestoreTrash(ctx context.Context, id, item, actor string) (TrashItem, error) {
	a, err := c.trashCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpTrashRestore, Item: item})
	if err != nil {
		return TrashItem{}, err
	}
	return a.Items[0], nil
}

func (c *client) PurgeTrash(ctx context.Context, id, item, actor string) (int, error) {
	a, err := c.trashCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpTrashPurge, Item: item})
	return a.Left, err
}

func (c *client) EmptyTrash(ctx context.Context, id, actor string) (int, error) {
	a, err := c.trashCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpTrashEmpty})
	return a.Left, err
}

func (c *client) trashCall(ctx context.Context, id, actor string, req sitefiles.Request) (TrashList, error) {
	var raw json.RawMessage
	if err := c.fileCall(ctx, id, actor, req, &raw, sitefiles.MaxAnswerLine); err != nil {
		return TrashList{}, err
	}
	// The answer is checked as the helper's is, strictly.
	a, err := sitefiles.ParseAnswer(req, append(append([]byte(`{"trash":`), bytes.TrimSpace(raw)...), '}'))
	if err != nil {
		return TrashList{}, ErrUnavailable
	}
	return *a.Trash, nil
}

func (c *client) SetFileMode(ctx context.Context, id, path, mode, actor string) (FileEntry, error) {
	return c.fileEntryCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpMode, Path: path, Mode: mode})
}

func (c *client) ReadFile(ctx context.Context, id, path, actor string) (FileText, error) {
	e, body, err := c.fileStream(ctx, c.slow, id, actor, sitefiles.Request{Op: sitefiles.OpRead, Path: path})
	if err != nil {
		return FileText{}, err
	}
	defer body.Close()
	data, err := io.ReadAll(body)
	if err != nil || !sitefiles.Text(data) {
		return FileText{}, ErrUnavailable
	}
	return FileText{File: e, Content: string(data)}, nil
}

func (c *client) DownloadFile(ctx context.Context, id, path, actor string) (FileEntry, io.ReadCloser, error) {
	return c.fileStream(ctx, c.long, id, actor, sitefiles.Request{Op: sitefiles.OpDownload, Path: path})
}

func (c *client) WriteFile(ctx context.Context, id string, in FileWriteInput, actor string) (FileEntry, error) {
	req := sitefiles.Request{Op: sitefiles.OpWrite, Path: in.Path, Size: int64(len(in.Content)), ExpectedVersion: in.ExpectedVersion}
	if !sitefiles.Text([]byte(in.Content)) {
		return FileEntry{}, ErrInvalid
	}
	return c.filePut(ctx, c.slow, id, actor, req, map[string]any{"path": in.Path, "size": req.Size, "expected_version": in.ExpectedVersion}, bytes.NewReader([]byte(in.Content)))
}

func (c *client) UploadFile(ctx context.Context, id string, in FileUploadInput, body io.Reader, actor string) (FileEntry, error) {
	if body == nil {
		return FileEntry{}, ErrInvalid
	}
	req := sitefiles.Request{Op: sitefiles.OpUpload, Path: in.Path, Size: in.Size, Overwrite: in.Overwrite}
	return c.filePut(ctx, c.long, id, actor, req, map[string]any{"path": in.Path, "size": in.Size, "overwrite": in.Overwrite}, body)
}

func (c *client) ExtractArchive(ctx context.Context, id string, in FileExtractInput, actor string) (FileExtract, error) {
	req := sitefiles.Request{Op: sitefiles.OpExtract, Path: in.Path, To: in.To, Overwrite: in.Overwrite}
	var raw json.RawMessage
	if err := c.fileCall(ctx, id, actor, req, &raw, 64<<10); err != nil {
		return FileExtract{}, err
	}
	// The counts are checked as the helper's answer is, strictly.
	a, err := sitefiles.ParseAnswer(req, append(append([]byte(`{"extract":`), bytes.TrimSpace(raw)...), '}'))
	if err != nil {
		return FileExtract{}, ErrUnavailable
	}
	return *a.Extract, nil
}

func (c *client) CompressFiles(ctx context.Context, id string, in FileCompressInput, actor string) (FileCompress, error) {
	req := sitefiles.Request{Op: sitefiles.OpCompress, Path: in.Path, To: in.To, Names: in.Names}
	var raw json.RawMessage
	if err := c.fileCall(ctx, id, actor, req, &raw, 64<<10); err != nil {
		return FileCompress{}, err
	}
	// The counts are checked as the helper's answer is, strictly.
	a, err := sitefiles.ParseAnswer(req, append(append([]byte(`{"compress":`), bytes.TrimSpace(raw)...), '}'))
	if err != nil {
		return FileCompress{}, ErrUnavailable
	}
	return *a.Compress, nil
}

func (c *client) CopyFiles(ctx context.Context, id string, in FileCopyInput, actor string) (FileCopy, error) {
	req := sitefiles.Request{Op: sitefiles.OpCopy, Path: in.Path, To: in.To, Names: in.Names}
	var raw json.RawMessage
	if err := c.fileCall(ctx, id, actor, req, &raw, 64<<10); err != nil {
		return FileCopy{}, err
	}
	// The counts are checked as the helper's answer is, strictly.
	a, err := sitefiles.ParseAnswer(req, append(append([]byte(`{"copy":`), bytes.TrimSpace(raw)...), '}'))
	if err != nil {
		return FileCopy{}, ErrUnavailable
	}
	return *a.Copy, nil
}

func (c *client) GitStatus(ctx context.Context, id, actor string) (GitStatus, error) {
	return c.gitCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpGitStatus})
}

func (c *client) ConnectGit(ctx context.Context, id string, in GitSource, actor string) (GitStatus, error) {
	return c.gitCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpGitConnect, Git: &in})
}

func (c *client) DeployGit(ctx context.Context, id string, in GitDeployInput, actor string) (GitStatus, error) {
	return c.gitCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpGitDeploy, Replace: in.Replace, Unless: in.Unless})
}

func (c *client) DisconnectGit(ctx context.Context, id, actor string) (GitStatus, error) {
	return c.gitCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpGitDisconnect})
}

func (c *client) GitPulls(ctx context.Context, id, actor string) (GitStatus, error) {
	return c.gitCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpGitPulls})
}

func (c *client) PackGit(ctx context.Context, id, branch, actor string) (GitStatus, error) {
	return c.gitCall(ctx, id, actor, sitefiles.Request{Op: sitefiles.OpGitPack, Branch: branch})
}

// maxGitAnswer holds a status and a deploy's twenty names, each of up to
// 2 KiB that JSON can write six times as long, or the pull requests of a
// repository with their branches, which are the longest: almost all of it.
const maxGitAnswer = sitefiles.MaxAnswerLine

func (c *client) gitCall(ctx context.Context, id, actor string, req sitefiles.Request) (GitStatus, error) {
	var raw json.RawMessage
	if err := c.fileCall(ctx, id, actor, req, &raw, maxGitAnswer); err != nil {
		return GitStatus{}, err
	}
	// The answer is checked as the helper's is, strictly.
	a, err := sitefiles.ParseAnswer(req, append(append([]byte(`{"git":`), bytes.TrimSpace(raw)...), '}'))
	if err != nil {
		return GitStatus{}, ErrUnavailable
	}
	return *a.Git, nil
}

// fileInputFor is a JSON route's input: exactly the operation's keys.
func fileInputFor(req sitefiles.Request) map[string]any {
	in := map[string]any{}
	for _, k := range fileInputKeys[req.Op] {
		switch k {
		case "path":
			in[k] = req.Path
		case "item":
			in[k] = req.Item
		case "to":
			in[k] = req.To
		case "mode":
			in[k] = req.Mode
		case "overwrite":
			in[k] = req.Overwrite
		case "replace":
			in[k] = req.Replace
		case "unless":
			in[k] = req.Unless
		case "names":
			names := req.Names
			if names == nil {
				names = []string{}
			}
			in[k] = names
		case "url":
			in[k] = req.Git.URL
		case "branch":
			in[k] = req.Branch
			if req.Git != nil {
				in[k] = req.Git.Branch
			}
		case "folder":
			in[k] = req.Git.Folder
		case "into":
			in[k] = req.Git.Into
		}
	}
	return in
}

func (c *client) fileEntryCall(ctx context.Context, id, actor string, req sitefiles.Request) (FileEntry, error) {
	var e FileEntry
	if err := c.fileCall(ctx, id, actor, req, &e, 64<<10); err != nil {
		return FileEntry{}, err
	}
	if !answeredEntry(req, e) {
		return FileEntry{}, ErrUnavailable
	}
	return e, nil
}

// answeredEntry checks the entry a broker answered with against the
// request, as sitefiles.ParseAnswer checks the helper's.
func answeredEntry(req sitefiles.Request, e FileEntry) bool {
	line, err := sitefiles.EncodeLine(sitefiles.Answer{File: &e})
	if err != nil {
		return false
	}
	_, err = sitefiles.ParseAnswer(req, bytes.TrimSuffix(line, []byte("\n")))
	return err == nil
}

func (c *client) fileCall(ctx context.Context, id, actor string, req sitefiles.Request, out any, limit int64) error {
	if !validFileCall(id, actor, req) || sitefiles.Sends(req.Op) || sitefiles.Streams(req.Op) {
		return ErrInvalid
	}
	b, err := json.Marshal(struct {
		Input map[string]any `json:"input"`
		Actor string         `json:"actor"`
	}{fileInputFor(req), actor})
	if err != nil || int64(len(b)) > fileBodyLimit(req.Op) {
		return ErrInvalid
	}
	// An operation on the transfer limit (an extract, a compress, a copy, a deploy) waits on the long
	// client: the slow one gives up before the broker does.
	h := c.slow
	if fileLimit(req.Op) > fileTimeout {
		h = c.long
	}
	resp, err := c.filePost(ctx, h, id, req.Op, "application/json", bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || int64(len(data)) > limit || json.Unmarshal(data, out) != nil {
		return ErrUnavailable
	}
	return nil
}

// fileStream asks for a read or download and returns the checked entry and
// a reader of exactly its bytes; a stream that ends early is an error.
func (c *client) fileStream(ctx context.Context, h *http.Client, id, actor string, req sitefiles.Request) (FileEntry, io.ReadCloser, error) {
	if !validFileCall(id, actor, req) || !sitefiles.Streams(req.Op) {
		return FileEntry{}, nil, ErrInvalid
	}
	b, err := json.Marshal(struct {
		Input map[string]any `json:"input"`
		Actor string         `json:"actor"`
	}{fileInputFor(req), actor})
	if err != nil || len(b) > MaxRequestBytes {
		return FileEntry{}, nil, ErrInvalid
	}
	resp, err := c.filePost(ctx, h, id, req.Op, "application/json", bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return FileEntry{}, nil, err
	}
	fail := func() (FileEntry, io.ReadCloser, error) {
		resp.Body.Close()
		return FileEntry{}, nil, ErrUnavailable
	}
	if media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || media != "application/octet-stream" {
		return fail()
	}
	br := bufio.NewReaderSize(resp.Body, 64<<10)
	line, err := sitefiles.ReadLine(br, 64<<10)
	if err != nil {
		return fail()
	}
	var e FileEntry
	d := json.NewDecoder(bytes.NewReader(line))
	d.DisallowUnknownFields()
	if d.Decode(&e) != nil || d.More() || !answeredEntry(req, e) {
		return fail()
	}
	if resp.ContentLength >= 0 && resp.ContentLength != int64(len(line))+1+e.Size {
		return fail()
	}
	return e, struct {
		io.Reader
		io.Closer
	}{&exactReader{r: br, left: e.Size}, resp.Body}, nil
}

// filePut sends a write or upload: one JSON line with the input, then
// exactly req.Size bytes from body.
func (c *client) filePut(ctx context.Context, h *http.Client, id, actor string, req sitefiles.Request, input map[string]any, body io.Reader) (FileEntry, error) {
	if !validFileCall(id, actor, req) || !sitefiles.Sends(req.Op) {
		return FileEntry{}, ErrInvalid
	}
	head, err := json.Marshal(struct {
		Input map[string]any `json:"input"`
		Actor string         `json:"actor"`
	}{input, actor})
	if err != nil || len(head)+1 > MaxRequestBytes {
		return FileEntry{}, ErrInvalid
	}
	head = append(head, '\n')
	stream := io.MultiReader(bytes.NewReader(head), &exactReader{r: body, left: req.Size})
	resp, err := c.filePost(ctx, h, id, req.Op, "application/octet-stream", stream, int64(len(head))+req.Size)
	if err != nil {
		return FileEntry{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10+1))
	var e FileEntry
	if err != nil || len(data) > 64<<10 || json.Unmarshal(data, &e) != nil || !answeredEntry(req, e) {
		return FileEntry{}, ErrUnavailable
	}
	return e, nil
}

func (c *client) filePost(ctx context.Context, h *http.Client, id, op, contentType string, body io.Reader, length int64) (*http.Response, error) {
	if ctx == nil {
		return nil, ErrInvalid
	}
	if !c.configured {
		return nil, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix/v1/accounts/"+id+"/files/"+op, body)
	if err != nil {
		return nil, ErrInvalid
	}
	req.Header.Set("Content-Type", contentType)
	req.ContentLength = length
	resp, err := h.Do(req)
	if err != nil {
		return nil, ErrUnavailable
	}
	if resp.StatusCode == http.StatusOK {
		return resp, nil
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if err != nil {
		return nil, ErrUnavailable
	}
	return nil, fileFailure(data)
}

// fileFailure reads a file route's error answer.
func fileFailure(data []byte) error {
	var failure struct {
		Error  string `json:"error"`
		Reason string `json:"reason"`
		Detail string `json:"detail"`
	}
	if json.Unmarshal(data, &failure) != nil {
		return ErrUnavailable
	}
	switch failure.Error {
	case "file_failed":
		if sitefiles.ErrorCode(failure.Reason) && sitefiles.ValidDetail(failure.Detail) {
			return &FileError{Code: failure.Reason, Detail: failure.Detail}
		}
	case "invalid":
		return ErrInvalid
	case "conflict":
		return ErrConflict
	case "not_found":
		return ErrNotFound
	case "recovery":
		return ErrRecovery
	}
	return ErrUnavailable
}

// exactReader gives exactly left bytes of r and fails if r ends sooner.
type exactReader struct {
	r    io.Reader
	left int64
}

func (x *exactReader) Read(p []byte) (int, error) {
	if x.left <= 0 {
		return 0, io.EOF
	}
	if int64(len(p)) > x.left {
		p = p[:x.left]
	}
	n, err := x.r.Read(p)
	x.left -= int64(n)
	if err == io.EOF {
		if x.left > 0 {
			return n, io.ErrUnexpectedEOF
		}
		err = nil
	}
	return n, err
}
