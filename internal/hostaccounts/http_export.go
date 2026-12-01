package hostaccounts

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"time"
)

// The broker's routes for a website's export (export.go):
//
//	POST /v1/accounts/{id}/export         databases, include_key, reason: write the file
//	GET  /v1/accounts/{id}/export         none, running with its progress, or ready
//	GET  /v1/accounts/{id}/export/file    the finished file, application/gzip
//	POST /v1/accounts/{id}/export/delete  reason: remove the finished file
//
// A failed step answers 422 backup_failed with the step and a plain
// sentence, as a backup's does.
var exportPath = regexp.MustCompile(`^/v1/accounts/([a-f0-9]{32})/export(/file|/delete)?$`)

func exportRoute(path string) bool { return exportPath.MatchString(path) }

func serveExport(ctx context.Context, w http.ResponseWriter, r *http.Request, s *store) {
	m := exportPath.FindStringSubmatch(r.URL.Path)
	id, what := m[1], m[2]
	switch {
	case r.Method == http.MethodPost && what == "":
		var in struct {
			Input ExportInput `json:"input"`
			Actor string      `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{"databases", "include_key", "reason"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		if !backupDeadline(w, exportTimeout) {
			return
		}
		result, err := s.exportAccount(ctx, id, in.Input, in.Actor)
		answerBackup(w, result, err)
	case r.Method == http.MethodPost && what == "/delete":
		var in struct {
			Input ExportDeleteInput `json:"input"`
			Actor string            `json:"actor"`
		}
		if decodeBody(w, r, &in, []string{"reason"}) != nil {
			writeError(w, ErrInvalid)
			return
		}
		result, err := s.deleteExport(ctx, id, in.Input, in.Actor)
		if err != nil {
			writeError(w, err)
			return
		}
		json.NewEncoder(w).Encode(result)
	case r.Method != http.MethodGet:
		writeError(w, ErrNotFound)
	case !noBody(r):
		writeError(w, ErrInvalid)
	case what == "":
		result, err := s.exportStatus(ctx, id)
		if err != nil {
			writeError(w, err)
			return
		}
		json.NewEncoder(w).Encode(result)
	case what == "/file":
		// The file goes at the panel's pace, on its own limit.
		if !backupDeadline(w, exportDownloadTimeout) {
			return
		}
		status, f, err := s.exportFile(ctx, id)
		if err != nil {
			writeError(w, err)
			return
		}
		defer f.Close()
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Length", strconv.FormatInt(status.Bytes, 10))
		w.WriteHeader(http.StatusOK)
		_, _ = io.Copy(w, f)
	default:
		writeError(w, ErrNotFound)
	}
}

// exportFileWait is how long the client waits for the file's first bytes;
// the download itself runs on exportDownloadTimeout.
const exportFileWait = 45 * time.Second
