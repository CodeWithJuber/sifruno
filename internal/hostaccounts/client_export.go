package hostaccounts

import (
	"context"
	"io"
	"mime"
	"net"
	"net/http"
)

// validExportStatus checks the broker's answer about the account's export.
func validExportStatus(id string, s ExportStatus) bool {
	switch {
	case s.AccountID != id || s.Bytes < 0 || s.Bytes > maxExportBytes || len(s.Databases) > maxBackupDatabases:
		return false
	case s.State == ExportNone:
		return true
	case s.State == ExportRunning:
		return s.Step == ExportStepDatabases || s.Step == ExportStepFiles
	case s.State == ExportReady:
		return exportNamePattern.MatchString(s.Name) && !s.ExpiresAt.IsZero()
	}
	return false
}

// ExportAccount writes the account's website as its backup file and waits
// for it, up to two hours. A failed step comes back as a *BackupError.
func (c *client) ExportAccount(ctx context.Context, id string, in ExportInput, actor string) (ExportStatus, error) {
	if !idPattern.MatchString(id) || !validExportInput(in, actor) {
		return ExportStatus{}, ErrInvalid
	}
	if in.Databases == nil {
		in.Databases = []string{}
	}
	var out ExportStatus
	err := c.send(ctx, c.long, "POST", "/v1/accounts/"+id+"/export", struct {
		Input ExportInput `json:"input"`
		Actor string      `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return ExportStatus{}, err
	}
	if out.State != ExportReady || !validExportStatus(id, out) {
		return ExportStatus{}, ErrUnavailable
	}
	return out, nil
}

// ExportStatus reads the account's export: none, running or ready.
func (c *client) ExportStatus(ctx context.Context, id string) (ExportStatus, error) {
	if !idPattern.MatchString(id) {
		return ExportStatus{}, ErrInvalid
	}
	var out ExportStatus
	if err := c.request(ctx, "GET", "/v1/accounts/"+id+"/export", nil, &out); err != nil {
		return ExportStatus{}, err
	}
	if !validExportStatus(id, out) {
		return ExportStatus{}, ErrUnavailable
	}
	return out, nil
}

// ExportFile opens the account's finished file. The reader gives exactly
// the file's size in bytes and fails if the broker's answer ends sooner.
func (c *client) ExportFile(ctx context.Context, id string) (ExportStatus, io.ReadCloser, error) {
	if ctx == nil || !idPattern.MatchString(id) {
		return ExportStatus{}, nil, ErrInvalid
	}
	status, err := c.ExportStatus(ctx, id)
	if err != nil {
		return ExportStatus{}, nil, err
	}
	if status.State != ExportReady {
		return ExportStatus{}, nil, ErrNotFound
	}
	if !c.configured {
		return ExportStatus{}, nil, ErrUnavailable
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/v1/accounts/"+id+"/export/file", nil)
	if err != nil {
		return ExportStatus{}, nil, ErrInvalid
	}
	// No overall timeout: the download runs at the browser's pace, on the
	// caller's context and the broker's own limit.
	h := &http.Client{CheckRedirect: c.http.CheckRedirect, Transport: &http.Transport{Proxy: nil, DisableKeepAlives: true, ResponseHeaderTimeout: exportFileWait, DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) { return connectBroker(ctx, c.socket) }}}
	resp, err := h.Do(req)
	if err != nil {
		return ExportStatus{}, nil, ErrUnavailable
	}
	if resp.StatusCode != http.StatusOK {
		defer resp.Body.Close()
		data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
		if err != nil {
			return ExportStatus{}, nil, ErrUnavailable
		}
		return ExportStatus{}, nil, fileFailure(data)
	}
	if media, _, err := mime.ParseMediaType(resp.Header.Get("Content-Type")); err != nil || media != "application/gzip" || resp.ContentLength != status.Bytes {
		resp.Body.Close()
		return ExportStatus{}, nil, ErrUnavailable
	}
	return status, struct {
		io.Reader
		io.Closer
	}{&exactReader{r: resp.Body, left: status.Bytes}, resp.Body}, nil
}

// DeleteExport removes the account's finished file.
func (c *client) DeleteExport(ctx context.Context, id string, in ExportDeleteInput, actor string) (ExportStatus, error) {
	if !idPattern.MatchString(id) || !validText(in.Reason, 500) || !validText(actor, 120) {
		return ExportStatus{}, ErrInvalid
	}
	var out ExportStatus
	err := c.send(ctx, c.http, "POST", "/v1/accounts/"+id+"/export/delete", struct {
		Input ExportDeleteInput `json:"input"`
		Actor string            `json:"actor"`
	}{in, actor}, &out, maxResponseBytes)
	if err != nil {
		return ExportStatus{}, err
	}
	if out.State != ExportNone || !validExportStatus(id, out) {
		return ExportStatus{}, ErrUnavailable
	}
	return out, nil
}

// The panel reaches these through a type assertion.
var _ ExportService = (*client)(nil)
